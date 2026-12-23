package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/pipeline"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const (
	// All patterns are in one entry, as they can be about several clusters.
	patternsProject, patternsName = "all-clusters", "patterns"
	patternsTitle                 = "Patterns in past issues, found by the reflection loop"

	maxPast = 100 // past issues that a reflection sees, besides those to decide about
	maxDue  = 20  // to decide about in one reflection
	maxNew  = 20  // past issues that a reflection gets with their facts, besides those
)

func (e Entry) id() string { return e.Cluster + " " + e.Resource + " " + e.First.Format(timeFormat) }

// text stands in for the facts once they were dropped.
func (e Entry) text() string {
	text := fmt.Sprintf("%s %s: Kubernetes warned from %s until %s UTC (%s).", e.Cluster, e.Resource, e.First.Format(timeFormat), e.Last.Format(timeFormat), strings.Join(e.Reasons, ", "))
	if e.End != "" {
		text += " " + e.End + "."
	}
	return text
}

func patternsText(patterns []store.Pattern) string {
	var b strings.Builder
	b.WriteString(patternsTitle + ".\n")
	for _, p := range patterns {
		fmt.Fprintf(&b, "## %s\n%s\n", p.Key, p.Text)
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
			p.Text = line
		} else if id, ok := strings.CutPrefix(line, "- "); ok {
			p.Issues = append(p.Issues, id)
		}
	}
	return patterns
}

// load reads the lists of issues and the patterns, once. It passes the patterns on to records.
func (m *Memory) load(ctx context.Context, records *store.Store) error {
	for cluster := range m.clusters {
		if err := m.loadList(ctx, cluster); err != nil {
			return err
		}
	}
	m.mu.Lock()
	loaded := m.patterns != nil
	m.mu.Unlock()
	if loaded {
		return nil
	}
	text, err := m.read(ctx, patternsProject, patternsName)
	if err != nil {
		return err
	}
	m.setPatterns(parsePatterns(text), records)
	return nil
}

func (m *Memory) setPatterns(patterns []store.Pattern, records *store.Store) {
	m.mu.Lock()
	m.patterns = append([]store.Pattern{}, patterns...)
	m.mu.Unlock()
	records.SetPatterns(patterns)
}

// past returns the listed issues, the newest of each cluster first, and those of them whose
// facts are not protected any more, so that they become part of a pattern or are dropped.
func (m *Memory) past(current []store.Issue) (all, due []Entry) {
	all = m.Earlier(nil)
	for _, e := range m.Earlier(current) {
		if !e.NoFacts && time.Since(e.Last) > m.Protect {
			due = append(due, e)
		}
	}
	return all, due
}

// Due reports whether there are past issues that no reflection saw yet, or facts to decide about.
func (m *Memory) Due(records *store.Store) bool {
	all, due := m.past(records.Issues())
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(due) > 0 || len(all) > m.reviewed
}

// Reflect returns next, told about the past issues. It saves the patterns that next finds, and
// deletes the facts that are due and either part of a pattern or not worth keeping.
func (m *Memory) Reflect(next pipeline.ReflectFunc, records *store.Store) pipeline.ReflectFunc {
	return func(ctx context.Context, in store.ReflectionInput) (store.Reflection, error) {
		if err := m.load(ctx, records); err != nil {
			m.log.Warn().Err(err).Msg("cannot read the memory, reflecting without it")
			return next(ctx, in)
		}
		all, due := m.past(records.Issues())
		due = due[max(0, len(due)-maxDue):] // the oldest first, the others in the next pass
		m.mu.Lock()
		in.Patterns = slices.Clone(m.patterns)
		m.mu.Unlock()
		for n, e := range all {
			past := store.PastIssue{ID: e.id(), Last: e.Last.Format(timeFormat), Reasons: e.Reasons, End: e.End}
			past.Decide = slices.ContainsFunc(due, func(d Entry) bool { return d.id() == e.id() })
			if past.Decide || n < maxNew && !e.NoFacts {
				facts, err := m.read(ctx, e.Cluster, e.name())
				if err != nil {
					m.log.Warn().Err(err).Msg("cannot read the memory, reflecting without it")
					return next(ctx, store.ReflectionInput{Issues: in.Issues, Patterns: in.Patterns})
				}
				past.Facts = facts
				if facts == "" {
					past.Facts = e.text()
				}
			} else if n >= maxPast {
				continue
			}
			in.Past = append(in.Past, past)
		}
		result, err := next(ctx, in)
		if err != nil {
			return result, err
		}
		m.mu.Lock()
		m.reviewed = len(all)
		m.mu.Unlock()
		if err := m.organize(ctx, in.Patterns, all, due, result, records); err != nil {
			m.log.Warn().Err(err).Msg("cannot organize the memory, will retry") // the rest of the result still counts
		}
		return result, nil
	}
}

func (m *Memory) organize(ctx context.Context, old []store.Pattern, all, due []Entry, result store.Reflection, records *store.Store) error {
	known := map[string]bool{}
	for _, e := range all {
		known[e.id()] = true
	}
	patterns := updatePatterns(old, result, known)
	if text := patternsText(patterns); text != patternsText(old) {
		if err := m.save(ctx, patternsProject, patternsName, patternsTitle, text); err != nil {
			return err
		}
		m.setPatterns(patterns, records)
		m.log.Info().Int("patterns", len(patterns)).Msg("saved")
	}
	for _, e := range due {
		// An old pattern does not count, as it was made without a decision about these facts.
		covered := slices.ContainsFunc(result.Patterns, func(p store.Pattern) bool {
			return slices.Contains(p.Issues, e.id()) && slices.ContainsFunc(patterns, func(saved store.Pattern) bool { return saved.Text == oneLine(p.Text) })
		})
		if !covered && !slices.Contains(result.Drop, e.id()) {
			m.log.Warn().Str("issue", e.name()).Msg("the reflection did not decide about the facts, keeping them for the next")
			continue
		}
		if err := m.dropFacts(ctx, e); err != nil {
			return err
		}
		m.log.Info().Str("issue", e.name()).Bool("in_pattern", covered).Msg("dropped facts")
	}
	return nil
}

// updatePatterns returns old with the changes of a reflection. A pattern needs at least two
// known issues, as the model can make things up. It keeps the issues that it had.
func updatePatterns(old []store.Pattern, result store.Reflection, known map[string]bool) []store.Pattern {
	patterns := slices.DeleteFunc(slices.Clone(old), func(p store.Pattern) bool { return slices.Contains(result.Remove, p.Key) })
	for _, p := range result.Patterns {
		p.Key, p.Text = oneLine(p.Key), oneLine(p.Text)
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

// dropFacts deletes the entry of an issue. It stays on the list.
func (m *Memory) dropFacts(ctx context.Context, e Entry) error {
	if text, err := m.read(ctx, e.Cluster, e.name()); err != nil {
		return err
	} else if text != "" { // or an earlier try got only this far
		if err := m.call(ctx, "forget", map[string]any{"qn": m.address(e.Cluster, e.name())}, nil); err != nil {
			return err
		}
	}
	e.NoFacts = true
	return m.addToList(ctx, e)
}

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
