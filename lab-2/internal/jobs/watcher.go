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

// Queue is the watcher's side. Its Investigate, Reflect and Answer wait for a reasoner.
type Queue struct {
	Clusters []string // that chats are about

	token string
	usage *usage.Counter
	lanes map[string]*lane
	log   zerolog.Logger

	investigator, reflector *sleeper
}

// sleeper is a sandbox that is only awake while it has jobs.
type sleeper struct {
	idle time.Duration
	log  zerolog.Logger

	changing chan struct{} // holds one value while someone uses what is below
	sandbox  Sandbox
	active   int // jobs
	lastUsed time.Time
}

// lane hands over one job at a time.
//
// shortcut: one for each kind of work, for one reasoner; add more once jobs have to wait long.
type lane struct {
	worker *sleeper
	turn   chan struct{} // holds one value while there is a job

	mu       sync.Mutex
	job      *job          // nil if there is none
	added    chan struct{} // closed when there is a job
	progress chan progress
	results  chan result
	gone     <-chan struct{} // closed when nobody waits for the job
}

// NewQueue returns a queue for reasoners that know token. One in the sandbox reflector reflects,
// and one in the sandbox investigator does the rest. Each is resumed for a job and suspended after
// idle without one.
func NewQueue(token string, counter *usage.Counter, investigator, reflector Sandbox, idle time.Duration, log zerolog.Logger) *Queue {
	log = log.With().Str("component", "jobs").Logger()
	newSleeper := func(name string, sandbox Sandbox) *sleeper {
		return &sleeper{idle: idle, log: log.With().Str("sandbox", name).Logger(), changing: make(chan struct{}, 1), sandbox: sandbox}
	}
	q := &Queue{token: token, usage: counter, log: log, lanes: map[string]*lane{},
		investigator: newSleeper("investigator", investigator), reflector: newSleeper("reflector", reflector)}
	for _, name := range Lanes {
		worker := q.investigator
		if name == reflection {
			worker = q.reflector
		}
		q.lanes[name] = &lane{worker: worker, turn: make(chan struct{}, 1), added: make(chan struct{})}
	}
	return q
}

// Investigate has the reasoner look for the cause of the warnings in rec.
func (q *Queue) Investigate(ctx context.Context, rec store.Record) (f store.Finding, err error) {
	j := job{}
	j.setRecord(rec)
	err = q.do(ctx, investigation, j, nil, &f)
	return f, err
}

// Reflect has the reasoner think about all issues together.
func (q *Queue) Reflect(ctx context.Context, in store.ReflectionInput) (r store.Reflection, err error) {
	err = q.do(ctx, reflection, job{Reflect: &in}, nil, &r)
	return r, err
}

// Answer has the reasoner reply to the last message of a chat. rec is what the user is
// looking at, or nil. progress gets the text so far whenever it grows, and each tool call.
func (q *Queue) Answer(ctx context.Context, rec *store.Record, messages []string, progress func(text, toolCall string)) (f store.Finding, err error) {
	j := job{Chat: messages, Clusters: q.Clusters}
	if rec != nil {
		j.setRecord(*rec)
	}
	err = q.do(ctx, chat, j, progress, &f)
	return f, err
}

func (j *job) setRecord(rec store.Record) {
	j.Record, j.Facts, j.Earlier, j.Dependencies = &rec, rec.Facts, rec.Earlier, rec.Dependencies
}

// do has the reasoner do j, and stores what it returns in value. ctx must have a deadline.
// onProgress can be nil.
func (q *Queue) do(ctx context.Context, laneName string, j job, onProgress func(text, toolCall string), value any) error {
	l := q.lanes[laneName]
	select {
	case l.turn <- struct{}{}:
		defer func() { <-l.turn }()
	case <-ctx.Done():
		return fmt.Errorf("waiting for the job before: %w", ctx.Err())
	}
	if err := l.worker.resume(ctx); err != nil {
		return fmt.Errorf("resuming the reasoner: %w", err)
	}
	defer func() { l.worker.release(errors.Is(ctx.Err(), context.DeadlineExceeded)) }() // then it may hang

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
		l := q.lanes[req.PathValue("lane")]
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

// Run suspends the sandboxes once they are idle, and when ctx is done.
func (q *Queue) Run(ctx context.Context) {
	workers := []*sleeper{q.investigator, q.reflector}
	for _, w := range workers {
		w.changing <- struct{}{}
		w.suspendLater() // it may still run from before a restart
		<-w.changing
	}
	<-ctx.Done()
	for _, l := range q.lanes {
		l.turn <- struct{}{} // the jobs end with ctx too
	}
	var suspending sync.WaitGroup
	for _, w := range workers {
		suspending.Go(func() {
			w.changing <- struct{}{}
			w.suspend()
		})
	}
	suspending.Wait()
}

// resume wakes the reasoner for a job. If it succeeds, release must follow.
func (s *sleeper) resume(ctx context.Context) error {
	select {
	case s.changing <- struct{}{}:
		defer func() { <-s.changing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	start := time.Now()
	if err := s.sandbox.Resume(ctx); err != nil {
		return err
	}
	s.active++
	s.log.Info().Dur("took_ms", time.Since(start)).Msg("resumed")
	return nil
}

// release says that a job is over. now suspends the reasoner at once, unless it has another job.
func (s *sleeper) release(now bool) {
	s.changing <- struct{}{}
	defer func() { <-s.changing }()
	s.active--
	if now && s.active == 0 {
		s.suspend()
		return
	}
	s.suspendLater()
}

// suspendLater must be called while changing.
func (s *sleeper) suspendLater() {
	s.lastUsed = time.Now()
	time.AfterFunc(s.idle, func() {
		s.changing <- struct{}{}
		defer func() { <-s.changing }()
		if s.active == 0 && time.Since(s.lastUsed) >= s.idle { // else the job after this one calls it
			s.suspend()
		}
	})
}

// suspend must be called while changing.
func (s *sleeper) suspend() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.sandbox.Suspend(ctx); err != nil {
		s.log.Warn().Err(err).Msg("cannot suspend")
		return
	}
	s.log.Info().Msg("suspended")
}
