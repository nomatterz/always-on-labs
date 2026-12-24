// Package durable does work in Temporal workflows, which go on when this program restarts:
// investigations and reflections after their last finished step, and a status at the time
// that a person asked for. It has all the code that talks to Temporal, and the agent works
// without it: Investigate and Reflect are the same functions that a Reasoner has.
package durable

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/propagation"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	sdklog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/nomatterz/always-on-labs/agent/internal/reasoning"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

// Kinds of workflows. Each workflow has a task queue of its own with the name of the workflow, so
// that its steps are done by the one that waits for it, and by nobody if nobody does.
const (
	investigation = "investigation"
	reflection    = "reflection"
)

const (
	timeLimit  = 15 * time.Minute // for a workflow, as its problem can be over and nobody waits for it
	reuseFor   = time.Hour        // a finding, as in the pipeline
	answerTime = 5 * time.Second  // for Temporal, before the work is done without it
	aboutKey   = "about"          // in the memo of a workflow
)

// Durable does the work of a Reasoner in workflows.
type Durable struct {
	client   client.Client
	reasoner *reasoning.Reasoner
	log      zerolog.Logger
}

// New returns a Durable for the Temporal server at address, which does not have to run yet.
func New(address string, reasoner *reasoning.Reasoner, log zerolog.Logger) (*Durable, error) {
	log = log.With().Str("component", "durable").Logger()
	c, err := newClient(address, log)
	return &Durable{client: c, reasoner: reasoner, log: log}, err
}

func newClient(address string, log zerolog.Logger) (client.Client, error) {
	return client.NewLazyClient(client.Options{HostPort: address, Logger: sdklog.NewStructuredLogger(slog.New(zerolog.NewSlogHandler(log.Level(zerolog.WarnLevel))))})
}

// start returns a running worker for the workflow with id.
func (d *Durable) start(id, kind string, run any) (worker.Worker, error) {
	steps, err := d.reasoner.Steps()
	if err != nil {
		return nil, err
	}
	w := worker.New(d.client, id, worker.Options{
		Plugins:           []worker.Plugin{steps},
		WorkerStopTimeout: 15 * time.Second, // for a paid answer of the model that is on its way
		// A workflow of another version of this program can have other steps. It fails, and
		// is started again.
		WorkflowPanicPolicy: worker.FailWorkflow,
	})
	w.RegisterWorkflowWithOptions(run, workflow.RegisterOptions{Name: kind})
	return w, w.Start()
}

// input of an investigation.
type input struct {
	store.Sent
	Trace propagation.MapCarrier // the step of the agent that it belongs to
}

func (d *Durable) investigate(ctx workflow.Context, in input) (store.Finding, error) {
	r, adk := d.reasoner.InWorkflow(ctx)
	return r.Investigate(propagation.TraceContext{}.Extract(adk, in.Trace), in.Record())
}

func (d *Durable) reflect(ctx workflow.Context, in store.ReflectionInput) (store.Reflection, error) {
	r, adk := d.reasoner.InWorkflow(ctx)
	return r.Reflect(adk, in)
}

// Investigate looks for the cause of the warnings in rec. It goes on with an investigation of
// the same warnings that was interrupted, and returns the finding of one that has just ended,
// unless a person asked.
func (d *Durable) Investigate(ctx context.Context, rec store.Record) (f store.Finding, err error) {
	var reasons string
	since := time.Now()
	for _, w := range rec.Warnings {
		reasons += w.Reason + " "
		if !rec.Requested && w.FirstSeen.Before(since) {
			since = w.FirstSeen
		}
	}
	in := input{store.Send(rec), propagation.MapCarrier{}}
	propagation.TraceContext{}.Inject(ctx, in.Trace)
	id := investigation + "/" + rec.Resource.Group().String()
	run, err := d.startOrJoin(ctx, investigation, id, reasons, since, in)
	if err != nil {
		d.log.Warn().Err(err).Msg("Temporal does not answer, investigating without it")
		return d.reasoner.Investigate(ctx, rec)
	}
	return f, d.finish(ctx, run, investigation, d.investigate, &f)
}

// Reflect organizes the memory and says what matters most now. It goes on with a pass over the
// same issues that was interrupted.
func (d *Durable) Reflect(ctx context.Context, in store.ReflectionInput) (r store.Reflection, err error) {
	var issues string // in this order, as the result refers to it
	for _, i := range in.Issues {
		issues += fmt.Sprintln(i.Cluster, i.Namespace, i.Kind, i.Name, i.Severity, i.Reasons)
	}
	run, err := d.startOrJoin(ctx, reflection, reflection, issues, time.Now(), in)
	if err != nil {
		d.log.Warn().Err(err).Msg("Temporal does not answer, reflecting without it")
		return d.reasoner.Reflect(ctx, in)
	}
	return r, d.finish(ctx, run, reflection, d.reflect, &r)
}

// startOrJoin returns the workflow with id if it is about the same, and still runs or has
// succeeded since then. Otherwise it starts a new one.
func (d *Durable) startOrJoin(ctx context.Context, kind, id, about string, since time.Time, in any) (client.WorkflowRun, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	last, err := d.client.DescribeWorkflow(ctx, id, "")
	if _, notFound := errors.AsType[*serviceerror.NotFound](err); err != nil && !notFound {
		return nil, err
	}
	if err == nil {
		info := last.RawResponse.GetWorkflowExecutionInfo()
		var lastAbout string
		readMemo(info, aboutKey, &lastAbout)
		ended := info.GetCloseTime().AsTime()
		if lastAbout == about && (info.GetStatus() == enums.WORKFLOW_EXECUTION_STATUS_RUNNING ||
			info.GetStatus() == enums.WORKFLOW_EXECUTION_STATUS_COMPLETED && ended.After(since) && time.Since(ended) < reuseFor) {
			d.log.Info().Str("workflow", id).Stringer("status", info.GetStatus()).Msg("found one from before")
			return d.client.GetWorkflow(ctx, id, info.GetExecution().GetRunId()), nil
		}
	}
	return d.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: id, TaskQueue: id, WorkflowExecutionTimeout: timeLimit, Memo: map[string]any{aboutKey: about},
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_TERMINATE_EXISTING, // it is about something else
	}, kind, in)
}

// finish does the steps of run and stores its result. If ctx ends first, the workflow keeps what is
// done, and the next one to finish it goes on from there.
func (d *Durable) finish(ctx context.Context, run client.WorkflowRun, kind string, f, result any) error {
	w, err := d.start(run.GetID(), kind, f)
	if err != nil {
		return err
	}
	defer w.Stop()
	err = run.Get(ctx, result)
	if ctx.Err() != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answerTime)
		defer cancel()
		problem := lastProblem(ctx, d.client, run)
		if problem != "" {
			problem = ": " + problem
		}
		return errors.New("not finished yet, the next try goes on with it" + problem)
	}
	return short(err)
}

// short returns the error of a workflow without its ids.
func short(err error) error {
	if failed, ok := errors.AsType[*temporal.ApplicationError](err); ok {
		return errors.New(failed.Message())
	}
	return err
}

// readMemo stores a value in the memo of a workflow in into, or nothing if it is not there.
func readMemo(info *workflowpb.WorkflowExecutionInfo, key string, into any) {
	if value := info.GetMemo().GetFields()[key]; value != nil {
		_ = converter.GetDefaultDataConverter().FromPayload(value, into) // only this package writes it
	}
}

// lastProblem returns why the step that run waits for has failed so far, if it has.
func lastProblem(ctx context.Context, c client.Client, run client.WorkflowRun) (problem string) {
	if now, err := c.DescribeWorkflow(ctx, run.GetID(), run.GetRunID()); err == nil {
		for _, step := range now.RawResponse.GetPendingActivities() {
			if message := step.GetLastFailure().GetMessage(); message != "" {
				problem = message
			}
		}
	}
	return problem
}
