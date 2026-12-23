package pipeline

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/agent/internal/decision"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/tracing"
)

// assumeAfter is how many retries of a decision to wait for before going on
// without it. They take about 7 seconds, longer than most hiccups.
const assumeAfter = 3

// NewDecisionQueue returns a queue, and a function that adds a warning to records and queues
// the decision about it.
func NewDecisionQueue(records *store.Store) (Queue, func(store.Resource, store.Warning) store.Record) {
	queue := newQueue(time.Second)
	return queue, func(res store.Resource, w store.Warning) store.Record {
		r := records.Add(res, w)
		queue.AddAfter(res, 5*time.Second) // one decision per burst of events
		return r
	}
}

// Decide asks model about queued records that need a verdict, and rates them by the rules,
// until ctx is done.
func Decide(ctx context.Context, queue Queue, records *store.Store, model decision.Model, rules decision.Rules, log zerolog.Logger) {
	run(ctx, queue, "decision", log, func(ctx context.Context, res store.Resource, log zerolog.Logger) error {
		r := records.Get(res)
		if !needsVerdict(r) {
			rate(records, rules, r, nil) // the problem can have started again after it was quiet
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second) // enough to wait for our limit per minute
		defer cancel()
		input, err := r.Summary(time.Now())
		if err != nil {
			return err
		}
		ctx, end := tracing.Start(trace.ContextWithRemoteSpanContext(ctx, r.Trace), tracing.Chain, "triage", res.String(), input)
		records.SetTrace(res, trace.SpanContextFromContext(ctx))
		a, err := model.Decide(ctx, input)
		if err != nil {
			end("", err)
			if r.Verdict == nil && queue.NumRequeues(res) >= assumeAfter { // so that the rules work without the model
				rate(records, rules, r, &store.Verdict{Attention: true, Ongoing: true, Assumed: true})
			}
			return err
		}
		v := store.Verdict{Attention: a.Attention(), Ongoing: a.Ongoing, Broken: a.Broken, Harm: a.Harm, Critical: a.Critical}
		rate(records, rules, r, &v)
		end(strings.TrimSpace("severity "+string(v.Severity)+" "+v.Because), nil)
		log.Info().Bool("attention", v.Attention).Bool("critical", v.Critical).Bool("on_map", r.Service != nil).Str("severity", string(v.Severity)).Str("because", v.Because).Int("count", r.Count).Msg("verdict")
		return nil
	})
}

// needsVerdict reports whether r is new, has a new reason or has doubled its count since the
// last verdict. Other repeats cost no model call.
func needsVerdict(r store.Record) bool {
	return r.Count > 0 && (r.Verdict == nil || r.Verdict.Assumed || r.Count >= 2*r.DecidedCount || len(r.Warnings) > r.DecidedReasons)
}

// rate stores v, the new verdict on decided, if there is one, with its severity. It applies the
// rules to all records in the namespace, as one more failing pod can raise the severity of the others.
func rate(records *store.Store, rules decision.Rules, decided store.Record, v *store.Verdict) {
	var judged []store.Record
	failing := 0
	for _, r := range records.List() {
		if r.Cluster != decided.Cluster || r.Namespace != decided.Namespace {
			continue
		}
		if v != nil && r.Resource == decided.Resource {
			// Failure rates lag, so a second opinion on the same problem can look better than it is.
			v.Critical = v.Critical || r.Verdict != nil && r.Verdict.Critical && r.Failing()
			r.Verdict = v
		}
		if r.Verdict == nil {
			continue
		}
		judged = append(judged, r)
		if r.Kind == "Pod" && r.Failing() {
			failing++
		}
	}
	for _, r := range judged {
		severity, because := rules.Rate(decision.Problem{
			Kind: r.Kind, Namespace: r.Namespace, Attention: r.Verdict.Attention, Failing: r.Failing(), Critical: r.Verdict.Critical, FailingPods: failing,
		})
		if r.Verdict == v {
			v.Severity, v.Because = severity, because
			records.SetVerdict(decided, *v)
		} else {
			records.SetSeverity(r.Resource, severity, because)
		}
	}
}
