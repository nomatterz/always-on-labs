// Package store keeps one record per Kubernetes resource that has warnings, and tells who
// registered that an issue changed. It has no rules about what to do with them: those are in pipeline.
package store

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/nomatterz/always-on-labs/lab-2/internal/decision"
	"github.com/nomatterz/always-on-labs/lab-2/internal/servicemap"
)

// Event is a warning as it came in. Its count is how often it happened since the one before.
type Event struct {
	Resource
	Warning
}

// maxEvents is how many events are kept for people to read. The counts cover all.
const maxEvents = 500

// Store keeps the records and the result of the last reflection. It is safe for concurrent use.
//
// shortcut: in memory and lost on restart; package memory saves the facts about issues.
type Store struct {
	// Read-only once in use.
	History time.Duration
	Map     *servicemap.Map // can be nil
	// OnChange is told about the group of an issue that is new, was judged again or changed its
	// severity, or that a person wants investigated. It must return at once and not call the store.
	OnChange func(group Resource)

	mu      sync.Mutex
	records map[Resource]Record
	events  []Event // the last ones, in the order of arrival
	health  Health
	passes  []time.Time // of the reflection loop within the history
	next    time.Time   // of them
}

// margin is kept on top of the history, because it takes up to 20 minutes of
// warnings to tell which issues were open when the history starts.
const margin = 20 * time.Minute

// New returns a store that drops a record once it had no warning for history.
func New(history time.Duration) *Store {
	return &Store{History: history, records: make(map[Resource]Record)}
}

// Add merges w into the record of res and returns the result.
func (s *Store) Add(res Resource, w Warning) Record {
	s.mu.Lock()
	defer s.mu.Unlock()

	oldest := s.dropExpired()
	s.events = append(s.events, Event{res, w})
	s.events = s.events[max(0, len(s.events)-maxEvents):]
	r, known := s.records[res]
	r.Activity = addActivity(r.Activity, w, oldest)
	// Kubernetes adds a warning to an event of hours ago if it is the same. That is a new problem,
	// not one that lasted since then.
	//
	// shortcut: by the average, so two bursts count as one problem; keep the time of each repeat if that matters.
	if w.LastSeen.Sub(w.FirstSeen) > openFor*time.Duration(max(1, w.Count-1)) {
		w.FirstSeen = w.LastSeen
	}
	r.Resource, r.Group, r.Workload = res, res.Group().Name, res.Workload()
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
func (s *Store) SetVerdict(decided Record, v Verdict) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[decided.Resource]
	if !ok {
		return // dropped in the meantime
	}
	r.Verdict, r.DecidedCount, r.DecidedReasons = &v, decided.Count, len(decided.Warnings)
	s.records[decided.Resource] = r
	s.changed(decided.Resource)
}

// SetSeverity changes the severity of res, which has a verdict.
func (s *Store) SetSeverity(res Resource, severity decision.Severity, because string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[res]
	if !ok || r.Verdict == nil || r.Verdict.Severity == severity && r.Verdict.Because == because {
		return
	}
	v := *r.Verdict // records already handed out must not change
	v.Severity, v.Because = severity, because
	r.Verdict = &v
	s.records[res] = r
	s.changed(res)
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

// changed tells OnChange about the issue of res. s.mu must be held.
func (s *Store) changed(res Resource) {
	if s.OnChange != nil {
		s.OnChange(res.Group())
	}
}

// Request asks for an investigation of res and its copies, whatever their severity. It
// returns false if res is unknown.
func (s *Store) Request(res Resource) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[res]; !ok {
		return false
	}
	for other, r := range s.records {
		if other.Group() == res.Group() && r.Uninvestigated() {
			r.Requested = true
			s.records[other] = r
		}
	}
	s.changed(res)
	return true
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
	r, ok := s.records[investigated.Resource]
	if !ok {
		return // dropped in the meantime
	}
	r.Finding, r.Failure, r.InvestigatedReasons, r.Requested = &f, "", len(investigated.Warnings), false
	s.records[investigated.Resource] = r
}

// SetFailure stores why the investigation of group failed.
func (s *Store) SetFailure(group Resource, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for res, r := range s.records {
		if res.Group() == group && r.Uninvestigated() {
			r.Failure = err.Error()
			s.records[res] = r
		}
	}
}

// Copies returns the records of group, which are copies of the same pod or runs of the same CronJob.
func (s *Store) Copies(group Resource) []Record {
	copies := slices.DeleteFunc(s.List(), func(r Record) bool { return r.Resource.Group() != group })
	for i, r := range copies {
		copies[i] = s.withService(r)
	}
	return copies
}
