// Package memory keeps facts in x-ray: about issues, as Kubernetes reported them, and
// about the objects they affect. What a model concluded is not saved, as it can be wrong.
package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"

	"github.com/nomatterz/always-on-labs/lab-2/internal/lookup"
	"github.com/nomatterz/always-on-labs/lab-2/internal/pipeline"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const maxEarlier = 5 // earlier issues that an investigation is told about

// Memory is the memory of one tenant in x-ray.
type Memory struct {
	url      string
	client   *http.Client
	clusters map[string]kubernetes.Interface // where the facts come from
	log      zerolog.Logger
}

// New returns the memory behind url, the MCP endpoint of a tenant.
func New(url, token string, clusters map[string]kubernetes.Interface, log zerolog.Logger) *Memory {
	return &Memory{url: url, client: &http.Client{Transport: bearer(token)}, clusters: clusters,
		log: log.With().Str("component", "memory").Logger()}
}

type bearer string

func (token bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// Investigate returns next, told what is known about the workload: facts and earlier
// issues. The issue under investigation is among issues, and is not an earlier one.
func (m *Memory) Investigate(next pipeline.InvestigateFunc, issues func() []store.Issue) pipeline.InvestigateFunc {
	return func(ctx context.Context, r store.Record) (store.Finding, error) {
		var apiVersion string
		if len(r.Warnings) > 0 {
			apiVersion = r.Warnings[0].APIVersion
		}
		r.Facts = m.lookUp(ctx, r.Resource, apiVersion)

		notes, err := m.about(ctx, r.Resource)
		if err != nil {
			m.log.Warn().Err(err).Msg("cannot read the memory, investigating without it")
		}
		for _, i := range issues() {
			if resource(i).Group() == r.Resource.Group() {
				notes = slices.DeleteFunc(notes, func(n note) bool { return n.Attrs.Name == issueName(i) })
			}
		}
		for _, n := range notes[:min(maxEarlier, len(notes))] {
			r.Earlier = append(r.Earlier, n.Text)
		}
		m.log.Info().Str("issue", issueTitle(r.Resource)).Int("facts", len(r.Facts)).Int("earlier", len(r.Earlier)).Msg("recalled")
		return next(ctx, r)
	}
}

// lookUp returns what Kubernetes knows about the affected object, and for a pod or
// Deployment, what the Deployment runs and ran before.
func (m *Memory) lookUp(ctx context.Context, res store.Resource, apiVersion string) []string {
	client := m.clusters[res.Cluster]
	if client == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	facts, err := lookup.Object(ctx, client, apiVersion, res.Kind, res.Namespace, res.Name)
	if res.Kind == "Pod" || res.Kind == "Deployment" {
		deployment, deploymentErr := lookup.Deployment(ctx, client, res.Namespace, workloadName(res))
		facts, err = append(facts, deployment...), errors.Join(err, deploymentErr)
	}
	if err != nil {
		m.log.Warn().Err(err).Str("issue", issueTitle(res)).Msg("cannot look up all facts")
	}
	return facts
}

// note is an entry as x-ray returns it.
type note struct {
	Title, Text string
	Attrs       struct{ Name string }
}

// about returns the issues of the workload of res, the newest first.
func (m *Memory) about(ctx context.Context, res store.Resource) ([]note, error) {
	var found struct{ Notes []note }
	if err := m.call(ctx, "recall", map[string]any{"query": issueTitle(res), "limit": 20}, &found); err != nil {
		return nil, err
	}
	notes := slices.DeleteFunc(found.Notes, func(n note) bool { return n.Title != issueTitle(res) })
	slices.SortFunc(notes, func(a, b note) int { return cmp.Compare(b.Attrs.Name, a.Attrs.Name) }) // they only differ in the time
	return notes, nil
}

// save replaces the entry with the same cluster and name.
func (m *Memory) save(ctx context.Context, cluster, name, title, text string) error {
	return m.call(ctx, "remember", map[string]any{"project": valid(cluster), "name": name, "title": title, "description": "Facts from Kubernetes", "text": text}, nil)
}

// call decodes the result of a tool into out, unless that is nil.
func (m *Memory) call(ctx context.Context, tool string, args map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "triage-agent"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: m.url, HTTPClient: m.client, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err
	}
	var text string
	for _, c := range result.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text += t.Text
		}
	}
	if result.IsError {
		return errors.New(cmp.Or(text, tool+" failed"))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(text), out)
}
