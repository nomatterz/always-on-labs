package pipeline

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestFirstReflectionComesAfterAMinute(t *testing.T) {
	expectPasses(t, 1, 2*time.Minute, nil, "", 0)
}

func TestKnownWarningsStartNoReflection(t *testing.T) {
	expectPasses(t, 1, 2*time.Hour, nil, "", 0)
}

func TestKnownWarningsAreReflectedOnAgainAfterInterval(t *testing.T) {
	expectPasses(t, 2, 4*time.Hour, nil, "", 0)
}

func TestChangeWaitsForInterval(t *testing.T) {
	expectPasses(t, 1, 170*time.Minute, nil, "medium", 10*time.Minute)
}

func TestNewSevereIssueDoesNotWaitForInterval(t *testing.T) {
	expectPasses(t, 2, 15*time.Minute, nil, "high", 10*time.Minute)
}

func TestFailedReflectionIsRetriedSoonAndThenSlowly(t *testing.T) {
	// At about 1, 2, 12 and 22 minutes.
	expectPasses(t, 4, 25*time.Minute, errors.New("quota used up"), "", 0)
}

func TestNoWarningsNeedNoModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		// A model call would panic.
		go Reflect(ctx, nil, store.New(time.Hour), 3*time.Hour, nil, nil, zerolog.Nop())
		time.Sleep(5 * time.Minute)
		cancel()
		synctest.Wait()
	})
}

func TestDuePastIssuesNeedNoWarnings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		ctx, cancel := context.WithCancel(t.Context())
		go Reflect(ctx, nil, store.New(time.Hour), 3*time.Hour, func() bool { return calls == 0 }, func(context.Context, store.ReflectionInput) (store.Reflection, error) {
			calls++
			return store.Reflection{Headline: "summary"}, nil
		}, zerolog.Nop())
		time.Sleep(5 * time.Hour)
		cancel()
		synctest.Wait()
		if calls != 1 {
			t.Errorf("got %d model calls, want 1", calls)
		}
	})
}

func TestReflectionEndsWithTheLastIssue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := store.New(time.Hour)
		calls := 0
		ctx, cancel := context.WithCancel(t.Context())
		go Reflect(ctx, nil, records, 90*time.Minute, nil, func(context.Context, store.ReflectionInput) (store.Reflection, error) {
			calls++
			return store.Reflection{Headline: "summary"}, nil
		}, zerolog.Nop())
		warn := func() {
			r := records.Add(pod, store.Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
			records.SetVerdict(r, store.Verdict{Attention: true})
			time.Sleep(5 * time.Minute)
		}
		warn()
		if h := records.Health(); h.Headline == "" {
			t.Error("got no headline while there is an issue")
		}
		time.Sleep(2 * time.Hour)
		if h := records.Health(); h.Headline != "" {
			t.Errorf("got %+v, want nothing", h)
		}
		warn() // the same problem again
		cancel()
		synctest.Wait()
		if calls != 2 {
			t.Errorf("got %d model calls, want 2", calls)
		}
	})
}

func TestReflectionStartsInvestigation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := store.New(time.Hour)
		r := records.Add(pod, store.Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
		records.SetVerdict(r, store.Verdict{Attention: true})
		ctx, cancel := context.WithCancel(t.Context())
		flagged := NewQueue(time.Second)
		go Investigate(ctx, flagged, records, find, zerolog.Nop())
		go Reflect(ctx, flagged, records, 3*time.Hour, nil, func(context.Context, store.ReflectionInput) (store.Reflection, error) {
			return store.Reflection{Headline: "summary", Opinions: []store.Opinion{{ID: 0, Investigate: true}}}, nil
		}, zerolog.Nop())
		time.Sleep(5 * time.Minute)
		cancel()
		synctest.Wait()
		if records.Get(pod).Finding == nil {
			t.Error("got no finding")
		}
	})
}

func TestOpinionIsInTraceOfResource(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	otel.SetTracerProvider(provider)
	records := store.New(time.Hour)
	r := records.Add(pod, store.Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
	records.SetVerdict(r, store.Verdict{Attention: true})
	_, first := provider.Tracer("").Start(t.Context(), "triage")
	records.SetTrace(pod, first.SpanContext())
	traceOpinions(t.Context(), records.ToReflect(), []store.Opinion{{ID: 0, Reason: "why"}}, records)
	if got := spans.GetSpans(); len(got) != 1 || got[0].Parent.SpanID() != first.SpanContext().SpanID() {
		t.Errorf("got %+v, want one step below the first", got)
	}
}

// expectPasses runs Reflect for a (simulated) time on one issue that stays
// open, and counts how often the model is asked. A second issue with a
// severity starts later, unless severity is empty.
func expectPasses(t *testing.T, want int, length time.Duration, err error, severity string, later time.Duration) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		records := store.New(24 * time.Hour)
		ctx, cancel := context.WithCancel(t.Context())
		go Reflect(ctx, nil, records, 3*time.Hour, nil, func(context.Context, store.ReflectionInput) (store.Reflection, error) {
			calls++
			return store.Reflection{Headline: "summary"}, err
		}, zerolog.Nop())
		warn := func(name, severity string) {
			r := records.Add(store.Resource{Kind: "Node", Name: name}, store.Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
			records.SetVerdict(r, store.Verdict{Attention: true, Ongoing: severity == "high"})
		}
		for past := time.Duration(0); past < length; past += time.Minute {
			warn("first", "medium")
			if severity != "" && past >= later {
				warn("second", severity)
			}
			time.Sleep(time.Minute)
		}
		cancel()
		synctest.Wait()
		if calls != want {
			t.Errorf("got %d model calls, want %d", calls, want)
		}
	})
}
