package main

import (
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEnvVarSetsFlag(t *testing.T) {
	expectSetting(t, "from env")
}

func TestFlagWinsOverEnvVar(t *testing.T) {
	expectSetting(t, "from flag", "--log-color=from flag")
}

func TestInvalidEnvVarIsAnError(t *testing.T) {
	t.Setenv("MAX_CALLS", "many")
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.Int("max-calls", 1, "")
	if err := setFromEnv(flags); err == nil {
		t.Error("got no error")
	}
}

func TestInvalidSettingIsAnError(t *testing.T) {
	for _, arg := range []string{"--blast-radius=0", "--history=1m", "--reasoning-provider=openai", "--decision-provider=openai", "--voice-max-duration=20m", "--reasoning-max-tool-result=100",
		"--mode=other", "--mode=watcher", "--mode=reasoner"} {
		flags := flag.NewFlagSet("", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		if _, err := loadConfig(flags, []string{arg}); err == nil {
			t.Errorf("%s was accepted", arg)
		}
	}
}

func TestMemoryIsOneTenant(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "secret")
	t.Setenv("XRAY_TOKEN", "secret")
	for url, want := range map[string]bool{"http://xray/mcp/t/triage": true, "http://xray/mcp/admin": false, "http://xray/mcp": false, "http://xray/mcp/t/": false} {
		if _, err := loadConfig(flag.NewFlagSet("", flag.ContinueOnError), []string{"--xray-mcp-url=" + url}); (err == nil) != want {
			t.Errorf("%s: got error %v", url, err)
		}
	}
}

func TestDecisionEndpointGetsOnlyItsOwnKey(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "gemini-secret")
	t.Setenv("OPENAI_API_KEY", "openai-secret")
	t.Setenv("DECISION_KEY", "own")
	for keyEnv, want := range map[string]string{"": "", "DECISION_KEY": "Bearer own"} {
		got := "no request"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			got = req.Header.Get("Authorization")
			w.WriteHeader(http.StatusTeapot)
		}))
		flags := flag.NewFlagSet("", flag.ContinueOnError)
		c, err := loadConfig(flags, []string{"--decision-provider=openai", "--decision-base-url=" + srv.URL, "--decision-api-key-env=" + keyEnv})
		if err != nil {
			t.Fatal(err)
		}
		m, err := newDecisionModel(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.Decide(t.Context(), "") // fails, only the request matters
		srv.Close()
		if got != want {
			t.Errorf("key env %q: got Authorization %q, want %q", keyEnv, got, want)
		}
	}
}

func TestGeminiKeyIsOnlyForGemini(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "gemini-secret")
	t.Setenv("LLM_KEY", "own")
	for want, args := range map[string][]string{
		"gemini-secret": nil,
		"":              {"--reasoning-provider=openai", "--reasoning-base-url=http://localhost"},
		"own":           {"--reasoning-provider=openai", "--reasoning-base-url=http://localhost", "--reasoning-api-key-env=LLM_KEY"},
	} {
		c, err := loadConfig(flag.NewFlagSet("", flag.ContinueOnError), args)
		if err != nil {
			t.Fatal(err)
		}
		if c.reasoning.APIKey != want {
			t.Errorf("%v: got key %q, want %q", args, c.reasoning.APIKey, want)
		}
	}
}

func TestEmptyListHasNoEntries(t *testing.T) {
	if got := splitList(""); len(got) != 0 {
		t.Errorf("got %q, want none", got)
	}
}

func expectSetting(t *testing.T, want string, args ...string) {
	t.Helper()
	t.Setenv("LOG_COLOR", "from env")
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	got := flags.String("log-color", "", "")
	if err := setFromEnv(flags); err != nil {
		t.Fatal(err)
	}
	if err := flags.Parse(args); err != nil {
		t.Fatal(err)
	}
	if *got != want {
		t.Errorf("got %q, want %q", *got, want)
	}
}
