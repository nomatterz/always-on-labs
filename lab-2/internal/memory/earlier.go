package memory

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const maxShown = 50 // earlier issues on the page

// Entry is an issue as x-ray has it.
type Entry struct {
	Title       string
	First, Last time.Time // warning
	End         string    `json:",omitempty"` // how it was over, if that is known
	Text        string
}

var (
	period = regexp.MustCompile(`: Kubernetes warned .*?from (.{16}) (?:until|to) (?:at least )?(.{16}) UTC[.,]`) // "to" is from older versions
	end    = regexp.MustCompile(`(?m)^- At .{16} UTC: (.*)$`)
)

// keep adds what x-ray has about an issue to what the page shows, unless it is about something else.
func (m *Memory) keep(name, title, text string) {
	found := period.FindStringSubmatch(text)
	if found == nil {
		return
	}
	first, err1 := time.Parse(timeFormat, found[1])
	last, err2 := time.Parse(timeFormat, found[2])
	if err1 != nil || err2 != nil {
		return
	}
	e := Entry{Title: title, First: first, Last: last, Text: text}
	if ends := end.FindAllStringSubmatch(text, -1); ends != nil {
		e.End = ends[len(ends)-1][1]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[title+" "+name] = e
}

// load reads the issues from before the start.
//
// shortcut: x-ray returns at most 20 entries, the best matches; list up to 100 with search_graph once older ones matter.
func (m *Memory) load(ctx context.Context) error {
	var found struct{ Notes []note }
	if err := m.call(ctx, "recall", map[string]any{"query": "Kubernetes warned", "limit": 20}, &found); err != nil {
		return err
	}
	for _, n := range found.Notes {
		m.keep(n.Attrs.Name, n.Title, n.Text)
	}
	return nil
}

// Earlier returns the saved issues that are not among the current ones, the newest first.
// It does not ask x-ray.
func (m *Memory) Earlier(current []store.Issue) []Entry {
	now := map[string]bool{}
	for _, i := range current {
		now[issueTitle(resource(i))+" "+issueName(i)] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := []Entry{}
	for key, e := range m.entries {
		if !now[key] {
			entries = append(entries, e)
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Title, b.Title), b.First.Compare(a.First))
	})
	return entries[:min(maxShown, len(entries))]
}
