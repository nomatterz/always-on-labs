package store

import (
	"cmp"
	"slices"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
)

// openFor is how long an issue counts as open after a warning. Ongoing problems
// repeat theirs about every 5 minutes.
const openFor = 15 * time.Minute

// State says whether an issue is still going on.
type State string

const (
	Open  State = "open"
	Quiet State = "quiet"
)

// Issue is a resource with warnings, or all copies of a pod with the same verdict.
type Issue struct {
	Cluster    string            `json:"cluster"`
	Namespace  string            `json:"namespace"`
	Kind       string            `json:"kind"`
	Name       string            `json:"name" jsonschema:"ends in -* if it stands for the copies of a pod or the runs of a CronJob"`
	Severity   decision.Severity `json:"severity"`
	Because    string            `json:"because,omitempty" jsonschema:"why the severity is high"`
	State      State             `json:"state" jsonschema:"open, or quiet if there was no warning lately, which does not prove a fix"`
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

// ToReflect returns the open issues and everything that was not investigated,
// even if it went quiet or the decision model dismissed it.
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
			i = Issue{Cluster: r.Cluster, Namespace: r.Namespace, Kind: r.Kind, Name: r.Name, Severity: r.Verdict.Severity, Because: r.Verdict.Because, Attention: r.Verdict.Attention, Service: s.withService(r).Service}
		} else {
			i.Name = r.Group
		}
		if r.Verdict.Severity.Compare(i.Severity) > 0 {
			i.Severity, i.Because = r.Verdict.Severity, r.Verdict.Because
		}
		i.Resources = append(i.Resources, r.Name)
		i.Warnings += r.Count
		i.Waiting = i.Waiting || r.uninvestigated()
		for _, w := range r.Warnings {
			i.APIVersion = w.APIVersion
			if !slices.Contains(i.Reasons, w.Reason) {
				i.Reasons = append(i.Reasons, w.Reason)
				i.Notes = append(i.Notes, w.Note)
			}
			if i.FirstSeen.IsZero() || w.FirstSeen.Before(i.FirstSeen) {
				i.FirstSeen = w.FirstSeen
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
		i.State = Quiet
		if time.Since(i.LastSeen) < openFor {
			i.State = Open
		}
		list = append(list, i)
	}
	slices.SortFunc(list, func(a, b Issue) int {
		return cmp.Or(b.Severity.Compare(a.Severity),
			b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.Name, b.Name))
	})
	return list
}
