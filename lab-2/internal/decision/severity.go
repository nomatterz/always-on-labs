package decision

import (
	"cmp"
	"fmt"
	"slices"
)

// Severity says how urgent a problem is.
type Severity string

const (
	Low    Severity = "low"
	Medium Severity = "medium"
	High   Severity = "high"
)

// Compare returns a negative number if s is less severe than other, and a
// positive one if it is more severe.
func (s Severity) Compare(other Severity) int {
	levels := []Severity{Low, Medium, High}
	return cmp.Compare(slices.Index(levels, s), slices.Index(levels, other))
}

// Rules are the fixed criteria for a high severity.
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
func (r Rules) Rate(p Problem) (severity Severity, because string) {
	switch {
	case !p.Attention:
		return Low, ""
	case !p.Failing:
		return Medium, ""
	case p.Kind == "Node":
		return High, "it is a node"
	case slices.Contains(r.CriticalNamespaces, p.Namespace):
		return High, "the namespace is critical"
	case p.Kind == "Pod" && p.FailingPods >= r.FailingPods:
		return High, fmt.Sprintf("%d pods are failing in the namespace", p.FailingPods)
	case p.Critical:
		return High, "the decision model expects that it affects users or other services"
	}
	return Medium, ""
}
