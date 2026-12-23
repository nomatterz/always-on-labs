package memory

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/xray"
)

const first, second = "a shop/Pod/db 2026-12-21 14:05", "a shop/Pod/db 2026-12-22 14:05"

var often = store.Pattern{Key: "db fails", Title: "Fails daily", Text: "db fails every day.", Issues: []string{first, second}}

func TestPatternIsThereAfterRestart(t *testing.T) {
	m := reflectOn(t, 0, store.Reflection{Patterns: []store.Pattern{often}})
	records := store.New(time.Hour)
	if err := restarted(m).load(t.Context(), records); err != nil {
		t.Fatal(err)
	}
	if got := records.Health().Patterns; !reflect.DeepEqual(got, []store.Pattern{often}) {
		t.Errorf("got %+v, want %+v", got, often)
	}
}

func TestPatternWithoutTitleIsRead(t *testing.T) { // from an older version
	got := parsePatterns("Patterns.\n## db fails\ndb fails every day.\n- " + first + "\n")
	if len(got) != 1 || got[0].Text != "db fails every day." {
		t.Errorf("got %+v", got)
	}
}

func TestPatternNeedsTwoKnownIssues(t *testing.T) {
	expectPatterns(t, nil, store.Reflection{Patterns: []store.Pattern{{Key: "k", Text: "t", Issues: []string{first, "made up"}}}})
}

func TestPatternGrows(t *testing.T) {
	got := updatePatterns([]store.Pattern{often}, store.Reflection{Patterns: []store.Pattern{{Key: "db fails", Text: "new", Issues: []string{"third"}}}}, map[string]bool{"third": true})
	if len(got) != 1 || got[0].Text != "new" || len(got[0].Issues) != 3 {
		t.Errorf("got %+v, want one with three issues", got)
	}
}

func TestPatternIsRemoved(t *testing.T) {
	expectPatterns(t, []store.Pattern{often}, store.Reflection{Remove: []string{"db fails"}})
}

func TestFactsInPatternAreDropped(t *testing.T) {
	expectFacts(t, false, 12*time.Hour, store.Reflection{Patterns: []store.Pattern{often}})
}

func TestUnneededFactsAreDropped(t *testing.T) {
	expectFacts(t, false, 12*time.Hour, store.Reflection{Drop: []string{first}})
}

func TestOldPatternDoesNotDropFacts(t *testing.T) {
	m := reflectOn(t, 0, store.Reflection{})
	m.setPatterns([]store.Pattern{often}, store.New(time.Hour))
	reflectAgain(t, m, store.Reflection{})
	if facts, _ := m.xray.Read(t.Context(), "a", "shop.Pod.db.20261221T1405"); facts == "" {
		t.Error("they are gone")
	}
}

func TestReflectionGetsProtectedFacts(t *testing.T) {
	m := reflectOn(t, 100*365*24*time.Hour, store.Reflection{})
	if in := reflectAgain(t, m, store.Reflection{}); in.Past[0].Facts == "" || in.Past[0].Decide {
		t.Errorf("got %+v, want facts but no decision", in.Past[0])
	}
}

func TestUndecidedFactsAreKept(t *testing.T) {
	expectFacts(t, true, 12*time.Hour, store.Reflection{})
}

func TestProtectedFactsAreKept(t *testing.T) {
	expectFacts(t, true, 100*365*24*time.Hour, store.Reflection{Patterns: []store.Pattern{often}, Drop: []string{first}})
}

func TestIssueWithoutFactsStaysListed(t *testing.T) {
	m := reflectOn(t, 12*time.Hour, store.Reflection{Drop: []string{first, second}})
	got := listed(t, restarted(m))
	if len(got) != 2 || !got[0].NoFacts || !got[1].NoFacts {
		t.Errorf("got %+v, want both without facts", got)
	}
}

func TestNothingIsDueOnceDecided(t *testing.T) {
	if reflectOn(t, 12*time.Hour, store.Reflection{Drop: []string{first, second}}).Due(store.New(time.Hour)) {
		t.Error("something is due")
	}
}

func TestNewPastIssueIsDue(t *testing.T) {
	m := reflectOn(t, 100*365*24*time.Hour, store.Reflection{})
	save(m, quiet("db-0", monday.AddDate(0, 0, 2)))
	if !m.Due(store.New(time.Hour)) {
		t.Error("nothing is due")
	}
}

func TestPatternThatWasNotSavedIsDueAgain(t *testing.T) {
	m := reflectOn(t, 100*365*24*time.Hour, store.Reflection{})
	records := store.New(time.Hour)
	m.reviewed = 0
	_, _ = m.Reflect(func(context.Context, store.ReflectionInput) (store.Reflection, error) {
		m.xray = xray.New("http://127.0.0.1:1", "") // goes down meanwhile
		return store.Reflection{Patterns: []store.Pattern{often}}, nil
	}, records)(t.Context(), store.ReflectionInput{})
	if !m.Due(records) {
		t.Error("nothing is due")
	}
}

func TestInvestigationIsToldAboutPattern(t *testing.T) {
	m := reflectOn(t, 0, store.Reflection{Patterns: []store.Pattern{often}})
	if got := earlier(t, m, "db-0"); len(got) == 0 || got[0] != "Pattern in 2 issues: db fails every day." {
		t.Errorf("got %q, want the pattern first", got)
	}
}

// expectPatterns expects no pattern after a reflection on old ones.
func expectPatterns(t *testing.T, old []store.Pattern, result store.Reflection) {
	t.Helper()
	if got := updatePatterns(old, result, map[string]bool{first: true, second: true}); len(got) != 0 {
		t.Errorf("got %+v, want none", got)
	}
}

// expectFacts checks whether the facts of the first issue are there after a reflection.
func expectFacts(t *testing.T, want bool, protect time.Duration, result store.Reflection) {
	t.Helper()
	m := reflectOn(t, protect, result)
	facts, err := m.xray.Read(t.Context(), "a", "shop.Pod.db.20261221T1405")
	if err != nil || (facts != "") != want {
		t.Errorf("got %q and %v, want facts: %t", facts, err, want)
	}
}

// reflectOn returns a memory with two issues, after a reflection with a result.
func reflectOn(t *testing.T, protect time.Duration, result store.Reflection) *Memory {
	t.Helper()
	m := newMemory(fakeXRay(t))
	m.protect = protect
	save(m, quiet("db-0", monday), quiet("db-0", monday.AddDate(0, 0, 1)))
	reflectAgain(t, m, result)
	return m
}

// reflectAgain runs a reflection with a result, and returns what it was told.
func reflectAgain(t *testing.T, m *Memory, result store.Reflection) (got store.ReflectionInput) {
	t.Helper()
	next := func(_ context.Context, in store.ReflectionInput) (store.Reflection, error) {
		got = in
		return result, nil
	}
	if _, err := m.Reflect(next, store.New(time.Hour))(t.Context(), store.ReflectionInput{}); err != nil {
		t.Fatal(err)
	}
	return got
}
