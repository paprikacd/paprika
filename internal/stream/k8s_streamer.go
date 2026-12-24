package stream

import (
	"context"
	"fmt"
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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
