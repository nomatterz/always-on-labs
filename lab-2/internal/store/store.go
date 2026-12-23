// Package store keeps one record per Kubernetes resource that has warnings.
package store

import (
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
)

// Resource identifies a Kubernetes object across clusters.
type Resource struct {
	Cluster, Namespace, Kind, Name string
}

// String returns the full name of res.
func (res Resource) String() string {
	return res.Cluster + "/" + res.Namespace + "/" + res.Kind + "/" + res.Name
}

// replica matches the end of a pod name that differs between copies of a pod: the
// number from a StatefulSet, or the five characters that Kubernetes generates. For a
// CronJob, the time of the run comes before them, and is also at the end of the name of its Job.
var (
	replica = regexp.MustCompile(`(-\d{8,})?-(\d+|[bcdfghjklmnpqrstvwxz2456789]{5})$`)
	cronRun = regexp.MustCompile(`-\d{8,}$`)
)

// Group returns res with a name that all copies of the same pod share, and all runs
// of the same CronJob. Other kinds are a group of their own.
//
// shortcut: guessed from the name, which works for pods that are gone too; look up the
// owner references if names are ever guessed wrong.
func (res Resource) Group() Resource {
	switch res.Kind {
	case "Pod":
		res.Name = replica.ReplaceAllString(res.Name, "-*")
	case "Job":
		res.Name = cronRun.ReplaceAllString(res.Name, "-*")
	}
	return res
}

// Warning sums the events of one resource that share a reason. Note is from the latest one.
type Warning struct {
	Reason, Note        string
	Count               int
	FirstSeen, LastSeen time.Time
	APIVersion          string `json:"-"` // of the resource
}

// Event is a warning as it came in. Its count is how often it happened since the one before.
type Event struct {
	Resource
	Warning
}

// maxEvents is how many events are kept for people to read. The counts cover all.
const maxEvents = 500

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

// Store keeps the records and the result of the last reflection. It is safe for concurrent use.
//
// shortcut: in memory and lost on restart; package memory saves the facts about issues.
type Store struct {
	// Read-only once in use.
	History time.Duration
	Rules   decision.Rules
	Map     *servicemap.Map // can be nil

	MaxInvestigations  int           // that one reflection can start
	ReflectionInterval time.Duration // for Reflections

	mu      sync.Mutex
	records map[Resource]Record
	events  []Event // the last ones, in the order of arrival
	health  Health
	passes  []time.Time // of the reflection loop within the history
}

// margin is kept on top of the history, because it takes up to 20 minutes of
// warnings to tell which issues were open when the history starts.
const margin = 20 * time.Minute

// New returns a store that drops a record once it had no warning for history.
func New(history time.Duration) *Store {
	return &Store{History: history, Rules: decision.Rules{FailingPods: 5}, MaxInvestigations: 5, records: make(map[Resource]Record)}
}

// Add merges w into the record of res and returns the result.
func (s *Store) Add(res Resource, w Warning) Record {
	s.mu.Lock()
	defer s.mu.Unlock()

	oldest := s.dropExpired()
	s.events = append(s.events, Event{res, w})
	s.events = s.events[max(0, len(s.events)-maxEvents):]
	r, known := s.records[res]
	r.Resource, r.Group = res, res.Group().Name
	if !known || w.FirstSeen.Before(r.since) {
		r.since = w.FirstSeen
	}
	for _, o := range s.records { // the first copy can be dropped before the issue is over
		if o.Group == r.Group && o.Kind == r.Kind && o.Namespace == r.Namespace && o.Cluster == r.Cluster && o.since.Before(r.since) {
			r.since = o.since
		}
	}
	if w.LastSeen.After(r.Resolved) {
		r.Resolved, r.Resolution = time.Time{}, ""
	}
	r.Activity = addActivity(r.Activity, w, oldest)
	r.Count += w.Count
	r.Warnings = slices.Clone(r.Warnings) // records already handed out must not change
	i := slices.IndexFunc(r.Warnings, func(old Warning) bool { return old.Reason == w.Reason })
	if i < 0 {
		r.Warnings = append(r.Warnings, w)
	} else {
		old := r.Warnings[i]
		if w.LastSeen.Before(old.LastSeen) { // the initial list is not ordered by time
			w.Note, w.LastSeen = old.Note, old.LastSeen
		}
		if old.FirstSeen.Before(w.FirstSeen) {
			w.FirstSeen = old.FirstSeen
		}
		w.Count += old.Count
		r.Warnings[i] = w
	}
	s.records[res] = r
	return r
}

// dropExpired forgets the records without a warning, or other sign of a problem, since oldest, which it returns.
// s.mu must be held.
func (s *Store) dropExpired() (oldest time.Time) {
	oldest = time.Now().Add(-s.History - margin)
	maps.DeleteFunc(s.records, func(_ Resource, r Record) bool {
		return !r.lastSign().After(oldest)
	})
	return oldest
}

// addActivity returns a copy of activity with w added, from oldest on. Kubernetes only gives the
// first and last time of repeats, so they are spread evenly between those.
func addActivity(activity map[int64]int, w Warning, oldest time.Time) map[int64]int {
	sum := map[int64]int{}
	for at, count := range activity {
		if at >= oldest.Unix() {
			sum[at] = count
		}
	}
	step := max(0, w.LastSeen.Sub(w.FirstSeen)) / time.Duration(max(1, w.Count))
	for i := range w.Count {
		at := w.LastSeen.Add(-step * time.Duration(i))
		if at.Before(oldest) {
			break
		}
		sum[at.Truncate(5*time.Minute).Unix()]++
	}
	return sum
}

// Events returns the last events of the history, the newest first.
func (s *Store) Events() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldest := time.Now().Add(-s.History)
	events := slices.DeleteFunc(slices.Clone(s.events), func(e Event) bool { return e.LastSeen.Before(oldest) })
	slices.SortStableFunc(events, func(a, b Event) int { return b.LastSeen.Compare(a.LastSeen) })
	return events
}

// Get returns the record of res.
func (s *Store) Get(res Resource) Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withService(s.records[res])
}

// withService returns r with its place on the service map.
func (s *Store) withService(r Record) Record {
	if s.Map != nil {
		r.Service = s.Map.About(r.Cluster, r.Namespace, r.Name)
	}
	return r
}

// List returns all records in a stable order.
func (s *Store) List() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropExpired()
	return slices.SortedFunc(maps.Values(s.records), func(a, b Record) int {
		return cmp.Or(cmp.Compare(a.Cluster, b.Cluster), cmp.Compare(a.Namespace, b.Namespace),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
}

// SetVerdict stores the verdict on decided, which may since have been updated.
// It returns the groups in the same namespace to investigate now, because one
// more failing pod can raise the severity of the others.
func (s *Store) SetVerdict(decided Record, v Verdict) []Resource {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[decided.Resource]
	if !ok {
		return nil // dropped in the meantime
	}
	v.Attention = v.Attention || r.Overruled
	// Failure rates lag, so a second opinion on the same problem can look better than it is.
	v.Critical = v.Critical || r.Verdict != nil && r.Verdict.Critical && r.failing()
	r.Verdict, r.decidedCount, r.decidedReasons = &v, decided.Count, len(decided.Warnings)
	s.records[decided.Resource] = r
	return s.rate(decided.Cluster, decided.Namespace)
}

// SetTrace remembers the first step taken for res, unless there is one already.
func (s *Store) SetTrace(res Resource, first trace.SpanContext) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.records[res]; ok && !r.Trace.IsValid() {
		r.Trace = first
		s.records[res] = r
	}
}

// Assume treats res as an ongoing problem until the decision model answers, so
// that the fixed rules and the reflection loop work without it. It returns the
// groups to investigate now, and does nothing if there is a verdict already.
func (s *Store) Assume(res Resource) []Resource {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[res]
	if !ok || r.Verdict != nil {
		return nil
	}
	r.Verdict = &Verdict{Attention: true, Ongoing: true, Assumed: true}
	s.records[res] = r
	return s.rate(res.Cluster, res.Namespace)
}

// Rate applies the rules again to all records in the namespace of res, because a problem
// can start again after it was quiet. It returns the groups to investigate now.
func (s *Store) Rate(res Resource) []Resource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rate(res.Cluster, res.Namespace)
}

// rate sets the severity of all records in a namespace. It returns the groups to
// investigate now. s.mu must be held.
func (s *Store) rate(cluster, namespace string) []Resource {
	var records []Record
	failing := 0
	for _, r := range s.records {
		if r.Cluster != cluster || r.Namespace != namespace || r.Verdict == nil {
			continue
		}
		records = append(records, r)
		if r.Kind == "Pod" && r.failing() {
			failing++
		}
	}
	urgent := map[Resource]bool{}
	for _, r := range records {
		v := *r.Verdict // records already handed out must not change
		v.Severity, v.Because = s.Rules.Rate(decision.Problem{
			Kind: r.Kind, Namespace: namespace, Attention: v.Attention, Failing: r.failing(), Critical: v.Critical, FailingPods: failing,
		})
		r.Verdict = &v
		s.records[r.Resource] = r
		if r.needsFinding() {
			urgent[r.Resource.Group()] = true
		}
	}
	return slices.Collect(maps.Keys(urgent))
}

// failing reports whether the record has a problem that is still going on.
func (r Record) failing() bool {
	return r.Verdict.Attention && r.Verdict.Ongoing && r.state() == Open
}

// Unresolved returns the records of a cluster that need attention and are not known to be over.
func (s *Store) Unresolved(cluster string) []Record {
	return slices.DeleteFunc(s.List(), func(r Record) bool {
		return r.Cluster != cluster || r.Verdict == nil || !r.Verdict.Attention || !r.Resolved.IsZero()
	})
}

// SetBroken stores that Kubernetes says that res is broken now, which counts like a warning.
func (s *Store) SetBroken(res Resource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.records[res]; ok {
		r.Broken = time.Now()
		s.records[res] = r
	}
}

// SetResolved stores how the problem of res was found to be over at a time. It returns
// false if there was a warning since.
func (s *Store) SetResolved(res Resource, at time.Time, how string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[res]
	if !ok || r.LastSeen().After(at) {
		return false
	}
	r.Resolved, r.Resolution = at, how
	s.records[res] = r
	return true
}

// SetFinding stores the finding on investigated, which may since have been updated.
func (s *Store) SetFinding(investigated Record, f Finding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f.Source, f.At = investigated.Name, time.Now()
	r, ok := s.records[investigated.Resource]
	if !ok {
		return // dropped in the meantime
	}
	r.Finding, r.Failure, r.investigatedReasons, r.chosen = &f, "", len(investigated.Warnings), false
	s.records[investigated.Resource] = r
}

// SetFailure stores why the investigation of group failed.
func (s *Store) SetFailure(group Resource, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for res, r := range s.records {
		if res.Group() == group && r.needsFinding() {
			r.Failure = err.Error()
			s.records[res] = r
		}
	}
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

// NextToInvestigate returns the record of group with the most reasons that
// needs a finding, and of several the one with the latest warning, as the others can be gone. Flagged records that another copy's recent finding covers get
// that finding instead, at once and whatever their severity.
func (s *Store) NextToInvestigate(group Resource) (next Record, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for res, r := range s.records {
		if res.Group() != group || r.Verdict == nil || !r.Verdict.Attention || !r.uninvestigated() {
			continue
		}
		if f := s.sharedFinding(r); f != nil {
			r.Finding, r.Failure, r.investigatedReasons, r.chosen = f, "", len(r.Warnings), false
			s.records[res] = r
		} else if r.needsFinding() && cmp.Or(cmp.Compare(len(r.Warnings), len(next.Warnings)), r.LastSeen().Compare(next.LastSeen())) > 0 {
			next, ok = r, true
		}
	}
	return s.withService(next), ok
}

// sharedFinding returns a finding from the last hour on another copy of r that
// had all the reasons of r, or nil. A finding without text helps nobody. s.mu must be held.
func (s *Store) sharedFinding(r Record) *Finding {
	for res, other := range s.records {
		if other.Finding == nil || other.Finding.Text == "" || time.Since(other.Finding.At) > time.Hour || res.Group() != r.Resource.Group() {
			continue
		}
		investigated := other.Warnings[:other.investigatedReasons]
		if !slices.ContainsFunc(r.Warnings, func(w Warning) bool {
			return !slices.ContainsFunc(investigated, func(i Warning) bool { return i.Reason == w.Reason })
		}) {
			return other.Finding
		}
	}
	return nil
}
