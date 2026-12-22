package reasoning

import (
	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
)

// submitTool returns a tool with which the model submits its result as a T. accept
// returns what is wrong with it, for the model to correct, or "" if it takes it.
func submitTool[T any](name, description string, accept func(T) (problem string)) (tool.Tool, error) {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		return nil, err
	}
	schema.AdditionalProperties = nil // a field too many is not worth another model call
	return functiontool.New(functiontool.Config{Name: name, Description: description, InputSchema: schema},
		func(_ agent.Context, got T) (map[string]any, error) {
			if problem := accept(got); problem != "" {
				return map[string]any{"error": problem}, nil
			}
			return map[string]any{"status": "ok"}, nil
		})
}
