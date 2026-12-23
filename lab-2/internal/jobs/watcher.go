package jobs

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/propagation"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
)

// Queue is the watcher's side. Its Investigate and Reflect wait for the reasoner.
//
// shortcut: one job at a time, for one reasoner; run several once jobs have to wait long.
type Queue struct {
	token   string
	usage   *usage.Counter
	sandbox Sandbox
	idle    time.Duration
	log     zerolog.Logger

	turn     chan struct{} // holds one value while there is a job or the sandbox changes
	lastUsed time.Time     // only used in turn

	mu      sync.Mutex
	job     *job          // nil if there is none
	added   chan struct{} // closed when there is a job
	results chan result
}

// NewQueue returns a queue for the reasoner that knows token. It resumes
// sandbox for a job and suspends it after idle without one.
func NewQueue(token string, counter *usage.Counter, sandbox Sandbox, idle time.Duration, log zerolog.Logger) *Queue {
	return &Queue{token: token, usage: counter, sandbox: sandbox, idle: idle, log: log.With().Str("component", "jobs").Logger(),
		turn: make(chan struct{}, 1), added: make(chan struct{})}
}

// Investigate has the reasoner look for the cause of the warnings in rec.
func (q *Queue) Investigate(ctx context.Context, rec store.Record) (f store.Finding, err error) {
	err = q.do(ctx, job{Record: &rec, Facts: rec.Facts, Earlier: rec.Earlier, Dependencies: rec.Dependencies}, &f)
	return f, err
}

// Reflect has the reasoner think about all issues together.
func (q *Queue) Reflect(ctx context.Context, issues []store.Issue, notes []store.Note) (r store.Reflection, err error) {
	err = q.do(ctx, job{Issues: issues, Notes: notes}, &r)
	return r, err
}

// do has the reasoner do j, and stores what it returns in value. ctx must have a deadline.
func (q *Queue) do(ctx context.Context, j job, value any) error {
	select {
	case q.turn <- struct{}{}:
		defer func() { <-q.turn }()
	case <-ctx.Done():
		return fmt.Errorf("waiting for the job before: %w", ctx.Err())
	}
	start := time.Now()
	if err := q.sandbox.Resume(ctx); err != nil {
		return fmt.Errorf("resuming the reasoner: %w", err)
	}
	q.log.Info().Dur("took_ms", time.Since(start)).Msg("reasoner resumed")
	defer q.suspendLater()

	j.ID, j.Trace, j.Usage = time.Now().UnixNano(), propagation.MapCarrier{}, q.usage.Today()
	j.Deadline, _ = ctx.Deadline()
	propagation.TraceContext{}.Inject(ctx, j.Trace)
	results := make(chan result, 1)
	q.mu.Lock()
	q.job, q.results = &j, results
	close(q.added)
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		q.job, q.added = nil, make(chan struct{})
		q.mu.Unlock()
	}()

	select {
	case r := <-results:
		q.usage.Add(j.Usage, r.Usage)
		if r.Error != "" {
			return errors.New(r.Error)
		}
		return json.Unmarshal(r.Value, value)
	case <-ctx.Done():
		q.suspend() // it may hang, and starts again with the next job
		return fmt.Errorf("no result from the reasoner: %w", ctx.Err())
	}
}

// Handler answers the reasoner.
func (q *Queue) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+nextPath, func(w http.ResponseWriter, req *http.Request) {
		// A job stays until its result is there, so a reasoner that lost it gets it again.
		q.mu.Lock()
		added := q.added
		q.mu.Unlock()
		select {
		case <-added:
		case <-time.After(pollTime):
		case <-req.Context().Done():
		}
		q.mu.Lock()
		j := q.job
		q.mu.Unlock()
		if j == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(j); err != nil {
			q.log.Warn().Err(err).Msg("cannot send the job")
		}
	})
	mux.HandleFunc("POST "+resultPath, func(w http.ResponseWriter, req *http.Request) {
		var r result
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxResult)).Decode(&r); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.job == nil || q.job.ID != r.ID {
			http.Error(w, "nobody waits for this result any more", http.StatusGone)
			return
		}
		select {
		case q.results <- r:
		default: // the reasoner sent it twice
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+q.token)) != 1 {
			http.Error(w, "wrong token", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, req)
	})
}

// Run suspends the sandbox once it is idle, and when ctx is done.
func (q *Queue) Run(ctx context.Context) {
	q.turn <- struct{}{}
	q.suspendLater() // it may still run from before a restart
	<-q.turn
	<-ctx.Done()
	q.turn <- struct{}{} // the job ends with ctx too
	q.suspend()
}

// suspendLater must be called in turn.
func (q *Queue) suspendLater() {
	q.lastUsed = time.Now()
	time.AfterFunc(q.idle, func() {
		q.turn <- struct{}{}
		defer func() { <-q.turn }()
		if time.Since(q.lastUsed) >= q.idle { // else the job after this one calls it
			q.suspend()
		}
	})
}

// suspend must be called in turn.
func (q *Queue) suspend() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := q.sandbox.Suspend(ctx); err != nil {
		q.log.Warn().Err(err).Msg("cannot suspend the reasoner")
		return
	}
	q.log.Info().Msg("reasoner suspended")
}
