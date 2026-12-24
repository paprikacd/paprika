package stream

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/cache"
)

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
