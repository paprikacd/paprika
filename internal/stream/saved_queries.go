package stream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxSavedStreamQueries    = 256
	maxSavedQueryNameLen     = 120
	maxSavedQueryDescLen     = 512
	maxSavedQuerySearchBytes = 1024
	maxSavedQueryTags        = 12
	savedQueriesFilename     = "saved-stream-queries.json"

	defaultTailMaxRecords = 50
	maxTailRecords        = 200
	defaultTailWait       = 5 * time.Second
	maxTailWait           = 25 * time.Second
	tailIdleFlushWindow   = 300 * time.Millisecond
)

var (
	// ErrSavedQueryNotFound is returned when a requested saved stream query ID does not exist.
	ErrSavedQueryNotFound = errors.New("saved stream query not found")

	savedQueryIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// SavedQueryFilter is the deterministic, JSON-serializable representation of a
// stream Filter stored in a SavedStreamQuery.
type SavedQueryFilter struct {
	Clusters          []string          `json:"clusters,omitempty"`
	Namespaces        []string          `json:"namespaces,omitempty"`
	ExcludeNamespaces []string          `json:"excludeNamespaces,omitempty"`
	Applications      []string          `json:"applications,omitempty"`
	Kinds             []string          `json:"kinds,omitempty"`
	APIVersions       []string          `json:"apiVersions,omitempty"`
	APIGroups         []string          `json:"apiGroups,omitempty"`
	Reasons           []string          `json:"reasons,omitempty"`
	Signals           []string          `json:"signals,omitempty"`
	WireEncodings     []string          `json:"wireEncodings,omitempty"`
	LabelSelector     map[string]string `json:"labelSelector,omitempty"`
	MinSeverity       Severity          `json:"minSeverity,omitempty"`
	Search            string            `json:"search,omitempty"`
	WindowSeconds     int32             `json:"windowSeconds,omitempty"`
}

// ToFilter converts a SavedQueryFilter into an executable runtime Filter.
func (f *SavedQueryFilter) ToFilter() Filter {
	if f == nil {
		return Filter{}
	}
	out := Filter{
		Clusters:          sliceToFilterMap(f.Clusters),
		Namespaces:        sliceToFilterMap(f.Namespaces),
		ExcludeNamespaces: sliceToFilterMap(f.ExcludeNamespaces),
		Applications:      sliceToFilterMap(f.Applications),
		Kinds:             sliceToFilterMap(f.Kinds),
		APIVersions:       sliceToFilterMap(f.APIVersions),
		APIGroups:         sliceToFilterMap(f.APIGroups),
		Reasons:           sliceToFilterMap(f.Reasons),
		Signals:           sliceToFilterMap(f.Signals),
		WireEncodings:     sliceToFilterMap(f.WireEncodings),
		MinSeverity:       f.MinSeverity,
		Search:            strings.TrimSpace(f.Search),
	}
	if len(f.LabelSelector) > 0 {
		out.LabelSelector = maps.Clone(f.LabelSelector)
	}
	if f.WindowSeconds > 0 {
		out.Window = time.Duration(f.WindowSeconds) * time.Second
	}
	return out
}

// SavedQueryFilterFromFilter converts a runtime Filter into a normalized SavedQueryFilter.
func SavedQueryFilterFromFilter(f *Filter) SavedQueryFilter {
	if f == nil {
		return SavedQueryFilter{}
	}
	out := SavedQueryFilter{
		Clusters:          filterMapToSortedSlice(f.Clusters),
		Namespaces:        filterMapToSortedSlice(f.Namespaces),
		ExcludeNamespaces: filterMapToSortedSlice(f.ExcludeNamespaces),
		Applications:      filterMapToSortedSlice(f.Applications),
		Kinds:             filterMapToSortedSlice(f.Kinds),
		APIVersions:       filterMapToSortedSlice(f.APIVersions),
		APIGroups:         filterMapToSortedSlice(f.APIGroups),
		Reasons:           filterMapToSortedSlice(f.Reasons),
		Signals:           filterMapToSortedSlice(f.Signals),
		WireEncodings:     filterMapToSortedSlice(f.WireEncodings),
		MinSeverity:       f.MinSeverity,
		Search:            strings.TrimSpace(f.Search),
	}
	if len(f.LabelSelector) > 0 {
		out.LabelSelector = maps.Clone(f.LabelSelector)
	}
	if f.Window > 0 {
		secs := int64(f.Window / time.Second)
		if secs > 86400 {
			secs = 86400
		}
		if secs > 0 {
			out.WindowSeconds = int32(secs)
		}
	}
	return out
}

// SavedStreamQuery defines a reusable, named stream filter/view shared across
// the Paprika Stream console, ConnectRPC clients, and Fleet MCP agents.
type SavedStreamQuery struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	Description      string           `json:"description,omitempty"`
	Tags             []string         `json:"tags,omitempty"`
	Pinned           bool             `json:"pinned,omitempty"`
	WatchBackground  bool             `json:"watchBackground,omitempty"`
	Filter           SavedQueryFilter `json:"filter"`
	HotWindowSeconds int32            `json:"hotWindowSeconds,omitempty"`
	CreatedBy        string           `json:"createdBy,omitempty"`
	CreatedAt        time.Time        `json:"createdAt"`
	UpdatedAt        time.Time        `json:"updatedAt"`
	LastUsedAt       time.Time        `json:"lastUsedAt,omitempty"`
	UseCount         uint64           `json:"useCount,omitempty"`
}

// Clone returns a deep copy safe for concurrent readers.
func (q *SavedStreamQuery) Clone() SavedStreamQuery {
	if q == nil {
		return SavedStreamQuery{}
	}
	out := *q
	out.Tags = append([]string(nil), q.Tags...)
	out.Filter = cloneSavedQueryFilter(&q.Filter)
	return out
}

func cloneSavedQueryFilter(f *SavedQueryFilter) SavedQueryFilter {
	if f == nil {
		return SavedQueryFilter{}
	}
	out := *f
	out.Clusters = append([]string(nil), f.Clusters...)
	out.Namespaces = append([]string(nil), f.Namespaces...)
	out.ExcludeNamespaces = append([]string(nil), f.ExcludeNamespaces...)
	out.Applications = append([]string(nil), f.Applications...)
	out.Kinds = append([]string(nil), f.Kinds...)
	out.APIVersions = append([]string(nil), f.APIVersions...)
	out.APIGroups = append([]string(nil), f.APIGroups...)
	out.Reasons = append([]string(nil), f.Reasons...)
	out.Signals = append([]string(nil), f.Signals...)
	out.WireEncodings = append([]string(nil), f.WireEncodings...)
	if f.LabelSelector != nil {
		out.LabelSelector = maps.Clone(f.LabelSelector)
	}
	return out
}

type savedQueryEntry struct {
	query      SavedStreamQuery
	useCount   atomic.Uint64
	lastUsedMs atomic.Int64
}

func (e *savedQueryEntry) snapshot() SavedStreamQuery {
	out := e.query.Clone()
	out.UseCount = e.useCount.Load()
	if ms := e.lastUsedMs.Load(); ms > 0 {
		out.LastUsedAt = time.UnixMilli(ms).UTC()
	}
	return out
}

// SavedQueryStore manages persistent, lock-free-readable saved stream queries.
type SavedQueryStore struct {
	dir string
	now func() time.Time

	mu       sync.Mutex // serializes mutations & disk writes; reads are lock-free
	entries  atomic.Pointer[[]*savedQueryEntry]
	byID     sync.Map // lowerID -> *savedQueryEntry
	onChange atomic.Pointer[func([]SavedStreamQuery)]
	nextSeq  atomic.Uint64
}

// NewSavedQueryStore creates a saved query store optionally persisted inside dir.
func NewSavedQueryStore(dir string, nowFn func() time.Time) *SavedQueryStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	s := &SavedQueryStore{
		dir: strings.TrimSpace(dir),
		now: nowFn,
	}
	empty := make([]*savedQueryEntry, 0)
	s.entries.Store(&empty)
	s.loadFromDisk()
	return s
}

// SetOnChange registers a callback notified whenever saved queries are added,
// updated, or deleted (used by K8sStreamer for WatchBackground CRD watching).
func (s *SavedQueryStore) SetOnChange(fn func([]SavedStreamQuery)) {
	if fn == nil {
		s.onChange.Store(nil)
		return
	}
	s.onChange.Store(&fn)
	if list := s.List(); len(list) > 0 {
		fn(list)
	}
}

func (s *SavedQueryStore) notifyChange() {
	if ptr := s.onChange.Load(); ptr != nil && *ptr != nil {
		(*ptr)(s.List())
	}
}

// List returns all saved stream queries sorted with pinned items first, then by
// use count descending, then alphabetically by name.
func (s *SavedQueryStore) List() []SavedStreamQuery {
	ptr := s.entries.Load()
	if ptr == nil || len(*ptr) == 0 {
		return nil
	}
	list := *ptr
	out := make([]SavedStreamQuery, len(list))
	for i, e := range list {
		out[i] = e.snapshot()
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].UseCount != out[j].UseCount {
			return out[i].UseCount > out[j].UseCount
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Get retrieves one saved query by ID (case-insensitive).
func (s *SavedQueryStore) Get(id string) (SavedStreamQuery, bool) {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return SavedStreamQuery{}, false
	}
	raw, ok := s.byID.Load(key)
	if !ok {
		return SavedStreamQuery{}, false
	}
	entry, ok := raw.(*savedQueryEntry)
	if !ok || entry == nil {
		return SavedStreamQuery{}, false
	}
	return entry.snapshot(), true
}

// RecordUse increments usage statistics for id lock-free.
func (s *SavedQueryStore) RecordUse(id string) {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return
	}
	raw, ok := s.byID.Load(key)
	if !ok {
		return
	}
	if entry, ok := raw.(*savedQueryEntry); ok && entry != nil {
		entry.useCount.Add(1)
		entry.lastUsedMs.Store(s.now().UTC().UnixMilli())
	}
}

// Upsert validates, stores, and persists a SavedStreamQuery.
func (s *SavedQueryStore) Upsert(input *SavedStreamQuery) (SavedStreamQuery, error) {
	if input == nil {
		return SavedStreamQuery{}, errors.New("saved query is required")
	}
	q, err := normalizeSavedStreamQuery(input, s.now().UTC(), s.generateID)
	if err != nil {
		return SavedStreamQuery{}, err
	}

	s.mu.Lock()
	cur := *s.entries.Load()
	lowerID := strings.ToLower(q.ID)
	idx := findSavedQueryIndex(cur, lowerID)
	if idx < 0 && len(cur) >= maxSavedStreamQueries {
		s.mu.Unlock()
		return SavedStreamQuery{}, fmt.Errorf("maximum of %d saved stream queries reached", maxSavedStreamQueries)
	}

	entry := buildSavedQueryEntry(&q, cur, idx)
	next := make([]*savedQueryEntry, len(cur), len(cur)+1)
	copy(next, cur)
	if idx >= 0 {
		next[idx] = entry
	} else {
		next = append(next, entry)
	}
	s.entries.Store(&next)
	s.byID.Store(lowerID, entry)
	s.persistLocked(next)
	s.mu.Unlock()

	s.notifyChange()
	return entry.snapshot(), nil
}

// Delete removes a saved query by ID. Returns true if it existed.
func (s *SavedQueryStore) Delete(id string) bool {
	lowerID := strings.ToLower(strings.TrimSpace(id))
	if lowerID == "" {
		return false
	}
	s.mu.Lock()
	cur := *s.entries.Load()
	idx := findSavedQueryIndex(cur, lowerID)
	if idx < 0 {
		s.mu.Unlock()
		return false
	}
	next := make([]*savedQueryEntry, 0, len(cur)-1)
	next = append(next, cur[:idx]...)
	next = append(next, cur[idx+1:]...)
	s.entries.Store(&next)
	s.byID.Delete(lowerID)
	s.persistLocked(next)
	s.mu.Unlock()

	s.notifyChange()
	return true
}

func (s *SavedQueryStore) generateID(name string) string {
	slug := slugifySavedQueryName(name)
	if slug != "" {
		if _, exists := s.byID.Load(slug); !exists {
			return slug
		}
	}
	seq := s.nextSeq.Add(1)
	if slug != "" {
		candidate := fmt.Sprintf("%s-%d", slug, seq)
		if _, exists := s.byID.Load(candidate); !exists {
			return candidate
		}
	}
	return fmt.Sprintf("sq-%x-%d", s.now().UnixNano()&0xfffff, seq)
}

func findSavedQueryIndex(list []*savedQueryEntry, lowerID string) int {
	for i, e := range list {
		if strings.EqualFold(e.query.ID, lowerID) {
			return i
		}
	}
	return -1
}

func buildSavedQueryEntry(q *SavedStreamQuery, cur []*savedQueryEntry, idx int) *savedQueryEntry {
	entry := &savedQueryEntry{query: q.Clone()}
	if idx >= 0 {
		prev := cur[idx]
		entry.query.CreatedAt = prev.query.CreatedAt
		if entry.query.CreatedBy == "" {
			entry.query.CreatedBy = prev.query.CreatedBy
		}
		entry.useCount.Store(prev.useCount.Load())
		entry.lastUsedMs.Store(prev.lastUsedMs.Load())
	} else {
		entry.useCount.Store(q.UseCount)
		if !q.LastUsedAt.IsZero() {
			entry.lastUsedMs.Store(q.LastUsedAt.UTC().UnixMilli())
		}
	}
	return entry
}

func normalizeSavedStreamQuery(input *SavedStreamQuery, now time.Time, genID func(string) string) (SavedStreamQuery, error) {
	q := input.Clone()
	q.Name = strings.TrimSpace(q.Name)
	if q.Name == "" {
		return SavedStreamQuery{}, errors.New("saved query name is required")
	}
	if len(q.Name) > maxSavedQueryNameLen {
		return SavedStreamQuery{}, fmt.Errorf("saved query name exceeds %d characters", maxSavedQueryNameLen)
	}
	q.Description = strings.TrimSpace(q.Description)
	if len(q.Description) > maxSavedQueryDescLen {
		q.Description = q.Description[:maxSavedQueryDescLen]
	}
	q.ID = strings.ToLower(strings.TrimSpace(q.ID))
	if q.ID == "" {
		q.ID = genID(q.Name)
	} else if !savedQueryIDPattern.MatchString(q.ID) {
		return SavedStreamQuery{}, fmt.Errorf("invalid saved query id %q: use lowercase letters, digits, '-' or '_'", q.ID)
	}
	q.Filter.Search = strings.TrimSpace(q.Filter.Search)
	if len(q.Filter.Search) > maxSavedQuerySearchBytes {
		return SavedStreamQuery{}, fmt.Errorf("saved query search exceeds %d bytes", maxSavedQuerySearchBytes)
	}
	q.Tags = normalizeSavedQueryTags(q.Tags)
	if q.HotWindowSeconds < 0 {
		q.HotWindowSeconds = 0
	}
	if q.HotWindowSeconds > 86400 {
		q.HotWindowSeconds = 86400
	}
	// Validate by compiling the effective runtime filter so malformed DSL never persists.
	f := q.Filter.ToFilter()
	_ = CompileFilter(&f)
	q.Filter = SavedQueryFilterFromFilter(&f)
	if q.CreatedAt.IsZero() {
		q.CreatedAt = now
	}
	q.UpdatedAt = now
	return q, nil
}

func normalizeSavedQueryTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, min(len(tags), maxSavedQueryTags))
	out := make([]string, 0, min(len(tags), maxSavedQueryTags))
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || len(t) > 32 {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= maxSavedQueryTags {
			break
		}
	}
	sort.Strings(out)
	return out
}

func slugifySavedQueryName(name string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case !prevDash && b.Len() > 0:
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *SavedQueryStore) persistPath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, savedQueriesFilename)
}

func (s *SavedQueryStore) loadFromDisk() {
	p := s.persistPath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p) //nolint:gosec // Path is derived from server-configured state dir.
	if err != nil || len(raw) == 0 {
		return
	}
	var saved []SavedStreamQuery
	if err := json.Unmarshal(raw, &saved); err != nil {
		return
	}
	entries := make([]*savedQueryEntry, 0, min(len(saved), maxSavedStreamQueries))
	for i := range saved {
		if len(entries) >= maxSavedStreamQueries {
			break
		}
		q, err := normalizeSavedStreamQuery(&saved[i], s.now().UTC(), s.generateID)
		if err != nil {
			continue
		}
		q.CreatedAt = saved[i].CreatedAt
		q.UpdatedAt = saved[i].UpdatedAt
		entry := &savedQueryEntry{query: q}
		entry.useCount.Store(saved[i].UseCount)
		if !saved[i].LastUsedAt.IsZero() {
			entry.lastUsedMs.Store(saved[i].LastUsedAt.UTC().UnixMilli())
		}
		entries = append(entries, entry)
		s.byID.Store(strings.ToLower(q.ID), entry)
	}
	s.entries.Store(&entries)
}

func (s *SavedQueryStore) persistLocked(list []*savedQueryEntry) {
	p := s.persistPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return
	}
	snaps := make([]SavedStreamQuery, len(list))
	for i, e := range list {
		snaps[i] = e.snapshot()
	}
	data, err := json.MarshalIndent(snaps, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		if rmErr := os.Remove(tmp); rmErr != nil {
			return
		}
	}
}

// MergeFilters layers optional override filter fields on top of a base Filter
// (for example, narrowing a saved stream query to one cluster or higher
// severity at execution time without mutating the saved query).
func MergeFilters(base, override *Filter) Filter {
	if base == nil && override == nil {
		return Filter{}
	}
	if base == nil {
		return override.Clone()
	}
	out := base.Clone()
	if override == nil {
		return out
	}
	mergeFilterSets(&out, override)
	mergeFilterScalars(&out, override)
	return out
}

func mergeFilterSets(out, override *Filter) {
	out.Clusters = overrideFilterSet(out.Clusters, override.Clusters)
	out.Namespaces = overrideFilterSet(out.Namespaces, override.Namespaces)
	out.ExcludeNamespaces = unionFilterSet(out.ExcludeNamespaces, override.ExcludeNamespaces)
	out.Applications = overrideFilterSet(out.Applications, override.Applications)
	out.Kinds = overrideFilterSet(out.Kinds, override.Kinds)
	out.APIVersions = overrideFilterSet(out.APIVersions, override.APIVersions)
	out.APIGroups = overrideFilterSet(out.APIGroups, override.APIGroups)
	out.Reasons = overrideFilterSet(out.Reasons, override.Reasons)
	out.Signals = overrideFilterSet(out.Signals, override.Signals)
	out.WireEncodings = overrideFilterSet(out.WireEncodings, override.WireEncodings)
}

func mergeFilterScalars(out, override *Filter) {
	if len(override.LabelSelector) > 0 {
		if out.LabelSelector == nil {
			out.LabelSelector = make(map[string]string, len(override.LabelSelector))
		}
		maps.Copy(out.LabelSelector, override.LabelSelector)
	}
	if override.MinSeverity > out.MinSeverity {
		out.MinSeverity = override.MinSeverity
	}
	if extra := strings.TrimSpace(override.Search); extra != "" {
		if out.Search == "" {
			out.Search = extra
		} else {
			out.Search = out.Search + " " + extra
		}
	}
	if override.Window > 0 {
		out.Window = override.Window
	}
}

func overrideFilterSet(base, override map[string]bool) map[string]bool {
	if len(override) == 0 {
		return base
	}
	return cloneFilterMap(override)
}

func unionFilterSet(base, extra map[string]bool) map[string]bool {
	if len(extra) == 0 {
		return base
	}
	out := cloneFilterMap(base)
	if out == nil {
		out = make(map[string]bool, len(extra))
	}
	for k, v := range extra {
		if v {
			out[k] = true
		}
	}
	return out
}

// ExtractSavedQueryCRDTargets returns cluster-scoped CRD/Kind watch targets
// from all saved queries with WatchBackground enabled so K8sStreamer keeps
// their lightweight PartialObjectMetadata watches warm.
func ExtractSavedQueryCRDTargets(queries []SavedStreamQuery) []ScopedKindTarget {
	var out []ScopedKindTarget
	for i := range queries {
		if !queries[i].WatchBackground {
			continue
		}
		f := queries[i].Filter.ToFilter()
		cq := CompileFilter(&f)
		out = append(out, extractCompiledScopedTargets(cq)...)
	}
	return out
}

func extractCompiledScopedTargets(cq *CompiledQuery) []ScopedKindTarget {
	if cq == nil || (len(cq.Kinds) == 0 && len(cq.APIVersions) == 0 && len(cq.APIGroups) == 0) {
		return nil
	}
	clusters := filterMapToSortedSlice(cq.Clusters)
	kinds := filterMapToSortedSlice(cq.Kinds)
	apiVersions := filterMapToSortedSlice(cq.APIVersions)
	apiGroups := filterMapToSortedSlice(cq.APIGroups)
	if len(kinds) == 0 {
		return buildKindlessTargets(clusters, apiVersions, apiGroups)
	}
	return buildKindedTargets(clusters, kinds, apiVersions, apiGroups)
}

func buildKindedTargets(clusters, kinds, apiVersions, apiGroups []string) []ScopedKindTarget {
	var out []ScopedKindTarget
	for _, k := range kinds {
		if len(apiVersions) == 0 && len(apiGroups) == 0 {
			out = append(out, ScopedKindTarget{Clusters: clusters, Kind: k})
			continue
		}
		for _, av := range apiVersions {
			out = append(out, ScopedKindTarget{Clusters: clusters, Kind: k, APIVersion: av})
		}
		for _, ag := range apiGroups {
			out = append(out, ScopedKindTarget{Clusters: clusters, Kind: k, APIGroup: ag})
		}
	}
	return out
}

func buildKindlessTargets(clusters, apiVersions, apiGroups []string) []ScopedKindTarget {
	out := make([]ScopedKindTarget, 0, len(apiVersions)+len(apiGroups))
	for _, av := range apiVersions {
		out = append(out, ScopedKindTarget{Clusters: clusters, APIVersion: av})
	}
	for _, ag := range apiGroups {
		out = append(out, ScopedKindTarget{Clusters: clusters, APIGroup: ag})
	}
	return out
}

// TailRequest configures a bounded, cursor-resumable live stream tail suitable
// for MCP agents, CLI tailers, and stateless HTTP clients.
type TailRequest struct {
	SavedQueryID    string
	Filter          *Filter
	AfterSequence   uint64
	Wait            time.Duration
	MaxRecords      int
	IncludeSnapshot bool
}

// TailResult holds the records, anomalies, exact next sequence cursor, and
// diagnostics captured during one bounded TailStream call.
type TailResult struct {
	Records        []Record
	Anomalies      []AnomalyEvent
	NextSequence   uint64
	OldestSequence uint64
	ResyncRequired bool
	WaitedMs       int64
	DroppedCount   uint64
	SavedQuery     *SavedStreamQuery
	EffectiveQuery string
	HorizonStats   HorizonStats
}

// PeekEffectiveFilter resolves an optional savedQueryID merged with override
// without incrementing usage counters (for authorization pre-checks).
func (e *Engine) PeekEffectiveFilter(savedQueryID string, override *Filter) (Filter, *SavedStreamQuery, error) {
	id := strings.TrimSpace(savedQueryID)
	if id == "" {
		if override == nil {
			return Filter{}, nil, nil
		}
		return override.Clone(), nil, nil
	}
	sq, ok := e.savedQueries.Get(id)
	if !ok {
		return Filter{}, nil, fmt.Errorf("%w: %s", ErrSavedQueryNotFound, id)
	}
	base := sq.Filter.ToFilter()
	return MergeFilters(&base, override), &sq, nil
}

// ResolveEffectiveFilter resolves an optional savedQueryID (recording usage)
// and merges any inline override filter on top of it.
func (e *Engine) ResolveEffectiveFilter(savedQueryID string, override *Filter) (Filter, *SavedStreamQuery, error) {
	merged, sq, err := e.PeekEffectiveFilter(savedQueryID, override)
	if err != nil {
		return Filter{}, nil, err
	}
	if sq != nil {
		e.savedQueries.RecordUse(sq.ID)
	}
	return merged, sq, nil
}

// Tail opens a bounded, cursor-resumable live subscription against the stream
// engine, dynamically activating on-demand CRD watches for the duration of the
// call and returning an exact NextSequence cursor for continuous streaming.
func (e *Engine) Tail(ctx context.Context, req *TailRequest) (*TailResult, error) {
	if e.closed.Load() {
		return nil, errors.New("stream engine is closed")
	}
	if req == nil {
		req = &TailRequest{}
	}
	filter, savedQuery, err := e.ResolveEffectiveFilter(req.SavedQueryID, req.Filter)
	if err != nil {
		return nil, err
	}

	maxRecs := clampTailRecords(req.MaxRecords)
	wait := clampTailWait(req.Wait)
	includeSnap := req.IncludeSnapshot && req.AfterSequence == 0

	started := e.cfg.Now()
	sub := e.Subscribe(&filter, req.AfterSequence, includeSnap, maxRecs)
	if sub == nil {
		return nil, errors.New("stream engine is closed")
	}
	defer sub.Close()

	state := collectTailState(ctx, sub, req.AfterSequence, includeSnap, maxRecs, wait)
	horizonStats := e.Stats()
	if horizonStats.LatestSequence > state.nextSeq {
		state.nextSeq = horizonStats.LatestSequence
	}
	return &TailResult{
		Records:        state.records,
		Anomalies:      state.anomalies,
		NextSequence:   state.nextSeq,
		OldestSequence: sub.OldestSeq,
		ResyncRequired: state.resync,
		WaitedMs:       max(e.cfg.Now().Sub(started).Milliseconds(), int64(0)),
		DroppedCount:   sub.Stats().Dropped,
		SavedQuery:     savedQuery,
		EffectiveQuery: filter.Search,
		HorizonStats:   horizonStats,
	}, nil
}

type tailBatchState struct {
	records   []Record
	anomalies []AnomalyEvent
	nextSeq   uint64
	resync    bool
}

func collectTailState(
	ctx context.Context,
	sub *Subscription,
	afterSeq uint64,
	includeSnap bool,
	maxRecs int,
	wait time.Duration,
) tailBatchState {
	records, anomalies, nextSeq := collectInitialTailItems(sub, maxRecs)
	resync := sub.ResyncRequired
	if shouldTailWait(wait, len(records), maxRecs, afterSeq, includeSnap) {
		live := waitForTailEvents(ctx, sub, maxRecs-len(records), wait)
		records = append(records, live.records...)
		anomalies = mergeTailAnomalies(anomalies, live.anomalies)
		nextSeq = max(nextSeq, live.nextSeq)
		resync = resync || live.resync
	}
	return tailBatchState{records: records, anomalies: anomalies, nextSeq: nextSeq, resync: resync}
}

func shouldTailWait(wait time.Duration, have, maxRecs int, afterSeq uint64, includeSnap bool) bool {
	if wait <= 0 || have >= maxRecs {
		return false
	}
	return afterSeq > 0 || !includeSnap || have == 0
}

func clampTailRecords(n int) int {
	if n <= 0 {
		return defaultTailMaxRecords
	}
	return min(n, maxTailRecords)
}

func clampTailWait(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return min(d, maxTailWait)
}

func collectInitialTailItems(sub *Subscription, maxRecs int) (records []Record, anomalies []AnomalyEvent, nextSeq uint64) {
	nextSeq = sub.CurrentSeq
	initial := sub.Replayed
	if len(initial) == 0 {
		initial = sub.Snapshot
	}
	if len(initial) > maxRecs {
		initial = initial[len(initial)-maxRecs:]
	}
	if len(initial) > 0 {
		records = make([]Record, len(initial))
		copy(records, initial)
		for i := range records {
			if records[i].Sequence > nextSeq {
				nextSeq = records[i].Sequence
			}
		}
	}
	if len(sub.ActiveAnom) > 0 {
		anomalies = append([]AnomalyEvent(nil), sub.ActiveAnom...)
	}
	return records, anomalies, nextSeq
}

func waitForTailEvents(
	ctx context.Context,
	sub *Subscription,
	remaining int,
	wait time.Duration,
) tailBatchState {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()

	var state tailBatchState
	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	armIdle := func() {
		if idleTimer == nil {
			idleTimer = time.NewTimer(tailIdleFlushWindow)
			idleCh = idleTimer.C
		}
	}
	defer func() {
		if idleTimer != nil {
			idleTimer.Stop()
		}
	}()

	for len(state.records) < remaining {
		if stepTailWait(ctx, sub, deadline.C, idleCh, armIdle, &state) {
			return state
		}
	}
	return state
}

func stepTailWait(
	ctx context.Context,
	sub *Subscription,
	deadlineC, idleC <-chan time.Time,
	armIdle func(),
	state *tailBatchState,
) (done bool) {
	select {
	case <-ctx.Done():
		return true
	case <-deadlineC:
		return true
	case <-idleC:
		return true
	case rec, ok := <-sub.Records:
		if !ok {
			return true
		}
		state.records = append(state.records, rec)
		state.nextSeq = max(state.nextSeq, rec.Sequence)
		armIdle()
	case ev, ok := <-sub.Anomalies:
		if !ok {
			return true
		}
		state.anomalies = append(state.anomalies, ev)
		armIdle()
	case <-sub.Overflow:
		state.resync = true
	}
	return false
}

func mergeTailAnomalies(existing, incoming []AnomalyEvent) []AnomalyEvent {
	if len(incoming) == 0 {
		return existing
	}
	byID := make(map[string]int, len(existing)+len(incoming))
	out := append([]AnomalyEvent(nil), existing...)
	for i := range out {
		byID[out[i].ID] = i
	}
	for i := range incoming {
		if idx, ok := byID[incoming[i].ID]; ok {
			out[idx] = incoming[i]
		} else {
			byID[incoming[i].ID] = len(out)
			out = append(out, incoming[i])
		}
	}
	return out
}

func sliceToFilterMap(values []string) map[string]bool {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]bool, len(values))
	for _, v := range values {
		if clean := strings.TrimSpace(v); clean != "" {
			out[clean] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func filterMapToSortedSlice(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v && strings.TrimSpace(k) != "" {
			out = append(out, strings.TrimSpace(k))
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}
