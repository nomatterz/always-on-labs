package pipeline

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/client-go/kubernetes"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

// NewInvestigationQueue returns a queue that gets each issue that changes in records.
func NewInvestigationQueue(records *store.Store) Queue {
	queue := newQueue(30 * time.Second) // investigations cost more, so retry later
	records.OnChange = func(group store.Resource) {
		if queue.NumRequeues(group) == 0 { // else a retry is already planned
			queue.AddAfter(group, 5*time.Second) // so that one finding can cover more copies
		}
	}
	return queue
}

// why returns why to investigate r, or "" to leave that to a person.
func why(r store.Record) string {
	switch {
	case r.Requested:
		return "a person asked for it"
	case r.Verdict.Severity == decision.High && r.Resolved.IsZero():
		return "the severity is high: " + r.Verdict.Because
	}
	return ""
}

// InvestigateFunc looks for the cause of the warnings in a record.
type InvestigateFunc func(context.Context, store.Record) (store.Finding, error)

// Investigate has queued issues investigated until ctx is done, if they are of high severity
// or a person asked for it, and once for the same warnings. One finding covers all copies of a pod.
// Unasked, it leaves out what is over by now, such as a pod that was deleted before the agent
// started. The clients are by cluster.
func Investigate(ctx context.Context, queue Queue, records *store.Store, clients map[string]kubernetes.Interface, investigate InvestigateFunc, log zerolog.Logger) {
	run(ctx, queue, "reasoning", log, func(ctx context.Context, group store.Resource, log zerolog.Logger) error {
		for {
			r, ok := next(records, group)
			if !ok {
				return nil
			}
			if client := clients[r.Cluster]; client != nil && !r.Requested {
				if check(ctx, client, records, r, log) {
					continue
				}
			}
			ctx := trace.ContextWithRemoteSpanContext(ctx, r.Trace)
			f, err := within(ctx, 5*time.Minute, func(ctx context.Context) (store.Finding, error) { return investigate(ctx, r) })
			if err != nil {
				records.SetFailure(group, err)
				return err
			}
			f.Source, f.Why, f.At = r.Name, why(r), time.Now()
			records.SetFinding(r, f)
			log.Info().Str("investigated", r.Name).Int("tool_calls", len(f.ToolCalls)).Bool("limit_reached", f.LimitReached).Msg("finding")
			log.Debug().Str("text", f.Text).Strs("tools", f.ToolCalls).Msg("finding details")
		}
	})
}

// next returns the copy in group to investigate: of those with a warning reason that was not
// investigated yet, the one with the most reasons, and then with the latest warning, as the
// others can be gone. A copy that the finding on another one covers gets that finding instead.
func next(records *store.Store, group store.Resource) (next store.Record, ok bool) {
	copies := records.Copies(group)
	for _, r := range copies {
		if r.Verdict == nil || !r.Uninvestigated() {
			continue
		}
		if f := sharedFinding(r, copies); f != nil {
			records.SetFinding(r, *f)
		} else if why(r) != "" && cmp.Or(cmp.Compare(len(r.Warnings), len(next.Warnings)), r.LastSeen().Compare(next.LastSeen())) > 0 {
			next, ok = r, true
		}
	}
	return next, ok
}

// sharedFinding returns a finding from the last hour on one of the copies that had all the
// reasons of r, or nil. A finding without text helps nobody.
func sharedFinding(r store.Record, copies []store.Record) *store.Finding {
	for _, other := range copies {
		if other.Finding == nil || other.Finding.Text == "" || time.Since(other.Finding.At) > time.Hour {
			continue
		}
		investigated := other.Warnings[:other.InvestigatedReasons]
		if !slices.ContainsFunc(r.Warnings, func(w store.Warning) bool {
			return !slices.ContainsFunc(investigated, func(i store.Warning) bool { return i.Reason == w.Reason })
		}) {
			return other.Finding
		}
	}
	return nil
}
