package servicemap

import (
	"context"
	"testing"
)

func TestPodOfDeploymentIsFoundOnMap(t *testing.T) {
	expectService(t, "shop/cart", "cart-74cbccc8d8-x9tjv")
}

func TestPodOfStatefulSetIsFoundOnMap(t *testing.T) {
	expectService(t, "shop/db", "db-0")
}

func TestServiceWithLongerNameIsNotMistaken(t *testing.T) {
	if got := about(t, shop, "web-proxy-7884c5d44-2n8cm"); got != nil {
		t.Errorf("got %+v, want nothing for a service that is not on the map", got)
	}
}

func TestFactsShowFailuresOfDependents(t *testing.T) {
	got := about(t, []Connection{
		{Client: service("user"), Server: service("web"), Calls: 4, Failed: 1},
		{Client: service("web"), Server: service("db")},
	}, "db-0")
	if got.Dependents[0] != (Link{"shop/web", 4, 25}) {
		t.Errorf("got %+v, want 25%% failures at web first", got.Dependents)
	}
}

func expectService(t *testing.T, want, pod string) {
	t.Helper()
	if got := about(t, shop, pod); got == nil || got.Service != want {
		t.Errorf("got %+v, want %s", got, want)
	}
}

func about(t *testing.T, connections []Connection, name string) *Facts {
	t.Helper()
	m := New(func(context.Context) ([]Connection, error) { return connections, nil }, nil)
	if err := m.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return m.About("a", "shop", name)
}
