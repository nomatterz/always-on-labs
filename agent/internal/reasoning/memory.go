package reasoning

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"google.golang.org/adk/v2/tool"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

// memoryChanges is what the reflection loop does to the memory. Its tools check each change at
// once, so that the model can correct it. The changes are made together when the pass is over,
// so a pass that fails changes nothing.
type memoryChanges struct {
	past []store.PastIssue
	old  []store.Pattern

	mu       sync.Mutex // the model can call tools in parallel
	patterns []store.Pattern
	remove   []string
	drop     []string
}

func (m *memoryChanges) tools() ([]tool.Tool, error) {
	save, err := submitTool("save_pattern", "Saves a new pattern, or changes the one with the same key. Issues that an existing pattern has stay in it. The facts of issues with decide_now that you name are deleted afterwards.", m.savePattern)
	if err != nil {
		return nil, err
	}
	remove, err := submitTool("remove_pattern", "Deletes a pattern.", m.removePattern)
	if err != nil {
		return nil, err
	}
	drop, err := submitTool("drop_facts", "Deletes the facts of past issues for good. A line about each issue stays.", m.dropFacts)
	return []tool.Tool{save, remove, drop}, err
}

func (m *memoryChanges) savePattern(p store.Pattern) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(p.Key) == "" || strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Text) == "" {
		return "key, title and text must not be empty"
	}
	for _, id := range p.Issues {
		if m.find(id) == nil {
			return fmt.Sprintf("there is no past issue %q, copy the ids from the input", id)
		}
	}
	all := slices.Clone(p.Issues)
	if n := slices.IndexFunc(m.old, func(o store.Pattern) bool { return o.Key == p.Key }); n >= 0 {
		all = append(all, m.old[n].Issues...)
	}
	slices.Sort(all)
	if len(slices.Compact(all)) < 2 {
		return "a pattern needs at least two past issues"
	}
	m.patterns = slices.DeleteFunc(m.patterns, func(o store.Pattern) bool { return o.Key == p.Key })
	m.patterns = append(m.patterns, p)
	return ""
}

func (m *memoryChanges) removePattern(p struct {
	Key string `json:"key"`
}) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.ContainsFunc(m.old, func(o store.Pattern) bool { return o.Key == p.Key }) {
		return fmt.Sprintf("there is no pattern %q", p.Key)
	}
	m.remove = append(m.remove, p.Key)
	return ""
}

func (m *memoryChanges) dropFacts(d struct {
	Issues []string `json:"issues" jsonschema:"ids of past issues"`
}) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range d.Issues {
		if issue := m.find(id); issue == nil {
			return fmt.Sprintf("there is no past issue %q, copy the ids from the input", id)
		} else if !issue.Decide {
			return fmt.Sprintf("nothing was dropped: %q has no decide_now, so its facts are protected or already gone", id)
		}
	}
	m.drop = append(m.drop, d.Issues...)
	return ""
}

func (m *memoryChanges) find(id string) *store.PastIssue {
	if n := slices.IndexFunc(m.past, func(i store.PastIssue) bool { return i.ID == id }); n >= 0 {
		return &m.past[n]
	}
	return nil
}

// undecided returns the past issues to decide about that are neither in a new or changed pattern nor dropped.
func (m *memoryChanges) undecided() (ids []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range m.past {
		if i.Decide && !slices.Contains(m.drop, i.ID) && !slices.ContainsFunc(m.patterns, func(p store.Pattern) bool { return slices.Contains(p.Issues, i.ID) }) {
			ids = append(ids, i.ID)
		}
	}
	return ids
}
