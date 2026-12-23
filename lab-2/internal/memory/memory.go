// Package memory keeps in x-ray what helps with later problems: facts about issues and the
// objects they affect, which service was ever seen to call which, and patterns that the
// reflection loop finds in past issues. Causes are not saved, as a model can be wrong.
package memory

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"

	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/xray"
)

// Memory is what the agent remembers. Only its methods change what is in x-ray.
type Memory struct {
	xray     *xray.Client
	clusters map[string]kubernetes.Interface // where the facts come from
	protect  time.Duration                   // facts are not dropped for so long after the last warning
	log      zerolog.Logger

	saving sync.Mutex // of the lists

	mu       sync.Mutex                    // guards what is below
	services map[servicemap.Service]string // text of the entry about each service
	problems map[servicemap.Service]string // the line in it that counts the issues
	entries  map[string]map[string]Entry   // the lists of issues, by cluster and name of the entry
	patterns []store.Pattern               // nil until loaded
	reviewed int                           // how many listed issues the last reflection knew
}

// New returns a memory that keeps the facts about an issue for at least protect after its last warning.
func New(client *xray.Client, clusters map[string]kubernetes.Interface, protect time.Duration, log zerolog.Logger) *Memory {
	return &Memory{
		xray: client, clusters: clusters, protect: protect, log: log.With().Str("component", "memory").Logger(),
		services: map[servicemap.Service]string{}, problems: map[servicemap.Service]string{}, entries: map[string]map[string]Entry{},
	}
}

// load reads the lists of issues and the patterns, once. It passes the patterns on to records.
func (m *Memory) load(ctx context.Context, records *store.Store) error {
	for cluster := range m.clusters {
		if err := m.loadList(ctx, cluster); err != nil {
			return err
		}
	}
	m.mu.Lock()
	loaded := m.patterns != nil
	m.mu.Unlock()
	if loaded {
		return nil
	}
	text, err := m.xray.Read(ctx, patternsProject, patternsName)
	if err != nil {
		return err
	}
	m.setPatterns(parsePatterns(text), records)
	return nil
}

// Save saves each issue when it starts, changes and is over, and what is new on the
// service map, until ctx is done. services can be nil.
//
// shortcut: the lists keep a line about each issue forever; see listText.
func (m *Memory) Save(ctx context.Context, records *store.Store, services *servicemap.Map) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	s := newSaved()
	for {
		if err := m.load(ctx, records); err != nil { // the page shows them
			m.log.Warn().Err(err).Msg("cannot read the past issues, will retry")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.saveIssues(ctx, records.Issues(), s)
			m.saveLow(ctx, records.LowIssues())
			if services != nil {
				connections, _ := services.Connections()
				m.saveServices(ctx, connections, time.Now())
			}
		}
	}
}
