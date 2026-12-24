package mcpserver

import (
	"context"
	"encoding/json"
	"maps"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nomatterz/always-on-labs/agent/internal/decision"
	"github.com/nomatterz/always-on-labs/agent/internal/durable"
	"github.com/nomatterz/always-on-labs/agent/internal/servicemap"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

func TestOnlyFlaggedResourcesAreIssues(t *testing.T) {
	expectIssues(t, map[string]any{"namespace": "calm"})
}

func TestCopiesOfPodAreOneIssue(t *testing.T) {
	expectIssues(t, map[string]any{"name": "db-1"}, "db-*")
}

func TestMostSevereIssueComesFirst(t *testing.T) {
	expectIssues(t, map[string]any{}, "node", "db-*", "old")
}

func TestIssuesAreFilteredBySeverity(t *testing.T) {
	expectIssues(t, map[string]any{"severity": "high"}, "node")
}

func TestIssueWithoutRecentWarningIsQuiet(t *testing.T) {
	expectIssues(t, map[string]any{"state": "quiet"}, "old")
}

func TestUnknownFilterValueIsAnError(t *testing.T) {
	if res := call(t, "get_issues", map[string]any{"severity": "urgent"}); !res.IsError {
		t.Error("got no error")
	}
}

func TestHealthCountsOnlyOpenIssues(t *testing.T) {
	var got health
	decode(t, call(t, "get_health", nil), &got)
	if want := map[decision.Severity]int{decision.Medium: 1, decision.High: 1}; !maps.Equal(got.OpenIssues, want) {
		t.Errorf("got %v, want %v", got.OpenIssues, want)
	}
}

func TestEventsIncludeDismissedOnes(t *testing.T) {
	var got eventsOutput
	decode(t, call(t, "get_events", map[string]any{"namespace": "calm"}), &got)
	if len(got.Events) != 1 {
		t.Errorf("got %+v, want the event in namespace calm", got.Events)
	}
}

func TestNewestEventComesFirst(t *testing.T) {
	var got eventsOutput
	decode(t, call(t, "get_events", nil), &got)
	if last := got.Events[len(got.Events)-1].Name; last != "old" {
		t.Errorf("got %s last, want old", last)
	}
}

func TestUsageIsReturnedByModel(t *testing.T) {
	var got usageOutput
	decode(t, call(t, "get_usage", nil), &got)
	if got.Today["m"].Requests != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestToolsDoNotDescribeTheirResults(t *testing.T) {
	client, server := mcp.NewInMemoryTransports()
	if _, err := New(store.New(time.Hour), &usage.Counter{}, servicemap.New(nil, nil)).Connect(t.Context(), server, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.OutputSchema != nil {
			t.Errorf("%s has an output schema, which the models pay for at each run", tool.Name)
		}
	}
}

func decode(t *testing.T, res *mcp.CallToolResult, into any) {
	t.Helper()
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func expectIssues(t *testing.T, filter map[string]any, want ...string) {
	t.Helper()
	var out issuesOutput
	decode(t, call(t, "get_issues", filter), &out)
	var got []string
	for _, i := range out.Issues {
		got = append(got, i.Name)
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// call calls a tool of a server with a few records, over HTTP.
func call(t *testing.T, tool string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	records := store.New(time.Hour)
	add := func(namespace, kind, name string, attention bool, ago time.Duration) {
		r := records.Add(store.Resource{Cluster: "a", Namespace: namespace, Kind: kind, Name: name},
			store.Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now().Add(-ago)})
		severity := decision.Low
		if attention {
			severity = decision.Medium
		}
		if kind == "Node" {
			severity = decision.High
		}
		records.SetVerdict(r, store.Verdict{Attention: attention, Ongoing: true, Severity: severity})
	}
	add("calm", "Pod", "fine", false, 0)
	add("default", "Pod", "db-0", true, 0)
	add("default", "Pod", "db-1", true, 0)
	add("default", "Pod", "old", true, 30*time.Minute)
	add("", "Node", "node", true, time.Minute)

	unread := servicemap.New(nil, nil)
	counter := &usage.Counter{}
	if err := counter.Request(t.Context(), "m"); err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(Handler(New(records, counter, unread)))
	t.Cleanup(web.Close)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).
		Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestStatusIsScheduled(t *testing.T) {
	var got statusOutput
	decode(t, callStatuses(t, "schedule_status", map[string]any{"minutes": 12}), &got)
	if want := start.Add(12 * time.Minute); !got.Due.Equal(want) || got.Until != nil {
		t.Errorf("got %+v, want one at %s", got, want)
	}
}

func TestStatusIsRepeated(t *testing.T) {
	var got statusOutput
	decode(t, callStatuses(t, "schedule_status", map[string]any{"minutes": 12, "repeat": true, "hours": 2}), &got)
	if want := start.Add(2 * time.Hour); got.Until == nil || !got.Until.Equal(want) {
		t.Errorf("got %+v, want until %s", got, want)
	}
}

func TestStatusIsCancelled(t *testing.T) {
	if res := callStatuses(t, "cancel_status", nil); res.IsError {
		t.Errorf("got %+v", res.Content)
	}
}

var start = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

type fakeStatuses struct{}

func (fakeStatuses) Schedule(_ context.Context, minutes int, _ bool, hours int) (durable.Status, error) {
	return durable.Status{Due: start.Add(time.Duration(minutes) * time.Minute), Until: start.Add(time.Duration(hours) * time.Hour)}, nil
}

func (fakeStatuses) Cancel(context.Context) error { return nil }

func callStatuses(t *testing.T, tool string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	server := New(store.New(time.Hour), nil, nil)
	AddStatuses(server, fakeStatuses{})
	web := httptest.NewServer(Handler(server))
	defer web.Close()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res
}
