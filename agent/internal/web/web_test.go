package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rs/zerolog"

	"github.com/nomatterz/always-on-labs/agent/internal/durable"
	"github.com/nomatterz/always-on-labs/agent/internal/memory"
	"github.com/nomatterz/always-on-labs/agent/internal/servicemap"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
	"github.com/nomatterz/always-on-labs/agent/internal/voice"
)

const question = `{"Resource":{"Cluster":"a","Namespace":"default","Kind":"Pod","Name":"web"},"Chat":["why?"]}`

func TestPageIsServed(t *testing.T) {
	expect(t, request("GET", "/", ""), 200, "<!doctype html>")
}

func TestIssuesAreListed(t *testing.T) {
	expect(t, request("GET", "/api/issues", ""), 200, `"Name":"web"`)
}

func TestConnectionsAreListed(t *testing.T) {
	expect(t, request("GET", "/api/issues", ""), 200, `"Server":{"Cluster":"a","Namespace":"default","Name":"db"}`)
}

func TestIssueNamesItsService(t *testing.T) {
	expect(t, request("GET", "/api/issues", ""), 200, `"On":{"Cluster":"a","Namespace":"default","Name":"web"}`)
}

func TestPageLearnsThatThereIsNoVoice(t *testing.T) {
	expect(t, request("GET", "/api/issues", ""), 200, `"Voice":false`)
}

func TestInvestigationIsRequested(t *testing.T) {
	expect(t, request("POST", "/api/investigate", `{"Cluster":"a","Namespace":"default","Kind":"Pod","Name":"web"}`), 202, "")
}

func TestInvestigationOfUnknownIssueIsNotFound(t *testing.T) {
	expect(t, request("POST", "/api/investigate", `{"Cluster":"a","Name":"other"}`), 404, "")
}

func TestOtherSitesCannotStartInvestigation(t *testing.T) {
	req := request("POST", "/api/investigate", `{"Cluster":"a","Namespace":"default","Kind":"Pod","Name":"web"}`)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	expect(t, req, 403, "")
}

func TestSchedulesAreListed(t *testing.T) {
	expect(t, request("GET", "/api/schedules", ""), 200, `"ID":"status/1"`)
}

func TestScheduleIsAdded(t *testing.T) {
	expect(t, request("POST", "/api/schedules", `{"Minutes":5}`), 202, "")
}

func TestReasonAgainstScheduleIsShown(t *testing.T) {
	expect(t, request("POST", "/api/schedules", `{"Minutes":0}`), 400, "too early")
}

func TestScheduleIsCancelled(t *testing.T) {
	expect(t, request("POST", "/api/schedules/cancel", `{"ID":"status/1"}`), 202, "")
}

func TestChatReturnsAnswer(t *testing.T) {
	expect(t, request("POST", "/api/chat", question), 200, "answer to why?")
}

func TestChatAboutUnknownIssueIsNotFound(t *testing.T) {
	expect(t, request("POST", "/api/chat", strings.Replace(question, "web", "other", 1)), 404, "")
}

func TestChatShowsModelError(t *testing.T) {
	expect(t, request("POST", "/api/chat", strings.Replace(question, "why?", "fail", 1)), 200, `{"Error":"No answer: model is down"}`)
}

func TestChatNeedsNoIssue(t *testing.T) {
	expect(t, request("POST", "/api/chat", `{"Chat":["what is broken?"]}`), 200, "answer about all")
}

func TestUnfinishedAnswerIsSent(t *testing.T) {
	expect(t, request("POST", "/api/chat", question), 200, `{"Text":"half an ans"}`)
}

func TestOtherSitesCannotChat(t *testing.T) {
	req := request("POST", "/api/chat", question)
	req.Header.Set("Origin", "https://evil.example")
	expect(t, req, 403, "")
}

func TestOtherHostNamesAreRefused(t *testing.T) {
	req := request("GET", "/api/issues", "")
	req.Host = "evil.example:8090"
	expect(t, req, 403, "")
}

func TestNamesBelowLocalhostAreServed(t *testing.T) {
	req := request("GET", "/api/issues", "")
	req.Host = "triage.localhost"
	expect(t, req, 200, "")
}

func request(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "localhost:8090"
	return req
}

func TestSpeechIsAnswered(t *testing.T) {
	conn := dial(t)
	_ = conn.Write(t.Context(), websocket.MessageText, []byte(`{"Rate":16000}`))
	_ = conn.Write(t.Context(), websocket.MessageBinary, []byte("hello"))
	if kind, got, err := conn.Read(t.Context()); kind != websocket.MessageBinary || string(got) != "echo hello" {
		t.Errorf("got %v %q %v", kind, got, err)
	}
}

func TestVoiceAboutUnknownIssueShowsError(t *testing.T) {
	conn := dial(t)
	_ = conn.Write(t.Context(), websocket.MessageText, []byte(`{"Rate":16000,"Resource":{"Name":"other"}}`))
	if _, got, err := conn.Read(t.Context()); !strings.Contains(string(got), "no longer exists") {
		t.Errorf("got %q %v", got, err)
	}
}

func TestVoiceErrorNamesTheIssueInTheLog(t *testing.T) {
	lines := make(logLines, 1)
	conn := dialWithLog(t, zerolog.New(lines))
	_ = conn.Write(t.Context(), websocket.MessageText, []byte(`{"Rate":16000,"Resource":{"Cluster":"a","Name":"other"}}`))
	select {
	case got := <-lines:
		if !strings.Contains(got, `"cluster":"a"`) || !strings.Contains(got, `"name":"other"`) {
			t.Errorf("got %s, want the cluster and name of the issue", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("nothing was logged")
	}
}

// logLines gets each line of a log.
type logLines chan string

func (l logLines) Write(line []byte) (int, error) {
	l <- string(line)
	return len(line), nil
}

func TestOtherSitesCannotTalk(t *testing.T) {
	req := request("GET", "/api/voice", "")
	for name, value := range map[string]string{"Origin": "https://evil.example", "Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="} {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	talk := func(context.Context, *store.Record, []string, int, <-chan []byte, func(voice.Part)) error { return nil }
	Handler(store.New(time.Hour), &usage.Counter{}, nil, nil, nil, nil, talk, zerolog.Nop()).ServeHTTP(w, req)
	if w.Code != 403 {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

// dial connects to an agent that repeats what it hears.
func dial(t *testing.T) *websocket.Conn {
	t.Helper()
	return dialWithLog(t, zerolog.Nop())
}

func dialWithLog(t *testing.T, log zerolog.Logger) *websocket.Conn {
	t.Helper()
	talk := func(_ context.Context, _ *store.Record, _ []string, _ int, microphone <-chan []byte, say func(voice.Part)) error {
		say(voice.Part{Audio: append([]byte("echo "), <-microphone...)})
		return nil
	}
	srv := httptest.NewServer(Handler(store.New(time.Hour), &usage.Counter{}, nil, nil, nil, nil, talk, log))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.Dial(t.Context(), srv.URL+"/api/voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func expect(t *testing.T, req *http.Request, status int, body string) {
	t.Helper()
	records := store.New(time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	serviceMap := servicemap.New(func(context.Context) ([]servicemap.Connection, error) {
		cancel() // read once
		return []servicemap.Connection{{Client: servicemap.Service{Cluster: "a", Namespace: "default", Name: "web"}, Server: servicemap.Service{Cluster: "a", Namespace: "default", Name: "db"}}}, nil
	}, nil)
	serviceMap.Run(ctx, zerolog.Nop())
	records.Add(store.Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: "web"}, store.Warning{Reason: "BackOff", Count: 1, LastSeen: time.Now()})
	answer := func(_ context.Context, about *store.Record, chat []string, progress func(text, toolCall string)) (store.Finding, error) {
		if chat[0] == "fail" {
			return store.Finding{}, errors.New("model is down")
		}
		if about == nil {
			return store.Finding{Text: "answer about all"}, nil
		}
		progress("half an ans", "")
		return store.Finding{Text: "answer to " + chat[0]}, nil
	}
	w := httptest.NewRecorder()
	Handler(records, &usage.Counter{}, serviceMap, fakeMemory{}, fakeSchedules{}, answer, nil, zerolog.Nop()).ServeHTTP(w, req)
	if w.Code != status || !strings.Contains(w.Body.String(), body) {
		t.Errorf("got %d %s, want %d with %q", w.Code, w.Body, status, body)
	}
}

func TestPageShowsEarlierIssues(t *testing.T) {
	expect(t, request("GET", "/api/issues", ""), 200, `"Earlier":[{"Cluster":"a","Resource":"shop/Pod/old"`)
}

func TestFactsOfEarlierIssueAreRead(t *testing.T) {
	expect(t, request("GET", "/api/earlier?cluster=a&resource=shop/Pod/old&first=2026-12-21T14:05:00Z", ""), 200, "facts about shop/Pod/old of 14:05")
}

type fakeMemory struct{}

func (fakeMemory) Earlier([]store.Issue) []memory.Entry {
	return []memory.Entry{{Cluster: "a", Resource: "shop/Pod/old"}}
}

func (fakeMemory) Facts(_ context.Context, e memory.Entry) (string, error) {
	return "facts about " + e.Resource + " of " + e.First.Format("15:04"), nil
}

func TestPageShowsEvents(t *testing.T) {
	expect(t, request("GET", "/api/issues", ""), 200, `"Events":[{"Cluster":"a","Namespace":"default","Kind":"Pod","Name":"web","Reason":"BackOff"`)
}

type fakeSchedules struct{}

func (fakeSchedules) Add(_ context.Context, minutes int, _ bool, _ int) (durable.Schedule, error) {
	if minutes < 1 {
		return durable.Schedule{}, errors.New("too early")
	}
	return durable.Schedule{}, nil
}

func (fakeSchedules) List(context.Context) ([]durable.Schedule, error) {
	return []durable.Schedule{{ID: "status/1"}}, nil
}

func (fakeSchedules) Cancel(context.Context, string) error { return nil }
