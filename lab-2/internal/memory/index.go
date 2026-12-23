package memory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

// Entry is a saved issue.
type Entry struct {
	Cluster, Resource string    // namespace/kind/workload
	First, Last       time.Time // warning
	Reasons           []string  // of the warnings
	End               string    `json:",omitempty"` // how it was over, if that is known
	NoFacts           bool      `json:",omitempty"` // the reflection loop dropped them, only this is left
	Low               bool      `json:"-"`          // no attention needed; only listed, and not for long
}

func (e Entry) name() string { // as issueName
	return strings.ReplaceAll(e.Resource, "/", ".") + "." + e.First.Format(startFormat)
}

func entryOf(i store.Issue) Entry {
	return Entry{Cluster: i.Cluster, Resource: resourceName(resource(i)),
		First: i.FirstSeen.UTC().Truncate(time.Minute), Last: i.LastSeen.UTC().Truncate(time.Minute), Reasons: i.Reasons, End: i.Resolution}
}

// listName is the entry of a cluster that lists all its issues. It is the index of the
// memory: it says which entries to read, as a search in x-ray returns only some of them.
const listName = "problematic-resources"

var (
	listedResource = regexp.MustCompile(`^- (\S+): \d+ issues?$`)
	listedIssue    = regexp.MustCompile(`^  - from (.{16}) until (.{16}) UTC \(([^)]*)\)( without facts| of low severity)?(?:: (.*))?$`)
)

// listText is the list with the entries of a cluster.
//
// shortcut: every change rewrites the list, 1000 issues are about 100 KB; start one per month once it gets slow.
func listText(cluster string, entries []Entry) string {
	byResource := map[string][]Entry{}
	var resources []string // the latest first
	for _, e := range entries {
		if byResource[e.Resource] == nil {
			resources = append(resources, e.Resource)
		}
		byResource[e.Resource] = append(byResource[e.Resource], e)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: all resources that had problems, and when Kubernetes warned about them.\n", cluster)
	for _, r := range resources {
		plural := "s"
		if len(byResource[r]) == 1 {
			plural = ""
		}
		fmt.Fprintf(&b, "- %s: %d issue%s\n", r, len(byResource[r]), plural)
		for _, e := range byResource[r] {
			fmt.Fprintf(&b, "  - from %s until %s UTC (%s)", e.First.Format(timeFormat), e.Last.Format(timeFormat), strings.Join(e.Reasons, ", "))
			if e.Low {
				b.WriteString(" of low severity")
			} else if e.NoFacts {
				b.WriteString(" without facts")
			}
			if e.End != "" {
				b.WriteString(": " + strings.ReplaceAll(e.End, "\n", " "))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func parseList(cluster, text string) []Entry {
	var entries []Entry
	var res string
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		if found := listedResource.FindStringSubmatch(line); found != nil {
			res = found[1]
		} else if found := listedIssue.FindStringSubmatch(line); found != nil {
			first, err1 := time.Parse(timeFormat, found[1])
			last, err2 := time.Parse(timeFormat, found[2])
			if err1 == nil && err2 == nil {
				entries = append(entries, Entry{Cluster: cluster, Resource: res, First: first, Last: last, Reasons: strings.Split(found[3], ", "), NoFacts: found[4] != "", Low: found[4] == " of low severity", End: found[5]})
			}
		}
	}
	return entries
}

// loadList reads the list of a cluster, once.
func (m *Memory) loadList(ctx context.Context, cluster string) error {
	m.mu.Lock()
	_, loaded := m.entries[cluster]
	m.mu.Unlock()
	if loaded {
		return nil
	}
	text, err := m.xray.Read(ctx, cluster, listName)
	if err != nil {
		return err
	}
	entries := map[string]Entry{}
	for _, e := range parseList(cluster, text) {
		entries[e.name()] = e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[cluster] = entries
	return nil
}

// addToList saves the list of a cluster, which must be loaded, with issues that are new or have
// changed. Issues of low severity are taken off once they are old.
func (m *Memory) addToList(ctx context.Context, cluster string, changed ...Entry) error {
	m.saving.Lock() // a slow older list must not replace a newer one
	defer m.saving.Unlock()
	m.mu.Lock()
	for _, e := range changed {
		m.entries[cluster][e.name()] = e
	}
	maps.DeleteFunc(m.entries[cluster], func(_ string, e Entry) bool { return e.Low && time.Since(e.Last) > m.protect })
	entries := newestFirst(m.entries[cluster])
	m.mu.Unlock()
	return m.xray.Save(ctx, cluster, listName, cluster+" problematic resources", listText(cluster, entries))
}

func newestFirst(byName map[string]Entry) []Entry {
	entries := make([]Entry, 0, len(byName))
	for _, e := range byName {
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Or(b.Last.Compare(a.Last), b.First.Compare(a.First), cmp.Compare(a.Resource, b.Resource))
	})
	return entries
}

// continued returns i with the start of the listed issue that it is part of, as that can be
// longer ago than what Kubernetes still knows after a restart.
func (m *Memory) continued(i store.Issue) store.Issue {
	now := entryOf(i)
	for _, e := range m.listed(func(e Entry) bool { return e.Cluster == i.Cluster && e.Resource == now.Resource }) {
		if !e.First.After(now.Last) && !now.First.After(e.Last) {
			i.FirstSeen = e.First // the last one is the oldest
		}
	}
	return i
}

// ended reports whether i is on the list with its end, and had no warning since.
func (m *Memory) ended(i store.Issue) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := entryOf(i)
	e := m.entries[i.Cluster][now.name()]
	return e.End != "" && !now.Last.After(e.Last)
}

// listed returns the issues on the lists that match, the newest of each cluster first.
func (m *Memory) listed(match func(Entry) bool) []Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := []Entry{}
	for _, byName := range m.entries {
		entries = append(entries, newestFirst(byName)...)
	}
	return slices.DeleteFunc(entries, func(e Entry) bool { return !match(e) })
}

// issuesOf returns the listed issues of a resource that needed attention, the newest first.
func (m *Memory) issuesOf(cluster, resource string) []Entry {
	return m.listed(func(e Entry) bool { return !e.Low && e.Cluster == cluster && e.Resource == resource })
}

// Earlier returns the saved issues that needed attention and are not among the current ones, the newest of each
// cluster first. It does not ask x-ray.
func (m *Memory) Earlier(current []store.Issue) []Entry {
	now := map[string]bool{}
	for _, i := range current {
		now[i.Cluster+" "+issueName(m.continued(i))] = true
	}
	return m.listed(func(e Entry) bool { return !e.Low && !now[e.Cluster+" "+e.name()] })
}

// Facts returns all that is saved about an issue on the list.
func (m *Memory) Facts(ctx context.Context, e Entry) (string, error) {
	m.mu.Lock()
	listed, known := m.entries[e.Cluster][e.name()]
	m.mu.Unlock()
	if !known {
		return "", errors.New("no such issue")
	}
	return m.factsOf(ctx, listed)
}

// factsOf returns the facts about an issue, or what the list says if they were dropped.
func (m *Memory) factsOf(ctx context.Context, e Entry) (string, error) {
	if e.NoFacts {
		return e.text(), nil
	}
	facts, err := m.xray.Read(ctx, e.Cluster, e.name())
	if err == nil && facts == "" {
		facts = e.text()
	}
	return facts, err
}

func (e Entry) id() string { return e.Cluster + " " + e.Resource + " " + e.First.Format(timeFormat) }

// text stands in for the facts once they were dropped.
func (e Entry) text() string {
	text := fmt.Sprintf("%s %s: Kubernetes warned from %s until %s UTC (%s).", e.Cluster, e.Resource, e.First.Format(timeFormat), e.Last.Format(timeFormat), strings.Join(e.Reasons, ", "))
	if e.End != "" {
		text += " " + e.End + "."
	}
	return text
}
