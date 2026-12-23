package reasoning

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3/option"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/genai"

	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

// newModel uses ADK's own Gemini client for Gemini, because its OpenAI one
// drops the thought signatures that Gemini requires with tool calls.
func newModel(ctx context.Context, c Config) (model.LLM, error) {
	var m model.LLM
	var err error
	switch c.Provider {
	case "gemini":
		m, err = gemini.NewModel(ctx, c.Model, &genai.ClientConfig{APIKey: c.APIKey, Backend: genai.BackendGeminiAPI})
	case "openai":
		m, err = openaimodel.NewModel(ctx, c.Model, &openaimodel.ClientConfig{
			BaseURL: c.BaseURL, API: openaimodel.APIChatCompletions,
			// Not as APIKey: if that is empty, ADK sends OPENAI_API_KEY, whatever the endpoint.
			Options: []option.RequestOption{option.WithAPIKey(c.APIKey), option.WithMiddleware(countRetries(c.Usage, c.Model))},
		})
	default:
		return nil, fmt.Errorf("unknown LLM provider %q", c.Provider)
	}
	if err != nil {
		return nil, err
	}
	return counted{m, c.Usage}, nil
}

// counted is a model whose requests and tokens are counted and kept within our limits.
type counted struct {
	model.LLM
	usage *usage.Counter // can be nil
}

func (c counted) GenerateContent(ctx context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		if err := c.usage.Request(ctx, c.Name()); err != nil {
			yield(nil, err)
			return
		}
		for resp, err := range c.LLM.GenerateContent(ctx, req, stream) {
			if resp != nil && !resp.Partial && resp.UsageMetadata != nil {
				countTokens(c.usage, c.Name(), resp.UsageMetadata)
			}
			if apiErr, ok := errors.AsType[genai.APIError](err); ok {
				message, _, _ := strings.Cut(apiErr.Message, "\n")
				err = &modelError{StatusCode: apiErr.Code, message: strings.TrimSpace(message)}
			}
			if !yield(resp, err) {
				return
			}
		}
	}
}

// GetGoogleLLMVariant tells ADK which API it is, for the traces.
func (c counted) GetGoogleLLMVariant() genai.Backend {
	if g, ok := c.LLM.(interface{ GetGoogleLLMVariant() genai.Backend }); ok {
		return g.GetGoogleLLMVariant()
	}
	return genai.BackendUnspecified
}

// modelError is an error of the Gemini API without its details, which are a page long.
type modelError struct {
	StatusCode int // Temporal's plugin for ADK reads this field to tell whether to try again
	message    string
}

func (e *modelError) Error() string {
	return fmt.Sprintf("model error %d: %s", e.StatusCode, e.message)
}

func countTokens(counter *usage.Counter, name string, u *genai.GenerateContentResponseUsageMetadata) {
	counter.Tokens(name, int(u.PromptTokenCount), int(u.TotalTokenCount-u.PromptTokenCount))
}

// countRetries counts the requests that the OpenAI client repeats by itself. The first
// one is counted before the client is called.
func countRetries(counter *usage.Counter, model string) option.Middleware {
	return func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		if req.Header.Get("X-Stainless-Retry-Count") != "0" {
			if err := counter.Request(req.Context(), model); err != nil {
				return nil, err
			}
		}
		return next(req)
	}
}
