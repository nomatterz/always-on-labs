package decision

import (
	"context"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

	"github.com/nomatterz/always-on-labs/lab-2/internal/usage"
)

// OpenAI decides with OpenAI's Decisions API, or another endpoint with the same format.
type OpenAI struct {
	client openai.Client
	model  string
	usage  *usage.Counter
}

// NewOpenAI returns a model at baseURL. It counts its requests in counter, which can be nil.
func NewOpenAI(baseURL, apiKey, model string, counter *usage.Counter) *OpenAI {
	client := openai.NewClient(option.WithBaseURL(baseURL), option.WithAPIKey(apiKey),
		option.WithMaxRetries(0)) // the decision queue retries, and counter must see each request
	return &OpenAI{client: client, model: model, usage: counter}
}

// Decide implements Model.
func (o *OpenAI) Decide(ctx context.Context, input string) (_ Answers, err error) {
	likely := map[string]float64{} // how likely a yes is
	tokens := 0
	ctx, end := traced(ctx, o.model, input)
	defer func() { end(likely, tokens, err) }()

	var ask []openai.DecisionNewParamsQuestionUnion
	for id, q := range questions {
		ask = append(ask, openai.DecisionNewParamsQuestionUnion{OfPredicate: &openai.DecisionNewParamsQuestionPredicate{
			Name: openai.String(id),
			Instructions: openai.DecisionNewParamsQuestionPredicateInstructionsUnion{
				OfString: openai.String(instructions + q.ask + " True: " + q.yes + " False: " + q.no),
			},
		}})
	}
	if err := o.usage.Request(ctx, o.model); err != nil {
		return Answers{}, err
	}
	resp, err := o.client.Decisions.New(ctx, openai.DecisionNewParams{
		Model: o.model, Input: openai.DecisionNewParamsInputUnion{OfString: openai.String(input)}, Questions: ask,
	})
	if err != nil {
		return Answers{}, err
	}
	tokens = int(resp.Usage.InputTokens)
	o.usage.Tokens(o.model, tokens, int(resp.Usage.OutputTokens))
	for _, a := range resp.Answers {
		if a.Type == "predicate" && a.JSON.Probability.Valid() { // else the model refused to answer
			likely[a.Name] = a.Probability
		}
	}
	return newAnswers(likely)
}
