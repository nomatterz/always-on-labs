// Command agent watches Kubernetes clusters, triages their Warning events and
// serves a page with the results.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	stdlog "log"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"
	"k8s.io/klog/v2"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/mcpserver"
	"github.com/nomatterz/always-on-labs/lab-2/internal/pipeline"
	"github.com/nomatterz/always-on-labs/lab-2/internal/reasoning"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap/beyla"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/tracing"
	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
	"github.com/nomatterz/always-on-labs/lab-2/internal/watcher"
	"github.com/nomatterz/always-on-labs/lab-2/internal/web"
)

func main() {
	kubeconfig := flag.String("kubeconfig", "", "kubeconfig `path` (default $KUBECONFIG, then ~/.kube/config)")
	contexts := flag.String("contexts", "", "comma-separated kubeconfig contexts to watch (default all)")
	addr := flag.String("http-addr", "localhost:8090", "listen `address` for the web page, /mcp, /healthz and /readyz")
	history := flag.Duration("history", time.Hour, "how long a resource stays after its last warning, and the period that the page shows")
	criticalNamespaces := flag.String("critical-namespaces", "kube-system", "comma-separated `namespaces` in which problems are of high severity, which are investigated at once")
	blastRadius := flag.Int("blast-radius", 5, "this many failing pods in one namespace are of high severity")
	reflectionInterval := flag.Duration("reflection-interval", 3*time.Hour, "time between two passes of the reflection loop when nothing changes")
	reflectionMinGap := flag.Duration("reflection-min-gap", 30*time.Minute, "shortest time between two passes when something changed; new issues of high severity do not wait for it")
	maxInvestigations := flag.Int("reflection-max-investigations", 5, "how many investigations one pass can start; the rest waits for the next pass")
	decisionAPI := flag.String("decision-api", "gemini", "`API` of the decision model: gemini (Decisions API, key in GEMINI_API_KEY) or chat (OpenAI-compatible)")
	decisionModel := flag.String("decision-model", "gemini-decision-1", "decision model `name`; set a chat model with --decision-api=chat")
	llmProvider := flag.String("llm-provider", "gemini", "`provider` of the reasoning model: gemini or openai (any OpenAI-compatible endpoint)")
	llmModel := flag.String("llm-model", "gemini-3.5-flash-lite", "reasoning model `name`")
	llmBaseURL := flag.String("llm-base-url", "", "OpenAI-compatible endpoint `URL`, for --llm-provider=openai and --decision-api=chat")
	llmKeyEnv := flag.String("llm-api-key-env", "GEMINI_API_KEY", "`name` of the env var holding the LLM API key")
	maxToolCalls := flag.Int("reasoning-max-tool-calls", 10, "tool calls per investigation, reflection or chat question")
	maxModelCalls := flag.Int("reasoning-max-model-calls", 8, "model calls per investigation, reflection or chat question")
	voiceModel := flag.String("voice-model", "gemini-3.8-live", "Gemini Live model `name` for spoken conversations, with the key in GEMINI_API_KEY; there is no voice if empty")
	voiceMaxDuration := flag.Duration("voice-max-duration", 10*time.Minute, "longest spoken conversation, at most 15m, which is what Gemini allows")
	limits := usage.Limits{ // our own caution, not the quota of the provider
		"*":                 {RequestsPerMinute: 10, TokensPerMinute: 200_000, RequestsPerDay: 500},
		"gemini-decision-1": {RequestsPerMinute: 60, RequestsPerDay: 2000},
	}
	flag.Var(limits, "model-limits", "space-separated `limits` of the models, as name=rpm:10,tpm:200000,rpd:500: requests and tokens per minute, requests per day; * is any other model; 0 or left out is unlimited")
	mcpURL := flag.String("k8s-mcp-url", "http://localhost:8091/mcp", "`URL` of kubernetes-mcp-server")
	githubURL := flag.String("github-mcp-url", "http://localhost:8092/", "`URL` of github-mcp-server, used if GITHUB_TOKEN is set")
	tempoURL := flag.String("tempo-mcp-url", "", "`URL` of the MCP server of Tempo, for investigations and the chat; they have no traces if empty")
	metricsURL := flag.String("metrics-url", "", "`URL` of a Prometheus API with the metrics of Beyla, for the service map; there is none if empty")
	ignoreServices := flag.String("ignore-services", "", "comma-separated `services`, as namespace/name, to leave out of the service map")
	var level zerolog.Level
	flag.TextVar(&level, "log-level", zerolog.InfoLevel, "log `level`: debug, info, warn or error")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Flags:")
		flag.PrintDefaults()
		fmt.Fprintln(flag.CommandLine.Output(), "Each flag can also be set by an env var, such as LOG_LEVEL for --log-level. A flag wins.\n"+
			"Env vars without a flag, besides API keys:\n"+
			"  GITHUB_TOKEN\n    \tread-only token for the GitHub tools; there are none without it\n"+
			"  OTEL_EXPORTER_OTLP_ENDPOINT\n    \tURL to send traces of the agent to; other OTEL_* env vars work too")
	}
	envErr := setFromEnv(flag.CommandLine)
	flag.Parse()

	log := zerolog.New(os.Stderr).Level(level).With().Timestamp().Logger()
	if envErr != nil {
		log.Fatal().Str("component", "agent").Err(envErr).Msg("invalid settings")
	}
	stdlog.SetOutput(io.Discard)                                                                            // ADK writes the handles of live sessions there, which nobody else should have
	klog.SetSlogLogger(slog.New(zerolog.NewSlogHandler(log.With().Str("component", "client-go").Logger()))) // client-go logs through klog

	stopTracing, err := tracing.Setup(context.Background(), func(err error) {
		log.Warn().Str("component", "tracing").Err(err).Msg("cannot send traces")
	})
	if err != nil {
		log.Fatal().Str("component", "agent").Err(err).Msg("invalid OTEL_* settings")
	}

	var serviceMap *servicemap.Map
	if *metricsURL != "" {
		source, err := beyla.Source(*metricsURL)
		if err != nil {
			log.Fatal().Str("component", "agent").Err(err).Msg("invalid --metrics-url")
		}
		serviceMap = servicemap.New(source, strings.Split(*ignoreServices, ","))
	}

	err = run(*kubeconfig, *contexts, *addr, *criticalNamespaces, *blastRadius, *history, *reflectionInterval, *reflectionMinGap, *maxInvestigations, *decisionAPI, *decisionModel, reasoning.Config{
		Provider:         *llmProvider,
		Model:            *llmModel,
		BaseURL:          *llmBaseURL,
		APIKey:           os.Getenv(*llmKeyEnv),
		Usage:            &usage.Counter{Limits: limits},
		KubernetesMCPURL: *mcpURL,
		GitHubMCPURL:     *githubURL,
		GitHubToken:      os.Getenv("GITHUB_TOKEN"),
		TempoMCPURL:      *tempoURL,
		VoiceModel:       *voiceModel,
		VoiceAPIKey:      os.Getenv("GEMINI_API_KEY"),
		VoiceMaxDuration: *voiceMaxDuration,
		MaxToolCalls:     *maxToolCalls,
		MaxModelCalls:    *maxModelCalls,
	}, serviceMap, log)
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := stopTracing(stopCtx); e != nil {
		log.Warn().Str("component", "tracing").Err(e).Msg("the last traces were not sent")
	}
	if err != nil {
		log.Fatal().Str("component", "agent").Err(err).Msg("agent failed")
	}
	log.Info().Str("component", "agent").Msg("agent stopped")
}

func newDecisionModel(api, model string, llm reasoning.Config) (decision.Model, error) {
	switch api {
	case "gemini":
		return decision.NewGemini(context.Background(), os.Getenv("GEMINI_API_KEY"), model, llm.Usage)
	case "chat":
		return decision.NewChat(openai.NewClient(option.WithBaseURL(llm.BaseURL), option.WithAPIKey(llm.APIKey)), model, llm.Usage), nil
	default:
		return nil, fmt.Errorf("unknown --decision-api %q", api)
	}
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

func run(kubeconfig, contexts, addr, criticalNamespaces string, blastRadius int, history, reflectionInterval, reflectionMinGap time.Duration, maxInvestigations int, decisionAPI, decisionModel string, llm reasoning.Config, serviceMap *servicemap.Map, log zerolog.Logger) error {
	if llm.BaseURL == "" && (llm.Provider == "openai" || decisionAPI == "chat") {
		return errors.New("--llm-base-url is required for an OpenAI-compatible model")
	}
	if blastRadius < 1 {
		return errors.New("--blast-radius must be at least 1")
	}
	if maxInvestigations < 0 {
		return errors.New("--reflection-max-investigations must not be negative")
	}
	if history < 30*time.Minute { // an issue counts as open for 15 minutes after a warning
		return errors.New("--history must be at least 30m")
	}
	if llm.MaxToolCalls < 1 || llm.MaxModelCalls < 1 {
		return errors.New("--reasoning-max-tool-calls and --reasoning-max-model-calls must be at least 1")
	}
	if llm.VoiceMaxDuration <= 0 || llm.VoiceMaxDuration > 15*time.Minute {
		return errors.New("--voice-max-duration must be more than 0 and at most 15m")
	}
	clients, err := newClients(kubeconfig, contexts, log)
	if err != nil {
		return err
	}
	model, err := newDecisionModel(decisionAPI, decisionModel, llm)
	if err != nil {
		return err
	}
	records := store.New(history)
	records.Rules = decision.Rules{CriticalNamespaces: strings.Split(criticalNamespaces, ","), FailingPods: blastRadius}
	records.Map, records.MaxInvestigations = serviceMap, maxInvestigations
	llm.Own = mcpserver.New(records, llm.Usage, serviceMap)
	llm.Clusters = slices.Sorted(maps.Keys(clients))
	reasoner, err := reasoning.New(context.Background(), llm)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	g, ctx := errgroup.WithContext(ctx)

	if llm.GitHubToken == "" {
		log.Warn().Str("component", "agent").Msg("GITHUB_TOKEN is not set, investigating without GitHub tools")
	}
	queue := pipeline.NewQueue(time.Second)
	flagged := pipeline.NewQueue(30 * time.Second) // investigations cost more, so retry later
	add := func(res store.Resource, w store.Warning) store.Record {
		defer queue.AddAfter(res, 5*time.Second) // one decision per burst of events
		return records.Add(res, w)
	}
	g.Go(func() error {
		pipeline.Decide(ctx, queue, flagged, records, model, log)
		return nil
	})
	g.Go(func() error {
		pipeline.Investigate(ctx, flagged, records, reasoner.Investigate, log)
		return nil
	})

	g.Go(func() error {
		pipeline.Reflect(ctx, flagged, records, reflectionInterval, reflectionMinGap, reasoner.Reflect, log)
		return nil
	})

	if serviceMap != nil {
		g.Go(func() error {
			serviceMap.Run(ctx, log)
			return nil
		})
	}

	var ready atomic.Bool // one synced cluster is enough: a dead one must not take the agent down
	for cluster, client := range clients {
		g.Go(func() error {
			return watcher.Run(ctx, cluster, client, add, func() { ready.Store(true) }, log)
		})
	}

	mux := http.NewServeMux()
	mux.Handle("/", web.Handler(records, llm.Usage, reasoner.Answer, reasoner.Talk, log))
	mux.Handle("/mcp", web.LocalOnly(mcpserver.Handler(llm.Own)))
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			http.Error(w, "no cluster synced yet", http.StatusServiceUnavailable)
		}
	})
	srv := &http.Server{
		Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:    stdlog.New(log.With().Str("component", "http").Logger(), "", 0), // the standard log is off
		BaseContext: func(net.Listener) context.Context { return ctx },               // a stop also ends running chats
	}
	g.Go(func() error {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	g.Go(func() error {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	})

	log.Info().Str("component", "agent").Int("clusters", len(clients)).Str("addr", addr).
		Int("max_tool_calls", llm.MaxToolCalls).Int("max_model_calls", llm.MaxModelCalls).Msg("agent started")
	return g.Wait()
}
