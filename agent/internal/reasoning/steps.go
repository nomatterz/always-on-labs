package reasoning

import (
	"context"
	"time"

	"go.temporal.io/googleadk"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
)

// Steps makes the calls of the workflows that InWorkflow is used in. It is for one worker.
func (r *Reasoner) Steps() (worker.Plugin, error) { return googleadk.NewPlugin(r.steps()) }

func (r *Reasoner) steps() googleadk.Config {
	c := googleadk.Config{Models: map[string]googleadk.ModelFactory{}, MCPToolsets: map[string]googleadk.MCPFactory{}}
	for _, m := range []model.LLM{r.model, r.reflectionModel} {
		if m != nil {
			c.Models[m.Name()] = func(context.Context, string) (model.LLM, error) { return m, nil }
		}
	}
	for name, tools := range r.toolsets() {
		if *tools != nil {
			c.MCPToolsets[name] = func(context.Context) (tool.Toolset, error) { return shared{*tools}, nil }
		}
	}
	return c
}

// shared is a toolset that others go on using when a worker ends. It hides Close, which the worker
// would call.
type shared struct{ tool.Toolset }

// toolsets are those of investigations and reflections.
func (r *Reasoner) toolsets() map[string]*tool.Toolset {
	return map[string]*tool.Toolset{"kubernetes": &r.kubernetes, "github": &r.github, "tempo": &r.tempo, "x-ray": &r.xray}
}

// InWorkflow returns a Reasoner for one run of a Temporal workflow, and the context for it.
// ADK decides in the workflow what to do next, and each call of a model or a tool is a step
// that Temporal runs with Steps and keeps the result of. If the program stops, the workflow
// runs again from the start, gets the results of the finished steps, and goes on after them.
func (r *Reasoner) InWorkflow(ctx workflow.Context) (*Reasoner, context.Context) {
	w := *r
	w.model = inWorkflow(r.model)
	if r.reflectionModel != nil {
		w.reflectionModel = inWorkflow(r.reflectionModel)
	}
	for name, tools := range w.toolsets() {
		if *tools != nil {
			*tools = &listedOnce{Toolset: googleadk.NewMCPToolset(googleadk.MCPToolsetOptions{
				Name: name,
				ActivityOptions: workflow.ActivityOptions{
					Summary:             name,
					StartToCloseTimeout: time.Minute,
					RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 2 * time.Second, MaximumInterval: 10 * time.Second, MaximumAttempts: 3},
				},
			})}
		}
	}
	return &w, googleadk.NewContext(ctx)
}

// modelInWorkflow adds what ADK asks of models since version 2.9 to the plugin's one.
type modelInWorkflow struct {
	*googleadk.TemporalModel
	capabilities model.Capabilities
}

func (m modelInWorkflow) Capabilities() model.Capabilities { return m.capabilities }

func inWorkflow(m model.LLM) model.LLM {
	return modelInWorkflow{googleadk.NewModel(m.Name(), googleadk.WithModelActivityOptions(workflow.ActivityOptions{
		StartToCloseTimeout: 3 * time.Minute, // with the wait for our limit per minute
		// Without a last attempt: a model that is down or out of quota only delays the
		// workflow, until that times out.
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: 10 * time.Second, MaximumInterval: 5 * time.Minute},
	})), m.Capabilities()}
}

// listedOnce asks the server only once which tools it has, and not before each model call.
type listedOnce struct {
	tool.Toolset
	listed bool
	tools  []tool.Tool
	err    error
}

func (l *listedOnce) Tools(ctx agent.ReadonlyContext) ([]tool.Tool, error) {
	if !l.listed {
		l.tools, l.err = l.Toolset.Tools(ctx)
		l.listed = true
	}
	return l.tools, l.err
}
