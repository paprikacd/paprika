package stream

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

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
