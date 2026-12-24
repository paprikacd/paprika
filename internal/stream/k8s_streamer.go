package stream

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/sync/singleflight"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	corev1listers "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/metadata/metadatainformer"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	"github.com/benebsworth/paprika/internal/kube"
)

const (
	defaultInformerResync       = 10 * time.Minute
	defaultInformerListChunk    = 500
	defaultStreamClientQPS      = 50
	defaultStreamClientBurst    = 100
	defaultCRDCacheTTL          = 30 * time.Second
	fleetPromoDebounce          = 40 * time.Millisecond
	fleetPromoReconcilePeriod   = 15 * time.Second
	crdPromoWorkerCount         = 24
	crdPromoQueueCapacity       = 1024
	lastAppliedConfigAnnotation = "kubectl.kubernetes.io/last-applied-configuration"
)

// DefaultPaprikaCRDGVRs lists the Paprika CRDs watched via lightweight
// PartialObjectMetadata protobuf watches and promoted to targeted full JSON
// reads only when hot or generation-changed.
var DefaultPaprikaCRDGVRs = []schema.GroupVersionResource{
	{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"},
	{Group: "pipelines.paprika.io", Version: "v1", Resource: "releases"},
	{Group: "rollouts.paprika.io", Version: "v1", Resource: "rollouts"},
	{Group: "pipelines.paprika.io", Version: "v1", Resource: "pipelines"},
	{Group: "clusters.paprika.io", Version: "v1", Resource: "clusters"},
	{Group: "observability.paprika.io", Version: "v1", Resource: "observabilityproviders"},
}

// ClusterSource binds one Kubernetes cluster (in-cluster or remote fleet member)
// to the K8sStreamer. Providing RestConfig enables optimal wire negotiation:
// built-in resources use application/vnd.kubernetes.protobuf, CRD metadata
// watches use protobuf PartialObjectMetadata, and hot CRD promotions use JSON.
type ClusterSource struct {
	Name       string
	RestConfig *rest.Config
	Typed      kubernetes.Interface
	Metadata   metadata.Interface
	Dynamic    dynamic.Interface
	ExtraCRDs  []schema.GroupVersionResource
}

type podSnapshot struct {
	phase         corev1.PodPhase
	ready         bool
	restarts      int32
	waitingReason string
	termReason    string
	nodeName      string
}

type nodeSnapshot struct {
	ready          bool
	memoryPressure bool
	diskPressure   bool
	pidPressure    bool
}

type crdMetaSnapshot struct {
	generation int64
	rv         string
}

type clusterRunner struct {
	source       ClusterSource
	httpClient   *http.Client
	runCtx       context.Context
	cancel       context.CancelFunc
	podLister    corev1listers.PodLister
	podSynced    cache.InformerSynced
	metaFactory  metadatainformer.SharedInformerFactory
	protoWatch   int
	crdMetaWatch atomic.Int64
	watchedCRDs  sync.Map // gvrKey -> schema.GroupVersionResource

	pods        sync.Map // ns/name -> podSnapshot
	nodes       sync.Map // name -> nodeSnapshot
	crdMeta     sync.Map // key -> crdMetaSnapshot
	crdPromoted atomic.Pointer[map[string]bool]
	seeded      atomic.Bool
}

type scopedCRDWatchSet struct {
	global    map[string]schema.GroupVersionResource
	byCluster map[string]map[string]schema.GroupVersionResource // lowerCluster -> gvrKey -> gvr
}

func newScopedCRDWatchSet() *scopedCRDWatchSet {
	return &scopedCRDWatchSet{
		global:    make(map[string]schema.GroupVersionResource),
		byCluster: make(map[string]map[string]schema.GroupVersionResource),
	}
}

func (w *scopedCRDWatchSet) add(cluster string, gvr schema.GroupVersionResource) {
	key := gvrCacheKey(gvr)
	clean := strings.ToLower(strings.TrimSpace(cluster))
	if clean == "" {
		w.global[key] = gvr
		return
	}
	m := w.byCluster[clean]
	if m == nil {
		m = make(map[string]schema.GroupVersionResource)
		w.byCluster[clean] = m
	}
	m[key] = gvr
}

func (w *scopedCRDWatchSet) matchesCluster(cluster string, gvr schema.GroupVersionResource) bool {
	if w == nil {
		return false
	}
	key := gvrCacheKey(gvr)
	if _, ok := w.global[key]; ok {
		return true
	}
	if m := w.byCluster[strings.ToLower(canonicalCluster(cluster))]; m != nil {
		_, ok := m[key]
		return ok
	}
	return false
}

func (w *scopedCRDWatchSet) matchesAny(gvr schema.GroupVersionResource) bool {
	if w == nil {
		return false
	}
	key := gvrCacheKey(gvr)
	if _, ok := w.global[key]; ok {
		return true
	}
	for _, m := range w.byCluster {
		if _, ok := m[key]; ok {
			return true
		}
	}
	return false
}

func (w *scopedCRDWatchSet) gvrsForCluster(cluster string) []schema.GroupVersionResource {
	if w == nil {
		return nil
	}
	var out []schema.GroupVersionResource
	seen := make(map[string]struct{}, len(w.global)+2)
	for k, gvr := range w.global {
		seen[k] = struct{}{}
		out = append(out, gvr)
	}
	if m := w.byCluster[strings.ToLower(canonicalCluster(cluster))]; m != nil {
		for k, gvr := range m {
			if _, dup := seen[k]; !dup {
				out = append(out, gvr)
			}
		}
	}
	return out
}

func (w *scopedCRDWatchSet) empty() bool {
	return w == nil || (len(w.global) == 0 && len(w.byCluster) == 0)
}

func cloneScopedWatchSet(src *scopedCRDWatchSet) *scopedCRDWatchSet {
	dst := newScopedCRDWatchSet()
	if src == nil {
		return dst
	}
	for k, v := range src.global {
		dst.global[k] = v
	}
	for cl, m := range src.byCluster {
		cm := make(map[string]schema.GroupVersionResource, len(m))
		for k, v := range m {
			cm[k] = v
		}
		dst.byCluster[cl] = cm
	}
	return dst
}

func containsClusterFold(clusters []string, target string) bool {
	canonTarget := canonicalCluster(target)
	for _, cl := range clusters {
		if strings.EqualFold(canonicalCluster(cl), canonTarget) {
			return true
		}
	}
	return false
}

type crdPromoJob struct {
	ctx    context.Context
	runner *clusterRunner
	gvr    schema.GroupVersionResource
	entity EntityKey
	rv     string
}

func (r *clusterRunner) isPromoted(focusKey string) bool {
	if m := r.crdPromoted.Load(); m != nil {
		return (*m)[focusKey]
	}
	return false
}

// K8sStreamer streams built-in Kubernetes resources over Kubernetes protobuf
// and CustomResourceDefinitions via lightweight protobuf PartialObjectMetadata
// watches with activity-gated, LRU-cached, singleflight-deduplicated full-object
// promotion.
type K8sStreamer struct {
	engine *Engine

	clusters      sync.Map // clusterName -> *clusterRunner
	tailer        *PodLogTailer
	crdCache      *ShardedLRU[string, Record]
	crdGroup      singleflight.Group
	triggerCRDs   atomic.Pointer[scopedCRDWatchSet]
	subCRDs       atomic.Pointer[scopedCRDWatchSet]
	savedCRDs     atomic.Pointer[scopedCRDWatchSet]
	lastPromoByCl atomic.Pointer[map[string]map[string]bool]
	lastWildPromo atomic.Pointer[map[string]bool]

	totalProtoWatchers   atomic.Int64
	totalCRDMetaWatchers atomic.Int64

	promoMu       sync.Mutex
	promoCancel   context.CancelFunc
	promoWG       sync.WaitGroup
	promoRuns     atomic.Uint64
	promoPoolStop chan struct{}
	promoPoolWG   sync.WaitGroup
	promoQueue    chan string
	promoPending  sync.Map // objKey -> *crdPromoJob
	promoPoolOn   atomic.Bool
	closed        atomic.Bool
}

// NewK8sStreamer creates a fleet-capable K8sStreamer bound to engine.
func NewK8sStreamer(engine *Engine) *K8sStreamer {
	crdCache := NewShardedLRU[string, Record](LRUOptions[string, Record]{
		Shards:     16,
		MaxEntries: 4096,
		MaxBytes:   8 << 20,
		TTL:        defaultCRDCacheTTL,
		Now:        engine.cfg.Now,
	})
	engine.SetCRDCacheStatsFn(crdCache.Stats)
	ks := &K8sStreamer{
		engine:   engine,
		tailer:   NewPodLogTailer(engine),
		crdCache: crdCache,
	}
	ks.triggerCRDs.Store(newScopedCRDWatchSet())
	ks.subCRDs.Store(newScopedCRDWatchSet())
	ks.savedCRDs.Store(newScopedCRDWatchSet())
	engine.FlightRecorder().SetEnricher(ks.enrichCapsuleEntity)
	engine.RecordingTriggers().SetOnChange(ks.syncTriggerCRDWatches)
	engine.SavedQueries().SetOnChange(ks.syncSavedQueryCRDWatches)
	engine.Subscriptions().AddDemandCallback(ks.observeSubscriptionDemand)
	return ks
}

// CRDCache returns the sharded LRU cache used for Tier-2 CRD promotions.
func (s *K8sStreamer) CRDCache() *ShardedLRU[string, Record] {
	return s.crdCache
}

// PodLogTailer returns the dynamic activity-driven pod log tailer managed alongside
// this Kubernetes streamer.
func (s *K8sStreamer) PodLogTailer() *PodLogTailer {
	return s.tailer
}

// AttachCluster starts protobuf built-in watchers, protobuf PartialObjectMetadata
// CRD watchers, and registers the cluster with the dynamic Pod Log Tailer.
func (s *K8sStreamer) AttachCluster(ctx context.Context, src *ClusterSource) error {
	if src == nil {
		return nil
	}
	cp := *src
	if strings.TrimSpace(cp.Name) == "" {
		cp.Name = "in-cluster"
	}
	attachCtx, span := StartStreamSpan(ctx, "stream.k8s.attach_cluster",
		attribute.String("cluster", cp.Name),
	)
	defer span.End()

	httpClient, err := prepareClusterClients(&cp)
	if err != nil {
		return err
	}

	s.DetachCluster(cp.Name)
	s.ensureCRDPromoWorkerPool()

	runCtx, cancel := context.WithCancel(attachCtx)
	runner := &clusterRunner{
		source:     cp,
		httpClient: httpClient,
		runCtx:     runCtx,
		cancel:     cancel,
	}
	initPromo := s.cachedPromotionMapForCluster(cp.Name)
	runner.crdPromoted.Store(&initPromo)

	if cp.Typed != nil {
		if err := s.startBuiltinProtobufInformers(runCtx, runner); err != nil {
			cancel()
			return err
		}
		s.tailer.RegisterClusterWithLister(cp.Name, cp.Typed, runner.podLister, runner.podSynced)
	}
	if cp.Metadata != nil {
		if err := s.startCRDMetadataInformers(runCtx, runner); err != nil {
			cancel()
			return err
		}
	}

	s.registerRunner(attachCtx, runner)
	context.AfterFunc(runCtx, func() { s.cleanupCancelledRunner(cp.Name, runner) })
	span.SetAttributes(
		attribute.Int("protobuf_watchers", runner.protoWatch),
		attribute.Int64("crd_meta_watchers", runner.crdMetaWatch.Load()),
	)
	return nil
}

func (s *K8sStreamer) registerRunner(attachCtx context.Context, runner *clusterRunner) {
	cp := runner.source
	s.clusters.Store(cp.Name, runner)
	s.engine.SchemaCatalog().RegisterClusterFromSourceWithHTTP(cp.Name, cp.RestConfig, runner.httpClient, cp.Typed, cp.Dynamic)
	s.ensureFleetPromotionLoop(attachCtx)
	// Attach any trigger- or subscription-requested CRDs strictly to this newly
	// attached cluster without O(N²) full-fleet discovery or promotion scans.
	s.syncTriggerCRDWatchesForRunner(attachCtx, runner, s.engine.RecordingTriggers().List())
	s.syncSavedQueryCRDWatchesForRunner(attachCtx, runner, s.engine.SavedQueries().List())
	demand := s.engine.Subscriptions().Demand()
	s.syncSubCRDWatchesForRunner(attachCtx, runner, &demand)
	s.publishWatcherCountersFast()
}

func (s *K8sStreamer) cleanupCancelledRunner(clusterName string, runner *clusterRunner) {
	cur, ok := s.clusters.Load(clusterName)
	if !ok || cur != runner || !s.clusters.CompareAndDelete(clusterName, runner) {
		return
	}
	s.releaseRunnerResources(clusterName, runner)
	s.engine.SchemaCatalog().UnregisterCluster(clusterName)
	s.maybeStopFleetPromotionLoop()
}

func (s *K8sStreamer) releaseRunnerResources(clusterName string, runner *clusterRunner) {
	s.totalProtoWatchers.Add(-int64(runner.protoWatch))
	s.totalCRDMetaWatchers.Add(-runner.crdMetaWatch.Load())
	runner.cancel()
	if runner.httpClient != nil {
		runner.httpClient.CloseIdleConnections()
	}
	s.tailer.UnregisterCluster(clusterName)
}

// DetachCluster stops all informers and log tailers for clusterName.
func (s *K8sStreamer) DetachCluster(clusterName string) {
	raw, ok := s.clusters.LoadAndDelete(clusterName)
	if !ok {
		return
	}
	if runner, valid := raw.(*clusterRunner); valid {
		s.totalProtoWatchers.Add(-int64(runner.protoWatch))
		s.totalCRDMetaWatchers.Add(-runner.crdMetaWatch.Load())
		runner.cancel()
		if runner.httpClient != nil {
			runner.httpClient.CloseIdleConnections()
		}
	}
	s.tailer.UnregisterCluster(clusterName)
	s.engine.SchemaCatalog().UnregisterCluster(clusterName)
	s.maybeStopFleetPromotionLoop()
	s.refreshWatcherStats()
}

// Close detaches all attached clusters and stops the centralized fleet
// promotion loop and Tier-2 CRD promotion worker pool cleanly.
func (s *K8sStreamer) Close() {
	s.closed.Store(true)
	s.engine.FlightRecorder().SetEnricher(nil)
	s.engine.RecordingTriggers().SetOnChange(nil)
	s.clusters.Range(func(k, v any) bool {
		name, ok := k.(string)
		if !ok {
			return true
		}
		if _, loaded := s.clusters.LoadAndDelete(name); !loaded {
			return true
		}
		if runner, okR := v.(*clusterRunner); okR {
			s.releaseRunnerResources(name, runner)
		} else {
			s.tailer.UnregisterCluster(name)
		}
		return true
	})
	s.maybeStopFleetPromotionLoop()
	s.stopCRDPromoWorkerPool()
	s.promoWG.Wait()
	s.refreshWatcherStats()
}

// FleetPromotionReconciles returns the number of centralized fleet-wide CRD
// promotion reconciliation passes executed (diagnostic metric for verifying
// debounced multi-cluster scaling without per-cluster thundering herds).
func (s *K8sStreamer) FleetPromotionReconciles() uint64 {
	return s.promoRuns.Load()
}

// RunLogTailer starts the dynamic activity-driven pod log tailer loop until ctx closes.
func (s *K8sStreamer) RunLogTailer(ctx context.Context) {
	s.tailer.Run(ctx)
}

func tuneStreamRestConfig(base *rest.Config) *rest.Config {
	cfg := rest.CopyConfig(base)
	if cfg.QPS <= 0 {
		cfg.QPS = defaultStreamClientQPS
	}
	if cfg.Burst <= 0 {
		cfg.Burst = defaultStreamClientBurst
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "paprika-stream/v1"
	}
	cfg.DisableCompression = false
	return cfg
}

func prepareClusterClients(src *ClusterSource) (*http.Client, error) {
	if src.RestConfig == nil {
		return nil, nil
	}
	tuned := tuneStreamRestConfig(src.RestConfig)
	// Build ONE shared HTTP/2-capable client per cluster (reused by Typed,
	// Metadata, Dynamic, Discovery, and APIExtensions) instead of 5 separate
	// connection pools per cluster.
	sharedCfg := kube.WithRetryTransport(tuned)
	httpClient, err := rest.HTTPClientFor(sharedCfg)
	if err != nil {
		return nil, fmt.Errorf("build shared http client for cluster %q: %w", src.Name, err)
	}
	if src.Typed == nil {
		protoCfg := kube.WithProtobufBothWays(tuned)
		typed, err := kubernetes.NewForConfigAndClient(protoCfg, httpClient)
		if err != nil {
			return nil, fmt.Errorf("build protobuf typed clientset for cluster %q: %w", src.Name, err)
		}
		src.Typed = typed
	}
	if src.Metadata == nil {
		metaCfg := kube.WithProtobufResponses(tuned)
		metaClient, err := metadata.NewForConfigAndClient(metaCfg, httpClient)
		if err != nil {
			return nil, fmt.Errorf("build metadata client for cluster %q: %w", src.Name, err)
		}
		src.Metadata = metaClient
	}
	if src.Dynamic == nil {
		dynCfg := kube.WithProtobufResponses(tuned)
		dynClient, err := dynamic.NewForConfigAndClient(dynCfg, httpClient)
		if err != nil {
			return nil, fmt.Errorf("build dynamic client for cluster %q: %w", src.Name, err)
		}
		src.Dynamic = dynClient
	}
	return httpClient, nil
}

func (s *K8sStreamer) startBuiltinProtobufInformers(ctx context.Context, runner *clusterRunner) error {
	factory := informers.NewSharedInformerFactoryWithOptions(
		runner.source.Typed,
		defaultInformerResync,
		informers.WithTransform(stripBloatedMetadata),
		informers.WithTweakListOptions(func(opts *metav1.ListOptions) {
			if opts.Limit == 0 {
				opts.Limit = defaultInformerListChunk
			}
		}),
	)

	eventInf := factory.Core().V1().Events().Informer()
	if _, err := eventInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { s.handleEventObj(runner, obj, false) },
		UpdateFunc: func(_, newObj any) { s.handleEventObj(runner, newObj, true) },
	}); err != nil {
		return fmt.Errorf("register event informer: %w", err)
	}

	podInf := factory.Core().V1().Pods().Informer()
	runner.podLister = factory.Core().V1().Pods().Lister()
	runner.podSynced = podInf.HasSynced
	if _, err := podInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { s.handlePodObj(runner, obj, false) },
		UpdateFunc: func(_, newObj any) { s.handlePodObj(runner, newObj, true) },
		DeleteFunc: func(obj any) { s.handlePodDelete(runner, obj) },
	}); err != nil {
		return fmt.Errorf("register pod informer: %w", err)
	}

	deployInf := factory.Apps().V1().Deployments().Informer()
	if _, err := deployInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		UpdateFunc: func(oldObj, newObj any) { s.handleDeploymentUpdate(runner, oldObj, newObj) },
	}); err != nil {
		return fmt.Errorf("register deployment informer: %w", err)
	}

	nodeInf := factory.Core().V1().Nodes().Informer()
	if _, err := nodeInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { s.handleNodeObj(runner, obj, false) },
		UpdateFunc: func(_, newObj any) { s.handleNodeObj(runner, newObj, true) },
		DeleteFunc: func(obj any) { s.handleNodeDelete(runner, obj) },
	}); err != nil {
		return fmt.Errorf("register node informer: %w", err)
	}

	runner.protoWatch = 4
	s.totalProtoWatchers.Add(4)
	factory.Start(ctx.Done())
	go func() {
		cache.WaitForCacheSync(ctx.Done(), eventInf.HasSynced, podInf.HasSynced, deployInf.HasSynced, nodeInf.HasSynced)
		runner.seeded.Store(true)
	}()
	return nil
}

func (s *K8sStreamer) startCRDMetadataInformers(ctx context.Context, runner *clusterRunner) error {
	gvrs := make([]schema.GroupVersionResource, 0, len(DefaultPaprikaCRDGVRs)+len(runner.source.ExtraCRDs))
	gvrs = append(gvrs, DefaultPaprikaCRDGVRs...)
	gvrs = append(gvrs, runner.source.ExtraCRDs...)

	metaFactory := metadatainformer.NewFilteredSharedInformerFactory(
		runner.source.Metadata,
		defaultInformerResync,
		metav1.NamespaceAll,
		func(opts *metav1.ListOptions) {
			if opts.Limit == 0 {
				opts.Limit = defaultInformerListChunk
			}
		},
	)
	runner.metaFactory = metaFactory

	for _, gvr := range gvrs {
		if err := s.attachCRDInformer(ctx, runner, gvr); err != nil {
			return err
		}
	}
	metaFactory.Start(ctx.Done())
	return nil
}

func gvrCacheKey(gvr schema.GroupVersionResource) string {
	return gvr.Group + "/" + gvr.Version + "/" + gvr.Resource
}

func (s *K8sStreamer) attachCRDInformer(ctx context.Context, runner *clusterRunner, gvr schema.GroupVersionResource) error {
	if runner == nil || runner.metaFactory == nil || gvr.Resource == "" {
		return nil
	}
	key := gvrCacheKey(gvr)
	if _, already := runner.watchedCRDs.LoadOrStore(key, gvr); already {
		return nil
	}
	gvrCopy := gvr
	inf := runner.metaFactory.ForResource(gvrCopy).Informer()
	if err := inf.SetTransform(stripBloatedMetadata); err != nil {
		runner.watchedCRDs.Delete(key)
		return fmt.Errorf("set metadata transform for %s: %w", gvrCopy.Resource, err)
	}
	if _, err := inf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { s.handleCRDMetadataObjMode(ctx, runner, gvrCopy, obj, false, inf.HasSynced(), true) },
		UpdateFunc: func(_, newObj any) { s.handleCRDMetadataObjMode(ctx, runner, gvrCopy, newObj, true, true, true) },
		DeleteFunc: func(obj any) { s.handleCRDMetadataDelete(runner, gvrCopy, obj) },
	}); err != nil {
		runner.watchedCRDs.Delete(key)
		return fmt.Errorf("register metadata informer for %s: %w", gvrCopy.Resource, err)
	}
	runner.crdMetaWatch.Add(1)
	s.totalCRDMetaWatchers.Add(1)
	return nil
}

// syncTriggerCRDWatches resolves any cluster CRD referenced by enabled CEL
// recording triggers and dynamically attaches lightweight metadata informers
// plus status-update promotion strictly on matching clusters (or fleet-wide).
func (s *K8sStreamer) syncTriggerCRDWatches(rules []RecordingTriggerRule) {
	s.syncTriggerCRDWatchesCtx(context.Background(), rules)
}

func (s *K8sStreamer) syncTriggerCRDWatchesCtx(ctx context.Context, rules []RecordingTriggerRule) {
	refs := ExtractScopedTriggerKinds(rules)
	nextSet := newScopedCRDWatchSet()
	if len(refs) == 0 {
		s.triggerCRDs.Store(nextSet)
		return
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, ref := range refs {
		var gvr schema.GroupVersionResource
		var ok bool
		if ref.Cluster != "" {
			gvr, ok = s.engine.SchemaCatalog().ResolveResourceGVRForCluster(resolveCtx, ref.Cluster, ref.Kind, ref.APIVersion)
		} else {
			gvr, ok = s.engine.SchemaCatalog().ResolveResourceGVR(resolveCtx, ref.Kind, ref.APIVersion)
		}
		if !ok || isNativeProtobufGVR(gvr) {
			continue
		}
		nextSet.add(ref.Cluster, gvr)
	}
	s.triggerCRDs.Store(nextSet)
	if nextSet.empty() {
		return
	}
	s.attachScopedCRDsToClusters(nextSet)
}

// syncTriggerCRDWatchesForRunner binds trigger-referenced CRDs to one newly
// attached cluster using per-cluster GVR discovery (O(1) on cluster attach).
func (s *K8sStreamer) syncTriggerCRDWatchesForRunner(ctx context.Context, runner *clusterRunner, rules []RecordingTriggerRule) {
	if runner == nil || runner.metaFactory == nil || len(rules) == 0 {
		return
	}
	refs := ExtractScopedTriggerKinds(rules)
	if len(refs) == 0 {
		return
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	next := cloneScopedWatchSet(s.triggerCRDs.Load())
	gvrs, changed := s.resolveRunnerTriggerGVRs(resolveCtx, runner.source.Name, refs, next)
	if changed {
		s.triggerCRDs.Store(next)
	}
	s.attachAndStartRunnerCRDs(runner, gvrs)
}

func (s *K8sStreamer) resolveRunnerTriggerGVRs(
	ctx context.Context,
	clusterName string,
	refs []ScopedTriggerKindRef,
	next *scopedCRDWatchSet,
) (gvrs []schema.GroupVersionResource, changed bool) {
	for _, ref := range refs {
		if ref.Cluster != "" && !strings.EqualFold(canonicalCluster(ref.Cluster), canonicalCluster(clusterName)) {
			continue
		}
		gvr, ok := s.engine.SchemaCatalog().ResolveResourceGVRForCluster(ctx, clusterName, ref.Kind, ref.APIVersion)
		if !ok || isNativeProtobufGVR(gvr) {
			continue
		}
		if !next.matchesCluster(clusterName, gvr) {
			next.add(ref.Cluster, gvr)
			changed = true
		}
		gvrs = append(gvrs, gvr)
	}
	return gvrs, changed
}

// observeSubscriptionDemand dynamically attaches lightweight CRD metadata
// informers whenever a live stream subscriber filters by a specific CRD Kind,
// apiVersion, or API group (strictly scoped to matching clusters when set).
func (s *K8sStreamer) observeSubscriptionDemand(demand *SubscriptionDemand) {
	if s.closed.Load() {
		return
	}
	nextSet := newScopedCRDWatchSet()
	if demand == nil || len(demand.ScopedKindTargets) == 0 {
		s.subCRDs.Store(nextSet)
		return
	}
	resolveCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	for _, target := range demand.ScopedKindTargets {
		s.addSubscriptionTargetToSet(resolveCtx, target, nextSet)
	}
	s.subCRDs.Store(nextSet)
	if !nextSet.empty() {
		s.attachScopedCRDsToClusters(nextSet)
	}
}

func (s *K8sStreamer) addSubscriptionTargetToSet(ctx context.Context, target ScopedKindTarget, dst *scopedCRDWatchSet) {
	clusters := target.Clusters
	if len(clusters) == 0 {
		clusters = []string{""}
	}
	for _, cl := range clusters {
		for _, gvr := range s.engine.SchemaCatalog().ResolveMatchingGVRs(ctx, cl, target.Kind, target.APIVersion, target.APIGroup) {
			if !isNativeProtobufGVR(gvr) {
				dst.add(cl, gvr)
			}
		}
	}
}

func (s *K8sStreamer) syncSubCRDWatchesForRunner(ctx context.Context, runner *clusterRunner, demand *SubscriptionDemand) {
	if runner == nil || runner.metaFactory == nil || demand == nil || len(demand.ScopedKindTargets) == 0 {
		return
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	next := cloneScopedWatchSet(s.subCRDs.Load())
	gvrs, changed := s.resolveRunnerSubGVRs(resolveCtx, runner.source.Name, demand.ScopedKindTargets, next)
	if changed {
		s.subCRDs.Store(next)
	}
	s.attachAndStartRunnerCRDs(runner, gvrs)
}

func (s *K8sStreamer) resolveRunnerSubGVRs(
	ctx context.Context,
	clusterName string,
	targets []ScopedKindTarget,
	next *scopedCRDWatchSet,
) (gvrs []schema.GroupVersionResource, changed bool) {
	for _, target := range targets {
		if len(target.Clusters) > 0 && !containsClusterFold(target.Clusters, clusterName) {
			continue
		}
		scopeCl := ""
		if len(target.Clusters) > 0 {
			scopeCl = clusterName
		}
		for _, gvr := range s.engine.SchemaCatalog().ResolveMatchingGVRs(ctx, clusterName, target.Kind, target.APIVersion, target.APIGroup) {
			if isNativeProtobufGVR(gvr) {
				continue
			}
			if !next.matchesCluster(clusterName, gvr) {
				next.add(scopeCl, gvr)
				changed = true
			}
			gvrs = append(gvrs, gvr)
		}
	}
	return gvrs, changed
}

func (s *K8sStreamer) attachAndStartRunnerCRDs(runner *clusterRunner, gvrs []schema.GroupVersionResource) bool {
	if runner == nil || runner.metaFactory == nil || runner.runCtx == nil || len(gvrs) == 0 {
		return false
	}
	started := false
	for _, gvr := range gvrs {
		if _, exists := runner.watchedCRDs.Load(gvrCacheKey(gvr)); exists {
			continue
		}
		if err := s.attachCRDInformer(runner.runCtx, runner, gvr); err == nil {
			started = true
		}
	}
	if started {
		runner.metaFactory.Start(runner.runCtx.Done())
	}
	return started
}

func (s *K8sStreamer) attachScopedCRDsToClusters(set *scopedCRDWatchSet) {
	if set == nil || set.empty() {
		return
	}
	addedAny := false
	s.clusters.Range(func(_, v any) bool {
		runner, ok := v.(*clusterRunner)
		if !ok || runner == nil {
			return true
		}
		if s.attachAndStartRunnerCRDs(runner, set.gvrsForCluster(runner.source.Name)) {
			addedAny = true
		}
		return true
	})
	if addedAny {
		s.refreshWatcherStats()
	}
}

func (s *K8sStreamer) isTriggerWatchedGVR(gvr schema.GroupVersionResource) bool {
	if ptr := s.triggerCRDs.Load(); ptr != nil {
		return ptr.matchesAny(gvr)
	}
	return false
}

func (s *K8sStreamer) isTriggerWatchedOnCluster(cluster string, gvr schema.GroupVersionResource) bool {
	if ptr := s.triggerCRDs.Load(); ptr != nil {
		return ptr.matchesCluster(cluster, gvr)
	}
	return false
}

func (s *K8sStreamer) syncSavedQueryCRDWatches(queries []SavedStreamQuery) {
	if s.closed.Load() {
		return
	}
	targets := ExtractSavedQueryCRDTargets(queries)
	nextSet := newScopedCRDWatchSet()
	if len(targets) == 0 {
		s.savedCRDs.Store(nextSet)
		return
	}
	resolveCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, target := range targets {
		s.addSubscriptionTargetToSet(resolveCtx, target, nextSet)
	}
	s.savedCRDs.Store(nextSet)
	if !nextSet.empty() {
		s.attachScopedCRDsToClusters(nextSet)
	}
}

func (s *K8sStreamer) syncSavedQueryCRDWatchesForRunner(ctx context.Context, runner *clusterRunner, queries []SavedStreamQuery) {
	if runner == nil || runner.metaFactory == nil || len(queries) == 0 {
		return
	}
	targets := ExtractSavedQueryCRDTargets(queries)
	if len(targets) == 0 {
		return
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	next := cloneScopedWatchSet(s.savedCRDs.Load())
	gvrs, changed := s.resolveRunnerSubGVRs(resolveCtx, runner.source.Name, targets, next)
	if changed {
		s.savedCRDs.Store(next)
	}
	s.attachAndStartRunnerCRDs(runner, gvrs)
}

func (s *K8sStreamer) isSubscriptionWatchedOnCluster(cluster string, gvr schema.GroupVersionResource) bool {
	if ptr := s.subCRDs.Load(); ptr != nil && ptr.matchesCluster(cluster, gvr) {
		return true
	}
	if ptr := s.savedCRDs.Load(); ptr != nil && ptr.matchesCluster(cluster, gvr) {
		return true
	}
	return false
}

// WatchedCRDKinds returns the sorted list of distinct Kubernetes Kinds currently
// watched across all attached cluster CRD informers.
func (s *K8sStreamer) WatchedCRDKinds() []string {
	seen := make(map[string]struct{}, 16)
	s.clusters.Range(func(_, v any) bool {
		runner, ok := v.(*clusterRunner)
		if !ok || runner == nil {
			return true
		}
		runner.watchedCRDs.Range(func(_, rawGVR any) bool {
			if gvr, okGVR := rawGVR.(schema.GroupVersionResource); okGVR {
				if kind := s.resolveCRDKind(gvr); kind != "" {
					seen[kind] = struct{}{}
				}
			}
			return true
		})
		return true
	})
	return sortedMapKeys(seen)
}

func (s *K8sStreamer) ensureCRDPromoWorkerPool() {
	if s.promoPoolOn.Load() || s.closed.Load() {
		return
	}
	s.promoMu.Lock()
	defer s.promoMu.Unlock()
	if s.promoPoolOn.Load() || s.closed.Load() {
		return
	}
	s.promoPoolStop = make(chan struct{})
	s.promoQueue = make(chan string, crdPromoQueueCapacity)
	s.promoPoolOn.Store(true)
	for range crdPromoWorkerCount {
		s.promoPoolWG.Add(1)
		go s.runCRDPromoWorker(s.promoPoolStop, s.promoQueue)
	}
}

func (s *K8sStreamer) stopCRDPromoWorkerPool() {
	s.promoMu.Lock()
	stop := s.promoPoolStop
	s.promoPoolStop = nil
	s.promoPoolOn.Store(false)
	s.promoMu.Unlock()
	if stop != nil {
		close(stop)
		s.promoPoolWG.Wait()
	}
}

func (s *K8sStreamer) runCRDPromoWorker(stop <-chan struct{}, queue <-chan string) {
	defer s.promoPoolWG.Done()
	for {
		select {
		case <-stop:
			return
		case key := <-queue:
			raw, loaded := s.promoPending.LoadAndDelete(key)
			if !loaded {
				continue
			}
			job, ok := raw.(*crdPromoJob)
			if !ok || job == nil || job.ctx.Err() != nil {
				continue
			}
			if promotedRec, promoted := s.promoteCRDFullRead(job.ctx, job.runner, job.gvr, &job.entity, job.rv); promoted {
				s.engine.ingestOwned(&promotedRec)
				s.maybeTriggerCRDAppCapture(&job.entity, job.gvr.Resource, &promotedRec)
			}
		}
	}
}

func (s *K8sStreamer) enqueueCRDPromotion(objKey string, job *crdPromoJob) bool {
	if !s.promoPoolOn.Load() || s.closed.Load() {
		return false
	}
	// Coalesce rapid RV updates for the exact same (cluster, gvr, ns, name):
	// if an older job is still queued, overwrite it in-place without consuming
	// another channel slot.
	_, hadPending := s.promoPending.Swap(objKey, job)
	if hadPending {
		return true
	}
	select {
	case s.promoQueue <- objKey:
		return true
	default:
		// Queue saturated under extreme fleet storm; drop pending entry so we
		// fall back to lightweight Tier-1 metadata without blocking DeltaFIFO.
		s.promoPending.Delete(objKey)
		return false
	}
}

func (s *K8sStreamer) cachedPromotionMapForCluster(clusterName string) map[string]bool {
	var clusterSet, wildcard map[string]bool
	if p := s.lastPromoByCl.Load(); p != nil {
		clusterSet = (*p)[clusterName]
	}
	if w := s.lastWildPromo.Load(); w != nil {
		wildcard = *w
	}
	return buildClusterPromotionMap(clusterSet, wildcard)
}

func (s *K8sStreamer) publishWatcherCountersFast() {
	protoCount := int(s.totalProtoWatchers.Load())
	metaCount := int(s.totalCRDMetaWatchers.Load())
	s.engine.SetAttachedClusters(s.AttachedClusters())
	s.engine.SetWatchedKinds(s.WatchedCRDKinds())
	s.engine.UpdateWatcherStats(func(ws *WatcherStats) {
		ws.ProtobufWatchers = protoCount
		ws.CRDMetadataWatchers = metaCount
	})
}

func isNativeProtobufGVR(gvr schema.GroupVersionResource) bool {
	if gvr.Group == "" && gvr.Version == "v1" {
		return gvr.Resource == "pods" || gvr.Resource == "events" || gvr.Resource == "nodes"
	}
	return gvr.Group == "apps" && gvr.Version == "v1" && gvr.Resource == "deployments"
}

func (s *K8sStreamer) ensureFleetPromotionLoop(parentCtx context.Context) {
	s.promoMu.Lock()
	defer s.promoMu.Unlock()
	if s.promoCancel != nil {
		return
	}
	loopCtx, cancel := context.WithCancel(context.WithoutCancel(parentCtx))
	s.promoCancel = cancel
	s.promoWG.Add(1)
	go func() {
		defer s.promoWG.Done()
		s.runFleetPromotionLoop(loopCtx)
	}()
}

func (s *K8sStreamer) maybeStopFleetPromotionLoop() {
	hasAny := false
	s.clusters.Range(func(_, _ any) bool {
		hasAny = true
		return false
	})
	if hasAny {
		return
	}
	s.promoMu.Lock()
	cancel := s.promoCancel
	s.promoCancel = nil
	s.promoMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runFleetPromotionLoop runs ONE debounced reconciliation loop for the entire
// fleet (whether 1 cluster or 30+ clusters), eliminating O(clusters) thundering
// herds on AttentionController tier updates.
func (s *K8sStreamer) runFleetPromotionLoop(ctx context.Context) {
	updates, unsub := s.engine.Attention().SubscribeUpdates()
	defer unsub()

	ticker := time.NewTicker(fleetPromoReconcilePeriod)
	defer ticker.Stop()

	var debounceC <-chan time.Time
	var debounceTimer *time.Timer
	defer func() {
		if debounceTimer != nil {
			debounceTimer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-updates:
			if debounceTimer == nil {
				debounceTimer = time.NewTimer(fleetPromoDebounce)
				debounceC = debounceTimer.C
			}
		case <-debounceC:
			debounceTimer = nil
			debounceC = nil
			s.reconcileAllPromotions()
		case <-ticker.C:
			s.reconcileAllPromotions()
		}
	}
}

func (s *K8sStreamer) reconcileAllPromotions() {
	s.promoRuns.Add(1)
	plan := s.engine.Attention().Plan(s.engine.cfg.Now())
	byCluster, wildcard := partitionCRDPromotions(plan.CRDFullPromotions)
	s.lastPromoByCl.Store(&byCluster)
	s.lastWildPromo.Store(&wildcard)

	s.clusters.Range(func(k, v any) bool {
		name, ok1 := k.(string)
		runner, ok2 := v.(*clusterRunner)
		if !ok1 || !ok2 {
			return true
		}
		next := buildClusterPromotionMap(byCluster[name], wildcard)
		if prev := runner.crdPromoted.Load(); prev == nil || !maps.Equal(*prev, next) {
			runner.crdPromoted.Store(&next)
		}
		return true
	})
	s.refreshWatcherStats()
}

func partitionCRDPromotions(targets []FocusTarget) (byCluster map[string]map[string]bool, wildcard map[string]bool) {
	byCluster = make(map[string]map[string]bool)
	for i := range targets {
		t := &targets[i]
		if t.Cluster == "" {
			if wildcard == nil {
				wildcard = make(map[string]bool)
			}
			wildcard[t.Key] = true
			continue
		}
		m := byCluster[t.Cluster]
		if m == nil {
			m = make(map[string]bool)
			byCluster[t.Cluster] = m
		}
		m[t.Key] = true
	}
	return byCluster, wildcard
}

func buildClusterPromotionMap(clusterSet, wildcard map[string]bool) map[string]bool {
	out := make(map[string]bool, len(clusterSet)+len(wildcard))
	for k := range clusterSet {
		out[k] = true
	}
	for k := range wildcard {
		out[k] = true
	}
	return out
}

// AttachedClusters returns the sorted names of clusters currently watched by
// this K8sStreamer.
func (s *K8sStreamer) AttachedClusters() []string {
	var out []string
	s.clusters.Range(func(k, _ any) bool {
		if name, ok := k.(string); ok {
			out = append(out, name)
		}
		return true
	})
	sort.Strings(out)
	return out
}

func (s *K8sStreamer) refreshWatcherStats() {
	var protoCount, metaCount, promoCount int
	allPromoted := make(map[string]bool)
	var attached []string
	s.clusters.Range(func(k, v any) bool {
		name, ok1 := k.(string)
		r, ok2 := v.(*clusterRunner)
		if !ok1 || !ok2 {
			return true
		}
		attached = append(attached, name)
		protoCount += r.protoWatch
		metaCount += int(r.crdMetaWatch.Load())
		if promoted := r.crdPromoted.Load(); promoted != nil {
			for pk, pv := range *promoted {
				if pv {
					promoCount++
					allPromoted[pk] = true
				}
			}
		}
		return true
	})
	sort.Strings(attached)

	logCounts, totalTails := s.tailer.ActiveCounts()
	s.engine.SetAttachedClusters(attached)
	s.engine.SetWatchedKinds(s.WatchedCRDKinds())
	s.engine.Attention().SetRuntimeAllocations(logCounts, allPromoted)
	s.engine.UpdateWatcherStats(func(ws *WatcherStats) {
		ws.ProtobufWatchers = protoCount
		ws.CRDMetadataWatchers = metaCount
		ws.CRDFullPromotions = promoCount
		ws.ActiveLogTails = totalTails
	})
}

func (s *K8sStreamer) handleEventObj(runner *clusterRunner, obj any, isUpdate bool) {
	ev, ok := obj.(*corev1.Event)
	if !ok || ev == nil {
		return
	}
	ts := eventTimestamp(ev)
	if !isUpdate && ev.Type != corev1.EventTypeWarning && time.Since(ts) > 5*time.Minute {
		return
	}
	entity := eventEntity(runner.source.Name, ev)
	sev := classifyK8sEventSeverity(ev)
	if !s.engine.ShouldAdmitK8sEvent(&entity, ev.Reason, sev) {
		return
	}
	rec := Record{
		Timestamp:       ts,
		Signal:          SignalK8sEvent,
		Severity:        sev,
		Entity:          entity,
		Source:          "k8s/events",
		WireEncoding:    WireK8sProtobuf,
		Summary:         fmt.Sprintf("[%s] %s/%s: %s", ev.Reason, ev.InvolvedObject.Kind, ev.InvolvedObject.Name, ev.Message),
		Body:            ev.Message,
		Labels:          eventLabels(ev),
		Object:          buildEventRecordObject(ev),
		ResourceVersion: ev.ResourceVersion,
		Fingerprint:     fmt.Sprintf("k8s-event:%s:%s:%s", ev.InvolvedObject.Kind, ev.InvolvedObject.Name, ev.Reason),
	}
	s.engine.ingestOwned(&rec)
}

func classifyK8sEventSeverity(ev *corev1.Event) Severity {
	if ev.Type != corev1.EventTypeWarning {
		return SeverityInfo
	}
	if containsAny(strings.ToLower(ev.Reason+" "+ev.Message), []string{"oomkilled", "crashloop", "backoff", "failed"}) {
		return SeverityError
	}
	return SeverityWarning
}

func eventEntity(cluster string, ev *corev1.Event) EntityKey {
	entity := EntityKey{
		Cluster:     cluster,
		Namespace:   firstNonEmpty(ev.InvolvedObject.Namespace, ev.Namespace),
		Application: inferAppFromName(ev.InvolvedObject.Kind, ev.InvolvedObject.Name),
		Kind:        ev.InvolvedObject.Kind,
		Name:        ev.InvolvedObject.Name,
		APIVersion:  ev.InvolvedObject.APIVersion,
	}
	if strings.EqualFold(ev.InvolvedObject.Kind, "Pod") {
		entity.Pod = ev.InvolvedObject.Name
	}
	return entity
}

func eventLabels(ev *corev1.Event) map[string]string {
	labels := map[string]string{"reason": ev.Reason, "type": ev.Type}
	if ev.Source.Component != "" {
		labels["component"] = ev.Source.Component
	}
	if ev.Count > 1 {
		labels["count"] = strconv.Itoa(int(ev.Count))
	}
	return labels
}

func (s *K8sStreamer) handlePodObj(runner *clusterRunner, obj any, isUpdate bool) {
	pod, ok := obj.(*corev1.Pod)
	if !ok || pod == nil {
		return
	}
	snap := summarizePod(pod)
	prev, existed, seeded := recordPodSnapshot(runner, pod.Namespace+"/"+pod.Name, snap)
	if shouldSkipPodEvent(isUpdate, seeded, existed, prev, snap) {
		return
	}

	entity := EntityKey{
		Cluster:     runner.source.Name,
		Namespace:   pod.Namespace,
		Application: extractAppLabel(pod.Labels, "Pod", pod.Name),
		Kind:        "Pod",
		Name:        pod.Name,
		Pod:         pod.Name,
		APIVersion:  "v1",
	}
	sev, summary, reason := classifyPodTransition(pod, prev, snap, existed)
	if !s.engine.ShouldAdmitSignal(&entity, SignalK8sResource, sev) {
		return
	}
	labels := map[string]string{
		"phase":    string(snap.phase),
		"restarts": strconv.Itoa(int(snap.restarts)),
		"node":     snap.nodeName,
	}
	if reason != "" {
		labels["reason"] = reason
	}
	rec := Record{
		Timestamp:       s.engine.cfg.Now(),
		Signal:          SignalK8sResource,
		Severity:        sev,
		Entity:          entity,
		Source:          "k8s/pods",
		WireEncoding:    WireK8sProtobuf,
		Summary:         summary,
		Body:            fmt.Sprintf("pod=%s phase=%s ready=%t restarts=%d waiting=%s terminated=%s node=%s", pod.Name, snap.phase, snap.ready, snap.restarts, snap.waitingReason, snap.termReason, snap.nodeName),
		Labels:          labels,
		Object:          buildPodRecordObject(pod, snap),
		ResourceVersion: pod.ResourceVersion,
		Fingerprint:     fmt.Sprintf("pod:%s/%s:%s:%s", pod.Namespace, pod.Name, snap.phase, reason),
	}
	s.engine.ingestOwned(&rec)
}

func recordPodSnapshot(runner *clusterRunner, key string, snap podSnapshot) (prev podSnapshot, existed, seeded bool) {
	if raw, loaded := runner.pods.Swap(key, snap); loaded {
		prev, existed = raw.(podSnapshot)
	}
	return prev, existed, runner.seeded.Load()
}

func shouldSkipPodEvent(isUpdate, seeded, existed bool, prev, snap podSnapshot) bool {
	if !isUpdate && !seeded && snap.waitingReason == "" && snap.termReason == "" && snap.restarts == 0 && snap.ready {
		return true
	}
	return existed && prev == snap
}

func (s *K8sStreamer) handlePodDelete(runner *clusterRunner, obj any) {
	pod, ok := unwrapDeletedObject[*corev1.Pod](obj)
	if !ok || pod == nil {
		return
	}
	runner.pods.Delete(pod.Namespace + "/" + pod.Name)
}

func (s *K8sStreamer) handleDeploymentUpdate(runner *clusterRunner, oldObj, newObj any) {
	oldDep, okOld := oldObj.(*appsv1.Deployment)
	newDep, okNew := newObj.(*appsv1.Deployment)
	if !okOld || !okNew || oldDep == nil || newDep == nil {
		return
	}
	if !deploymentChanged(oldDep, newDep) {
		return
	}
	desired := desiredReplicas(newDep)
	sev, reason := classifyDeploymentStatus(newDep, desired)
	entity := EntityKey{
		Cluster:     runner.source.Name,
		Namespace:   newDep.Namespace,
		Application: extractAppLabel(newDep.Labels, "Deployment", newDep.Name),
		Kind:        "Deployment",
		Name:        newDep.Name,
		APIVersion:  "apps/v1",
	}
	if !s.engine.ShouldAdmitSignal(&entity, SignalK8sResource, sev) {
		return
	}
	rec := Record{
		Timestamp:       s.engine.cfg.Now(),
		Signal:          SignalK8sResource,
		Severity:        sev,
		Entity:          entity,
		Source:          "k8s/deployments",
		WireEncoding:    WireK8sProtobuf,
		Summary:         fmt.Sprintf("Deployment %s/%s: %d/%d ready (unavailable=%d, gen=%d)", newDep.Namespace, newDep.Name, newDep.Status.ReadyReplicas, desired, newDep.Status.UnavailableReplicas, newDep.Generation),
		Labels:          map[string]string{"reason": reason, "generation": strconv.FormatInt(newDep.Generation, 10)},
		Object:          buildDeploymentRecordObject(newDep, desired),
		ResourceVersion: newDep.ResourceVersion,
		Fingerprint:     fmt.Sprintf("deploy:%s/%s:%s", newDep.Namespace, newDep.Name, reason),
	}
	s.engine.ingestOwned(&rec)
}

func deploymentChanged(oldDep, newDep *appsv1.Deployment) bool {
	return oldDep.Generation != newDep.Generation ||
		oldDep.Status.ReadyReplicas != newDep.Status.ReadyReplicas ||
		oldDep.Status.UnavailableReplicas != newDep.Status.UnavailableReplicas
}

func desiredReplicas(dep *appsv1.Deployment) int32 {
	if dep.Spec.Replicas != nil {
		return *dep.Spec.Replicas
	}
	return 1
}

func classifyDeploymentStatus(dep *appsv1.Deployment, desired int32) (sev Severity, reason string) {
	for i := range dep.Status.Conditions {
		cond := &dep.Status.Conditions[i]
		if cond.Type == appsv1.DeploymentProgressing && cond.Reason == "ProgressDeadlineExceeded" {
			return SeverityError, cond.Reason
		}
	}
	if dep.Status.UnavailableReplicas > 0 && dep.Status.ReadyReplicas < desired {
		return SeverityWarning, "UnavailableReplicas"
	}
	return SeverityInfo, "Scaling"
}

func (s *K8sStreamer) handleNodeObj(runner *clusterRunner, obj any, isUpdate bool) {
	node, ok := obj.(*corev1.Node)
	if !ok || node == nil {
		return
	}
	snap := summarizeNode(node)
	prev, existed, seeded := recordNodeSnapshot(runner, node.Name, snap)
	if shouldSkipNodeEvent(isUpdate, seeded, existed, prev, snap) {
		return
	}

	sev, reason, summary := classifyNodeSnapshot(node.Name, snap)
	entity := EntityKey{Cluster: runner.source.Name, Kind: "Node", Name: node.Name, APIVersion: "v1"}
	if !s.engine.ShouldAdmitSignal(&entity, SignalK8sResource, sev) {
		return
	}
	rec := Record{
		Timestamp:       s.engine.cfg.Now(),
		Signal:          SignalK8sResource,
		Severity:        sev,
		Entity:          entity,
		Source:          "k8s/nodes",
		WireEncoding:    WireK8sProtobuf,
		Summary:         summary,
		Labels:          map[string]string{"reason": reason},
		Object:          buildNodeRecordObject(node, snap),
		ResourceVersion: node.ResourceVersion,
		Fingerprint:     fmt.Sprintf("node:%s:%s", node.Name, reason),
	}
	s.engine.ingestOwned(&rec)
}

func (s *K8sStreamer) handleNodeDelete(runner *clusterRunner, obj any) {
	node, ok := unwrapDeletedObject[*corev1.Node](obj)
	if !ok || node == nil {
		return
	}
	runner.nodes.Delete(node.Name)
}

func shouldSkipNodeEvent(isUpdate, seeded, existed bool, prev, snap nodeSnapshot) bool {
	healthy := snap.ready && !snap.memoryPressure && !snap.diskPressure && !snap.pidPressure
	if !isUpdate && !seeded && healthy {
		return true
	}
	return existed && prev == snap
}

func recordNodeSnapshot(runner *clusterRunner, name string, snap nodeSnapshot) (prev nodeSnapshot, existed, seeded bool) {
	if raw, loaded := runner.nodes.Swap(name, snap); loaded {
		prev, existed = raw.(nodeSnapshot)
	}
	return prev, existed, runner.seeded.Load()
}

func classifyNodeSnapshot(name string, snap nodeSnapshot) (sev Severity, reason, summary string) {
	switch {
	case !snap.ready:
		return SeverityCritical, "NodeNotReady", "Node " + name + " transitioned to NotReady"
	case snap.memoryPressure:
		return SeverityCritical, "MemoryPressure", "Node " + name + " reporting MemoryPressure"
	case snap.diskPressure:
		return SeverityCritical, "DiskPressure", "Node " + name + " reporting DiskPressure"
	case snap.pidPressure:
		return SeverityCritical, "PIDPressure", "Node " + name + " reporting PIDPressure"
	default:
		return SeverityInfo, "NodeReady", "Node " + name + " is Ready"
	}
}

func (s *K8sStreamer) handleCRDMetadataObj(ctx context.Context, runner *clusterRunner, gvr schema.GroupVersionResource, obj any, isUpdate bool) {
	s.handleCRDMetadataObjMode(ctx, runner, gvr, obj, isUpdate, true, false)
}

func (s *K8sStreamer) handleCRDMetadataObjMode(
	ctx context.Context,
	runner *clusterRunner,
	gvr schema.GroupVersionResource,
	obj any,
	isUpdate, synced, asyncPromo bool,
) {
	metaObj, ok := obj.(*metav1.PartialObjectMetadata)
	if !ok || metaObj == nil {
		return
	}
	entity := s.crdEntity(runner.source.Name, gvr, metaObj)
	key := fmt.Sprintf("%s/%s/%s/%s", gvr.Group, gvr.Resource, metaObj.Namespace, metaObj.Name)
	genChanged, rvChanged, isPromoted := recordCRDMetaSnapshot(runner, key, entity.FocusKey(), metaObj.Generation, metaObj.ResourceVersion)
	triggerWatched := s.isTriggerWatchedOnCluster(runner.source.Name, gvr)
	subWatched := s.isSubscriptionWatchedOnCluster(runner.source.Name, gvr)
	if shouldSkipInitialCRDMeta(isUpdate, synced, isPromoted, triggerWatched, subWatched) {
		return
	}
	if !isUpdate && !synced && !isPromoted {
		if subWatched {
			s.emitCRDMetadataRecord(gvr, &entity, metaObj, key)
		}
		return
	}
	if s.shouldPromoteCRDFull(runner, isPromoted, genChanged, rvChanged, triggerWatched, subWatched) {
		if s.dispatchCRDPromotion(ctx, runner, gvr, &entity, key, metaObj.ResourceVersion, asyncPromo) {
			return
		}
	}
	s.emitCRDMetadataRecord(gvr, &entity, metaObj, key)
}

func (s *K8sStreamer) dispatchCRDPromotion(
	ctx context.Context,
	runner *clusterRunner,
	gvr schema.GroupVersionResource,
	entity *EntityKey,
	key, rv string,
	asyncPromo bool,
) bool {
	if asyncPromo {
		return s.enqueueCRDPromotion(runner.source.Name+"/"+key, &crdPromoJob{
			ctx:    ctx,
			runner: runner,
			gvr:    gvr,
			entity: *entity,
			rv:     rv,
		})
	}
	promotedRec, promoted := s.promoteCRDFullRead(ctx, runner, gvr, entity, rv)
	if !promoted {
		return false
	}
	s.engine.ingestOwned(&promotedRec)
	s.maybeTriggerCRDAppCapture(entity, gvr.Resource, &promotedRec)
	return true
}

func shouldSkipInitialCRDMeta(isUpdate, synced, isPromoted, triggerWatched, subWatched bool) bool {
	if isUpdate || isPromoted {
		return false
	}
	if !synced {
		return !subWatched
	}
	return !triggerWatched && !subWatched
}

func (s *K8sStreamer) shouldPromoteCRDFull(runner *clusterRunner, isPromoted, genChanged, rvChanged, triggerWatched, subWatched bool) bool {
	if runner.source.Dynamic == nil {
		return false
	}
	return isPromoted || genChanged || ((triggerWatched || subWatched) && rvChanged)
}

func (s *K8sStreamer) maybeTriggerCRDAppCapture(entity *EntityKey, resource string, rec *Record) {
	if rec.Severity < SeverityWarning || !isTopLevelAppCRD(resource) {
		return
	}
	_, _ = s.engine.FlightRecorder().OnApplicationFailure(
		entity,
		rec.Labels["phase"],
		rec.Labels["health"],
		rec.Labels["resource"],
		rec.Summary,
	)
}

func isTopLevelAppCRD(resource string) bool {
	return resource == "applications" || resource == "rollouts" || resource == "releases"
}

// enrichCapsuleEntity snapshots live in-memory Pod and Node states from the
// cluster's lock-free informer summaries into a Flight Recorder capsule without
// extra Kubernetes API server round-trips.
func (s *K8sStreamer) enrichCapsuleEntity(entity *EntityKey) []ResourceSnapshot {
	if entity == nil {
		return nil
	}
	cluster := canonicalCluster(entity.Cluster)
	runner := s.lookupClusterRunner(cluster)
	if runner == nil {
		return nil
	}
	now := s.engine.cfg.Now()
	_, targetNS, targetApp := entityScope(entity)
	snaps := collectPodSnapshots(runner, cluster, targetNS, targetApp, now)
	return append(snaps, collectDegradedNodeSnapshots(runner, cluster, now, max(16-len(snaps), 0))...)
}

func (s *K8sStreamer) lookupClusterRunner(cluster string) *clusterRunner {
	raw, ok := s.clusters.Load(cluster)
	if !ok {
		return nil
	}
	runner, ok := raw.(*clusterRunner)
	if !ok {
		return nil
	}
	return runner
}

func collectPodSnapshots(runner *clusterRunner, cluster, targetNS, targetApp string, now time.Time) []ResourceSnapshot {
	snaps := make([]ResourceSnapshot, 0, 8)
	lowApp := strings.ToLower(targetApp)
	runner.pods.Range(func(k, v any) bool {
		if len(snaps) >= 12 {
			return false
		}
		key, ok1 := k.(string)
		ps, ok2 := v.(podSnapshot)
		if !ok1 || !ok2 {
			return true
		}
		ns, podName, _ := strings.Cut(key, "/")
		if !podMatchesTarget(ns, podName, targetNS, lowApp) {
			return true
		}
		snaps = append(snaps, buildPodResourceSnapshot(cluster, ns, podName, ps, now))
		return true
	})
	return snaps
}

func podMatchesTarget(ns, podName, targetNS, lowApp string) bool {
	if targetNS != "" && !strings.EqualFold(ns, targetNS) {
		return false
	}
	return lowApp == "" || strings.Contains(strings.ToLower(podName), lowApp)
}

func buildPodResourceSnapshot(cluster, ns, podName string, ps podSnapshot, now time.Time) ResourceSnapshot {
	return ResourceSnapshot{
		CapturedAt: now, Cluster: cluster, Namespace: ns, Kind: "Pod", Name: podName,
		Phase: string(ps.phase), Health: podHealthLabel(ps),
		Summary: fmt.Sprintf("phase=%s ready=%t restarts=%d node=%s waiting=%s terminated=%s",
			ps.phase, ps.ready, ps.restarts, ps.nodeName, ps.waitingReason, ps.termReason),
		Details: map[string]string{
			"node": ps.nodeName, "restarts": strconv.Itoa(int(ps.restarts)),
			"waiting": ps.waitingReason, "terminated": ps.termReason,
		},
	}
}

func collectDegradedNodeSnapshots(runner *clusterRunner, cluster string, now time.Time, limit int) []ResourceSnapshot {
	if limit <= 0 {
		return nil
	}
	var snaps []ResourceSnapshot
	runner.nodes.Range(func(k, v any) bool {
		if len(snaps) >= limit {
			return false
		}
		name, ok1 := k.(string)
		ns, ok2 := v.(nodeSnapshot)
		if !ok1 || !ok2 || isHealthyNodeSnapshot(ns) {
			return true
		}
		snaps = append(snaps, ResourceSnapshot{
			CapturedAt: now, Cluster: cluster, Kind: "Node", Name: name,
			Phase: "Pressure", Health: "Degraded",
			Summary: fmt.Sprintf("ready=%t memPressure=%t diskPressure=%t pidPressure=%t",
				ns.ready, ns.memoryPressure, ns.diskPressure, ns.pidPressure),
		})
		return true
	})
	return snaps
}

func isHealthyNodeSnapshot(ns nodeSnapshot) bool {
	return ns.ready && !ns.memoryPressure && !ns.diskPressure && !ns.pidPressure
}

func podHealthLabel(ps podSnapshot) string {
	if ps.termReason == "OOMKilled" || ps.waitingReason == "CrashLoopBackOff" || ps.phase == corev1.PodFailed {
		return "Failed"
	}
	if !ps.ready || ps.restarts > 0 {
		return "Degraded"
	}
	return "Healthy"
}

func (s *K8sStreamer) emitCRDMetadataRecord(gvr schema.GroupVersionResource, entity *EntityKey, metaObj *metav1.PartialObjectMetadata, key string) {
	sig := crdSignalKind(gvr.Resource)
	if !s.engine.ShouldAdmitSignal(entity, sig, SeverityInfo) {
		return
	}
	rec := Record{
		Timestamp:       s.engine.cfg.Now(),
		Signal:          sig,
		Severity:        SeverityInfo,
		Entity:          *entity,
		Source:          "k8s/crd-meta/" + gvr.Resource,
		WireEncoding:    WireCRDMetadataProto,
		Summary:         fmt.Sprintf("%s %s/%s metadata updated (gen=%d, rv=%s)", entity.Kind, metaObj.Namespace, metaObj.Name, metaObj.Generation, metaObj.ResourceVersion),
		Labels:          map[string]string{"generation": strconv.FormatInt(metaObj.Generation, 10), "resource": gvr.Resource},
		ResourceVersion: metaObj.ResourceVersion,
		Fingerprint:     fmt.Sprintf("crd-meta:%s:%d", key, metaObj.Generation),
	}
	s.engine.ingestOwned(&rec)
}

func (s *K8sStreamer) resolveCRDKind(gvr schema.GroupVersionResource) string {
	if s != nil && s.engine != nil {
		if k := s.engine.SchemaCatalog().KindForGVR(gvr); k != "" {
			return k
		}
	}
	return singularCRDTitle(gvr.Resource)
}

func (s *K8sStreamer) crdEntity(cluster string, gvr schema.GroupVersionResource, metaObj *metav1.PartialObjectMetadata) EntityKey {
	kind := metaObj.Kind
	// Real Kubernetes PartialObjectMetadata protobuf watches always stamp
	// Kind="PartialObjectMetadata" and APIVersion="meta.k8s.io/v1". Replace those
	// wire wrapper values with the actual CRD Kind and Group/Version!
	if kind == "" || kind == "PartialObjectMetadata" {
		kind = s.resolveCRDKind(gvr)
	}
	apiVersion := metaObj.APIVersion
	if apiVersion == "" || apiVersion == "meta.k8s.io/v1" {
		if gvr.Group != "" {
			apiVersion = gvr.Group + "/" + gvr.Version
		} else {
			apiVersion = gvr.Version
		}
	}
	return EntityKey{
		Cluster:     cluster,
		Namespace:   metaObj.Namespace,
		Application: extractAppLabel(metaObj.Labels, gvr.Resource, metaObj.Name),
		Kind:        kind,
		Name:        metaObj.Name,
		APIVersion:  apiVersion,
	}
}

func recordCRDMetaSnapshot(runner *clusterRunner, key, focusKey string, gen int64, rv string) (genChanged, rvChanged, isPromoted bool) {
	var prev crdMetaSnapshot
	var existed bool
	if raw, loaded := runner.crdMeta.Swap(key, crdMetaSnapshot{generation: gen, rv: rv}); loaded {
		prev, existed = raw.(crdMetaSnapshot)
	}
	return !existed || prev.generation != gen, !existed || prev.rv != rv, runner.isPromoted(focusKey)
}

func crdSignalKind(resource string) SignalKind {
	if resource == "rollouts" || resource == "releases" {
		return SignalRollout
	}
	return SignalK8sResource
}

func (s *K8sStreamer) handleCRDMetadataDelete(runner *clusterRunner, gvr schema.GroupVersionResource, obj any) {
	metaObj, ok := unwrapDeletedObject[*metav1.PartialObjectMetadata](obj)
	if !ok || metaObj == nil {
		return
	}
	key := fmt.Sprintf("%s/%s/%s/%s", gvr.Group, gvr.Resource, metaObj.Namespace, metaObj.Name)
	runner.crdMeta.Delete(key)
}

func (s *K8sStreamer) promoteCRDFullRead(
	ctx context.Context,
	runner *clusterRunner,
	gvr schema.GroupVersionResource,
	entity *EntityKey,
	rv string,
) (Record, bool) {
	// Key the LRU cache by object identity (not @rv) so steady-state status RV
	// updates replace the previous snapshot in-place instead of retaining
	// hundreds of historical copies of the same CRD in live heap.
	objKey := fmt.Sprintf("%s/%s/%s/%s/%s", runner.source.Name, gvr.Group, gvr.Resource, entity.Namespace, entity.Name)
	if s.crdCache != nil {
		if cached, hit := s.crdCache.Get(objKey); hit && (rv == "" || cached.ResourceVersion == rv) {
			s.engine.inst.RecordCRDPromotion(ctx, "cache_hit")
			out := cached.cloneSharedObject()
			out.Timestamp = s.engine.cfg.Now()
			return out, true
		}
	}

	readCtx, span := StartStreamSpan(ctx, "stream.k8s.promote_crd",
		attribute.String("cluster", runner.source.Name),
		attribute.String("resource", gvr.Resource),
		attribute.String("namespace", entity.Namespace),
		attribute.String("name", entity.Name),
	)
	defer span.End()

	sfKey := objKey + "@" + rv
	val, err, _ := s.crdGroup.Do(sfKey, func() (any, error) {
		return s.fetchPromotedCRDRecord(readCtx, runner, gvr, entity)
	})
	if err != nil {
		s.engine.inst.RecordCRDPromotion(readCtx, "error")
		return Record{}, false
	}
	rec, ok := val.(Record)
	if !ok {
		return Record{}, false
	}
	s.engine.inst.RecordCRDPromotion(readCtx, "fetch")
	if s.crdCache != nil {
		s.crdCache.Put(objKey, rec.cloneSharedObject(), int64(rec.EstimateBytes()))
	}
	return rec.cloneSharedObject(), true
}

func (s *K8sStreamer) fetchPromotedCRDRecord(
	ctx context.Context,
	runner *clusterRunner,
	gvr schema.GroupVersionResource,
	entity *EntityKey,
) (Record, error) {
	u, err := fetchUnstructuredObject(ctx, runner.source.Dynamic, gvr, entity.Namespace, entity.Name)
	if err != nil || u == nil {
		return Record{}, fmt.Errorf("fetch promoted CRD: %w", err)
	}

	resolvedEntity := *entity
	if k := u.GetKind(); k != "" {
		resolvedEntity.Kind = k
	}
	if av := u.GetAPIVersion(); av != "" {
		resolvedEntity.APIVersion = av
	}
	phase, health, message := extractUnstructuredStatus(u)
	labels := buildCRDLabels(u, gvr.Resource, phase, health)
	summary := fmt.Sprintf("%s %s/%s: phase=%s health=%s", resolvedEntity.Kind, resolvedEntity.Namespace, resolvedEntity.Name, firstNonEmpty(phase, "Active"), firstNonEmpty(health, "Unknown"))
	if message != "" {
		summary += " — " + truncateText(message, 120)
	}
	return Record{
		Timestamp:       s.engine.cfg.Now(),
		Signal:          crdSignalKind(gvr.Resource),
		Severity:        classifyStatusSeverity(phase, health, message),
		Entity:          resolvedEntity,
		Source:          "k8s/crd-full/" + gvr.Resource,
		WireEncoding:    WireCRDFullJSON,
		Summary:         summary,
		Body:            message,
		Labels:          labels,
		Object:          sanitizeRecordObject(u.Object),
		ResourceVersion: u.GetResourceVersion(),
		Fingerprint:     fmt.Sprintf("crd-full:%s:%s:%s:%s", gvr.Resource, resolvedEntity.Namespace, resolvedEntity.Name, phase),
		objectSanitized: true,
	}, nil
}

func fetchUnstructuredObject(ctx context.Context, dyn dynamic.Interface, gvr schema.GroupVersionResource, ns, name string) (*unstructured.Unstructured, error) {
	readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if ns != "" {
		u, err := dyn.Resource(gvr).Namespace(ns).Get(readCtx, name, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("get namespaced CRD %s/%s: %w", ns, name, err)
		}
		return u, nil
	}
	u, err := dyn.Resource(gvr).Get(readCtx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get cluster CRD %s: %w", name, err)
	}
	return u, nil
}

func buildCRDLabels(u *unstructured.Unstructured, resource, phase, health string) map[string]string {
	objLabels := u.GetLabels()
	labels := make(map[string]string, min(len(objLabels), 32)+5)
	copied := 0
	for k, v := range objLabels {
		if copied >= 32 {
			break
		}
		labels[k] = v
		copied++
	}
	labels["resource"] = resource
	labels["generation"] = strconv.FormatInt(u.GetGeneration(), 10)
	if phase != "" {
		labels["phase"] = phase
	}
	if health != "" {
		labels["health"] = health
	}
	if rev, found, err := unstructured.NestedString(u.Object, "status", "currentRevision"); err == nil && found && rev != "" {
		labels["revision"] = rev
	}
	return labels
}

func buildEventRecordObject(ev *corev1.Event) map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Event",
		"type":       ev.Type,
		"reason":     ev.Reason,
		"message":    truncateText(ev.Message, 240),
		"count":      int64(max(ev.Count, 1)),
		"involvedObject": map[string]any{
			"kind":       ev.InvolvedObject.Kind,
			"name":       ev.InvolvedObject.Name,
			"namespace":  ev.InvolvedObject.Namespace,
			"apiVersion": ev.InvolvedObject.APIVersion,
		},
		"source": map[string]any{
			"component": ev.Source.Component,
			"host":      ev.Source.Host,
		},
	}
}

func buildPodRecordObject(pod *corev1.Pod, snap podSnapshot) map[string]any {
	conds := make([]any, 0, len(pod.Status.Conditions))
	for i := range pod.Status.Conditions {
		c := &pod.Status.Conditions[i]
		conds = append(conds, map[string]any{
			"type":    string(c.Type),
			"status":  string(c.Status),
			"reason":  c.Reason,
			"message": truncateText(c.Message, 160),
		})
	}
	cStatuses := make([]any, 0, len(pod.Status.ContainerStatuses))
	for i := range pod.Status.ContainerStatuses {
		cs := &pod.Status.ContainerStatuses[i]
		cStatuses = append(cStatuses, map[string]any{
			"name":         cs.Name,
			"image":        cs.Image,
			"ready":        cs.Ready,
			"started":      cs.Started != nil && *cs.Started,
			"restartCount": int64(cs.RestartCount),
		})
	}
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": map[string]any{
			"name":        pod.Name,
			"namespace":   pod.Namespace,
			"labels":      cloneSmallMap(pod.Labels),
			"annotations": cloneSmallMap(pod.Annotations),
		},
		"spec": map[string]any{
			"nodeName":           snap.nodeName,
			"restartPolicy":      string(pod.Spec.RestartPolicy),
			"serviceAccountName": pod.Spec.ServiceAccountName,
		},
		"status": map[string]any{
			"phase":             string(snap.phase),
			"podIP":             pod.Status.PodIP,
			"hostIP":            pod.Status.HostIP,
			"ready":             snap.ready,
			"restarts":          int64(snap.restarts),
			"waitingReason":     snap.waitingReason,
			"terminatedReason":  snap.termReason,
			"qosClass":          string(pod.Status.QOSClass),
			"conditions":        conds,
			"containerStatuses": cStatuses,
		},
	}
}

func buildDeploymentRecordObject(dep *appsv1.Deployment, desired int32) map[string]any {
	conds := make([]any, 0, len(dep.Status.Conditions))
	for i := range dep.Status.Conditions {
		c := &dep.Status.Conditions[i]
		conds = append(conds, map[string]any{
			"type":    string(c.Type),
			"status":  string(c.Status),
			"reason":  c.Reason,
			"message": truncateText(c.Message, 160),
		})
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name":        dep.Name,
			"namespace":   dep.Namespace,
			"generation":  dep.Generation,
			"labels":      cloneSmallMap(dep.Labels),
			"annotations": cloneSmallMap(dep.Annotations),
		},
		"spec": map[string]any{
			"replicas": int64(desired),
			"paused":   dep.Spec.Paused,
		},
		"status": map[string]any{
			"replicas":            int64(dep.Status.Replicas),
			"readyReplicas":       int64(dep.Status.ReadyReplicas),
			"availableReplicas":   int64(dep.Status.AvailableReplicas),
			"unavailableReplicas": int64(dep.Status.UnavailableReplicas),
			"updatedReplicas":     int64(dep.Status.UpdatedReplicas),
			"conditions":          conds,
		},
	}
}

func buildNodeRecordObject(node *corev1.Node, snap nodeSnapshot) map[string]any {
	conds := make([]any, 0, len(node.Status.Conditions))
	for i := range node.Status.Conditions {
		c := &node.Status.Conditions[i]
		conds = append(conds, map[string]any{
			"type":    string(c.Type),
			"status":  string(c.Status),
			"reason":  c.Reason,
			"message": truncateText(c.Message, 160),
		})
	}
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata": map[string]any{
			"name":        node.Name,
			"labels":      cloneSmallMap(node.Labels),
			"annotations": cloneSmallMap(node.Annotations),
		},
		"spec": map[string]any{
			"unschedulable": node.Spec.Unschedulable,
		},
		"status": map[string]any{
			"ready":          snap.ready,
			"memoryPressure": snap.memoryPressure,
			"diskPressure":   snap.diskPressure,
			"pidPressure":    snap.pidPressure,
			"conditions":     conds,
		},
	}
}

// stripBloatedMetadata aggressively trims Kubernetes objects inside SharedInformer
// caches (managedFields, last-applied-configuration, heavy Pod specs/volumes/envs,
// Deployment pod templates, and Node image lists) to reduce informer memory
// footprint by 60-85% on large clusters while preserving all status/labels needed.
func stripBloatedMetadata(obj any) (any, error) {
	if accessor, err := meta.Accessor(obj); err == nil {
		accessor.SetManagedFields(nil)
		if anns := accessor.GetAnnotations(); len(anns) > 0 {
			if _, exists := anns[lastAppliedConfigAnnotation]; exists {
				cleaned := maps.Clone(anns)
				delete(cleaned, lastAppliedConfigAnnotation)
				accessor.SetAnnotations(cleaned)
			}
		}
	}
	switch typed := obj.(type) {
	case *corev1.Pod:
		trimPodSpec(typed)
	case *appsv1.Deployment:
		typed.Spec.Template = corev1.PodTemplateSpec{}
	case *corev1.Node:
		typed.Status.Images = nil
	}
	return obj, nil
}

func trimPodSpec(pod *corev1.Pod) {
	trimmedContainers := make([]corev1.Container, len(pod.Spec.Containers))
	for i := range pod.Spec.Containers {
		trimmedContainers[i] = corev1.Container{
			Name:  pod.Spec.Containers[i].Name,
			Image: pod.Spec.Containers[i].Image,
		}
	}
	pod.Spec = corev1.PodSpec{
		NodeName:   pod.Spec.NodeName,
		Containers: trimmedContainers,
	}
}

func summarizePod(pod *corev1.Pod) podSnapshot {
	snap := podSnapshot{phase: pod.Status.Phase, nodeName: pod.Spec.NodeName}
	for i := range pod.Status.Conditions {
		if pod.Status.Conditions[i].Type == corev1.PodReady && pod.Status.Conditions[i].Status == corev1.ConditionTrue {
			snap.ready = true
		}
	}
	for i := range pod.Status.ContainerStatuses {
		applyContainerStatus(&snap, &pod.Status.ContainerStatuses[i])
	}
	return snap
}

func applyContainerStatus(snap *podSnapshot, cs *corev1.ContainerStatus) {
	snap.restarts += cs.RestartCount
	if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
		snap.waitingReason = cs.State.Waiting.Reason
	}
	if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.Reason != "" {
		snap.termReason = cs.LastTerminationState.Terminated.Reason
	}
	if cs.State.Terminated != nil && cs.State.Terminated.Reason != "" {
		snap.termReason = cs.State.Terminated.Reason
	}
}

func classifyPodTransition(pod *corev1.Pod, prev, curr podSnapshot, existed bool) (sev Severity, summary, reason string) {
	if sev, msg, reason, matched := classifyPodFailure(pod, curr); matched {
		return sev, msg, reason
	}
	if existed && curr.restarts > prev.restarts {
		sev := SeverityWarning
		if curr.restarts >= 3 {
			sev = SeverityError
		}
		return sev, fmt.Sprintf("Pod %s/%s restarted (%d -> %d)", pod.Namespace, pod.Name, prev.restarts, curr.restarts), "ContainerRestart"
	}
	if existed && prev.ready && !curr.ready {
		return SeverityWarning, fmt.Sprintf("Pod %s/%s became NotReady (phase=%s)", pod.Namespace, pod.Name, curr.phase), "PodNotReady"
	}
	return SeverityInfo, fmt.Sprintf("Pod %s/%s phase=%s ready=%t", pod.Namespace, pod.Name, curr.phase, curr.ready), string(curr.phase)
}

func classifyPodFailure(pod *corev1.Pod, curr podSnapshot) (sev Severity, summary, reason string, matched bool) {
	switch {
	case curr.termReason == "OOMKilled":
		return SeverityCritical, fmt.Sprintf("Pod %s/%s container OOMKilled (restarts=%d)", pod.Namespace, pod.Name, curr.restarts), "OOMKilled", true
	case curr.waitingReason == "CrashLoopBackOff":
		return SeverityCritical, fmt.Sprintf("Pod %s/%s in CrashLoopBackOff (restarts=%d)", pod.Namespace, pod.Name, curr.restarts), "CrashLoopBackOff", true
	case curr.waitingReason == "ImagePullBackOff" || curr.waitingReason == "ErrImagePull":
		return SeverityError, fmt.Sprintf("Pod %s/%s failed image pull: %s", pod.Namespace, pod.Name, curr.waitingReason), curr.waitingReason, true
	case curr.phase == corev1.PodFailed:
		return SeverityError, fmt.Sprintf("Pod %s/%s entered Failed phase", pod.Namespace, pod.Name), "PodFailed", true
	default:
		return 0, "", "", false
	}
}

func summarizeNode(node *corev1.Node) nodeSnapshot {
	var snap nodeSnapshot
	for i := range node.Status.Conditions {
		cond := &node.Status.Conditions[i]
		switch cond.Type {
		case corev1.NodeReady:
			snap.ready = cond.Status == corev1.ConditionTrue
		case corev1.NodeMemoryPressure:
			snap.memoryPressure = cond.Status == corev1.ConditionTrue
		case corev1.NodeDiskPressure:
			snap.diskPressure = cond.Status == corev1.ConditionTrue
		case corev1.NodePIDPressure:
			snap.pidPressure = cond.Status == corev1.ConditionTrue
		case corev1.NodeNetworkUnavailable,
			corev1.NodeGracefulNodeShutdownInProgress,
			corev1.NodeDrainInProgress,
			corev1.NodeDrained,
			corev1.NodeMaintenancePlanned,
			corev1.NodeMaintenanceInProgress:
		}
	}
	return snap
}

func extractUnstructuredStatus(u *unstructured.Unstructured) (phase, health, message string) {
	phase = nestedString(u.Object, "status", "phase")
	health = firstNonEmpty(nestedString(u.Object, "status", "health", "status"), nestedString(u.Object, "status", "health"))
	message = firstNonEmpty(nestedString(u.Object, "status", "message"), firstFalseConditionMessage(u.Object))
	return phase, health, message
}

func nestedString(obj map[string]any, fields ...string) string {
	v, found, err := unstructured.NestedString(obj, fields...)
	if err != nil || !found {
		return ""
	}
	return v
}

func firstFalseConditionMessage(obj map[string]any) string {
	conds, found, err := unstructured.NestedSlice(obj, "status", "conditions")
	if err != nil || !found {
		return ""
	}
	for _, item := range conds {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		status, okStatus := m["status"].(string)
		msg, okMsg := m["message"].(string)
		if okStatus && status == "False" && okMsg && msg != "" {
			return msg
		}
	}
	return ""
}

func classifyStatusSeverity(phase, health, message string) Severity {
	combined := strings.ToLower(phase + " " + health + " " + message)
	switch {
	case containsAny(combined, []string{"failed", "aborted", "critical"}):
		return SeverityError
	case containsAny(combined, []string{"degraded", "paused", "rollback", "outofsync"}):
		return SeverityWarning
	default:
		return SeverityInfo
	}
}

func extractAppLabel(labels map[string]string, kind, name string) string {
	for _, key := range []string{"app.paprika.io/name", "app.kubernetes.io/name", "app.kubernetes.io/instance", "app"} {
		if v := strings.TrimSpace(labels[key]); v != "" {
			return v
		}
	}
	return inferAppFromName(kind, name)
}

var wellKnownCRDKinds = map[string]string{
	"applications":           "Application",
	"releases":               "Release",
	"rollouts":               "Rollout",
	"pipelines":              "Pipeline",
	"clusters":               "Cluster",
	"observabilityproviders": "ObservabilityProvider",
	"certificates":           "Certificate",
	"httproutes":             "HTTPRoute",
	"scaledobjects":          "ScaledObject",
	"externalsecrets":        "ExternalSecret",
	"prometheusrules":        "PrometheusRule",
	"workflows":              "Workflow",
	"servicemonitors":        "ServiceMonitor",
	"virtualservices":        "VirtualService",
}

func singularCRDTitle(resource string) string {
	if known, ok := wellKnownCRDKinds[resource]; ok {
		return known
	}
	if strings.HasSuffix(resource, "s") && len(resource) > 1 {
		resource = resource[:len(resource)-1]
	}
	if resource == "" {
		return ""
	}
	return strings.ToUpper(resource[:1]) + resource[1:]
}

func eventTimestamp(ev *corev1.Event) time.Time {
	switch {
	case !ev.EventTime.IsZero():
		return ev.EventTime.UTC()
	case !ev.LastTimestamp.IsZero():
		return ev.LastTimestamp.UTC()
	case !ev.FirstTimestamp.IsZero():
		return ev.FirstTimestamp.UTC()
	default:
		return time.Now().UTC()
	}
}

func unwrapDeletedObject[T runtime.Object](obj any) (T, bool) {
	if direct, ok := obj.(T); ok {
		return direct, true
	}
	if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		if inner, ok := tomb.Obj.(T); ok {
			return inner, true
		}
	}
	var zero T
	return zero, false
}
