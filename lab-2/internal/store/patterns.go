package store

import (
	"slices"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
)

// Pattern is what several past issues have in common, as the reflection loop found it.
type Pattern struct {
	Key    string   `json:"key" jsonschema:"short and descriptive; an existing key replaces that pattern"`
	Title  string   `json:"title" jsonschema:"what goes wrong and when, at most 8 words, without names of resources"`
	Text   string   `json:"text" jsonschema:"one or two sentences"`
	Issues []string `json:"issues" jsonschema:"ids of the past issues that show it, at least two"`
}

// PastIssue is an issue in the memory.
type PastIssue struct {
	ID       string            `json:"id"` // cluster, resource and start
	Last     string            `json:"last_warning"`
	Reasons  []string          `json:"reasons"`
	End      string            `json:"end,omitempty"`
	Severity decision.Severity `json:"severity,omitempty"` // only if low
	Facts    string            `json:"facts,omitempty"`
	Decide   bool              `json:"decide_now,omitempty"` // the facts are not protected any more
}

// ReflectionInput is what the reflection loop thinks about.
type ReflectionInput struct {
	Issues   []Issue
	Past     []PastIssue // the newest first; empty without a memory
	Patterns []Pattern
}

// SetPatterns stores the patterns for the page and for later reflections.
func (s *Store) SetPatterns(patterns []Pattern) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health.Patterns = slices.Clone(patterns)
}
