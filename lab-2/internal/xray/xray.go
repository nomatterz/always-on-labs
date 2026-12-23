// Package xray saves, reads and deletes entries of the memory server x-ray.
package xray

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Client is the memory of one tenant. An entry has a project and a name, in which
// characters that x-ray does not allow are replaced.
type Client struct {
	url    string
	client *http.Client
}

// New returns the memory behind url, the MCP endpoint of a tenant.
func New(url, token string) *Client {
	return &Client{url: url, client: &http.Client{Transport: bearer(token)}}
}

type bearer string

func (token bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(token))
	return http.DefaultTransport.RoundTrip(r)
}

// Save replaces the entry with the same project and name.
func (c *Client) Save(ctx context.Context, project, name, title, text string) error {
	return c.call(ctx, "remember", map[string]any{"project": valid(project), "name": valid(name), "title": title, "description": "Facts from the cluster", "text": text}, nil)
}

// Read returns the text of an entry, which is empty if there is none.
func (c *Client) Read(ctx context.Context, project, name string) (string, error) {
	var node struct{ Content string }
	err := c.call(ctx, "get_graph_node", map[string]any{"qn": c.address(project, name)}, &node)
	if err != nil && strings.Contains(err.Error(), "node not found") {
		err = nil
	}
	return node.Content, err
}

// Forget deletes an entry, which must exist.
func (c *Client) Forget(ctx context.Context, project, name string) error {
	return c.call(ctx, "forget", map[string]any{"qn": c.address(project, name)}, nil)
}

// address is how x-ray calls an entry.
func (c *Client) address(project, name string) string {
	tenant := c.url[strings.LastIndex(c.url, "/")+1:]
	return "mem." + tenant + "//memory/" + valid(project) + "/" + valid(name) + ".md::" + valid(name)
}

var invalid = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func valid(name string) string { return invalid.ReplaceAllString(name, "_") }

// call decodes the result of a tool into out, unless that is nil.
func (c *Client) call(ctx context.Context, tool string, args map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "triage-agent"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: c.url, HTTPClient: c.client, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err
	}
	var text string
	for _, content := range result.Content {
		if t, ok := content.(*mcp.TextContent); ok {
			text += t.Text
		}
	}
	if result.IsError {
		return errors.New(cmp.Or(text, tool+" failed"))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(text), out)
}
