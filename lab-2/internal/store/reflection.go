package store

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Reflection is what the reasoning model concludes from all warnings and past issues together.
type Reflection struct {
	Headline  string // what matters most now
	Resources []int  // that the headline is about, as indexes among the issues
	FirstStep string // for the engineer, empty if there is nothing to do
	Opinions  []Opinion
	Patterns  []Pattern // new and changed ones
	Remove    []string  // keys of patterns
	Drop      []string  // ids of past issues whose facts are not worth keeping
}

// Opinion says what to do about a resource that was not investigated. The model submits it as
// JSON, so the tags are part of its prompt.
type Opinion struct {
	ID          int    `json:"id" jsonschema:"id of the resource in the input"` // its index among the issues
	Reason      string `json:"reason" jsonschema:"one sentence"`
	Investigate bool   `json:"investigate"`
}

// Health is the result of the last reflection.
type Health struct {
	Headline  string     `json:"headline" jsonschema:"what matters most now, empty if there was no reflection yet"`
	Resources []Resource `json:"resources" jsonschema:"what the headline is about, the most important first"`
	FirstStep string     `json:"first_step" jsonschema:"what to do first"`
	At        time.Time  `json:"written_at"`
	Outdated  bool       `json:"outdated" jsonschema:"the warnings have changed since"`
	Failure   string     `json:"failure,omitempty" jsonschema:"why the last reflection failed"`
	Patterns  []Pattern  `json:"patterns" jsonschema:"what past issues have in common"`

	about string // Fingerprint of what it is about
}

// Fingerprint changes when there is something new to think about, but not when
// known warnings repeat.
func Fingerprint(issues []Issue) string {
	var lines []string
	for _, i := range issues {
		lines = append(lines, fmt.Sprint(i.Cluster, "/", i.Namespace, "/", i.Kind, "/", i.Name, i.Severity, i.Reasons, i.Attention, i.Waiting))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// Health returns the result of the last reflection, and whether it is outdated.
func (s *Store) Health() Health {
	now := Fingerprint(s.ToReflect())
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.health
	h.Patterns = slices.Clone(h.Patterns)
	h.Outdated = h.Headline != "" && h.about != now
	return h
}

// SetReflection stores a reflection on issues. It returns the groups that it
// wants to have investigated.
func (s *Store) SetReflection(issues []Issue, result Reflection) []Resource {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health = Health{Headline: result.Headline, FirstStep: result.FirstStep, At: time.Now(), about: Fingerprint(issues), Patterns: s.health.Patterns}
	for _, n := range result.Resources {
		if n >= 0 && n < len(issues) { // or the model made it up
			i := issues[n]
			if group := (Resource{i.Cluster, i.Namespace, i.Kind, i.Name}).Group(); !slices.Contains(s.health.Resources, group) {
				s.health.Resources = append(s.health.Resources, group)
			}
		}
	}
	s.passes = append(s.recentPasses(), time.Now())
	var chosen []Resource
	for _, o := range result.Opinions {
		if o.ID < 0 || o.ID >= len(issues) || !issues[o.ID].Waiting {
			continue // the model made it up
		}
		i := issues[o.ID]
		group := Resource{i.Cluster, i.Namespace, i.Kind, i.Name}.Group()
		known := slices.Contains(chosen, group) // the model can repeat itself
		investigate := o.Investigate && (known || len(chosen) < s.MaxInvestigations)
		for res, r := range s.records {
			if res.Group() != group || r.Verdict == nil || r.Verdict.Attention != i.Attention || !r.uninvestigated() {
				continue
			}
			r.Reflection = o.Reason
			if investigate {
				v := *r.Verdict // records already handed out must not change
				r.Overruled = r.Overruled || !v.Attention
				v.Attention, r.chosen, r.Chosen = true, true, true
				r.Verdict = &v
			}
			s.records[res] = r
		}
		if investigate && !known {
			chosen = append(chosen, group)
		}
	}
	return chosen
}

// Reflections says when the reflection loop ran.
type Reflections struct {
	Runs       int       // within the history
	Last, Next time.Time // zero if there was none, or if there is nothing to reflect on
}

// Reflections returns when the reflection loop ran.
func (s *Store) Reflections() Reflections {
	waiting := len(s.ToReflect()) > 0
	s.mu.Lock()
	defer s.mu.Unlock()
	passes := s.recentPasses()
	r := Reflections{Runs: len(passes)}
	if len(passes) > 0 {
		r.Last = passes[len(passes)-1]
		if waiting {
			r.Next = r.Last.Add(s.ReflectionInterval)
		}
	}
	return r
}

// recentPasses returns the passes within the history. s.mu must be held.
func (s *Store) recentPasses() []time.Time {
	return slices.DeleteFunc(slices.Clone(s.passes), func(t time.Time) bool { return time.Since(t) > s.History })
}

// ClearReflection forgets the last reflection but keeps the patterns, for when there is
// nothing left that it could be about.
func (s *Store) ClearReflection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health = Health{Patterns: s.health.Patterns}
}

// SetReflectionFailure stores why the last reflection failed.
func (s *Store) SetReflectionFailure(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health.Failure = err.Error()
}
