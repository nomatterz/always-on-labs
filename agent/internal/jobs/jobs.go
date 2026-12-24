// Package jobs hands the work of the reasoning model from the watcher to a reasoner in
// a sandbox. The reasoner asks the watcher for a job over HTTP and sends back the
// result, so nothing has to reach the reasoner, which can be asleep.
package jobs

import (
	"encoding/json"
	"time"

	"go.opentelemetry.io/otel/propagation"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

const (
	nextPath, progressPath, resultPath = "/jobs/next/", "/jobs/progress/", "/jobs/result/" // and the lane of the sandbox

	// ToolsPath is where the watcher serves what it knows, over MCP.
	ToolsPath = "/jobs/mcp"

	laneArg = "--lane=" // flag of the reasoner

	pollTime  = 20 * time.Second // how long the watcher keeps a request for a job open
	maxResult = 1 << 20
)

// Kinds of jobs. Each investigation and each reflection gets a sandbox of its own, and the chat one
// that sleeps between the questions.
const (
	investigation = "investigation"
	reflection    = "reflection"
	chat          = "chat"
)

// job is to answer Chat, to investigate a record or to reflect.
type job struct {
	ID       int64
	Deadline time.Time
	Trace    propagation.MapCarrier // the step of the watcher that it belongs to
	Usage    map[string]usage.Model // so that the reasoner keeps the limits, also after a restart

	Chat     []string `json:",omitempty"`
	Clusters []string `json:",omitempty"` // that the chat is about

	Record  *store.Sent            `json:",omitempty"`
	Reflect *store.ReflectionInput `json:",omitempty"`
}

// progress is what a chat has so far. For other jobs it only asks whether they are still wanted.
type progress struct {
	ID             int64
	Text, ToolCall string `json:",omitempty"`
}

type result struct {
	ID            int64
	Value         json.RawMessage        `json:",omitempty"` // a store.Finding or store.Reflection
	Error         string                 `json:",omitempty"`
	Before, After map[string]usage.Model // what the reasoner counted since its last result
}
