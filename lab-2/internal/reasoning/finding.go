package reasoning

import (
	"context"
	"strings"

	"github.com/nomatterz/always-on-labs/lab-2/internal/store"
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
	input, err := rec.Summary()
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
