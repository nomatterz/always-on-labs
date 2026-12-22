package store

import (
	"testing"
	"time"
)

func TestReasonOfReflectionIsStored(t *testing.T) {
	s, r := dismissed()
	s.SetReflection(s.ToReflect(), Reflection{Opinions: []Opinion{{ID: 0, Reason: "harmless"}}})
	if got := s.Get(r.Resource).Reflection; got != "harmless" {
		t.Errorf("got %q", got)
	}
}

func TestOverruledRecordStaysFlagged(t *testing.T) {
	s, r := dismissed()
	s.SetReflection(s.ToReflect(), Reflection{Opinions: []Opinion{{ID: 0, Investigate: true}}})
	s.SetVerdict(r, Verdict{})
	if !s.Get(r.Resource).Verdict.Attention {
		t.Error("a later verdict dismissed it again")
	}
}

func TestChosenRecordSaysSo(t *testing.T) {
	s, r := dismissed()
	s.SetReflection(s.ToReflect(), Reflection{Opinions: []Opinion{{ID: 0, Investigate: true}}})
	s.SetFinding(s.Get(r.Resource), Finding{Text: "cause"})
	if got := s.Get(r.Resource); !got.Chosen || !got.Overruled {
		t.Errorf("got chosen %t and overruled %t after the investigation", got.Chosen, got.Overruled)
	}
}

func TestNextReflectionIsAfterInterval(t *testing.T) {
	s, _ := dismissed()
	s.ReflectionInterval = time.Minute
	s.SetReflection(s.ToReflect(), Reflection{})
	if got := s.Reflections(); got.Runs != 1 || got.Next.Sub(got.Last) != time.Minute {
		t.Errorf("got %+v", got)
	}
}

func TestOpinionOnUnknownResourceIsIgnored(t *testing.T) {
	s, r := dismissed()
	s.SetReflection(s.ToReflect(), Reflection{Opinions: []Opinion{{ID: 7, Investigate: true}}})
	if s.Get(r.Resource).Verdict.Attention {
		t.Error("record was flagged")
	}
}

func TestReflectionStartsFewInvestigations(t *testing.T) {
	s := New(time.Hour)
	var opinions []Opinion
	for i, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		r := s.Add(Resource{Kind: "Node", Name: name}, Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
		s.SetVerdict(r, Verdict{})
		opinions = append(opinions, Opinion{ID: i, Investigate: true})
	}
	if got := s.SetReflection(s.ToReflect(), Reflection{Opinions: opinions}); len(got) != s.MaxInvestigations {
		t.Errorf("got %d investigations, want %d", len(got), s.MaxInvestigations)
	}
}

func TestSummaryIsOutdatedAfterNewWarning(t *testing.T) {
	s, r := dismissed()
	s.SetReflection(s.ToReflect(), Reflection{Summary: "summary"})
	s.Add(r.Resource, Warning{Reason: "Worse", Count: 1, LastSeen: time.Now()})
	if !s.Health().Outdated {
		t.Error("summary is not outdated")
	}
}

func TestNoteWithKnownKeyIsReplaced(t *testing.T) {
	expectNote(t, "new", Reflection{Remember: []Note{{"k", "new"}}})
}

func TestNoteIsKeptWhenNotMentioned(t *testing.T) {
	expectNote(t, "old", Reflection{})
}

func TestNoteIsForgotten(t *testing.T) {
	expectNote(t, "", Reflection{Forget: []string{"k"}})
}

// expectNote checks the text of note k, which was "old" before a reflection.
func expectNote(t *testing.T, want string, result Reflection) {
	t.Helper()
	s := New(time.Hour)
	s.SetReflection(nil, Reflection{Remember: []Note{{"k", "old"}}})
	s.SetReflection(nil, result)
	got := ""
	for _, n := range s.Health().Notes {
		got += n.Text
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQuietIssueStillWaitsForReflection(t *testing.T) {
	s := New(time.Hour)
	r := s.Add(Resource{Kind: "Pod", Name: "web"}, Warning{Reason: "OOMKilling", Count: 1, LastSeen: time.Now().Add(-20 * time.Minute)})
	s.SetVerdict(r, Verdict{Attention: true, Harm: true})
	if got := s.ToReflect(); len(got) != 1 {
		t.Errorf("got %d resources, want 1", len(got))
	}
}

func dismissed() (*Store, Record) {
	s := New(time.Hour)
	r := s.Add(Resource{Kind: "Node", Name: "node"}, Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
	s.SetVerdict(r, Verdict{})
	return s, r
}

func TestRepeatedOpinionTakesOneInvestigation(t *testing.T) {
	s := New(time.Hour)
	s.MaxInvestigations = 2
	for _, name := range []string{"a", "b"} {
		r := s.Add(Resource{Kind: "Node", Name: name}, Warning{Reason: "Bad", Count: 1, LastSeen: time.Now()})
		s.SetVerdict(r, Verdict{Attention: true})
	}
	chosen := s.SetReflection(s.ToReflect(), Reflection{Opinions: []Opinion{{ID: 0, Investigate: true}, {ID: 0, Investigate: true}, {ID: 1, Investigate: true}}})
	if len(chosen) != 2 || chosen[0] == chosen[1] {
		t.Errorf("got %v, want both nodes", chosen)
	}
}
