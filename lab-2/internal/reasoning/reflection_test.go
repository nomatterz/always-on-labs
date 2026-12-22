package reasoning

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestReflectionIsReadFromSubmitTool(t *testing.T) {
	got, _ := reflect(t, []store.Issue{{Cluster: "a", Waiting: true}},
		toolCall("submit_reflection", `{"health_summary":"s","opinions":[{"id":0,"reason":"It lasts.","investigate":true}]}`))
	if want := (store.Opinion{ID: 0, Reason: "It lasts.", Investigate: true}); len(got.Opinions) != 1 || got.Opinions[0] != want {
		t.Errorf("got %+v, want %+v", got.Opinions, want)
	}
}

func TestReflectionMustBeSubmitted(t *testing.T) {
	r, _, _ := newReasoner(t, 5, 5, answer)
	if _, err := r.Reflect(t.Context(), []store.Issue{{Cluster: "a"}}, nil); err == nil {
		t.Error("got no error")
	}
}

func TestSummaryIsKeptAsWritten(t *testing.T) {
	const summary = "Calls to node-1 fail with no healthy upstream."
	got, _ := reflect(t, severe, submit(summary)) // without asking the model again
	if got.Summary != summary {
		t.Errorf("got %q", got.Summary)
	}
}

func TestSevereIssueIsAddedToSummary(t *testing.T) {
	got, _ := reflect(t, severe, submit("A disk is filling up.")) // without asking the model again
	if got.Summary != "High severity: node-1. A disk is filling up." {
		t.Errorf("got %q", got.Summary)
	}
}

func TestUnknownFieldInReflectionIsIgnored(t *testing.T) {
	got, _ := reflect(t, []store.Issue{{Cluster: "a"}},
		toolCall("submit_reflection", `{"health_summary":"s","opinions":[],"remember_keys":[]}`))
	if got.Summary != "s" {
		t.Errorf("got %q", got.Summary)
	}
}

func TestMissingOpinionIsAskedForOnce(t *testing.T) {
	complete := toolCall("submit_reflection", `{"health_summary":"s","opinions":[{"id":0,"reason":"r","investigate":false}]}`)
	got, _ := reflect(t, []store.Issue{{Cluster: "a", Waiting: true}}, submit("s"), complete)
	if len(got.Opinions) != 1 {
		t.Errorf("got %d opinions, want 1", len(got.Opinions))
	}
}

func TestReflectionToolReachesChosenCluster(t *testing.T) {
	_, clusters := reflect(t, []store.Issue{{Cluster: "a"}, {Cluster: "b"}}, toolCall("pods_get", `{"context":"b"}`), submit("s"))
	if len(clusters) != 1 || clusters[0] != "b" {
		t.Errorf("tool reached %v, want b", clusters)
	}
}

func TestReflectionToolCannotReachOtherCluster(t *testing.T) {
	_, clusters := reflect(t, []store.Issue{{Cluster: "a"}, {Cluster: "b"}}, toolCall("pods_get", `{"context":"production"}`), submit("s"))
	if len(clusters) != 0 {
		t.Errorf("tool reached %v", clusters)
	}
}

var severe = []store.Issue{{Cluster: "a", Name: "node-1", Severity: "high", Attention: true, State: "open"}}

func TestNotesAreReadFromSubmitTool(t *testing.T) {
	got, _ := reflect(t, []store.Issue{{Cluster: "a"}},
		toolCall("submit_reflection", `{"health_summary":"s","opinions":[],"remember":[{"key":"k","text":"t"}],"forget":["old"]}`))
	if len(got.Remember) != 1 || got.Remember[0] != (store.Note{Key: "k", Text: "t"}) || len(got.Forget) != 1 || got.Forget[0] != "old" {
		t.Errorf("got %+v, want one note and one to forget", got)
	}
}

// reflect runs one pass. It also returns the cluster of each tool call.
func reflect(t *testing.T, issues []store.Issue, replies ...string) (store.Reflection, []string) {
	t.Helper()
	r, clusters, _ := newReasoner(t, 5, 5, replies...)
	got, err := r.Reflect(t.Context(), issues, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got, *clusters
}

func submit(summary string) string {
	return toolCall("submit_reflection", fmt.Sprintf(`{"health_summary":%q,"opinions":[]}`, summary))
}

func toolCall(name, arguments string) string {
	quoted, _ := json.Marshal(arguments)
	return strings.NewReplacer("NAME", name, "ARGS", string(quoted)).Replace(
		`{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"NAME","arguments":ARGS}}]}`)
}
