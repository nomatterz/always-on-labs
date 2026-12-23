package pipeline

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestCopyOfPodSharesFinding(t *testing.T) {
	expectInvestigation(t, false, 0, "api-7d9f8c5b4-x2kqz", "BackOff")
}

func TestOtherReasonIsInvestigated(t *testing.T) {
	expectInvestigation(t, true, 0, "api-7d9f8c5b4-x2kqz", "OOMKilling")
}

func TestOtherReleaseIsInvestigated(t *testing.T) {
	expectInvestigation(t, true, 0, "api-66d5c7f9b8-x2kqz", "BackOff")
}

func TestOldFindingIsNotShared(t *testing.T) {
	expectInvestigation(t, true, 2*time.Hour, "api-7d9f8c5b4-x2kqz", "BackOff")
}

func TestLatestCopyIsInvestigated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := store.New(time.Hour)
		var last store.Record
		for _, id := range []string{"bbbbb", "ccccc", "ddddd", "fffff"} {
			last = severe(s, "api-7d9f8c5b4-"+id, "BackOff")
			time.Sleep(time.Minute)
		}
		if got, _ := next(s, last.Resource.Group()); got.Name != last.Name {
			t.Errorf("got %s, want %s", got.Name, last.Name)
		}
	})
}

func TestEmptyFindingIsNotShared(t *testing.T) {
	s := store.New(time.Hour)
	s.SetFinding(severe(s, "api-7d9f8c5b4-bbbbb", "BackOff"), store.Finding{LimitReached: true, At: time.Now()})
	if _, ok := next(s, severe(s, "api-7d9f8c5b4-x2kqz", "BackOff").Resource.Group()); !ok {
		t.Error("the copy is not investigated")
	}
}

// expectInvestigation checks whether a pod needs its own investigation, some
// time after api-7d9f8c5b4-bbbbb got a finding for BackOff.
func expectInvestigation(t *testing.T, want bool, later time.Duration, name, reason string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := store.New(24 * time.Hour)
		s.SetFinding(severe(s, "api-7d9f8c5b4-bbbbb", "BackOff"), store.Finding{Text: "cause", At: time.Now()})
		time.Sleep(later)
		if _, got := next(s, severe(s, name, reason).Resource.Group()); got != want {
			t.Errorf("got %t, want %t", got, want)
		}
	})
}

// severe adds a pod with a problem of high severity.
func severe(s *store.Store, name, reason string) store.Record {
	res := store.Resource{Cluster: "a", Namespace: "default", Kind: "Pod", Name: name}
	r := s.Add(res, store.Warning{Reason: reason, Count: 1, LastSeen: time.Now()})
	s.SetVerdict(r, store.Verdict{Attention: true, Ongoing: true, Severity: "high"})
	return r
}

func TestDeletedPodIsNotInvestigated(t *testing.T) {
	expectWork(t, 0, missing, false)
}

func TestBrokenPodIsInvestigated(t *testing.T) {
	expectWork(t, 1, broken, false)
}

func TestDeletedPodIsInvestigatedOnRequest(t *testing.T) {
	expectWork(t, 1, missing, true)
}

// expectWork counts the investigations of a severe problem, if Kubernetes gives an answer about its pod.
func expectWork(t *testing.T, want int, answer string, requested bool) {
	t.Helper()
	code := http.StatusOK
	if answer == missing {
		code = http.StatusNotFound
	}
	s, queue := store.New(time.Hour), newQueue(time.Second)
	r := severe(s, "db-0", "BackOff")
	if requested {
		s.Request(r.Resource)
	}
	queue.Add(r.Resource.Group())
	queue.ShutDown() // after this one
	calls := 0
	Investigate(t.Context(), queue, s, map[string]kubernetes.Interface{"a": answering(t, code, answer)}, func(context.Context, store.Record) (store.Finding, error) {
		calls++
		return store.Finding{Text: "cause"}, nil
	}, zerolog.Nop())
	if calls != want {
		t.Errorf("got %d investigations, want %d", calls, want)
	}
}

func TestWorkThatIsCutOffByTheStopIsNotRetried(t *testing.T) {
	s, queue := store.New(time.Hour), newQueue(time.Second)
	group := severe(s, "db-0", "BackOff").Resource.Group()
	queue.Add(group)
	ctx, stop := context.WithCancel(t.Context())
	Investigate(ctx, queue, s, nil, func(ctx context.Context, _ store.Record) (store.Finding, error) {
		stop()
		return store.Finding{}, ctx.Err()
	}, zerolog.Nop())
	if queue.NumRequeues(group) != 0 {
		t.Error("a retry is planned")
	}
}
