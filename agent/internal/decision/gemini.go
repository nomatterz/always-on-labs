package decision

import (
	"context"
	"errors"

	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/decisions"
	"google.golang.org/genai/interactions/models/operations"

	"github.com/nomatterz/always-on-labs/agent/internal/usage"
)

// Gemini decides with Google's Decisions API.
type Gemini struct {
	client *genai.Client
	model  string
	usage  *usage.Counter
}

// NewGemini returns a model that counts its requests in counter, which can be nil.
func NewGemini(ctx context.Context, apiKey, model string, counter *usage.Counter) (*Gemini, error) {
	if apiKey == "" {
		return nil, errors.New("GEMINI_API_KEY is not set")
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:      apiKey,
		Backend:     genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{APIVersion: "v1beta"},
	})
	if err != nil {
		return nil, err
	}
	return &Gemini{client: client, model: model, usage: counter}, nil
}

// Decide implements Model.
func (g *Gemini) Decide(ctx context.Context, input string) (_ Answers, err error) {
	likely := map[string]float64{} // how likely a yes is
	tokens := 0
	ctx, end := traced(ctx, g.model, input)
	defer func() { end(likely, tokens, err) }()

	ask := map[string]decisions.Question{}
	for id, q := range questions {
		ask[id] = decisions.NewQuestion(decisions.NoulQuestion{ // yes or no
			Instructions: decisions.NewNoulQuestionInstructions(instructions + q.ask),
			Criteria:     &decisions.NoulCriteria{TrueDescription: &q.yes, FalseDescription: &q.no},
		})
	}
	if err := g.usage.Request(ctx, g.model); err != nil {
		return Answers{}, err
	}
	resp, err := g.client.Decisions.Create(ctx, operations.CreateDecisionRequest{
		Body: decisions.CreateDecisionRequest{Model: g.model, Input: decisions.NewInput(input), Questions: ask},
	})
	if err != nil {
		return Answers{}, err
	}

	if u := resp.CreateDecisionResponse.GetUsage(); u != nil && u.TotalInputTokens != nil && u.TotalTokens != nil {
		tokens = int(*u.TotalInputTokens)
		g.usage.Tokens(g.model, tokens, int(*u.TotalTokens)-tokens)
	}
	for id, a := range resp.CreateDecisionResponse.GetAnswers() {
		if a.NoulAnswer != nil {
			likely[id] = a.NoulAnswer.Noul
		}
	}
	return newAnswers(likely)
}
