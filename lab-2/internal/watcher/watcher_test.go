package watcher

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestCountsRepeatsFromBeforeStart(t *testing.T) {
	expectCount(t, 7, event("a", 7))
}

func TestCountsEventSeries(t *testing.T) {
	e := event("a", 0)
	e.Series = &eventsv1.EventSeries{Count: 4}
	expectCount(t, 4, e)
}

func TestCountsEventWithoutCountOnce(t *testing.T) {
	expectCount(t, 1, event("a", 0))
}

func TestAddsOnlyNewRepeats(t *testing.T) {
	expectCount(t, 9, event("a", 7), event("a", 9))
}

func TestIgnoresRedeliveredEvent(t *testing.T) {
	expectCount(t, 7, event("a", 7), event("a", 7))
}

func TestCountsRecreatedEventInFull(t *testing.T) {
	expectCount(t, 9, event("a", 7), event("b", 2))
}

func TestStopsAtOnceWhileClusterIsUnreachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, err := kubernetes.NewForConfig(&rest.Config{Host: "http://unreachable", Transport: refuse{}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() {
			Run(ctx, "a", client, store.New(time.Hour).Add, func() {}, zerolog.Nop())
			close(stopped)
		}()
		time.Sleep(time.Minute) // let the retry delay grow
		cancel()
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Error("still running after cancel")
		}
		time.Sleep(time.Minute) // synctest needs client-go's leftover sleep to end
	})
}

// refuse is a transport to a cluster that is down.
type refuse struct{}

func (refuse) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, syscall.ECONNREFUSED
}

func event(uid types.UID, count int32) *eventsv1.Event {
	return &eventsv1.Event{
		ObjectMeta:              metav1.ObjectMeta{Namespace: "default", Name: "web.1", UID: uid},
		DeprecatedCount:         count,
		DeprecatedLastTimestamp: metav1.Now(),
	}
}

// expectCount watches a fake cluster holding existing, applies updates to that
// event and checks the last count the watcher reports.
func expectCount(t *testing.T, want int, existing *eventsv1.Event, updates ...*eventsv1.Event) {
	t.Helper()
	var out bytes.Buffer
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		client := fake.NewClientset(existing)
		log := zerolog.New(zerolog.SyncWriter(&out)).Level(zerolog.InfoLevel)
		go Run(ctx, "a", client, store.New(time.Hour).Add, func() {}, log)
		synctest.Wait()
		for _, e := range updates {
			if _, err := client.EventsV1().Events("default").Update(ctx, e, metav1.UpdateOptions{}); err != nil {
				t.Error(err)
			}
			synctest.Wait()
		}
		cancel()
		synctest.Wait()
	})

	got := 0
	for line := range bytes.Lines(out.Bytes()) {
		var entry struct{ Count int }
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatal(err)
		}
		if entry.Count > 0 {
			got = entry.Count
		}
	}
	if got != want {
		t.Errorf("got count %d, want %d; log:\n%s", got, want, out.String())
	}
}
