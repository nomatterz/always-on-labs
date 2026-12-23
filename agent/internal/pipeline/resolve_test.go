package pipeline

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

const (
	missing = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`
	ready   = `{"status":{"conditions":[{"type":"Ready","status":"True"}]}}`
	broken  = `{"status":{"conditions":[{"type":"Ready","status":"False"}]}}`
)

func TestIssueOfMissingPodIsResolvedAtOnce(t *testing.T) {
	expectResolved(t, store.Resolved, time.Second, http.StatusNotFound, missing)
}

func TestIssueOfHealthyPodIsResolved(t *testing.T) {
	expectResolved(t, store.Resolved, 3*time.Minute, http.StatusOK, ready)
}

func TestIssueOfPodThatJustRecoveredStaysOpen(t *testing.T) {
	expectResolved(t, store.Open, time.Minute, http.StatusOK, ready)
}

func TestIssueOfBrokenPodStaysOpenWithoutWarnings(t *testing.T) {
	expectResolved(t, store.Open, 30*time.Minute, http.StatusOK, broken)
}

func TestIssueGoesQuietIfTheLookupFails(t *testing.T) {
	expectResolved(t, store.Quiet, 30*time.Minute, http.StatusForbidden, `{}`)
}

// expectResolved expects the state of an issue after a pass, if its last warning is of
// some age and Kubernetes gives an answer about its pod.
func expectResolved(t *testing.T, want store.State, age time.Duration, code int, answer string) {
	t.Helper()
	client := answering(t, code, answer)
	records, seen := store.New(time.Hour), time.Now().Add(-age)
	r := records.Add(store.Resource{Cluster: "a", Namespace: "shop", Kind: "Pod", Name: "ad"}, store.Warning{Reason: "Failed", Count: 1, FirstSeen: seen, LastSeen: seen, APIVersion: "v1"})
	records.SetVerdict(r, store.Verdict{Attention: true, Ongoing: true})

	resolve(t.Context(), "a", client, records, zerolog.Nop())
	if got := records.Issues()[0].State; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// answering returns a client of a cluster that gives the same answer to all requests.
func answering(t *testing.T, code int, answer string) kubernetes.Interface {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	return kubernetes.NewForConfigOrDie(&rest.Config{Host: server.URL})
}
