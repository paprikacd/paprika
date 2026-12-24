package stream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextensionsclientset "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	defaultSchemaCacheTTL    = 5 * time.Minute
	defaultCRDDiscoveryLimit = 5 * time.Second
	maxCRDSchemaDepth        = 6
	maxCRDSchemaFields       = 220
	maxSchemaEnumValues      = 24
	maxObservedFieldSamples  = 8
	maxRuntimeSampleRecords  = 1200
)

// SchemaCategory classifies a resource or signal type exposed to the CEL rule builder.
type SchemaCategory string

const (
	SchemaCategorySignal     SchemaCategory = "stream_signal"
	SchemaCategoryK8sBuiltin SchemaCategory = "k8s_builtin"
	SchemaCategoryClusterCRD SchemaCategory = "cluster_crd"
)

// TriggerSchemaField describes one selectable/autocompletable field on a CRD,
// Kubernetes built-in resource, or stream telemetry signal.
type TriggerSchemaField struct {
	Path             string
	CELExpr          string
	ValueType        string // string, int, double, bool, list, map, object
	Description      string
	EnumValues       []string
	ExampleValues    []string
	RequiresHasCheck bool
	Source           string // openapi, printer_column, observed, builtin, signal
	ArrayItemType    string // object, string, int, double, bool (for list fields)
	PreserveUnknown  bool   // true for x-kubernetes-preserve-unknown-fields / open maps
}

// TriggerSchemaType describes a cluster CRD, built-in Kubernetes kind, or stream
// signal type with its typed fields for CEL rule construction and autocomplete.
type TriggerSchemaType struct {
	ID          string
	Kind        string
	APIVersion  string
	Group       string
	Version     string
	Resource    string
	Category    SchemaCategory
	Description string
	Clusters    []string
	Namespaced  bool
	SignalHint  string
	Fields      []TriggerSchemaField
	FieldCount  int
}

// TriggerSchemaRuntimeValues holds live values observed in the Query Horizon so
// CEL rule builders can autocomplete real namespaces, apps, metrics, and reasons.
type TriggerSchemaRuntimeValues struct {
	Clusters       []string
	Namespaces     []string
	Applications   []string
	MetricNames    []string
	Reasons        []string
	LabelKeys      []string
	AnnotationKeys []string
	Sources        []string
	Kinds          []string
}

// TriggerSchemaSnapshot is the complete catalog returned to the UI and MCP tools.
type TriggerSchemaSnapshot struct {
	Types         []TriggerSchemaType
	RuntimeValues TriggerSchemaRuntimeValues
	RefreshedAt   time.Time
}

type cachedClusterDiscovery struct {
	result    clusterDiscoveryResult
	fetchedAt time.Time
}

type gvrIndexEntry struct {
	GVR        schema.GroupVersionResource
	Kind       string
	APIVersion string
	IsCRD      bool
}

type cachedClusterGVRs struct {
	entries   []gvrIndexEntry
	fetchedAt time.Time
}

// SchemaCatalog discovers live Kubernetes API resources (built-in kinds,
// aggregated APIs, and CRDs with live OpenAPI v3 schemas, printer columns,
// namespaces, and open-schema custom fields) directly from attached clusters'
// Kubernetes APIs, combining them with stream signals and live runtime hints.
type SchemaCatalog struct {
	horizon *Horizon
	nowFn   func() time.Time

	mu                sync.RWMutex
	clusters          map[string]ClusterSchemaClients
	clusterDiscovery  map[string]*cachedClusterDiscovery
	clusterGVRs       map[string]*cachedClusterGVRs
	openAPICache      *openAPIGroupCache
	cachedBuiltins    []TriggerSchemaType
	cachedCRDs        []TriggerSchemaType
	cachedNamespaces  []string
	cachedAnnotations []string
	hasLiveBuiltins   bool
	refreshedAt       time.Time
	gvrKindByKey      sync.Map // gvrCacheKey -> Kind (lock-free hot lookup for crdEntity)

	runtimeMu          sync.RWMutex
	cachedRuntimeRev   uint64
	cachedRuntimeValid bool
	cachedRuntimeVals  TriggerSchemaRuntimeValues
	cachedObserved     map[string]*observedKindSchema
}

// NewSchemaCatalog constructs a SchemaCatalog backed by horizon.
func NewSchemaCatalog(horizon *Horizon, nowFn func() time.Time) *SchemaCatalog {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &SchemaCatalog{
		horizon:          horizon,
		nowFn:            nowFn,
		clusters:         make(map[string]ClusterSchemaClients),
		clusterDiscovery: make(map[string]*cachedClusterDiscovery),
		clusterGVRs:      make(map[string]*cachedClusterGVRs),
		openAPICache:     newOpenAPIGroupCache(),
	}
}

// RegisterCluster binds an apiextensions clientset for live CRD schema discovery.
func (sc *SchemaCatalog) RegisterCluster(cluster string, client apiextensionsclientset.Interface) {
	if sc == nil || client == nil {
		return
	}
	name := canonicalCluster(cluster)
	sc.mu.Lock()
	existing := sc.clusters[name]
	existing.APIExtensions = client
	sc.clusters[name] = existing
	delete(sc.clusterDiscovery, name)
	delete(sc.clusterGVRs, name)
	sc.refreshedAt = time.Time{} // invalidate merged snapshot only; other clusters stay cached
	sc.mu.Unlock()
}

// RegisterClusterClients binds the full Kubernetes Discovery, OpenAPI v3,
// apiextensions, core, and dynamic clients for live cluster schema discovery.
func (sc *SchemaCatalog) RegisterClusterClients(cluster string, clients ClusterSchemaClients) {
	if sc == nil {
		return
	}
	if clients.Discovery == nil && clients.APIExtensions == nil && clients.Core == nil && clients.Dynamic == nil {
		return
	}
	name := canonicalCluster(cluster)
	sc.mu.Lock()
	existing := sc.clusters[name]
	if clients.Discovery != nil {
		existing.Discovery = clients.Discovery
	}
	if clients.APIExtensions != nil {
		existing.APIExtensions = clients.APIExtensions
	}
	if clients.Core != nil {
		existing.Core = clients.Core
	}
	if clients.Dynamic != nil {
		existing.Dynamic = clients.Dynamic
	}
	sc.clusters[name] = existing
	delete(sc.clusterDiscovery, name)
	delete(sc.clusterGVRs, name)
	sc.refreshedAt = time.Time{}
	sc.mu.Unlock()
}

// RegisterClusterFromConfig constructs Kubernetes Discovery, OpenAPI v3,
// apiextensions, core, and dynamic clients from cfg for live API schema discovery.
func (sc *SchemaCatalog) RegisterClusterFromConfig(cluster string, cfg *rest.Config) {
	sc.RegisterClusterFromSourceWithHTTP(cluster, cfg, nil, nil, nil)
}

// RegisterClusterFromSource binds live Kubernetes API discovery clients from
// cfg and/or existing typed/dynamic clients attached by K8sStreamer.
func (sc *SchemaCatalog) RegisterClusterFromSource(
	cluster string,
	cfg *rest.Config,
	typed kubernetes.Interface,
	dyn dynamic.Interface,
) {
	sc.RegisterClusterFromSourceWithHTTP(cluster, cfg, nil, typed, dyn)
}

// RegisterClusterFromSourceWithHTTP binds live Kubernetes API discovery clients
// reusing httpClient when provided so Discovery and APIExtensions share the
// cluster's existing HTTP/2 connection pool instead of creating extra transports.
func (sc *SchemaCatalog) RegisterClusterFromSourceWithHTTP(
	cluster string,
	cfg *rest.Config,
	httpClient *http.Client,
	typed kubernetes.Interface,
	dyn dynamic.Interface,
) {
	if sc == nil {
		return
	}
	clients := ClusterSchemaClients{
		Core:    typed,
		Dynamic: dyn,
	}
	if typed != nil {
		clients.Discovery = typed.Discovery()
	}
	if cfg != nil {
		populateClusterClientsFromConfig(cfg, httpClient, &clients)
	}
	sc.RegisterClusterClients(cluster, clients)
}

func populateClusterClientsFromConfig(cfg *rest.Config, httpClient *http.Client, clients *ClusterSchemaClients) {
	cp := rest.CopyConfig(cfg)
	cp.Timeout = defaultCRDDiscoveryLimit
	cp.ContentType = "application/json"
	cp.AcceptContentTypes = "application/json"
	if httpClient != nil {
		populateClusterClientsWithHTTP(cp, httpClient, clients)
		return
	}
	populateClusterClientsDefault(cp, clients)
}

func populateClusterClientsWithHTTP(cp *rest.Config, httpClient *http.Client, clients *ClusterSchemaClients) {
	if disc, err := discovery.NewDiscoveryClientForConfigAndClient(cp, httpClient); err == nil {
		clients.Discovery = disc
	}
	if ext, err := apiextensionsclientset.NewForConfigAndClient(cp, httpClient); err == nil {
		clients.APIExtensions = ext
	}
	if clients.Core == nil {
		if core, err := kubernetes.NewForConfigAndClient(cp, httpClient); err == nil {
			clients.Core = core
		}
	}
	if clients.Dynamic == nil {
		if d, err := dynamic.NewForConfigAndClient(cp, httpClient); err == nil {
			clients.Dynamic = d
		}
	}
}

func populateClusterClientsDefault(cp *rest.Config, clients *ClusterSchemaClients) {
	if disc, err := discovery.NewDiscoveryClientForConfig(cp); err == nil {
		clients.Discovery = disc
	}
	if ext, err := apiextensionsclientset.NewForConfig(cp); err == nil {
		clients.APIExtensions = ext
	}
	if clients.Core == nil {
		if core, err := kubernetes.NewForConfig(cp); err == nil {
			clients.Core = core
		}
	}
	if clients.Dynamic == nil {
		if d, err := dynamic.NewForConfig(cp); err == nil {
			clients.Dynamic = d
		}
	}
}

// UnregisterCluster removes a detached cluster from Kubernetes API schema discovery.
func (sc *SchemaCatalog) UnregisterCluster(cluster string) {
	if sc == nil {
		return
	}
	name := canonicalCluster(cluster)
	sc.mu.Lock()
	delete(sc.clusters, name)
	delete(sc.clusterDiscovery, name)
	delete(sc.clusterGVRs, name)
	sc.refreshedAt = time.Time{}
	sc.mu.Unlock()
}

// KindForGVR returns the exact CamelCase Kubernetes Kind discovered for gvr
// (lock-free, O(1)) so PartialObjectMetadata informers stamp authentic Kinds
// like "ScaledObject", "HTTPRoute", and "ExternalSecret".
func (sc *SchemaCatalog) KindForGVR(gvr schema.GroupVersionResource) string {
	if sc == nil || gvr.Resource == "" {
		return ""
	}
	if raw, ok := sc.gvrKindByKey.Load(gvrCacheKey(gvr)); ok {
		if kind, okStr := raw.(string); okStr {
			return kind
		}
	}
	return ""
}

// ResolveResourceGVR resolves any Kubernetes Kind (built-in resource, aggregated
// API, or CRD) and optional apiVersion using the lightweight cached per-cluster
// GVR index (avoiding OpenAPI v3 and Dynamic.List overhead).
func (sc *SchemaCatalog) ResolveResourceGVR(ctx context.Context, kind, apiVersion string) (schema.GroupVersionResource, bool) {
	if sc == nil || strings.TrimSpace(kind) == "" {
		return schema.GroupVersionResource{}, false
	}
	entries := sc.ensureClusterGVRIndex(ctx, "")
	if gvr, ok := matchGVRInIndex(entries, kind, apiVersion); ok {
		return gvr, true
	}
	return schema.GroupVersionResource{}, false
}

// ResolveResourceGVRForCluster resolves a Kind/apiVersion checking clusterName's
// per-cluster GVR cache first (O(1) on cluster attach without rescanning the
// other N-1 clusters in the fleet), falling back to already-cached fleet GVRs.
func (sc *SchemaCatalog) ResolveResourceGVRForCluster(ctx context.Context, clusterName, kind, apiVersion string) (schema.GroupVersionResource, bool) {
	if sc == nil || strings.TrimSpace(kind) == "" {
		return schema.GroupVersionResource{}, false
	}
	if gvr, ok := matchGVRInIndex(sc.cachedFleetGVREntries(), kind, apiVersion); ok {
		return gvr, true
	}
	entries := sc.ensureClusterGVRIndex(ctx, canonicalCluster(clusterName))
	return matchGVRInIndex(entries, kind, apiVersion)
}

// ResolveMatchingGVRs returns all distinct discovered CRD/resource GVRs matching
// the given Kind, apiVersion, and/or apiGroup (supporting subscription-driven
// dynamic CRD watching like `kind:Certificate`, `group:cert-manager.io`, or
// `kind:Cluster api_version:postgresql.cnpg.io/v1`).
func (sc *SchemaCatalog) ResolveMatchingGVRs(ctx context.Context, clusterName, kind, apiVersion, apiGroup string) []schema.GroupVersionResource {
	if sc == nil {
		return nil
	}
	cleanKind := strings.TrimSpace(kind)
	cleanAPI := strings.TrimSpace(apiVersion)
	cleanGrp := strings.TrimSpace(apiGroup)
	if cleanKind == "" && cleanAPI == "" && cleanGrp == "" {
		return nil
	}
	entries := sc.ensureClusterGVRIndex(ctx, canonicalClusterOrEmpty(clusterName))
	return filterMatchingGVRs(entries, cleanKind, cleanAPI, cleanGrp)
}

func filterMatchingGVRs(entries []gvrIndexEntry, cleanKind, cleanAPI, cleanGrp string) []schema.GroupVersionResource {
	seen := make(map[string]struct{}, 4)
	var out []schema.GroupVersionResource
	for i := range entries {
		e := &entries[i]
		if !gvrEntryMatches(e, cleanKind, cleanAPI, cleanGrp) {
			continue
		}
		k := gvrCacheKey(e.GVR)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, e.GVR)
	}
	return out
}

func gvrEntryMatches(e *gvrIndexEntry, cleanKind, cleanAPI, cleanGrp string) bool {
	if e.GVR.Resource == "" {
		return false
	}
	if cleanKind != "" && !strings.EqualFold(e.Kind, cleanKind) {
		return false
	}
	if cleanAPI != "" && !strings.EqualFold(e.APIVersion, cleanAPI) {
		return false
	}
	return cleanGrp == "" || strings.EqualFold(extractAPIGroup(e.APIVersion), cleanGrp)
}

func canonicalClusterOrEmpty(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	return canonicalCluster(name)
}

func (sc *SchemaCatalog) cachedFleetGVREntries() []gvrIndexEntry {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	var out []gvrIndexEntry
	for _, cached := range sc.clusterGVRs {
		if cached != nil {
			out = append(out, cached.entries...)
		}
	}
	return out
}

func (sc *SchemaCatalog) ensureClusterGVRIndex(ctx context.Context, targetCluster string) []gvrIndexEntry {
	now := sc.nowFn()
	missing, clients := sc.findStaleGVRClusters(targetCluster, now)
	if len(missing) > 0 {
		fetched := fetchMissingClusterGVRs(ctx, missing, clients)
		sc.storeClusterGVRs(missing, fetched, now)
	}
	return sc.readCachedGVRIndex(targetCluster)
}

func (sc *SchemaCatalog) findStaleGVRClusters(targetCluster string, now time.Time) (missing []string, clients map[string]ClusterSchemaClients) {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	clients = make(map[string]ClusterSchemaClients)
	check := func(name string, cli ClusterSchemaClients) {
		if cached := sc.clusterGVRs[name]; cached == nil || now.Sub(cached.fetchedAt) >= defaultSchemaCacheTTL {
			missing = append(missing, name)
			clients[name] = cli
		}
	}
	if targetCluster != "" {
		if cli, ok := sc.clusters[targetCluster]; ok {
			check(targetCluster, cli)
		}
		return missing, clients
	}
	for name, cli := range sc.clusters {
		check(name, cli)
	}
	sort.Strings(missing)
	return missing, clients
}

func fetchMissingClusterGVRs(ctx context.Context, missing []string, clients map[string]ClusterSchemaClients) [][]gvrIndexEntry {
	fetched := make([][]gvrIndexEntry, len(missing))
	workers := min(max(clusterDiscoveryWorkers*2, 8), len(missing))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, name := range missing {
		wg.Add(1)
		go func(idx int, cli ClusterSchemaClients) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			fetched[idx] = discoverClusterGVRsLight(ctx, cli)
		}(i, clients[name])
	}
	wg.Wait()
	return fetched
}

func (sc *SchemaCatalog) storeClusterGVRs(missing []string, fetched [][]gvrIndexEntry, now time.Time) {
	sc.mu.Lock()
	for i, name := range missing {
		sc.clusterGVRs[name] = &cachedClusterGVRs{entries: fetched[i], fetchedAt: now}
		for j := range fetched[i] {
			if fetched[i][j].Kind != "" {
				sc.gvrKindByKey.Store(gvrCacheKey(fetched[i][j].GVR), fetched[i][j].Kind)
			}
		}
	}
	sc.mu.Unlock()
}

func (sc *SchemaCatalog) readCachedGVRIndex(targetCluster string) []gvrIndexEntry {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	if targetCluster != "" {
		if cached := sc.clusterGVRs[targetCluster]; cached != nil {
			return append([]gvrIndexEntry(nil), cached.entries...)
		}
		return nil
	}
	var out []gvrIndexEntry
	for _, cached := range sc.clusterGVRs {
		if cached != nil {
			out = append(out, cached.entries...)
		}
	}
	return out
}

// discoverClusterGVRsLight performs fast GVR-only discovery without fetching
// OpenAPI v3 documents, namespaces, or Dynamic.List CRD samples.
func discoverClusterGVRsLight(ctx context.Context, cli ClusterSchemaClients) []gvrIndexEntry {
	seen := make(map[string]struct{}, 32)
	out := collectDiscoveryGVRs(ctx, cli.Discovery, seen)
	if len(out) == 0 && cli.APIExtensions != nil {
		out = collectCRDListGVRs(ctx, cli.APIExtensions, seen)
	}
	return out
}

func collectDiscoveryGVRs(ctx context.Context, disc discovery.DiscoveryInterface, seen map[string]struct{}) []gvrIndexEntry {
	if disc == nil {
		return nil
	}
	resources := listPreferredAPIResources(ctx, disc, nil)
	out := make([]gvrIndexEntry, 0, len(resources))
	for i := range resources {
		r := &resources[i]
		gvr := schema.GroupVersionResource{Group: r.Group, Version: r.Version, Resource: r.Resource}
		key := gvrCacheKey(gvr)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, gvrIndexEntry{GVR: gvr, Kind: r.Kind, APIVersion: r.APIVersion, IsCRD: r.IsCRD})
	}
	return out
}

func collectCRDListGVRs(ctx context.Context, ext apiextensionsclientset.Interface, seen map[string]struct{}) []gvrIndexEntry {
	listCtx, cancel := context.WithTimeout(ctx, defaultCRDDiscoveryLimit)
	defer cancel()
	list, err := ext.ApiextensionsV1().CustomResourceDefinitions().List(listCtx, metav1.ListOptions{})
	if err != nil || list == nil {
		return nil
	}
	out := make([]gvrIndexEntry, 0, len(list.Items))
	for i := range list.Items {
		entry, ok := crdToGVRIndexEntry(&list.Items[i])
		if !ok {
			continue
		}
		key := gvrCacheKey(entry.GVR)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, entry)
	}
	return out
}

func crdToGVRIndexEntry(crd *apiextensionsv1.CustomResourceDefinition) (gvrIndexEntry, bool) {
	ver := pickPreferredCRDVersion(crd.Spec.Versions)
	if ver == nil || crd.Spec.Names.Kind == "" || crd.Spec.Names.Plural == "" {
		return gvrIndexEntry{}, false
	}
	return gvrIndexEntry{
		GVR:        schema.GroupVersionResource{Group: crd.Spec.Group, Version: ver.Name, Resource: crd.Spec.Names.Plural},
		Kind:       crd.Spec.Names.Kind,
		APIVersion: crd.Spec.Group + "/" + ver.Name,
		IsCRD:      true,
	}, true
}

func matchGVRInIndex(entries []gvrIndexEntry, kind, apiVersion string) (schema.GroupVersionResource, bool) {
	cleanKind := strings.TrimSpace(kind)
	cleanAPI := strings.TrimSpace(apiVersion)
	var fallbackCRD, fallbackBuiltin *gvrIndexEntry
	for i := range entries {
		e := &entries[i]
		if !strings.EqualFold(e.Kind, cleanKind) || e.GVR.Resource == "" {
			continue
		}
		if cleanAPI != "" && strings.EqualFold(e.APIVersion, cleanAPI) {
			return e.GVR, true
		}
		fallbackCRD, fallbackBuiltin = pickGVRFallback(e, fallbackCRD, fallbackBuiltin)
	}
	return resolveGVRFallback(fallbackCRD, fallbackBuiltin)
}

func pickGVRFallback(e, crd, builtin *gvrIndexEntry) (nextCRD, nextBuiltin *gvrIndexEntry) {
	if e.IsCRD && crd == nil {
		return e, builtin
	}
	if !e.IsCRD && builtin == nil {
		return crd, e
	}
	return crd, builtin
}

func resolveGVRFallback(crd, builtin *gvrIndexEntry) (schema.GroupVersionResource, bool) {
	if crd != nil {
		return crd.GVR, true
	}
	if builtin != nil {
		return builtin.GVR, true
	}
	return schema.GroupVersionResource{}, false
}

// ResolveCRDGVR resolves a Kubernetes Kind (and optional apiVersion) against
// discovered Kubernetes API resources and CRDs.
func (sc *SchemaCatalog) ResolveCRDGVR(ctx context.Context, kind, apiVersion string) (schema.GroupVersionResource, bool) {
	return sc.ResolveResourceGVR(ctx, kind, apiVersion)
}

type k8sDiscoverySnapshot struct {
	Builtins        []TriggerSchemaType
	CRDs            []TriggerSchemaType
	Namespaces      []string
	Annotations     []string
	HasLiveBuiltins bool
	RefreshedAt     time.Time
}

// Snapshot returns the full CEL schema catalog discovered directly from
// attached clusters' Kubernetes Discovery & OpenAPI v3 APIs, merged with
// stream telemetry signals and live runtime hints.
func (sc *SchemaCatalog) Snapshot(ctx context.Context, refresh bool) TriggerSchemaSnapshot {
	return sc.SnapshotFiltered(ctx, refresh, SchemaFilterOptions{})
}

// SnapshotFiltered returns a filtered CEL schema catalog without cloning
// unmatched Kubernetes types or their OpenAPI v3 fields. When opts.OmitFields
// is true, zero TriggerSchemaField slices are cloned.
func (sc *SchemaCatalog) SnapshotFiltered(ctx context.Context, refresh bool, opts SchemaFilterOptions) TriggerSchemaSnapshot {
	if sc == nil {
		return TriggerSchemaSnapshot{}
	}
	disc := sc.discoveredFromK8sAPI(ctx, refresh)
	runtimeVals, observedByKind := sc.collectRuntimeSnapshot()
	if len(disc.Namespaces) > 0 {
		runtimeVals.Namespaces = mergeUniqueStrings(disc.Namespaces, runtimeVals.Namespaces, 256)
		sort.Strings(runtimeVals.Namespaces)
	}
	if len(disc.Annotations) > 0 {
		runtimeVals.AnnotationKeys = mergeUniqueStrings(runtimeVals.AnnotationKeys, disc.Annotations, 64)
		sort.Strings(runtimeVals.AnnotationKeys)
	}

	builtins := disc.Builtins
	var fallbackClusters []string
	if !disc.HasLiveBuiltins {
		builtins = cachedBuiltinK8sSchemaTypes()
		fallbackClusters = runtimeVals.Clusters
	}
	crds := disc.CRDs
	signals := streamSignalSchemaTypes()
	synthetic := synthesizeObservedCRDTypes(builtins, crds, observedByKind)

	types := assembleFilteredTypes(signals, builtins, crds, synthetic, observedByKind, fallbackClusters, opts)
	return TriggerSchemaSnapshot{
		Types:         types,
		RuntimeValues: runtimeVals,
		RefreshedAt:   disc.RefreshedAt,
	}
}

func assembleFilteredTypes(
	signals, builtins, crds, synthetic []TriggerSchemaType,
	observedByKind map[string]*observedKindSchema,
	fallbackClusters []string,
	opts SchemaFilterOptions,
) []TriggerSchemaType {
	cleanKind := strings.TrimSpace(opts.Kind)
	cleanCat := strings.TrimSpace(opts.Category)
	cleanSearch := strings.ToLower(strings.TrimSpace(opts.Search))
	cleanFieldQ := strings.ToLower(strings.TrimSpace(opts.FieldSearch))

	out := make([]TriggerSchemaType, 0, min(len(signals)+len(builtins)+len(crds)+len(synthetic), 128))
	appendGroup := func(group []TriggerSchemaType, allowObserved bool, clusters []string) {
		for i := range group {
			t := &group[i]
			if !matchesSchemaTypeFilter(t, cleanKind, cleanCat, cleanSearch) {
				continue
			}
			out = append(out, materializeSchemaType(t, observedByKind, clusters, allowObserved, opts.OmitFields, cleanFieldQ))
		}
	}
	appendGroup(signals, false, nil)
	appendGroup(builtins, true, fallbackClusters)
	appendGroup(crds, true, nil)
	appendGroup(synthetic, false, nil)
	return out
}

func materializeSchemaType(
	src *TriggerSchemaType,
	observedByKind map[string]*observedKindSchema,
	fallbackClusters []string,
	allowObserved, omitFields bool,
	fieldQ string,
) TriggerSchemaType {
	cp := *src
	if len(cp.Clusters) == 0 && len(fallbackClusters) > 0 {
		cp.Clusters = fallbackClusters
	}
	var obs *observedKindSchema
	if allowObserved && len(observedByKind) > 0 {
		obs = observedByKind[strings.ToLower(src.Kind)]
	}
	totalFields := len(src.Fields)
	if omitFields {
		cp.Fields = nil
		cp.FieldCount = countMergedFieldTotal(src.Fields, obs)
		return cp
	}
	if obs != nil && len(obs.fields) > 0 {
		cp.Fields = cloneSchemaFields(src.Fields)
		mergeObservedFieldsIntoType(&cp, obs)
		totalFields = len(cp.Fields)
	}
	cp.FieldCount = totalFields
	if fieldQ != "" {
		cp.Fields = filterSchemaFields(cp.Fields, fieldQ)
	}
	return cp
}

func countMergedFieldTotal(base []TriggerSchemaField, obs *observedKindSchema) int {
	if obs == nil || len(obs.fields) == 0 {
		return len(base)
	}
	known := make(map[string]struct{}, len(base))
	for i := range base {
		known[base[i].CELExpr] = struct{}{}
	}
	extra := 0
	for path := range obs.fields {
		if _, exists := known[path]; !exists {
			extra++
		}
	}
	return len(base) + extra
}

func cloneSchemaFields(in []TriggerSchemaField) []TriggerSchemaField {
	if len(in) == 0 {
		return nil
	}
	out := make([]TriggerSchemaField, len(in))
	for i := range in {
		f := in[i]
		f.EnumValues = append([]string(nil), f.EnumValues...)
		f.ExampleValues = append([]string(nil), f.ExampleValues...)
		out[i] = f
	}
	return out
}

// discoveredFromK8sAPI returns immutable cached K8s discovery slices without
// deep-cloning all OpenAPI v3 fields on hot read paths. Per-cluster discovery
// results are cached incrementally so attaching cluster N only discovers cluster N.
func (sc *SchemaCatalog) discoveredFromK8sAPI(ctx context.Context, refresh bool) k8sDiscoverySnapshot {
	now := sc.nowFn()
	if snap, ok := sc.loadFreshDiscoverySnapshot(now, refresh); ok {
		return snap
	}
	names, cachedResults, toDiscover := sc.partitionDiscoveryClusters(now, refresh)
	if len(toDiscover) > 0 {
		sc.discoverAndCacheMissing(ctx, toDiscover, cachedResults, now)
	}
	fresh := mergeAllClusterDiscoveryResults(names, cachedResults)
	sc.storeMergedDiscoverySnapshot(&fresh, now)
	fresh.RefreshedAt = now
	return fresh
}

func (sc *SchemaCatalog) loadFreshDiscoverySnapshot(now time.Time, refresh bool) (k8sDiscoverySnapshot, bool) {
	if refresh {
		return k8sDiscoverySnapshot{}, false
	}
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	if sc.refreshedAt.IsZero() || now.Sub(sc.refreshedAt) >= defaultSchemaCacheTTL {
		return k8sDiscoverySnapshot{}, false
	}
	return k8sDiscoverySnapshot{
		Builtins:        sc.cachedBuiltins,
		CRDs:            sc.cachedCRDs,
		Namespaces:      sc.cachedNamespaces,
		Annotations:     sc.cachedAnnotations,
		HasLiveBuiltins: sc.hasLiveBuiltins,
		RefreshedAt:     sc.refreshedAt,
	}, true
}

func (sc *SchemaCatalog) partitionDiscoveryClusters(now time.Time, refresh bool) (
	names []string,
	cachedResults map[string]clusterDiscoveryResult,
	toDiscover map[string]ClusterSchemaClients,
) {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	names = sortedClusterClientNames(sc.clusters)
	toDiscover = make(map[string]ClusterSchemaClients)
	cachedResults = make(map[string]clusterDiscoveryResult, len(names))
	for _, name := range names {
		cached := sc.clusterDiscovery[name]
		if !refresh && cached != nil && now.Sub(cached.fetchedAt) < defaultSchemaCacheTTL {
			cachedResults[name] = cached.result
		} else {
			toDiscover[name] = sc.clusters[name]
		}
	}
	return names, cachedResults, toDiscover
}

func (sc *SchemaCatalog) discoverAndCacheMissing(
	ctx context.Context,
	toDiscover map[string]ClusterSchemaClients,
	cachedResults map[string]clusterDiscoveryResult,
	now time.Time,
) {
	missingNames := sortedClusterClientNames(toDiscover)
	freshMissing := discoverClustersConcurrently(ctx, missingNames, toDiscover, sc.openAPICache)
	sc.mu.Lock()
	for i, name := range missingNames {
		sc.clusterDiscovery[name] = &cachedClusterDiscovery{result: freshMissing[i], fetchedAt: now}
		cachedResults[name] = freshMissing[i]
		sc.indexDiscoveredKinds(freshMissing[i].Types)
	}
	sc.mu.Unlock()
}

func (sc *SchemaCatalog) indexDiscoveredKinds(types []TriggerSchemaType) {
	for j := range types {
		t := &types[j]
		if t.Resource != "" && t.Kind != "" {
			sc.gvrKindByKey.Store(gvrCacheKey(t.gvr()), t.Kind)
		}
	}
}

func (sc *SchemaCatalog) storeMergedDiscoverySnapshot(fresh *k8sDiscoverySnapshot, now time.Time) {
	sc.mu.Lock()
	sc.cachedBuiltins = fresh.Builtins
	sc.cachedCRDs = fresh.CRDs
	sc.cachedNamespaces = fresh.Namespaces
	sc.cachedAnnotations = fresh.Annotations
	sc.hasLiveBuiltins = fresh.HasLiveBuiltins
	sc.refreshedAt = now
	sc.mu.Unlock()
}

func mergeAllClusterDiscoveryResults(names []string, results map[string]clusterDiscoveryResult) k8sDiscoverySnapshot {
	if len(names) == 0 {
		return k8sDiscoverySnapshot{}
	}
	byKey := make(map[string]*TriggerSchemaType, 64)
	clusterSets := make(map[string]map[string]struct{}, 64)
	nsSet := make(map[string]struct{}, 32)
	annSet := make(map[string]struct{}, 32)
	hasLiveBuiltins := false

	for _, clusterName := range names {
		res := results[clusterName]
		hasLiveBuiltins = hasLiveBuiltins || res.HasK8sBuiltins
		mergeClusterDiscoveryResult(clusterName, &res, byKey, clusterSets, nsSet, annSet)
	}

	builtins, crds := partitionAndSortDiscoveredTypes(byKey, clusterSets)
	return k8sDiscoverySnapshot{
		Builtins:        builtins,
		CRDs:            crds,
		Namespaces:      sortedMapKeys(nsSet),
		Annotations:     sortedMapKeys(annSet),
		HasLiveBuiltins: hasLiveBuiltins,
	}
}

func discoverClustersConcurrently(
	ctx context.Context,
	names []string,
	clusters map[string]ClusterSchemaClients,
	openAPICache *openAPIGroupCache,
) []clusterDiscoveryResult {
	results := make([]clusterDiscoveryResult, len(names))
	if len(names) == 1 {
		results[0] = discoverClusterFromK8sAPI(ctx, names[0], clusters[names[0]], openAPICache)
		return results
	}
	sem := make(chan struct{}, min(clusterDiscoveryWorkers, len(names)))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(idx int, clusterName string, cli ClusterSchemaClients) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = discoverClusterFromK8sAPI(ctx, clusterName, cli, openAPICache)
		}(i, name, clusters[name])
	}
	wg.Wait()
	return results
}

func sortedClusterClientNames(clusters map[string]ClusterSchemaClients) []string {
	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func mergeClusterDiscoveryResult(
	clusterName string,
	res *clusterDiscoveryResult,
	byKey map[string]*TriggerSchemaType,
	clusterSets map[string]map[string]struct{},
	nsSet, annSet map[string]struct{},
) {
	for i := range res.Types {
		mergeDiscoveredCRD(byKey, clusterSets, &res.Types[i], clusterName)
	}
	for _, ns := range res.Namespaces {
		nsSet[ns] = struct{}{}
	}
	for _, ak := range res.AnnotationKeys {
		annSet[ak] = struct{}{}
	}
}

func partitionAndSortDiscoveredTypes(
	byKey map[string]*TriggerSchemaType,
	clusterSets map[string]map[string]struct{},
) (builtins, crds []TriggerSchemaType) {
	for id, item := range byKey {
		item.Clusters = sortedMapKeys(clusterSets[id])
		if item.Category == SchemaCategoryK8sBuiltin {
			builtins = append(builtins, *item)
		} else {
			crds = append(crds, *item)
		}
	}
	sort.Slice(builtins, func(i, j int) bool {
		ri, rj := builtinSortRank(builtins[i].Kind), builtinSortRank(builtins[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if builtins[i].Kind != builtins[j].Kind {
			return builtins[i].Kind < builtins[j].Kind
		}
		return builtins[i].APIVersion < builtins[j].APIVersion
	})
	sort.Slice(crds, func(i, j int) bool {
		if crds[i].Kind != crds[j].Kind {
			return crds[i].Kind < crds[j].Kind
		}
		return crds[i].APIVersion < crds[j].APIVersion
	})
	return builtins, crds
}

func mergeDiscoveredCRD(
	byKey map[string]*TriggerSchemaType,
	clusterSets map[string]map[string]struct{},
	parsed *TriggerSchemaType,
	clusterName string,
) {
	if existing, ok := byKey[parsed.ID]; ok {
		clusterSets[parsed.ID][clusterName] = struct{}{}
		if len(parsed.Fields) > len(existing.Fields) {
			existing.Fields = parsed.Fields
		}
		return
	}
	cp := *parsed
	byKey[parsed.ID] = &cp
	clusterSets[parsed.ID] = map[string]struct{}{clusterName: {}}
}

func parseCRDToSchemaType(crd *apiextensionsv1.CustomResourceDefinition, clusterName string) (TriggerSchemaType, bool) {
	if crd == nil || crd.Spec.Names.Kind == "" {
		return TriggerSchemaType{}, false
	}
	ver := pickPreferredCRDVersion(crd.Spec.Versions)
	if ver == nil {
		return TriggerSchemaType{}, false
	}
	apiVersion := ver.Name
	if crd.Spec.Group != "" {
		apiVersion = crd.Spec.Group + "/" + ver.Name
	}
	var rootSchema *apiextensionsv1.JSONSchemaProps
	if ver.Schema != nil {
		rootSchema = ver.Schema.OpenAPIV3Schema
	}
	fields := extractCRDVersionFields(rootSchema, ver.AdditionalPrinterColumns)
	desc := ""
	if rootSchema != nil {
		desc = firstSentence(rootSchema.Description, 180)
	}
	if desc == "" {
		desc = "Cluster CustomResourceDefinition " + crd.Name
	}
	return TriggerSchemaType{
		ID:          "crd:" + apiVersion + "/" + crd.Spec.Names.Kind,
		Kind:        crd.Spec.Names.Kind,
		APIVersion:  apiVersion,
		Group:       crd.Spec.Group,
		Version:     ver.Name,
		Resource:    crd.Spec.Names.Plural,
		Category:    SchemaCategoryClusterCRD,
		Description: desc,
		Clusters:    []string{clusterName},
		Namespaced:  crd.Spec.Scope != apiextensionsv1.ClusterScoped,
		SignalHint:  string(crdSignalKind(crd.Spec.Names.Plural)),
		Fields:      fields,
	}, true
}

func pickPreferredCRDVersion(versions []apiextensionsv1.CustomResourceDefinitionVersion) *apiextensionsv1.CustomResourceDefinitionVersion {
	for i := range versions {
		if versions[i].Storage && versions[i].Served {
			return &versions[i]
		}
	}
	for i := range versions {
		if versions[i].Served {
			return &versions[i]
		}
	}
	if len(versions) > 0 {
		return &versions[0]
	}
	return nil
}

func extractCRDVersionFields(root *apiextensionsv1.JSONSchemaProps, cols []apiextensionsv1.CustomResourceColumnDefinition) []TriggerSchemaField {
	openAPIFields := extractOpenAPIFields(root)
	printerFields := extractPrinterColumnFields(cols, openAPIFields)
	combined := make([]TriggerSchemaField, 0, len(printerFields)+len(openAPIFields)+12)
	combined = append(combined, printerFields...)
	combined = append(combined, openAPIFields...)
	combined = append(combined, defaultK8sCommonFields()...)
	return deduplicateSchemaFields(combined)
}

func extractPrinterColumnFields(cols []apiextensionsv1.CustomResourceColumnDefinition, existing []TriggerSchemaField) []TriggerSchemaField {
	if len(cols) == 0 {
		return nil
	}
	byPath := make(map[string]TriggerSchemaField, len(existing))
	for i := range existing {
		byPath[existing[i].Path] = existing[i]
	}
	out := make([]TriggerSchemaField, 0, len(cols))
	for i := range cols {
		col := &cols[i]
		path := normalizePrinterJSONPath(col.JSONPath)
		if path == "" {
			continue
		}
		if matched, ok := byPath[path]; ok {
			matched.Source = "printer_column"
			if matched.Description == "" && col.Description != "" {
				matched.Description = firstSentence(col.Description, 140)
			}
			out = append(out, matched)
			continue
		}
		out = append(out, TriggerSchemaField{
			Path:             path,
			CELExpr:          path,
			ValueType:        normalizePrinterColumnType(col.Type),
			Description:      firstSentence(firstNonEmpty(col.Description, "CRD printer column "+col.Name), 140),
			RequiresHasCheck: true,
			Source:           "printer_column",
		})
	}
	return out
}

func normalizePrinterJSONPath(raw string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), ".")
	if trimmed == "" || strings.ContainsAny(trimmed, "[]()*?@ ") {
		return ""
	}
	if strings.HasPrefix(trimmed, "metadata.creationTimestamp") {
		return ""
	}
	return trimmed
}

func normalizePrinterColumnType(colType string) string {
	if mapped, ok := openAPIScalarTypes[colType]; ok {
		return mapped
	}
	return "string"
}

func extractOpenAPIFields(root *apiextensionsv1.JSONSchemaProps) []TriggerSchemaField {
	if root == nil || len(root.Properties) == 0 {
		return nil
	}
	fields := make([]TriggerSchemaField, 0, 64)
	for _, sec := range prioritizedTopSections(root.Properties) {
		if len(fields) >= maxCRDSchemaFields {
			break
		}
		prop := root.Properties[sec]
		walkSchemaProps(sec, &prop, 1, &fields)
	}
	return fields
}

func prioritizedTopSections(props map[string]apiextensionsv1.JSONSchemaProps) []string {
	var out []string
	for _, pref := range []string{"status", "spec"} {
		if _, ok := props[pref]; ok {
			out = append(out, pref)
		}
	}
	var rest []string
	for k := range props {
		if k != "status" && k != "spec" && k != "apiVersion" && k != "kind" && k != "metadata" {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func walkSchemaProps(prefix string, prop *apiextensionsv1.JSONSchemaProps, depth int, out *[]TriggerSchemaField) {
	if prop == nil || len(*out) >= maxCRDSchemaFields || depth > maxCRDSchemaDepth {
		return
	}
	if prop.Type == "array" {
		walkArraySchemaProp(prefix, prop, depth, out)
		return
	}
	if len(prop.Properties) == 0 {
		*out = append(*out, schemaPropToField(prefix, prop))
		return
	}
	if prop.XPreserveUnknownFields != nil && *prop.XPreserveUnknownFields {
		*out = append(*out, schemaPropToField(prefix, prop))
	}
	walkContainerChildren(prefix, prop.Properties, depth, out)
}

func walkContainerChildren(prefix string, props map[string]apiextensionsv1.JSONSchemaProps, depth int, out *[]TriggerSchemaField) {
	containers := appendLeafSchemaProps(prefix, props, out)
	if depth >= maxCRDSchemaDepth {
		return
	}
	for _, k := range containers {
		if len(*out) >= maxCRDSchemaFields {
			return
		}
		child := props[k]
		walkSchemaProps(prefix+"."+k, &child, depth+1, out)
	}
}

func walkArraySchemaProp(prefix string, prop *apiextensionsv1.JSONSchemaProps, depth int, out *[]TriggerSchemaField) {
	field := schemaPropToField(prefix, prop)
	var itemSchema *apiextensionsv1.JSONSchemaProps
	if prop.Items != nil && prop.Items.Schema != nil {
		itemSchema = prop.Items.Schema
		if len(itemSchema.Properties) > 0 {
			field.ArrayItemType = "object"
		} else {
			field.ArrayItemType = normalizeOpenAPIType(itemSchema)
		}
	}
	*out = append(*out, field)
	if itemSchema == nil || len(itemSchema.Properties) == 0 || depth >= maxCRDSchemaDepth {
		return
	}
	// Walk object array element fields as `prefix[].field` so visual rules and
	// CEL autocomplete can build `.exists(item, ...)` predicates on CRD arrays
	// like `status.conditions`, `status.healthChecks`, and `spec.strategy.canary.steps`.
	containers := appendLeafSchemaProps(prefix+"[]", itemSchema.Properties, out)
	if depth+1 >= maxCRDSchemaDepth {
		return
	}
	for _, k := range containers {
		if len(*out) >= maxCRDSchemaFields {
			return
		}
		child := itemSchema.Properties[k]
		walkSchemaProps(prefix+"[]."+k, &child, depth+2, out)
	}
}

func appendLeafSchemaProps(prefix string, props map[string]apiextensionsv1.JSONSchemaProps, out *[]TriggerSchemaField) []string {
	var containers []string
	for _, k := range sortedPropKeys(props) {
		if len(*out) >= maxCRDSchemaFields {
			return containers
		}
		child := props[k]
		if child.Type == "array" || len(child.Properties) > 0 {
			containers = append(containers, k)
			continue
		}
		*out = append(*out, schemaPropToField(prefix+"."+k, &child))
	}
	return containers
}

func schemaPropToField(path string, prop *apiextensionsv1.JSONSchemaProps) TriggerSchemaField {
	valType := normalizeOpenAPIType(prop)
	preserve := (prop.XPreserveUnknownFields != nil && *prop.XPreserveUnknownFields) ||
		(prop.AdditionalProperties != nil && prop.AdditionalProperties.Allows)
	return TriggerSchemaField{
		Path:             path,
		CELExpr:          path,
		ValueType:        valType,
		Description:      firstSentence(prop.Description, 140),
		EnumValues:       extractSchemaEnums(prop.Enum),
		RequiresHasCheck: true,
		Source:           "openapi",
		PreserveUnknown:  preserve,
	}
}

var openAPIScalarTypes = map[string]string{
	"integer": "int",
	"number":  "double",
	"boolean": "bool",
	"array":   "list",
	"string":  "string",
}

func normalizeOpenAPIType(prop *apiextensionsv1.JSONSchemaProps) string {
	if mapped, ok := openAPIScalarTypes[prop.Type]; ok {
		return mapped
	}
	if prop.AdditionalProperties != nil && prop.AdditionalProperties.Allows {
		return "map"
	}
	if prop.Type == "object" {
		return "object"
	}
	return "string"
}

func extractSchemaEnums(enums []apiextensionsv1.JSON) []string {
	if len(enums) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(enums), maxSchemaEnumValues))
	for i := range enums {
		if len(out) >= maxSchemaEnumValues {
			break
		}
		var s string
		if err := json.Unmarshal(enums[i].Raw, &s); err == nil && s != "" {
			out = append(out, s)
			continue
		}
		raw := strings.TrimSpace(string(enums[i].Raw))
		if raw != "" && raw != "null" {
			out = append(out, raw)
		}
	}
	return out
}

func sortedPropKeys(props map[string]apiextensionsv1.JSONSchemaProps) []string {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func deduplicateSchemaFields(in []TriggerSchemaField) []TriggerSchemaField {
	seen := make(map[string]struct{}, len(in))
	out := make([]TriggerSchemaField, 0, len(in))
	for i := range in {
		if _, dup := seen[in[i].CELExpr]; dup {
			continue
		}
		seen[in[i].CELExpr] = struct{}{}
		out = append(out, in[i])
	}
	return slices.Clip(out)
}

func firstSentence(raw string, maxLen int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if clean == "" {
		return ""
	}
	if idx := strings.Index(clean, ". "); idx > 0 && idx < maxLen {
		return clean[:idx+1]
	}
	return truncateText(clean, maxLen)
}

type observedFieldEntry struct {
	valueType     string
	arrayItemType string
	samples       map[string]struct{}
}

type observedKindSchema struct {
	kind       string
	apiVersion string
	clusters   map[string]struct{}
	fields     map[string]*observedFieldEntry
}

func (sc *SchemaCatalog) collectRuntimeSnapshot() (runtimeVals TriggerSchemaRuntimeValues, observed map[string]*observedKindSchema) {
	if sc.horizon == nil {
		return TriggerSchemaRuntimeValues{}, nil
	}
	rev := sc.horizon.Revision()
	sc.runtimeMu.RLock()
	if sc.cachedRuntimeValid && sc.cachedRuntimeRev == rev {
		vals, obs := sc.cachedRuntimeVals, sc.cachedObserved
		sc.runtimeMu.RUnlock()
		return vals, obs
	}
	sc.runtimeMu.RUnlock()

	clusters, namespaces, kinds := sc.horizon.Facets()

	apps := make(map[string]struct{}, 16)
	metrics := make(map[string]struct{}, 16)
	reasons := make(map[string]struct{}, 16)
	labelKeys := make(map[string]struct{}, 24)
	annKeys := make(map[string]struct{}, 24)
	sources := make(map[string]struct{}, 12)
	observed = make(map[string]*observedKindSchema, 8)

	// Zero-copy read scan over recent Horizon records avoids cloning up to 1,200
	// deep Record.Object maps on every GetRecordingTriggerSchema request.
	sc.horizon.ScanRecent(nil, maxRuntimeSampleRecords, func(rec *Record) bool {
		collectRecordRuntimeHints(rec, apps, metrics, reasons, labelKeys, annKeys, sources)
		collectObservedObjectFields(rec, observed)
		return true
	})
	runtimeVals = TriggerSchemaRuntimeValues{
		Clusters:       clusters,
		Namespaces:     namespaces,
		Applications:   sortedMapKeys(apps),
		MetricNames:    sortedMapKeys(metrics),
		Reasons:        sortedMapKeys(reasons),
		LabelKeys:      sortedMapKeys(labelKeys),
		AnnotationKeys: sortedMapKeys(annKeys),
		Sources:        sortedMapKeys(sources),
		Kinds:          kinds,
	}
	sc.runtimeMu.Lock()
	sc.cachedRuntimeRev = rev
	sc.cachedRuntimeVals = runtimeVals
	sc.cachedObserved = observed
	sc.cachedRuntimeValid = true
	sc.runtimeMu.Unlock()
	return runtimeVals, observed
}

func collectRecordRuntimeHints(
	rec *Record,
	apps, metrics, reasons, labelKeys, annKeys, sources map[string]struct{},
) {
	if rec.Entity.Application != "" {
		apps[rec.Entity.Application] = struct{}{}
	}
	if rec.Metric != nil && rec.Metric.MetricName != "" {
		metrics[rec.Metric.MetricName] = struct{}{}
	}
	if rec.Source != "" {
		sources[rec.Source] = struct{}{}
	}
	if r := rec.Labels["reason"]; r != "" {
		reasons[r] = struct{}{}
	}
	for k := range rec.Labels {
		if k != "" && len(labelKeys) < 48 {
			labelKeys[k] = struct{}{}
		}
	}
	collectAnnotationKeys(rec.Object, annKeys)
}

func collectAnnotationKeys(obj map[string]any, annKeys map[string]struct{}) {
	metaMap, ok := obj["metadata"].(map[string]any)
	if !ok {
		return
	}
	switch anns := metaMap["annotations"].(type) {
	case map[string]string:
		for k := range anns {
			if k != "" && len(annKeys) < 48 {
				annKeys[k] = struct{}{}
			}
		}
	case map[string]any:
		for k := range anns {
			if k != "" && len(annKeys) < 48 {
				annKeys[k] = struct{}{}
			}
		}
	}
}

func collectObservedObjectFields(rec *Record, byKind map[string]*observedKindSchema) {
	if len(rec.Object) == 0 || rec.Entity.Kind == "" {
		return
	}
	key := strings.ToLower(rec.Entity.Kind)
	ks := byKind[key]
	if ks == nil {
		ks = &observedKindSchema{
			kind:       rec.Entity.Kind,
			apiVersion: rec.Entity.APIVersion,
			clusters:   make(map[string]struct{}),
			fields:     make(map[string]*observedFieldEntry),
		}
		byKind[key] = ks
	}
	if ks.apiVersion == "" && rec.Entity.APIVersion != "" {
		ks.apiVersion = rec.Entity.APIVersion
	}
	if rec.Entity.Cluster != "" {
		ks.clusters[rec.Entity.Cluster] = struct{}{}
	}
	for _, rootKey := range []string{"status", "spec"} {
		if sub, ok := rec.Object[rootKey].(map[string]any); ok {
			walkObservedMap(rootKey, sub, 1, ks.fields)
		}
	}
}

func walkObservedMap(prefix string, m map[string]any, depth int, out map[string]*observedFieldEntry) {
	if len(m) == 0 || depth > 5 || len(out) >= 120 {
		return
	}
	for k, v := range m {
		if k == "" || len(out) >= 120 {
			break
		}
		path := prefix + "." + k
		recordObservedValue(path, v, depth, out)
	}
}

func recordObservedValue(path string, v any, depth int, out map[string]*observedFieldEntry) {
	switch val := v.(type) {
	case map[string]any:
		walkObservedMap(path, val, depth+1, out)
	case map[string]string:
		upsertObservedField(out, path, "map", "", "")
	case []any:
		recordObservedSlice(path, val, depth, out)
	case string:
		upsertObservedField(out, path, "string", "", truncateText(val, 64))
	case bool:
		upsertObservedField(out, path, "bool", "", strconv.FormatBool(val))
	case int, int32, int64, uint32, uint64:
		upsertObservedField(out, path, "int", "", fmt.Sprintf("%d", val))
	case float32, float64:
		upsertObservedField(out, path, "double", "", fmt.Sprintf("%g", val))
	}
}

func recordObservedSlice(path string, items []any, depth int, out map[string]*observedFieldEntry) {
	if len(items) == 0 {
		upsertObservedField(out, path, "list", "", "")
		return
	}
	if firstObj, ok := items[0].(map[string]any); ok {
		upsertObservedField(out, path, "list", "object", "")
		limit := min(len(items), 4)
		for i := range limit {
			if elem, okElem := items[i].(map[string]any); okElem {
				walkObservedMap(path+"[]", elem, depth+1, out)
			}
		}
		_ = firstObj
		return
	}
	upsertObservedField(out, path, "list", "string", "")
}

func upsertObservedField(out map[string]*observedFieldEntry, path, valType, itemType, sample string) {
	entry := out[path]
	if entry == nil {
		entry = &observedFieldEntry{
			valueType:     valType,
			arrayItemType: itemType,
			samples:       make(map[string]struct{}, 4),
		}
		out[path] = entry
	}
	if sample != "" && len(entry.samples) < maxObservedFieldSamples {
		entry.samples[sample] = struct{}{}
	}
}

func mergeObservedFieldsIntoType(t *TriggerSchemaType, obs *observedKindSchema) {
	if t == nil || obs == nil || len(obs.fields) == 0 {
		return
	}
	indexByExpr := make(map[string]int, len(t.Fields))
	for j := range t.Fields {
		indexByExpr[t.Fields[j].CELExpr] = j
	}
	for _, path := range sortedObservedPaths(obs.fields) {
		entry := obs.fields[path]
		samples := sortedMapKeys(entry.samples)
		if idx, ok := indexByExpr[path]; ok {
			t.Fields[idx].ExampleValues = mergeUniqueStrings(t.Fields[idx].ExampleValues, samples, maxObservedFieldSamples)
			continue
		}
		t.Fields = append(t.Fields, TriggerSchemaField{
			Path:             path,
			CELExpr:          path,
			ValueType:        entry.valueType,
			ArrayItemType:    entry.arrayItemType,
			Description:      "Custom field discovered from live " + t.Kind + " objects",
			ExampleValues:    samples,
			RequiresHasCheck: true,
			Source:           "observed",
		})
	}
}

func synthesizeObservedCRDTypes(builtins, crds []TriggerSchemaType, observed map[string]*observedKindSchema) []TriggerSchemaType {
	if len(observed) == 0 {
		return nil
	}
	known := make(map[string]struct{}, len(builtins)+len(crds))
	for i := range builtins {
		known[strings.ToLower(builtins[i].Kind)] = struct{}{}
	}
	for i := range crds {
		known[strings.ToLower(crds[i].Kind)] = struct{}{}
	}
	var out []TriggerSchemaType
	for key, obs := range observed {
		if _, ok := known[key]; ok {
			continue
		}
		fields := make([]TriggerSchemaField, 0, len(obs.fields)+10)
		for _, path := range sortedObservedPaths(obs.fields) {
			e := obs.fields[path]
			fields = append(fields, TriggerSchemaField{
				Path:             path,
				CELExpr:          path,
				ValueType:        e.valueType,
				ArrayItemType:    e.arrayItemType,
				Description:      "Observed custom field from live " + obs.kind + " payloads",
				ExampleValues:    sortedMapKeys(e.samples),
				RequiresHasCheck: true,
				Source:           "observed",
			})
		}
		fields = append(fields, defaultK8sCommonFields()...)
		out = append(out, TriggerSchemaType{
			ID:          "crd:" + firstNonEmpty(obs.apiVersion, "custom") + "/" + obs.kind,
			Kind:        obs.kind,
			APIVersion:  obs.apiVersion,
			Category:    SchemaCategoryClusterCRD,
			Description: "Custom resource discovered from live cluster stream payloads",
			Clusters:    sortedMapKeys(obs.clusters),
			Namespaced:  true,
			SignalHint:  string(SignalK8sResource),
			Fields:      deduplicateSchemaFields(fields),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

func sortedObservedPaths(m map[string]*observedFieldEntry) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func mergeUniqueStrings(base, extra []string, limit int) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, 0, min(len(base)+len(extra), limit))
	for _, s := range base {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if s == "" || len(out) >= limit {
			continue
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

// SchemaFilterOptions filters a TriggerSchemaSnapshot server-side so MCP
// agents and API clients can retrieve compact type directories or inspect one
// Kubernetes Kind / CRD without downloading all cluster OpenAPI schemas.
type SchemaFilterOptions struct {
	Kind        string
	Category    string
	Search      string
	FieldSearch string
	OmitFields  bool
}

// FilterSchemaSnapshot returns a filtered copy of snap matching opts while
// preserving each type's total FieldCount even when OmitFields is true.
func FilterSchemaSnapshot(snap *TriggerSchemaSnapshot, opts SchemaFilterOptions) TriggerSchemaSnapshot {
	if snap == nil {
		return TriggerSchemaSnapshot{}
	}
	out := *snap
	cleanKind := strings.TrimSpace(opts.Kind)
	cleanCat := strings.TrimSpace(opts.Category)
	cleanSearch := strings.ToLower(strings.TrimSpace(opts.Search))
	cleanFieldQ := strings.ToLower(strings.TrimSpace(opts.FieldSearch))

	filtered := make([]TriggerSchemaType, 0, len(snap.Types))
	for i := range snap.Types {
		t := snap.Types[i]
		if !matchesSchemaTypeFilter(&t, cleanKind, cleanCat, cleanSearch) {
			continue
		}
		if t.FieldCount == 0 {
			t.FieldCount = len(t.Fields)
		}
		switch {
		case opts.OmitFields:
			t.Fields = nil
		case cleanFieldQ != "":
			t.Fields = filterSchemaFields(t.Fields, cleanFieldQ)
		}
		filtered = append(filtered, t)
	}
	out.Types = filtered
	return out
}

func matchesSchemaTypeFilter(t *TriggerSchemaType, kindQ, catQ, searchQ string) bool {
	if kindQ != "" && !strings.EqualFold(t.Kind, kindQ) {
		return false
	}
	if catQ != "" && !strings.EqualFold(string(t.Category), catQ) {
		return false
	}
	if searchQ != "" {
		hay := strings.ToLower(t.Kind + " " + t.APIVersion + " " + t.Resource + " " + t.Description)
		if !strings.Contains(hay, searchQ) {
			return false
		}
	}
	return true
}

func filterSchemaFields(fields []TriggerSchemaField, query string) []TriggerSchemaField {
	out := make([]TriggerSchemaField, 0, min(len(fields), 32))
	for i := range fields {
		f := &fields[i]
		if strings.Contains(strings.ToLower(f.Path), query) ||
			strings.Contains(strings.ToLower(f.CELExpr), query) ||
			strings.Contains(strings.ToLower(f.Description), query) {
			out = append(out, *f)
		}
	}
	return out
}
