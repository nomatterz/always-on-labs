// Package beyla reads the service map that Beyla measures, from a Prometheus API
// such as that of VictoriaMetrics.
package beyla

import (
	"context"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/api"
	prom "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"

	"github.com/nomatterz/always-on-labs/agent/internal/servicemap"
)

const (
	labels = "client_k8s_cluster_name, client_k8s_namespace_name, client, server_k8s_namespace_name, server"

	// A call can be reported twice, by the caller's side and by the other one, with
	// different connection types. Several nodes can report parts of it.
	query = "max by (" + labels + ") (sum by (" + labels + ", connection_type) (%s))"

	// A day, because a broken service makes no calls but must stay on the map.
	//
	// shortcut: the map forgets what the metrics store forgets, keep it here or in x-ray if that store loses data too often.
	known  = "last_over_time(traces_service_graph_request_total[24h])"
	calls  = "rate(traces_service_graph_request_total[5m])"
	failed = "rate(traces_service_graph_request_failed_total[5m])"
)

// Source returns a source that reads from the Prometheus API at url.
func Source(url string) (servicemap.Source, error) {
	client, err := api.NewClient(api.Config{Address: url})
	if err != nil {
		return nil, err
	}
	db := prom.NewAPI(client)
	return func(ctx context.Context) ([]servicemap.Connection, error) { return read(ctx, db) }, nil
}

func read(ctx context.Context, db prom.API) ([]servicemap.Connection, error) {
	found := map[[2]servicemap.Service]*servicemap.Connection{}
	for _, metric := range []string{known, calls, failed} {
		value, _, _, err := db.Query(ctx, fmt.Sprintf(query, metric), time.Now())
		if err != nil {
			return nil, err
		}
		vector, ok := value.(model.Vector)
		if !ok {
			return nil, fmt.Errorf("got a %s instead of a vector", value.Type())
		}
		for _, sample := range vector {
			c := connection(sample.Metric)
			key := [2]servicemap.Service{c.Client, c.Server}
			switch {
			case metric == known && workloads(c):
				found[key] = &c
			case found[key] == nil:
			case metric == calls:
				found[key].Calls = float64(sample.Value)
			case metric == failed:
				found[key].Failed = float64(sample.Value)
			}
		}
	}
	connections := make([]servicemap.Connection, 0, len(found))
	for _, c := range found {
		connections = append(connections, *c)
	}
	return connections, nil
}

func connection(l model.Metric) servicemap.Connection {
	cluster := string(l["client_k8s_cluster_name"])
	return servicemap.Connection{
		Client: servicemap.Service{Cluster: cluster, Namespace: string(l["client_k8s_namespace_name"]), Name: string(l["client"])},
		Server: servicemap.Service{Cluster: cluster, Namespace: string(l["server_k8s_namespace_name"]), Name: string(l["server"])},
	}
}

// workloads tells whether both ends are in the cluster, and not for example addresses.
func workloads(c servicemap.Connection) bool {
	return c.Client != c.Server && c.Client.Namespace != "" && c.Server.Namespace != ""
}
