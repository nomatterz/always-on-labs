package pipeline

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/tracing"
)

const (
	debounce     = 45 * time.Second // wait this long for changes to settle,
	maxDebounce  = 5 * time.Minute  // but no longer than this
	reflectLimit = 5 * time.Minute
)

// ReflectFunc thinks about all warnings and past issues together.
type ReflectFunc func(context.Context, store.ReflectionInput) (store.Reflection, error)

// Reflect runs the reflection loop until ctx is done. A pass starts every
// interval while there are warnings, and earlier for a new issue of high severity.
// It also runs without warnings if due says that there are past issues to decide about; due can be nil.
// What a pass wants investigated is queued in flagged.
func Reflect(ctx context.Context, flagged Queue, records *store.Store, interval time.Duration, due func() bool, reflect ReflectFunc, log zerolog.Logger) {
	log = log.With().Str("component", "reflection").Logger()
	started := time.Now()
	var done, last string // fingerprints at the last pass and at the last tick
	var changedAt, settlingSince, passedAt, retryAt time.Time
	var failures int
	var knownHigh []string
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		issues := records.ToReflect()
		now := store.Fingerprint(issues)
		if now != last {
			if last == done {
				settlingSince = time.Now()
			}
			last, changedAt = now, time.Now()
		}
		if len(issues) == 0 {
			records.ClearReflection()
			done, knownHigh = "", nil // what comes back is new, even if it is the same
			if due == nil || !due() {
				continue
			}
		}
		if time.Since(started) < time.Minute || time.Now().Before(retryAt) {
			continue
		}
		high := highSeverity(issues)
		urgent := slices.ContainsFunc(high, func(name string) bool { return !slices.Contains(knownHigh, name) })
		settled := time.Since(changedAt) >= debounce || time.Since(settlingSince) >= maxDebounce
		var trigger string
		switch {
		case passedAt.IsZero() || time.Since(passedAt) >= interval:
			trigger = "scheduled"
		case now != done && settled && urgent:
			trigger = "high_severity"
		default:
			continue
		}

		result, err := within(ctx, reflectLimit, func(ctx context.Context) (store.Reflection, error) {
			return reflect(ctx, store.ReflectionInput{Issues: issues, Patterns: records.Health().Patterns})
		})
		if err != nil {
			failures++
			delay := 10 * time.Minute
			if failures == 1 { // models are often only overloaded for a moment
				delay = time.Minute
			}
			retryAt = time.Now().Add(delay)
			records.SetReflectionFailure(err)
			log.Warn().Err(err).Str("trigger", trigger).Dur("retry_in", delay).Msg("failed, will retry")
			continue
		}
		chosen := records.SetReflection(issues, result)
		traceOpinions(ctx, issues, result.Opinions, records)
		for _, group := range chosen {
			flagged.Add(group)
		}
		done, passedAt, failures, knownHigh = now, time.Now(), 0, high
		log.Info().Str("trigger", trigger).Int("resources", len(issues)).Int("opinions", len(result.Opinions)).
			Int("investigate", len(chosen)).Int("patterns", len(result.Patterns)).Int("drop", len(result.Drop)).Msg("reflected")
	}
}

// traceOpinions adds what the reflection says about each resource to the trace of that
// resource, because the reflection itself has a trace of its own.
func traceOpinions(ctx context.Context, issues []store.Issue, opinions []store.Opinion, records *store.Store) {
	for _, o := range opinions {
		if o.ID < 0 || o.ID >= len(issues) || !issues[o.ID].Waiting {
			continue // the model made it up
		}
		i := issues[o.ID]
		for _, name := range i.Resources {
			res := store.Resource{Cluster: i.Cluster, Namespace: i.Namespace, Kind: i.Kind, Name: name}
			if first := records.Get(res).Trace; first.IsValid() {
				_, end := tracing.Start(trace.ContextWithRemoteSpanContext(ctx, first), tracing.Chain, "reflection", res.String(), "")
				end(fmt.Sprintf("investigate: %t. %s", o.Investigate, o.Reason), nil)
			}
		}
	}
}

// highSeverity returns the names of the issues of high severity.
func highSeverity(issues []store.Issue) []string {
	var names []string
	for _, i := range issues {
		if i.Open() && i.Severity == decision.High {
			names = append(names, i.Cluster+"/"+i.Namespace+"/"+i.Kind+"/"+i.Name)
		}
	}
	return names
}
