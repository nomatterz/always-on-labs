package sandbox

import (
	"context"
	"time"
)

const sleepTime = 30 * time.Second // at most, to put a sandbox to sleep

// Sleeper is a sandbox that is used again and again, and sleeps in between.
type Sleeper struct {
	idle time.Duration

	changing chan struct{} // holds one value while someone uses what is below
	sandbox  *Sandbox
	active   int
	lastUsed time.Time
}

// NewSleeper returns a Sleeper that sleeps after idle without use.
func NewSleeper(s *Sandbox, idle time.Duration) *Sleeper {
	return &Sleeper{idle: idle, changing: make(chan struct{}, 1), sandbox: s}
}

// Use returns once the sandbox runs. If it succeeds, Release must follow.
func (s *Sleeper) Use(ctx context.Context) error {
	select {
	case s.changing <- struct{}{}:
		defer func() { <-s.changing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := s.sandbox.Wake(ctx); err != nil {
		return err
	}
	s.active++
	return nil
}

// Release ends a use. If it hangs, the sandbox is given up, and the next use gets a new one.
func (s *Sleeper) Release(hangs bool) {
	s.changing <- struct{}{}
	defer func() { <-s.changing }()
	s.active--
	if hangs && s.active == 0 {
		s.sandbox.Close()
		go s.sandbox.pool.Tidy()
		return
	}
	s.lastUsed = time.Now()
	time.AfterFunc(s.idle, func() {
		s.changing <- struct{}{}
		defer func() { <-s.changing }()
		if s.active > 0 || s.sandbox.name == "" || time.Since(s.lastUsed) < s.idle {
			return // the use after this one does it
		}
		ctx, cancel := context.WithTimeout(context.Background(), sleepTime)
		defer cancel()
		if err := s.sandbox.Sleep(ctx); err != nil {
			s.sandbox.pool.log.Warn().Err(err).Str("sandbox", s.sandbox.name).Msg("cannot suspend")
		}
	})
}

// Close says that nobody needs the sandbox any more.
func (s *Sleeper) Close() {
	s.changing <- struct{}{}
	defer func() { <-s.changing }()
	s.sandbox.Close()
}
