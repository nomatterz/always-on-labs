package jobs

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
)

var record = store.Record{
	Resource: store.Resource{Cluster: "lab", Namespace: "shop", Kind: "Pod", Name: "cart-1"},
	Warnings: []store.Warning{{Reason: "BackOff", Count: 3}},
	Facts:    []string{"ran image 1 before"}, Earlier: []string{"failed yesterday"}, Dependencies: []string{"valkey is down"},
}

func TestReasonerGetsWholeContextOfRecord(t *testing.T) {
	var got string
	q := start(t, &sandbox{}, Worker{Investigate: func(_ context.Context, r store.Record) (store.Finding, error) {
		got, _ = r.Summary()
		return store.Finding{}, nil
	}})
	if _, err := q.Investigate(deadline(t), record); err != nil {
		t.Fatal(err)
	}
	if want, _ := record.Summary(); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestFindingComesBack(t *testing.T) {
	q := start(t, &sandbox{}, Worker{Investigate: find})
	if f, err := q.Investigate(deadline(t), record); err != nil || f.Text != "found" {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestErrorOfReasonerComesBack(t *testing.T) {
	q := start(t, &sandbox{}, Worker{Investigate: func(context.Context, store.Record) (store.Finding, error) {
		return store.Finding{}, errors.New("model is busy")
	}})
	if _, err := q.Investigate(deadline(t), record); err == nil || err.Error() != "model is busy" {
		t.Errorf("got %v", err)
	}
}

func TestIssuesAreReflectedOn(t *testing.T) {
	q := start(t, &sandbox{}, Worker{Reflect: func(_ context.Context, issues []store.Issue, _ []store.Note) (store.Reflection, error) {
		return store.Reflection{Summary: issues[0].Name}, nil
	}})
	if r, err := q.Reflect(deadline(t), []store.Issue{{Name: "cart"}}, nil); err != nil || r.Summary != "cart" {
		t.Errorf("got %+v, %v", r, err)
	}
}

func TestReasonerContinuesTrace(t *testing.T) {
	want := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	var got trace.TraceID
	q := start(t, &sandbox{}, Worker{Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
		got = trace.SpanContextFromContext(ctx).TraceID()
		return store.Finding{}, nil
	}})
	if _, err := q.Investigate(trace.ContextWithSpanContext(deadline(t), want), record); err != nil {
		t.Fatal(err)
	}
	if got != want.TraceID() {
		t.Errorf("got trace %s", got)
	}
}

func TestWatcherCountsRequestsOfReasoner(t *testing.T) {
	counter := &usage.Counter{}
	q := start(t, &sandbox{}, Worker{Usage: counter, Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
		return store.Finding{}, counter.Request(ctx, "model")
	}})
	for range 2 {
		if _, err := q.Investigate(deadline(t), record); err != nil {
			t.Fatal(err)
		}
	}
	if n := q.usage.Today()["model"].Requests; n != 2 {
		t.Errorf("counted %d requests", n)
	}
}

func TestWrongTokenGetsNoJob(t *testing.T) {
	w := httptest.NewRecorder()
	NewQueue("secret", nil, nil, 0, zerolog.Nop()).Handler().ServeHTTP(w, httptest.NewRequest("GET", nextPath, nil))
	if w.Code != 401 {
		t.Errorf("got status %d", w.Code)
	}
}

func TestSandboxIsResumedForJob(t *testing.T) {
	s := &sandbox{}
	q := start(t, s, Worker{Investigate: find})
	if _, err := q.Investigate(deadline(t), record); err != nil {
		t.Fatal(err)
	}
	if got := s.list(); !slices.Equal(got, []string{"resume"}) {
		t.Errorf("got %v", got)
	}
}

func TestSandboxIsSuspendedWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, time.Minute, zerolog.Nop())
		use(q)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := s.list(); !slices.Equal(got, []string{"suspend"}) {
			t.Errorf("got %v", got)
		}
	})
}

func TestSandboxIsNotSuspendedSoonAfterLastJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, time.Minute, zerolog.Nop())
		use(q)
		time.Sleep(30 * time.Second)
		use(q)
		time.Sleep(45 * time.Second)
		synctest.Wait()
		got := s.list()
		time.Sleep(time.Minute) // let the timers end
		if len(got) > 0 {
			t.Errorf("got %v", got)
		}
	})
}

func TestSilentSandboxIsSuspended(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, time.Hour, zerolog.Nop())
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, err := q.Investigate(ctx, record)
		if got := s.list(); err == nil || !slices.Equal(got, []string{"resume", "suspend"}) {
			t.Errorf("got %v, %v", got, err)
		}
		time.Sleep(time.Hour) // let the timer end
	})
}

func TestTaskNeedsAtespace(t *testing.T) {
	if _, err := NewAXTask("localhost:1", "agent"); err == nil {
		t.Error("got no error")
	}
}

// use does what a job does at its end.
func use(q *Queue) {
	q.turn <- struct{}{}
	q.suspendLater()
	<-q.turn
}

type sandbox struct {
	mu    sync.Mutex
	calls []string
}

func (s *sandbox) add(call string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
	return nil
}

func (s *sandbox) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func (s *sandbox) Resume(context.Context) error  { return s.add("resume") }
func (s *sandbox) Suspend(context.Context) error { return s.add("suspend") }

// start returns the queue of a watcher for which w works.
func start(t *testing.T, s Sandbox, w Worker) *Queue {
	t.Helper()
	q := NewQueue("secret", &usage.Counter{}, s, time.Hour, zerolog.Nop())
	server := httptest.NewServer(q.Handler())
	t.Cleanup(server.Close)
	w.WatcherURL, w.Token, w.Log = server.URL, "secret", zerolog.Nop()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	return q
}

func deadline(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func find(context.Context, store.Record) (store.Finding, error) {
	return store.Finding{Text: "found"}, nil
}
