package decision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/shared"

	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
)

// Chat decides with any OpenAI-compatible chat model.
type Chat struct {
	client openai.Client
	model  string
	usage  *usage.Counter
}

func NewChat(client openai.Client, model string, usage *usage.Counter) *Chat {
	return &Chat{client, model, usage}
}

func (c *Chat) Decide(ctx context.Context, input string) (_ Answers, err error) {
	var yes map[string]bool
	tokens := 0
	ctx, end := traced(ctx, c.model, input)
	defer func() { end(yes, tokens, err) }()

	system := instructions + "Answer every question.\n"
	properties := map[string]any{}
	for id, q := range questions {
		system += fmt.Sprintf("%s: %s true: %s false: %s\n", id, q.ask, q.yes, q.no)
		properties[id] = map[string]any{"type": "boolean"}
	}

	if err := c.usage.Request(ctx, c.model); err != nil {
		return Answers{}, err
	}
	resp, err := c.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    c.model,
		Messages: []openai.ChatCompletionMessageParamUnion{openai.SystemMessage(system), openai.UserMessage(input)},
		ResponseFormat: openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{
				JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:   "answers",
					Strict: openai.Bool(true),
					Schema: map[string]any{
						"type":                 "object",
						"properties":           properties,
						"required":             slices.Sorted(maps.Keys(properties)),
						"additionalProperties": false,
					},
				},
			},
		},
	})
	if err != nil {
		return Answers{}, err
	}
	tokens = int(resp.Usage.PromptTokens)
	c.usage.Tokens(c.model, tokens, int(resp.Usage.CompletionTokens))
	if len(resp.Choices) == 0 {
		return Answers{}, errors.New("model returned no choices")
	}

	if err := json.Unmarshal([]byte(resp.Choices[0].Message.Content), &yes); err != nil {
		return Answers{}, fmt.Errorf("parse answers: %w", err)
	}
	return answers(yes)
}
