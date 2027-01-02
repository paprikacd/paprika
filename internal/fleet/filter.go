package fleet

import (
	"slices"
	"sort"

	"k8s.io/apimachinery/pkg/types"
)

// ProjectSet is the request-scoped set of projects a caller may read.
// Visibility always derives from this set; capabilities never grant visibility.
type ProjectSet map[ProjectKey]struct{}

// Capability is an authorization-provider-neutral action a caller may perform.
type Capability uint8

const (
	CapabilityUnspecified     Capability = 0
	CapabilityApplicationSync Capability = 1
	CapabilityReleaseRollback Capability = 2
	CapabilityGateApprove     Capability = 3
	CapabilityPipelineRetry   Capability = 4
	CapabilityRolloutHold     Capability = 5
	CapabilityResourcePatch   Capability = 6
	CapabilityDriftIgnore     Capability = 7
)

// CapabilitySet contains actions authorized within one project.
type CapabilitySet map[Capability]struct{}

// QueryScope is calculated by the API authorization layer for every request.
// An empty Projects set intentionally fails closed.
type QueryScope struct {
	Projects              ProjectSet
	CapabilitiesByProject map[ProjectKey]CapabilitySet
	// Limits narrows a project to some of its applications. A project without
	// an entry is authorized whole.
	Limits map[ProjectKey]ApplicationLimit
}

// ApplicationLimit is what a caller may see and do in a project they were not
// given whole. Both are asked for an application's name.
type ApplicationLimit struct {
	Visible      func(name string) bool
	Capabilities map[Capability]func(name string) bool
}

// Authorizes reports whether the caller may see the application called name in
// project.
func (s QueryScope) Authorizes(project ProjectKey, name string) bool {
	if _, authorized := s.Projects[project]; !authorized {
		return false
	}
	limit, limited := s.Limits[project]
	return !limited || limit.Visible(name)
}

// ApplicationCapabilities is SortedCapabilities for one application.
func (s QueryScope) ApplicationCapabilities(app *ApplicationSummary) []Capability {
	limit, limited := s.Limits[app.Project]
	if !limited {
		return s.SortedCapabilities(app.Project)
	}
	capabilities := make([]Capability, 0, len(limit.Capabilities))
	if !s.Authorizes(app.Project, app.Identity.Name) {
		return capabilities
	}
	for capability, allows := range limit.Capabilities {
		if allows(app.Identity.Name) {
			capabilities = append(capabilities, capability)
		}
	}
	slices.Sort(capabilities)
	return capabilities
}

// SortedCapabilities returns a stable copy of the capabilities for an
// authorized project. Capability entries for a project outside Projects are
// ignored so they cannot accidentally become a visibility signal.
func (s QueryScope) SortedCapabilities(project ProjectKey) []Capability {
	if _, authorized := s.Projects[project]; !authorized {
		return []Capability{}
	}

	set := s.CapabilitiesByProject[project]
	capabilities := make([]Capability, 0, len(set))
	for capability := range set {
		if capability != CapabilityUnspecified {
			capabilities = append(capabilities, capability)
		}
	}
	sort.Slice(capabilities, func(i, j int) bool {
		return capabilities[i] < capabilities[j]
	})
	return capabilities
}

// ApplicationFilter is an exact, provider-neutral fleet filter. Values in one
// field are ORed; non-empty fields are ANDed with every other field.
type ApplicationFilter struct {
	Projects      []ProjectKey
	Namespaces    []string
	Clusters      []ClusterKey
	Stages        []string
	Health        []Health
	Sync          []SyncState
	ReleaseStates []ReleaseState
	RolloutStates []RolloutState
	SourceTypes   []SourceType
}

// Normalized returns a deterministically sorted and de-duplicated copy.
func (f *ApplicationFilter) Normalized() ApplicationFilter {
	return ApplicationFilter{
		Projects:      sortedUniqueObjectKeys(f.Projects),
		Namespaces:    sortedUniqueOrdered(f.Namespaces),
		Clusters:      sortedUniqueObjectKeys(f.Clusters),
		Stages:        sortedUniqueOrdered(f.Stages),
		Health:        sortedUniqueOrdered(f.Health),
		Sync:          sortedUniqueOrdered(f.Sync),
		ReleaseStates: sortedUniqueOrdered(f.ReleaseStates),
		RolloutStates: sortedUniqueOrdered(f.RolloutStates),
		SourceTypes:   sortedUniqueOrdered(f.SourceTypes),
	}
}

// isEmpty reports whether no filter dimension is constrained.
func (f *ApplicationFilter) isEmpty() bool {
	return len(f.Projects) == 0 &&
		len(f.Namespaces) == 0 &&
		len(f.Clusters) == 0 &&
		len(f.Stages) == 0 &&
		len(f.Health) == 0 &&
		len(f.Sync) == 0 &&
		len(f.ReleaseStates) == 0 &&
		len(f.RolloutStates) == 0 &&
		len(f.SourceTypes) == 0
}

// idSelection represents either every application in the Snapshot (without
// materializing a full-fleet IDSet copy) or an explicit IDSet subset.
type idSelection struct {
	all bool
	ids IDSet
}

func (sel idSelection) count(s *Snapshot) int {
	if sel.all {
		return len(s.Applications)
	}
	return len(sel.ids)
}

func (sel idSelection) countUint64(s *Snapshot) uint64 {
	if sel.all {
		return uint64(len(s.Applications))
	}
	return uint64(len(sel.ids))
}

func (sel idSelection) forEach(s *Snapshot, fn func(id types.NamespacedName)) {
	if sel.all {
		for id := range s.Applications {
			fn(id)
		}
		return
	}
	for id := range sel.ids {
		fn(id)
	}
}

func (sel idSelection) sortedIDs(s *Snapshot) []types.NamespacedName {
	if !sel.all {
		return sortedIDs(sel.ids)
	}
	keys := make([]types.NamespacedName, 0, len(s.Applications))
	for id := range s.Applications {
		keys = append(keys, id)
	}
	sort.Slice(keys, func(i, j int) bool {
		return compareObjectKeys(keys[i], keys[j]) < 0
	})
	return keys
}

type searchSelection struct {
	selection idSelection
	matches   map[types.NamespacedName]SearchMatch
}

// FilterResult keeps the candidate identities and exact search tuples together
// so later sorting can retain relevance without recomputing or using floats.
type FilterResult struct {
	IDs     IDSet
	Matches map[types.NamespacedName]SearchMatch
}

// FilterApplications authorizes first, searches only within that set, then
// applies exact filter dimensions. It never reads mutable Kubernetes state.
func (s *Snapshot) FilterApplications(
	scope QueryScope,
	//nolint:gocritic // Public query methods consistently accept an immutable value object.
	filter ApplicationFilter,
	search string,
) (FilterResult, error) {
	searched, err := s.authorizedSearch(scope, search)
	if err != nil {
		return FilterResult{}, err
	}

	normalized := filter.Normalized()
	ids := s.applyNormalizedFilter(idSelection{ids: searched.IDs}, &normalized).ids
	return retainFilterMatches(ids, searched.Matches), nil
}

func (s *Snapshot) allApplicationsAuthorized(scope QueryScope) bool {
	if len(scope.Limits) > 0 || len(scope.Projects) < len(s.ByProject) {
		return false
	}
	total := 0
	for project, ids := range s.ByProject {
		if _, ok := scope.Projects[project]; !ok {
			return false
		}
		total += len(ids)
	}
	return total == len(s.Applications)
}

func (s *Snapshot) authorizedIDSet(scope QueryScope) IDSet {
	total := 0
	for project := range scope.Projects {
		total += len(s.ByProject[project])
	}
	if total == 0 {
		return make(IDSet)
	}
	authorized := make(IDSet, total)
	for project := range scope.Projects {
		for id := range s.ByProject[project] {
			if _, exists := s.Applications[id]; exists {
				authorized[id] = struct{}{}
			}
		}
	}
	for project := range scope.Limits {
		for id := range s.ByProject[project] {
			if !scope.Authorizes(project, id.Name) {
				delete(authorized, id)
			}
		}
	}
	return authorized
}

// authorizedSelection computes authorized candidates once per query. When
// normalizedSearch is empty and wantMatches is false, it skips Search,
// neutralMatches sorting, and full-fleet IDSet copying whenever all
// applications are authorized.
func (s *Snapshot) authorizedSelection(
	scope QueryScope,
	normalizedSearch string,
	wantMatches bool,
) (searchSelection, error) {
	if normalizedSearch == "" && !wantMatches {
		if s.allApplicationsAuthorized(scope) {
			return searchSelection{selection: idSelection{all: true}}, nil
		}
		return searchSelection{selection: idSelection{ids: s.authorizedIDSet(scope)}}, nil
	}
	searched, err := s.authorizedSearch(scope, normalizedSearch)
	if err != nil {
		return searchSelection{}, err
	}
	return searchSelection{
		selection: idSelection{ids: searched.IDs},
		matches:   searched.Matches,
	}, nil
}

func (s *Snapshot) applyNormalizedFilter(base idSelection, normalized *ApplicationFilter) idSelection {
	if normalized.isEmpty() {
		return base
	}
	sel := base
	sel = intersectSelection(sel, s.ByProject, normalized.Projects)
	sel = intersectSelection(sel, s.ByNamespace, normalized.Namespaces)
	sel = intersectSelection(sel, s.ByCluster, normalized.Clusters)
	sel = intersectSelection(sel, s.ByStage, normalized.Stages)
	sel = intersectSelection(sel, s.ByHealth, normalized.Health)
	sel = intersectSelection(sel, s.BySync, normalized.Sync)
	sel = intersectSelection(sel, s.ByRelease, normalized.ReleaseStates)
	sel = intersectSelection(sel, s.ByRollout, normalized.RolloutStates)
	sel = intersectSelection(sel, s.BySourceType, normalized.SourceTypes)
	return sel
}

func (s *Snapshot) authorizedSearch(scope QueryScope, search string) (FilterResult, error) {
	authorized := s.authorizedIDSet(scope)
	matches, err := s.Search(search, authorized)
	if err != nil {
		return FilterResult{}, err
	}

	result := FilterResult{
		IDs:     make(IDSet, len(matches)),
		Matches: make(map[types.NamespacedName]SearchMatch, len(matches)),
	}
	for i := range matches {
		result.IDs[matches[i].Identity] = struct{}{}
		result.Matches[matches[i].Identity] = matches[i]
	}
	return result, nil
}

func retainFilterMatches(ids IDSet, matches map[types.NamespacedName]SearchMatch) FilterResult {
	retained := make(map[types.NamespacedName]SearchMatch, len(ids))
	for id := range ids {
		if match, ok := matches[id]; ok {
			retained[id] = match
		}
	}
	return FilterResult{IDs: ids, Matches: retained}
}

func intersectSelection[K comparable](candidates idSelection, index map[K]IDSet, selected []K) idSelection {
	if len(selected) == 0 {
		return candidates
	}
	if candidates.all {
		if len(selected) == 1 {
			return idSelection{ids: index[selected[0]]}
		}
		return idSelection{ids: unionPostings(index, selected)}
	}
	return idSelection{ids: intersectPostings(candidates.ids, index, selected)}
}

func intersectPostings[K comparable](candidates IDSet, index map[K]IDSet, selected []K) IDSet {
	if len(selected) == 0 {
		return candidates
	}
	if len(candidates) == 0 {
		return make(IDSet)
	}
	if len(selected) == 1 {
		return candidates.Intersect(index[selected[0]])
	}
	result := make(IDSet, min(len(candidates), postingSizeSum(index, selected)))
	for id := range candidates {
		if idInAnyPosting(id, index, selected) {
			result[id] = struct{}{}
		}
	}
	return result
}

func postingSizeSum[K comparable](index map[K]IDSet, selected []K) int {
	total := 0
	for _, value := range selected {
		total += len(index[value])
	}
	return total
}

func idInAnyPosting[K comparable](id types.NamespacedName, index map[K]IDSet, selected []K) bool {
	for _, value := range selected {
		if _, ok := index[value][id]; ok {
			return true
		}
	}
	return false
}

func unionPostings[K comparable](index map[K]IDSet, selected []K) IDSet {
	union := make(IDSet, postingSizeSum(index, selected))
	for _, value := range selected {
		for id := range index[value] {
			union[id] = struct{}{}
		}
	}
	return union
}

func sortedUniqueObjectKeys(values []types.NamespacedName) []types.NamespacedName {
	result := append([]types.NamespacedName(nil), values...)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Namespace != result[j].Namespace {
			return result[i].Namespace < result[j].Namespace
		}
		return result[i].Name < result[j].Name
	})
	return compactSorted(result)
}

func sortedUniqueOrdered[T interface {
	~string | ~uint8
}](values []T) []T {
	result := append([]T(nil), values...)
	sort.Slice(result, func(i, j int) bool {
		return result[i] < result[j]
	})
	return compactSorted(result)
}

func compactSorted[T comparable](values []T) []T {
	if len(values) == 0 {
		return []T{}
	}

	write := 1
	for read := 1; read < len(values); read++ {
		if values[read] != values[write-1] {
			values[write] = values[read]
			write++
		}
	}
	return values[:write]
}
