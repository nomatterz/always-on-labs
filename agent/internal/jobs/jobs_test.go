package jobs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

var record = store.Record{
	Resource: store.Resource{Cluster: "lab", Namespace: "shop", Kind: "Pod", Name: "cart-1"},
	Warnings: []store.Warning{{Reason: "BackOff", Count: 3}},
	Facts:    []string{"ran image 1 before"}, Earlier: []string{"failed yesterday"}, Dependencies: []string{"valkey is down"},
}

func TestReasonerGetsWholeContextOfRecord(t *testing.T) {
	var got string
	q := start(t, &sandbox{}, Worker{Investigate: func(_ context.Context, r store.Record) (store.Finding, error) {
		got, _ = r.Summary(time.Time{})
		return store.Finding{}, nil
	}})
	if _, err := q.Investigate(deadline(t), record); err != nil {
		t.Fatal(err)
	}
	if want, _ := record.Summary(time.Time{}); got != want {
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
	q := start(t, &sandbox{}, Worker{Reflect: func(_ context.Context, in store.ReflectionInput) (store.Reflection, error) {
		return store.Reflection{Headline: in.Issues[0].Name}, nil
	}})
	if r, err := q.Reflect(deadline(t), store.ReflectionInput{Issues: []store.Issue{{Name: "cart"}}}); err != nil || r.Headline != "cart" {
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
	NewQueue("secret", nil, nil, nil, 0, zerolog.Nop()).Handler(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", nextPath+chat, nil))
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

func TestReflectionLeavesInvestigatorAsleep(t *testing.T) {
	s := &sandbox{}
	q := start(t, s, Worker{Reflect: func(context.Context, store.ReflectionInput) (store.Reflection, error) {
		return store.Reflection{}, nil
	}})
	if _, err := q.Reflect(deadline(t), store.ReflectionInput{}); err != nil {
		t.Fatal(err)
	}
	if got := s.list(); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestSandboxIsSuspendedWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, &sandbox{}, time.Minute, zerolog.Nop())
		use(q)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := s.list(); !slices.Equal(got, []string{"resume", "suspend"}) {
			t.Errorf("got %v", got)
		}
	})
}

func TestSandboxIsNotSuspendedSoonAfterLastJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, &sandbox{}, time.Minute, zerolog.Nop())
		use(q)
		time.Sleep(30 * time.Second)
		use(q)
		time.Sleep(45 * time.Second)
		synctest.Wait()
		got := s.list()
		time.Sleep(time.Minute) // let the timers end
		if slices.Contains(got, "suspend") {
			t.Errorf("got %v", got)
		}
	})
}

func TestSilentSandboxIsSuspended(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, &sandbox{}, time.Hour, zerolog.Nop())
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, err := q.Investigate(ctx, record)
		if got := s.list(); err == nil || !slices.Equal(got, []string{"resume", "suspend"}) {
			t.Errorf("got %v, %v", got, err)
		}
		time.Sleep(time.Hour) // let the timer end
	})
}

func TestSandboxIsNotSuspendedDuringOtherJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &sandbox{}
		q := NewQueue("", nil, s, &sandbox{}, time.Minute, zerolog.Nop())
		_ = q.investigator.resume(t.Context()) // a long job
		use(q)
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := s.list(); slices.Contains(got, "suspend") {
			t.Errorf("got %v", got)
		}
	})
}

func TestChatIsAnswered(t *testing.T) {
	q := start(t, &sandbox{}, Worker{Answer: func(_ context.Context, clusters []string, rec *store.Record, messages []string, _ func(string, string)) (store.Finding, error) {
		return store.Finding{Text: clusters[0] + " " + rec.Resource.Name + " " + messages[0]}, nil
	}})
	q.Clusters = []string{"lab"}
	if f, err := q.Answer(deadline(t), &record, []string{"why?"}, nil); err != nil || f.Text != "lab cart-1 why?" {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestChatShowsUnfinishedAnswer(t *testing.T) {
	q := start(t, &sandbox{}, Worker{Answer: func(_ context.Context, _ []string, _ *store.Record, _ []string, progress func(string, string)) (store.Finding, error) {
		progress("", "pods_get")
		progress("half", "")
		return store.Finding{}, nil
	}})
	var got []string
	if _, err := q.Answer(deadline(t), nil, []string{"why?"}, func(text, toolCall string) { got = append(got, text+toolCall) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"pods_get", "half"}) {
		t.Errorf("got %v", got)
	}
}

func TestChatDoesNotWaitForInvestigation(t *testing.T) {
	investigating, answered := make(chan struct{}), make(chan struct{})
	q := start(t, &sandbox{}, Worker{
		Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
			close(investigating)
			select {
			case <-answered:
			case <-ctx.Done():
			}
			return store.Finding{}, ctx.Err()
		},
		Answer: func(context.Context, []string, *store.Record, []string, func(string, string)) (store.Finding, error) {
			return store.Finding{}, nil
		},
	})
	done := make(chan error)
	go func() {
		_, err := q.Investigate(deadline(t), record)
		done <- err
	}()
	<-investigating
	if _, err := q.Answer(deadline(t), nil, []string{"why?"}, nil); err != nil {
		t.Error(err)
	}
	close(answered)
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestReasonerStopsWhenUserLeaves(t *testing.T) {
	ctx, leave := context.WithCancel(deadline(t))
	stopped := make(chan struct{})
	q := start(t, &sandbox{}, Worker{Answer: func(ctx context.Context, _ []string, _ *store.Record, _ []string, progress func(string, string)) (store.Finding, error) {
		defer close(stopped)
		for ctx.Err() == nil {
			progress("more", "")
		}
		return store.Finding{}, ctx.Err()
	}})
	_, _ = q.Answer(ctx, nil, []string{"why?"}, func(string, string) { leave() })
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("it goes on")
	}
}

func TestReasonerStopsWhenWatcherStops(t *testing.T) {
	ctx, stop := context.WithCancel(deadline(t))
	stopped := make(chan struct{})
	q := start(t, &sandbox{}, Worker{Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
		stop()
		<-ctx.Done()
		close(stopped)
		return store.Finding{}, ctx.Err()
	}})
	_, _ = q.Investigate(ctx, record)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("it goes on")
	}
}

func TestRequestsOfParallelJobsCountOnce(t *testing.T) {
	counter := &usage.Counter{}
	r := &reported{counter: counter}
	watcher := &usage.Counter{}
	r.begin(watcher.Today())
	_ = counter.Request(t.Context(), "model")
	r.begin(watcher.Today())
	_ = counter.Request(t.Context(), "model")
	watcher.Add(r.end())
	watcher.Add(r.end())
	if n := watcher.Today()["model"].Requests; n != 2 {
		t.Errorf("counted %d requests", n)
	}
}

func TestReasonerReachesToolsOfWatcher(t *testing.T) {
	req := httptest.NewRequest("POST", ToolsPath, nil)
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	tools := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	NewQueue("secret", nil, nil, nil, 0, zerolog.Nop()).Handler(tools).ServeHTTP(w, req)
	if w.Code != http.StatusTeapot {
		t.Errorf("got status %d", w.Code)
	}
}

func TestTaskNeedsAtespace(t *testing.T) {
	if _, err := NewAXTask("localhost:1", "agent"); err == nil {
		t.Error("got no error")
	}
}

// use does what a job does with the sandbox.
func use(q *Queue) {
	_ = q.investigator.resume(context.Background())
	q.investigator.release(false)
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
	q := NewQueue("secret", &usage.Counter{}, s, &sandbox{}, time.Hour, zerolog.Nop())
	server := httptest.NewServer(q.Handler(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	w.WatcherURL, w.Token, w.Lanes, w.Log = server.URL, "secret", Lanes, zerolog.Nop()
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

func TestRequestsBetweenJobsAreReported(t *testing.T) {
	r := &reported{counter: &usage.Counter{}}
	r.begin(nil)
	r.end()
	if err := r.counter.Request(t.Context(), "m"); err != nil { // by a workflow that goes on
		t.Fatal(err)
	}
	r.begin(nil)
	before, after := r.end()
	if got := after["m"].Requests - before["m"].Requests; got != 1 {
		t.Errorf("reported %d requests, want 1", got)
	}
}
