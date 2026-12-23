package reasoning

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestReflectionIsReadFromSubmitTool(t *testing.T) {
	got := reflect(t, []store.Issue{{Cluster: "a", Waiting: true}},
		toolCall("submit_reflection", `{"headline":"s","opinions":[{"id":0,"reason":"It lasts.","investigate":true}]}`))
	if want := (store.Opinion{ID: 0, Reason: "It lasts.", Investigate: true}); len(got.Opinions) != 1 || got.Opinions[0] != want {
		t.Errorf("got %+v, want %+v", got.Opinions, want)
	}
}

func TestReflectionMustBeSubmitted(t *testing.T) {
	r, _, _ := newReasoner(t, 5, 5, answer)
	if _, err := r.Reflect(t.Context(), store.ReflectionInput{Issues: []store.Issue{{Cluster: "a"}}}); err == nil {
		t.Error("got no error")
	}
}

func TestSevereIssueIsAddedToResources(t *testing.T) {
	got := reflect(t, severe, submit("A disk is filling up.")) // without asking the model again
	if len(got.Resources) != 1 || got.Resources[0] != 0 {
		t.Errorf("got %v, want the severe issue", got.Resources)
	}
}

func TestUnknownFieldInReflectionIsIgnored(t *testing.T) {
	got := reflect(t, []store.Issue{{Cluster: "a"}},
		toolCall("submit_reflection", `{"headline":"s","opinions":[],"remember_keys":[]}`))
	if got.Headline != "s" {
		t.Errorf("got %q", got.Headline)
	}
}

func TestMissingOpinionIsAskedForOnce(t *testing.T) {
	complete := toolCall("submit_reflection", `{"headline":"s","opinions":[{"id":0,"reason":"r","investigate":false}]}`)
	got := reflect(t, []store.Issue{{Cluster: "a", Waiting: true}}, submit("s"), complete)
	if len(got.Opinions) != 1 {
		t.Errorf("got %d opinions, want 1", len(got.Opinions))
	}
}

var severe = []store.Issue{{Cluster: "a", Name: "node-1", Severity: "high", Attention: true, State: "open"}}

// reflect runs one pass.
func reflect(t *testing.T, issues []store.Issue, replies ...string) store.Reflection {
	t.Helper()
	r, _, _ := newReasoner(t, 5, 5, replies...)
	got, err := r.Reflect(t.Context(), store.ReflectionInput{Issues: issues})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func submit(headline string) string {
	return toolCall("submit_reflection", fmt.Sprintf(`{"headline":%q,"opinions":[]}`, headline))
}

func toolCall(name, arguments string) string {
	quoted, _ := json.Marshal(arguments)
	return strings.NewReplacer("NAME", name, "ARGS", string(quoted)).Replace(
		`{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"NAME","arguments":ARGS}}]}`)
}
