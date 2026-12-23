package reasoning

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

// toolCalls keeps the tool calls of a task within its limit and its clusters, and
// notes them in finding.
type toolCalls struct {
	task  task
	limit int

	mu       sync.Mutex // the model can call tools in parallel
	made     int
	searches int // of saved results, which do not count until there are as many as limit
	finding  *store.Finding
}

// before is an llmagent.BeforeToolCallback. What it returns, if anything, replaces the
// result of the tool.
func (c *toolCalls) before(_ agent.Context, called tool.Tool, args map[string]any) (map[string]any, error) {
	if c.task.submit != nil && called.Name() == c.task.submit.Name() {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	counter := &c.made
	if called.Name() == readResult && c.searches < c.limit {
		counter = &c.searches
	}
	if *counter >= c.limit {
		c.finding.LimitReached = true
		return map[string]any{"error": "Tool call limit reached. Answer now with what you know."}, nil
	}
	prefix, _, _ := strings.Cut(called.Name(), "_")
	if c.task.memoryTools == nil && !slices.Contains([]string{githubPrefix, tempoPrefix, xrayPrefix, agentPrefix}, prefix) {
		name, _ := args["context"].(string)
		if len(c.task.clusters) == 1 {
			args["context"] = c.task.clusters[0]
		} else if !slices.Contains(c.task.clusters, name) { // the model must not reach other clusters
			return map[string]any{"error": "Set context to one of: " + strings.Join(c.task.clusters, ", ")}, nil
		}
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	call := called.Name() + " " + string(encoded)
	*counter++
	c.finding.ToolCalls = append(c.finding.ToolCalls, call)
	if c.task.progress != nil {
		c.task.progress("", call)
	}
	return nil, nil
}

// unavailable returns a function that notes, once, why the tools of a server are missing.
func (c *toolCalls) unavailable(server string) func(error) {
	return func(err error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if note := server + " tools are not available: " + err.Error(); !slices.Contains(c.finding.ToolCalls, note) {
			c.finding.ToolCalls = append(c.finding.ToolCalls, note)
		}
	}
}

// inProcess connects to an MCP server in this program.
type inProcess struct{ server *mcp.Server }

func (p inProcess) Connect(ctx context.Context) (mcp.Connection, error) {
	client, server := mcp.NewInMemoryTransports()
	if _, err := p.server.Connect(context.WithoutCancel(ctx), server, nil); err != nil {
		return nil, err
	}
	return client.Connect(ctx)
}

// optional is a toolset that is left out while its server fails, for example
// because the token expired.
type optional struct {
	tool.Toolset
	failed func(error)
}

func (o optional) Tools(ctx agent.ReadonlyContext) ([]tool.Tool, error) {
	tools, err := o.Toolset.Tools(ctx)
	if err != nil {
		o.failed(err)
		return nil, nil
	}
	return tools, nil
}
