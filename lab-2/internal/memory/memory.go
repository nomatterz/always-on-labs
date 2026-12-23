// Package memory keeps facts in x-ray: about issues, as Kubernetes reported them, and
// about the objects they affect, and which service was ever seen to call which. What a model concluded is not saved, as it can be wrong.
package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"

	"github.com/nomatterz/always-on-labs/lab-2/internal/lookup"
	"github.com/nomatterz/always-on-labs/lab-2/internal/pipeline"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const maxEarlier = 5 // earlier issues that an investigation is told about

// Memory is the memory of one tenant in x-ray.
type Memory struct {
	url      string
	client   *http.Client
	clusters map[string]kubernetes.Interface // where the facts come from
	log      zerolog.Logger

	Protect time.Duration // facts are not dropped for so long after the last warning

	saving   sync.Mutex // of the lists
	mu       sync.Mutex
	services map[servicemap.Service]string // text of the entry about each service
	problems map[servicemap.Service]string // the line in it that counts the issues
	entries  map[string]map[string]Entry   // the lists of issues, by cluster and name of the entry
	patterns []store.Pattern               // nil until loaded
	reviewed int                           // how many listed issues the last reflection knew
}

// New returns the memory behind url, the MCP endpoint of a tenant.
func New(url, token string, clusters map[string]kubernetes.Interface, log zerolog.Logger) *Memory {
	return &Memory{url: url, client: &http.Client{Transport: bearer(token)}, clusters: clusters,
		log: log.With().Str("component", "memory").Logger(), services: map[servicemap.Service]string{}, problems: map[servicemap.Service]string{}, entries: map[string]map[string]Entry{}}
}

type bearer string

func (token bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// Investigate returns next, told what is known about the workload: facts, earlier
// issues, and those of the services that it calls. The issue under investigation is among issues, and is not an earlier one.
func (m *Memory) Investigate(next pipeline.InvestigateFunc, issues func() []store.Issue) pipeline.InvestigateFunc {
	return func(ctx context.Context, r store.Record) (store.Finding, error) {
		var apiVersion string
		if len(r.Warnings) > 0 {
			apiVersion = r.Warnings[0].APIVersion
		}
		r.Facts = m.lookUp(ctx, r.Resource, apiVersion)

		m.mu.Lock()
		if known := m.services[servicemap.Service{Cluster: r.Cluster, Namespace: r.Namespace, Name: workloadName(r.Resource)}]; known != "" {
			r.Facts = append(r.Facts, known)
		}
		m.mu.Unlock()
		err := m.loadList(ctx, r.Cluster)
		if err != nil {
			m.log.Warn().Err(err).Msg("cannot read the list of issues, investigating without it")
		}
		r.Dependencies = m.dependencies(ctx, r)

		earlier := m.issuesOf(r.Cluster, resourceName(r.Resource))
		for _, i := range issues() {
			earlier = slices.DeleteFunc(earlier, func(e Entry) bool { return e.Cluster == i.Cluster && e.name() == issueName(i) })
		}
		r.Earlier = m.patternsOf(r.Cluster, resourceName(r.Resource))
		for _, e := range earlier[:min(maxEarlier, len(earlier))] {
			text := e.text()
			if !e.NoFacts {
				if text, err = m.read(ctx, e.Cluster, e.name()); err != nil {
					m.log.Warn().Err(err).Msg("cannot read the memory, investigating without it")
					break
				}
			}
			r.Earlier = append(r.Earlier, text)
		}
		m.log.Info().Str("issue", issueTitle(r.Resource)).Int("facts", len(r.Facts)).Int("earlier", len(r.Earlier)).Int("dependencies", len(r.Dependencies)).Msg("recalled")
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

// save replaces the entry with the same cluster and name.
func (m *Memory) save(ctx context.Context, cluster, name, title, text string) error {
	return m.call(ctx, "remember", map[string]any{"project": valid(cluster), "name": name, "title": title, "description": "Facts from the cluster", "text": text}, nil)
}

// address is how x-ray calls an entry.
func (m *Memory) address(cluster, name string) string {
	tenant := m.url[strings.LastIndex(m.url, "/")+1:]
	return "mem." + tenant + "//memory/" + valid(cluster) + "/" + name + ".md::" + name
}

// read returns the text of an entry, which is empty if there is none.
func (m *Memory) read(ctx context.Context, cluster, name string) (string, error) {
	var node struct{ Content string }
	err := m.call(ctx, "get_graph_node", map[string]any{"qn": m.address(cluster, name)}, &node)
	if err != nil && strings.Contains(err.Error(), "node not found") {
		err = nil
	}
	return node.Content, err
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
