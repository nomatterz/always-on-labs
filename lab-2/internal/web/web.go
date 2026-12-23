// Package web serves the page that shows issues and answers questions about them.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/rs/zerolog"

	"github.com/nomatterz/always-on-labs/lab-2/internal/memory"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
	"github.com/nomatterz/always-on-labs/lab-2/internal/voice"
)

//go:embed static
var static embed.FS

// AnswerFunc replies to the last message of a chat. The messages alternate between the
// user and the model. about is what the user is looking at, or nil. progress gets the
// text so far whenever it grows, and each tool call.
type AnswerFunc func(ctx context.Context, about *store.Record, chat []string, progress func(text, toolCall string)) (store.Finding, error)

// TalkFunc holds a spoken conversation until ctx ends or the microphone is closed. about
// and chat are as for AnswerFunc. The microphone gives 16-bit PCM audio with rate samples a
// second. say gets each part of what the user and the model say.
type TalkFunc func(ctx context.Context, about *store.Record, chat []string, rate int, microphone <-chan []byte, say func(voice.Part)) error

// Memory knows the saved issues.
type Memory interface {
	Earlier(current []store.Issue) []memory.Entry // those that are not among the current ones
	Facts(ctx context.Context, issue memory.Entry) (string, error)
}

// issue is a record with the service on the map that it belongs to, or nil.
type issue struct {
	store.Record
	On *servicemap.Service `json:",omitempty"`
}

// chatPart is one line of the reply to a chat. The last one has the answer or an error.
type chatPart struct {
	Text     string         `json:",omitempty"` // all of the answer so far
	ToolCall string         `json:",omitempty"`
	Answer   *store.Finding `json:",omitempty"`
	Error    string         `json:",omitempty"`
}

// chatRequest starts a chat or a spoken conversation.
type chatRequest struct {
	Resource *store.Resource // what the user is looking at, can be missing
	Chat     []string
	Rate     int // of the audio, in samples a second
}

const gone = "this issue no longer exists"

// about returns what the user is looking at, or nil, and false if it is gone.
func (c chatRequest) about(records *store.Store) (*store.Record, bool) {
	if c.Resource == nil {
		return nil, true
	}
	r := records.Get(*c.Resource)
	return &r, r.Count > 0
}

// withResource returns log with what the user is looking at, if anything.
func (c chatRequest) withResource(log zerolog.Logger) zerolog.Logger {
	if c.Resource == nil {
		return log
	}
	return log.With().Str("cluster", c.Resource.Cluster).Str("namespace", c.Resource.Namespace).
		Str("kind", c.Resource.Kind).Str("name", c.Resource.Name).Logger()
}

// readVoiceRequest reads the first message of a spoken conversation. The others are audio.
func readVoiceRequest(ctx context.Context, conn *websocket.Conn) (chatRequest, error) {
	var in chatRequest
	if err := wsjson.Read(ctx, conn, &in); err != nil || in.Rate < 8000 || in.Rate > 192000 {
		return in, errors.New("invalid voice request")
	}
	return in, nil
}

// converse connects the browser with talk.
func converse(ctx context.Context, conn *websocket.Conn, in chatRequest, records *store.Store, talk TalkFunc) error {
	about, ok := in.about(records)
	if !ok {
		return errors.New(gone)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	microphone := make(chan []byte)
	go func() {
		defer close(microphone)
		for {
			_, audio, err := conn.Read(ctx)
			if err != nil {
				return // the user hung up
			}
			select {
			case microphone <- audio:
			case <-ctx.Done():
				return
			}
		}
	}()
	return talk(ctx, about, in.Chat, in.Rate, microphone, func(part voice.Part) {
		// A failed write also ends the reads above, and with them the conversation.
		if part.Audio != nil {
			_ = conn.Write(ctx, websocket.MessageBinary, part.Audio)
			return
		}
		_ = wsjson.Write(ctx, conn, part)
	})
}

// Handler serves the page and its API. serviceMap can be nil, and so can saved if there is no memory, and talk if there is no voice. It has no login, so it only answers
// requests made to localhost or a name below it, such as triage.localhost.
func Handler(records *store.Store, counter *usage.Counter, serviceMap *servicemap.Map, saved Memory, answer AnswerFunc, talk TalkFunc, log zerolog.Logger) http.Handler {
	log = log.With().Str("component", "web").Logger()
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // cannot happen: the directory is embedded
	}

	// Kubernetes keeps events for an hour by default, so that much is known from
	// before the start.
	knownSince := time.Now().Add(-time.Hour)

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/issues", func(w http.ResponseWriter, _ *http.Request) {
		issues := []issue{}
		var connections []servicemap.Connection
		for _, r := range records.List() {
			issues = append(issues, issue{Record: r})
		}
		if serviceMap != nil {
			connections, _ = serviceMap.Connections()
			for i, r := range issues {
				issues[i].On = serviceMap.Find(r.Cluster, r.Namespace, r.Name)
			}
		}
		var earlier []memory.Entry
		if saved != nil {
			earlier = saved.Earlier(records.Issues())
		}
		writeJSON(w, struct {
			HistorySeconds float64
			KnownSince     time.Time
			Issues         []issue
			Events         []store.Event
			Earlier        []memory.Entry
			Connections    []servicemap.Connection // empty without a service map
			Health         store.Health
			Reflections    store.Reflections
			Usage          map[string]usage.Model
			Voice          bool
		}{records.History.Seconds(), knownSince, issues, records.Events(), earlier, connections, records.Health(), records.Reflections(), counter.Today(), talk != nil})
	})
	mux.HandleFunc("GET /api/earlier", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		first, err := time.Parse(time.RFC3339, q.Get("first"))
		if saved == nil || err != nil {
			http.Error(w, "no such issue", http.StatusNotFound)
			return
		}
		facts, err := saved.Facts(req.Context(), memory.Entry{Cluster: q.Get("cluster"), Resource: q.Get("resource"), First: first})
		if err != nil {
			log.Warn().Err(err).Msg("cannot read an earlier issue")
			http.Error(w, "cannot read it from the memory", http.StatusBadGateway)
			return
		}
		writeJSON(w, facts)
	})
	mux.HandleFunc("POST /api/chat", func(w http.ResponseWriter, req *http.Request) {
		var in chatRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 256<<10)).Decode(&in); err != nil || len(in.Chat) == 0 {
			http.Error(w, "invalid chat request", http.StatusBadRequest)
			return
		}
		about, ok := in.about(records)
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		log := in.withResource(log)
		w.Header().Set("Content-Type", "application/x-ndjson")
		var mu sync.Mutex // tools can be called in parallel
		send := func(p chatPart) {
			mu.Lock()
			defer mu.Unlock()
			_ = json.NewEncoder(w).Encode(p) // fails only if the browser is gone, which ends req too
			_ = http.NewResponseController(w).Flush()
		}
		ctx, cancel := context.WithTimeout(req.Context(), 5*time.Minute)
		defer cancel()
		f, err := answer(ctx, about, in.Chat, func(text, toolCall string) { send(chatPart{Text: text, ToolCall: toolCall}) })
		if err != nil {
			log.Warn().Err(err).Msg("chat failed")
			send(chatPart{Error: "No answer: " + err.Error()})
			return
		}
		log.Info().Int("tool_calls", len(f.ToolCalls)).Bool("limit_reached", f.LimitReached).Msg("chat answered")
		send(chatPart{Answer: &f})
	})
	if talk == nil {
		return LocalOnly(mux)
	}
	mux.HandleFunc("GET /api/voice", func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil) // refuses other websites
		if err != nil {
			return // it has answered
		}
		defer conn.CloseNow()
		conn.SetReadLimit(256 << 10)
		in, err := readVoiceRequest(req.Context(), conn)
		if err == nil {
			err = converse(req.Context(), conn, in, records, talk)
		}
		if err != nil {
			log := in.withResource(log)
			log.Warn().Err(err).Msg("voice failed")
			_ = wsjson.Write(req.Context(), conn, chatPart{Error: "Voice stopped: " + err.Error()}) // fails only if the browser is gone
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
	return LocalOnly(mux)
}

// LocalOnly stops other websites from reaching next, directly or through a DNS
// name that points at this computer.
func LocalOnly(next http.Handler) http.Handler {
	next = http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		host, _, err := net.SplitHostPort(req.Host)
		if err != nil {
			host = req.Host
		}
		if host != "localhost" && host != "127.0.0.1" && !strings.HasSuffix(host, ".localhost") {
			http.Error(w, "open this page on localhost", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, req)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v) // fails only if the browser is gone
}
