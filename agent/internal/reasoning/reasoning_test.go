package reasoning

import (
	"context"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	neturl "net/url"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool/mcptoolset"
	"google.golang.org/genai"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

const (
	callTool = `{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"pods_get","arguments":"{\"context\":\"wrong\"}"}}]}`
	answer   = `{"role":"assistant","content":"The image does not exist."}`
)

func TestSubmittedFindingIsReturned(t *testing.T) {
	f, _ := investigate(t, 5, 5, callTool, toolCall("submit_finding", `{"root_cause":"bad image","evidence":"not found","suggested_fix":"use v1"}`))
	if want := "Root cause: bad image\n\nEvidence: not found\n\nSuggested fix: use v1"; f.Text != want || !f.RootCause || len(f.ToolCalls) != 1 {
		t.Errorf("got %+v, want %q with a root cause and one tool call", f, want)
	}
}

func TestEmptyRootCauseIsNotFound(t *testing.T) {
	f, _ := investigate(t, 5, 5, toolCall("submit_finding", `{"root_cause":"","evidence":"no logs","suggested_fix":""}`))
	if f.Text != "Root cause not found. Evidence: no logs" || f.RootCause {
		t.Errorf("got %+v, want no root cause", f)
	}
}

func TestEmptyFindingIsRefused(t *testing.T) {
	f, _ := investigate(t, 5, 5, toolCall("submit_finding", `{"root_cause":"","evidence":"","suggested_fix":""}`),
		toolCall("submit_finding", `{"root_cause":"bad image","evidence":"","suggested_fix":""}`))
	if f.Text != "Root cause: bad image" {
		t.Errorf("got %+v, want the second finding", f)
	}
}

func TestPlainAnswerIsKept(t *testing.T) {
	f, _ := investigate(t, 5, 5, answer)
	if f.Text != "The image does not exist." || f.RootCause {
		t.Errorf("got %+v, want the answer without a root cause", f)
	}
}

func TestToolsUseClusterOfRecord(t *testing.T) {
	_, clusters := investigate(t, 5, 5, callTool, answer)
	if len(clusters) != 1 || clusters[0] != "a" {
		t.Errorf("tools were called on clusters %v, want [a]", clusters)
	}
}

func TestToolCallsStopAtLimit(t *testing.T) {
	_, clusters := investigate(t, 1, 5, callTool, callTool, callTool, answer)
	if len(clusters) != 1 {
		t.Errorf("got %d tool calls, want 1", len(clusters))
	}
}

func TestFindingIsKeptWhenModelCallsReachLimit(t *testing.T) {
	f, _ := investigate(t, 5, 2, callTool, callTool, callTool, answer)
	if !f.LimitReached || len(f.ToolCalls) != 2 {
		t.Errorf("got %+v, want limit reached and 2 tool calls", f)
	}
}

func TestModelKnowsThatPodIsOneCopy(t *testing.T) {
	r, _, request := newReasoner(t, 5, 5, answer)
	rec := store.Record{Resource: store.Resource{Cluster: "a", Kind: "Pod", Name: "api-7d9f8c5b4-x2kqz"}, Group: "api-7d9f8c5b4-*"}
	if _, err := r.Investigate(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*request, "one copy of api-7d9f8c5b4-*") {
		t.Errorf("model got %s, want the name of the group", *request)
	}
}

func TestLastModelCallMustSubmit(t *testing.T) {
	r, _, request := newReasoner(t, 5, 2, callTool, toolCall("submit_finding", `{"root_cause":"bad image","evidence":"","suggested_fix":""}`))
	if _, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*request, `"tool_choice":{"function":{"name":"submit_finding"}`) {
		t.Errorf("last request was %s, want it to force submit_finding", *request)
	}
}

func TestModelUsageIsCounted(t *testing.T) {
	r, _, _ := newReasoner(t, 5, 5, answer)
	if _, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}}); err != nil {
		t.Fatal(err)
	}
	if got := r.usage.Today()["m"]; got.Requests != 1 || got.InputTokens != 10 || got.OutputTokens != 5 {
		t.Errorf("got %+v, want 1 request, 10 tokens in and 5 out", got)
	}
}

func TestRetriesAreCounted(t *testing.T) {
	sent := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent++
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	r, _, _ := newReasoner(t, 5, 5)
	var err error
	if r.model, err = newModel(t.Context(), Config{Provider: "openai", Model: "m", BaseURL: srv.URL, Usage: r.usage}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}}); err == nil {
		t.Error("got no error")
	}
	if got := r.usage.Today()["m"].Requests; sent < 2 || got != sent {
		t.Errorf("counted %d requests, want the %d that were sent", got, sent)
	}
}

func TestOpenAIKeyIsNotSentUnasked(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "openai-secret")
	for key, want := range map[string]string{"": "", "own": "Bearer own"} {
		got := "no request"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			got = req.Header.Get("Authorization")
			w.WriteHeader(http.StatusTeapot)
		}))
		m, err := newModel(t.Context(), Config{Provider: "openai", Model: "m", BaseURL: srv.URL, APIKey: key})
		if err != nil {
			t.Fatal(err)
		}
		for range m.GenerateContent(t.Context(), &model.LLMRequest{Contents: genai.Text("hi")}, false) { // fails, only the request matters
		}
		srv.Close()
		if got != want {
			t.Errorf("key %q: got Authorization %q, want %q", key, got, want)
		}
	}
}

func TestGeminiErrorIsShort(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"code":400,"message":"Bad request.\nMore text","status":"INVALID_ARGUMENT","details":[{"a":"b"}]}}`)
	}))
	defer llm.Close()
	t.Setenv("GOOGLE_GEMINI_BASE_URL", llm.URL)
	r, _, _ := newReasoner(t, 5, 5)
	var err error
	if r.model, err = newModel(t.Context(), Config{Provider: "gemini", Model: "m", APIKey: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Investigate(t.Context(), store.Record{}); err == nil || err.Error() != "model error 400: Bad request." {
		t.Errorf("got error %v", err)
	}
}

func TestChatModelSeesFindingAndConversation(t *testing.T) {
	r, _, request := newReasoner(t, 5, 5, answer)
	r.model = whole{r.model}
	rec := &store.Record{Finding: &store.Finding{Text: "bad image"}}
	if _, err := r.Answer(t.Context(), rec, []string{"first question", "first answer", "second question"}, func(string, string) {}); err != nil {
		t.Fatal(err)
	}
	want := `Earlier finding: bad image\n\nUser: first question\n\nYou: first answer\n\nUser: second question`
	if !strings.Contains(*request, want) {
		t.Errorf("model got %s, want it to contain %s", *request, want)
	}
}

func TestChatCannotListAllEvents(t *testing.T) {
	r, _, request := newReasoner(t, 5, 5, answer)
	configured, err := New(t.Context(), Config{Provider: "openai", Model: "m", AgentMCP: mcp.NewServer(&mcp.Implementation{Name: "own"}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	r.model, r.agentTools = whole{r.model}, configured.agentTools
	if _, err := r.Answer(t.Context(), nil, []string{"q"}, func(string, string) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*request, "pods_get") || strings.Contains(*request, `"events_list"`) {
		t.Errorf("model got %s, want pods_get but not events_list", *request)
	}
}

func TestAnswerGrowsWhileItIsWritten(t *testing.T) {
	r, _, _ := newReasoner(t, 5, 5)
	r.model = streaming{"It ", "works."}
	var got []string
	if _, err := r.Answer(t.Context(), nil, []string{"q"}, func(text, _ string) { got = append(got, text) }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"It ", "It works."}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestChatCanAskTheAgentItself(t *testing.T) {
	r, _, _ := newReasoner(t, 5, 5, toolCall("agent_get_health", `{}`), answer)
	asked := false
	server := mcp.NewServer(&mcp.Implementation{Name: "own"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "get_health"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		asked = true
		return &mcp.CallToolResult{}, nil, nil
	})
	configured, err := New(t.Context(), Config{Provider: "openai", Model: "m", AgentMCP: server})
	if err != nil {
		t.Fatal(err)
	}
	r.agentTools, r.model = configured.agentTools, whole{r.model}
	if _, err := r.Answer(t.Context(), nil, []string{"q"}, func(string, string) {}); err != nil {
		t.Fatal(err)
	}
	if !asked {
		t.Error("the tool was not called")
	}
}

// whole does not stream, because the fake server cannot.
type whole struct{ model.LLM }

func (w whole) GenerateContent(ctx context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return w.LLM.GenerateContent(ctx, req, false)
}

// streaming answers with its parts, then with all of them.
type streaming []string

func (s streaming) Name() string { return "m" }

func (s streaming) Capabilities() model.Capabilities { return model.Capabilities{} }

func (s streaming) GenerateContent(context.Context, *model.LLMRequest, bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		for _, part := range s {
			if !yield(&model.LLMResponse{Content: genai.NewContentFromText(part, genai.RoleModel), Partial: true}, nil) {
				return
			}
		}
		yield(&model.LLMResponse{Content: genai.NewContentFromText(strings.Join(s, ""), genai.RoleModel), TurnComplete: true}, nil)
	}
}

func TestGitHubToolGetsNoCluster(t *testing.T) {
	url, got := fakeTool(t, "list_releases")
	investigateWith(t, Config{GitHubMCPURL: url, GitHubToken: "token"}, toolCall("github_list_releases", `{"repo":"r"}`), answer)
	if len(*got) != 1 || (*got)["repo"] != "r" {
		t.Errorf("tool got %v, want only the repo", *got)
	}
}

func TestTempoToolGetsOnlyQuery(t *testing.T) {
	url, got := fakeTool(t, "traceql-metrics-instant")
	investigateWith(t, Config{TempoMCPURL: url}, toolCall("tempo_traceql-metrics-instant", `{"query":"q"}`), answer)
	if len(*got) != 1 || (*got)["query"] != "q" {
		t.Errorf("tool got %v, want only the query", *got)
	}
}

func TestExpensiveTempoToolIsNotOffered(t *testing.T) {
	url, got := fakeTool(t, "get-trace")
	investigateWith(t, Config{TempoMCPURL: url}, toolCall("tempo_get-trace", `{"trace_id":"1"}`), answer)
	if *got != nil {
		t.Errorf("tool was called with %v", *got)
	}
}

func TestXRayToolGetsOnlyQuery(t *testing.T) {
	url, got := fakeTool(t, "recall")
	investigateWith(t, Config{XRayMCPURL: url, XRayToken: "token"}, toolCall("xray_recall", `{"query":"q"}`), answer)
	if len(*got) != 1 || (*got)["query"] != "q" {
		t.Errorf("tool got %v, want only the query", *got)
	}
}

func TestModelCannotWriteToXRay(t *testing.T) {
	url, got := fakeTool(t, "remember")
	investigateWith(t, Config{XRayMCPURL: url, XRayToken: "token"}, toolCall("xray_remember", `{"text":"t"}`), answer)
	if *got != nil {
		t.Errorf("tool was called with %v", *got)
	}
}

func TestSilentStreamOfTempoDoesNotBlock(t *testing.T) {
	url, got := fakeTool(t, "traceql-metrics-instant")
	target, err := neturl.Parse(url)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-r.Context().Done()
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(silent.Close)
	t.Cleanup(silent.CloseClientConnections)

	investigateWith(t, Config{TempoMCPURL: silent.URL}, toolCall("tempo_traceql-metrics-instant", `{"query":"q"}`), answer)
	if *got == nil {
		t.Error("the tool was not called")
	}
}

func TestModelCallsAreTracedUnderInvestigation(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(trace.NewTracerProvider(trace.WithSyncer(spans)))
	investigate(t, 5, 5, answer)
	var root, model trace.ReadOnlySpan
	for _, s := range spans.GetSpans().Snapshots() {
		switch {
		case strings.HasPrefix(s.Name(), "investigate"):
			root = s
		case strings.HasPrefix(s.Name(), "generate_content "):
			model = s
		}
	}
	if root == nil || model == nil || model.SpanContext().TraceID() != root.SpanContext().TraceID() {
		t.Errorf("got investigation %v and model call %v, want both in one trace", root, model)
	}
}

func TestInvestigationContinuesWithoutTempo(t *testing.T) {
	f := investigateWith(t, Config{TempoMCPURL: "http://127.0.0.1:1"}, answer)
	if f.Text != "The image does not exist." {
		t.Errorf("got %+v", f)
	}
}

// fakeTool serves a tool over MCP, and returns the URL and what the tool was last called with.
func fakeTool(t *testing.T, name string) (string, *map[string]any) {
	t.Helper()
	var got map[string]any
	server := mcp.NewServer(&mcp.Implementation{Name: "fake"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: name}, func(_ context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
		got = args
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "v1"}}}, nil, nil
	})
	web := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(web.Close)
	t.Cleanup(web.CloseClientConnections) // else Close waits for the open stream
	return web.URL, &got
}

func TestInvestigationContinuesWithoutGitHub(t *testing.T) {
	f := investigateWith(t, Config{GitHubMCPURL: "http://127.0.0.1:1", GitHubToken: "token"}, answer)
	if f.Text != "The image does not exist." {
		t.Errorf("got %+v", f)
	}
}

func TestMissingToolsDoNotUseUpToolCalls(t *testing.T) {
	r, clusters, _ := newReasoner(t, 1, 5, callTool, answer)
	configured, err := New(t.Context(), Config{Provider: "openai", Model: "m", GitHubMCPURL: "http://127.0.0.1:1", GitHubToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	r.github = configured.github
	f, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(*clusters) != 1 || f.LimitReached {
		t.Errorf("got %d tool calls and %+v, want the one call that is allowed", len(*clusters), f)
	}
}

// investigateWith uses the GitHub, Tempo and x-ray tools of c.
func investigateWith(t *testing.T, c Config, replies ...string) store.Finding {
	t.Helper()
	r, _, _ := newReasoner(t, 5, 5, replies...)
	c.Provider, c.Model = "openai", "m"
	configured, err := New(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	r.github, r.tempo, r.xray = configured.github, configured.tempo, configured.xray
	f, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// investigate runs one investigation of a record in cluster a. It also returns
// the cluster of each tool call.
func investigate(t *testing.T, maxTools, maxModel int, replies ...string) (store.Finding, []string) {
	t.Helper()
	r, clusters, _ := newReasoner(t, maxTools, maxModel, replies...)
	f, err := r.Investigate(t.Context(), store.Record{Resource: store.Resource{Cluster: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	return f, *clusters
}

// newReasoner returns a Reasoner with a model that gives these replies, the
// cluster of each tool call and the last request to the model.
func newReasoner(t *testing.T, maxTools, maxModel int, replies ...string) (*Reasoner, *[]string, *string) {
	t.Helper()
	var request string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		request = string(body)
		reply, reason := replies[0], "stop"
		replies = replies[1:]
		if strings.Contains(reply, "tool_calls") {
			reason = "tool_calls"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":%q,"message":%s}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, reason, reply)
	}))
	t.Cleanup(llm.Close)
	counter := &usage.Counter{}
	m, err := newModel(t.Context(), Config{Provider: "openai", Model: "m", BaseURL: llm.URL, APIKey: "key", Usage: counter})
	if err != nil {
		t.Fatal(err)
	}

	var clusters []string
	type args struct {
		Context string `json:"context"`
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "fake"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "pods_get"}, func(_ context.Context, _ *mcp.CallToolRequest, a args) (*mcp.CallToolResult, any, error) {
		clusters = append(clusters, a.Context)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Pending"}}}, nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "events_list"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	clientEnd, serverEnd := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverEnd, nil); err != nil {
		t.Fatal(err)
	}
	tools, err := mcptoolset.New(mcptoolset.Config{Transport: clientEnd})
	if err != nil {
		t.Fatal(err)
	}

	return &Reasoner{model: m, kubernetes: tools, maxToolCalls: maxTools, maxModelCalls: maxModel, maxToolResult: 16_000, usage: counter}, &clusters, &request
}
