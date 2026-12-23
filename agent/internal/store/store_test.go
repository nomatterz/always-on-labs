package store

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

var (
	now = time.Now()
	pod = Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: "web"}
)

func TestRepeatsAreSummed(t *testing.T) {
	s := New(time.Hour)
	s.Add(pod, Warning{Reason: "BackOff", Count: 2, LastSeen: now})
	if got := s.Add(pod, Warning{Reason: "BackOff", Count: 3, LastSeen: now}).Warnings[0].Count; got != 5 {
		t.Errorf("got count %d, want 5", got)
	}
}

func TestRecordCountCoversAllReasons(t *testing.T) {
	s := New(time.Hour)
	s.Add(pod, Warning{Reason: "BackOff", Count: 2, LastSeen: now})
	if got := s.Add(pod, Warning{Reason: "Failed", Count: 3, LastSeen: now}).Count; got != 5 {
		t.Errorf("got count %d, want 5", got)
	}
}

func TestLatestNoteWinsWhenOutOfOrder(t *testing.T) {
	s := New(time.Hour)
	s.Add(pod, Warning{Note: "newer", LastSeen: now})
	if got := s.Add(pod, Warning{Note: "older", LastSeen: now.Add(-time.Minute)}).Warnings[0].Note; got != "newer" {
		t.Errorf("got note %q, want newer", got)
	}
}

func TestClustersAreCountedSeparately(t *testing.T) {
	s := New(time.Hour)
	s.Add(pod, Warning{Count: 2, LastSeen: now})
	other := pod
	other.Cluster = "b"
	if got := s.Add(other, Warning{Count: 1, LastSeen: now}).Count; got != 1 {
		t.Errorf("got count %d, want 1", got)
	}
}

func TestReturnedRecordDoesNotChange(t *testing.T) {
	s := New(time.Hour)
	r := s.Add(pod, Warning{Count: 1, LastSeen: now})
	s.Add(pod, Warning{Count: 1, LastSeen: now})
	if got := r.Warnings[0].Count; got != 1 {
		t.Errorf("got count %d, want 1", got)
	}
}

func TestRepeatsNeedNoNewFinding(t *testing.T) {
	s := flagged()
	s.SetFinding(s.Get(pod), Finding{})
	expectNeedsFinding(t, false, s.Add(pod, Warning{Reason: "BackOff", Count: 100, LastSeen: now}))
}

func TestNewReasonNeedsNewFinding(t *testing.T) {
	s := flagged()
	s.SetFinding(s.Get(pod), Finding{})
	expectNeedsFinding(t, true, s.Add(pod, Warning{Reason: "OOMKilling", Count: 1, LastSeen: now}))
}

// flagged returns a store whose record is worth attention.
func flagged() *Store {
	s := New(time.Hour)
	s.SetVerdict(s.Add(pod, Warning{Reason: "BackOff", Count: 1, LastSeen: now}), Verdict{Attention: true, Ongoing: true})
	return s
}

func expectNeedsFinding(t *testing.T, want bool, r Record) {
	t.Helper()
	if got := r.Uninvestigated(); got != want {
		t.Errorf("got %t, want %t", got, want)
	}
}

func TestRequestOfUnknownResourceIsRefused(t *testing.T) {
	if New(time.Hour).Request(pod) {
		t.Error("it was accepted")
	}
}

func TestInvestigatedIssueIsNotRequestedAgain(t *testing.T) {
	s := flagged()
	s.SetFinding(s.Get(pod), Finding{Text: "cause"})
	s.Request(pod)
	if s.Get(pod).Requested {
		t.Error("a new reason would be investigated unasked")
	}
}

func TestGroupNames(t *testing.T) {
	for _, c := range []struct{ kind, name, want string }{
		{"Pod", "backup-29384756-x7k2p", "backup-*"}, // CronJob
		{"Job", "backup-29384756", "backup-*"},
		{"Job", "migrate-2", "migrate-2"},
		{"Pod", "web-7d9f8c6b5-x7k2p", "web-7d9f8c6b5-*"}, // another release is another group
		{"Pod", "kafka-0", "kafka-*"},
		{"Node", "node-12345678", "node-12345678"},
	} {
		if got := (Resource{Kind: c.kind, Name: c.name}).Group().Name; got != c.want {
			t.Errorf("%s %s: got group %q, want %q", c.kind, c.name, got, c.want)
		}
	}
}

func TestFailureIsStoredOnAllCopies(t *testing.T) {
	s := New(time.Hour)
	first, second := flag(s, "db-0", "BackOff"), flag(s, "db-1", "BackOff")
	s.SetFailure(first.Group(), errors.New("model is down"))
	if s.Get(first).Failure == "" || s.Get(second).Failure == "" {
		t.Errorf("got failures %q and %q", s.Get(first).Failure, s.Get(second).Failure)
	}
}

// flag adds a pod that is worth attention.
func flag(s *Store, name, reason string) Resource {
	res := Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: name}
	s.SetVerdict(s.Add(res, Warning{Reason: reason, Count: 1, LastSeen: time.Now()}), Verdict{Attention: true, Ongoing: true})
	return res
}

func TestRepeatsAreSpreadOverTime(t *testing.T) {
	s := New(time.Hour)
	r := s.Add(pod, Warning{Reason: "BackOff", Count: 6, FirstSeen: now.Add(-time.Hour), LastSeen: now})
	if len(r.Activity) != 6 {
		t.Errorf("got %v, want 6 different times", r.Activity)
	}
}

func TestQuietRecordIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(time.Hour)
		flag(s, "old", "BackOff")
		time.Sleep(2 * time.Hour)
		if got := s.List(); len(got) != 0 { // without any other warning
			t.Errorf("got %d records, want none", len(got))
		}
	})
}

func TestProblemThatReturnsAfterHistoryIsNew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(time.Hour)
		s.SetVerdict(s.Add(pod, Warning{Reason: "BackOff", Count: 20, LastSeen: time.Now()}), Verdict{Attention: true})
		time.Sleep(2 * time.Hour)
		r := s.Add(pod, Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()})
		if r.Count != 1 || r.Verdict != nil {
			t.Errorf("got %+v, want a new record", r)
		}
	})
}

func TestNewSeverityIsReported(t *testing.T) {
	s, changes := flagged(), 0
	s.OnChange = func(Resource) { changes++ }
	s.SetSeverity(pod, "high", "why")
	s.SetSeverity(pod, "high", "why") // no change
	if changes != 1 {
		t.Errorf("got %d changes, want 1", changes)
	}
}

func TestRareRepeatIsNewIssue(t *testing.T) {
	expectStart(t, time.Now().Add(-5*time.Hour), 2, 0)
}

func TestFrequentRepeatIsSameIssue(t *testing.T) {
	expectStart(t, time.Now().Add(-5*time.Hour), 60, 5*time.Hour)
}

// expectStart checks how long an issue lasts whose event was repeated since first.
func expectStart(t *testing.T, first time.Time, count int, want time.Duration) {
	t.Helper()
	s, now := New(time.Hour), time.Now()
	r := s.Add(Resource{Kind: "Pod", Name: "web"}, Warning{Reason: "Unhealthy", Count: count, FirstSeen: first, LastSeen: now})
	s.SetVerdict(r, Verdict{Attention: true})
	if got := s.Issues()[0]; now.Sub(got.FirstSeen).Round(time.Minute) != want {
		t.Errorf("it started %v ago, want %v", now.Sub(got.FirstSeen), want)
	}
}

func TestStartOfIssueStaysWhenItsFirstPodIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, start := New(time.Hour), time.Now()
		for run := range 10 { // of a CronJob that fails every 10 minutes
			res := Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: fmt.Sprintf("backup-2938123%d-bcdfg", run)}
			r := s.Add(res, Warning{Reason: "BackOff", Count: 1, FirstSeen: time.Now(), LastSeen: time.Now()})
			s.SetVerdict(r, Verdict{Attention: true})
			time.Sleep(10 * time.Minute)
		}
		if got := s.Issues(); len(got) != 1 || !got[0].FirstSeen.Equal(start) {
			t.Errorf("got %+v, want one issue since %s", got, start)
		}
	})
}

func TestEachEventIsKept(t *testing.T) {
	s := New(time.Hour)
	now := time.Now()
	for _, minutes := range []time.Duration{2, 1, 3} {
		s.Add(Resource{Name: "a"}, Warning{Reason: "BackOff", Count: 1, LastSeen: now.Add(-minutes * time.Minute)})
	}
	if got := s.Events(); len(got) != 3 || !got[0].LastSeen.Equal(now.Add(-time.Minute)) {
		t.Errorf("got %+v, want all three, the newest first", got)
	}
}

func TestOldEventIsNotListed(t *testing.T) {
	s := New(time.Hour)
	s.Add(Resource{Name: "a"}, Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now().Add(-61 * time.Minute)})
	if got := s.Events(); len(got) != 0 {
		t.Errorf("got %+v, want nothing", got)
	}
}
