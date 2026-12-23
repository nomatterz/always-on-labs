// Package watcher records the Warning events of a cluster.
package watcher

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	"github.com/rs/zerolog"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	informers "k8s.io/client-go/informers/events/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

// AddFunc records a warning about a resource and returns the updated record.
type AddFunc func(store.Resource, store.Warning) store.Record

// Run watches one cluster until ctx is done, retrying while it is unreachable.
// It passes new warnings to add and calls onSynced once the existing events are recorded.
func Run(ctx context.Context, cluster string, client kubernetes.Interface, add AddFunc, onSynced func(), log zerolog.Logger) error {
	log = log.With().Str("component", "watcher").Str("cluster", cluster).Logger()
	ctx = klog.NewContext(ctx, logr.FromSlogHandler(zerolog.NewSlogHandler(log)))

	informer := informers.NewFilteredEventInformer(client, metav1.NamespaceAll, 0, cache.Indexers{},
		func(o *metav1.ListOptions) { o.FieldSelector = "type=Warning" })

	record := func(old, event *eventsv1.Event) {
		count := newOccurrences(old, event)
		if count == 0 {
			return
		}
		r := add(store.Resource{
			Cluster:   cluster,
			Namespace: event.Regarding.Namespace,
			Kind:      event.Regarding.Kind,
			Name:      event.Regarding.Name,
		}, store.Warning{
			Reason:     event.Reason,
			Note:       event.Note,
			Count:      count,
			FirstSeen:  firstSeen(old, event),
			LastSeen:   lastSeen(event),
			APIVersion: event.Regarding.APIVersion,
		})
		log.Info().Str("event", event.Name).Str("namespace", r.Namespace).Str("kind", r.Kind).Str("name", r.Name).
			Str("reason", event.Reason).Int("count", r.Count).Time("last_seen", lastSeen(event)).Msg("warning recorded")
	}
	handler, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { record(nil, obj.(*eventsv1.Event)) },
		UpdateFunc: func(old, obj any) { record(old.(*eventsv1.Event), obj.(*eventsv1.Event)) },
	})
	if err != nil {
		return err
	}

	// Not waited for: client-go can sleep up to a minute before it notices ctx is done.
	go informer.RunWithContext(ctx)
	if cache.WaitForCacheSync(ctx.Done(), handler.HasSynced) {
		log.Info().Msg("cluster synced")
		onSynced()
	}
	<-ctx.Done()
	return nil
}

// newOccurrences returns how often event happened since old, so that events
// redelivered after a reconnect are not counted twice.
func newOccurrences(old, event *eventsv1.Event) int {
	if old == nil || old.UID != event.UID {
		return occurrences(event)
	}
	return max(0, occurrences(event)-occurrences(old))
}

// occurrences also reads the deprecated count, which the kubelet still uses.
func occurrences(e *eventsv1.Event) int {
	if e.Series != nil {
		return int(e.Series.Count)
	}
	return max(1, int(e.DeprecatedCount))
}

// firstSeen returns when the occurrences since old started.
func firstSeen(old, e *eventsv1.Event) time.Time {
	switch {
	case old != nil && old.UID == e.UID:
		return lastSeen(old)
	case !e.DeprecatedFirstTimestamp.IsZero():
		return e.DeprecatedFirstTimestamp.Time
	case !e.EventTime.IsZero():
		return e.EventTime.Time
	default:
		return lastSeen(e)
	}
}

func lastSeen(e *eventsv1.Event) time.Time {
	switch {
	case e.Series != nil:
		return e.Series.LastObservedTime.Time
	case !e.DeprecatedLastTimestamp.IsZero():
		return e.DeprecatedLastTimestamp.Time
	default:
		return e.EventTime.Time
	}
}
