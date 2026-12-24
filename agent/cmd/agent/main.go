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

	"github.com/rs/zerolog"
	"golang.org/x/sync/errgroup"
	"k8s.io/klog/v2"

	"github.com/nomatterz/always-on-labs/agent/internal/decision"
	"github.com/nomatterz/always-on-labs/agent/internal/durable"
	"github.com/nomatterz/always-on-labs/agent/internal/jobs"
	"github.com/nomatterz/always-on-labs/agent/internal/mcpserver"
	"github.com/nomatterz/always-on-labs/agent/internal/memory"
	"github.com/nomatterz/always-on-labs/agent/internal/pipeline"
	"github.com/nomatterz/always-on-labs/agent/internal/reasoning"
	"github.com/nomatterz/always-on-labs/agent/internal/servicemap"
	"github.com/nomatterz/always-on-labs/agent/internal/servicemap/beyla"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/tracing"
	"github.com/nomatterz/always-on-labs/agent/internal/watcher"
	"github.com/nomatterz/always-on-labs/agent/internal/web"
	"github.com/nomatterz/always-on-labs/agent/internal/xray"
)

func main() {
	c, err := loadConfig(flag.CommandLine, os.Args[1:])
	log := zerolog.New(os.Stderr).Level(c.logLevel).With().Timestamp().Logger()
	if err != nil {
		log.Fatal().Str("component", "agent").Err(err).Msg("invalid settings")
	}
	stdlog.SetOutput(io.Discard)                                                                            // ADK writes the handles of live sessions there, which nobody else should have
	klog.SetSlogLogger(slog.New(zerolog.NewSlogHandler(log.With().Str("component", "client-go").Logger()))) // client-go logs through klog

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopTracing, err := tracing.Setup(ctx, func(err error) {
		log.Warn().Str("component", "tracing").Err(err).Msg("cannot send traces")
	})
	if err != nil {
		log.Fatal().Str("component", "agent").Err(err).Msg("invalid OTEL_* settings")
	}

	err = run(ctx, c, log)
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

// newServiceMap returns nil if there is no --metrics-url.
func newServiceMap(c config) (*servicemap.Map, error) {
	if c.metricsURL == "" {
		return nil, nil
	}
	source, err := beyla.Source(c.metricsURL)
	if err != nil {
		return nil, fmt.Errorf("invalid --metrics-url: %w", err)
	}
	return servicemap.New(source, splitList(c.ignoredServices)), nil
}

func newDecisionModel(ctx context.Context, c config) (decision.Model, error) {
	switch c.decisionProvider {
	case "gemini":
		return decision.NewGemini(ctx, os.Getenv("GEMINI_API_KEY"), c.decisionModel, c.reasoning.Usage)
	case "openai":
		return decision.NewOpenAI(c.decisionBaseURL, os.Getenv(c.decisionKeyEnv), c.decisionModel, c.reasoning.Usage), nil
	default:
		return nil, fmt.Errorf("unknown --decision-provider %q", c.decisionProvider)
	}
}

// run runs all parts of this process until ctx is done or one of them fails.
func run(ctx context.Context, c config, log zerolog.Logger) error {
	if c.reasoning.GitHubToken == "" && c.mode != modeWatcher {
		log.Warn().Str("component", "agent").Msg("GITHUB_TOKEN is not set, there are no GitHub tools")
	}
	if c.mode == modeReasoner {
		return runReasoner(ctx, c, log)
	}
	return runWatcher(ctx, c, log)
}

// runReasoner does the jobs of the watcher at --watcher-url.
func runReasoner(ctx context.Context, c config, log zerolog.Logger) error {
	c.reasoning.AgentMCPURL, c.reasoning.AgentMCPToken = strings.TrimSuffix(c.watcherURL, "/")+jobs.ToolsPath, c.jobsToken
	reasoner, err := reasoning.New(ctx, c.reasoning)
	if err != nil {
		return err
	}
	answer := func(ctx context.Context, clusters []string, rec *store.Record, messages []string, progress func(text, toolCall string)) (store.Finding, error) {
		return reasoner.For(clusters).Answer(ctx, rec, messages, progress)
	}
	g, ctx := errgroup.WithContext(ctx)
	investigate, reflect, err := background(ctx, g, c, reasoner, log)
	if err != nil {
		return err
	}
	g.Go(func() error {
		jobs.Worker{WatcherURL: c.watcherURL, Token: c.jobsToken, Lanes: splitList(c.jobs), Investigate: investigate, Reflect: reflect, Answer: answer,
			Usage: c.reasoning.Usage, Log: log}.Run(ctx)
		return nil
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /readyz", func(http.ResponseWriter, *http.Request) {})
	serve(ctx, g, c.addr, mux, log)
	log.Info().Str("component", "agent").Str("mode", c.mode).Str("watcher", c.watcherURL).Msg("agent started")
	return g.Wait()
}

// background returns what reasoner does without a person who waits for it. With --temporal-address,
// it goes on after a restart.
func background(ctx context.Context, g *errgroup.Group, c config, reasoner *reasoning.Reasoner, log zerolog.Logger) (pipeline.InvestigateFunc, pipeline.ReflectFunc, error) {
	if c.temporalAddress == "" {
		return reasoner.Investigate, reasoner.Reflect, nil
	}
	d, err := durable.New(c.temporalAddress, reasoner, splitList(c.jobs), log)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid --temporal-address: %w", err)
	}
	g.Go(func() error {
		d.Run(ctx)
		return nil
	})
	return d.Investigate, d.Reflect, nil
}

// runWatcher runs everything, but leaves all reasoning to AX tasks in modeWatcher.
func runWatcher(ctx context.Context, c config, log zerolog.Logger) error {
	clients, err := newClients(c.kubeconfig, c.contexts, log)
	if err != nil {
		return err
	}
	serviceMap, err := newServiceMap(c)
	if err != nil {
		return err
	}
	model, err := newDecisionModel(ctx, c)
	if err != nil {
		return err
	}
	records := store.New(c.history)
	records.Map = serviceMap
	rules := decision.Rules{CriticalNamespaces: splitList(c.criticalNamespaces), FailingPods: c.blastRadius}

	known := mcpserver.New(records, c.reasoning.Usage, serviceMap)
	forChat := known
	var schedules *durable.Schedules
	if c.temporalAddress != "" {
		if schedules, err = durable.NewSchedules(c.temporalAddress, log); err != nil {
			return fmt.Errorf("invalid --temporal-address: %w", err)
		}
		forChat = mcpserver.New(records, c.reasoning.Usage, serviceMap)
		mcpserver.AddSchedules(forChat, schedules)
	}
	clusters := slices.Sorted(maps.Keys(clients))
	g, ctx := errgroup.WithContext(ctx)

	mux := http.NewServeMux()
	var investigate pipeline.InvestigateFunc
	var reflect pipeline.ReflectFunc
	var answer web.AnswerFunc
	var talk web.TalkFunc
	if c.mode == modeWatcher {
		investigator, err := jobs.NewAXTask(c.axServer, c.axInvestigationTask)
		if err != nil {
			return fmt.Errorf("invalid --ax-server or --ax-investigation-task: %w", err)
		}
		reflector, err := jobs.NewAXTask(c.axServer, c.axReflectionTask)
		if err != nil {
			return fmt.Errorf("invalid --ax-reflection-task: %w", err)
		}
		queue := jobs.NewQueue(c.jobsToken, c.reasoning.Usage, investigator, reflector, c.axIdle, log)
		queue.Clusters = clusters
		// No voice: the gateway of AX refuses the WebSocket that it needs.
		investigate, reflect, answer = queue.Investigate, queue.Reflect, queue.Answer
		mux.Handle("/jobs/", queue.Handler(mcpserver.Handler(forChat)))
		g.Go(func() error {
			queue.Run(ctx)
			return nil
		})
	} else {
		llm := c.reasoning
		llm.AgentMCP, llm.Clusters = forChat, clusters
		reasoner, err := reasoning.New(ctx, llm)
		if err != nil {
			return err
		}
		if investigate, reflect, err = background(ctx, g, c, reasoner, log); err != nil {
			return err
		}
		answer, talk = reasoner.Answer, reasoner.Talk
	}
	var scheduled web.Schedules
	if schedules != nil {
		scheduled = schedules
		g.Go(func() error {
			issues := func() string { return store.Fingerprint(records.OpenIssues()) }
			schedules.Run(ctx, issues, func(ctx context.Context) (store.Finding, error) {
				return answer(ctx, nil, []string{reasoning.StatusQuestion}, nil)
			})
			return nil
		})
	}
	var remembered web.Memory
	var due func() bool
	if c.reasoning.XRayMCPURL != "" {
		saved := memory.New(xray.New(c.reasoning.XRayMCPURL, c.reasoning.XRayToken), clients, c.protectFacts, log)
		reflect = saved.Reflect(reflect, records)
		due = func() bool { return saved.Due(records) }
		investigate = saved.Investigate(investigate, records.Issues)
		remembered = saved
		g.Go(func() error {
			saved.Save(ctx, records, serviceMap)
			return nil
		})
	}
	decisions, add := pipeline.NewDecisionQueue(records)
	investigations := pipeline.NewInvestigationQueue(records)
	g.Go(func() error {
		pipeline.Decide(ctx, decisions, records, model, rules, log)
		return nil
	})
	g.Go(func() error {
		pipeline.Investigate(ctx, investigations, records, clients, investigate, log)
		return nil
	})
	g.Go(func() error {
		pipeline.Reflect(ctx, records, c.reflectionInterval, due, reflect, log)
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
			pipeline.Resolve(ctx, cluster, client, records, log)
			return nil
		})
		g.Go(func() error {
			return watcher.Run(ctx, cluster, client, add, func() { ready.Store(true) }, log)
		})
	}

	mux.Handle("/", web.Handler(records, c.reasoning.Usage, serviceMap, remembered, scheduled, answer, talk, log))
	mux.Handle("/mcp", web.LocalOnly(mcpserver.Handler(known)))
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			http.Error(w, "no cluster synced yet", http.StatusServiceUnavailable)
		}
	})
	serve(ctx, g, c.addr, mux, log)

	log.Info().Str("component", "agent").Str("mode", c.mode).Int("clusters", len(clients)).Str("addr", c.addr).
		Int("max_tool_calls", c.reasoning.MaxToolCalls).Int("max_model_calls", c.reasoning.MaxModelCalls).
		Stringer("model_limits", c.limits).Msg("agent started")
	return g.Wait()
}

// serve answers HTTP requests in g until ctx is done.
func serve(ctx context.Context, g *errgroup.Group, addr string, mux *http.ServeMux, log zerolog.Logger) {
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          stdlog.New(log.With().Str("component", "http").Logger(), "", 0), // the standard log is off
		BaseContext:       func(net.Listener) context.Context { return ctx },               // a stop also ends running chats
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
}
