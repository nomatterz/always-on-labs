package memory

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const maxShown = 50 // earlier issues on the page, unless more are recent

// Entry is an issue as x-ray has it.
type Entry struct {
	Title       string
	First, Last time.Time // warning
	End         string    `json:",omitempty"` // how it was over, if that is known
	Text        string
}

var (
	period = regexp.MustCompile(`^(.+?): Kubernetes warned .*?from (.{16}) (?:until|to) (?:at least )?(.{16}) UTC[.,]`) // "to" is from older versions
	end    = regexp.MustCompile(`(?m)^- At .{16} UTC: (.*)$`)
)

// keep adds what x-ray has about an issue to what the page shows, unless it is about something else.
func (m *Memory) keep(name, text string) {
	found := period.FindStringSubmatch(text)
	if found == nil {
		return
	}
	first, err1 := time.Parse(timeFormat, found[2])
	last, err2 := time.Parse(timeFormat, found[3])
	if err1 != nil || err2 != nil {
		return
	}
	e := Entry{Title: found[1], First: first, Last: last, Text: text}
	if ends := end.FindAllStringSubmatch(text, -1); ends != nil {
		e.End = ends[len(ends)-1][1]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[e.Title+" "+name] = e
}

// load reads the issues from before the start.
//
// shortcut: x-ray lists at most 100 entries, so the chart lacks some if more changed in its time; ask per cluster once that happens.
func (m *Memory) load(ctx context.Context) error {
	var found struct {
		Results []struct{ QN, Title, Preview string }
	}
	if err := m.call(ctx, "search_graph", map[string]any{"map": m.name(), "kind": "Memory", "order": "at:desc", "limit": 100}, &found); err != nil {
		return err
	}
	for _, r := range found.Results {
		if !strings.Contains(r.Preview, ": Kubernetes warned ") { // about a service
			continue
		}
		var entry struct{ Content string }
		if err := m.call(ctx, "get_graph_node", map[string]any{"qn": r.QN}, &entry); err != nil {
			return err
		}
		m.keep(r.Title, entry.Content)
	}
	return nil
}

// Earlier returns the saved issues that are not among the current ones, the newest first:
// all with a warning after recent, and some older ones. It does not ask x-ray.
func (m *Memory) Earlier(current []store.Issue, recent time.Time) []Entry {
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
	for n, e := range entries {
		if n >= maxShown && e.Last.Before(recent) {
			return entries[:n]
		}
	}
	return entries
}
