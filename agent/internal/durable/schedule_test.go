package durable

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

func TestScheduledAssessmentArrives(t *testing.T) {
	t.Parallel()
	s := startSchedules(t, startTemporal(t), calm, fine)
	added := add(t, s, time.Second, 0, 0)
	if got := waitFor(t, s, added, assessed); got.Finding.Text != "all is fine" {
		t.Errorf("got %+v", got.Finding)
	}
}

func TestScheduleIsNotEarly(t *testing.T) {
	t.Parallel()
	s := startSchedules(t, startTemporal(t), calm, func(context.Context) (store.Finding, error) {
		t.Error("assessed before its time")
		return store.Finding{}, nil
	})
	added := add(t, s, time.Hour, 0, 0)
	time.Sleep(time.Second)
	waitFor(t, s, added, is(Waiting))
}

func TestScheduleSurvivesRestart(t *testing.T) {
	t.Parallel()
	address := startTemporal(t)
	s := newSchedules(t, address)
	stop := run(t, s, calm, fine)
	added := add(t, s, 2*time.Second, 0, 0)
	stop()
	waitFor(t, startSchedules(t, address, calm, fine), added, assessed)
}

func TestInterruptedAssessmentIsRepeated(t *testing.T) {
	t.Parallel()
	address := startTemporal(t)
	started := make(chan struct{})
	s := newSchedules(t, address)
	stop := run(t, s, calm, func(ctx context.Context) (store.Finding, error) {
		close(started)
		<-ctx.Done()
		return store.Finding{}, ctx.Err()
	})
	added := add(t, s, time.Millisecond, 0, 0)
	<-started
	stop()
	waitFor(t, startSchedules(t, address, calm, fine), added, assessed)
}

func TestScheduleSaysWhyItIsLate(t *testing.T) {
	t.Parallel()
	s := startSchedules(t, startTemporal(t), calm, func(context.Context) (store.Finding, error) {
		return store.Finding{}, errors.New("model is down")
	})
	added := add(t, s, time.Millisecond, 0, 0)
	if got := waitFor(t, s, added, func(s Schedule) bool { return s.Problem != "" }); got.Problem != "model is down" {
		t.Errorf("got %q", got.Problem)
	}
}

func TestScheduleWaitsUntilAgentKnowsWhatIsBroken(t *testing.T) {
	t.Parallel()
	s := newSchedules(t, startTemporal(t))
	s.settled = time.Now().Add(3 * time.Second)
	run(t, s, calm, fine)
	waitFor(t, s, add(t, s, time.Millisecond, 0, 0), assessed)
	if time.Now().Before(s.settled) {
		t.Error("assessed too early after the start")
	}
}

func TestRepeatedScheduleFollowsChanges(t *testing.T) {
	t.Parallel()
	var changes, assessments atomic.Int32
	s := startSchedules(t, startTemporal(t), func() string { return strconv.Itoa(int(changes.Load())) }, counting(&assessments))
	added := add(t, s, time.Second, time.Second, 0)
	waitFor(t, s, added, assessed)
	changes.Add(1)
	waitFor(t, s, added, func(Schedule) bool { return assessments.Load() == 2 })
}

func TestRepeatedScheduleIsSilentWithoutChanges(t *testing.T) {
	t.Parallel()
	var assessments atomic.Int32
	s := startSchedules(t, startTemporal(t), calm, counting(&assessments))
	added := add(t, s, time.Second, time.Second, 0)
	waitFor(t, s, added, func(s Schedule) bool { return assessed(s) && s.Checked.Sub(s.Finding.At) > 2*time.Second })
	if got := assessments.Load(); got != 1 {
		t.Errorf("assessed %d times, want once", got)
	}
}

func TestRepeatedScheduleGoesOnAfterFailure(t *testing.T) {
	t.Parallel()
	var failed atomic.Bool
	s := startSchedules(t, startTemporal(t), calm, func(context.Context) (store.Finding, error) {
		if failed.CompareAndSwap(false, true) {
			return store.Finding{}, errors.New("model is down")
		}
		return store.Finding{}, nil
	})
	waitFor(t, s, add(t, s, time.Second, time.Second, 0), assessed)
}

func TestRepeatedScheduleEndsWhenAsked(t *testing.T) {
	t.Parallel()
	s := startSchedules(t, startTemporal(t), calm, fine)
	waitFor(t, s, add(t, s, time.Second, time.Second, 3*time.Second), is(Over))
}

func TestLongHistoryIsCut(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetContinueAsNewSuggested(true)
	env.RegisterWorkflowWithOptions(assessLater, workflow.RegisterOptions{Name: status})
	env.OnUpsertMemo(mock.Anything).Return(nil)
	env.ExecuteWorkflow(status, progress{Schedule: Schedule{State: Waiting, Due: env.Now(), Every: time.Minute}})
	if err := env.GetWorkflowError(); !workflow.IsContinueAsNewError(err) {
		t.Errorf("got %v, want a new run", err)
	}
}

func TestScheduleIsCancelled(t *testing.T) {
	t.Parallel()
	s := startSchedules(t, startTemporal(t), calm, fine)
	added := add(t, s, time.Second, time.Second, 0)
	waitFor(t, s, added, assessed)
	if err := s.Cancel(t.Context(), added.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, added, is(Cancelled))
}

func TestOnlySchedulesAreCancelled(t *testing.T) {
	if err := (&Schedules{}).Cancel(t.Context(), reflection); err == nil {
		t.Error("cancelled a reflection")
	}
}

func TestNextScheduleIsListedFirst(t *testing.T) {
	t.Parallel()
	s := startSchedules(t, startTemporal(t), calm, fine)
	later := add(t, s, 2*time.Hour, 0, 0)
	time.Sleep(2 * time.Millisecond) // the name is the time
	sooner := add(t, s, time.Hour, 0, 0)
	waitFor(t, s, later, is(Waiting))
	waitFor(t, s, sooner, is(Waiting))
	if all, err := s.List(t.Context()); err != nil || len(all) != 2 || all[0].ID != sooner.ID {
		t.Errorf("got %+v, %v", all, err)
	}
}

func TestScheduleIsNotForThePast(t *testing.T) {
	if _, err := (&Schedules{}).Add(t.Context(), 0, false, 0); err == nil {
		t.Error("added")
	}
}

func TestRepeatedScheduleSaysWhatItCanCost(t *testing.T) {
	t.Parallel()
	added, err := newSchedules(t, startTemporal(t)).Add(t.Context(), 12, true, 2)
	if err != nil || added.MaxCalls != 10*callsEach {
		t.Errorf("got %d, %v, want %d", added.MaxCalls, err, 10*callsEach)
	}
}

func fine(context.Context) (store.Finding, error) { return store.Finding{Text: "all is fine"}, nil }

func counting(assessments *atomic.Int32) AssessFunc {
	return func(context.Context) (store.Finding, error) {
		assessments.Add(1)
		return store.Finding{}, nil
	}
}

func calm() string { return "" }

func assessed(s Schedule) bool { return s.Finding != nil }

func is(state State) func(Schedule) bool { return func(s Schedule) bool { return s.State == state } }

func newSchedules(t *testing.T, address string) *Schedules {
	t.Helper()
	s, err := NewSchedules(address, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	s.settled = time.Time{}
	return s
}

func startSchedules(t *testing.T, address string, issues func() string, f AssessFunc) *Schedules {
	t.Helper()
	s := newSchedules(t, address)
	run(t, s, issues, f)
	return s
}

func run(t *testing.T, s *Schedules, issues func() string, f AssessFunc) (stop func()) {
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

func add(t *testing.T, s *Schedules, in, every, length time.Duration) Schedule {
	t.Helper()
	added, err := s.add(t.Context(), in, every, length)
	if err != nil {
		t.Fatal(err)
	}
	return added
}

func waitFor(t *testing.T, s *Schedules, added Schedule, done func(Schedule) bool) Schedule {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		all, _ := s.List(t.Context())
		if i := slices.IndexFunc(all, func(one Schedule) bool { return one.ID == added.ID && done(one) }); i >= 0 {
			return all[i]
		}
	}
	t.Fatal("it did not happen")
	return Schedule{}
}
