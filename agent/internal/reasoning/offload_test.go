package reasoning

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

func TestLargeToolResultIsNotSentToModel(t *testing.T) {
	if request := requestAfter(t, `{"context":"a"}`); len(request) > 10_000 || !strings.Contains(request, "result_id") {
		t.Errorf("model got %d bytes, want a preview with an id", len(request))
	}
}

func TestModelCanSearchLargeToolResult(t *testing.T) {
	request := requestAfter(t, `{"context":"a"}`, toolCall(readResult, `{"result_id":1,"pattern":"TAG = "}`))
	if !strings.Contains(request, "v1.0.1") || len(request) > 10_000 {
		t.Errorf("model got %d bytes, want the last tag and little else", len(request))
	}
}

func TestReadStopsAtLimitAndSaysWhereToGoOn(t *testing.T) {
	o := saved(t, 100, strings.Repeat("0123456789\n", 50))
	got, err := o.read(readArgs{ResultID: 1, FromLine: 3})
	if err != nil || !strings.HasPrefix(got, "3: ") || !strings.HasSuffix(got, "go on with from_line 7.") {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestMatchInLongLineIsShown(t *testing.T) {
	o := saved(t, 16_000, strings.Repeat("x", 5000)+"needle"+strings.Repeat("x", 5000))
	got, err := o.read(readArgs{ResultID: 1, Pattern: "needle"})
	if err != nil || !strings.Contains(got, "needle") || len(got) > 500 {
		t.Errorf("got %d bytes, %v, want the part with the match", len(got), err)
	}
}

func TestUnknownResultIsAnError(t *testing.T) {
	if _, err := saved(t, 100, "text").read(readArgs{ResultID: 2}); err == nil {
		t.Error("got no error")
	}
}

func TestJSONIsSavedWithOneLinePerValue(t *testing.T) {
	flat, _, _ := flatten(`{"items":[{"name":"a","id":12345678901234567890},{"ok":true}]}`)
	want := `.items[0].id = 12345678901234567890
.items[0].name = "a"
.items[1].ok = true`
	if flat != want {
		t.Errorf("got %s, want %s", flat, want)
	}
}

func TestFieldsAtTheTopComeFirst(t *testing.T) {
	_, fields, _ := flatten(`[{"author":{"name":"a"},"tag":"v1"},{"tag":"v2"}]`)
	if got, want := strings.Join(fields, " "), "[].tag [].author.name"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestTextIsNotFlattened(t *testing.T) {
	if _, _, ok := flatten("a log line"); ok {
		t.Error("text was taken for JSON")
	}
}

func TestNestedJSONCannotUseUpMemory(t *testing.T) {
	text := strings.Repeat(`{"a":`, 9000) + "[" + strings.Repeat("1,", 100_000) + "1]" + strings.Repeat("}", 9000)
	if flat, _, ok := flatten(text); ok {
		t.Errorf("%d bytes became %d", len(text), len(flat))
	}
}

func TestModelIsToldTheFields(t *testing.T) {
	if request := requestAfter(t, `{"context":"a"}`); !strings.Contains(request, "[].Tag") {
		t.Errorf("model got %s, want the field for the tag", request)
	}
}

func TestSearchesDoNotCountAsCalls(t *testing.T) {
	search := toolCall(readResult, `{"result_id":1,"pattern":"x"}`)
	f, clusters := investigate(t, 2, 3, search, search, callTool, callTool, answer)
	if f.Text != "The image does not exist." || f.LimitReached || len(clusters) != 2 {
		t.Errorf("got %+v and %d other tool calls, want an answer after 2", f, len(clusters))
	}
}

func TestEndlessSearchesStop(t *testing.T) {
	search := toolCall(readResult, `{"result_id":1,"pattern":"x"}`)
	f, _ := investigate(t, 2, 3, slices.Repeat([]string{search}, 20)...)
	if !f.LimitReached {
		t.Errorf("got %+v, want the limit to be reached", f)
	}
}

func TestSavedResultsAreDeleted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	requestAfter(t, `{"context":"a"}`)
	if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
		t.Errorf("got %v, %v, want an empty folder", left, err)
	}
}

// saved returns an offloaded with text as result 1.
func saved(t *testing.T, limit int, text string) *offloaded {
	t.Helper()
	o := &offloaded{limit: limit, dir: t.TempDir()}
	if err := os.WriteFile(o.path(1), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return o
}

// requestAfter returns the last request to the model after it called a tool that
// returns many releases with long notes, and then made calls.
func requestAfter(t *testing.T, arguments string, calls ...string) string {
	t.Helper()
	type release struct{ Notes, Tag string }
	releases := []release{}
	for range 30 {
		releases = append(releases, release{strings.Repeat("note ", 2000), "v1.1.0"})
	}
	releases = append(releases, release{"", "v1.0.1"})
	text, err := json.Marshal(releases)
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "fake"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "list"}, func(context.Context, *mcp.CallToolRequest, map[string]any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil, nil
	})
	configured, err := New(t.Context(), Config{Provider: "openai", Model: "m", AgentMCP: server})
	if err != nil {
		t.Fatal(err)
	}
	r, _, request := newReasoner(t, 5, 5, append(append([]string{toolCall("agent_list", arguments)}, calls...), answer)...)
	r.kubernetes = configured.agentTools
	if _, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}}); err != nil {
		t.Fatal(err)
	}
	return *request
}
