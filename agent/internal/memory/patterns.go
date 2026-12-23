package memory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

const (
	// All patterns are in one entry, as they can be about several clusters.
	patternsProject, patternsName = "all-clusters", "patterns"
	patternsTitle                 = "Patterns in past issues, found by the reflection loop"
	titled                        = "Title: "
)

func patternsText(patterns []store.Pattern) string {
	var b strings.Builder
	b.WriteString(patternsTitle + ".\n")
	for _, p := range patterns {
		fmt.Fprintf(&b, "## %s\n", p.Key)
		if p.Title != "" { // older ones have none
			b.WriteString(titled + p.Title + "\n")
		}
		b.WriteString(p.Text + "\n")
		for _, id := range p.Issues {
			b.WriteString("- " + id + "\n")
		}
	}
	return b.String()
}

func parsePatterns(text string) []store.Pattern {
	var patterns []store.Pattern
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if key, ok := strings.CutPrefix(line, "## "); ok {
			patterns = append(patterns, store.Pattern{Key: key})
		} else if len(patterns) == 0 {
			continue // the title
		} else if p := &patterns[len(patterns)-1]; p.Text == "" {
			if title, ok := strings.CutPrefix(line, titled); ok {
				p.Title = title
			} else {
				p.Text = line
			}
		} else if id, ok := strings.CutPrefix(line, "- "); ok {
			p.Issues = append(p.Issues, id)
		}
	}
	return patterns
}

func (m *Memory) setPatterns(patterns []store.Pattern, records *store.Store) {
	m.mu.Lock()
	m.patterns = append([]store.Pattern{}, patterns...)
	m.mu.Unlock()
	records.SetPatterns(patterns)
}

// updatePatterns returns old with the changes of a reflection. A pattern needs at least two
// known issues, as the model can make things up. It keeps the issues that it had.
func updatePatterns(old []store.Pattern, result store.Reflection, known map[string]bool) []store.Pattern {
	patterns := slices.DeleteFunc(slices.Clone(old), func(p store.Pattern) bool { return slices.Contains(result.Remove, p.Key) })
	for _, p := range result.Patterns {
		p.Key, p.Title, p.Text = oneLine(p.Key), oneLine(p.Title), oneLine(p.Text)
		n := slices.IndexFunc(patterns, func(o store.Pattern) bool { return o.Key == p.Key })
		p.Issues = slices.DeleteFunc(slices.Clone(p.Issues), func(id string) bool { return !known[id] })
		if n >= 0 {
			p.Issues = append(p.Issues, patterns[n].Issues...)
		}
		slices.Sort(p.Issues)
		p.Issues = slices.Compact(p.Issues)
		switch {
		case p.Key == "" || p.Text == "" || len(p.Issues) < 2:
		case n >= 0:
			patterns[n] = p
		default:
			patterns = append(patterns, p)
		}
	}
	return patterns
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// patternsOf returns the patterns with an issue of a resource.
func (m *Memory) patternsOf(cluster, resource string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found []string
	for _, p := range m.patterns {
		if slices.ContainsFunc(p.Issues, func(id string) bool { return strings.HasPrefix(id, cluster+" "+resource+" ") }) {
			found = append(found, fmt.Sprintf("Pattern in %d issues: %s", len(p.Issues), p.Text))
		}
	}
	return found
}
