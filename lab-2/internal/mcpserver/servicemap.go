package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
)

type servicesInput struct {
	Cluster   string `json:"cluster,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty" jsonschema:"part of the name of the service"`
	Limit     int    `json:"limit,omitempty" jsonschema:"default 50"`
}

type service struct {
	Cluster    string   `json:"cluster"`
	Name       string   `json:"name" jsonschema:"namespace/name"`
	Calls      []string `json:"calls" jsonschema:"services that it calls directly"`
	CalledBy   []string `json:"called_by" jsonschema:"services that call it directly"`
	Dependents int      `json:"dependents" jsonschema:"number of services that depend on it, directly or through others"`
	PerSecond  float64  `json:"requests_per_second" jsonschema:"requests that it received in the last minutes"`
	Failed     float64  `json:"failed_per_second"`
}

type servicesOutput struct {
	UpdatedAt time.Time `json:"updated_at"`
	Total     int       `json:"total" jsonschema:"number of matches, which can be more than are returned"`
	Services  []service `json:"services"`
}

type dependenciesInput struct {
	Cluster   string `json:"cluster,omitempty" jsonschema:"needed if several clusters have the service"`
	Service   string `json:"service" jsonschema:"namespace/name"`
	Direction string `json:"direction,omitempty" jsonschema:"calls: what it depends on; called_by: what depends on it; both if empty"`
	Depth     int    `json:"depth,omitempty" jsonschema:"how many calls away, 1 to 3, default 1"`
}

type step struct {
	Client    string  `json:"client"`
	Server    string  `json:"server"`
	Depth     int     `json:"depth"`
	PerSecond float64 `json:"requests_per_second"`
	Failed    float64 `json:"failed_per_second"`
}

type dependenciesOutput struct {
	UpdatedAt time.Time `json:"updated_at"`
	Calls     []step    `json:"calls,omitempty"`
	CalledBy  []step    `json:"called_by,omitempty"`
}

var errNoMap = errors.New("the service map could not be read yet")

func addServiceTools(server *mcp.Server, m *servicemap.Map) {
	const source = " Measured from the real traffic of the last 24 hours: rarely used connections can be missing."
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_services",
		Description: "Lists the services of the clusters with their direct connections, those with the most dependents first." + source,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in servicesInput) (*mcp.CallToolResult, any, error) {
		connections, updated := m.Connections()
		if updated.IsZero() {
			return nil, servicesOutput{}, errNoMap
		}
		found := []service{}
		for _, s := range all(connections) {
			if (in.Cluster == "" || in.Cluster == s.Cluster) && (in.Namespace == "" || in.Namespace == s.Namespace) && strings.Contains(s.Name, in.Name) {
				found = append(found, describe(connections, s))
			}
		}
		slices.SortFunc(found, func(a, b service) int {
			return cmp.Or(cmp.Compare(b.Dependents, a.Dependents), cmp.Compare(a.Cluster, b.Cluster), cmp.Compare(a.Name, b.Name))
		})
		return nil, servicesOutput{updated, len(found), found[:min(limit(in.Limit), len(found))]}, nil
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_dependencies",
		Description: "Follows the connections of one service, to what it depends on and to what depends on it." + source,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in dependenciesInput) (*mcp.CallToolResult, any, error) {
		connections, updated := m.Connections()
		if updated.IsZero() {
			return nil, dependenciesOutput{}, errNoMap
		}
		if in.Direction != "" && in.Direction != "calls" && in.Direction != "called_by" {
			return nil, dependenciesOutput{}, fmt.Errorf("unknown direction %q", in.Direction)
		}
		found := slices.DeleteFunc(all(connections), func(s servicemap.Service) bool {
			return s.String() != in.Service || in.Cluster != "" && in.Cluster != s.Cluster
		})
		if len(found) != 1 {
			return nil, dependenciesOutput{}, fmt.Errorf("%d services match %q, want one: use namespace/name from get_services, and the cluster", len(found), in.Service)
		}
		depth := min(max(in.Depth, 1), 3)
		out := dependenciesOutput{UpdatedAt: updated}
		if in.Direction != "called_by" {
			out.Calls = steps(servicemap.Walk(connections, found[0], false, depth))
		}
		if in.Direction != "calls" {
			out.CalledBy = steps(servicemap.Walk(connections, found[0], true, depth))
		}
		return nil, out, nil
	})
}

func all(connections []servicemap.Connection) []servicemap.Service {
	var found []servicemap.Service
	for _, c := range connections {
		for _, s := range []servicemap.Service{c.Client, c.Server} {
			if !slices.Contains(found, s) {
				found = append(found, s)
			}
		}
	}
	return found
}

func describe(connections []servicemap.Connection, s servicemap.Service) service {
	d := service{Cluster: s.Cluster, Name: s.String(), Calls: []string{}, CalledBy: []string{}, Dependents: len(servicemap.Dependents(connections, s))}
	for _, c := range connections {
		if c.Client == s {
			d.Calls = append(d.Calls, c.Server.String())
		}
		if c.Server == s {
			d.CalledBy = append(d.CalledBy, c.Client.String())
			d.PerSecond += c.Calls
			d.Failed += c.Failed
		}
	}
	slices.Sort(d.Calls)
	slices.Sort(d.CalledBy)
	return d
}

func steps(walked []servicemap.Step) []step {
	var out []step
	for _, s := range walked {
		out = append(out, step{s.Client.String(), s.Server.String(), s.Depth, s.Calls, s.Failed})
	}
	return out
}
