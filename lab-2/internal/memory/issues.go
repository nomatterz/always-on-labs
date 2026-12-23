package memory

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const (
	timeFormat  = "2006-01-02 15:04"
	startFormat = "20060102T1504" // in the name of an entry
	seen        = "Seen meanwhile:\n"
	maxSeen     = 20 // lines, as messages can differ each time
)

// saved is what was saved about the current issues, by name of the entry.
type saved struct {
	states   map[string]string
	seen     map[string][]string  // it can be over before the issue is
	warnings map[string]int       // when the facts were looked up
	over     map[string]int       // warnings of an issue that had ended before a restart
	before   map[string]issueHead // what was saved before a restart
}

func newSaved() saved {
	return saved{map[string]string{}, map[string][]string{}, map[string]int{}, map[string]int{}, map[string]issueHead{}}
}

func (m *Memory) saveIssues(ctx context.Context, issues []store.Issue, s saved) {
	current := map[string]bool{}
	for _, i := range m.merged(ctx, issues) {
		name, res := issueName(i), resource(i)
		current[name] = true
		if warnings, over := s.over[name]; over && warnings == i.Warnings {
			continue
		}
		if _, known := s.states[name]; !known { // it can be from before a restart
			if _, checked := s.over[name]; !checked && m.ended(i) {
				s.over[name] = i.Warnings
				continue
			}
			text, err := m.xray.Read(ctx, i.Cluster, name)
			if err != nil {
				m.log.Warn().Err(err).Msg("cannot read the memory, will retry")
				continue
			}
			if _, lines, ok := strings.Cut(text, seen); ok {
				s.seen[name] = strings.Split(strings.TrimSpace(lines), "\n")
			}
			s.before[name] = parseHead(text)
		}
		warnings := i.Warnings // that this process knows of
		i = s.before[name].addTo(i)
		lines := failingCalls(i)
		if s.warnings[name] != warnings { // only new warnings are a reason to ask Kubernetes
			s.warnings[name] = warnings
			for _, object := range i.Resources[:min(3, len(i.Resources))] { // copies of a pod mostly fail alike
				res.Name = object
				lines = append(lines, m.lookUp(ctx, res, i.APIVersion)...)
			}
		}
		if i.State == store.Resolved {
			lines = append(lines, "At "+i.Resolved.UTC().Format(timeFormat)+" UTC: "+i.Resolution)
		}
		for _, line := range lines {
			if line = "- " + line; !slices.Contains(s.seen[name], line) && len(s.seen[name]) < maxSeen {
				s.seen[name] = append(s.seen[name], line)
			}
		}
		state := fmt.Sprint(i.State, i.Reasons, s.seen[name])
		if s.states[name] == state {
			continue
		}
		err := m.xray.Save(ctx, i.Cluster, name, issueTitle(resource(i)), issueText(i, s.seen[name]))
		if err == nil {
			err = m.addToList(ctx, i.Cluster, entryOf(i))
		}
		if err != nil {
			m.log.Warn().Err(err).Str("issue", name).Msg("cannot save, will retry")
			continue
		}
		if i.Kind == "Pod" {
			service := servicemap.Service{Cluster: i.Cluster, Namespace: i.Namespace, Name: resource(i).Workload()}
			problems := m.countProblems(service)
			m.mu.Lock()
			m.problems[service] = problems
			m.mu.Unlock()
		}
		s.states[name] = state
		s.before[name] = issueHead{i.Warnings, i.Reasons, i.Notes} // a version of the pod can be forgotten before the issue is over
		m.log.Info().Str("issue", name).Str("state", string(i.State)).Msg("saved")
	}
	maps.DeleteFunc(s.states, func(name, _ string) bool { return !current[name] })
	maps.DeleteFunc(s.seen, func(name string, _ []string) bool { return !current[name] })
	maps.DeleteFunc(s.warnings, func(name string, _ int) bool { return !current[name] })
	maps.DeleteFunc(s.over, func(name string, _ int) bool { return !current[name] })
	maps.DeleteFunc(s.before, func(name string, _ issueHead) bool { return !current[name] })
}

// merged returns one issue for all that belong to the same entry: those of one workload that
// overlap, as after a rollout, when the pods of the old and the new version both have warnings.
// It leaves out clusters whose list cannot be read, as a new list would lack the old issues.
func (m *Memory) merged(ctx context.Context, issues []store.Issue) []store.Issue {
	var all []store.Issue
	for _, i := range issues {
		if err := m.loadList(ctx, i.Cluster); err != nil {
			m.log.Warn().Err(err).Msg("cannot read the memory, will retry")
			continue
		}
		all = append(all, m.continued(i))
	}
	slices.SortStableFunc(all, func(a, b store.Issue) int { return a.FirstSeen.Compare(b.FirstSeen) })
	var merged []store.Issue
	for _, i := range all {
		now := entryOf(i)
		n := slices.IndexFunc(merged, func(o store.Issue) bool {
			e := entryOf(o)
			return e.Cluster == now.Cluster && e.Resource == now.Resource && !now.First.After(e.Last)
		})
		if n < 0 {
			merged = append(merged, i)
		} else {
			merged[n] = merge(merged[n], i)
		}
	}
	return merged
}

// merge returns both issues as one, which is over once both are.
func merge(a, b store.Issue) store.Issue {
	if b.LastSeen.Before(a.LastSeen) {
		a, b = b, a
	}
	b = issueHead{0, a.Reasons, a.Notes}.addTo(b)
	b.Warnings += a.Warnings
	b.Resources = slices.Concat(b.Resources, a.Resources) // the newest first
	if a.FirstSeen.Before(b.FirstSeen) {
		b.FirstSeen = a.FirstSeen
	}
	if a.State == store.Open || a.State == store.Quiet && b.State == store.Resolved ||
		a.State == b.State && a.Resolved.After(b.Resolved) {
		b.State, b.Resolved, b.Resolution = a.State, a.Resolved, a.Resolution
	}
	return b
}

// saveLow lists issues of low severity, without asking Kubernetes about them, so that the
// reflection loop can notice one that keeps coming back.
func (m *Memory) saveLow(ctx context.Context, issues []store.Issue) {
	changed := map[string][]Entry{}
	for _, i := range m.merged(ctx, issues) {
		e := entryOf(i)
		e.Low, e.End = true, ""
		m.mu.Lock()
		old, known := m.entries[i.Cluster][e.name()]
		m.mu.Unlock()
		if known && (!old.Low || slices.Equal(old.Reasons, e.Reasons) && e.Last.Sub(old.Last) < 15*time.Minute) {
			continue // it needed attention before, or there is hardly anything new
		}
		changed[i.Cluster] = append(changed[i.Cluster], e)
	}
	for cluster, entries := range changed {
		if err := m.addToList(ctx, cluster, entries...); err != nil {
			m.log.Warn().Err(err).Msg("cannot save the issues of low severity")
		}
	}
}

// issueHead is what Kubernetes warned about, as issueText writes it.
type issueHead struct {
	warnings       int
	reasons, notes []string
}

var headLine = regexp.MustCompile(`: Kubernetes warned (\d+) times from `)

func parseHead(text string) (h issueHead) {
	head, _, _ := strings.Cut(text, seen)
	if found := headLine.FindStringSubmatch(head); found != nil {
		h.warnings, _ = strconv.Atoi(found[1]) // digits
	}
	for line := range strings.Lines(head) {
		reason, note, ok := strings.Cut(strings.TrimSuffix(line, "\n"), ": ")
		if reason, isReason := strings.CutPrefix(reason, "- "); ok && isReason {
			h.reasons, h.notes = append(h.reasons, reason), append(h.notes, note)
		}
	}
	return h
}

// addTo returns i with what Kubernetes has forgotten since, as it keeps events for an hour only.
func (h issueHead) addTo(i store.Issue) store.Issue {
	i.Warnings = max(i.Warnings, h.warnings)
	i.Reasons, i.Notes = slices.Clone(i.Reasons), slices.Clone(i.Notes)
	for n, reason := range h.reasons {
		if !slices.Contains(i.Reasons, reason) {
			i.Reasons, i.Notes = append(i.Reasons, reason), append(i.Notes, h.notes[n])
		}
	}
	return i
}

func issueText(i store.Issue, lines []string) string {
	until := "until"
	if i.State == store.Open { // after a restart nobody may correct the entry
		until = "until at least"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: Kubernetes warned %d times from %s %s %s UTC.\n", issueTitle(resource(i)), i.Warnings,
		i.FirstSeen.UTC().Format(timeFormat), until, i.LastSeen.UTC().Format(timeFormat))
	for n, reason := range i.Reasons {
		fmt.Fprintf(&b, "- %s: %s\n", reason, strings.ReplaceAll(i.Notes[n], "\n", " "))
	}
	if len(lines) > 0 {
		b.WriteString(seen + strings.Join(lines, "\n") + "\n")
	}
	return b.String()
}

// issueName is different for each issue of a workload.
func issueName(i store.Issue) string {
	return strings.Join([]string{i.Namespace, i.Kind, resource(i).Workload(), i.FirstSeen.UTC().Format(startFormat)}, ".")
}

// issueTitle is the same for all issues of a workload.
func issueTitle(res store.Resource) string {
	return res.Cluster + " " + resourceName(res)
}

// resourceName names a workload within its cluster.
func resourceName(res store.Resource) string {
	return res.Namespace + "/" + res.Kind + "/" + res.Workload()
}

func resource(i store.Issue) store.Resource {
	return store.Resource{Cluster: i.Cluster, Namespace: i.Namespace, Kind: i.Kind, Name: i.Name}
}

func failingCalls(i store.Issue) []string {
	if i.Service == nil {
		return nil
	}
	var calls []string
	for _, c := range i.Service.Calls {
		if c.FailedPercent > 0 {
			calls = append(calls, "Failing calls from "+i.Service.Service+" to "+c.Service)
		}
	}
	for _, c := range i.Service.CalledBy {
		if c.FailedPercent > 0 {
			calls = append(calls, "Failing calls from "+c.Service+" to "+i.Service.Service)
		}
	}
	return calls
}
