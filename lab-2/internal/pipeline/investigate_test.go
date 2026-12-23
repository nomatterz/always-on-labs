package pipeline

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestCopyOfPodSharesFinding(t *testing.T) {
	expectInvestigation(t, false, 0, "api-7d9f8c5b4-x2kqz", "BackOff")
}

func TestOtherReasonIsInvestigated(t *testing.T) {
	expectInvestigation(t, true, 0, "api-7d9f8c5b4-x2kqz", "OOMKilling")
}

func TestOtherReleaseIsInvestigated(t *testing.T) {
	expectInvestigation(t, true, 0, "api-66d5c7f9b8-x2kqz", "BackOff")
}

func TestOldFindingIsNotShared(t *testing.T) {
	expectInvestigation(t, true, 2*time.Hour, "api-7d9f8c5b4-x2kqz", "BackOff")
}

func TestLatestCopyIsInvestigated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := store.New(time.Hour)
		var last store.Record
		for _, id := range []string{"bbbbb", "ccccc", "ddddd", "fffff"} {
			last = severe(s, "api-7d9f8c5b4-"+id, "BackOff")
			time.Sleep(time.Minute)
		}
		if got, _ := next(s, last.Resource.Group()); got.Name != last.Name {
			t.Errorf("got %s, want %s", got.Name, last.Name)
		}
	})
}

func TestEmptyFindingIsNotShared(t *testing.T) {
	s := store.New(time.Hour)
	s.SetFinding(severe(s, "api-7d9f8c5b4-bbbbb", "BackOff"), store.Finding{LimitReached: true, At: time.Now()})
	if _, ok := next(s, severe(s, "api-7d9f8c5b4-x2kqz", "BackOff").Resource.Group()); !ok {
		t.Error("the copy is not investigated")
	}
}

// expectInvestigation checks whether a pod needs its own investigation, some
// time after api-7d9f8c5b4-bbbbb got a finding for BackOff.
func expectInvestigation(t *testing.T, want bool, later time.Duration, name, reason string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := store.New(24 * time.Hour)
		s.SetFinding(severe(s, "api-7d9f8c5b4-bbbbb", "BackOff"), store.Finding{Text: "cause", At: time.Now()})
		time.Sleep(later)
		if _, got := next(s, severe(s, name, reason).Resource.Group()); got != want {
			t.Errorf("got %t, want %t", got, want)
		}
	})
}

// severe adds a pod with a problem of high severity.
func severe(s *store.Store, name, reason string) store.Record {
	res := store.Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: name}
	r := s.Add(res, store.Warning{Reason: reason, Count: 1, LastSeen: time.Now()})
	s.SetVerdict(r, store.Verdict{Attention: true, Ongoing: true, Severity: "high"})
	return r
}
