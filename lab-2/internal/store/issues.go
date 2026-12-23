package store

import (
	"cmp"
	"slices"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
)

// openFor is how long an issue counts as open after a warning, unless it is resolved. Ongoing problems
// repeat theirs about every 5 minutes.
const openFor = 15 * time.Minute

// State says whether an issue is still going on.
type State string

const (
	Open     State = "open"
	Quiet    State = "quiet"
	Resolved State = "resolved"
)

// states are ordered: the last one of any copy is that of the issue.
var states = []State{Resolved, Quiet, Open}

// Issue is a resource with warnings, or all copies of a pod with the same verdict.
type Issue struct {
	Cluster    string            `json:"cluster"`
	Namespace  string            `json:"namespace"`
	Kind       string            `json:"kind"`
	Name       string            `json:"name" jsonschema:"ends in -* if it stands for the copies of a pod or the runs of a CronJob"`
	Severity   decision.Severity `json:"severity"`
	Because    string            `json:"because,omitempty" jsonschema:"why the severity is high"`
	State      State             `json:"state" jsonschema:"open; resolved if Kubernetes says that the resource is healthy again or gone; or quiet if it does not say and there was no warning lately, which does not prove a fix"`
	Resolved   time.Time         `json:"resolved,omitzero"`
	Resolution string            `json:"resolution,omitempty" jsonschema:"how it was resolved"`
	Resources  []string          `json:"resources" jsonschema:"names of the affected resources"`
	Warnings   int               `json:"warnings" jsonschema:"number of warning events"`
	Reasons    []string          `json:"reasons"`
	Notes      []string          `json:"notes" jsonschema:"the latest message for each reason"`
	FirstSeen  time.Time         `json:"first_seen"`
	LastSeen   time.Time         `json:"last_seen"`
	APIVersion string            `json:"-"`
	Finding    string            `json:"finding,omitempty" jsonschema:"result of the investigation, empty if there is none yet"`
	RootCause  bool              `json:"root_cause_found"`
	Attention  bool              `json:"needs_attention"`
	Waiting    bool              `json:"waiting" jsonschema:"has warnings that were not investigated"`

	Service *servicemap.Facts `json:"service,omitempty" jsonschema:"its place among the services, measured from real traffic"`
}

// Open reports whether the issue needs attention and is still going on.
func (i Issue) Open() bool { return i.Attention && i.State == Open }

// Issues returns the resources that need attention, the most severe and then the
// newest first.
func (s *Store) Issues() []Issue {
	return slices.DeleteFunc(s.groups(), func(i Issue) bool { return !i.Attention })
}

// ToReflect returns the open issues and everything that was not investigated, even if it
// is over, because it can come back, or if the decision model dismissed it.
func (s *Store) ToReflect() []Issue {
	return slices.DeleteFunc(s.groups(), func(i Issue) bool { return !i.Open() && !i.Waiting })
}

// groups returns an issue for each resource or group of copies with a verdict, the most
// severe and then the newest first.
func (s *Store) groups() []Issue {
	type key struct {
		Resource
		attention bool
	}
	groups := map[key]Issue{}
	for _, r := range s.List() {
		if r.Verdict == nil {
			continue
		}
		k := key{r.Resource.Group(), r.Verdict.Attention}
		i, ok := groups[k]
		if !ok {
			i = Issue{Cluster: r.Cluster, Namespace: r.Namespace, Kind: r.Kind, Name: r.Name, Severity: r.Verdict.Severity, Because: r.Verdict.Because, Attention: r.Verdict.Attention, State: Resolved, Service: s.withService(r).Service}
		} else {
			i.Name = r.Group
		}
		if r.Verdict.Severity.Compare(i.Severity) > 0 {
			i.Severity, i.Because = r.Verdict.Severity, r.Verdict.Because
		}
		if !ok || r.since.Before(i.FirstSeen) {
			i.FirstSeen = r.since
		}
		i.Resources = append(i.Resources, r.Name)
		i.Warnings += r.Count
		if state := r.state(); slices.Index(states, state) > slices.Index(states, i.State) {
			i.State = state
		}
		if r.Resolved.After(i.Resolved) {
			i.Resolved, i.Resolution = r.Resolved, r.Resolution
		}
		i.Waiting = i.Waiting || r.uninvestigated()
		for _, w := range r.Warnings {
			i.APIVersion = w.APIVersion
			if !slices.Contains(i.Reasons, w.Reason) {
				i.Reasons = append(i.Reasons, w.Reason)
				i.Notes = append(i.Notes, w.Note)
			}
			if w.LastSeen.After(i.LastSeen) {
				i.LastSeen = w.LastSeen
			}
		}
		if r.Finding != nil {
			i.Finding, i.RootCause = r.Finding.Text, r.Finding.RootCause
		}
		groups[k] = i
	}
	list := []Issue{}
	for _, i := range groups {
		if i.State != Resolved { // some copies can be
			i.Resolved, i.Resolution = time.Time{}, ""
		}
		list = append(list, i)
	}
	slices.SortFunc(list, func(a, b Issue) int {
		return cmp.Or(b.Severity.Compare(a.Severity),
			b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.Name, b.Name))
	})
	return list
}
