package store

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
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

func TestNewRecordNeedsVerdict(t *testing.T) {
	expectNeedsVerdict(t, true, New(time.Hour).Add(pod, Warning{Count: 1, LastSeen: now}))
}

func TestFewRepeatsNeedNoNewVerdict(t *testing.T) {
	s := decided(10)
	expectNeedsVerdict(t, false, s.Add(pod, Warning{Reason: "BackOff", Count: 9, LastSeen: now}))
}

func TestDoubledCountNeedsNewVerdict(t *testing.T) {
	s := decided(10)
	expectNeedsVerdict(t, true, s.Add(pod, Warning{Reason: "BackOff", Count: 10, LastSeen: now}))
}

func TestNewReasonNeedsNewVerdict(t *testing.T) {
	s := decided(10)
	expectNeedsVerdict(t, true, s.Add(pod, Warning{Reason: "OOMKilling", Count: 1, LastSeen: now}))
}

// decided returns a store with a verdict on count BackOff warnings.
func decided(count int) *Store {
	s := New(time.Hour)
	s.SetVerdict(s.Add(pod, Warning{Reason: "BackOff", Count: count, LastSeen: now}), Verdict{})
	return s
}

func expectNeedsVerdict(t *testing.T, want bool, r Record) {
	t.Helper()
	if got := r.NeedsVerdict(); got != want {
		t.Errorf("got %t, want %t", got, want)
	}
}

func TestUnflaggedRecordNeedsNoFinding(t *testing.T) {
	expectNeedsFinding(t, false, decided(1).Get(pod))
}

func TestFlaggedRecordNeedsFinding(t *testing.T) {
	expectNeedsFinding(t, true, flagged().Get(pod))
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

// flagged returns a store whose record is worth attention, in a critical namespace.
func flagged() *Store {
	s := New(time.Hour)
	s.Rules.CriticalNamespaces = []string{pod.Namespace}
	s.SetVerdict(s.Add(pod, Warning{Reason: "BackOff", Count: 1, LastSeen: now}), Verdict{Attention: true, Ongoing: true})
	return s
}

func expectNeedsFinding(t *testing.T, want bool, r Record) {
	t.Helper()
	if got := r.needsFinding(); got != want {
		t.Errorf("got %t, want %t", got, want)
	}
}

func TestCopyOfPodSharesFinding(t *testing.T) {
	expectInvestigation(t, false, 0, "api-7d9f8c5b4-x2kqz", "BackOff")
}

func TestOtherReasonIsInvestigated(t *testing.T) {
	expectInvestigation(t, true, 0, "api-7d9f8c5b4-x2kqz", "OOMKilling")
}

func TestOtherReleaseIsInvestigated(t *testing.T) {
	expectInvestigation(t, true, 0, "api-66d5c7f9b8-x2kqz", "BackOff")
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

func TestOldFindingIsNotShared(t *testing.T) {
	expectInvestigation(t, true, 2*time.Hour, "api-7d9f8c5b4-x2kqz", "BackOff")
}

func TestLatestCopyIsInvestigated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(time.Hour)
		var last Resource
		for _, id := range []string{"bbbbb", "ccccc", "ddddd", "fffff"} {
			last = flag(s, "api-7d9f8c5b4-"+id, "BackOff")
			time.Sleep(time.Minute)
		}
		if got, _ := s.NextToInvestigate(last.Group()); got.Name != last.Name {
			t.Errorf("got %s, want %s", got.Name, last.Name)
		}
	})
}

func TestEmptyFindingIsNotShared(t *testing.T) {
	s := New(time.Hour)
	s.SetFinding(s.Get(flag(s, "api-7d9f8c5b4-bbbbb", "BackOff")), Finding{LimitReached: true})
	if _, ok := s.NextToInvestigate(flag(s, "api-7d9f8c5b4-x2kqz", "BackOff").Group()); !ok {
		t.Error("the copy is not investigated")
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

// expectInvestigation checks whether a pod needs its own investigation, some
// time after api-7d9f8c5b4-bbbbb got a finding for BackOff.
func expectInvestigation(t *testing.T, want bool, later time.Duration, name, reason string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := New(24 * time.Hour)
		s.SetFinding(s.Get(flag(s, "api-7d9f8c5b4-bbbbb", "BackOff")), Finding{Text: "cause"})
		time.Sleep(later)
		if _, got := s.NextToInvestigate(flag(s, name, reason).Group()); got != want {
			t.Errorf("got %t, want %t", got, want)
		}
	})
}

// flag adds a pod that is worth attention, in a critical namespace.
func flag(s *Store, name, reason string) Resource {
	s.Rules.CriticalNamespaces = []string{"default"}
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
		if r.Count != 1 || r.Verdict != nil || !r.NeedsVerdict() {
			t.Errorf("got %+v, want a new record", r)
		}
	})
}

func TestOngoingNodeProblemIsHigh(t *testing.T) {
	expectSeverity(t, "high", "Node", "", 1, Verdict{Attention: true, Ongoing: true})
}

func TestProblemInCriticalNamespaceIsHigh(t *testing.T) {
	expectSeverity(t, "high", "Pod", "kube-system", 1, Verdict{Attention: true, Ongoing: true})
}

func TestManyFailingPodsAreHigh(t *testing.T) {
	expectSeverity(t, "high", "Pod", "shop", 5, Verdict{Attention: true, Ongoing: true})
}

func TestFewFailingPodsAreMedium(t *testing.T) {
	expectSeverity(t, "medium", "Pod", "shop", 4, Verdict{Attention: true, Ongoing: true})
}

func TestManyPodsThatRecoveredAreMedium(t *testing.T) {
	expectSeverity(t, "medium", "Pod", "shop", 5, Verdict{Attention: true, Harm: true})
}

func TestDismissedRecordIsLow(t *testing.T) {
	expectSeverity(t, "low", "Pod", "kube-system", 1, Verdict{Ongoing: true})
}

func TestRisingBlastRadiusReturnsOtherWorkloads(t *testing.T) {
	s := New(time.Hour)
	var urgent []Resource
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		r := s.Add(Resource{Kind: "Pod", Namespace: "shop", Name: name}, Warning{Reason: "Failed", Count: 1, LastSeen: time.Now()})
		urgent = s.SetVerdict(r, Verdict{Attention: true, Ongoing: true})
	}
	if len(urgent) != 5 {
		t.Errorf("got %v, want all 5 pods", urgent)
	}
}

// expectSeverity checks the severity of the first of n resources that got the
// same verdict.
func expectSeverity(t *testing.T, want decision.Severity, kind, namespace string, n int, v Verdict) {
	t.Helper()
	s := New(time.Hour)
	s.Rules.CriticalNamespaces = []string{"kube-system"}
	res := Resource{Kind: kind, Namespace: namespace}
	for i := range n {
		res.Name = fmt.Sprint("web-", i)
		s.SetVerdict(s.Add(res, Warning{Reason: "Failed", Count: 1, LastSeen: time.Now()}), v)
	}
	res.Name = "web-0"
	if got := s.Get(res).Verdict.Severity; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestCriticalProblemStaysHighWhileItLasts(t *testing.T) {
	s := New(time.Hour)
	r := s.Add(pod, Warning{Reason: "Failed", Count: 1, LastSeen: time.Now()})
	s.SetVerdict(r, Verdict{Attention: true, Ongoing: true, Critical: true})
	s.SetVerdict(r, Verdict{Attention: true, Ongoing: true})
	if got := s.Get(pod).Verdict.Severity; got != "high" {
		t.Errorf("got %s, want high", got)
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
