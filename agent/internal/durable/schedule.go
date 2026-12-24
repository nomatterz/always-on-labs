package durable

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

const (
	status     = "status"         // the kind of workflow, and its queue
	assess     = "assess"         // its only step
	stateKey   = "state"          // in its memo
	settleTime = time.Minute      // after a start, until the agent knows again what is broken
	callsEach  = 3                // of the model for one assessment, as we saw it
	retryEvery = 10 * time.Second // to connect
)

// AssessFunc says how the clusters are now.
type AssessFunc func(context.Context) (store.Finding, error)

// Schedules has the clusters assessed when a person asked for it, once or again and again. Each
// schedule is a workflow, so Temporal keeps it with its last result, and this program nothing.
type Schedules struct {
	client  client.Client
	log     zerolog.Logger
	settled time.Time
}

// State of a schedule.
type State string

const (
	Waiting   State = "waiting" // for Due
	Running   State = "running"
	Over      State = "over"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Schedule is one that was asked for.
type Schedule struct {
	ID       string
	State    State
	Due      time.Time      // the next time, or the last one if it is over
	Every    time.Duration  `json:",omitempty"` // 0 if it is not repeated
	Until    time.Time      `json:",omitzero"`  // zero if it goes on until somebody cancels it
	Finding  *store.Finding `json:",omitempty"` // the last one
	Checked  time.Time      `json:",omitzero"`  // the last time, also if nothing had changed since Finding
	Problem  string         `json:",omitempty"` // why the last time brought nothing
	MaxCalls int            // of the model, about, in all or on one day, if something changes each time
}

// progress is what the workflow of a schedule goes on with.
type progress struct {
	Schedule
	Before *string // what was broken at the last assessment
}

// checked is the result of a step.
type checked struct {
	Issues  string         // what is broken
	Finding *store.Finding // nil if that is the same as before
}

// NewSchedules returns those on the Temporal server at address, which does not have to run yet.
func NewSchedules(address string, log zerolog.Logger) (*Schedules, error) {
	log = log.With().Str("component", "durable").Logger()
	c, err := newClient(address, log)
	return &Schedules{client: c, log: log, settled: time.Now().Add(settleTime)}, err
}

// Run assesses the clusters with f whenever a schedule is due, until ctx is done. Repeated ones
// leave that out while issues returns the same.
func (s *Schedules) Run(ctx context.Context, issues func() string, f AssessFunc) {
	defer s.client.Close()
	work(ctx, s.log, status, func() (worker.Worker, error) {
		w := worker.New(s.client, status, worker.Options{
			BackgroundActivityContext: ctx, // so that assessing stops with this program, and is tried again by the next
			WorkerStopTimeout:         5 * time.Second,
		})
		w.RegisterWorkflowWithOptions(assessLater, workflow.RegisterOptions{Name: status})
		w.RegisterActivityWithOptions(func(ctx context.Context, before *string) (checked, error) {
			select {
			case <-time.After(time.Until(s.settled)):
			case <-ctx.Done():
				return checked{}, ctx.Err()
			}
			now := checked{Issues: issues()}
			if before != nil && *before == now.Issues {
				return now, nil
			}
			found, err := f(ctx)
			now.Finding = &found
			return now, err
		}, activity.RegisterOptions{Name: assess})
		return w, w.Start()
	})
}

// work runs a worker for queue until ctx is done.
func work(ctx context.Context, log zerolog.Logger, queue string, start func() (worker.Worker, error)) {
	for {
		w, err := start()
		if err == nil {
			log.Info().Str("queue", queue).Msg("connected to Temporal")
			<-ctx.Done()
			w.Stop()
			return
		}
		log.Warn().Err(err).Str("queue", queue).Msg("cannot connect to Temporal, will retry")
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryEvery):
		}
	}
}

func assessLater(ctx workflow.Context, p progress) error {
	limit := timeLimit
	if p.Every > 0 {
		limit = min(limit, p.Every) // then comes the next one
	}
	step := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    5 * time.Minute,
		ScheduleToCloseTimeout: limit,
		RetryPolicy:            &temporal.RetryPolicy{InitialInterval: 10 * time.Second, MaximumInterval: 5 * time.Minute},
	})
	for {
		if err := workflow.UpsertMemo(ctx, map[string]any{stateKey: p.Schedule}); err != nil || p.State != Waiting {
			return err
		}
		if workflow.GetInfo(ctx).GetContinueAsNewSuggested() { // the history gets long
			return workflow.NewContinueAsNewError(ctx, status, p)
		}
		if err := workflow.Sleep(ctx, p.Due.Sub(workflow.Now(ctx))); err != nil {
			return err
		}
		var now checked
		err := workflow.ExecuteActivity(step, assess, p.Before).Get(ctx, &now)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.Checked, p.Problem = workflow.Now(ctx), ""
		if err != nil {
			p.Problem = short(err).Error()
		} else if now.Finding != nil {
			now.Finding.At = p.Checked
			p.Finding, p.Before = now.Finding, &now.Issues
		}
		if p.Every == 0 {
			p.State = Over
			if err != nil {
				p.State = Failed
			}
			continue
		}
		next := p.Due.Add(p.Every)
		for !next.After(p.Checked) { // those missed while the agent was off
			next = next.Add(p.Every)
		}
		if !p.Until.IsZero() && next.After(p.Until) {
			p.State = Over
			continue
		}
		p.Due = next
	}
}

// Add has the clusters assessed in so many minutes, and with repeat again and again after as many.
// A repeated schedule ends after so many hours, or if that is 0, when somebody cancels it. Add
// returns at once.
func (s *Schedules) Add(ctx context.Context, minutes int, repeat bool, hours int) (Schedule, error) {
	in, length := time.Duration(minutes)*time.Minute, time.Duration(hours)*time.Hour
	switch {
	case minutes < 1 || hours < 0:
		return Schedule{}, errors.New("minutes must be at least 1, and hours cannot be negative")
	case !repeat:
		return s.add(ctx, in, 0, 0)
	case hours > 0 && in > length:
		return Schedule{}, errors.New("it would end before the first time")
	}
	return s.add(ctx, in, in, length)
}

func (s *Schedules) add(ctx context.Context, in, every, length time.Duration) (Schedule, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	now := time.Now()
	added := Schedule{ID: status + "/" + now.UTC().Format("20060102T150405.000"), State: Waiting, Due: now.Add(in), Every: every, MaxCalls: callsEach}
	if length > 0 {
		added.Until = now.Add(length)
	}
	if every > 0 {
		day := 24 * time.Hour
		if length > 0 {
			day = min(day, length)
		}
		added.MaxCalls *= max(1, int(day/every))
	}
	_, err := s.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: added.ID, TaskQueue: status, Memo: map[string]any{stateKey: added},
	}, status, progress{Schedule: added})
	return added, err
}

// List returns the schedules that go on, the next one first, and then those that ended, as long as
// Temporal keeps them.
func (s *Schedules) List(ctx context.Context) ([]Schedule, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	// shortcut: the newest 100, read all pages once somebody has more
	found, err := s.client.ListWorkflow(ctx, &workflowservice.ListWorkflowExecutionsRequest{Query: "WorkflowType='" + status + "'", PageSize: 100})
	if err != nil {
		return nil, err
	}
	all := []Schedule{}
	for _, info := range found.GetExecutions() {
		var one Schedule
		readMemo(info, stateKey, &one)
		if one.ID == "" || info.GetStatus() == enums.WORKFLOW_EXECUTION_STATUS_CONTINUED_AS_NEW {
			continue // of an older version, or a part of one that goes on
		}
		switch info.GetStatus() {
		case enums.WORKFLOW_EXECUTION_STATUS_COMPLETED:
		case enums.WORKFLOW_EXECUTION_STATUS_RUNNING:
			if one.State == Waiting && time.Now().After(one.Due) {
				one.State = Running
				one.Problem = lastProblem(ctx, s.client, s.client.GetWorkflow(ctx, one.ID, info.GetExecution().GetRunId()))
			}
		case enums.WORKFLOW_EXECUTION_STATUS_CANCELED, enums.WORKFLOW_EXECUTION_STATUS_TERMINATED:
			one.State = Cancelled
		default:
			one.State = Failed
		}
		all = append(all, one)
	}
	slices.SortStableFunc(all, func(a, b Schedule) int {
		if a.goesOn() != b.goesOn() {
			if a.goesOn() {
				return -1
			}
			return 1
		}
		if a.goesOn() {
			return a.Due.Compare(b.Due)
		}
		return cmp.Or(b.Due.Compare(a.Due), cmp.Compare(b.ID, a.ID))
	})
	return all, nil
}

func (s Schedule) goesOn() bool { return s.State == Waiting || s.State == Running }

// Cancel ends the schedule with id.
func (s *Schedules) Cancel(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	if !strings.HasPrefix(id, status+"/") { // else it could be an investigation
		return errors.New("no such schedule")
	}
	err := s.client.CancelWorkflow(ctx, id, "")
	if _, notFound := errors.AsType[*serviceerror.NotFound](err); notFound {
		return errors.New("no such schedule goes on")
	}
	return err
}
