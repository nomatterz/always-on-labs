package memory

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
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

// Save saves each issue when it starts, changes and is over, and what is new on the
// service map, until ctx is done. services can be nil.
//
// shortcut: entries stay until a person forgets them; delete old ones once x-ray holds thousands.
func (m *Memory) Save(ctx context.Context, issues func() []store.Issue, services *servicemap.Map) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	s := newSaved()
	for {
		for cluster := range m.clusters { // the page shows them
			if err := m.loadList(ctx, cluster); err != nil {
				m.log.Warn().Err(err).Str("cluster", cluster).Msg("cannot read the list of issues, will retry")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.saveIssues(ctx, issues(), s)
			if services != nil {
				connections, _ := services.Connections()
				m.saveServices(ctx, connections, time.Now())
			}
		}
	}
}

// saved is what was saved about the current issues, by name of the entry.
type saved struct {
	states   map[string]string
	seen     map[string][]string // it can be over before the issue is
	warnings map[string]int      // when the facts were looked up
}

func newSaved() saved { return saved{map[string]string{}, map[string][]string{}, map[string]int{}} }

func (m *Memory) saveIssues(ctx context.Context, issues []store.Issue, s saved) {
	current := map[string]bool{}
	for _, i := range issues {
		name, res := issueName(i), resource(i)
		current[name] = true
		if _, known := s.states[name]; !known { // it can be from before a restart
			text, err := m.read(ctx, i.Cluster, name)
			if err == nil {
				err = m.loadList(ctx, i.Cluster) // or the new list would lack the old issues
			}
			if err != nil {
				m.log.Warn().Err(err).Msg("cannot read the memory, will retry")
				continue
			}
			if _, lines, ok := strings.Cut(text, seen); ok {
				s.seen[name] = strings.Split(strings.TrimSpace(lines), "\n")
			}
		}
		lines := failingCalls(i)
		if s.warnings[name] != i.Warnings { // only new warnings are a reason to ask Kubernetes
			s.warnings[name] = i.Warnings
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
		err := m.save(ctx, i.Cluster, name, issueTitle(resource(i)), issueText(i, s.seen[name]))
		if err == nil {
			err = m.addToList(ctx, entryOf(i))
		}
		if err != nil {
			m.log.Warn().Err(err).Str("issue", name).Msg("cannot save, will retry")
			continue
		}
		if i.Kind == "Pod" {
			service := servicemap.Service{Cluster: i.Cluster, Namespace: i.Namespace, Name: workloadName(resource(i))}
			problems := m.countProblems(service)
			m.mu.Lock()
			m.problems[service] = problems
			m.mu.Unlock()
		}
		s.states[name] = state
		m.log.Info().Str("issue", name).Str("state", string(i.State)).Msg("saved")
	}
	maps.DeleteFunc(s.states, func(name, _ string) bool { return !current[name] })
	maps.DeleteFunc(s.seen, func(name string, _ []string) bool { return !current[name] })
	maps.DeleteFunc(s.warnings, func(name string, _ int) bool { return !current[name] })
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
	return valid(strings.Join([]string{i.Namespace, i.Kind, workloadName(resource(i)), i.FirstSeen.UTC().Format(startFormat)}, "."))
}

// issueTitle is the same for all issues of a workload.
func issueTitle(res store.Resource) string {
	return res.Cluster + " " + resourceName(res)
}

// resourceName names a workload within its cluster.
func resourceName(res store.Resource) string {
	return res.Namespace + "/" + res.Kind + "/" + workloadName(res)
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

// template matches what a Deployment adds to the name for each version of its pods.
var template = regexp.MustCompile(`-[bcdfghjklmnpqrstvwxz2456789]{8,10}$`)

// workloadName returns the name that the pods of all versions of a workload share.
func workloadName(res store.Resource) string {
	name := strings.TrimSuffix(res.Group().Name, "-*")
	if res.Kind == "Pod" {
		name = template.ReplaceAllString(name, "")
	}
	return name
}

var invalid = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// valid replaces what x-ray does not allow in a name.
func valid(name string) string { return invalid.ReplaceAllString(name, "_") }
