package store

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	maxNewNotes = 3 // that one reflection can remember
	maxNotes    = 20
)

// Reflection is what the reasoning model concludes from all warnings together. It submits
// this as JSON, so the tags here and below are part of its prompt.
type Reflection struct {
	Summary  string    `json:"health_summary"`
	Opinions []Opinion `json:"opinions"`
	Remember []Note    `json:"remember,omitempty"`
	Forget   []string  `json:"forget,omitempty" jsonschema:"keys of notes that no longer hold"`
}

// Opinion says what to do about a resource that was not investigated.
type Opinion struct {
	ID          int    `json:"id" jsonschema:"id of the resource in the input"` // its index among the issues
	Reason      string `json:"reason" jsonschema:"one sentence"`
	Investigate bool   `json:"investigate"`
}

// Note is something worth knowing in later reflections.
type Note struct {
	Key  string `json:"key" jsonschema:"short and descriptive; an existing key replaces that note"`
	Text string `json:"text"`
}

// Health is the result of the last reflection.
type Health struct {
	Summary  string    `json:"summary" jsonschema:"empty if there is none yet"`
	At       time.Time `json:"written_at"`
	Outdated bool      `json:"outdated" jsonschema:"the warnings have changed since"`
	Failure  string    `json:"failure,omitempty" jsonschema:"why the last reflection failed"`
	Notes    []Note    `json:"notes" jsonschema:"what the agent remembers from earlier reflections"`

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
	h.Notes = slices.Clone(h.Notes)
	h.Outdated = h.Summary != "" && h.about != now
	return h
}

// SetReflection stores a reflection on issues. It returns the groups that it
// wants to have investigated.
func (s *Store) SetReflection(issues []Issue, result Reflection) []Resource {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health = Health{Summary: result.Summary, At: time.Now(), about: Fingerprint(issues), Notes: updateNotes(s.health.Notes, result)}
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

func updateNotes(old []Note, result Reflection) []Note {
	notes := map[string]string{}
	for _, n := range old {
		if !slices.Contains(result.Forget, n.Key) {
			notes[n.Key] = n.Text
		}
	}
	for _, n := range result.Remember[:min(maxNewNotes, len(result.Remember))] {
		if _, known := notes[n.Key]; n.Key != "" && (known || len(notes) < maxNotes) {
			notes[n.Key] = n.Text
		}
	}
	list := []Note{}
	for _, key := range slices.Sorted(maps.Keys(notes)) {
		list = append(list, Note{key, notes[key]})
	}
	return list
}

// ClearReflection forgets the last reflection but keeps the notes, for when there is
// nothing left that it could be about.
func (s *Store) ClearReflection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health = Health{Notes: s.health.Notes}
}

// SetReflectionFailure stores why the last reflection failed.
func (s *Store) SetReflectionFailure(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health.Failure = err.Error()
}
