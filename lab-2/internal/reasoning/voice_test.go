package reasoning

import (
	"context"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/voice"
)

const spokenAnswer = `{"serverContent":{"modelTurn":{"role":"model","parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"AQI="}}]},"outputTranscription":{"text":"All is well."}}}`

func TestSpokenAnswerIsPlayed(t *testing.T) {
	said, _ := talk(t, time.Minute, spokenAnswer)
	if len(said) == 0 || string(said[0].Audio) != "\x01\x02" {
		t.Errorf("got %+v, want the audio of the model", said)
	}
}

func TestSpokenAnswerIsWritten(t *testing.T) {
	said, _ := talk(t, time.Minute, spokenAnswer)
	var text string
	for _, s := range said {
		text += s.Answer
	}
	if text != "All is well." {
		t.Errorf("got %q", text)
	}
}

func TestVoiceModelKnowsTheIssue(t *testing.T) {
	if _, received := talk(t, time.Minute, spokenAnswer); !strings.Contains(received, "looking at a/default/Pod/web") {
		t.Errorf("model got %s", received)
	}
}

func TestVoiceModelGetsNoKubernetesTools(t *testing.T) {
	if _, received := talk(t, time.Minute, spokenAnswer); !strings.Contains(received, "ask_agent") || strings.Contains(received, "pods_get") {
		t.Errorf("model got %s, want ask_agent and not pods_get", received)
	}
}

func TestVoiceModelReadsIssuesItself(t *testing.T) {
	_, received := talk(t, time.Minute, `{"toolCall":{"functionCalls":[{"id":"1","name":"agent_get_issues","args":{}}]}}`, spokenAnswer)
	if !strings.Contains(received, "payment is broken") {
		t.Errorf("voice model got %s, want the issues", received)
	}
}

func TestVoiceModelGetsNoLargeTools(t *testing.T) {
	if _, received := talk(t, time.Minute, spokenAnswer); strings.Contains(received, "agent_get_events") {
		t.Errorf("model got %s, want no agent_get_events", received)
	}
}

func TestReasoningModelAnswersSpokenQuestions(t *testing.T) {
	_, received := talk(t, time.Minute, `{"toolCall":{"functionCalls":[{"id":"1","name":"ask_agent","args":{"question":"why?"}}]}}`, spokenAnswer)
	if !strings.Contains(received, "The image does not exist.") {
		t.Errorf("voice model got %s, want the answer of the reasoning model", received)
	}
}

func TestSpokenQuestionsAreAnsweredOneByOne(t *testing.T) {
	r := liveReasoner(t, new(string), `{"toolCall":{"functionCalls":[{"id":"1","name":"ask_agent","args":{"question":"why?"}},{"id":"2","name":"ask_agent","args":{"question":"why?"}}]}}`, spokenAnswer)
	r.voiceMaxDuration = time.Minute
	m := &slow{}
	r.model = m
	ctx, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	microphone := make(chan []byte, 1)
	microphone <- []byte("hello")
	if err := r.Talk(ctx, nil, nil, 16000, microphone, func(p voice.Part) {
		if p.Answer != "" {
			hangUp()
		}
	}); err != nil {
		t.Fatal(err)
	}
	if m.overlapped.Load() || !strings.HasSuffix(m.last, "User: why?\n\nYou: because\n\nUser: why?") {
		t.Errorf("overlapped: %t, last input %q, want the first answer before the second question", m.overlapped.Load(), m.last)
	}
}

// slow answers "because", and notes if it is asked again meanwhile.
type slow struct {
	running    atomic.Int32
	overlapped atomic.Bool
	last       string // input
}

func (*slow) Name() string { return "m" }

func (*slow) Capabilities() model.Capabilities { return model.Capabilities{} }

func (s *slow) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		if s.running.Add(1) > 1 {
			s.overlapped.Store(true)
		}
		time.Sleep(50 * time.Millisecond)
		s.last = text(req.Contents[0])
		s.running.Add(-1)
		yield(&model.LLMResponse{Content: genai.NewContentFromText("because", genai.RoleModel), TurnComplete: true}, nil)
	}
}

func TestLongConversationIsEnded(t *testing.T) {
	r := liveReasoner(t, new(string), "")
	r.voiceMaxDuration = 100 * time.Millisecond
	if err := r.Talk(t.Context(), nil, nil, 16000, make(chan []byte), func(voice.Part) {}); err == nil || !strings.Contains(err.Error(), "ends after") {
		t.Errorf("got error %v", err)
	}
}

// talk says something, hangs up after the answer, and returns what was said and what
// the model received.
func talk(t *testing.T, limit time.Duration, replies ...string) (said []voice.Part, received string) {
	t.Helper()
	r := liveReasoner(t, &received, replies...)
	r.voiceMaxDuration = limit
	ctx, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	microphone := make(chan []byte, 1)
	microphone <- []byte("hello")
	err := r.Talk(ctx, &store.Record{Resource: store.Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: "web"}}, nil, 16000, microphone, func(s voice.Part) {
		said = append(said, s)
		if s.Answer != "" {
			hangUp()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return said, received
}

// liveReasoner uses a fake live model, which gives the first reply once it hears
// something, and the next one after each tool result.
func liveReasoner(t *testing.T, received *string, replies ...string) *Reasoner {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(1 << 20)
		write := func(s string) { _ = conn.Write(req.Context(), websocket.MessageText, []byte(s)) }
		for {
			_, message, err := conn.Read(req.Context())
			switch {
			case err != nil:
				return
			case strings.Contains(string(message), `"setup"`):
				*received += string(message)
				write(`{"setupComplete":{}}`)
			case strings.Contains(string(message), "clientContent"):
				*received += string(message)
			case strings.Contains(string(message), "realtimeInput"), strings.Contains(string(message), "toolResponse"):
				*received += string(message)
				write(replies[0])
				replies = replies[1:]
				write(`{"serverContent":{"turnComplete":true}}`)
			}
		}
	}))
	t.Cleanup(srv.Close)
	r, _, _ := newReasoner(t, 5, 5, answer)
	r.model = whole{r.model}
	live, err := gemini.NewModel(t.Context(), "gemini-3.8-live", &genai.ClientConfig{
		APIKey: "key", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: strings.Replace(srv.URL, "http", "ws", 1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "own"}, nil)
	for _, name := range []string{"get_issues", "get_events"} {
		mcp.AddTool(server, &mcp.Tool{Name: name}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "payment is broken"}}}, nil, nil
		})
	}
	configured, err := New(t.Context(), Config{Provider: "openai", Model: "m", AgentMCP: server})
	if err != nil {
		t.Fatal(err)
	}
	r.voice, r.agentTools = live, configured.agentTools
	return r
}
