package durable

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

func TestStatusArrives(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), fine)
	schedule(t, s, time.Second)
	if got := waitForStatus(t, s, func(s *Status) bool { return s.Finding != nil }); got.Finding.Text != "all is fine" {
		t.Errorf("got %+v", got.Finding)
	}
}

func TestStatusIsNotAssessedEarly(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), func(context.Context) (store.Finding, error) {
		t.Error("assessed before its time")
		return store.Finding{}, nil
	})
	schedule(t, s, time.Hour)
	time.Sleep(time.Second)
	if got, err := s.Last(t.Context()); err != nil || !got.Waiting {
		t.Errorf("got %+v, %v, want one that waits", got, err)
	}
}

func TestStatusSurvivesRestart(t *testing.T) {
	t.Parallel()
	address := startTemporal(t)
	s, stop := newStatuses(t, address, fine)
	schedule(t, s, 2*time.Second)
	stop()
	waitForStatus(t, startStatuses(t, address, fine), func(s *Status) bool { return s.Finding != nil })
}

func TestInterruptedAssessmentIsRepeated(t *testing.T) {
	t.Parallel()
	address := startTemporal(t)
	started := make(chan struct{})
	s, stop := newStatuses(t, address, func(ctx context.Context) (store.Finding, error) {
		close(started)
		<-ctx.Done()
		return store.Finding{}, ctx.Err()
	})
	schedule(t, s, time.Millisecond)
	<-started
	stop()
	waitForStatus(t, startStatuses(t, address, fine), func(s *Status) bool { return s.Finding != nil })
}

func TestThereIsOneStatusAtATime(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), fine)
	schedule(t, s, time.Hour)
	if _, err := s.Schedule(t.Context(), 5); err == nil {
		t.Error("scheduled a second one")
	}
}

func TestStatusIsCancelled(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), fine)
	schedule(t, s, time.Hour)
	if err := s.Cancel(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, s, func(s *Status) bool { return s == nil })
}

func TestStatusSaysWhyItIsLate(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), func(context.Context) (store.Finding, error) {
		return store.Finding{}, errors.New("model is down")
	})
	schedule(t, s, time.Millisecond)
	if got := waitForStatus(t, s, func(s *Status) bool { return s.Problem != "" }); got.Problem != "model is down" {
		t.Errorf("got %q", got.Problem)
	}
}

func TestStatusWaitsUntilAgentKnowsWhatIsBroken(t *testing.T) {
	t.Parallel()
	address := startTemporal(t)
	s, err := NewStatuses(address, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	s.settled = time.Now().Add(3 * time.Second)
	runStatuses(t, s, fine)
	schedule(t, s, time.Millisecond)
	waitForStatus(t, s, func(s *Status) bool { return s.Finding != nil })
	if time.Now().Before(s.settled) {
		t.Error("assessed too early after the start")
	}
}

func TestTimeOfStatusHasLimits(t *testing.T) {
	for _, minutes := range []int{0, 61} {
		if _, err := (&Statuses{}).Schedule(t.Context(), minutes); err == nil {
			t.Errorf("scheduled in %d minutes", minutes)
		}
	}
}

func fine(context.Context) (store.Finding, error) { return store.Finding{Text: "all is fine"}, nil }

func startStatuses(t *testing.T, address string, f AssessFunc) *Statuses {
	t.Helper()
	s, _ := newStatuses(t, address, f)
	return s
}

func newStatuses(t *testing.T, address string, f AssessFunc) (s *Statuses, stop func()) {
	t.Helper()
	s, err := NewStatuses(address, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	s.settled = time.Time{}
	return s, runStatuses(t, s, f)
}

func runStatuses(t *testing.T, s *Statuses, f AssessFunc) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { s.Run(ctx, f) })
	stop = func() {
		cancel()
		running.Wait()
	}
	t.Cleanup(stop)
	return stop
}

func schedule(t *testing.T, s *Statuses, in time.Duration) {
	t.Helper()
	if _, err := s.schedule(t.Context(), in); err != nil {
		t.Fatal(err)
	}
}

func waitForStatus(t *testing.T, s *Statuses, done func(*Status) bool) *Status {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got, err := s.Last(t.Context()); err == nil && done(got) {
			return got
		}
	}
	t.Fatal("it did not happen")
	return nil
}
