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
	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

var pod = store.Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: "web"}

// critical makes ongoing problems of pod severe.
var critical = decision.Rules{CriticalNamespaces: []string{pod.Namespace}, FailingPods: 5}

type modelFunc func(context.Context, string) (decision.Answers, error)

func (f modelFunc) Decide(ctx context.Context, input string) (decision.Answers, error) {
	return f(ctx, input)
}

func TestVerdictIsStoredOnRecord(t *testing.T) {
	got := verdictFrom(t, func(context.Context, string) (decision.Answers, error) {
		return decision.Answers{Ongoing: true, Broken: true}, nil
	})
	if got == nil || !got.Attention || !got.Ongoing {
		t.Errorf("got verdict %+v", got)
	}
}

func TestFailedDecisionIsRetried(t *testing.T) {
	calls := 0
	got := verdictFrom(t, func(context.Context, string) (decision.Answers, error) {
		if calls++; calls < 3 {
			return decision.Answers{}, errors.New("model is down")
		}
		return decision.Answers{}, nil
	})
	if got == nil {
		t.Errorf("no verdict after %d calls", calls)
	}
}

func TestSevereRecordIsInvestigatedWithoutDecisionModel(t *testing.T) {
	r := triage(t, func(context.Context, string) (decision.Answers, error) {
		return decision.Answers{}, errors.New("model is down")
	}, find)
	if r.Finding == nil {
		t.Error("got no finding")
	}
}

func TestLateDecisionReplacesAssumption(t *testing.T) {
	calls := 0
	got := verdictFrom(t, func(context.Context, string) (decision.Answers, error) {
		if calls++; calls < 6 {
			return decision.Answers{}, errors.New("model is down")
		}
		return decision.Answers{}, nil
	})
	if got == nil || got.Assumed || got.Attention {
		t.Errorf("got verdict %+v, want the one of the model", got)
	}
}

func TestDecisionOnDroppedRecordIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records, queue := store.New(time.Hour), newQueue(time.Second)
		records.Add(pod, store.Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()})
		time.Sleep(2 * time.Hour)
		queue.Add(pod)
		ctx, cancel := context.WithCancel(t.Context())
		Decide(ctx, queue, records, modelFunc(func(context.Context, string) (decision.Answers, error) {
			records.Add(store.Resource{Name: "new"}, store.Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()}) // drops the old one
			cancel()
			return decision.Answers{}, nil
		}), critical, zerolog.Nop())
		if r := records.Get(pod); r.Count != 0 {
			t.Errorf("got record %+v, want none", r)
		}
	})
}

func TestSevereRecordIsInvestigatedAtOnce(t *testing.T) {
	if got := findingAfter(t, decision.Answers{Ongoing: true, Broken: true}); got == nil {
		t.Error("got no finding")
	}
}

func TestInvestigationContinuesTraceOfDecision(t *testing.T) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	var decided, investigated trace.TraceID
	triage(t, func(ctx context.Context, _ string) (decision.Answers, error) {
		decided = trace.SpanContextFromContext(ctx).TraceID()
		return decision.Answers{Ongoing: true, Broken: true}, nil
	}, func(ctx context.Context, _ store.Record) (store.Finding, error) {
		investigated = trace.SpanContextFromContext(ctx).TraceID()
		return store.Finding{}, nil
	})
	if !decided.IsValid() || investigated != decided {
		t.Errorf("got trace %v, want %v", investigated, decided)
	}
}

func TestLaterDecisionContinuesTraceOfFirst(t *testing.T) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	var traces []trace.TraceID
	triage(t, func(ctx context.Context, _ string) (decision.Answers, error) {
		traces = append(traces, trace.SpanContextFromContext(ctx).TraceID())
		if len(traces) == 1 {
			return decision.Answers{}, errors.New("model is down")
		}
		return decision.Answers{}, nil
	}, find)
	if len(traces) != 2 || traces[0] != traces[1] {
		t.Errorf("got traces %v, want the same one twice", traces)
	}
}

func TestLessSevereRecordIsLeftToAPerson(t *testing.T) {
	if got := findingAfter(t, decision.Answers{Harm: true}); got != nil {
		t.Errorf("got finding %+v", got)
	}
}

func TestRequestedRecordIsInvestigated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := store.New(time.Hour)
		records.SetVerdict(records.Add(pod, store.Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()}), store.Verdict{})
		ctx, cancel := context.WithCancel(t.Context())
		go Investigate(ctx, NewInvestigationQueue(records), records, nil, find, zerolog.Nop())
		records.Request(pod)
		time.Sleep(time.Minute)
		cancel()
		synctest.Wait()
		if records.Get(pod).Finding == nil {
			t.Error("got no finding")
		}
	})
}

func TestUnflaggedRecordIsNotInvestigated(t *testing.T) {
	if got := findingAfter(t, decision.Answers{}); got != nil {
		t.Errorf("got finding %+v", got)
	}
}

func TestFailedInvestigationIsExplained(t *testing.T) {
	r := triage(t, flag, func(context.Context, store.Record) (store.Finding, error) {
		return store.Finding{}, errors.New("model is down")
	})
	if r.Failure != "model is down" {
		t.Errorf("got failure %q", r.Failure)
	}
}

func TestFindingClearsEarlierFailure(t *testing.T) {
	calls := 0
	r := triage(t, flag, func(context.Context, store.Record) (store.Finding, error) {
		if calls++; calls < 3 {
			return store.Finding{}, errors.New("model is down")
		}
		return store.Finding{Text: "cause"}, nil
	})
	if r.Failure != "" {
		t.Errorf("got failure %q", r.Failure)
	}
}

func TestSevereProblemThatResumesIsInvestigated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records, queue := store.New(time.Hour), newQueue(time.Second)
		investigations := NewInvestigationQueue(records)
		ctx, cancel := context.WithCancel(t.Context())
		go Decide(ctx, queue, records, modelFunc(flag), critical, zerolog.Nop())
		go Investigate(ctx, investigations, records, nil, find, zerolog.Nop())
		warn := func(count int, ago time.Duration) store.Record {
			records.Add(pod, store.Warning{Reason: "BackOff", Count: count, LastSeen: time.Now().Add(-ago)})
			queue.Add(pod)
			time.Sleep(time.Minute)
			return records.Get(pod)
		}
		if r := warn(20, 16*time.Minute); r.Verdict.Severity != decision.Medium || r.Finding != nil {
			t.Errorf("got %+v while quiet, want medium and no finding", r.Verdict)
		}
		if r := warn(1, 0); r.Verdict.Severity != decision.High || r.Finding == nil {
			t.Errorf("got %+v and finding %v, want high and a finding", r.Verdict, r.Finding)
		}
		cancel()
		synctest.Wait()
	})
}

func TestStuckWorkIsAbandoned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, err := within(t.Context(), time.Minute, func(context.Context) (int, error) {
			time.Sleep(time.Hour) // ignores its context
			return 1, nil
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got error %v", err)
		}
		time.Sleep(time.Hour) // until the work has ended
	})
}

func flag(context.Context, string) (decision.Answers, error) {
	return decision.Answers{Ongoing: true, Broken: true}, nil
}

func find(context.Context, store.Record) (store.Finding, error) {
	return store.Finding{Text: "cause"}, nil
}

func findingAfter(t *testing.T, v decision.Answers) *store.Finding {
	t.Helper()
	return triage(t, func(context.Context, string) (decision.Answers, error) { return v, nil }, find).Finding
}

func verdictFrom(t *testing.T, decide modelFunc) *store.Verdict {
	t.Helper()
	return triage(t, decide, find).Verdict
}

func TestCopiesOfPodAreInvestigatedOnce(t *testing.T) {
	calls := 0
	triage(t, flag, func(context.Context, store.Record) (store.Finding, error) {
		calls++
		return store.Finding{Text: "cause"}, nil
	}, "db-0", "db-1", "db-2")
	if calls != 1 {
		t.Errorf("got %d investigations, want 1", calls)
	}
}

// triage runs both stages for three (simulated) minutes on one warning about each
// of these pods in a critical namespace, or about pod if there are none. It returns the record of pod.
func triage(t *testing.T, decide modelFunc, investigate func(context.Context, store.Record) (store.Finding, error), names ...string) store.Record {
	t.Helper()
	records := store.New(time.Hour)
	if len(names) == 0 {
		names = []string{pod.Name}
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		queue, investigations := newQueue(time.Second), NewInvestigationQueue(records)
		for _, name := range names {
			p := pod
			p.Name = name
			records.Add(p, store.Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()})
			queue.Add(p)
		}
		go Decide(ctx, queue, records, decide, critical, zerolog.Nop())
		go Investigate(ctx, investigations, records, nil, investigate, zerolog.Nop())
		time.Sleep(3 * time.Minute)
		cancel()
		synctest.Wait()
	})
	return records.Get(pod)
}
