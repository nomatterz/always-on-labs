package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/nomatterz/always-on-labs/agent/internal/servicemap"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/xray"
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

func TestEndedIssueIsLeftAloneAfterRestart(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	i.Warnings, i.State, i.Resolution = 1, store.Resolved, "Pod db-0 is healthy again"
	save(m, i)
	m = restarted(m)
	var requests atomic.Int32
	m.clusters = failedPod(t, &requests)
	save(m, i)
	if requests.Load() != 0 {
		t.Errorf("asked Kubernetes %d times, want 0", requests.Load())
	}
}

func TestEndedIssueIsSavedAgainAfterNewWarning(t *testing.T) {
	m, s := newMemory(fakeXRay(t)), newSaved()
	i := quiet("db-0", monday)
	i.Warnings, i.State, i.Resolution = 1, store.Resolved, "Pod db-0 is healthy again"
	save(m, i)
	m.saveIssues(t.Context(), []store.Issue{i}, s) // as after a restart
	i.Warnings, i.State, i.Resolution, i.LastSeen = 2, store.Open, "", i.LastSeen.Add(time.Minute)
	m.saveIssues(t.Context(), []store.Issue{i}, s)
	if got := m.Earlier(nil); len(got) != 1 || got[0].End != "" {
		t.Errorf("got %+v, want one that is not over", got)
	}
}

func TestIssueGoesOnWhenKubernetesForgotItsStart(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	save(m, i)
	i.FirstSeen, i.LastSeen = i.FirstSeen.Add(30*time.Minute), i.LastSeen.Add(30*time.Minute)
	save(restarted(m), i)
	m = restarted(m)
	_ = m.loadList(t.Context(), "a")
	if got := m.Earlier(nil); len(got) != 1 || !got[0].First.Equal(monday.Truncate(time.Minute)) || !got[0].Last.Equal(i.LastSeen.Truncate(time.Minute)) {
		t.Errorf("got %+v, want one from the first start to the last warning", got)
	}
}

func TestForgottenWarningIsKept(t *testing.T) {
	url := fakeXRay(t)
	i := quiet("db-0", monday)
	i.Warnings = 9
	save(newMemory(url), i)
	i.Warnings, i.Reasons, i.Notes = 1, []string{"BackOff"}, []string{"restarting"}
	save(newMemory(url), i)
	text, _ := newMemory(url).xray.Read(t.Context(), "a", issueName(i))
	if !strings.Contains(text, "warned 9 times") || !strings.Contains(text, "- Unhealthy: probe failed") || !strings.Contains(text, "- BackOff: restarting") {
		t.Errorf("got %q, want both reasons and the higher count", text)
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
	text, err := newMemory(url).xray.Read(t.Context(), "a", "service.shop.checkout")
	if err != nil {
		t.Fatal(err)
	}
	if _, got, _ := strings.Cut(text, "\n"); got != want {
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

func newMemory(url string) *Memory {
	return New(xray.New(url+"/mcp/t/triage", "secret"), nil, 12*time.Hour, zerolog.Nop())
}

// restarted returns what the agent knows after a restart.
func restarted(m *Memory) *Memory { return New(m.xray, nil, m.protect, zerolog.Nop()) }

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
		QN      string `json:"qn,omitempty"`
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
	add("forget", func(a args) (any, error) {
		delete(named, a.QN)
		return map[string]any{}, nil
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

func TestSavedIssuesAreListedAfterRestart(t *testing.T) {
	url := fakeXRay(t)
	over := quiet("cart-7884c5d44-x9tjv", monday)
	over.State, over.Resolved, over.Resolution = store.Resolved, monday.Add(time.Hour), "Pod cart is healthy again"
	save(newMemory(url), quiet("cart-7884c5d44-x9tjv", monday.AddDate(0, 0, 1)), over)
	want := []Entry{
		{Cluster: "a", Resource: "shop/Pod/cart", First: monday.AddDate(0, 0, 1), Last: monday.AddDate(0, 0, 1).Add(time.Hour), Reasons: []string{"Unhealthy"}},
		{Cluster: "a", Resource: "shop/Pod/cart", First: monday, Last: monday.Add(time.Hour), Reasons: []string{"Unhealthy"}, End: "Pod cart is healthy again"},
	}
	if got := listed(t, newMemory(url)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestNewIssueKeepsListFromBeforeRestart(t *testing.T) {
	url := fakeXRay(t)
	for n := range 150 { // more than x-ray returns per search, each with a new agent
		save(newMemory(url), quiet(fmt.Sprintf("job%d", n), monday))
	}
	if got := listed(t, newMemory(url)); len(got) != 150 {
		t.Errorf("got %d issues, want all 150", len(got))
	}
}

func TestChangedIssueIsListedOnce(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	save(m, i)
	i.LastSeen = monday.Add(2 * time.Hour)
	save(m, i)
	if got := listed(t, m); len(got) != 1 || !got[0].Last.Equal(i.LastSeen) {
		t.Errorf("got %+v, want one issue with the new time", got)
	}
}

func TestCurrentIssueIsNotEarlier(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", monday)
	save(m, i)
	if got := m.Earlier([]store.Issue{i}); len(got) != 0 {
		t.Errorf("got %+v, want nothing", got)
	}
}

func TestFactsOfListedIssueAreFound(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, quiet("db-0", monday))
	if got, err := m.Facts(t.Context(), listed(t, m)[0]); err != nil || !strings.Contains(got, "Unhealthy: probe failed") {
		t.Errorf("got %q and %v, want the facts", got, err)
	}
}

func TestOnlyListedIssuesCanBeRead(t *testing.T) {
	m := newMemory(fakeXRay(t))
	if _, err := m.Facts(t.Context(), Entry{Cluster: "a", Resource: "secret", First: monday}); err == nil {
		t.Error("got no error")
	}
}

// oldAndNew returns the issues of two versions of a pod, of which the old one is gone.
func oldAndNew() []store.Issue {
	old, latest := quiet("cart-7884c5d44-x9tjv", monday), quiet("cart-6ccf8b5c49-twz2w", monday.Add(30*time.Minute))
	old.State, old.Resolved, old.Resolution = store.Resolved, monday.Add(time.Hour), "Pod is gone"
	latest.State, latest.Reasons, latest.Notes = store.Open, []string{"BackOff"}, []string{"restarting"}
	return []store.Issue{latest, old}
}

func TestVersionsOfPodAreOneIssue(t *testing.T) {
	m := newMemory(fakeXRay(t))
	save(m, oldAndNew()...)
	want := []Entry{{Cluster: "a", Resource: "shop/Pod/cart", First: monday, Last: monday.Add(90 * time.Minute), Reasons: []string{"BackOff", "Unhealthy"}}}
	if got := listed(t, m); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestVersionsOfPodAreNotSavedAgain(t *testing.T) {
	var log strings.Builder
	m := newMemory(fakeXRay(t))
	m.log = zerolog.New(&log)
	s := newSaved()
	for range 3 {
		m.saveIssues(t.Context(), oldAndNew(), s)
	}
	if got := strings.Count(log.String(), `"message":"saved"`); got != 1 {
		t.Errorf("saved %d times, want once:\n%s", got, log.String())
	}
}

func TestForgottenVersionStaysInIssue(t *testing.T) {
	m, s := newMemory(fakeXRay(t)), newSaved()
	issues := oldAndNew()
	m.saveIssues(t.Context(), issues, s)
	issues[0].State = store.Quiet // a change, so that it is saved again
	m.saveIssues(t.Context(), issues[:1], s)
	if got := listed(t, m); len(got) != 1 || len(got[0].Reasons) != 2 {
		t.Errorf("got %+v, want one issue with both reasons", got)
	}
}

func TestLowIssueIsForTheReflectionOnly(t *testing.T) {
	m := newMemory(fakeXRay(t))
	m.saveLow(t.Context(), []store.Issue{quiet("db-0", time.Now())})
	m = restarted(m)
	page := listed(t, m)
	if in := reflectAgain(t, m, store.Reflection{}); len(in.Past) != 1 || in.Past[0].Severity != "low" || len(page) != 0 {
		t.Errorf("the reflection got %+v, the page got %+v", in.Past, page)
	}
}

func TestOldLowIssueIsForgotten(t *testing.T) {
	m := newMemory(fakeXRay(t))
	m.saveLow(t.Context(), []store.Issue{quiet("db-0", monday)})
	if got := len(m.entries["a"]); got != 0 {
		t.Errorf("got %d issues, want none", got)
	}
}

func TestIssueThatNeededAttentionStaysSo(t *testing.T) {
	m := newMemory(fakeXRay(t))
	i := quiet("db-0", time.Now())
	save(m, i)
	m.saveLow(t.Context(), []store.Issue{i})
	if got := listed(t, m); len(got) != 1 {
		t.Errorf("got %+v, want the issue", got)
	}
}

func listed(t *testing.T, m *Memory) []Entry {
	t.Helper()
	if err := m.loadList(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	return m.Earlier(nil)
}
