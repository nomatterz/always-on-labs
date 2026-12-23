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
		var node struct{ Content string }
		tenant := m.url[strings.LastIndex(m.url, "/")+1:]
		file := "mem." + tenant + "//memory/" + valid(service.Cluster) + "/" + name + ".md::" + name
		if err := m.call(ctx, "get_graph_node", map[string]any{"qn": file}, &node); err != nil && !strings.Contains(err.Error(), "node not found") {
			return err
		}
		known = node.Content
		var err error
		if problems, err = m.countProblems(ctx, service); err != nil {
			return err
		}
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

// countProblems sums up the saved issues of a service in a line, which is empty if there
// are none.
//
// shortcut: x-ray returns at most 20 entries, so it counts no further; keep a counter once
// a service gets there.
func (m *Memory) countProblems(ctx context.Context, s servicemap.Service) (string, error) {
	notes, err := m.about(ctx, s.Cluster+" "+s.Namespace+"/Pod/"+s.Name)
	if err != nil || len(notes) == 0 {
		return "", err
	}
	count := map[string]int{}
	for _, n := range notes {
		warnings, _, _ := strings.Cut(n.Text, seen)
		for line := range strings.Lines(warnings) {
			reason, _, ok := strings.Cut(strings.TrimPrefix(line, "- "), ": ")
			if ok && strings.HasPrefix(line, "- ") && !strings.Contains(reason, " ") {
				count[reason]++
			}
		}
	}
	var reasons []string
	for _, reason := range slices.Sorted(maps.Keys(count)) {
		reasons = append(reasons, fmt.Sprintf("%s in %d", reason, count[reason]))
	}
	line := fmt.Sprintf("- problems so far: %d (%s)", len(notes), strings.Join(reasons, ", "))
	if start, err := startOf(notes[0]); err == nil {
		line += ", the last one started " + start.Format(timeFormat) + " UTC"
	}
	return line, nil
}

// startOf returns when the issue of an entry started.
func startOf(n note) (time.Time, error) {
	return time.Parse(startFormat, n.Attrs.Name[strings.LastIndex(n.Attrs.Name, ".")+1:])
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
		notes, err := m.about(ctx, r.Cluster+" "+namespace+"/Pod/"+name)
		if err != nil {
			return found // Investigate logs that x-ray is down
		}
		if len(notes) == 0 || len(found) == maxEarlier {
			continue
		}
		if start, err := startOf(notes[0]); err == nil && time.Since(start) < 24*time.Hour {
			found = append(found, notes[0].Text)
		}
	}
	return found
}
