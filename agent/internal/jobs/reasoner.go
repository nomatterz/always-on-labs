package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/propagation"

	"github.com/nomatterz/always-on-labs/agent/internal/pipeline"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

// Worker is the reasoner's side.
type Worker struct {
	WatcherURL, Token string
	Lane              string // where its jobs are
	Investigate       pipeline.InvestigateFunc
	Reflect           pipeline.ReflectFunc
	Answer            func(ctx context.Context, clusters []string, rec *store.Record, messages []string, progress func(text, toolCall string)) (store.Finding, error)
	Usage             *usage.Counter
	Log               zerolog.Logger
}

// errGone is returned if the watcher does not wait for a job any more.
var errGone = errors.New("the watcher does not wait for this job any more")

// Run does the jobs of the watcher until ctx is done.
func (w Worker) Run(ctx context.Context) {
	w.Log = w.Log.With().Str("component", "jobs").Logger()
	for ctx.Err() == nil {
		var j job
		found, err := w.call(ctx, http.MethodGet, nextPath+w.Lane, nil, &j)
		if err != nil {
			if ctx.Err() == nil {
				w.Log.Warn().Err(err).Msg("cannot get a job")
				pause(ctx)
			}
			continue
		}
		if !found {
			continue
		}
		start := time.Now()
		w.Usage.Set(j.Usage)
		before := w.Usage.Today()
		r := w.do(ctx, j)
		r.Before, r.After = before, w.Usage.Today()
		w.Log.Info().Str("error", r.Error).Dur("took_ms", time.Since(start)).Msg("job done")
		for range 3 { // it was paid for
			if _, err = w.call(ctx, http.MethodPost, resultPath+w.Lane, r, nil); err == nil || errors.Is(err, errGone) || ctx.Err() != nil {
				break
			}
			w.Log.Warn().Err(err).Msg("cannot send the result")
			pause(ctx)
		}
	}
}

func (w Worker) do(ctx context.Context, j job) result {
	ctx, cancel := context.WithDeadline(propagation.TraceContext{}.Extract(ctx, j.Trace), j.Deadline)
	defer cancel()
	var rec *store.Record
	if j.Record != nil {
		r := j.Record.Record()
		rec = &r
	}
	if len(j.Chat) == 0 { // a chat notices it with its progress
		go w.watch(ctx, cancel, j)
	}
	var value any
	var err error
	switch {
	case len(j.Chat) > 0:
		value, err = w.Answer(ctx, j.Clusters, rec, j.Chat, func(text, toolCall string) {
			if _, err := w.call(ctx, http.MethodPost, progressPath+w.Lane, progress{ID: j.ID, Text: text, ToolCall: toolCall}, nil); errors.Is(err, errGone) {
				cancel() // the user left
			}
		})
	case rec != nil:
		value, err = w.Investigate(ctx, *rec)
	case j.Reflect != nil:
		value, err = w.Reflect(ctx, *j.Reflect)
	default:
		err = errors.New("unknown kind of job")
	}
	r := result{ID: j.ID}
	if err == nil {
		r.Value, err = json.Marshal(value)
	}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

// watch calls cancel once the watcher does not wait for j any more. It can have restarted while
// this sandbox was suspended in the middle of j.
func (w Worker) watch(ctx context.Context, cancel context.CancelFunc, j job) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := w.call(ctx, http.MethodPost, progressPath+w.Lane, progress{ID: j.ID}, nil); errors.Is(err, errGone) {
				cancel()
				return
			}
		}
	}
}

// call reports whether the watcher sent something back into out.
func (w Worker) call(ctx context.Context, method, path string, in, out any) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*pollTime)
	defer cancel()
	var body bytes.Buffer
	if in != nil { // with an unread body, the watcher would not notice that the reasoner is gone
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return false, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(w.WatcherURL, "/")+path, &body)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+w.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusGone {
		return false, errGone
	}
	if resp.StatusCode >= 300 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return false, fmt.Errorf("the watcher answered %s: %s", resp.Status, bytes.TrimSpace(text))
	}
	if resp.StatusCode == http.StatusNoContent || out == nil {
		return false, nil
	}
	return true, json.NewDecoder(resp.Body).Decode(out)
}

func pause(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}
}
