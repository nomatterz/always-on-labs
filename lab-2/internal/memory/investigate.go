package memory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/lab-2/internal/lookup"
	"github.com/nomatterz/always-on-labs/lab-2/internal/pipeline"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
)

const maxEarlier = 5 // earlier issues that an investigation is told about

// Investigate returns next, told what is known about the workload: facts, earlier
// issues, and those of the services that it calls. The issue under investigation is
// among issues, and is not an earlier one.
func (m *Memory) Investigate(next pipeline.InvestigateFunc, issues func() []store.Issue) pipeline.InvestigateFunc {
	return func(ctx context.Context, r store.Record) (store.Finding, error) {
		var apiVersion string
		if len(r.Warnings) > 0 {
			apiVersion = r.Warnings[0].APIVersion
		}
		r.Facts = m.lookUp(ctx, r.Resource, apiVersion)

		m.mu.Lock()
		if known := m.services[servicemap.Service{Cluster: r.Cluster, Namespace: r.Namespace, Name: r.Resource.Workload()}]; known != "" {
			r.Facts = append(r.Facts, known)
		}
		m.mu.Unlock()
		if err := m.loadList(ctx, r.Cluster); err != nil {
			m.log.Warn().Err(err).Msg("cannot read the list of issues, investigating without it")
		}
		r.Dependencies = m.dependencies(ctx, r)

		earlier := m.issuesOf(r.Cluster, resourceName(r.Resource))
		for _, i := range issues() {
			i = m.continued(i)
			earlier = slices.DeleteFunc(earlier, func(e Entry) bool { return e.Cluster == i.Cluster && e.name() == issueName(i) })
		}
		r.Earlier = m.patternsOf(r.Cluster, resourceName(r.Resource))
		for _, e := range earlier[:min(maxEarlier, len(earlier))] {
			text, err := m.factsOf(ctx, e)
			if err != nil {
				m.log.Warn().Err(err).Msg("cannot read the memory, investigating without it")
				break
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
		deployment, deploymentErr := lookup.Deployment(ctx, client, res.Namespace, res.Workload())
		facts, err = append(facts, deployment...), errors.Join(err, deploymentErr)
	}
	if err != nil {
		m.log.Warn().Err(err).Str("issue", issueTitle(res)).Msg("cannot look up all facts")
	}
	return facts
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
		text, err := m.factsOf(ctx, issues[0])
		if err != nil {
			m.log.Warn().Err(err).Msg("cannot read the memory, investigating without it")
			return found
		}
		found = append(found, text)
	}
	return found
}
