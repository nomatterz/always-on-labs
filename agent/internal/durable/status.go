package durable

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

const (
	status         = "status"      // the kind of workflow, its queue and its only id
	assess         = "assess"      // its only step
	stateKey       = "state"       // in its memo
	settleTime     = time.Minute   // after a start, until the agent knows again what is broken
	maxTime        = 8 * time.Hour // until a status, or until a repeated one ends
	maxAssessments = 30            // of a repeated one: about 100 model calls
)

// AssessFunc says how the clusters are now.
type AssessFunc func(context.Context) (store.Finding, error)

// Statuses assesses the clusters at a time that a person asked for, once or again and again. There
// is one status at a time, so that nothing can fill the future with paid work. Temporal keeps the
// schedule and the answer, and this program nothing.
type Statuses struct {
	client  client.Client
	log     zerolog.Logger
	settled time.Time
}

// Status is the latest one that was asked for.
type Status struct {
	Due      time.Time     // the next time, or the last one if it is over
	Every    time.Duration // 0 if it is not repeated
	Until    time.Time     // when a repeated one ends
	Waiting  bool          // for Due
	Over     bool
	Finding  *store.Finding `json:",omitempty"` // the last one
	Checked  time.Time      // the last time, also if nothing had changed since Finding
	Problem  string         `json:",omitempty"` // why the last time brought nothing
	Assessed int            // how often a repeated one called the model
	Limit    int            // of Assessed, after which it ends early
}

// checked is the result of a step.
type checked struct {
	Issues  string         // what was broken
	Finding *store.Finding // nil if that is the same as before
}

// NewStatuses returns Statuses for the Temporal server at address, which does not have to run yet.
func NewStatuses(address string, log zerolog.Logger) (*Statuses, error) {
	log = log.With().Str("component", "durable").Logger()
	c, err := newClient(address, log)
	return &Statuses{client: c, log: log, settled: time.Now().Add(settleTime)}, err
}

// Run assesses the clusters with f whenever a status is due, until ctx is done. A repeated status
// leaves that out while issues returns the same.
func (s *Statuses) Run(ctx context.Context, issues func() string, f AssessFunc) {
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

func assessLater(ctx workflow.Context, st Status) error {
	limit := timeLimit
	if st.Every > 0 {
		limit = min(limit, st.Every) // then comes the next one
	}
	step := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    5 * time.Minute,
		ScheduleToCloseTimeout: limit,
		RetryPolicy:            &temporal.RetryPolicy{InitialInterval: 10 * time.Second, MaximumInterval: 5 * time.Minute},
	})
	var before *string
	for {
		if err := workflow.Sleep(ctx, st.Due.Sub(workflow.Now(ctx))); err != nil {
			return err
		}
		var now checked
		err := workflow.ExecuteActivity(step, assess, before).Get(ctx, &now)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st.Checked, st.Problem = workflow.Now(ctx), ""
		if err != nil {
			st.Problem = short(err).Error()
		} else if now.Finding != nil {
			now.Finding.At = st.Checked
			st.Finding, before = now.Finding, &now.Issues
		}
		if err != nil || now.Finding != nil {
			st.Assessed++
		}
		next := st.Due.Add(st.Every)
		for st.Every > 0 && !next.After(st.Checked) { // those missed while the agent was off
			next = next.Add(st.Every)
		}
		st.Over = st.Every == 0 || st.Assessed >= st.Limit || next.After(st.Until)
		if !st.Over {
			st.Due = next
		}
		if err := workflow.UpsertMemo(ctx, map[string]any{stateKey: st}); err != nil || st.Over {
			return err
		}
	}
}

// Schedule has the clusters assessed in so many minutes, and with repeat again and again after as
// many, for so many hours or for as long as possible if that is 0. It returns at once.
func (s *Statuses) Schedule(ctx context.Context, minutes int, repeat bool, hours int) (Status, error) {
	in, length := time.Duration(minutes)*time.Minute, time.Duration(hours)*time.Hour
	if in <= 0 || in > maxTime || length < 0 || length > maxTime {
		return Status{}, fmt.Errorf("minutes must be at least 1, and no time can be longer than %.0f hours", maxTime.Hours())
	}
	if length == 0 {
		length = maxTime
	}
	if repeat && in > length {
		return Status{}, errors.New("it would end before the first status")
	}
	if !repeat {
		return s.schedule(ctx, in, 0, 0)
	}
	return s.schedule(ctx, in, in, length)
}

func (s *Statuses) schedule(ctx context.Context, in, every, length time.Duration) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	now := time.Now()
	st := Status{Due: now.Add(in), Every: every, Until: now.Add(length), Waiting: true}
	if every > 0 {
		st.Limit = maxAssessments
	}
	_, err := s.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: status, TaskQueue: status, Memo: map[string]any{stateKey: st},
		WorkflowExecutionTimeout:                 max(in, length) + time.Hour, // if the agent is off for longer, nobody needs it any more
		WorkflowExecutionErrorWhenAlreadyStarted: true,
	}, status, st)
	if _, running := errors.AsType[*serviceerror.WorkflowExecutionAlreadyStarted](err); running {
		return Status{}, errors.New("a status is already on its way, and there is only one at a time; cancel it first")
	}
	return st, err
}

// Last returns the latest status, or nil if there is none or it was cancelled.
func (s *Statuses) Last(ctx context.Context) (*Status, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	last, err := s.client.DescribeWorkflow(ctx, status, "")
	if _, notFound := errors.AsType[*serviceerror.NotFound](err); notFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	info := last.RawResponse.GetWorkflowExecutionInfo()
	found := &Status{}
	readMemo(info, stateKey, found)
	switch info.GetStatus() {
	case enums.WORKFLOW_EXECUTION_STATUS_COMPLETED:
	case enums.WORKFLOW_EXECUTION_STATUS_RUNNING:
		if found.Waiting = time.Now().Before(found.Due); !found.Waiting {
			found.Problem = lastProblem(ctx, s.client, s.client.GetWorkflow(ctx, status, info.GetExecution().GetRunId()))
		}
	case enums.WORKFLOW_EXECUTION_STATUS_TIMED_OUT:
		found.Waiting, found.Over, found.Problem = false, true, "the agent was off for too long"
	default: // cancelled
		return nil, nil
	}
	if found.Due.IsZero() { // of an older version
		return nil, nil
	}
	return found, nil
}

// Cancel takes back the status that is on its way, and all that would follow.
func (s *Statuses) Cancel(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	err := s.client.CancelWorkflow(ctx, status, "")
	if _, notFound := errors.AsType[*serviceerror.NotFound](err); notFound {
		return errors.New("no status is on its way")
	}
	return err
}
