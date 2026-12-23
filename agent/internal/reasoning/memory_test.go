package reasoning

import (
	"testing"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

func TestPatternIsSavedWithTool(t *testing.T) {
	got := reflectOnPast(t, toolCall("save_pattern", `{"key":"k","title":"t","text":"t","issues":["old","new"]}`), submit("s"))
	if len(got.Patterns) != 1 || got.Patterns[0].Key != "k" {
		t.Errorf("got %+v", got.Patterns)
	}
}

func TestPatternWithUnknownIssueIsRefused(t *testing.T) {
	m := &memoryChanges{past: past}
	if m.savePattern(store.Pattern{Key: "k", Title: "t", Text: "t", Issues: []string{"old", "made up"}}) == "" {
		t.Error("it was saved")
	}
}

func TestPatternWithOneIssueIsRefused(t *testing.T) {
	m := &memoryChanges{past: past}
	if m.savePattern(store.Pattern{Key: "k", Title: "t", Text: "t", Issues: []string{"old", "old"}}) == "" {
		t.Error("it was saved")
	}
}

func TestPatternWithoutTitleIsRefused(t *testing.T) {
	m := &memoryChanges{past: past}
	if m.savePattern(store.Pattern{Key: "k", Text: "t", Issues: []string{"old", "new"}}) == "" {
		t.Error("it was saved")
	}
}

func TestPatternIsRemovedWithTool(t *testing.T) {
	got := reflectOnPast(t, toolCall("remove_pattern", `{"key":"known"}`), toolCall("drop_facts", `{"issues":["old"]}`), submit("s"))
	if len(got.Remove) != 1 {
		t.Errorf("got %v", got.Remove)
	}
}

func TestProtectedFactsCannotBeDropped(t *testing.T) {
	got := reflectOnPast(t, toolCall("drop_facts", `{"issues":["new"]}`), toolCall("drop_facts", `{"issues":["old"]}`), submit("s"))
	if len(got.Drop) != 1 || got.Drop[0] != "old" {
		t.Errorf("got %v, want only the old one", got.Drop)
	}
}

func TestFactsMustBeDecidedAbout(t *testing.T) {
	got := reflectOnPast(t, submit("s"), toolCall("drop_facts", `{"issues":["old"]}`), submit("s"))
	if len(got.Drop) != 1 {
		t.Error("the model was not asked again")
	}
}

func TestReflectionCannotReachCluster(t *testing.T) {
	r, clusters, _ := newReasoner(t, 5, 5, toolCall("pods_get", `{"context":"a"}`), submit("s"))
	_, _ = r.Reflect(t.Context(), store.ReflectionInput{Issues: []store.Issue{{Cluster: "a"}}})
	if len(*clusters) != 0 {
		t.Errorf("a tool reached %v", *clusters)
	}
}

func TestReflectionHasItsOwnModel(t *testing.T) {
	r, _, _ := newReasoner(t, 5, 5, submit("s"))
	r.model, r.reflectionModel = nil, r.model // would crash if it asked the other one
	if _, err := r.Reflect(t.Context(), store.ReflectionInput{}); err != nil {
		t.Error(err)
	}
}

// past has one issue to decide about, and one that is protected.
var past = []store.PastIssue{{ID: "new", Facts: "all"}, {ID: "old", Facts: "all", Decide: true}}

func reflectOnPast(t *testing.T, replies ...string) store.Reflection {
	t.Helper()
	r, _, _ := newReasoner(t, 5, 5, replies...)
	got, err := r.Reflect(t.Context(), store.ReflectionInput{Past: past, Patterns: []store.Pattern{{Key: "known", Text: "t", Issues: []string{"a", "b"}}}})
	if err != nil {
		t.Fatal(err)
	}
	return got
}
