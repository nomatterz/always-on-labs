package reasoning

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestReflectionIsReadFromSubmitTool(t *testing.T) {
	got := reflect(t, []store.Issue{{Cluster: "a"}}, toolCall("submit_reflection", `{"headline":"s","first_step":"Check the disk."}`))
	if got.FirstStep != "Check the disk." {
		t.Errorf("got %q", got.FirstStep)
	}
}

func TestEmptyHeadlineIsAskedForAgain(t *testing.T) {
	if got := reflect(t, nil, submit(""), submit("s")); got.Headline != "s" {
		t.Errorf("got %q", got.Headline)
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
		toolCall("submit_reflection", `{"headline":"s","remember_keys":[]}`))
	if got.Headline != "s" {
		t.Errorf("got %q", got.Headline)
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
	return toolCall("submit_reflection", fmt.Sprintf(`{"headline":%q}`, headline))
}

func toolCall(name, arguments string) string {
	quoted, _ := json.Marshal(arguments)
	return strings.NewReplacer("NAME", name, "ARGS", string(quoted)).Replace(
		`{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"NAME","arguments":ARGS}}]}`)
}
