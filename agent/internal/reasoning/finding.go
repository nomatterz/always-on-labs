package reasoning

import (
	"context"
	"strings"

	"google.golang.org/adk/v2/platform"

	"github.com/nomatterz/always-on-labs/agent/internal/store"
)

// finding is what the model passes to submit_finding. The tags are part of the prompt.
type finding struct {
	RootCause    string `json:"root_cause" jsonschema:"empty if you did not find it"`
	Evidence     string `json:"evidence" jsonschema:"what you saw that shows it, or what is missing to find it"`
	SuggestedFix string `json:"suggested_fix" jsonschema:"what the engineer should do next"`
}

// text returns the finding for people, or "" if it is empty.
func (f finding) text() string {
	var parts []string
	for _, p := range [][2]string{{"Root cause", f.RootCause}, {"Evidence", f.Evidence}, {"Suggested fix", f.SuggestedFix}} {
		if s := strings.TrimSpace(p[1]); s != "" {
			parts = append(parts, p[0]+": "+s)
		}
	}
	if len(parts) > 0 && strings.TrimSpace(f.RootCause) == "" {
		parts[0] = "Root cause not found. " + parts[0] // on one line, as lists only show the first
	}
	return strings.Join(parts, "\n\n")
}

// Investigate looks for the cause of the warnings in rec.
func (r *Reasoner) Investigate(ctx context.Context, rec store.Record) (store.Finding, error) {
	input, err := rec.Summary(platform.Now(ctx)) // in a workflow, the same time whenever it runs again
	if err != nil {
		return store.Finding{}, err
	}
	if rec.Group != "" && rec.Group != rec.Name {
		input += "\nThis is one copy of " + rec.Group + ", and may have been replaced since."
	}
	var got finding
	submit, err := submitTool("submit_finding", "Submits the finding and ends the investigation.", func(f finding) string {
		if f.text() == "" {
			return "the finding is empty"
		}
		got = f
		return ""
	})
	if err != nil {
		return store.Finding{}, err
	}
	f, err := r.ask(ctx, task{name: "investigate", session: rec.Resource.String(), clusters: []string{rec.Cluster},
		instruction: investigatePrompt, input: input, submit: submit, submitted: func() string { return got.text() }})
	f.RootCause = strings.TrimSpace(got.RootCause) != ""
	return f, err
}

const investigatePrompt = `The input summarizes the Warning events of one Kubernetes resource.
"Service", if given, is its place among the services, measured from real traffic of the last 24 hours: what it calls, what calls it, and how many of those calls fail now. The cause can be in something that it calls.
"Facts", if given, was read from Kubernetes a moment ago: how the containers stopped, what the Deployment runs, when it changed, and what it ran before. Do not get the pod or the workload again for what it tells. A change shortly before the warnings is a likely cause. It also lists the relations of the service that were ever seen, since when, and how many problems it had.
"Earlier", if given, lists earlier problems of the same workload. What they have in common with this one is a clue, but find the cause of this one. A line that starts with "Pattern" is what a model saw in them: check it.
"Dependencies", if given, lists the latest problem of the last day of each service that this one calls. One of the same time can be the cause.
The tools are read-only and already point at the right cluster.
If the resource is a pod that something else made, such as a Deployment, StatefulSet, DaemonSet or Job, investigate that workload. The pod can be gone by now. The name of a Deployment is that of its pods without the last two parts. Look at a pod that exists only for what the workload does not show, such as logs. Suggest a fix for the workload, not for the pod.
` + toolRules + `Use the tools to find the root cause of the warnings.
If an image cannot be pulled and the facts show the one that ran before, suggest that one and do not look for releases. Otherwise check whether its version was released, and name one that was. Prefer the version that the rest of the same product runs in this cluster, then the closest stable release, and say why you chose it.
Finish by calling submit_finding exactly once, in plain text and at most 120 words in all:
- root_cause: only what the evidence shows. Leave it empty if you did not find it.
- evidence: what you saw. If the resource is healthy now, say so. If you are not sure, say what is missing.
- suggested_fix: what the engineer should do.`
