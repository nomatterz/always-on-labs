package jobs

import (
	"context"
	"time"

	"github.com/rs/zerolog"
)

// sleeper is a sandbox that is only awake while it has jobs.
type sleeper struct {
	idle time.Duration
	log  zerolog.Logger

	changing chan struct{} // holds one value while someone uses what is below
	sandbox  Sandbox
	active   int // jobs
	lastUsed time.Time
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
