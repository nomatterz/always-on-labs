// Package pipeline decides what happens when: it has new warnings judged by the decision
// model and rated by the rules, serious problems investigated, the end of problems noticed,
// and the reflection loop run on schedule. Each of these has a file of its own.
package pipeline

import (
	"context"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/client-go/util/workqueue"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

// Queue holds resources whose record needs work.
type Queue = workqueue.TypedRateLimitingInterface[store.Resource]

// newQueue returns a queue that retries failed work after minDelay to 5min.
func newQueue(minDelay time.Duration) Queue {
	return workqueue.NewTypedRateLimitingQueue(
		workqueue.NewTypedItemExponentialFailureRateLimiter[store.Resource](minDelay, 5*time.Minute))
}

// run calls work for each queued resource, one at a time, and retries failures.
func run(ctx context.Context, queue Queue, component string, log zerolog.Logger, work func(context.Context, store.Resource, zerolog.Logger) error) {
	defer context.AfterFunc(ctx, queue.ShutDown)()
	for {
		res, shutdown := queue.Get()
		if shutdown || ctx.Err() != nil {
			return
		}
		log := log.With().Str("component", component).Str("cluster", res.Cluster).
			Str("namespace", res.Namespace).Str("kind", res.Kind).Str("name", res.Name).Logger()
		err := work(ctx, res, log)
		if ctx.Err() != nil {
			return // it did not fail, the agent stops
		}
		if err != nil {
			log.Warn().Err(err).Msg("failed, will retry")
			queue.AddRateLimited(res)
		} else {
			queue.Forget(res)
		}
		queue.Done(res)
	}
}

// within returns the result of work, or an error after limit even if work ignores
// its ctx, because one stuck library call must not stop the agent for good.
//
// shortcut: work that never ends keeps its goroutine, restart the agent if they pile up.
func within[T any](ctx context.Context, limit time.Duration, work func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := work(ctx)
		done <- result{value, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}
