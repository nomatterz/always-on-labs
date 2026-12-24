package jobs

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/propagation"

	"github.com/nomatterz/always-on-labs/agent/internal/sandbox"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

// Queue is the watcher's side. Its Investigate, Reflect and Answer wait for a reasoner.
type Queue struct {
	Clusters []string // that chats are about

	token string
	usage *usage.Counter
	log   zerolog.Logger
	pool  *sandbox.Pool

	chat     *sandbox.Sleeper
	chatLane *lane
	chatTurn chan struct{} // holds one value while a question is answered

	working sync.WaitGroup

	mu      sync.Mutex
	stopped bool             // no new jobs
	lanes   map[string]*lane // by the secret name that only its sandbox knows
}

// lane hands a job to one sandbox.
type lane struct {
	mu       sync.Mutex
	job      *job          // nil if there is none
	added    chan struct{} // closed when there is a job
	progress chan progress
	results  chan result
	gone     <-chan struct{} // closed when nobody waits for the job
}

// NewQueue returns a queue for reasoners that know token, in sandboxes of pool. The one of the chat
// sleeps after idle without a question.
func NewQueue(token string, counter *usage.Counter, pool *sandbox.Pool, idle time.Duration, log zerolog.Logger) *Queue {
	q := &Queue{token: token, usage: counter, log: log.With().Str("component", "jobs").Logger(), pool: pool, chatTurn: make(chan struct{}, 1), lanes: map[string]*lane{}}
	name, l := q.open()
	q.chatLane, q.chat = l, sandbox.NewSleeper(pool.New(chat, laneArg+name), idle)
	return q
}

// open returns a new lane and its name.
func (q *Queue) open() (string, *lane) {
	q.mu.Lock()
	defer q.mu.Unlock()
	name, l := rand.Text(), &lane{added: make(chan struct{})}
	q.lanes[name] = l
	return name, l
}

// begin reports whether there can be another job. If so, q.working.Done must follow.
func (q *Queue) begin() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.stopped {
		q.working.Add(1)
	}
	return !q.stopped
}

var errStopped = errors.New("the agent stops")

// Investigate has the reasoner look for the cause of the warnings in rec.
func (q *Queue) Investigate(ctx context.Context, rec store.Record) (f store.Finding, err error) {
	sent := store.Send(rec)
	err = q.alone(ctx, investigation, job{Record: &sent}, &f)
	return f, err
}

// Reflect has the reasoner think about all issues together.
func (q *Queue) Reflect(ctx context.Context, in store.ReflectionInput) (r store.Reflection, err error) {
	err = q.alone(ctx, reflection, job{Reflect: &in}, &r)
	return r, err
}

// Answer has the reasoner reply to the last message of a chat. rec is what the user is
// looking at, or nil. progress gets the text so far whenever it grows, and each tool call.
func (q *Queue) Answer(ctx context.Context, rec *store.Record, messages []string, progress func(text, toolCall string)) (f store.Finding, err error) {
	j := job{Chat: messages, Clusters: q.Clusters}
	if rec != nil {
		sent := store.Send(*rec)
		j.Record = &sent
	}
	if !q.begin() {
		return f, errStopped
	}
	defer q.working.Done()
	select {
	case q.chatTurn <- struct{}{}:
		defer func() { <-q.chatTurn }()
	case <-ctx.Done():
		return f, fmt.Errorf("waiting for the question before: %w", ctx.Err())
	}
	if err := q.chat.Use(ctx); err != nil {
		return f, fmt.Errorf("waking the sandbox: %w", err)
	}
	defer func() { q.chat.Release(errors.Is(ctx.Err(), context.DeadlineExceeded)) }() // then it may hang
	err = q.do(ctx, q.chatLane, j, progress, &f)
	return f, err
}

// alone has j done in a sandbox of its own, which gets no other job.
func (q *Queue) alone(ctx context.Context, kind string, j job, value any) error {
	if !q.begin() {
		return errStopped
	}
	name, l := q.open()
	s := q.pool.New(kind, laneArg+name)
	defer func() {
		q.mu.Lock()
		delete(q.lanes, name)
		q.mu.Unlock()
		s.Close()
		go func() { // the result does not wait for it
			defer q.working.Done()
			q.pool.Tidy()
		}()
	}()
	if err := s.Wake(ctx); err != nil {
		return fmt.Errorf("starting a sandbox: %w", err)
	}
	return q.do(ctx, l, j, nil, value)
}

// do has the reasoner in the sandbox of l do j, and stores what it returns in value. ctx must have
// a deadline. onProgress can be nil.
func (q *Queue) do(ctx context.Context, l *lane, j job, onProgress func(text, toolCall string), value any) error {
	j.ID, j.Trace, j.Usage = time.Now().UnixNano(), propagation.MapCarrier{}, q.usage.Today()
	j.Deadline, _ = ctx.Deadline()
	propagation.TraceContext{}.Inject(ctx, j.Trace)
	updates, results := make(chan progress), make(chan result, 1)
	l.mu.Lock()
	l.job, l.progress, l.results, l.gone = &j, updates, results, ctx.Done()
	close(l.added)
	l.mu.Unlock()
	defer l.remove(j.ID)

	for {
		select {
		case p := <-updates:
			if onProgress != nil {
				onProgress(p.Text, p.ToolCall)
			}
		case r := <-results:
			if r.Error != "" {
				return errors.New(r.Error)
			}
			return json.Unmarshal(r.Value, value)
		case <-ctx.Done():
			return fmt.Errorf("no result from the reasoner: %w", ctx.Err())
		}
	}
}

// remove takes back the job with id, if it is still there. It reports whether it was.
func (l *lane) remove(id int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.job == nil || l.job.ID != id {
		return false
	}
	l.job, l.added = nil, make(chan struct{})
	return true
}

// Handler answers the reasoner. tools serves what the watcher knows, over MCP.
func (q *Queue) Handler(tools http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(ToolsPath, tools)
	mux.HandleFunc("GET "+nextPath+"{lane}", q.inLane(func(l *lane, w http.ResponseWriter, req *http.Request) {
		// A job stays until its result is there, so a reasoner that lost it gets it again.
		l.mu.Lock()
		added := l.added
		l.mu.Unlock()
		select {
		case <-added:
		case <-time.After(pollTime):
		case <-req.Context().Done():
		}
		l.mu.Lock()
		j := l.job
		l.mu.Unlock()
		if j == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(j); err != nil {
			q.log.Warn().Err(err).Msg("cannot send the job")
		}
	}))
	mux.HandleFunc("POST "+progressPath+"{lane}", q.inLane(func(l *lane, w http.ResponseWriter, req *http.Request) {
		var p progress
		if !read(w, req, &p) {
			return
		}
		l.mu.Lock()
		current, updates, gone := l.job != nil && l.job.ID == p.ID, l.progress, l.gone
		l.mu.Unlock()
		if current {
			select {
			case updates <- p:
				return
			case <-gone:
			}
		}
		http.Error(w, "nobody waits for this job any more", http.StatusGone)
	}))
	mux.HandleFunc("POST "+resultPath+"{lane}", q.inLane(func(l *lane, w http.ResponseWriter, req *http.Request) {
		var r result
		if !read(w, req, &r) {
			return
		}
		q.usage.Add(r.Before, r.After) // it was paid for, even if nobody waits any more
		l.mu.Lock()
		results := l.results
		l.mu.Unlock()
		if !l.remove(r.ID) {
			http.Error(w, "nobody waits for this job any more", http.StatusGone)
			return
		}
		results <- r // has room for one
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+q.token)) != 1 {
			http.Error(w, "wrong token", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, req)
	})
}

func (q *Queue) inLane(next func(*lane, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		q.mu.Lock()
		l := q.lanes[req.PathValue("lane")]
		q.mu.Unlock()
		if l == nil {
			http.NotFound(w, req)
			return
		}
		next(l, w, req)
	}
}

// read reports whether req had a valid body. If not, it has answered.
func read(w http.ResponseWriter, req *http.Request, into any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxResult)).Decode(into)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
	return err == nil
}

// Run clears up the sandboxes from before a restart, and puts all to sleep when ctx is done.
func (q *Queue) Run(ctx context.Context) {
	q.pool.Tidy()
	<-ctx.Done()
	q.mu.Lock()
	q.stopped = true
	q.mu.Unlock()
	q.working.Wait() // the jobs end with ctx too
	q.chat.Close()
	q.pool.Tidy()
}
