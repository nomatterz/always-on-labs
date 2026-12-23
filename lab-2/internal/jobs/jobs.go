// Package jobs hands the work of the reasoning model from the watcher to a reasoner in
// a sandbox. The reasoner asks the watcher for a job over HTTP and sends back the
// result, so nothing has to reach the reasoner, which can be asleep.
package jobs

import (
	"context"
	"encoding/json"
	"time"

	"go.opentelemetry.io/otel/propagation"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
)

const (
	nextPath, resultPath = "/jobs/next", "/jobs/result"

	pollTime  = 20 * time.Second // how long the watcher keeps a request for a job open
	maxResult = 1 << 20
)

// job is to investigate a record or, without one, to reflect on issues.
type job struct {
	ID       int64
	Deadline time.Time
	Trace    propagation.MapCarrier // the step of the watcher that it belongs to
	Usage    map[string]usage.Model // so that the reasoner keeps the limits, also after a restart

	Record                       *store.Record `json:",omitempty"`
	Facts, Earlier, Dependencies []string      `json:",omitempty"` // of the record, whose JSON for the web page leaves them out

	Issues []store.Issue `json:",omitempty"`
	Notes  []store.Note  `json:",omitempty"`
}

type result struct {
	ID    int64
	Value json.RawMessage `json:",omitempty"` // a store.Finding or store.Reflection
	Error string          `json:",omitempty"`
	Usage map[string]usage.Model
}

// Sandbox runs the reasoner only while there is work. Both calls can be repeated.
type Sandbox interface {
	Resume(context.Context) error
	Suspend(context.Context) error
}
