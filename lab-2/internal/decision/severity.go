package decision

import (
	"fmt"
	"slices"
)

// Levels are all severities, the lowest first.
var Levels = []string{"low", "medium", "high"}

// Rules can be set by flags.
type Rules struct {
	CriticalNamespaces []string // problems here are of high severity
	FailingPods        int      // as many in one namespace are of high severity
}

// Problem is what the rules look at.
type Problem struct {
	Kind, Namespace string
	Attention       bool
	Failing         bool // needs attention and is still going on
	Critical        bool // the decision model says so
	FailingPods     int  // in the same namespace
}

// Rate returns the severity of p, and why if it is high.
func (r Rules) Rate(p Problem) (severity, because string) {
	switch {
	case !p.Attention:
		return "low", ""
	case !p.Failing:
		return "medium", ""
	case p.Kind == "Node":
		return "high", "it is a node"
	case slices.Contains(r.CriticalNamespaces, p.Namespace):
		return "high", "the namespace is critical"
	case p.Kind == "Pod" && p.FailingPods >= r.FailingPods:
		return "high", fmt.Sprintf("%d pods are failing in the namespace", p.FailingPods)
	case p.Critical:
		return "high", "the decision model expects that it affects users or other services"
	}
	return "medium", ""
}
