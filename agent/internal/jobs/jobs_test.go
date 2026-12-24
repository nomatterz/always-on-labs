package jobs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/agent/internal/sandbox"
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
	q := start(t, Worker{Investigate: func(_ context.Context, r store.Record) (store.Finding, error) {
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
	q := start(t, Worker{Investigate: find})
	if f, err := q.Investigate(deadline(t), record); err != nil || f.Text != "found" {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestErrorOfReasonerComesBack(t *testing.T) {
	q := start(t, Worker{Investigate: func(context.Context, store.Record) (store.Finding, error) {
		return store.Finding{}, errors.New("model is busy")
	}})
	if _, err := q.Investigate(deadline(t), record); err == nil || err.Error() != "model is busy" {
		t.Errorf("got %v", err)
	}
}

func TestIssuesAreReflectedOn(t *testing.T) {
	q := start(t, Worker{Reflect: func(_ context.Context, in store.ReflectionInput) (store.Reflection, error) {
		return store.Reflection{Headline: in.Issues[0].Name}, nil
	}})
	if r, err := q.Reflect(deadline(t), store.ReflectionInput{Issues: []store.Issue{{Name: "cart"}}}); err != nil || r.Headline != "cart" {
		t.Errorf("got %+v, %v", r, err)
	}
}

func TestReasonerContinuesTrace(t *testing.T) {
	want := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	var got trace.TraceID
	q := start(t, Worker{Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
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
	q := start(t, Worker{Usage: counter, Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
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
	newQueue("secret", nil).Handler(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", nextPath+"any", nil))
	if w.Code != 401 {
		t.Errorf("got status %d", w.Code)
	}
}

func TestUnknownLaneGetsNoJob(t *testing.T) {
	req := httptest.NewRequest("GET", nextPath+"any", nil)
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	newQueue("secret", nil).Handler(http.NotFoundHandler()).ServeHTTP(w, req)
	if w.Code != 404 {
		t.Errorf("got status %d", w.Code)
	}
}

func TestEachInvestigationGetsItsOwnSandbox(t *testing.T) {
	r := &reasoners{}
	q := r.start(t, Worker{Investigate: find})
	for range 2 {
		if _, err := q.Investigate(deadline(t), record); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.count(investigation); got != 2 {
		t.Errorf("made %d sandboxes, want 2", got)
	}
}

func TestQuestionsShareSandbox(t *testing.T) {
	r := &reasoners{}
	q := r.start(t, Worker{Answer: func(context.Context, []string, *store.Record, []string, func(string, string)) (store.Finding, error) {
		return store.Finding{}, nil
	}})
	for range 2 {
		if _, err := q.Answer(deadline(t), nil, []string{"why?"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.count(chat); got != 1 {
		t.Errorf("made %d sandboxes, want 1", got)
	}
}

func TestInvestigationsRunInParallel(t *testing.T) {
	var both sync.WaitGroup
	both.Add(2)
	q := start(t, Worker{Investigate: func(context.Context, store.Record) (store.Finding, error) {
		both.Done()
		both.Wait() // for the other one
		return store.Finding{}, nil
	}})
	done := make(chan error)
	for range 2 {
		go func() {
			_, err := q.Investigate(deadline(t), record)
			done <- err
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

func TestStoppedQueueTakesNoJob(t *testing.T) {
	q := newQueue("", &reasoners{})
	ctx, stop := context.WithCancel(t.Context())
	stop()
	q.Run(ctx)
	if _, err := q.Investigate(deadline(t), record); !errors.Is(err, errStopped) {
		t.Errorf("got %v", err)
	}
}

func TestChatIsAnswered(t *testing.T) {
	q := start(t, Worker{Answer: func(_ context.Context, clusters []string, rec *store.Record, messages []string, _ func(string, string)) (store.Finding, error) {
		return store.Finding{Text: clusters[0] + " " + rec.Resource.Name + " " + messages[0]}, nil
	}})
	q.Clusters = []string{"lab"}
	if f, err := q.Answer(deadline(t), &record, []string{"why?"}, nil); err != nil || f.Text != "lab cart-1 why?" {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestChatShowsUnfinishedAnswer(t *testing.T) {
	q := start(t, Worker{Answer: func(_ context.Context, _ []string, _ *store.Record, _ []string, progress func(string, string)) (store.Finding, error) {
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
	q := start(t, Worker{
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
	q := start(t, Worker{Answer: func(ctx context.Context, _ []string, _ *store.Record, _ []string, progress func(string, string)) (store.Finding, error) {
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
	q := start(t, Worker{Investigate: func(ctx context.Context, _ store.Record) (store.Finding, error) {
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

func TestReasonerReachesToolsOfWatcher(t *testing.T) {
	req := httptest.NewRequest("POST", ToolsPath, nil)
	req.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	tools := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	newQueue("secret", nil).Handler(tools).ServeHTTP(w, req)
	if w.Code != http.StatusTeapot {
		t.Errorf("got status %d", w.Code)
	}
}

func deadline(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func find(context.Context, store.Record) (store.Finding, error) {
	return store.Finding{Text: "found"}, nil
}

func newQueue(token string, api sandbox.API) *Queue {
	return NewQueue(token, &usage.Counter{}, sandbox.NewPool(api, zerolog.Nop()), time.Hour, zerolog.Nop())
}

// reasoners is an API whose sandboxes are goroutines that do what worker does.
type reasoners struct {
	worker Worker

	mu    sync.Mutex
	boxes map[string]*reasoner
}

type reasoner struct {
	kind, lane string
	suspend    func()
}

// start returns the queue of a watcher for which w works.
func start(t *testing.T, w Worker) *Queue { return (&reasoners{}).start(t, w) }

func (r *reasoners) start(t *testing.T, w Worker) *Queue {
	t.Helper()
	q := newQueue("secret", r)
	server := httptest.NewServer(q.Handler(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	w.WatcherURL, w.Token, w.Log = server.URL, "secret", zerolog.Nop()
	r.worker, r.boxes = w, map[string]*reasoner{}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		q.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	return q
}

func (r *reasoners) count(kind string) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range r.boxes {
		if b.kind == kind {
			n++
		}
	}
	return n
}

func (r *reasoners) Create(_ context.Context, name, kind, arg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.boxes[name] = &reasoner{kind: kind, lane: strings.TrimPrefix(arg, laneArg)}
	return nil
}

func (r *reasoners) Resume(_ context.Context, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.boxes[name]
	if b.suspend != nil {
		return nil
	}
	w := r.worker
	w.Lane = b.lane
	if w.Usage == nil {
		w.Usage = &usage.Counter{}
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	b.suspend = func() {
		stop()
		<-done
	}
	return nil
}

func (r *reasoners) Suspend(_ context.Context, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b := r.boxes[name]; b.suspend != nil {
		b.suspend()
		b.suspend = nil
	}
	return nil
}

func (r *reasoners) Delete(context.Context, string) error { return nil }

func (r *reasoners) List(context.Context) (all []sandbox.Info, _ error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, b := range r.boxes {
		all = append(all, sandbox.Info{Name: name, Awake: b.suspend != nil})
	}
	return all, nil
}
