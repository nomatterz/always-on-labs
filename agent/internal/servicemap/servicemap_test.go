package servicemap

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// shop calls in a chain, and back from the end to the start.
var shop = []Connection{
	{Client: service("web"), Server: service("cart")},
	{Client: service("cart"), Server: service("db")},
	{Client: service("db"), Server: service("web")},
}

func service(name string) Service { return Service{"a", "shop", name} }

func TestIndirectDependentsCount(t *testing.T) {
	if got := Dependents(shop[:2], service("db")); len(got) != 2 {
		t.Errorf("got %v, want 2 services", got)
	}
}

func TestServiceDoesNotDependOnItselfInCircle(t *testing.T) {
	if got := Dependents(shop, service("db")); len(got) != 2 {
		t.Errorf("got %v, want 2 services", got)
	}
}

func TestWalkStopsAtDepth(t *testing.T) {
	if got := Walk(shop, service("web"), false, 1); len(got) != 1 {
		t.Errorf("got %v, want only the connection to cart", got)
	}
}

func TestIgnoredServicesAreLeftOut(t *testing.T) {
	m := New(func(context.Context) ([]Connection, error) { return slices.Clone(shop), nil }, []string{"shop/db"})
	if err := m.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Connections(); len(got) != 1 {
		t.Errorf("got %v, want only the connection from web to cart", got)
	}
}

func TestFailedRefreshKeepsLastMap(t *testing.T) {
	var fail error
	m := New(func(context.Context) ([]Connection, error) { return slices.Clone(shop), fail }, nil)
	if err := m.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	fail = errors.New("down")
	if err := m.refresh(t.Context()); err == nil {
		t.Fatal("got no error")
	}
	if got, _ := m.Connections(); len(got) != len(shop) {
		t.Errorf("got %v, want the connections from before", got)
	}
}
