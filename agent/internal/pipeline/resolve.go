package pipeline

import (
	"context"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"

	"github.com/nomatterz/always-on-labs/agent/internal/lookup"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

// calm is how long a healthy object must be without warnings, because one that keeps
// crashing looks healthy for a moment after each start.
const calm = 2 * time.Minute

// Resolve asks Kubernetes every minute about the objects of the unresolved issues in a
// cluster, until ctx is done, because no event tells that a problem is over.
func Resolve(ctx context.Context, cluster string, client kubernetes.Interface, records *store.Store, log zerolog.Logger) {
	log = log.With().Str("component", "resolve").Str("cluster", cluster).Logger()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// shortcut: one after the other, so about 250 objects a minute; look up several at once if clusters have more.
			resolve(ctx, cluster, client, records, log)
		}
	}
}

// resolve does one pass.
func resolve(ctx context.Context, cluster string, client kubernetes.Interface, records *store.Store, log zerolog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	for _, r := range records.Unresolved(cluster) {
		check(ctx, client, records, r, log)
	}
}

// check stores what Kubernetes says now about the object of r. It reports whether the problem is over.
func check(ctx context.Context, client kubernetes.Interface, records *store.Store, r store.Record, log zerolog.Logger) (over bool) {
	asked := time.Now()
	state, err := lookup.StateOf(ctx, client, r.Warnings[0].APIVersion, r.Kind, r.Namespace, r.Name)
	if err != nil { // the issue goes quiet, as if there was no lookup
		log.Debug().Err(err).Str("resource", r.String()).Msg("cannot look up")
		return false
	}
	var why string
	switch {
	case state == lookup.Broken:
		records.SetBroken(r.Resource)
		return false
	case state == lookup.Gone:
		why = r.Kind + " " + r.Name + " no longer exists"
	case state == lookup.Healthy && asked.Sub(r.LastSeen()) >= calm:
		why = r.Kind + " " + r.Name + " is healthy again"
	default:
		return false
	}
	over = records.SetResolved(r.Resource, asked, why)
	if over {
		log.Info().Str("resource", r.String()).Str("why", why).Msg("resolved")
	}
	return over
}
