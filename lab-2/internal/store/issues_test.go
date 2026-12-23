package store

import (
	"testing"
	"time"
)

func TestNewWarningReopensIssue(t *testing.T) {
	s := resolved("web")
	s.Add(pod, Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now().Add(time.Second)})
	expectState(t, s, Open)
}

func TestLateNewsOfOldWarningDoesNotReopenIssue(t *testing.T) {
	s := resolved("web")
	s.Add(pod, Warning{Reason: "BackOff", Count: 1, LastSeen: now.Add(-time.Minute)})
	expectState(t, s, Resolved)
}

func TestIssueIsOpenWhileOneCopyIs(t *testing.T) {
	s := resolved("web-0")
	other := pod
	other.Name = "web-1"
	s.SetVerdict(s.Add(other, Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()}), Verdict{Attention: true})
	expectState(t, s, Open)
}

func TestWarningDuringTheLookupKeepsIssueOpen(t *testing.T) {
	s := New(time.Hour)
	s.SetVerdict(s.Add(pod, Warning{Reason: "BackOff", Count: 1, LastSeen: now}), Verdict{Attention: true})
	s.SetResolved(pod, now.Add(-time.Second), "healthy again")
	expectState(t, s, Open)
}

func TestBrokenResourceIsKeptAfterTheHistory(t *testing.T) {
	s := New(time.Hour)
	old := now.Add(-79 * time.Minute)
	s.SetVerdict(s.Add(pod, Warning{Reason: "BackOff", Count: 1, FirstSeen: old, LastSeen: old}), Verdict{Attention: true})
	s.SetBroken(pod)
	s.History = 0
	expectState(t, s, Open)
}

func TestResolvedIssueStillWaitsForReflection(t *testing.T) {
	if got := resolved("web").ToReflect(); len(got) != 1 {
		t.Errorf("got %d issues, want 1, because it can come back", len(got))
	}
}

// resolved returns a store with the resolved issue of a pod.
func resolved(name string) *Store {
	s := New(time.Hour)
	res := pod
	res.Name = name
	s.SetVerdict(s.Add(res, Warning{Reason: "BackOff", Count: 1, LastSeen: now.Add(-time.Minute)}), Verdict{Attention: true})
	s.SetResolved(res, time.Now(), "healthy again")
	return s
}

func expectState(t *testing.T, s *Store, want State) {
	t.Helper()
	if got := s.Issues(); len(got) != 1 || got[0].State != want {
		t.Errorf("got %+v, want one %s issue", got, want)
	}
}
