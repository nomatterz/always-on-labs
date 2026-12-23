package memory

import (
	"context"
	"slices"
	"time"

	"github.com/nomatterz/always-on-labs/agent/internal/decision"
	"github.com/nomatterz/always-on-labs/agent/internal/pipeline"
	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

const (
	maxPast = 100 // past issues that a reflection sees, besides those to decide about, and as many of low severity
	maxDue  = 20  // to decide about in one reflection
	maxNew  = 20  // past issues that a reflection gets with their facts, besides those
)

// past returns the listed issues, the newest of each cluster first, and those of them whose
// facts are not protected any more, so that they become part of a pattern or are dropped.
func (m *Memory) past(current []store.Issue) (all, due []Entry) {
	all = m.Earlier(nil)
	for _, e := range m.Earlier(current) {
		if !e.NoFacts && time.Since(e.Last) > m.protect {
			due = append(due, e)
		}
	}
	return all, due
}

// Due reports whether there are past issues that no reflection saw yet, or facts to decide about.
// Issues of low severity are not worth a pass of their own.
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
				facts, err := m.factsOf(ctx, e)
				if err != nil {
					m.log.Warn().Err(err).Msg("cannot read the memory, reflecting without it")
					return next(ctx, store.ReflectionInput{Issues: in.Issues, Patterns: in.Patterns})
				}
				past.Facts = facts
			} else if n >= maxPast {
				continue
			}
			in.Past = append(in.Past, past)
		}
		low := m.listed(func(e Entry) bool { return e.Low })
		for _, e := range low[:min(maxPast, len(low))] {
			in.Past = append(in.Past, store.PastIssue{ID: e.id(), Last: e.Last.Format(timeFormat), Reasons: e.Reasons, Severity: decision.Low})
		}
		result, err := next(ctx, in)
		if err != nil {
			return result, err
		}
		if err := m.organize(ctx, in.Patterns, append(all, low...), due, result, records); err != nil {
			m.log.Warn().Err(err).Msg("cannot organize the memory, will retry")
			return result, nil // the rest of it still counts
		}
		m.mu.Lock()
		m.reviewed = len(all)
		m.mu.Unlock()
		return result, nil
	}
}

// organize saves the patterns of a reflection and drops the facts it decided about.
func (m *Memory) organize(ctx context.Context, old []store.Pattern, all, due []Entry, result store.Reflection, records *store.Store) error {
	known := map[string]bool{}
	for _, e := range all {
		known[e.id()] = true
	}
	patterns := updatePatterns(old, result, known)
	if text := patternsText(patterns); text != patternsText(old) {
		if err := m.xray.Save(ctx, patternsProject, patternsName, patternsTitle, text); err != nil {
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

// dropFacts deletes the entry of an issue. It stays on the list.
func (m *Memory) dropFacts(ctx context.Context, e Entry) error {
	if text, err := m.xray.Read(ctx, e.Cluster, e.name()); err != nil {
		return err
	} else if text != "" { // or an earlier try got only this far
		if err := m.xray.Forget(ctx, e.Cluster, e.name()); err != nil {
			return err
		}
	}
	e.NoFacts = true
	return m.addToList(ctx, e.Cluster, e)
}
