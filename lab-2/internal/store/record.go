package store

import (
	"encoding/json"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
)

// Warning sums the events of one resource that share a reason. Note is from the latest one.
type Warning struct {
	Reason, Note        string
	Count               int
	FirstSeen, LastSeen time.Time
	APIVersion          string `json:"-"` // of the resource
}

// Verdict is the decision model's opinion of a record.
type Verdict struct {
	Attention bool              // worth investigating
	Severity  decision.Severity // set by the store, see rate
	Because   string            // why the severity is high

	Ongoing, Broken, Harm bool // the answers behind Attention
	Critical              bool // the answer that can make the severity high

	Assumed bool // the decision model has not answered yet, see Assume
}

// Finding is the result of an investigation by the reasoning model.
type Finding struct {
	Text         string
	RootCause    bool // the investigation found one
	ToolCalls    []string
	LimitReached bool // stopped early, so Text can be incomplete or empty

	Source string // name of the resource that was investigated, maybe another copy of the pod
	At     time.Time
}

// Record holds all that is known about one resource.
type Record struct {
	Resource
	Group      string    // name shared by all copies of the pod or runs of the CronJob
	Workload   string    // name shared by the pods of all its versions
	Warnings   []Warning // one per reason
	Count      int
	Activity   map[int64]int // warnings per 5 minutes within the history, by Unix time
	Verdict    *Verdict      // nil until decided
	Reflection string        // what the reflection loop says about it while it is not investigated
	Chosen     bool          // the reflection loop wanted it investigated, now or before
	Overruled  bool          // and the decision model had dismissed it
	Finding    *Finding      // nil until investigated
	Failure    string        // why the last investigation failed, empty if it did not

	Broken     time.Time `json:",omitzero"`  // when Kubernetes last said that the resource is broken
	Resolved   time.Time `json:",omitzero"`  // when the problem was found to be over, zero after a new warning
	Resolution string    `json:",omitempty"` // how

	Trace trace.SpanContext `json:"-"` // its first step, which all later ones continue

	Service *servicemap.Facts `json:",omitempty"` // its place among the services, set by Get and NextToInvestigate, nil if unknown

	// From the memory, for an investigation.
	Facts        []string `json:"-"` // how the pod stopped, and what its Deployment runs and ran before
	Earlier      []string `json:"-"` // earlier issues of the workload
	Dependencies []string `json:"-"` // recent issues of the services that it calls

	since                                             time.Time // start of the issue, which can be that of an earlier copy
	chosen                                            bool      // the reflection loop wants it investigated
	decidedCount, decidedReasons, investigatedReasons int
}

// NeedsVerdict reports whether the record is new, has a new reason or has
// doubled its count since the last verdict. Other repeats cost no model call.
func (r Record) NeedsVerdict() bool {
	return r.Count > 0 && r.Count >= 2*r.decidedCount || len(r.Warnings) > r.decidedReasons
}

// needsFinding reports whether to investigate the record now: it has a reason
// that was not investigated yet, and is severe or chosen by the reflection loop.
func (r Record) needsFinding() bool {
	return r.uninvestigated() && r.Verdict != nil && r.Verdict.Attention && (r.Verdict.Severity == decision.High || r.chosen)
}

func (r Record) uninvestigated() bool { return len(r.Warnings) > r.investigatedReasons }

// Summary describes the record to a model, with ages because models are poor at date arithmetic.
func (r Record) Summary() (string, error) {
	type warning struct {
		Reason, Note string
		Count        int
		LastSeen     string
	}
	in := struct {
		Resource
		Count        int
		Warnings     []warning
		Service      *servicemap.Facts `json:",omitempty"`
		Facts        []string          `json:",omitempty"`
		Earlier      []string          `json:",omitempty"`
		Dependencies []string          `json:",omitempty"`
	}{Resource: r.Resource, Count: r.Count, Service: r.Service, Facts: r.Facts, Earlier: r.Earlier, Dependencies: r.Dependencies}
	for _, w := range r.Warnings {
		in.Warnings = append(in.Warnings, warning{w.Reason, w.Note, w.Count, time.Since(w.LastSeen).Round(time.Second).String() + " ago"})
	}
	data, err := json.Marshal(in)
	return string(data), err
}

// failing reports whether the record has a problem that is still going on.
func (r Record) failing() bool {
	return r.Verdict.Attention && r.Verdict.Ongoing && r.state() == Open
}

// LastSeen returns the time of the latest warning, or the zero time.
func (r Record) LastSeen() (last time.Time) {
	for _, w := range r.Warnings {
		if w.LastSeen.After(last) {
			last = w.LastSeen
		}
	}
	return last
}

// lastSign returns the time of the latest sign of a problem.
func (r Record) lastSign() time.Time {
	if last := r.LastSeen(); last.After(r.Broken) {
		return last
	}
	return r.Broken
}

func (r Record) state() State {
	switch {
	case !r.Resolved.IsZero():
		return Resolved
	case time.Since(r.lastSign()) < openFor:
		return Open
	}
	return Quiet
}
