package servicemap

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Facts describe the place of one service on the map to a model. Lists have at
// most maxLinks entries, those with the most failures first.
type Facts struct {
	Service        string `json:"service"`
	Calls          []Link `json:"calls,omitempty"`
	CalledBy       []Link `json:"called_by,omitempty"`
	DependentCount int    `json:"dependent_count" jsonschema:"services that depend on it, directly or through others"`
	Dependents     []Link `json:"dependents,omitempty" jsonschema:"those services, with the calls that they receive themselves"`
}

// Link is a service with the calls on one connection, or all calls to it.
type Link struct {
	Service       string  `json:"service"`
	PerSecond     float64 `json:"calls_per_second"`
	FailedPercent int     `json:"failed_percent"`
}

const maxLinks = 20

// generated matches the parts that Kubernetes adds to the name of a workload.
var generated = regexp.MustCompile(`^(\d+|[bcdfghjklmnpqrstvwxz2456789]{5,10})$`)

// Find returns the service that a workload or pod belongs to, or nil if it is not on the map.
func (m *Map) Find(cluster, namespace, name string) *Service {
	connections, _ := m.Connections()
	return find(connections, Service{cluster, namespace, name})
}

func find(connections []Connection, s Service) *Service {
	for !slices.ContainsFunc(connections, func(c Connection) bool { return c.Client == s || c.Server == s }) {
		i := strings.LastIndex(s.Name, "-")
		if i < 0 || !generated.MatchString(s.Name[i+1:]) {
			return nil
		}
		s.Name = s.Name[:i]
	}
	return &s
}

// About returns the facts about the service that a workload or pod belongs to, or
// nil if it is not on the map.
func (m *Map) About(cluster, namespace, name string) *Facts {
	connections, _ := m.Connections()
	found := find(connections, Service{cluster, namespace, name})
	if found == nil {
		return nil
	}
	s := *found
	f := Facts{Service: s.String()}
	received := map[Service]Connection{} // all calls to a service
	for _, c := range connections {
		sum := received[c.Server]
		received[c.Server] = Connection{Calls: sum.Calls + c.Calls, Failed: sum.Failed + c.Failed}
		if c.Client == s {
			f.Calls = append(f.Calls, link(c.Server, c))
		}
		if c.Server == s {
			f.CalledBy = append(f.CalledBy, link(c.Client, c))
		}
	}
	dependents := Dependents(connections, s)
	for _, d := range dependents {
		f.Dependents = append(f.Dependents, link(d, received[d]))
	}
	f.DependentCount = len(dependents)
	f.Calls, f.CalledBy, f.Dependents = worst(f.Calls), worst(f.CalledBy), worst(f.Dependents)
	return &f
}

func link(s Service, c Connection) Link {
	l := Link{Service: s.String(), PerSecond: math.Round(c.Calls*100) / 100}
	if c.Calls > 0 {
		l.FailedPercent = int(math.Round(min(1, c.Failed/c.Calls) * 100))
	}
	return l
}

func worst(links []Link) []Link {
	slices.SortFunc(links, func(a, b Link) int {
		return cmp.Or(b.FailedPercent-a.FailedPercent, cmp.Compare(b.PerSecond, a.PerSecond), cmp.Compare(a.Service, b.Service))
	})
	return links[:min(maxLinks, len(links))]
}
