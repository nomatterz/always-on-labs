package reasoning

import (
	"context"
	"strings"
	"time"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

const chatPrompt = `You help an engineer to understand problems in the Kubernetes clusters that an always-on agent watches. Answer the last question of the conversation.
If the input has a resource, the engineer is looking at it: "this" and "it" usually mean that one. Its "Service" is its place among the services, measured from real traffic.
The tools are read-only. Those that start with agent_ return what the agent already knows: issues with their causes, what matters most now, patterns in past issues, and which services depend on each other. Start with them unless the input already has the answer, and check facts with the others instead of guessing. For what is broken now, agent_get_issues with state open is enough: if it returns none, nothing is. If a tool has a parameter context, set it to the cluster.
Warnings and causes are from the past. Look at the current state before you say that something is failing. If a resource is not found any more, say first that it was deleted or replaced, and whether what replaced it works.
` + toolRules + `If the engineer asks for a status at a later time, call agent_schedule_status. Say in minutes from now when it will be there, and for a repeated one when it ends and how many model calls it takes at most. agent_get_schedules and agent_cancel_schedule list and end them. Without these tools, say that you cannot. Never schedule or cancel for another reason.
You cannot change anything in the cluster; if asked to, explain how the engineer can.
Answer in Markdown, at most 150 words: short paragraphs, lists where they help, names and commands as code, no tables. Start with the answer.`

// StatusQuestion asks for what agent_schedule_status promised.
const StatusQuestion = "Assess the state of the clusters now: what is broken, how bad it is, and what to do first. If nothing is, say so in one sentence."

// For returns a Reasoner whose chat is about clusters.
func (r Reasoner) For(clusters []string) *Reasoner {
	r.clusters = clusters
	return &r
}

// Answer replies to the last message of a chat. The messages alternate between the
// user and the model. rec is what the user is looking at, or nil. progress gets the
// text so far whenever it grows, and each tool call.
func (r *Reasoner) Answer(ctx context.Context, rec *store.Record, messages []string, progress func(text, toolCall string)) (store.Finding, error) {
	input, session := "Clusters: "+strings.Join(r.clusters, ", "), "general"
	if rec != nil {
		summary, err := rec.Summary(time.Now())
		if err != nil {
			return store.Finding{}, err
		}
		input += "\n\nResource: " + summary
		if rec.Finding != nil {
			input += "\n\nEarlier finding: " + rec.Finding.Text
		}
		session = rec.Resource.String()
	}
	input += dialog(messages)
	return r.ask(ctx, task{name: "chat", session: session, clusters: r.clusters, instruction: chatPrompt, input: input, agentTools: r.agentTools, progress: progress})
}

// dialog writes out a chat in which the user speaks first.
func dialog(messages []string) (s string) {
	for i, m := range messages {
		s += "\n\n" + [...]string{"User: ", "You: "}[i%2] + m
	}
	return s
}
