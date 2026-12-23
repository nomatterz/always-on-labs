package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/propagation"

	"github.com/nomatterz/always-on-labs/lab-2/internal/pipeline"
	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
)

// Worker is the reasoner's side.
type Worker struct {
	WatcherURL, Token string
	Investigate       pipeline.InvestigateFunc
	Reflect           pipeline.ReflectFunc
	Usage             *usage.Counter
	Log               zerolog.Logger
}

// Run does the jobs of the watcher until ctx is done.
func (w Worker) Run(ctx context.Context) {
	log := w.Log.With().Str("component", "jobs").Logger()
	for ctx.Err() == nil {
		var j job
		found, err := w.call(ctx, http.MethodGet, nextPath, nil, &j)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn().Err(err).Msg("cannot get a job")
				pause(ctx)
			}
			continue
		}
		if !found {
			continue
		}
		start := time.Now()
		r := w.do(ctx, j)
		log.Info().Bool("investigation", j.Record != nil).Str("error", r.Error).Dur("took_ms", time.Since(start)).Msg("job done")
		for range 3 { // it was paid for
			if _, err = w.call(ctx, http.MethodPost, resultPath, r, nil); err == nil || ctx.Err() != nil {
				break
			}
			log.Warn().Err(err).Msg("cannot send the result")
			pause(ctx)
		}
	}
}

func (w Worker) do(ctx context.Context, j job) result {
	ctx, cancel := context.WithDeadline(propagation.TraceContext{}.Extract(ctx, j.Trace), j.Deadline)
	defer cancel()
	w.Usage.Set(j.Usage)
	var value any
	var err error
	if j.Record != nil {
		j.Record.Facts, j.Record.Earlier, j.Record.Dependencies = j.Facts, j.Earlier, j.Dependencies
		value, err = w.Investigate(ctx, *j.Record)
	} else {
		value, err = w.Reflect(ctx, j.Issues, j.Notes)
	}
	r := result{ID: j.ID, Usage: w.Usage.Today()}
	if err == nil {
		r.Value, err = json.Marshal(value)
	}
	if err != nil {
		r.Error = err.Error()
	}
	return r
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
