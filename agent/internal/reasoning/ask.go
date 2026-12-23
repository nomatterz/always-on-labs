package reasoning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
	"github.com/nomatterz/always-on-labs/agent/internal/tracing"
)

// task is something to think about.
type task struct {
	name, session      string // of the trace; those of the same session are shown together
	clusters           []string
	instruction, input string

	// If set, the task is done once submitted returns what the model submitted. An answer
	// in plain text is taken too, unless mustSubmit is set.
	submit     tool.Tool
	submitted  func() string
	mustSubmit bool

	model       model.LLM   // instead of that of the Reasoner; can be nil
	memoryTools []tool.Tool // if set, the model only gets these, and can search the memory

	// If set, as for Answer.
	agentTools tool.Toolset
	progress   func(text, toolCall string)
}

// ask runs the model with tools that only see the clusters of t, until it has an answer.
func (r *Reasoner) ask(ctx context.Context, t task) (f store.Finding, err error) {
	ctx, end := tracing.Start(ctx, tracing.Agent, t.name, t.session, t.input)
	defer func() { end(f.Text, err) }()
	dir, err := os.MkdirTemp("", "tool-results-")
	if err != nil {
		return store.Finding{}, err
	}
	defer os.RemoveAll(dir)
	a, err := r.newAgent(t, &f, dir)
	if err != nil {
		return store.Finding{}, err
	}
	run, err := runner.NewInMemory(appName, a)
	if err != nil {
		return store.Finding{}, err
	}

	config := agent.RunConfig{MaxLLMCalls: r.maxModelCalls + r.maxToolCalls} // newAgent has the exact limit
	if t.progress != nil {
		config.StreamingMode = agent.StreamingModeSSE
	}
	var draft string
	msg := genai.NewContentFromText(t.input, genai.RoleUser)
	for event, err := range run.Run(ctx, userID, t.session, msg, config) {
		if errors.Is(err, agent.ErrLLMCallsLimitExceeded) {
			f.LimitReached = true
			break
		}
		if apiErr, ok := errors.AsType[genai.APIError](err); ok { // its full text is a page long
			message, _, _ := strings.Cut(apiErr.Message, "\n")
			return store.Finding{}, fmt.Errorf("model error %d: %s", apiErr.Code, strings.TrimSpace(message))
		}
		if err != nil {
			return store.Finding{}, err
		}
		if event.Partial {
			if s := text(event.Content); s != "" {
				draft += s
				t.progress(draft, "")
			}
			continue
		}
		draft = ""
		if s := strings.TrimSpace(text(event.Content)); s != "" {
			f.Text = s
		}
		if t.submit != nil {
			if s := t.submitted(); s != "" {
				f.Text = s
				return f, nil
			}
		}
	}
	if t.mustSubmit {
		return store.Finding{}, errors.New("model stopped without submitting a result")
	}
	if f.Text == "" && !f.LimitReached {
		return store.Finding{}, errors.New("model gave no answer")
	}
	return f, nil
}

// newAgent returns an agent for t that notes its tool calls in f and saves large tool
// results in dir.
func (r *Reasoner) newAgent(t task, f *store.Finding, dir string) (agent.Agent, error) {
	calls := &toolCalls{task: t, limit: r.maxToolCalls, finding: f}
	large := &offloaded{limit: r.maxToolResult, dir: dir}
	read, err := large.readTool()
	if err != nil {
		return nil, err
	}
	toolsets := []tool.Toolset{r.kubernetes}
	tools := []tool.Tool{read}
	if t.submit != nil {
		tools = append(tools, t.submit)
	}
	if t.agentTools != nil {
		// These list the whole cluster: tens of thousands of tokens, sent again at each step,
		// and old events that look current. Our own tools know what is over.
		toolsets[0] = tool.FilterToolset(r.kubernetes, func(_ agent.ReadonlyContext, listed tool.Tool) bool {
			return listed.Name() != "events_list" && listed.Name() != "pods_list"
		})
		toolsets = append(toolsets, t.agentTools)
	}
	if r.github != nil {
		toolsets = append(toolsets, optional{r.github, calls.unavailable("GitHub")})
	}
	if r.tempo != nil {
		toolsets = append(toolsets, optional{r.tempo, calls.unavailable("Tempo")})
	}
	if r.xray != nil {
		toolsets = append(toolsets, optional{r.xray, calls.unavailable("x-ray")})
	}
	if t.memoryTools != nil {
		tools, toolsets = append(tools, t.memoryTools...), nil
		if r.xray != nil {
			toolsets = []tool.Toolset{optional{r.xray, calls.unavailable("x-ray")}}
		}
	}
	llm := r.model
	if t.model != nil {
		llm = t.model
	}
	modelCalls, searches := 0, 0 // searches are model calls that only searched saved results
	return llmagent.New(llmagent.Config{
		Name:                "investigator",
		Model:               llm,
		InstructionProvider: literal(t.instruction),
		Tools:               tools,
		Toolsets:            toolsets,
		BeforeModelCallbacks: []llmagent.BeforeModelCallback{
			func(ctx agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
				if modelCalls >= r.maxModelCalls {
					return nil, agent.ErrLLMCallsLimitExceeded
				}
				if modelCalls++; modelCalls == r.maxModelCalls {
					req.Config.ToolConfig = answerNow(t.submit)
				}
				return nil, r.usage.Request(ctx, llm.Name())
			},
		},
		AfterModelCallbacks: []llmagent.AfterModelCallback{
			func(_ agent.Context, resp *model.LLMResponse, _ error) (*model.LLMResponse, error) {
				if resp != nil && !resp.Partial && resp.UsageMetadata != nil {
					r.countTokens(llm, resp.UsageMetadata)
				}
				if resp != nil && !resp.Partial && onlySearches(resp.Content) && searches < r.maxToolCalls {
					searches++
					modelCalls--
				}
				return nil, nil
			},
		},
		BeforeToolCallbacks: []llmagent.BeforeToolCallback{calls.before},
		AfterToolCallbacks:  []llmagent.AfterToolCallback{large.after},
	})
}

// onlySearches reports whether all that the model does is to search saved results.
func onlySearches(content *genai.Content) bool {
	found := false
	if content != nil {
		for _, p := range content.Parts {
			if p.FunctionCall != nil {
				if p.FunctionCall.Name != readResult {
					return false
				}
				found = true
			}
		}
	}
	return found
}

// answerNow makes the model call submit, or answer in text if submit is nil. Without it,
// a model that uses its last call for another tool leaves no answer.
func answerNow(submit tool.Tool) *genai.ToolConfig {
	calling := &genai.FunctionCallingConfig{Mode: genai.FunctionCallingConfigModeNone}
	if submit != nil {
		calling = &genai.FunctionCallingConfig{Mode: genai.FunctionCallingConfigModeAny, AllowedFunctionNames: []string{submit.Name()}}
	}
	return &genai.ToolConfig{FunctionCallingConfig: calling}
}

// literal returns an instruction as it is. In a plain Instruction, ADK replaces {name}
// with values of the session, and our prompts contain queries with braces.
func literal(instruction string) llmagent.InstructionProvider {
	return func(agent.ReadonlyContext) (string, error) { return instruction, nil }
}

func (r *Reasoner) countTokens(m model.LLM, u *genai.GenerateContentResponseUsageMetadata) {
	r.usage.Tokens(m.Name(), int(u.PromptTokenCount), int(u.TotalTokenCount-u.PromptTokenCount))
}

// text returns what the model said in c, without its thoughts.
func text(c *genai.Content) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range c.Parts {
		if !p.Thought {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}
