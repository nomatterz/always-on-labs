package memory

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const (
	firstSeen = ", first seen "
	missing   = ", missing since " // had no calls for as long as the live map looks back
)

// saveServices adds what is new on the live map to the entry of each service, and marks
// what is missing now. It keeps everything that was ever seen, and counts the problems.
func (m *Memory) saveServices(ctx context.Context, connections []servicemap.Connection, now time.Time) {
	if len(connections) == 0 {
		return // the metrics store lost its data, or was not read yet
	}
	relations := map[servicemap.Service][]string{}
	m.mu.Lock()
	for service := range m.services { // also those without any calls now
		relations[service] = nil
	}
	m.mu.Unlock()
	for _, c := range connections {
		relations[c.Client] = append(relations[c.Client], "- calls "+c.Server.String())
		relations[c.Server] = append(relations[c.Server], "- called by "+c.Client.String())
	}
	for service, current := range relations {
		if err := m.saveService(ctx, service, current, now.UTC().Format(timeFormat)+" UTC"); err != nil {
			m.log.Warn().Err(err).Str("service", service.String()).Msg("cannot save the service, will retry")
			return // x-ray is probably down
		}
	}
}

func (m *Memory) saveService(ctx context.Context, service servicemap.Service, current []string, now string) error {
	title := service.Cluster + " " + service.String()
	name := valid("service." + service.Namespace + "." + service.Name)
	m.mu.Lock()
	known, loaded := m.services[service]
	problems := m.problems[service]
	m.mu.Unlock()
	if !loaded { // it can be from before a restart
		var err error
		if known, err = m.read(ctx, service.Cluster, name); err != nil {
			return err
		}
		if err = m.loadList(ctx, service.Cluster); err != nil {
			return err
		}
		problems = m.countProblems(service)
	}

	seen := map[string]string{} // when each relation was first seen
	var lines []string
	for line := range strings.Lines(known) {
		line = strings.TrimSpace(line)
		relation, since, ok := strings.Cut(line, firstSeen)
		if !ok {
			continue
		}
		since, _, gone := strings.Cut(since, missing)
		seen[relation] = since
		if !slices.Contains(current, relation) {
			if !gone {
				line += missing + now
			}
			lines = append(lines, line)
		}
	}
	for _, relation := range current {
		since, ok := seen[relation]
		if !ok {
			since = now
		}
		lines = append(lines, relation+firstSeen+since)
	}
	slices.Sort(lines)
	text := title + " is a service. Its relations, measured from real traffic:\n" + strings.Join(append(slices.Compact(lines), problems), "\n")
	text = strings.TrimSpace(text)
	if strings.TrimSpace(known) != text {
		if err := m.save(ctx, service.Cluster, name, title, text); err != nil {
			return err
		}
		m.log.Info().Str("service", title).Msg("saved")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.services[service], m.problems[service] = text, problems
	return nil
}

// countProblems sums up the listed issues of a service in a line, which is empty if there
// are none.
func (m *Memory) countProblems(s servicemap.Service) string {
	issues := m.issuesOf(s.Cluster, s.Namespace+"/Pod/"+s.Name)
	if len(issues) == 0 {
		return ""
	}
	count := map[string]int{}
	for _, e := range issues {
		for _, reason := range e.Reasons {
			count[reason]++
		}
	}
	var reasons []string
	for _, reason := range slices.Sorted(maps.Keys(count)) {
		reasons = append(reasons, fmt.Sprintf("%s in %d", reason, count[reason]))
	}
	return fmt.Sprintf("- problems so far: %d (%s), the last one started %s UTC", len(issues), strings.Join(reasons, ", "), issues[0].First.Format(timeFormat))
}

// dependencies returns the latest issue of the last day of each service that r calls,
// those with failing calls first.
func (m *Memory) dependencies(ctx context.Context, r store.Record) []string {
	if r.Service == nil {
		return nil
	}
	var found []string
	for _, called := range r.Service.Calls[:min(10, len(r.Service.Calls))] {
		namespace, name, _ := strings.Cut(called.Service, "/")
		issues := m.issuesOf(r.Cluster, namespace+"/Pod/"+name)
		if len(issues) == 0 || len(found) == maxEarlier || time.Since(issues[0].First) > 24*time.Hour {
			continue
		}
		text, err := m.read(ctx, r.Cluster, issues[0].name())
		if text == "" {
			text = issues[0].text()
		}
		if err != nil {
			m.log.Warn().Err(err).Msg("cannot read the memory, investigating without it")
			return found
		}
		found = append(found, text)
	}
	return found
}
