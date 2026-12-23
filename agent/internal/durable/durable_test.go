package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"

	"github.com/nomatterz/always-on-labs/agent/internal/reasoning"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

func TestInterruptedInvestigationGoesOnAfterLastStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.interrupt(t, w.start(t))
	if f, err := w.start(t).Investigate(t.Context(), record("Failed")); err != nil || !strings.Contains(f.Text, "no such image") {
		t.Fatalf("got %+v, %v", f, err)
	}
	if got := w.podReads.Load(); got != 1 {
		t.Errorf("the pod was read %d times, want once", got)
	}
}

func TestResumedInvestigationAsksTheSame(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reads = 2 // so that a step is asked for after the restart
	w.interrupt(t, w.start(t))
	if _, err := w.start(t).Investigate(t.Context(), record("Failed")); err != nil {
		t.Fatal(err)
	}
	if first, last := w.asked[0], w.asked[len(w.asked)-1]; first != last {
		t.Errorf("asked %s and then %s", first, last)
	}
}

func TestInvestigationOfOtherVersionStartsAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.config.TempoMCPURL = w.config.KubernetesMCPURL // the old version has one more server
	w.interrupt(t, w.start(t))
	w.config.TempoMCPURL = ""
	d := w.start(t)
	if _, err := d.Investigate(t.Context(), record("Failed")); err == nil {
		t.Fatal("went on with other steps")
	}
	if _, err := d.Investigate(t.Context(), record("Failed")); err != nil {
		t.Error(err)
	}
}

func TestRunningInvestigationIsJoined(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	d := w.start(t)
	w.giveUp(t, d)
	w.modelDown.Store(false)
	if _, err := d.Investigate(t.Context(), record("Failed")); err != nil {
		t.Fatal(err)
	}
	if got := w.podReads.Load(); got != 1 {
		t.Errorf("the pod was read %d times, want once", got)
	}
}

func TestNewWarningGetsNewInvestigation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	d := w.start(t)
	for _, reason := range []string{"Failed", "BackOff"} {
		if _, err := d.Investigate(t.Context(), record(reason)); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.podReads.Load(); got != 2 {
		t.Errorf("the pod was read %d times, want 2", got)
	}
}

func TestPersonGetsNewInvestigation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	d := w.start(t)
	rec := record("Failed")
	rec.Requested = true
	for range 2 {
		if _, err := d.Investigate(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.podReads.Load(); got != 2 {
		t.Errorf("the pod was read %d times, want 2", got)
	}
}

func TestFindingIsReusedAfterRestart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for range 2 {
		d := w.start(t)
		if _, err := d.Investigate(t.Context(), record("Failed")); err != nil {
			t.Fatal(err)
		}
		w.stop()
	}
	if got := w.podReads.Load(); got != 1 {
		t.Errorf("the pod was read %d times, want once", got)
	}
}

func TestUnfinishedInvestigationSaysWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := w.giveUp(t, w.start(t)); !strings.Contains(err.Error(), "503") {
		t.Errorf("got %v, want the error of the model", err)
	}
}

func TestUnreachableServerIsLeftOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.config.TempoMCPURL = "http://127.0.0.1:1"
	f, err := w.start(t).Investigate(t.Context(), record("Failed"))
	if err != nil || !strings.Contains(strings.Join(f.ToolCalls, "\n"), "Tempo tools are not available") {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestInvestigationWorksWithoutTemporal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.address = "127.0.0.1:1"
	if f, err := w.start(t).Investigate(t.Context(), record("Failed")); err != nil || f.Text == "" {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestReflectionRunsInWorkflow(t *testing.T) {
	t.Parallel()
	r, err := newWorld(t).start(t).Reflect(t.Context(), store.ReflectionInput{Issues: []store.Issue{{Cluster: "a", Name: "web"}}})
	if err != nil || r.Headline != "web cannot start" {
		t.Errorf("got %+v, %v", r, err)
	}
}

// world is what the agent works with: Temporal, a pod, and a model that reads the pod and then
// submits.
type world struct {
	address          string
	config           reasoning.Config
	modelDown        atomic.Bool // for requests after the pod was read
	reads            int         // of the pod, before the model submits
	failed, podReads atomic.Int32
	stop             func() // the agent

	mu    sync.Mutex
	asked []string // the warnings in each request to the model
}

// startTemporal returns the address of a server for one test.
func startTemporal(t *testing.T) string {
	t.Helper()
	server, err := testsuite.StartDevServer(t.Context(), testsuite.DevServerOptions{ // downloads it once
		ClientOptions: &client.Options{}, LogLevel: "error", Stdout: io.Discard, Stderr: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Stop() })
	return server.FrontendHostPort()
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{address: startTemporal(t), reads: 1}
	llm := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		w.mu.Lock()
		w.asked = append(w.asked, string(regexp.MustCompile(`[^"]*LastSeen[^}]*`).Find(body)))
		w.mu.Unlock()
		name, args := "pods_get", `{}`
		switch {
		case strings.Contains(string(body), "submit_reflection"):
			name, args = "submit_reflection", `{"headline":"web cannot start"}`
		case strings.Contains(string(body), "ImagePullBackOff on node"):
			if w.modelDown.Load() {
				w.failed.Add(1)
				http.Error(rw, "busy", http.StatusServiceUnavailable)
				return
			}
			if strings.Count(string(body), "ImagePullBackOff on node") >= w.reads {
				name, args = "submit_finding", `{"root_cause":"no such image","evidence":"","suggested_fix":""}`
			}
		}
		quoted, _ := json.Marshal(args)
		rw.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(rw, `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":"tool_calls","message":
			{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":%q,"arguments":%s}}]}}]}`, name, quoted)
	}))
	t.Cleanup(llm.Close)
	server := mcp.NewServer(&mcp.Implementation{Name: "fake"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "pods_get"}, func(context.Context, *mcp.CallToolRequest, map[string]any) (*mcp.CallToolResult, any, error) {
		w.podReads.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ImagePullBackOff on node"}}}, nil, nil
	})
	kubernetes := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(kubernetes.Close)
	w.config = reasoning.Config{Provider: "openai", Model: "m", BaseURL: llm.URL, KubernetesMCPURL: kubernetes.URL, MaxToolCalls: 5, MaxModelCalls: 5, MaxToolResult: 16_000}
	return w
}

// start starts the agent.
func (w *world) start(t *testing.T) *Durable {
	t.Helper()
	r, err := reasoning.New(t.Context(), w.config)
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(w.address, r, []string{investigation, reflection}, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { d.Run(ctx) })
	w.stop = func() {
		cancel()
		running.Wait()
	}
	t.Cleanup(w.stop)
	return d
}

// giveUp stops to wait for an investigation when it has read the pod, but the model is down.
func (w *world) giveUp(t *testing.T, d *Durable) error {
	t.Helper()
	w.modelDown.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		defer cancel()
		for w.failed.Load() < 3 && t.Context().Err() == nil { // the client tries 3 times
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(time.Second) // until Temporal knows
	}()
	_, err := d.Investigate(ctx, record("Failed"))
	if err == nil {
		t.Fatal("it finished")
	}
	return err
}

// interrupt ends the agent in the middle of an investigation.
func (w *world) interrupt(t *testing.T, d *Durable) {
	t.Helper()
	_ = w.giveUp(t, d)
	w.stop()
	worker.PurgeStickyWorkflowCache() // a new process has none
	w.modelDown.Store(false)
}

func record(reason string) store.Record {
	started := time.Now().Add(-time.Minute)
	return store.Record{Resource: store.Resource{Cluster: "a", Namespace: "shop", Kind: "Pod", Name: "web"},
		Warnings: []store.Warning{{Reason: reason, FirstSeen: started, LastSeen: started}}}
}
