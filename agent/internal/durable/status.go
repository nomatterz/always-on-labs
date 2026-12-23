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
	status     = "status" // the kind of workflow, its queue and its only id
	assess     = "assess" // its only step
	dueKey     = "due"    // in its memo
	maxMinutes = 60
	settleTime = time.Minute // after a start, until the agent knows again what is broken
)

// AssessFunc says how the clusters are now.
type AssessFunc func(context.Context) (store.Finding, error)

// Statuses assesses the clusters at a time that a person asked for. There is one status at a
// time, so that nothing can fill the future with paid work. Temporal keeps the schedule and
// the answer, and this program nothing.
type Statuses struct {
	client  client.Client
	log     zerolog.Logger
	settled time.Time
}

// Status is the latest one that was asked for.
type Status struct {
	Due     time.Time
	Waiting bool           // its time has not come
	Finding *store.Finding `json:",omitempty"` // nil until assessed
	Problem string         `json:",omitempty"` // why there is none yet, or never will be
	Failed  bool
}

// NewStatuses returns Statuses for the Temporal server at address, which does not have to run yet.
func NewStatuses(address string, log zerolog.Logger) (*Statuses, error) {
	log = log.With().Str("component", "durable").Logger()
	c, err := newClient(address, log)
	return &Statuses{client: c, log: log, settled: time.Now().Add(settleTime)}, err
}

// Run assesses the clusters with f whenever a status is due, until ctx is done.
func (s *Statuses) Run(ctx context.Context, f AssessFunc) {
	defer s.client.Close()
	work(ctx, s.log, status, func() (worker.Worker, error) {
		w := worker.New(s.client, status, worker.Options{
			BackgroundActivityContext: ctx, // so that assessing stops with this program, and is tried again by the next
			WorkerStopTimeout:         5 * time.Second,
		})
		w.RegisterWorkflowWithOptions(assessLater, workflow.RegisterOptions{Name: status})
		w.RegisterActivityWithOptions(func(ctx context.Context) (store.Finding, error) {
			select {
			case <-time.After(time.Until(s.settled)):
				return f(ctx)
			case <-ctx.Done():
				return store.Finding{}, ctx.Err()
			}
		}, activity.RegisterOptions{Name: assess})
		return w, w.Start()
	})
}

func assessLater(ctx workflow.Context, due time.Time) (f store.Finding, err error) {
	if err := workflow.Sleep(ctx, due.Sub(workflow.Now(ctx))); err != nil {
		return f, err
	}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    5 * time.Minute,
		ScheduleToCloseTimeout: timeLimit,
		RetryPolicy:            &temporal.RetryPolicy{InitialInterval: 10 * time.Second, MaximumInterval: 5 * time.Minute},
	})
	err = workflow.ExecuteActivity(ctx, assess).Get(ctx, &f)
	f.At = workflow.Now(ctx)
	return f, err
}

// Schedule has the clusters assessed in so many minutes, and returns at once when that will be.
func (s *Statuses) Schedule(ctx context.Context, minutes int) (time.Time, error) {
	if minutes < 1 || minutes > maxMinutes {
		return time.Time{}, fmt.Errorf("minutes must be from 1 to %d", maxMinutes)
	}
	return s.schedule(ctx, time.Duration(minutes)*time.Minute)
}

func (s *Statuses) schedule(ctx context.Context, in time.Duration) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	due := time.Now().Add(in)
	_, err := s.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: status, TaskQueue: status, Memo: map[string]any{dueKey: due},
		WorkflowExecutionTimeout:                 in + time.Hour, // if the agent is off for longer, nobody needs it any more
		WorkflowExecutionErrorWhenAlreadyStarted: true,
	}, status, due)
	if _, running := errors.AsType[*serviceerror.WorkflowExecutionAlreadyStarted](err); running {
		return time.Time{}, errors.New("a status is already on its way, and there is only one at a time; it can be cancelled on the chat page")
	}
	return due, err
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
	readMemo(info, dueKey, &found.Due)
	run := s.client.GetWorkflow(ctx, status, info.GetExecution().GetRunId())
	switch info.GetStatus() {
	case enums.WORKFLOW_EXECUTION_STATUS_CANCELED:
		return nil, nil
	case enums.WORKFLOW_EXECUTION_STATUS_RUNNING:
		found.Waiting = time.Now().Before(found.Due)
		found.Problem = lastProblem(ctx, s.client, run)
		return found, nil
	}
	var f store.Finding
	if err := run.Get(ctx, &f); err != nil {
		found.Problem, found.Failed = short(err).Error(), true
		return found, nil
	}
	found.Finding = &f
	return found, nil
}

// Cancel takes back the status that is on its way.
func (s *Statuses) Cancel(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	return s.client.CancelWorkflow(ctx, status, "")
}
