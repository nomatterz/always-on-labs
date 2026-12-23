package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

var monday = time.Date(2026, 12, 21, 14, 5, 0, 0, time.UTC)

func TestInvestigationIsToldAboutEarlierIssue(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("cart-7884c5d44-x9tjv", monday))
	if got := earlier(t, m, "cart-7884c5d44-x9tjv"); len(got) != 1 || !strings.Contains(got[0], "2026-12-21 14:05") {
		t.Errorf("got %q, want the issue of Monday", got)
	}
}

func TestEarlierIssueIsFoundAfterNewVersion(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("cart-7884c5d44-x9tjv", monday))
	if got := earlier(t, m, "cart-74cbccc8d8-2n8cm"); len(got) != 1 {
		t.Errorf("got %q, want the issue of the version before", got)
	}
}

func TestIssueOfOtherWorkloadIsLeftOut(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("cart-7884c5d44-x9tjv", monday))
	if got := earlier(t, m, "payment-7884c5d44-x9tjv"); len(got) != 0 {
		t.Errorf("got %q, want nothing", got)
	}
}

func TestNewestIssueComesFirst(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("db-0", monday), quiet("db-0", monday.AddDate(0, 0, 1)))
	if got := earlier(t, m, "db-0"); len(got) != 2 || !strings.Contains(got[0], "2026-12-22") {
		t.Errorf("got %q, want both, that of Tuesday first", got)
	}
}

func TestIssueUnderInvestigationIsNotEarlier(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	save(m, i)
	if got := earlier(t, m, "db-0", i); len(got) != 0 {
		t.Errorf("got %q, want nothing", got)
	}
}

func TestIssueThatEndedWhileAgentWasDownIsEarlier(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	i.State = store.Open
	save(m, i)
	if got := earlier(t, m, "db-0", quiet("db-0", monday.AddDate(0, 0, 1))); len(got) != 1 {
		t.Errorf("got %q, want the issue of Monday", got)
	}
}

func TestFailingCallSurvivesRestart(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	i.Service = &servicemap.Facts{Service: "shop/db", Calls: []servicemap.Link{{Service: "shop/disk", FailedPercent: 5}}}
	save(m, i)
	i.Service = nil
	save(m, i) // which knows nothing of the first
	if got := earlier(t, m, "db-0"); len(got) != 1 || !strings.Contains(got[0], "shop/db to shop/disk") {
		t.Errorf("got %q, want the call that failed", got)
	}
}

func TestEndOfIssueIsSaved(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	i.State, i.Resolved, i.Resolution = store.Resolved, monday.Add(time.Hour), "Pod db-0 is healthy again"
	save(m, i)
	if got := earlier(t, m, "db-0"); len(got) != 1 || !strings.Contains(got[0], "UTC: Pod db-0 is healthy again") {
		t.Errorf("got %q, want how it ended", got)
	}
}

func TestConclusionIsNotSaved(t *testing.T) {
	i := quiet("db-0", monday)
	i.Finding = "Root cause: the moon"
	if got := issueText(i, nil); strings.Contains(got, "moon") {
		t.Errorf("got %q, want only facts", got)
	}
}

func TestFailingCallIsKeptAfterItRecovered(t *testing.T) {
	m := newMemory(fakeXRay(t))
	s := newSaved()
	i := quiet("db-0", monday)
	i.Service = &servicemap.Facts{Service: "shop/db", CalledBy: []servicemap.Link{{Service: "shop/cart", FailedPercent: 80}}}
	m.saveIssues(t.Context(), []store.Issue{i}, s)
	i.Service = nil
	i.Reasons, i.Notes = append(i.Reasons, "Killing"), append(i.Notes, "stopped")
	m.saveIssues(t.Context(), []store.Issue{i}, s)
	if got := earlier(t, m, "db-0"); len(got) != 1 || !strings.Contains(got[0], "shop/cart to shop/db") {
		t.Errorf("got %q, want the call that failed", got)
	}
}

func TestInvestigationWorksWithoutXRay(t *testing.T) {
	if got := earlier(t, newMemory("http://127.0.0.1:1"), "db-0"); len(got) != 0 {
		t.Errorf("got %q, want nothing", got)
	}
}

func TestReasonOfStopIsSaved(t *testing.T) {
	m := newMemory(fakeXRay(t))
	m.clusters = failedPod(t, new(atomic.Int32))
	i := quiet("db-0", monday)
	i.Warnings = 1
	save(m, i)
	if got := earlier(t, m, "db-0"); len(got) != 1 || !strings.Contains(got[0], "OOMKilled") {
		t.Errorf("got %q, want why it stopped", got)
	}
}

func TestKubernetesIsOnlyAskedAfterNewWarning(t *testing.T) {
	m, s := newMemory(fakeXRay(t)), newSaved()
	var requests atomic.Int32
	m.clusters = failedPod(t, &requests)
	i := quiet("db-0", monday)
	i.Warnings = 1
	m.saveIssues(t.Context(), []store.Issue{i}, s)
	asked := requests.Load()
	m.saveIssues(t.Context(), []store.Issue{i}, s)
	if now := requests.Load(); asked == 0 || now != asked {
		t.Errorf("asked %d times, then %d, want no more without a new warning", asked, now)
	}
}

func TestInvestigationGetsFacts(t *testing.T) {
	m := newMemory(fakeXRay(t))
	m.clusters = failedPod(t, new(atomic.Int32))
	if got := investigated(t, m, "db-0").Facts; len(got) != 1 || !strings.Contains(got[0], "OOMKilled") {
		t.Errorf("got %q, want why it stopped", got)
	}
}

var checkout, payment = servicemap.Service{Cluster: "a", Namespace: "shop", Name: "checkout"}, servicemap.Service{Cluster: "a", Namespace: "shop", Name: "payment"}

func TestRelationKeepsItsFirstTimeAfterRestart(t *testing.T) {
	url := fakeXRay(t)
	for day := range 2 { // each with a new agent
		newMemory(url).saveServices(t.Context(), []servicemap.Connection{{Client: checkout, Server: payment}}, monday.AddDate(0, 0, day))
	}
	expectRelations(t, url, "- calls shop/payment, first seen 2026-12-21 14:05 UTC")
}

func TestRelationWithoutCallsIsKeptAsMissing(t *testing.T) {
	url := fakeXRay(t)
	email := servicemap.Service{Cluster: "a", Namespace: "shop", Name: "email"}
	m := newMemory(url)
	m.saveServices(t.Context(), []servicemap.Connection{{Client: checkout, Server: payment}, {Client: checkout, Server: email}}, monday)
	for day := 1; day < 3; day++ { // the second time must not move the date
		m.saveServices(t.Context(), []servicemap.Connection{{Client: checkout, Server: payment}}, monday.AddDate(0, 0, day))
	}
	expectRelations(t, url, "- calls shop/email, first seen 2026-12-21 14:05 UTC, missing since 2026-12-22 14:05 UTC\n- calls shop/payment, first seen 2026-12-21 14:05 UTC")
}

func TestRelationThatReturnsIsNoLongerMissing(t *testing.T) {
	url := fakeXRay(t)
	m, frontend := newMemory(url), servicemap.Service{Cluster: "a", Namespace: "shop", Name: "frontend"}
	both := []servicemap.Connection{{Client: checkout, Server: payment}, {Client: frontend, Server: checkout}}
	m.saveServices(t.Context(), both[:1], monday)
	m.saveServices(t.Context(), both[1:], monday.AddDate(0, 0, 1))
	m.saveServices(t.Context(), both, monday.AddDate(0, 0, 2))
	expectRelations(t, url, "- called by shop/frontend, first seen 2026-12-22 14:05 UTC\n- calls shop/payment, first seen 2026-12-21 14:05 UTC")
}

func TestProblemsOfServiceAreCounted(t *testing.T) {
	url := fakeXRay(t)
	m, relation := newMemory(url), []servicemap.Connection{{Client: checkout, Server: payment}}
	m.saveServices(t.Context(), relation, monday)
	save(m, quiet("checkout-0", monday), quiet("checkout-0", monday.AddDate(0, 0, 1)), quiet("payment-0", monday))
	m.saveServices(t.Context(), relation, monday)
	expectRelations(t, url, "- calls shop/payment, first seen 2026-12-21 14:05 UTC\n- problems so far: 2 (Unhealthy in 2), the last one started 2026-12-22 14:05 UTC")
}

func TestProblemsFromBeforeRestartAreCounted(t *testing.T) {
	url := fakeXRay(t)
	save(newMemory(url), quiet("checkout-0", monday))
	newMemory(url).saveServices(t.Context(), []servicemap.Connection{{Client: checkout, Server: payment}}, monday)
	expectRelations(t, url, "- calls shop/payment, first seen 2026-12-21 14:05 UTC\n- problems so far: 1 (Unhealthy in 1), the last one started 2026-12-21 14:05 UTC")
}

// expectRelations checks which relations x-ray has of checkout.
func expectRelations(t *testing.T, url, want string) {
	t.Helper()
	m := newMemory(url)
	var node struct{ Content string }
	if err := m.call(t.Context(), "get_graph_node", map[string]any{"qn": "mem.triage//memory/a/service.shop.checkout.md::service.shop.checkout"}, &node); err != nil {
		t.Fatal(err)
	}
	if _, got, _ := strings.Cut(node.Content, "\n"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestInvestigationIsToldAboutIssueOfDependency(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("payment-0", time.Now().Add(-time.Hour)))
	if got := dependencies(t, m); len(got) != 1 || !strings.Contains(got[0], "shop/Pod/payment") {
		t.Errorf("got %q, want the issue of payment", got)
	}
}

func TestOldIssueOfDependencyIsLeftOut(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("payment-0", time.Now().Add(-25*time.Hour)))
	if got := dependencies(t, m); len(got) != 0 {
		t.Errorf("got %q, want nothing", got)
	}
}

// dependencies returns the issues that an investigation of checkout, which calls payment, gets.
func dependencies(t *testing.T, m *Memory) (got []string) {
	t.Helper()
	next := func(_ context.Context, r store.Record) (store.Finding, error) {
		got = r.Dependencies
		return store.Finding{}, nil
	}
	record := store.Record{Resource: store.Resource{Cluster: "a", Namespace: "shop", Kind: "Pod", Name: "checkout-0"},
		Service: &servicemap.Facts{Service: "shop/checkout", Calls: []servicemap.Link{{Service: "shop/payment"}}}}
	if _, err := m.Investigate(next, func() []store.Issue { return nil })(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	return got
}

// failedPod returns cluster a, which has only the pod db-0, and counts the requests to it.
func failedPod(t *testing.T, requests *atomic.Int32) map[string]kubernetes.Interface {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/api/v1/namespaces/shop/pods/db-0" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"spec":{"containers":[{"name":"db"}]},"status":{"containerStatuses":[{"name":"db","lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]}}`)
	}))
	t.Cleanup(server.Close)
	return map[string]kubernetes.Interface{"a": kubernetes.NewForConfigOrDie(&rest.Config{Host: server.URL})}
}

func newMemory(url string) *Memory { return New(url+"/mcp/t/triage", "secret", nil, zerolog.Nop()) }

func quiet(pod string, start time.Time) store.Issue {
	return store.Issue{Cluster: "a", Namespace: "shop", Kind: "Pod", Name: pod, Resources: []string{pod}, State: store.Quiet,
		Reasons: []string{"Unhealthy"}, Notes: []string{"probe failed"}, FirstSeen: start, LastSeen: start.Add(time.Hour)}
}

func save(m *Memory, issues ...store.Issue) {
	m.saveIssues(context.Background(), issues, newSaved())
}

// earlier returns the earlier issues that an investigation of the pod is told about
// while the issues in now are known.
func earlier(t *testing.T, m *Memory, pod string, now ...store.Issue) []string {
	t.Helper()
	return investigated(t, m, pod, now...).Earlier
}

func investigated(t *testing.T, m *Memory, pod string, now ...store.Issue) (got store.Record) {
	t.Helper()
	next := func(_ context.Context, r store.Record) (store.Finding, error) {
		got = r
		return store.Finding{Text: "found"}, nil
	}
	record := store.Record{Resource: store.Resource{Cluster: "a", Namespace: "shop", Kind: "Pod", Name: pod}}
	if f, err := m.Investigate(next, func() []store.Issue { return now })(t.Context(), record); err != nil || f.Text != "found" {
		t.Fatalf("got %+v and %v, want the finding", f, err)
	}
	return got
}

// fakeXRay keeps what is remembered, like x-ray, for a client with the right token.
func fakeXRay(t *testing.T) string {
	t.Helper()
	type args struct {
		Text    string `json:"text,omitempty"`
		Name    string `json:"name,omitempty"`
		Project string `json:"project,omitempty"`
		Title   string `json:"title,omitempty"`
		About   string `json:"description,omitempty"`
		Query   string `json:"query,omitempty"`
		QN      string `json:"qn,omitempty"`
		Map     string `json:"map,omitempty"`
		Kind    string `json:"kind,omitempty"`
		Order   string `json:"order,omitempty"`
		Limit   int    `json:"limit,omitempty"`
	}
	named := map[string]args{}
	server := mcp.NewServer(&mcp.Implementation{Name: "x-ray"}, nil)
	add := func(name string, handle func(args) (any, error)) {
		mcp.AddTool(server, &mcp.Tool{Name: name}, func(_ context.Context, _ *mcp.CallToolRequest, a args) (*mcp.CallToolResult, any, error) {
			out, err := handle(a)
			if err != nil {
				return nil, nil, err
			}
			data, err := json.Marshal(out)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil, err
		})
	}
	add("remember", func(a args) (any, error) {
		named["mem.triage//memory/"+a.Project+"/"+a.Name+".md::"+a.Name] = a
		return map[string]any{}, nil
	})
	add("recall", func(args) (any, error) {
		notes := []any{}
		for _, a := range named {
			notes = append(notes, map[string]any{"title": a.Title, "text": a.Text, "attrs": map[string]string{"name": a.Name}})
		}
		return map[string]any{"notes": notes}, nil
	})
	add("search_graph", func(args) (any, error) {
		results := []any{}
		for qn, a := range named {
			results = append(results, map[string]string{"qn": qn, "title": a.Name, "preview": a.Text[:min(200, len(a.Text))]})
		}
		return map[string]any{"results": results}, nil
	})
	add("get_graph_node", func(a args) (any, error) {
		found, ok := named[a.QN]
		if !ok {
			return nil, errors.New("node not found: " + a.QN)
		}
		return map[string]string{"content": found.Text}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(web.Close)
	return web.URL
}

func TestServiceWithoutAnyCallsIsMarkedAsMissing(t *testing.T) {
	url := fakeXRay(t)
	m := newMemory(url)
	m.saveServices(t.Context(), []servicemap.Connection{{Client: checkout, Server: payment}}, monday)
	other := []servicemap.Connection{{Client: servicemap.Service{Cluster: "a", Namespace: "shop", Name: "frontend"}, Server: servicemap.Service{Cluster: "a", Namespace: "shop", Name: "ad"}}}
	m.saveServices(t.Context(), other, monday.AddDate(0, 0, 1))
	expectRelations(t, url, "- calls shop/payment, first seen 2026-12-21 14:05 UTC, missing since 2026-12-22 14:05 UTC")
}

func TestSavedIssueIsShownAfterRestart(t *testing.T) {
	url := fakeXRay(t)
	save(newMemory(url), quiet("db-0", monday))
	m := newMemory(url)
	if err := m.load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := m.Earlier(nil, monday); len(got) != 1 || got[0].Title != "a shop/Pod/db" || !got[0].First.Equal(monday) || !got[0].Last.Equal(monday.Add(time.Hour)) {
		t.Errorf("got %+v, want the issue of Monday", got)
	}
}

func TestCurrentIssueIsNotShownAsEarlier(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	save(m, i)
	if got := m.Earlier([]store.Issue{i}, monday); len(got) != 0 {
		t.Errorf("got %+v, want nothing", got)
	}
}

func TestShownIssueSaysHowItEnded(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	i.State, i.Resolved, i.Resolution = store.Resolved, monday.Add(time.Hour), "Pod db-0 is healthy again"
	save(m, i)
	if got := m.Earlier(nil, monday); len(got) != 1 || got[0].End != "Pod db-0 is healthy again" {
		t.Errorf("got %+v, want how it ended", got)
	}
}

func TestEntryAboutServiceIsNotShownAsIssue(t *testing.T) {
	url := fakeXRay(t)
	newMemory(url).saveServices(t.Context(), []servicemap.Connection{{Client: checkout, Server: payment}}, monday)
	m := newMemory(url)
	if err := m.load(t.Context()); err != nil || len(m.Earlier(nil, monday)) != 0 {
		t.Errorf("got %+v and %v, want nothing", m.Earlier(nil, monday), err)
	}
}

func TestAllRecentIssuesAreShown(t *testing.T) {
	m := newMemory(fakeXRay(t))
	for n := range 2 * maxShown {
		m.keep("x", issueText(quiet(fmt.Sprintf("db%d", n), monday), nil))
	}
	if got := m.Earlier(nil, monday); len(got) != 2*maxShown {
		t.Errorf("got %d issues, want all %d", len(got), 2*maxShown)
	}
}

func TestOldIssuesAreLimited(t *testing.T) {
	m := newMemory(fakeXRay(t))
	for n := range 2 * maxShown {
		m.keep("x", issueText(quiet(fmt.Sprintf("db%d", n), monday), nil))
	}
	if got := m.Earlier(nil, monday.AddDate(0, 0, 1)); len(got) != maxShown {
		t.Errorf("got %d issues, want %d", len(got), maxShown)
	}
}
