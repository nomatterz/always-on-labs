package store

import (
	"cmp"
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

// Reflection is what the reasoning model concludes from all warnings together.
type Reflection struct {
	Summary  string    `json:"health_summary"`
	Opinions []Opinion `json:"opinions"`
	Remember []Note    `json:"remember,omitempty"`
	Forget   []string  `json:"forget,omitempty" jsonschema:"keys of notes that no longer hold"`
}

// Opinion says what to do about a resource that was not investigated.
type Opinion struct {
	ID          int    `json:"id" jsonschema:"id of the resource in the input"`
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
	var chosen []Resource
	for _, o := range result.Opinions {
		if o.ID < 0 || o.ID >= len(issues) || !issues[o.ID].Waiting {
			continue // the model made it up
		}
		i := issues[o.ID]
		group := Resource{i.Cluster, i.Namespace, i.Kind, i.Name}.Group()
		investigate := o.Investigate && len(chosen) < s.MaxInvestigations
		for res, r := range s.records {
			if res.Group() != group || r.Verdict == nil || r.Verdict.Attention != i.Attention || !r.uninvestigated() {
				continue
			}
			r.Reflection = o.Reason
			if investigate {
				v := *r.Verdict // records already handed out must not change
				r.overruled = r.overruled || !v.Attention
				v.Attention, r.chosen = true, true
				r.Verdict = &v
			}
			s.records[res] = r
		}
		if investigate {
			chosen = append(chosen, group)
		}
	}
	return chosen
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
	for _, key := range slices.SortedFunc(maps.Keys(notes), cmp.Compare[string]) {
		list = append(list, Note{key, notes[key]})
	}
	return list
}

// SetReflectionFailure stores why the last reflection failed.
func (s *Store) SetReflectionFailure(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health.Failure = err.Error()
}
