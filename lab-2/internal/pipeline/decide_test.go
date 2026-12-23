package pipeline

import (
	"fmt"
	"testing"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

func TestNewRecordNeedsVerdict(t *testing.T) {
	expectNeedsVerdict(t, true, store.New(time.Hour).Add(pod, backOff(1)))
}

func TestFewRepeatsNeedNoNewVerdict(t *testing.T) {
	expectNeedsVerdict(t, false, decided(10).Add(pod, backOff(9)))
}

func TestDoubledCountNeedsNewVerdict(t *testing.T) {
	expectNeedsVerdict(t, true, decided(10).Add(pod, backOff(10)))
}

func TestNewReasonNeedsNewVerdict(t *testing.T) {
	expectNeedsVerdict(t, true, decided(10).Add(pod, store.Warning{Reason: "OOMKilling", Count: 1, LastSeen: time.Now()}))
}

func backOff(count int) store.Warning {
	return store.Warning{Reason: "BackOff", Count: count, LastSeen: time.Now()}
}

// decided returns a store with a verdict on count BackOff warnings.
func decided(count int) *store.Store {
	s := store.New(time.Hour)
	s.SetVerdict(s.Add(pod, backOff(count)), store.Verdict{})
	return s
}

func expectNeedsVerdict(t *testing.T, want bool, r store.Record) {
	t.Helper()
	if got := needsVerdict(r); got != want {
		t.Errorf("got %t, want %t", got, want)
	}
}

func TestOngoingNodeProblemIsHigh(t *testing.T) {
	expectSeverity(t, "high", "Node", "", 1, store.Verdict{Attention: true, Ongoing: true})
}

func TestProblemInCriticalNamespaceIsHigh(t *testing.T) {
	expectSeverity(t, "high", "Pod", "kube-system", 1, store.Verdict{Attention: true, Ongoing: true})
}

func TestManyFailingPodsAreHigh(t *testing.T) { // also the first one, which was medium before
	expectSeverity(t, "high", "Pod", "shop", 5, store.Verdict{Attention: true, Ongoing: true})
}

func TestFewFailingPodsAreMedium(t *testing.T) {
	expectSeverity(t, "medium", "Pod", "shop", 4, store.Verdict{Attention: true, Ongoing: true})
}

func TestManyPodsThatRecoveredAreMedium(t *testing.T) {
	expectSeverity(t, "medium", "Pod", "shop", 5, store.Verdict{Attention: true, Harm: true})
}

func TestDismissedRecordIsLow(t *testing.T) {
	expectSeverity(t, "low", "Pod", "kube-system", 1, store.Verdict{Ongoing: true})
}

func TestCriticalProblemStaysHighWhileItLasts(t *testing.T) {
	s := store.New(time.Hour)
	r := s.Add(pod, backOff(1))
	rate(s, decision.Rules{FailingPods: 5}, r, &store.Verdict{Attention: true, Ongoing: true, Critical: true})
	rate(s, decision.Rules{FailingPods: 5}, r, &store.Verdict{Attention: true, Ongoing: true})
	if got := s.Get(pod).Verdict.Severity; got != "high" {
		t.Errorf("got %s, want high", got)
	}
}

// expectSeverity checks the severity of the first of n resources that got the
// same verdict.
func expectSeverity(t *testing.T, want decision.Severity, kind, namespace string, n int, v store.Verdict) {
	t.Helper()
	s := store.New(time.Hour)
	rules := decision.Rules{CriticalNamespaces: []string{"kube-system"}, FailingPods: 5}
	res := store.Resource{Kind: kind, Namespace: namespace}
	for i := range n {
		res.Name = fmt.Sprint("web-", i)
		own := v
		rate(s, rules, s.Add(res, backOff(1)), &own)
	}
	res.Name = "web-0"
	if got := s.Get(res).Verdict.Severity; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
