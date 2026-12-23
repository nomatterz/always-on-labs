package store

import (
	"testing"
	"time"
)

func TestNextReflectionIsKnown(t *testing.T) {
	s, _ := flaggedNode()
	next := time.Now().Add(time.Minute)
	s.SetReflection(s.OpenIssues(), Reflection{}, next)
	if got := s.Reflections(); got.Runs != 1 || !got.Next.Equal(next) {
		t.Errorf("got %+v", got)
	}
}

func TestHeadlineNamesOnlyKnownResources(t *testing.T) {
	s, r := flaggedNode()
	s.SetReflection(s.OpenIssues(), Reflection{Headline: "headline", Resources: []int{0, 0, 7, -1}}, time.Time{})
	if got := s.Health().Resources; len(got) != 1 || got[0] != r.Resource.Group() {
		t.Errorf("got %v, want only %v", got, r.Resource)
	}
}

func TestHeadlineIsOutdatedAfterNewWarning(t *testing.T) {
	s, r := flaggedNode()
	s.SetReflection(s.OpenIssues(), Reflection{Headline: "headline"}, time.Time{})
	s.Add(r.Resource, Warning{Reason: "Worse", Count: 1, LastSeen: time.Now()})
	if !s.Health().Outdated {
		t.Error("headline is not outdated")
	}
}

func flaggedNode() (*Store, Record) {
	s := New(time.Hour)
	r := s.Add(Resource{Kind: "Node", Name: "node"}, Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
	s.SetVerdict(r, Verdict{Attention: true})
	return s, r
}
