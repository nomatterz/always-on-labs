package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/nomatterz/always-on-labs/agent/internal/jobs"
	"github.com/nomatterz/always-on-labs/agent/internal/reasoning"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

// config holds the settings. Those for the reasoning model are in its own config.
type config struct {
	mode                                  string // one of the modes below
	watcherURL                            string // for modeReasoner
	jobsToken                             string // shared by the watcher and its reasoner
	axServer                              string // for modeWatcher, as the next three
	axInvestigationTask, axReflectionTask string
	axIdle                                time.Duration
	jobs                                  string // for modeReasoner

	kubeconfig, contexts string
	addr                 string
	history              time.Duration
	logLevel             zerolog.Level

	criticalNamespaces string
	blastRadius        int

	reflectionInterval time.Duration
	protectFacts       time.Duration

	decisionProvider, decisionModel string
	decisionBaseURL, decisionKeyEnv string // for openai
	reasoning                       reasoning.Config
	reasoningKeyEnv                 string
	limits                          usage.Limits

	metricsURL, ignoredServices string
	temporalAddress             string
}

// Modes, which say what this process does.
const (
	modeFull     = "full"
	modeWatcher  = "watcher"  // leaves all reasoning to a reasoner
	modeReasoner = "reasoner" // does it for a watcher, in an AX task
)

// loadConfig reads the settings from args, and from env vars for what args leave out.
func loadConfig(flags *flag.FlagSet, args []string) (config, error) {
	var c config
	c.addFlags(flags)
	envErr := setFromEnv(flags)
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	if c.reasoningKeyEnv == "" && c.reasoning.Provider == "gemini" { // never for openai, which can be anyone's endpoint
		c.reasoningKeyEnv = "GEMINI_API_KEY"
	}
	c.reasoning.APIKey = os.Getenv(c.reasoningKeyEnv)
	c.reasoning.VoiceAPIKey = os.Getenv("GEMINI_API_KEY")
	c.reasoning.GitHubToken = os.Getenv("GITHUB_TOKEN")
	c.reasoning.XRayToken = os.Getenv("XRAY_TOKEN")
	c.jobsToken = os.Getenv("JOBS_TOKEN")
	c.reasoning.Usage = &usage.Counter{Limits: c.limits}
	if envErr != nil {
		return c, envErr
	}
	return c, c.validate()
}

func (c *config) addFlags(flags *flag.FlagSet) {
	flags.StringVar(&c.mode, "mode", modeFull, "full does everything in this process; watcher leaves investigations, reflections and the chat to the reasoners in --ax-investigation-task and --ax-reflection-task, and has no voice; reasoner does them for the watcher at --watcher-url")
	flags.StringVar(&c.axInvestigationTask, "ax-investigation-task", "", "AX `task`, as atespace/name, that investigates and answers the chat for --mode=watcher; it is resumed when there is work")
	flags.StringVar(&c.axReflectionTask, "ax-reflection-task", "", "AX `task`, as atespace/name, that reflects for --mode=watcher")
	flags.StringVar(&c.jobs, "jobs", strings.Join(jobs.Lanes, ","), "comma-separated kinds of `jobs` that --mode=reasoner does")
	flags.StringVar(&c.watcherURL, "watcher-url", "", "`URL` of the watcher, for --mode=reasoner")
	flags.StringVar(&c.axServer, "ax-server", "ax-server.ax-system:8080", "`address` of the API of AX, for the tasks")
	flags.DurationVar(&c.axIdle, "ax-idle", time.Minute, "suspend an AX task after this time without work")
	flags.StringVar(&c.kubeconfig, "kubeconfig", "", "kubeconfig `path` (default $KUBECONFIG, then ~/.kube/config)")
	flags.StringVar(&c.contexts, "contexts", "", "comma-separated kubeconfig contexts to watch (default all)")
	flags.StringVar(&c.addr, "http-addr", "localhost:8090", "listen `address` for the web page, /mcp, /healthz and /readyz")
	flags.DurationVar(&c.history, "history", time.Hour, "how long a resource stays after its last warning, and the period that the page shows")
	flags.StringVar(&c.criticalNamespaces, "critical-namespaces", "kube-system", "comma-separated `namespaces` in which problems are of high severity, which are investigated at once")
	flags.IntVar(&c.blastRadius, "blast-radius", 5, "this many failing pods in one namespace are of high severity")
	flags.DurationVar(&c.reflectionInterval, "reflection-interval", 30*time.Minute, "time between two passes of the reflection loop; new issues of high severity do not wait for it")
	flags.DurationVar(&c.protectFacts, "reflection-protect-facts", 12*time.Hour, "how long after the last warning the facts about an issue stay in x-ray; then the reflection loop makes them part of a pattern or drops them")
	flags.StringVar(&c.decisionProvider, "decision-provider", "gemini", "`provider` of the decision model: gemini (key in GEMINI_API_KEY) or openai (any endpoint with OpenAI's Decisions API)")
	flags.StringVar(&c.decisionModel, "decision-model", "gemini-decision-1", "decision model `name`, such as gpt-6-luna for --decision-provider=openai")
	flags.StringVar(&c.decisionBaseURL, "decision-base-url", "", "endpoint `URL` for --decision-provider=openai, such as https://api.openai.com/v1/")
	flags.StringVar(&c.decisionKeyEnv, "decision-api-key-env", "", "`name` of the env var holding the API key for --decision-provider=openai; no key is sent if empty")
	flags.StringVar(&c.reasoning.Provider, "reasoning-provider", "gemini", "`provider` of the reasoning model: gemini or openai (any OpenAI-compatible endpoint)")
	flags.StringVar(&c.reasoning.Model, "investigation-model", "gemini-3.5-flash-lite", "reasoning model `name`, for investigations and the chat")
	flags.StringVar(&c.reasoning.ReflectionModel, "reflection-model", "", "reasoning model `name` for the reflection loop, of the same provider (default --investigation-model)")
	flags.StringVar(&c.reasoning.BaseURL, "reasoning-base-url", "", "OpenAI-compatible endpoint `URL`, for --reasoning-provider=openai")
	flags.StringVar(&c.reasoningKeyEnv, "reasoning-api-key-env", "", "`name` of the env var holding the API key of the reasoning model (default GEMINI_API_KEY for --reasoning-provider=gemini; for openai, no key is sent if empty)")
	flags.IntVar(&c.reasoning.MaxToolCalls, "reasoning-max-tool-calls", 10, "tool calls per investigation, reflection or chat question")
	flags.IntVar(&c.reasoning.MaxModelCalls, "reasoning-max-model-calls", 8, "model calls per investigation, reflection or chat question")
	flags.IntVar(&c.reasoning.MaxToolResult, "reasoning-max-tool-result", 16_000, "`bytes` of a tool result that the model gets at once; of a larger one it gets the start, and can search the rest")
	flags.StringVar(&c.reasoning.VoiceModel, "voice-model", "gemini-3.8-live", "Gemini Live model `name` for spoken conversations, with the key in GEMINI_API_KEY; there is no voice if empty")
	flags.DurationVar(&c.reasoning.VoiceMaxDuration, "voice-max-duration", 10*time.Minute, "longest spoken conversation, at most 15m, which is what Gemini allows")
	c.limits = usage.Limits{ // our own caution, not the quota of the provider
		"*":                 {RequestsPerMinute: 10, TokensPerMinute: 200_000, RequestsPerDay: 500},
		"gemini-4-hydrogen": {RequestsPerMinute: 10, TokensPerMinute: 200_000, RequestsPerDay: 20}, // the free quota
		"gemini-decision-1": {RequestsPerMinute: 60, RequestsPerDay: 2000},
	}
	flags.Var(c.limits, "model-limits", "space-separated `limits` of the models, as name=rpm:10,tpm:200000,rpd:500: requests and tokens per minute, requests per day; * is any other model; 0 or left out is unlimited")
	flags.StringVar(&c.reasoning.KubernetesMCPURL, "k8s-mcp-url", "http://localhost:8091/mcp", "`URL` of kubernetes-mcp-server")
	flags.StringVar(&c.reasoning.GitHubMCPURL, "github-mcp-url", "http://localhost:8092/", "`URL` of github-mcp-server, used if GITHUB_TOKEN is set")
	flags.StringVar(&c.reasoning.TempoMCPURL, "tempo-mcp-url", "", "`URL` of the MCP server of Tempo, for investigations and the chat; they have no traces if empty")
	flags.StringVar(&c.reasoning.XRayMCPURL, "xray-mcp-url", "", "`URL` of the MCP endpoint of a tenant in x-ray, such as http://xray/mcp/t/triage, with a token in XRAY_TOKEN; if empty, the agent remembers no earlier issues")
	flags.StringVar(&c.metricsURL, "metrics-url", "", "`URL` of a Prometheus API with the metrics of Beyla, for the service map; there is none if empty")
	flags.StringVar(&c.ignoredServices, "ignore-services", "", "comma-separated `services`, as namespace/name, to leave out of the service map")
	flags.StringVar(&c.temporalAddress, "temporal-address", "", "`address` of Temporal, such as temporal.temporal:7233, which keeps each step of investigations and reflections, so that they go on after a restart, and lets the chat schedule a status for later; if empty, there is neither")
	flags.TextVar(&c.logLevel, "log-level", zerolog.InfoLevel, "log `level`: debug, info, warn or error")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Flags:")
		flags.PrintDefaults()
		fmt.Fprintln(flags.Output(), "Each flag can also be set by an env var, such as LOG_LEVEL for --log-level. A flag wins.\n"+
			"Env vars without a flag, besides API keys:\n"+
			"  GITHUB_TOKEN\n    \tread-only token for the GitHub tools; there are none without it\n"+
			"  JOBS_TOKEN\n    \tany secret that the watcher and its reasoner share\n"+
			"  XRAY_TOKEN\n    \ttoken of the agent in x-ray, for --xray-mcp-url\n"+
			"  OTEL_EXPORTER_OTLP_ENDPOINT\n    \tURL to send traces of the agent to; other OTEL_* env vars work too")
	}
}

// tenantURL keeps the agent out of the memories of others: x-ray has one endpoint for each tenant.
var tenantURL = regexp.MustCompile(`^https?://[^/]+/mcp/t/[A-Za-z0-9_-]+$`)

func (c *config) validate() error {
	if c.mode != modeFull && c.mode != modeWatcher && c.mode != modeReasoner {
		return fmt.Errorf("unknown --mode %q", c.mode)
	}
	if c.mode == modeWatcher && (c.axInvestigationTask == "" || c.axReflectionTask == "") {
		return errors.New("--mode=watcher needs --ax-investigation-task and --ax-reflection-task")
	}
	for _, name := range splitList(c.jobs) {
		if !slices.Contains(jobs.Lanes, name) {
			return fmt.Errorf("unknown kind of job %q in --jobs", name)
		}
	}
	if c.mode == modeReasoner && c.watcherURL == "" {
		return errors.New("--mode=reasoner needs --watcher-url")
	}
	if c.mode != modeFull && c.jobsToken == "" {
		return fmt.Errorf("--mode=%s needs a shared secret in JOBS_TOKEN", c.mode)
	}
	if c.reasoning.BaseURL == "" && c.reasoning.Provider == "openai" {
		return errors.New("--reasoning-base-url is required for --reasoning-provider=openai")
	}
	if c.decisionBaseURL == "" && c.decisionProvider == "openai" {
		return errors.New("--decision-base-url is required for --decision-provider=openai")
	}
	if c.reasoning.XRayMCPURL != "" && !tenantURL.MatchString(c.reasoning.XRayMCPURL) {
		return errors.New("--xray-mcp-url must be the endpoint of one tenant, such as http://xray/mcp/t/triage")
	}
	if c.reasoning.XRayMCPURL != "" && c.reasoning.XRayToken == "" {
		return errors.New("--xray-mcp-url needs a token in XRAY_TOKEN")
	}
	if c.blastRadius < 1 {
		return errors.New("--blast-radius must be at least 1")
	}
	if c.history < 30*time.Minute { // an issue counts as open for 15 minutes after a warning
		return errors.New("--history must be at least 30m")
	}
	if c.reasoning.MaxToolCalls < 1 || c.reasoning.MaxModelCalls < 1 {
		return errors.New("--reasoning-max-tool-calls and --reasoning-max-model-calls must be at least 1")
	}
	if c.reasoning.MaxToolResult < 4000 { // else a preview is hardly smaller
		return errors.New("--reasoning-max-tool-result must be at least 4000")
	}
	if c.reasoning.VoiceMaxDuration <= 0 || c.reasoning.VoiceMaxDuration > 15*time.Minute {
		return errors.New("--voice-max-duration must be more than 0 and at most 15m")
	}
	return nil
}

// setFromEnv sets each flag that has an env var of the same name, such as
// LOG_LEVEL for --log-level.
func setFromEnv(flags *flag.FlagSet) error {
	var err error
	flags.VisitAll(func(f *flag.Flag) {
		name := strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))
		if value := os.Getenv(name); value != "" && f.Name != "kubeconfig" { // client-go reads KUBECONFIG, which can be a list
			if e := f.Value.Set(value); e != nil {
				err = errors.Join(err, fmt.Errorf("invalid %s: %w", name, e))
			}
		}
	})
	return err
}

// splitList returns the entries of a comma-separated list. It leaves out empty ones, because
// "" would match resources that have no namespace.
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}
