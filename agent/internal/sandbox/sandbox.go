// Package sandbox makes sandboxes for work that needs one of its own, puts them to sleep, and
// clears them up. It does not know what they are used for.
package sandbox

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	keepUnused = 10          // to look at in AX Studio
	tidyTime   = time.Minute // at most
)

// API runs sandboxes. AX is one.
type API interface {
	// Create makes a sandbox from the template for kind, whose command gets one more argument. It
	// does not run yet.
	Create(ctx context.Context, name, kind, arg string) error
	Resume(ctx context.Context, name string) error // returns once it runs
	Suspend(ctx context.Context, name string) error
	Delete(ctx context.Context, name string) error
	List(context.Context) ([]Info, error) // all that Create made, also before a restart
}

// Info is what an API knows about a sandbox.
type Info struct {
	Name    string
	Awake   bool
	Created time.Time
}

// Pool has the sandboxes of this program.
type Pool struct {
	api API
	log zerolog.Logger

	tidying sync.Mutex

	mu    sync.Mutex
	inUse map[string]bool // by name
}

// NewPool returns a Pool without sandboxes. Tidy clears up those from before a restart.
func NewPool(api API, log zerolog.Logger) *Pool {
	return &Pool{api: api, log: log.With().Str("component", "sandbox").Logger(), inUse: map[string]bool{}}
}

// Sandbox is one of a Pool. It is made when it is first needed.
type Sandbox struct {
	pool      *Pool
	kind, arg string
	name      string // empty if there is none
}

// New returns a sandbox from the template for kind, whose command gets one more argument.
func (p *Pool) New(kind, arg string) *Sandbox { return &Sandbox{pool: p, kind: kind, arg: arg} }

// Wake returns once the sandbox runs. If it was lost, a new one takes its place.
func (s *Sandbox) Wake(ctx context.Context) error {
	start := time.Now()
	if s.name != "" {
		err := s.pool.api.Resume(ctx, s.name)
		if err == nil {
			s.pool.log.Info().Str("sandbox", s.name).Dur("took_ms", time.Since(start)).Msg("resumed")
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		s.pool.log.Warn().Err(err).Str("sandbox", s.name).Msg("cannot resume, making a new one")
		s.Close()
	}
	s.name = s.kind + "-" + strings.ToLower(rand.Text()[:8])
	s.pool.mu.Lock()
	s.pool.inUse[s.name] = true
	s.pool.mu.Unlock()
	if err := s.pool.api.Create(ctx, s.name, s.kind, s.arg); err != nil {
		return err
	}
	if err := s.pool.api.Resume(ctx, s.name); err != nil {
		return err
	}
	s.pool.log.Info().Str("sandbox", s.name).Dur("took_ms", time.Since(start)).Msg("created")
	return nil
}

// Sleep stops the sandbox, which then uses no worker, until Wake.
func (s *Sandbox) Sleep(ctx context.Context) error {
	if err := s.pool.api.Suspend(ctx, s.name); err != nil {
		return err
	}
	s.pool.log.Info().Str("sandbox", s.name).Msg("suspended")
	return nil
}

// Close says that nobody needs the sandbox any more. Tidy clears it up.
func (s *Sandbox) Close() {
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	delete(s.pool.inUse, s.name)
	s.name = ""
}

// Tidy suspends all sandboxes that nobody needs, and deletes them but for the newest.
func (p *Pool) Tidy() {
	p.tidying.Lock()
	defer p.tidying.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), tidyTime)
	defer cancel()
	all, err := p.api.List(ctx)
	if err != nil {
		p.log.Warn().Err(err).Msg("cannot list")
		return
	}
	p.mu.Lock()
	all = slices.DeleteFunc(all, func(i Info) bool { return p.inUse[i.Name] })
	p.mu.Unlock()
	slices.SortFunc(all, func(a, b Info) int { return b.Created.Compare(a.Created) })
	for n, unused := range all {
		if unused.Awake {
			err := p.api.Suspend(ctx, unused.Name)
			p.log.Info().Err(err).Str("sandbox", unused.Name).Msg("suspended")
		}
		if n >= keepUnused {
			if err := p.api.Delete(ctx, unused.Name); err != nil {
				p.log.Warn().Err(err).Str("sandbox", unused.Name).Msg("cannot delete")
			}
		}
	}
}
