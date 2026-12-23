// Package usage counts model requests and tokens, and keeps them within limits.
package usage

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Model is the usage of one model today.
type Model struct {
	Requests         int   `json:"requests" jsonschema:"including failed ones"`
	InputTokens      int   `json:"input_tokens"`
	OutputTokens     int   `json:"output_tokens" jsonschema:"including thinking"`
	RequestsInMinute int   `json:"requests_in_minute" jsonschema:"in the last 60 seconds"`
	TokensInMinute   int   `json:"tokens_in_minute" jsonschema:"in the last 60 seconds"`
	Limit            Limit `json:"limit"`
}

type entry struct {
	at               time.Time
	requests, tokens int
}

type model struct {
	Model
	recent []entry // of the last minute, the oldest first
}

// Counter is safe for concurrent use. A nil Counter counts nothing, and one
// without Limits allows everything.
//
// shortcut: in memory, so it starts at zero with the agent; save it once restarts are frequent.
type Counter struct {
	Limits Limits // must not change after the first request

	mu     sync.Mutex
	day    time.Time
	models map[string]*model
}

// Request counts one request to model, which must come right after. At a limit per
// minute, it waits until there is room. It fails if ctx ends before that or if the
// limit for today is reached.
func (c *Counter) Request(ctx context.Context, name string) error {
	for c != nil {
		wait, err := c.request(name)
		if wait == 0 || err != nil {
			return err
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait {
			return fmt.Errorf("our limit per minute for %s is reached, there is room again in %s", name, wait.Round(time.Second))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil
}

// request counts the request, or returns how long to wait before trying again.
func (c *Counter) request(name string) (wait time.Duration, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.get(name)
	l := m.Limit
	if l.RequestsPerDay > 0 && m.Requests >= l.RequestsPerDay {
		return 0, fmt.Errorf("our limit of %d requests a day for %s is reached, it resets at %s",
			l.RequestsPerDay, name, c.day.Add(24*time.Hour).Format("2006-01-02 15:04 MST"))
	}
	if l.RequestsPerMinute > 0 && m.RequestsInMinute >= l.RequestsPerMinute || l.TokensPerMinute > 0 && m.TokensInMinute >= l.TokensPerMinute {
		return time.Until(m.recent[0].at.Add(time.Minute)), nil
	}
	m.Requests++
	m.recent = append(m.recent, entry{at: time.Now(), requests: 1})
	return 0, nil
}

// Tokens counts the tokens of an answered request.
func (c *Counter) Tokens(name string, input, output int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.get(name)
	m.InputTokens += input
	m.OutputTokens += output
	m.recent = append(m.recent, entry{at: time.Now(), tokens: input + output})
}

// Today returns the usage by model since midnight UTC.
func (c *Counter) Today() map[string]Model {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	today := map[string]Model{}
	for name := range c.models {
		if m := c.get(name); m.Requests > 0 {
			today[name] = m.Model
		}
	}
	return today
}

// get returns model as of now. c.mu must be held.
func (c *Counter) get(name string) *model {
	if today := time.Now().UTC().Truncate(24 * time.Hour); !today.Equal(c.day) {
		for _, m := range c.models {
			m.Requests, m.InputTokens, m.OutputTokens = 0, 0, 0 // the last minute still counts
		}
		c.day = today
	}
	if c.models == nil {
		c.models = map[string]*model{}
	}
	m := c.models[name]
	if m == nil {
		m = &model{Model: Model{Limit: c.Limits.of(name)}}
		c.models[name] = m
	}
	for len(m.recent) > 0 && time.Since(m.recent[0].at) >= time.Minute {
		m.recent = m.recent[1:]
	}
	m.RequestsInMinute, m.TokensInMinute = 0, 0
	for _, e := range m.recent {
		m.RequestsInMinute += e.requests
		m.TokensInMinute += e.tokens
	}
	return m
}

// Set replaces what was counted, by what another Counter returned as Today. Requests
// of the last minute count for a whole minute from now.
func (c *Counter) Set(today map[string]Model) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.models = nil
	for name, t := range today {
		m := c.get(name)
		m.Requests, m.InputTokens, m.OutputTokens = t.Requests, t.InputTokens, t.OutputTokens
		m.recent = []entry{{at: time.Now(), requests: t.RequestsInMinute, tokens: t.TokensInMinute}}
	}
}

// Add counts what another Counter counted since it was set to before.
func (c *Counter) Add(before, after map[string]Model) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, a := range after {
		b := before[name]
		if a.Requests < b.Requests { // a new day began
			b = Model{}
		}
		m := c.get(name)
		requests, input, output := a.Requests-b.Requests, a.InputTokens-b.InputTokens, a.OutputTokens-b.OutputTokens
		m.Requests += requests
		m.InputTokens += input
		m.OutputTokens += output
		m.recent = append(m.recent, entry{at: time.Now(), requests: requests, tokens: input + output})
	}
}
