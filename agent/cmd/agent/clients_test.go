package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestWatchesAllContextsByDefault(t *testing.T) {
	clients, err := newClients(writeKubeconfig(t), "", zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(clients)); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("got %v, want [a b]", got)
	}
}

func TestWatchesOnlyNamedContexts(t *testing.T) {
	clients, err := newClients(writeKubeconfig(t), "b", zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(clients)); !slices.Equal(got, []string{"b"}) {
		t.Errorf("got %v, want [b]", got)
	}
}

func TestRejectsUnknownContext(t *testing.T) {
	if _, err := newClients(writeKubeconfig(t), "a,missing", zerolog.Nop()); err == nil {
		t.Error("got no error for an unknown context")
	}
}

func TestRejectsEmptyContextName(t *testing.T) {
	if _, err := newClients(writeKubeconfig(t), "b,", zerolog.Nop()); err == nil {
		t.Error("got no error for an empty context name")
	}
}

func TestLogsUnreachableCluster(t *testing.T) {
	var out bytes.Buffer
	clients, err := newClients(writeKubeconfig(t), "b", zerolog.New(&out))
	if err != nil {
		t.Fatal(err)
	}
	clients["b"].Discovery().ServerVersion() // nothing listens there
	if !strings.Contains(out.String(), `"cluster":"b"`) {
		t.Errorf("cluster b is not in the log: %q", out.String())
	}
}

// writeKubeconfig returns the path of a kubeconfig with contexts a (current) and b.
func writeKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	err := os.WriteFile(path, []byte(`
apiVersion: v1
kind: Config
clusters:
- {name: c, cluster: {server: "https://127.0.0.1:1"}}
contexts:
- {name: a, context: {cluster: c}}
- {name: b, context: {cluster: c}}
current-context: a
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
