package durable

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

func TestStatusArrives(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), fine)
	schedule(t, s, time.Second)
	if got := waitForStatus(t, s, assessed); got.Finding.Text != "all is fine" {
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
	waitForStatus(t, startStatuses(t, address, fine), assessed)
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
	waitForStatus(t, startStatuses(t, address, fine), assessed)
}

func TestThereIsOneStatusAtATime(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), fine)
	schedule(t, s, time.Hour)
	if _, err := s.Schedule(t.Context(), 5, false, 0); err == nil {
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
	runStatuses(t, s, calm, fine)
	schedule(t, s, time.Millisecond)
	waitForStatus(t, s, assessed)
	if time.Now().Before(s.settled) {
		t.Error("assessed too early after the start")
	}
}

func TestStatusIsNotScheduledForThePast(t *testing.T) {
	if _, err := (&Statuses{}).Schedule(t.Context(), 0, false, 0); err == nil {
		t.Error("scheduled")
	}
}

func TestStatusIsNotRepeatedForever(t *testing.T) {
	if _, err := (&Statuses{}).Schedule(t.Context(), 5, true, 9); err == nil {
		t.Error("scheduled for 9 hours")
	}
}

func TestRepeatedStatusFollowsChanges(t *testing.T) {
	t.Parallel()
	var changes, assessments atomic.Int32
	s := repeat(t, func() string { return strconv.Itoa(int(changes.Load())) }, func(context.Context) (store.Finding, error) {
		assessments.Add(1)
		return store.Finding{}, nil
	})
	waitForStatus(t, s, assessed)
	changes.Add(1)
	waitForStatus(t, s, func(*Status) bool { return assessments.Load() == 2 })
}

func TestRepeatedStatusIsSilentWithoutChanges(t *testing.T) {
	t.Parallel()
	var assessments atomic.Int32
	s := repeat(t, calm, func(context.Context) (store.Finding, error) {
		assessments.Add(1)
		return store.Finding{}, nil
	})
	waitForStatus(t, s, func(s *Status) bool { return s.Finding != nil && s.Checked.Sub(s.Finding.At) > 2*time.Second })
	if got := assessments.Load(); got != 1 {
		t.Errorf("assessed %d times, want once", got)
	}
}

func TestRepeatedStatusGoesOnAfterFailure(t *testing.T) {
	t.Parallel()
	var failed atomic.Bool
	s := repeat(t, calm, func(context.Context) (store.Finding, error) {
		if failed.CompareAndSwap(false, true) {
			return store.Finding{}, errors.New("model is down")
		}
		return store.Finding{}, nil
	})
	waitForStatus(t, s, assessed)
}

func TestRepeatedStatusEnds(t *testing.T) {
	t.Parallel()
	s := startStatuses(t, startTemporal(t), fine)
	if _, err := s.schedule(t.Context(), time.Second, time.Second, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := waitForStatus(t, s, func(s *Status) bool { return s.Over }); got.Assessed >= got.Limit {
		t.Error("ended early")
	}
}

func TestRepeatedStatusStopsAfterTooManyAssessments(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment() // skips the time between them
	assessments := 0
	env.RegisterActivityWithOptions(func(context.Context, *string) (checked, error) {
		assessments++
		return checked{Issues: strconv.Itoa(assessments), Finding: &store.Finding{}}, nil
	}, activity.RegisterOptions{Name: assess})
	env.OnUpsertMemo(mock.Anything).Return(nil)
	now := env.Now()
	env.ExecuteWorkflow(assessLater, Status{Due: now, Every: time.Minute, Until: now.Add(maxTime), Limit: maxAssessments})
	if err := env.GetWorkflowError(); err != nil || assessments != maxAssessments {
		t.Errorf("assessed %d times, %v, want %d", assessments, err, maxAssessments)
	}
}

func TestRepeatedStatusIsCancelledBetweenTwo(t *testing.T) {
	t.Parallel()
	s := repeat(t, calm, fine)
	waitForStatus(t, s, assessed)
	if err := s.Cancel(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, s, func(s *Status) bool { return s == nil })
}

func TestCancelNeedsStatus(t *testing.T) {
	t.Parallel()
	if err := startStatuses(t, startTemporal(t), fine).Cancel(t.Context()); err == nil {
		t.Error("cancelled nothing")
	}
}

func assessed(s *Status) bool { return s != nil && s.Finding != nil }

func calm() string { return "" }

// repeat starts a status every second.
func repeat(t *testing.T, issues func() string, f AssessFunc) *Statuses {
	t.Helper()
	s, err := NewStatuses(startTemporal(t), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	s.settled = time.Time{}
	runStatuses(t, s, issues, f)
	if _, err := s.schedule(t.Context(), time.Second, time.Second, time.Hour); err != nil {
		t.Fatal(err)
	}
	return s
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
	return s, runStatuses(t, s, calm, f)
}

func runStatuses(t *testing.T, s *Statuses, issues func() string, f AssessFunc) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { s.Run(ctx, issues, f) })
	stop = func() {
		cancel()
		running.Wait()
	}
	t.Cleanup(stop)
	return stop
}

func schedule(t *testing.T, s *Statuses, in time.Duration) {
	t.Helper()
	if _, err := s.schedule(t.Context(), in, 0, 0); err != nil {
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
