// Package servicemap keeps a map of which service calls which, from any source.
package servicemap

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// Service is a workload, such as a Deployment.
type Service struct {
	Cluster, Namespace, Name string
}

func (s Service) String() string { return s.Namespace + "/" + s.Name }

// Connection says that Client calls Server. The rates are those of the last minutes,
// per second.
type Connection struct {
	Client, Server Service
	Calls, Failed  float64
}

// Source reads all current connections.
type Source func(context.Context) ([]Connection, error)

// Map is safe for concurrent use.
type Map struct {
	read    Source
	ignored []string

	mu          sync.RWMutex
	connections []Connection
	updated     time.Time
}

// New returns an empty map. It leaves out the ignored services, given as
// namespace/name.
func New(read Source, ignored []string) *Map {
	return &Map{read: read, ignored: ignored}
}

// Run refreshes the map every minute until ctx ends.
func (m *Map) Run(ctx context.Context, log zerolog.Logger) {
	log = log.With().Str("component", "servicemap").Logger()
	failing := false
	for ctx.Err() == nil {
		if err := m.refresh(ctx); err != nil && !failing && ctx.Err() == nil {
			log.Warn().Err(err).Msg("cannot refresh the service map, keeping the last one")
			failing = true
		} else if err == nil {
			failing = false
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
	}
}

func (m *Map) refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	connections, err := m.read(ctx)
	if err != nil {
		return err
	}
	connections = slices.DeleteFunc(connections, func(c Connection) bool {
		return slices.Contains(m.ignored, c.Client.String()) || slices.Contains(m.ignored, c.Server.String())
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connections, m.updated = connections, time.Now()
	return nil
}

// Connections returns the map and when it was read, which is zero before the first
// time. The caller must not change it.
func (m *Map) Connections() ([]Connection, time.Time) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.connections, m.updated
}

// Step is a connection found by Walk, and how many calls away it is.
type Step struct {
	Connection
	Depth int
}

// Walk follows the connections from s, up to depth calls away: to the services that
// s depends on, or else to those that depend on s.
func Walk(connections []Connection, s Service, dependents bool, depth int) []Step {
	var steps []Step
	seen, next := map[Service]bool{s: true}, []Service{s}
	for d := 1; d <= depth && len(next) > 0; d++ {
		var reached []Service
		for _, c := range connections {
			from, to := c.Client, c.Server
			if dependents {
				from, to = to, from
			}
			if !slices.Contains(next, from) {
				continue
			}
			steps = append(steps, Step{c, d})
			if !seen[to] {
				seen[to] = true
				reached = append(reached, to)
			}
		}
		next = reached
	}
	return steps
}

// Dependents returns the services that depend on s, directly or through others.
func Dependents(connections []Connection, s Service) []Service {
	var found []Service
	for _, step := range Walk(connections, s, true, len(connections)) {
		if step.Client != s && !slices.Contains(found, step.Client) {
			found = append(found, step.Client)
		}
	}
	return found
}
