package mcpserver

import (
	"testing"

	"github.com/nomatterz/always-on-labs/agent/internal/servicemap"
)

func TestUnreadMapIsNotAnEmptyMap(t *testing.T) {
	if res := call(t, "get_services", nil); !res.IsError {
		t.Error("got no error")
	}
}

func TestFailuresOfAllCallersAddUp(t *testing.T) {
	db := servicemap.Service{Cluster: "a", Namespace: "shop", Name: "db"}
	got := describe([]servicemap.Connection{
		{Client: servicemap.Service{Cluster: "a", Namespace: "shop", Name: "web"}, Server: db, Failed: 1},
		{Client: servicemap.Service{Cluster: "a", Namespace: "shop", Name: "cart"}, Server: db, Failed: 2},
	}, db)
	if got.Failed != 3 {
		t.Errorf("got %v, want 3", got.Failed)
	}
}
