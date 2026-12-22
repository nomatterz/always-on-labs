// Package pipeline decides what happens when: it has new warnings judged by the decision
// model, serious problems investigated, and the reflection loop run on schedule.
package pipeline

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/client-go/util/workqueue"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/tracing"
)

// assumeAfter is how many retries of a decision to wait for before going on
// without it. They take about 7 seconds, longer than most hiccups.
const assumeAfter = 3

// Queue holds resources whose record needs work.
type Queue = workqueue.TypedRateLimitingInterface[store.Resource]

// NewQueue returns a queue that retries failed work after minDelay to 5min.
func NewQueue(minDelay time.Duration) Queue {
	return workqueue.NewTypedRateLimitingQueue(
		workqueue.NewTypedItemExponentialFailureRateLimiter[store.Resource](minDelay, 5*time.Minute))
}

// Decide asks model about queued records that need a verdict, and queues the
// groups of the flagged ones in flagged, where Investigate picks the urgent ones. It runs until ctx is done.
func Decide(ctx context.Context, queue, flagged Queue, records *store.Store, model decision.Model, log zerolog.Logger) {
	run(ctx, queue, "decision", log, func(ctx context.Context, res store.Resource, log zerolog.Logger) error {
		for _, group := range records.Rate(res) {
			queueGroup(flagged, group)
		}
		r := records.Get(res)
		if r.NeedsVerdict() {
			ctx, cancel := context.WithTimeout(ctx, 90*time.Second) // enough to wait for our limit per minute
			defer cancel()
			input, err := r.Summary()
			if err != nil {
				return err
			}
			ctx, end := tracing.Start(trace.ContextWithRemoteSpanContext(ctx, r.Trace), tracing.Chain, "triage", res.String(), input)
			records.SetTrace(res, trace.SpanContextFromContext(ctx))
			a, err := model.Decide(ctx, input)
			if err != nil {
				end("", err)
				if queue.NumRequeues(res) >= assumeAfter {
					for _, group := range records.Assume(res) {
						queueGroup(flagged, group)
					}
				}
				return err
			}
			v := store.Verdict{Attention: a.Attention(), Ongoing: a.Ongoing, Broken: a.Broken, Harm: a.Harm, Critical: a.Critical}
			for _, group := range records.SetVerdict(r, v) {
				queueGroup(flagged, group)
			}
			if latest := records.Get(res).Verdict; latest != nil { // else the record was dropped in the meantime
				v = *latest
			}
			end(strings.TrimSpace("severity "+string(v.Severity)+" "+v.Because), nil)
			log.Info().Bool("attention", v.Attention).Bool("critical", v.Critical).Bool("on_map", r.Service != nil).Str("severity", string(v.Severity)).Str("because", v.Because).Int("count", r.Count).Msg("verdict")
		}
		if v := records.Get(res).Verdict; v != nil && v.Attention {
			queueGroup(flagged, res.Group()) // at least to share the finding of another copy
		}
		return nil
	})
}

func queueGroup(flagged Queue, group store.Resource) {
	if flagged.NumRequeues(group) == 0 { // else a retry is already planned
		flagged.AddAfter(group, 5*time.Second) // so that one finding can cover more copies
	}
}

// InvestigateFunc looks for the cause of the warnings in a record.
type InvestigateFunc func(context.Context, store.Record) (store.Finding, error)

// Investigate has queued groups investigated until ctx is done. One finding
// covers all copies of a pod with the same warnings.
func Investigate(ctx context.Context, flagged Queue, records *store.Store, investigate InvestigateFunc, log zerolog.Logger) {
	run(ctx, flagged, "reasoning", log, func(ctx context.Context, group store.Resource, log zerolog.Logger) error {
		for {
			r, ok := records.NextToInvestigate(group)
			if !ok {
				return nil
			}
			ctx := trace.ContextWithRemoteSpanContext(ctx, r.Trace)
			f, err := within(ctx, 5*time.Minute, func(ctx context.Context) (store.Finding, error) { return investigate(ctx, r) })
			if err != nil {
				records.SetFailure(group, err)
				return err
			}
			records.SetFinding(r, f)
			log.Info().Str("investigated", r.Name).Int("tool_calls", len(f.ToolCalls)).Bool("limit_reached", f.LimitReached).Msg("finding")
			log.Debug().Str("text", f.Text).Strs("tools", f.ToolCalls).Msg("finding details")
		}
	})
}

// within returns the result of work, or an error after limit even if work ignores
// its ctx, because one stuck library call must not stop the agent for good.
//
// shortcut: work that never ends keeps its goroutine, restart the agent if they pile up.
func within[T any](ctx context.Context, limit time.Duration, work func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := work(ctx)
		done <- result{value, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}

// run calls work for each queued resource, one at a time, and retries failures.
func run(ctx context.Context, queue Queue, component string, log zerolog.Logger, work func(context.Context, store.Resource, zerolog.Logger) error) {
	defer context.AfterFunc(ctx, queue.ShutDown)()
	for {
		res, shutdown := queue.Get()
		if shutdown || ctx.Err() != nil {
			return
		}
		log := log.With().Str("component", component).Str("cluster", res.Cluster).
			Str("namespace", res.Namespace).Str("kind", res.Kind).Str("name", res.Name).Logger()
		if err := work(ctx, res, log); err != nil {
			log.Warn().Err(err).Msg("failed, will retry")
			queue.AddRateLimited(res)
		} else {
			queue.Forget(res)
		}
		queue.Done(res)
	}
}
