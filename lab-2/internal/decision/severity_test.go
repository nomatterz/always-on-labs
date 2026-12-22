package decision

import "testing"

var rules = Rules{CriticalNamespaces: []string{"kube-system"}, FailingPods: 5}

func TestCriticalOngoingProblemIsHigh(t *testing.T) {
	expect(t, "high", Problem{Kind: "Pod", Attention: true, Failing: true, Critical: true})
}

func TestCriticalProblemThatStoppedIsMedium(t *testing.T) {
	expect(t, "medium", Problem{Kind: "Pod", Attention: true, Critical: true})
}

func TestModelCannotLowerFixedRules(t *testing.T) {
	expect(t, "high", Problem{Kind: "Node", Attention: true, Failing: true, Critical: false})
}

func expect(t *testing.T, want Severity, p Problem) {
	t.Helper()
	if got, _ := rules.Rate(p); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
