package fleet

import (
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"sort"
	"sync"

	"k8s.io/apimachinery/pkg/types"
)

const defaultSnapshotQueryCacheEntries = 256

type cachedFleetResult struct {
	appPage *ApplicationPage
	fMap    *FleetMap
	matrix  *FleetMatrix
	status  *Status
}

// snapshotQueryCache memoizes deterministic, authorization-scoped query results
// for one immutable Snapshot generation. Replacing or copy-on-write editing a
// Snapshot allocates a fresh cache, so entries never outlive their generation.
type snapshotQueryCache struct {
	mu          sync.RWMutex
	maxEntries  int
	entries     map[[32]byte]cachedFleetResult
	order       [][32]byte
	nextEvict   int
	projectKeys []ProjectKey
	hasProjKeys bool
}

func newSnapshotQueryCache(maxEntries int) *snapshotQueryCache {
	if maxEntries <= 0 {
		return nil
	}
	return &snapshotQueryCache{
		maxEntries: maxEntries,
		entries:    make(map[[32]byte]cachedFleetResult),
		order:      make([][32]byte, 0, maxEntries),
	}
}

func (c *snapshotQueryCache) getApplicationPage(key [32]byte) (ApplicationPage, bool) {
	if c == nil {
		return ApplicationPage{}, false
	}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || entry.appPage == nil {
		return ApplicationPage{}, false
	}
	return cloneApplicationPage(entry.appPage), true
}

func (c *snapshotQueryCache) putApplicationPage(key [32]byte, page *ApplicationPage) {
	if c == nil || page == nil {
		return
	}
	copied := cloneApplicationPage(page)
	c.put(key, cachedFleetResult{appPage: &copied})
}

func (c *snapshotQueryCache) getFleetMap(key [32]byte) (FleetMap, bool) {
	if c == nil {
		return FleetMap{}, false
	}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || entry.fMap == nil {
		return FleetMap{}, false
	}
	return cloneFleetMap(entry.fMap), true
}

func (c *snapshotQueryCache) putFleetMap(key [32]byte, result *FleetMap) {
	if c == nil || result == nil {
		return
	}
	copied := cloneFleetMap(result)
	c.put(key, cachedFleetResult{fMap: &copied})
}

func (c *snapshotQueryCache) getFleetMatrix(key [32]byte) (FleetMatrix, bool) {
	if c == nil {
		return FleetMatrix{}, false
	}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || entry.matrix == nil {
		return FleetMatrix{}, false
	}
	return cloneFleetMatrix(entry.matrix), true
}

func (c *snapshotQueryCache) putFleetMatrix(key [32]byte, result *FleetMatrix) {
	if c == nil || result == nil {
		return
	}
	copied := cloneFleetMatrix(result)
	c.put(key, cachedFleetResult{matrix: &copied})
}

func (c *snapshotQueryCache) getStatus(key [32]byte) (Status, bool) {
	if c == nil {
		return Status{}, false
	}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || entry.status == nil {
		return Status{}, false
	}
	return cloneFleetStatus(entry.status), true
}

func (c *snapshotQueryCache) putStatus(key [32]byte, result *Status) {
	if c == nil || result == nil {
		return
	}
	copied := cloneFleetStatus(result)
	c.put(key, cachedFleetResult{status: &copied})
}

func (c *snapshotQueryCache) put(key [32]byte, entry cachedFleetResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		return
	}
	if len(c.order) < c.maxEntries {
		c.order = append(c.order, key)
		c.entries[key] = entry
		return
	}
	evicted := c.order[c.nextEvict]
	delete(c.entries, evicted)
	c.order[c.nextEvict] = key
	c.nextEvict = (c.nextEvict + 1) % c.maxEntries
	c.entries[key] = entry
}

func (c *snapshotQueryCache) len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}

func (c *snapshotQueryCache) cachedProjectKeys(compute func() []ProjectKey) []ProjectKey {
	if c == nil {
		return compute()
	}
	c.mu.RLock()
	if c.hasProjKeys {
		keys := c.projectKeys
		c.mu.RUnlock()
		return keys
	}
	c.mu.RUnlock()

	computed := compute()
	c.mu.Lock()
	if !c.hasProjKeys {
		c.projectKeys = computed
		c.hasProjKeys = true
	}
	keys := c.projectKeys
	c.mu.Unlock()
	return keys
}

func applicationQueryCacheKey(
	scope QueryScope,
	normalized *ApplicationQuery,
	cursor string,
) ([32]byte, bool) {
	if len(scope.Limits) > 0 {
		return [32]byte{}, false
	}
	h := sha256.New()
	writeCacheByte(h, 'A')
	writeScopeKey(h, scope, true)
	writeFilterKey(h, &normalized.Filter)
	writeCacheString(h, normalized.Search)
	writeCacheByte(h, byte(normalized.Sort))
	writeCacheByte(h, byte(normalized.Direction))
	writeCacheUint64(h, uint64(normalized.PageSize))
	writeCacheString(h, cursor)
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, true
}

func mapQueryCacheKey(
	scope QueryScope,
	filter *ApplicationFilter,
	normalizedSearch string,
	group GroupDimension,
	sizeMetric SizeMetric,
) ([32]byte, bool) {
	if len(scope.Limits) > 0 {
		return [32]byte{}, false
	}
	h := sha256.New()
	writeCacheByte(h, 'M')
	writeScopeKey(h, scope, false)
	writeFilterKey(h, filter)
	writeCacheString(h, normalizedSearch)
	writeCacheByte(h, byte(group))
	writeCacheByte(h, byte(sizeMetric))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, true
}

func matrixQueryCacheKey(
	scope QueryScope,
	filter *ApplicationFilter,
	normalizedSearch string,
	rowGroup, columnGroup GroupDimension,
	sizeMetric SizeMetric,
) ([32]byte, bool) {
	if len(scope.Limits) > 0 {
		return [32]byte{}, false
	}
	h := sha256.New()
	writeCacheByte(h, 'X')
	writeScopeKey(h, scope, false)
	writeFilterKey(h, filter)
	writeCacheString(h, normalizedSearch)
	writeCacheByte(h, byte(rowGroup))
	writeCacheByte(h, byte(columnGroup))
	writeCacheByte(h, byte(sizeMetric))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, true
}

func statusQueryCacheKey(
	scope QueryScope,
	filter *ApplicationFilter,
	attentionLimit uint32,
) ([32]byte, bool) {
	if len(scope.Limits) > 0 {
		return [32]byte{}, false
	}
	h := sha256.New()
	writeCacheByte(h, 'S')
	writeScopeKey(h, scope, true)
	writeFilterKey(h, filter)
	writeCacheUint64(h, uint64(attentionLimit))
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, true
}

func writeScopeKey(h hash.Hash, scope QueryScope, includeCapabilities bool) {
	projects := make([]ProjectKey, 0, len(scope.Projects))
	for project := range scope.Projects {
		projects = append(projects, project)
	}
	sort.Slice(projects, func(i, j int) bool {
		return compareObjectKeys(projects[i], projects[j]) < 0
	})
	writeObjectKeys(h, projects)
	if !includeCapabilities {
		return
	}
	for _, project := range projects {
		caps := scope.SortedCapabilities(project)
		writeUint8Slice(h, caps)
	}
}

func writeFilterKey(h hash.Hash, filter *ApplicationFilter) {
	writeObjectKeys(h, filter.Projects)
	writeStringSlice(h, filter.Namespaces)
	writeObjectKeys(h, filter.Clusters)
	writeStringSlice(h, filter.Stages)
	writeUint8Slice(h, filter.Health)
	writeUint8Slice(h, filter.Sync)
	writeUint8Slice(h, filter.ReleaseStates)
	writeUint8Slice(h, filter.RolloutStates)
	writeUint8Slice(h, filter.SourceTypes)
}

func writeObjectKeys(h hash.Hash, keys []types.NamespacedName) {
	writeCacheUint64(h, uint64(len(keys)))
	for _, key := range keys {
		writeCacheString(h, key.Namespace)
		writeCacheString(h, key.Name)
	}
}

func writeStringSlice(h hash.Hash, values []string) {
	writeCacheUint64(h, uint64(len(values)))
	for _, value := range values {
		writeCacheString(h, value)
	}
}

func writeUint8Slice[T ~uint8](h hash.Hash, values []T) {
	writeCacheUint64(h, uint64(len(values)))
	if len(values) == 0 {
		return
	}
	buf := make([]byte, len(values))
	for idx, value := range values {
		buf[idx] = byte(value)
	}
	_, _ = h.Write(buf)
}

func writeCacheString(h hash.Hash, s string) {
	writeCacheUint64(h, uint64(len(s)))
	_, _ = h.Write([]byte(s))
}

func writeCacheUint64(h hash.Hash, value uint64) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], value)
	_, _ = h.Write(buf[:])
}

func writeCacheByte(h hash.Hash, value byte) {
	var buf [1]byte
	buf[0] = value
	_, _ = h.Write(buf[:])
}

func cloneApplicationPage(source *ApplicationPage) ApplicationPage {
	clone := ApplicationPage{
		Applications: make([]ApplicationQueryResult, len(source.Applications)),
		Total:        source.Total,
		NextCursor:   source.NextCursor,
		Generation:   source.Generation,
	}
	if source.Facets != nil {
		clone.Facets = append([]FacetBucket(nil), source.Facets...)
	}
	for idx := range source.Applications {
		entry := &source.Applications[idx]
		var caps []Capability
		if entry.Capabilities != nil {
			caps = append([]Capability(nil), entry.Capabilities...)
		}
		clone.Applications[idx] = ApplicationQueryResult{
			Summary:      cloneQueryApplicationSummary(&entry.Summary),
			Capabilities: caps,
		}
	}
	return clone
}

func cloneFleetMap(source *FleetMap) FleetMap {
	clone := FleetMap{
		Roots:      cloneFleetMapNodes(source.Roots),
		Total:      source.Total,
		Generation: source.Generation,
	}
	if source.Facets != nil {
		clone.Facets = append([]FacetBucket(nil), source.Facets...)
	}
	return clone
}

func cloneFleetMapNodes(nodes []FleetMapNode) []FleetMapNode {
	if nodes == nil {
		return nil
	}
	cloned := make([]FleetMapNode, len(nodes))
	for idx := range nodes {
		node := nodes[idx]
		if node.Health != nil {
			node.Health = append([]HealthBucket(nil), node.Health...)
		}
		node.Children = cloneFleetMapNodes(node.Children)
		cloned[idx] = node
	}
	return cloned
}

func cloneFleetMatrix(source *FleetMatrix) FleetMatrix {
	clone := FleetMatrix{
		Total:      source.Total,
		Generation: source.Generation,
	}
	if source.Rows != nil {
		clone.Rows = append([]FleetMatrixHeader(nil), source.Rows...)
	}
	if source.Columns != nil {
		clone.Columns = append([]FleetMatrixHeader(nil), source.Columns...)
	}
	if source.Facets != nil {
		clone.Facets = append([]FacetBucket(nil), source.Facets...)
	}
	if source.Cells != nil {
		clone.Cells = make([]FleetMatrixCell, len(source.Cells))
		for idx := range source.Cells {
			cell := source.Cells[idx]
			if cell.Health != nil {
				cell.Health = append([]HealthBucket(nil), cell.Health...)
			}
			clone.Cells[idx] = cell
		}
	}
	return clone
}

func cloneFleetStatus(source *Status) Status {
	clone := Status{
		Generation:       source.Generation,
		Total:            source.Total,
		Health:           cloneMap(source.Health),
		Sync:             cloneMap(source.Sync),
		AttentionTotal:   source.AttentionTotal,
		HasMoreAttention: source.HasMoreAttention,
	}
	if source.Attention != nil {
		clone.Attention = make([]ApplicationQueryResult, len(source.Attention))
		for idx := range source.Attention {
			entry := &source.Attention[idx]
			var caps []Capability
			if entry.Capabilities != nil {
				caps = append([]Capability(nil), entry.Capabilities...)
			}
			clone.Attention[idx] = ApplicationQueryResult{
				Summary:      cloneQueryApplicationSummary(&entry.Summary),
				Capabilities: caps,
			}
		}
	}
	return clone
}
