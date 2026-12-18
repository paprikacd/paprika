package stream

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer/protobuf"
	"k8s.io/apimachinery/pkg/runtime/serializer/streaming"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

// emulatedCRDSpec defines one realistic production CRD served by the in-process
// multi-cluster Kubernetes API server emulator.
type emulatedCRDSpec struct {
	GVR        schema.GroupVersionResource
	Kind       string
	Singular   string
	Namespaced bool
	ShortNames []string
	// SchemaFields are exposed in the CRD's OpenAPI v3 validation schema so
	// SchemaCatalog discovers live CRD fields over the real K8s API.
	SpecProps   map[string]apiextensionsv1.JSONSchemaProps
	StatusProps map[string]apiextensionsv1.JSONSchemaProps
}

// fleetEmulated10CRDs defines 10 realistic production CRDs across 8 API groups,
// including an intentional Kind collision (`Cluster` in both clusters.paprika.io/v1
// and postgresql.cnpg.io/v1) to exercise apiVersion disambiguation end-to-end.
var fleetEmulated10CRDs = []emulatedCRDSpec{
	{
		GVR:        schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"},
		Kind:       "Application",
		Singular:   "application",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"revision": {Type: "string"},
			"replicas": {Type: "integer"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":           {Type: "string", Enum: jsonEnums("Healthy", "Progressing", "Degraded", "Failed")},
			"health":          {Type: "string", Enum: jsonEnums("Healthy", "Degraded", "Missing")},
			"currentRevision": {Type: "string"},
			"message":         {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "releases"},
		Kind:       "Release",
		Singular:   "release",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"commitSHA": {Type: "string"},
			"stage":     {Type: "string"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":   {Type: "string", Enum: jsonEnums("Pending", "Promoting", "Succeeded", "Failed", "RolledBack")},
			"message": {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "rollouts.paprika.io", Version: "v1", Resource: "rollouts"},
		Kind:       "Rollout",
		Singular:   "rollout",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"canaryWeight": {Type: "integer"},
			"strategy":     {Type: "string"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":           {Type: "string", Enum: jsonEnums("Progressing", "Paused", "Healthy", "Degraded", "Aborted")},
			"health":          {Type: "string"},
			"currentRevision": {Type: "string"},
			"message":         {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"},
		Kind:       "Certificate",
		Singular:   "certificate",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"secretName": {Type: "string"},
			"dnsNames":   {Type: "array", Items: &apiextensionsv1.JSONSchemaPropsOrArray{Schema: &apiextensionsv1.JSONSchemaProps{Type: "string"}}},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":       {Type: "string", Enum: jsonEnums("Ready", "Issuing", "Failed")},
			"renewalTime": {Type: "string"},
			"message":     {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
		Kind:       "HTTPRoute",
		Singular:   "httproute",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"hostnames": {Type: "array", Items: &apiextensionsv1.JSONSchemaPropsOrArray{Schema: &apiextensionsv1.JSONSchemaProps{Type: "string"}}},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":   {Type: "string", Enum: jsonEnums("Accepted", "Degraded", "Rejected")},
			"message": {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "keda.sh", Version: "v1alpha1", Resource: "scaledobjects"},
		Kind:       "ScaledObject",
		Singular:   "scaledobject",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"minReplicaCount": {Type: "integer"},
			"maxReplicaCount": {Type: "integer"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":              {Type: "string", Enum: jsonEnums("Ready", "Fallback", "Degraded")},
			"pausedReplicaCount": {Type: "integer"},
			"message":            {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "external-secrets.io", Version: "v1beta1", Resource: "externalsecrets"},
		Kind:       "ExternalSecret",
		Singular:   "externalsecret",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"refreshInterval": {Type: "string"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":          {Type: "string", Enum: jsonEnums("SecretSynced", "SecretSyncedError", "Degraded")},
			"syncedResource": {Type: "string"},
			"message":        {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "clusters"},
		Kind:       "Cluster",
		Singular:   "cluster",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"instances": {Type: "integer"},
			"imageName": {Type: "string"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":          {Type: "string", Enum: jsonEnums("Cluster in healthy state", "Failing over", "Degraded", "Failed")},
			"readyInstances": {Type: "integer"},
			"currentPrimary": {Type: "string"},
			"message":        {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "monitoring.coreos.com", Version: "v1", Resource: "prometheusrules"},
		Kind:       "PrometheusRule",
		Singular:   "prometheusrule",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"ruleGroupCount": {Type: "integer"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":   {Type: "string", Enum: jsonEnums("Loaded", "Failed")},
			"message": {Type: "string"},
		},
	},
	{
		GVR:        schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "workflows"},
		Kind:       "Workflow",
		Singular:   "workflow",
		Namespaced: true,
		SpecProps: map[string]apiextensionsv1.JSONSchemaProps{
			"entrypoint": {Type: "string"},
		},
		StatusProps: map[string]apiextensionsv1.JSONSchemaProps{
			"phase":    {Type: "string", Enum: jsonEnums("Pending", "Running", "Succeeded", "Failed", "Error")},
			"progress": {Type: "string"},
			"message":  {Type: "string"},
		},
	},
}

func jsonEnums(vals ...string) []apiextensionsv1.JSON {
	out := make([]apiextensionsv1.JSON, 0, len(vals))
	for _, v := range vals {
		raw, _ := json.Marshal(v)
		out = append(out, apiextensionsv1.JSON{Raw: raw})
	}
	return out
}

// k8sEmulatorStats tracks real HTTP/protobuf/JSON wire metrics across all
// emulated Kubernetes clusters.
type k8sEmulatorStats struct {
	ListRequests       atomic.Int64
	WatchConnections   atomic.Int64
	ActiveWatches      atomic.Int64
	DynamicGetRequests atomic.Int64
	DiscoveryRequests  atomic.Int64
	CRDListRequests    atomic.Int64
	WatchEventsSent    atomic.Int64
	ProtoListBytes     atomic.Int64
	ProtoWatchBytes    atomic.Int64
	MetaListBytes      atomic.Int64
	MetaWatchBytes     atomic.Int64
	DynamicJSONBytes   atomic.Int64
}

type emulatorWatchSub struct {
	ch       chan watch.Event
	metaOnly bool
	gvrKey   string
}

type emulatedClusterStore struct {
	name string
	mu   sync.RWMutex
	rv   atomic.Uint64

	namespaces  []string
	pods        map[string]*corev1.Pod
	events      map[string]*corev1.Event
	deployments map[string]*appsv1.Deployment
	nodes       map[string]*corev1.Node
	// gvrKey -> "ns/name" -> unstructured
	crds map[string]map[string]*unstructured.Unstructured

	watchMu  sync.Mutex
	watchers map[string]map[*emulatorWatchSub]struct{}
}

func newEmulatedClusterStore(name string) *emulatedClusterStore {
	c := &emulatedClusterStore{
		name:        name,
		namespaces:  []string{"commerce", "payments", "platform", "data"},
		pods:        make(map[string]*corev1.Pod),
		events:      make(map[string]*corev1.Event),
		deployments: make(map[string]*appsv1.Deployment),
		nodes:       make(map[string]*corev1.Node),
		crds:        make(map[string]map[string]*unstructured.Unstructured),
		watchers:    make(map[string]map[*emulatorWatchSub]struct{}),
	}
	c.rv.Store(1)
	return c
}

func (c *emulatedClusterStore) nextRV() string {
	return strconv.FormatUint(c.rv.Add(1), 10)
}

func (c *emulatedClusterStore) currentRV() string {
	return strconv.FormatUint(c.rv.Load(), 10)
}

func (c *emulatedClusterStore) addWatcher(gvrKey string, metaOnly bool) *emulatorWatchSub {
	sub := &emulatorWatchSub{
		ch:       make(chan watch.Event, 256),
		metaOnly: metaOnly,
		gvrKey:   gvrKey,
	}
	c.watchMu.Lock()
	set := c.watchers[gvrKey]
	if set == nil {
		set = make(map[*emulatorWatchSub]struct{})
		c.watchers[gvrKey] = set
	}
	set[sub] = struct{}{}
	c.watchMu.Unlock()
	return sub
}

func (c *emulatedClusterStore) removeWatcher(sub *emulatorWatchSub) {
	c.watchMu.Lock()
	if set := c.watchers[sub.gvrKey]; set != nil {
		delete(set, sub)
	}
	c.watchMu.Unlock()
}

func (c *emulatedClusterStore) broadcast(gvrKey string, evType watch.EventType, obj runtime.Object) {
	c.watchMu.Lock()
	set := c.watchers[gvrKey]
	if len(set) == 0 {
		c.watchMu.Unlock()
		return
	}
	subs := make([]*emulatorWatchSub, 0, len(set))
	for sub := range set {
		subs = append(subs, sub)
	}
	c.watchMu.Unlock()

	for _, sub := range subs {
		evObj := obj
		if sub.metaOnly {
			if u, ok := obj.(*unstructured.Unstructured); ok {
				evObj = unstructuredToPartialMeta(u)
			}
		}
		select {
		case sub.ch <- watch.Event{Type: evType, Object: evObj}:
		default:
		}
	}
}

func (c *emulatedClusterStore) activeWatcherCount(gvrKey string) int {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	return len(c.watchers[gvrKey])
}

// multiClusterK8sEmulator serves N independent Kubernetes clusters over a real
// HTTP/2 TLS httptest server speaking authentic Kubernetes protobuf for built-in
// resources, protobuf PartialObjectMetadata for CRD informers, JSON for dynamic
// Tier-2 GETs, and full Discovery + CRD OpenAPI v3 APIs.
type multiClusterK8sEmulator struct {
	server        *httptest.Server
	caPEM         []byte
	protoSer      *protobuf.Serializer
	protoRaw      *protobuf.RawSerializer
	metaProtoSer  *protobuf.Serializer
	metaProtoRaw  *protobuf.RawSerializer
	metaScheme    *runtime.Scheme
	crdSpecs      []emulatedCRDSpec
	crdByGVR      map[string]emulatedCRDSpec
	crdListCached []byte
	apiGroupsJSON []byte
	groupResJSON  map[string][]byte

	mu       sync.RWMutex
	clusters map[string]*emulatedClusterStore
	stats    k8sEmulatorStats
	closed   chan struct{}
	closeOne sync.Once

	// Optional artificial latency for Dynamic GETs to simulate real API server RTT.
	dynamicGetDelay time.Duration
}

func newMultiClusterK8sEmulator(tb testing.TB, clusterCount int, crdSpecs []emulatedCRDSpec) *multiClusterK8sEmulator {
	tb.Helper()

	metaScheme := runtime.NewScheme()
	if err := metav1.AddMetaToScheme(metaScheme); err != nil {
		tb.Fatalf("register meta scheme: %v", err)
	}
	// Ensure metav1.WatchEvent is registered for protobuf raw streaming.
	metaScheme.AddKnownTypes(metav1.SchemeGroupVersion,
		&metav1.PartialObjectMetadata{},
		&metav1.PartialObjectMetadataList{},
		&metav1.WatchEvent{},
		&metav1.Status{},
	)

	e := &multiClusterK8sEmulator{
		protoSer:     protobuf.NewSerializer(scheme.Scheme, scheme.Scheme),
		protoRaw:     protobuf.NewRawSerializer(scheme.Scheme, scheme.Scheme),
		metaProtoSer: protobuf.NewSerializer(metaScheme, metaScheme),
		metaProtoRaw: protobuf.NewRawSerializer(metaScheme, metaScheme),
		metaScheme:   metaScheme,
		crdSpecs:     append([]emulatedCRDSpec(nil), crdSpecs...),
		crdByGVR:     make(map[string]emulatedCRDSpec, len(crdSpecs)),
		groupResJSON: make(map[string][]byte),
		clusters:     make(map[string]*emulatedClusterStore, clusterCount),
		closed:       make(chan struct{}),
	}
	for _, spec := range e.crdSpecs {
		e.crdByGVR[gvrCacheKey(spec.GVR)] = spec
	}
	e.prebuildDiscoveryPayloads()

	for i := range clusterCount {
		name := fmt.Sprintf("fleet-%03d", i)
		e.clusters[name] = newEmulatedClusterStore(name)
	}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(e.serveHTTP))
	srv.EnableHTTP2 = true
	srv.Config.HTTP2 = &http.HTTP2Config{
		MaxConcurrentStreams: 4096,
	}
	srv.StartTLS()
	e.server = srv

	cert, err := x509.ParseCertificate(srv.TLS.Certificates[0].Certificate[0])
	if err != nil {
		srv.Close()
		tb.Fatalf("parse httptest TLS cert: %v", err)
	}
	e.caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	tb.Cleanup(e.Close)
	return e
}

func (e *multiClusterK8sEmulator) Close() {
	e.closeOne.Do(func() {
		close(e.closed)
		if e.server != nil {
			e.server.CloseClientConnections()
			e.server.Close()
		}
	})
}

func (e *multiClusterK8sEmulator) RestConfigFor(clusterName string) *rest.Config {
	return &rest.Config{
		Host:  e.server.URL + "/clusters/" + clusterName,
		QPS:   2000,
		Burst: 4000,
		TLSClientConfig: rest.TLSClientConfig{
			CAData: e.caPEM,
		},
	}
}

func (e *multiClusterK8sEmulator) ClusterNames() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	names := make([]string, 0, len(e.clusters))
	for name := range e.clusters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (e *multiClusterK8sEmulator) cluster(name string) *emulatedClusterStore {
	e.mu.RLock()
	c := e.clusters[name]
	e.mu.RUnlock()
	return c
}

// SeedClusterRealisticObjects populates pods (with realistic managedFields,
// last-applied-configuration, env vars, and volumes to verify stripBloatedMetadata),
// nodes (with realistic image lists), deployments, and instances of every CRD.
func (e *multiClusterK8sEmulator) SeedClusterRealisticObjects(clusterName string, podsPerCluster, crdInstancesPerType int) {
	c := e.cluster(clusterName)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	// Seed 2 realistic nodes with heavy image lists (trimmed by stripBloatedMetadata).
	for n := range 2 {
		nodeName := fmt.Sprintf("%s-node-%02d", clusterName, n)
		images := make([]corev1.ContainerImage, 25)
		for img := range images {
			images[img] = corev1.ContainerImage{
				Names:     []string{fmt.Sprintf("ghcr.io/paprika/service-%02d@sha256:%064x", img, img+n)},
				SizeBytes: 128 << 20,
			}
		}
		c.nodes[nodeName] = &corev1.Node{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Node"},
			ObjectMeta: metav1.ObjectMeta{
				Name:            nodeName,
				ResourceVersion: c.nextRV(),
				Labels:          map[string]string{"topology.kubernetes.io/zone": clusterName + "-a"},
				ManagedFields:   realisticManagedFields("kubelet"),
			},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
				Images:     images,
			},
		}
	}

	// Seed pods with realistic bloat (env vars, volumes, managedFields, last-applied-configuration).
	for p := range podsPerCluster {
		ns := c.namespaces[p%len(c.namespaces)]
		app := fmt.Sprintf("svc-%s-%02d", ns, p%4)
		podName := fmt.Sprintf("%s-%02d-7c8b9", app, p)
		c.pods[ns+"/"+podName] = buildRealisticPod(ns, podName, app, clusterName+"-node-00", c.nextRV(), true, 0, "", "")
	}

	// Seed deployments.
	for i, ns := range c.namespaces {
		depName := fmt.Sprintf("svc-%s-00", ns)
		replicas := int32(3)
		c.deployments[ns+"/"+depName] = &appsv1.Deployment{
			TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
			ObjectMeta: metav1.ObjectMeta{
				Name:            depName,
				Namespace:       ns,
				Generation:      int64(i + 1),
				ResourceVersion: c.nextRV(),
				Labels:          map[string]string{"app.paprika.io/name": depName},
				Annotations:     map[string]string{lastAppliedConfigAnnotation: strings.Repeat(`{"k":"v"},`, 40)},
				ManagedFields:   realisticManagedFields("paprika-controller"),
			},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: "app", Image: "ghcr.io/paprika/app:v2.1.0", Env: realisticEnvVars(16)}},
					},
				},
			},
			Status: appsv1.DeploymentStatus{Replicas: 3, ReadyReplicas: 3, AvailableReplicas: 3, UpdatedReplicas: 3},
		}
	}

	// Seed instances of all emulated CRDs.
	for _, spec := range e.crdSpecs {
		gKey := gvrCacheKey(spec.GVR)
		bucket := c.crds[gKey]
		if bucket == nil {
			bucket = make(map[string]*unstructured.Unstructured, crdInstancesPerType)
			c.crds[gKey] = bucket
		}
		for idx := range crdInstancesPerType {
			ns := c.namespaces[idx%len(c.namespaces)]
			name := fmt.Sprintf("%s-%02d", spec.Singular, idx)
			u := buildEmulatedCRDObject(spec, ns, name, 1, c.nextRV(), "Healthy", "Healthy", "Ready and reconciled")
			bucket[ns+"/"+name] = u
		}
	}
}

func (e *multiClusterK8sEmulator) EmitEvent(clusterName string, ev *corev1.Event) {
	c := e.cluster(clusterName)
	if c == nil || ev == nil {
		return
	}
	cp := ev.DeepCopy()
	cp.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Event"}
	cp.ResourceVersion = c.nextRV()
	c.mu.Lock()
	c.events[cp.Namespace+"/"+cp.Name] = cp
	c.mu.Unlock()
	c.broadcast("/v1/events", watch.Added, cp)
}

func (e *multiClusterK8sEmulator) EmitPodUpdate(clusterName string, pod *corev1.Pod) {
	c := e.cluster(clusterName)
	if c == nil || pod == nil {
		return
	}
	cp := pod.DeepCopy()
	cp.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}
	cp.ResourceVersion = c.nextRV()
	c.mu.Lock()
	_, existed := c.pods[cp.Namespace+"/"+cp.Name]
	c.pods[cp.Namespace+"/"+cp.Name] = cp
	c.mu.Unlock()
	evType := watch.Added
	if existed {
		evType = watch.Modified
	}
	c.broadcast("/v1/pods", evType, cp)
}

func (e *multiClusterK8sEmulator) UpsertCRD(clusterName string, gvr schema.GroupVersionResource, u *unstructured.Unstructured) {
	c := e.cluster(clusterName)
	if c == nil || u == nil {
		return
	}
	cp := u.DeepCopy()
	cp.SetResourceVersion(c.nextRV())
	gKey := gvrCacheKey(gvr)
	objKey := cp.GetNamespace() + "/" + cp.GetName()
	c.mu.Lock()
	bucket := c.crds[gKey]
	if bucket == nil {
		bucket = make(map[string]*unstructured.Unstructured)
		c.crds[gKey] = bucket
	}
	_, existed := bucket[objKey]
	bucket[objKey] = cp
	c.mu.Unlock()
	evType := watch.Added
	if existed {
		evType = watch.Modified
	}
	c.broadcast(gKey, evType, cp)
}

func (e *multiClusterK8sEmulator) TotalActiveWatches() int64 {
	return e.stats.ActiveWatches.Load()
}

func (e *multiClusterK8sEmulator) ActiveWatcherCountFor(clusterName string, gvr schema.GroupVersionResource) int {
	c := e.cluster(clusterName)
	if c == nil {
		return 0
	}
	return c.activeWatcherCount(gvrCacheKey(gvr))
}

func (e *multiClusterK8sEmulator) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// URL format: /clusters/<clusterName>/<k8s-api-path>
	trimmed := strings.TrimPrefix(r.URL.Path, "/clusters/")
	clusterName, apiPath, hasRest := strings.Cut(trimmed, "/")
	if !hasRest {
		http.NotFound(w, r)
		return
	}
	apiPath = "/" + apiPath
	c := e.cluster(clusterName)
	if c == nil {
		http.NotFound(w, r)
		return
	}

	switch {
	case apiPath == "/api":
		e.stats.DiscoveryRequests.Add(1)
		writeJSONBytes(w, []byte(`{"kind":"APIVersions","versions":["v1"]}`))
		return
	case apiPath == "/api/v1":
		e.stats.DiscoveryRequests.Add(1)
		writeJSONBytes(w, e.groupResJSON["v1"])
		return
	case apiPath == "/apis":
		e.stats.DiscoveryRequests.Add(1)
		writeJSONBytes(w, e.apiGroupsJSON)
		return
	case apiPath == "/apis/apiextensions.k8s.io/v1/customresourcedefinitions":
		e.stats.CRDListRequests.Add(1)
		writeJSONBytes(w, e.crdListCached)
		return
	case apiPath == "/openapi/v3":
		e.stats.DiscoveryRequests.Add(1)
		writeJSONBytes(w, []byte(`{"paths":{}}`))
		return
	}

	// GroupVersion discovery: /apis/<group>/<version>
	if strings.HasPrefix(apiPath, "/apis/") {
		parts := strings.Split(strings.TrimPrefix(apiPath, "/apis/"), "/")
		if len(parts) == 2 {
			gv := parts[0] + "/" + parts[1]
			if raw, ok := e.groupResJSON[gv]; ok {
				e.stats.DiscoveryRequests.Add(1)
				writeJSONBytes(w, raw)
				return
			}
		}
	}

	// Built-in core/apps list & watch routes
	switch apiPath {
	case "/api/v1/namespaces":
		e.serveNamespacesList(w, r, c)
		return
	case "/api/v1/pods":
		e.serveBuiltinResource(w, r, c, "/v1/pods")
		return
	case "/api/v1/events":
		e.serveBuiltinResource(w, r, c, "/v1/events")
		return
	case "/api/v1/nodes":
		e.serveBuiltinResource(w, r, c, "/v1/nodes")
		return
	case "/apis/apps/v1/deployments":
		e.serveBuiltinResource(w, r, c, "apps/v1/deployments")
		return
	}

	// CRD routes:
	//   /apis/<group>/<version>/<resource>                          (LIST / WATCH)
	//   /apis/<group>/<version>/<resource>/<name>                   (cluster-scoped GET)
	//   /apis/<group>/<version>/namespaces/<ns>/<resource>/<name>   (namespaced GET)
	if strings.HasPrefix(apiPath, "/apis/") {
		e.serveCRDRoute(w, r, c, strings.TrimPrefix(apiPath, "/apis/"))
		return
	}

	http.NotFound(w, r)
}

func (e *multiClusterK8sEmulator) serveNamespacesList(w http.ResponseWriter, r *http.Request, c *emulatedClusterStore) {
	e.stats.ListRequests.Add(1)
	items := make([]corev1.Namespace, 0, len(c.namespaces))
	for _, ns := range c.namespaces {
		items = append(items, corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
	}
	list := &corev1.NamespaceList{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "NamespaceList"},
		ListMeta: metav1.ListMeta{ResourceVersion: c.currentRV()},
		Items:    items,
	}
	e.writeTypedObject(w, r, list, &e.stats.ProtoListBytes)
}

func (e *multiClusterK8sEmulator) serveBuiltinResource(w http.ResponseWriter, r *http.Request, c *emulatedClusterStore, gvrKey string) {
	if isWatchRequest(r) {
		e.serveWatchStream(w, r, c, gvrKey, false)
		return
	}
	e.stats.ListRequests.Add(1)
	c.mu.RLock()
	rv := c.currentRV()
	var listObj runtime.Object
	switch gvrKey {
	case "/v1/pods":
		items := make([]corev1.Pod, 0, len(c.pods))
		for _, p := range c.pods {
			items = append(items, *p)
		}
		listObj = &corev1.PodList{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"},
			ListMeta: metav1.ListMeta{ResourceVersion: rv},
			Items:    items,
		}
	case "/v1/events":
		items := make([]corev1.Event, 0, len(c.events))
		for _, ev := range c.events {
			items = append(items, *ev)
		}
		listObj = &corev1.EventList{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "EventList"},
			ListMeta: metav1.ListMeta{ResourceVersion: rv},
			Items:    items,
		}
	case "/v1/nodes":
		items := make([]corev1.Node, 0, len(c.nodes))
		for _, n := range c.nodes {
			items = append(items, *n)
		}
		listObj = &corev1.NodeList{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "NodeList"},
			ListMeta: metav1.ListMeta{ResourceVersion: rv},
			Items:    items,
		}
	case "apps/v1/deployments":
		items := make([]appsv1.Deployment, 0, len(c.deployments))
		for _, d := range c.deployments {
			items = append(items, *d)
		}
		listObj = &appsv1.DeploymentList{
			TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DeploymentList"},
			ListMeta: metav1.ListMeta{ResourceVersion: rv},
			Items:    items,
		}
	}
	c.mu.RUnlock()
	e.writeTypedObject(w, r, listObj, &e.stats.ProtoListBytes)
}

func (e *multiClusterK8sEmulator) serveCRDRoute(w http.ResponseWriter, r *http.Request, c *emulatedClusterStore, restPath string) {
	parts := strings.Split(restPath, "/")
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}
	group, version := parts[0], parts[1]

	// Namespaced GET: <group>/<version>/namespaces/<ns>/<resource>/<name>
	if len(parts) == 6 && parts[2] == "namespaces" {
		ns, resource, name := parts[3], parts[4], parts[5]
		e.serveCRDGet(w, c, schema.GroupVersionResource{Group: group, Version: version, Resource: resource}, ns, name)
		return
	}
	// Cluster-scoped GET: <group>/<version>/<resource>/<name>
	if len(parts) == 4 {
		resource, name := parts[2], parts[3]
		e.serveCRDGet(w, c, schema.GroupVersionResource{Group: group, Version: version, Resource: resource}, "", name)
		return
	}
	// List or Watch: <group>/<version>/<resource>
	if len(parts) == 3 {
		gvr := schema.GroupVersionResource{Group: group, Version: version, Resource: parts[2]}
		gKey := gvrCacheKey(gvr)
		metaOnly := strings.Contains(r.Header.Get("Accept"), "PartialObjectMetadata")
		if isWatchRequest(r) {
			e.serveWatchStream(w, r, c, gKey, metaOnly)
			return
		}
		e.serveCRDList(w, r, c, gKey, metaOnly)
		return
	}
	http.NotFound(w, r)
}

func (e *multiClusterK8sEmulator) serveCRDList(w http.ResponseWriter, r *http.Request, c *emulatedClusterStore, gvrKey string, metaOnly bool) {
	e.stats.ListRequests.Add(1)
	c.mu.RLock()
	rv := c.currentRV()
	bucket := c.crds[gvrKey]
	if metaOnly {
		items := make([]metav1.PartialObjectMetadata, 0, len(bucket))
		for _, u := range bucket {
			items = append(items, *unstructuredToPartialMeta(u))
		}
		c.mu.RUnlock()
		list := &metav1.PartialObjectMetadataList{
			TypeMeta: metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadataList"},
			ListMeta: metav1.ListMeta{ResourceVersion: rv},
			Items:    items,
		}
		if acceptsProtobuf(r) {
			var buf bytes.Buffer
			if err := e.metaProtoSer.Encode(list, &buf); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			e.stats.MetaListBytes.Add(int64(buf.Len()))
			w.Header().Set("Content-Type", "application/vnd.kubernetes.protobuf;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1")
			_, _ = w.Write(buf.Bytes())
			return
		}
		raw, _ := json.Marshal(list)
		e.stats.MetaListBytes.Add(int64(len(raw)))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
		return
	}

	items := make([]unstructured.Unstructured, 0, len(bucket))
	for _, u := range bucket {
		items = append(items, *u)
	}
	c.mu.RUnlock()
	list := &unstructured.UnstructuredList{Items: items}
	list.SetResourceVersion(rv)
	raw, _ := json.Marshal(list)
	e.stats.DynamicJSONBytes.Add(int64(len(raw)))
	writeJSONBytes(w, raw)
}

func (e *multiClusterK8sEmulator) serveCRDGet(w http.ResponseWriter, c *emulatedClusterStore, gvr schema.GroupVersionResource, ns, name string) {
	e.stats.DynamicGetRequests.Add(1)
	if e.dynamicGetDelay > 0 {
		time.Sleep(e.dynamicGetDelay)
	}
	gKey := gvrCacheKey(gvr)
	c.mu.RLock()
	var found *unstructured.Unstructured
	if bucket := c.crds[gKey]; bucket != nil {
		found = bucket[ns+"/"+name]
	}
	c.mu.RUnlock()
	if found == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
		return
	}
	raw, _ := json.Marshal(found.Object)
	e.stats.DynamicJSONBytes.Add(int64(len(raw)))
	writeJSONBytes(w, raw)
}

func (e *multiClusterK8sEmulator) serveWatchStream(w http.ResponseWriter, r *http.Request, c *emulatedClusterStore, gvrKey string, metaOnly bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	useProto := acceptsProtobuf(r)
	if useProto {
		w.Header().Set("Content-Type", "application/vnd.kubernetes.protobuf;stream=watch")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sub := c.addWatcher(gvrKey, metaOnly)
	e.stats.WatchConnections.Add(1)
	e.stats.ActiveWatches.Add(1)
	defer func() {
		c.removeWatcher(sub)
		e.stats.ActiveWatches.Add(-1)
	}()

	innerSer := e.protoSer
	rawSer := e.protoRaw
	byteCounter := &e.stats.ProtoWatchBytes
	if metaOnly {
		innerSer = e.metaProtoSer
		rawSer = e.metaProtoRaw
		byteCounter = &e.stats.MetaWatchBytes
	}

	var frameBuf bytes.Buffer
	var innerBuf bytes.Buffer
	ctx := r.Context()

	sendFrame := func(ev watch.Event) bool {
		var n int
		var okWrite bool
		if useProto {
			n, okWrite = writeProtoWatchEvent(w, &frameBuf, &innerBuf, innerSer, rawSer, ev)
		} else {
			n, okWrite = writeJSONWatchEvent(w, ev)
		}
		if !okWrite {
			return false
		}
		if n > 0 {
			byteCounter.Add(int64(n))
			e.stats.WatchEventsSent.Add(1)
			flusher.Flush()
		}
		return true
	}

	// Kubernetes 1.37+ WatchList protocol (`sendInitialEvents=true`):
	// stream current objects as Added events followed by an initial-events-end Bookmark.
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		initialItems, rv := c.snapshotWatchItems(gvrKey, metaOnly)
		for _, item := range initialItems {
			if !sendFrame(watch.Event{Type: watch.Added, Object: item}) {
				return
			}
		}
		bookmark := buildInitialEventsBookmark(gvrKey, rv, metaOnly)
		if !sendFrame(watch.Event{Type: watch.Bookmark, Object: bookmark}) {
			return
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-e.closed:
			return
		case ev := <-sub.ch:
			if !sendFrame(ev) {
				return
			}
		}
	}
}

func writeProtoWatchEvent(
	w http.ResponseWriter,
	frameBuf, innerBuf *bytes.Buffer,
	innerSer *protobuf.Serializer,
	rawSer *protobuf.RawSerializer,
	ev watch.Event,
) (int, bool) {
	innerBuf.Reset()
	if err := innerSer.Encode(ev.Object, innerBuf); err != nil {
		return 0, true
	}
	we := &metav1.WatchEvent{
		Type:   string(ev.Type),
		Object: runtime.RawExtension{Raw: append([]byte(nil), innerBuf.Bytes()...)},
	}
	frameBuf.Reset()
	enc := streaming.NewEncoder(protobuf.LengthDelimitedFramer.NewFrameWriter(frameBuf), rawSer)
	if err := enc.Encode(we); err != nil {
		return 0, true
	}
	n, err := w.Write(frameBuf.Bytes())
	return n, err == nil
}

func writeJSONWatchEvent(w http.ResponseWriter, ev watch.Event) (int, bool) {
	rawObj, err := json.Marshal(ev.Object)
	if err != nil {
		return 0, true
	}
	we := metav1.WatchEvent{
		Type:   string(ev.Type),
		Object: runtime.RawExtension{Raw: rawObj},
	}
	line, err := json.Marshal(we)
	if err != nil {
		return 0, true
	}
	n, err := w.Write(append(line, '\n'))
	return n, err == nil
}

func (c *emulatedClusterStore) snapshotWatchItems(gvrKey string, metaOnly bool) ([]runtime.Object, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	rv := c.currentRV()
	switch gvrKey {
	case "/v1/pods":
		out := make([]runtime.Object, 0, len(c.pods))
		for _, p := range c.pods {
			out = append(out, p.DeepCopy())
		}
		return out, rv
	case "/v1/events":
		out := make([]runtime.Object, 0, len(c.events))
		for _, ev := range c.events {
			out = append(out, ev.DeepCopy())
		}
		return out, rv
	case "/v1/nodes":
		out := make([]runtime.Object, 0, len(c.nodes))
		for _, n := range c.nodes {
			out = append(out, n.DeepCopy())
		}
		return out, rv
	case "apps/v1/deployments":
		out := make([]runtime.Object, 0, len(c.deployments))
		for _, d := range c.deployments {
			out = append(out, d.DeepCopy())
		}
		return out, rv
	default:
		bucket := c.crds[gvrKey]
		out := make([]runtime.Object, 0, len(bucket))
		for _, u := range bucket {
			if metaOnly {
				out = append(out, unstructuredToPartialMeta(u))
			} else {
				out = append(out, u.DeepCopy())
			}
		}
		return out, rv
	}
}

func buildInitialEventsBookmark(gvrKey, rv string, metaOnly bool) runtime.Object {
	meta := metav1.ObjectMeta{
		ResourceVersion: rv,
		Annotations: map[string]string{
			metav1.InitialEventsAnnotationKey: "true",
		},
	}
	if metaOnly {
		return &metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
			ObjectMeta: meta,
		}
	}
	switch gvrKey {
	case "/v1/pods":
		return &corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: meta}
	case "/v1/events":
		return &corev1.Event{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Event"}, ObjectMeta: meta}
	case "/v1/nodes":
		return &corev1.Node{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Node"}, ObjectMeta: meta}
	case "apps/v1/deployments":
		return &appsv1.Deployment{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}, ObjectMeta: meta}
	default:
		return &metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
			ObjectMeta: meta,
		}
	}
}

func (e *multiClusterK8sEmulator) writeTypedObject(w http.ResponseWriter, r *http.Request, obj runtime.Object, counter *atomic.Int64) {
	if acceptsProtobuf(r) {
		var buf bytes.Buffer
		if err := e.protoSer.Encode(obj, &buf); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		counter.Add(int64(buf.Len()))
		w.Header().Set("Content-Type", "application/vnd.kubernetes.protobuf")
		_, _ = w.Write(buf.Bytes())
		return
	}
	raw, _ := json.Marshal(obj)
	counter.Add(int64(len(raw)))
	writeJSONBytes(w, raw)
}

func (e *multiClusterK8sEmulator) prebuildDiscoveryPayloads() {
	// Core v1 APIResourceList
	coreList := &metav1.APIResourceList{
		TypeMeta:     metav1.TypeMeta{APIVersion: "v1", Kind: "APIResourceList"},
		GroupVersion: "v1",
		APIResources: []metav1.APIResource{
			{Name: "pods", SingularName: "pod", Namespaced: true, Kind: "Pod", Verbs: metav1.Verbs{"get", "list", "watch"}},
			{Name: "events", SingularName: "event", Namespaced: true, Kind: "Event", Verbs: metav1.Verbs{"get", "list", "watch"}},
			{Name: "nodes", SingularName: "node", Namespaced: false, Kind: "Node", Verbs: metav1.Verbs{"get", "list", "watch"}},
			{Name: "namespaces", SingularName: "namespace", Namespaced: false, Kind: "Namespace", Verbs: metav1.Verbs{"get", "list", "watch"}},
		},
	}
	e.groupResJSON["v1"], _ = json.Marshal(coreList)

	// apps/v1 APIResourceList
	appsList := &metav1.APIResourceList{
		TypeMeta:     metav1.TypeMeta{APIVersion: "v1", Kind: "APIResourceList"},
		GroupVersion: "apps/v1",
		APIResources: []metav1.APIResource{
			{Name: "deployments", SingularName: "deployment", Namespaced: true, Kind: "Deployment", Verbs: metav1.Verbs{"get", "list", "watch"}},
		},
	}
	e.groupResJSON["apps/v1"], _ = json.Marshal(appsList)

	// Group CRDs by API group/version
	groups := make(map[string]map[string][]metav1.APIResource)
	groups["apps"] = map[string][]metav1.APIResource{"v1": appsList.APIResources}

	crdItems := make([]apiextensionsv1.CustomResourceDefinition, 0, len(e.crdSpecs))
	for _, spec := range e.crdSpecs {
		if groups[spec.GVR.Group] == nil {
			groups[spec.GVR.Group] = make(map[string][]metav1.APIResource)
		}
		groups[spec.GVR.Group][spec.GVR.Version] = append(groups[spec.GVR.Group][spec.GVR.Version], metav1.APIResource{
			Name:         spec.GVR.Resource,
			SingularName: spec.Singular,
			Namespaced:   spec.Namespaced,
			Kind:         spec.Kind,
			Verbs:        metav1.Verbs{"get", "list", "watch"},
		})

		scope := apiextensionsv1.NamespaceScoped
		if !spec.Namespaced {
			scope = apiextensionsv1.ClusterScoped
		}
		crdItems = append(crdItems, apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: spec.GVR.Resource + "." + spec.GVR.Group},
			Spec: apiextensionsv1.CustomResourceDefinitionSpec{
				Group: spec.GVR.Group,
				Scope: scope,
				Names: apiextensionsv1.CustomResourceDefinitionNames{
					Plural:   spec.GVR.Resource,
					Singular: spec.Singular,
					Kind:     spec.Kind,
				},
				Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
					Name:    spec.GVR.Version,
					Served:  true,
					Storage: true,
					Schema: &apiextensionsv1.CustomResourceValidation{
						OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
							Type: "object",
							Properties: map[string]apiextensionsv1.JSONSchemaProps{
								"spec":   {Type: "object", Properties: spec.SpecProps},
								"status": {Type: "object", Properties: spec.StatusProps},
							},
						},
					},
				}},
			},
		})
	}

	groupNames := make([]string, 0, len(groups))
	for g := range groups {
		groupNames = append(groupNames, g)
	}
	sort.Strings(groupNames)

	apiGroupList := &metav1.APIGroupList{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "APIGroupList"},
	}
	for _, g := range groupNames {
		vers := make([]string, 0, len(groups[g]))
		for v := range groups[g] {
			vers = append(vers, v)
		}
		sort.Strings(vers)
		gvItems := make([]metav1.GroupVersionForDiscovery, 0, len(vers))
		for _, v := range vers {
			gv := g + "/" + v
			gvItems = append(gvItems, metav1.GroupVersionForDiscovery{GroupVersion: gv, Version: v})
			resList := &metav1.APIResourceList{
				TypeMeta:     metav1.TypeMeta{APIVersion: "v1", Kind: "APIResourceList"},
				GroupVersion: gv,
				APIResources: groups[g][v],
			}
			e.groupResJSON[gv], _ = json.Marshal(resList)
		}
		apiGroupList.Groups = append(apiGroupList.Groups, metav1.APIGroup{
			Name:             g,
			Versions:         gvItems,
			PreferredVersion: gvItems[0],
		})
	}
	e.apiGroupsJSON, _ = json.Marshal(apiGroupList)
	e.crdListCached, _ = json.Marshal(&apiextensionsv1.CustomResourceDefinitionList{
		TypeMeta: metav1.TypeMeta{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinitionList"},
		Items:    crdItems,
	})
}

func isWatchRequest(r *http.Request) bool {
	v := r.URL.Query().Get("watch")
	return v == "true" || v == "1"
}

func acceptsProtobuf(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/vnd.kubernetes.protobuf")
}

func writeJSONBytes(w http.ResponseWriter, raw []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func unstructuredToPartialMeta(u *unstructured.Unstructured) *metav1.PartialObjectMetadata {
	return &metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "meta.k8s.io/v1",
			Kind:       "PartialObjectMetadata",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:            u.GetName(),
			Namespace:       u.GetNamespace(),
			ResourceVersion: u.GetResourceVersion(),
			Generation:      u.GetGeneration(),
			Labels:          u.GetLabels(),
			Annotations:     u.GetAnnotations(),
		},
	}
}

func buildEmulatedCRDObject(spec emulatedCRDSpec, ns, name string, gen int64, rv, phase, health, msg string) *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": spec.GVR.Group + "/" + spec.GVR.Version,
			"kind":       spec.Kind,
			"metadata": map[string]any{
				"name":            name,
				"namespace":       ns,
				"generation":      gen,
				"resourceVersion": rv,
				"labels": map[string]any{
					"app.paprika.io/name": name,
					"crd.paprika.io/kind": strings.ToLower(spec.Kind),
				},
				"annotations": map[string]any{
					lastAppliedConfigAnnotation: strings.Repeat(`{"bloat":"payload"},`, 20),
				},
			},
			"spec": map[string]any{
				"replicas": int64(3),
				"revision": fmt.Sprintf("v2.%d.0", gen),
			},
			"status": map[string]any{
				"phase":           phase,
				"health":          health,
				"currentRevision": fmt.Sprintf("v2.%d.0", gen),
				"message":         msg,
				"conditions": []any{
					map[string]any{
						"type":    "Ready",
						"status":  condBoolStatus(phase),
						"reason":  phase,
						"message": msg,
					},
				},
			},
		},
	}
}

func condBoolStatus(phase string) string {
	low := strings.ToLower(phase)
	if strings.Contains(low, "fail") || strings.Contains(low, "degrad") || strings.Contains(low, "error") || strings.Contains(low, "abort") {
		return "False"
	}
	return "True"
}

func buildRealisticPod(ns, name, app, nodeName, rv string, ready bool, restarts int32, waiting, terminated string) *corev1.Pod {
	readyStatus := corev1.ConditionFalse
	if ready {
		readyStatus = corev1.ConditionTrue
	}
	cs := corev1.ContainerStatus{
		Name:         "app",
		Image:        "ghcr.io/paprika/app:v2.1.0",
		Ready:        ready,
		RestartCount: restarts,
	}
	if waiting != "" {
		cs.State.Waiting = &corev1.ContainerStateWaiting{Reason: waiting}
	}
	if terminated != "" {
		cs.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{Reason: terminated, ExitCode: 137}
	}
	return &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       ns,
			ResourceVersion: rv,
			Labels:          map[string]string{"app.paprika.io/name": app},
			Annotations:     map[string]string{lastAppliedConfigAnnotation: strings.Repeat(`{"env":"bloat"},`, 32)},
			ManagedFields:   realisticManagedFields("kube-controller-manager"),
		},
		Spec: corev1.PodSpec{
			NodeName: nodeName,
			Containers: []corev1.Container{{
				Name:  "app",
				Image: "ghcr.io/paprika/app:v2.1.0",
				Env:   realisticEnvVars(20),
			}},
		},
		Status: corev1.PodStatus{
			Phase:             corev1.PodRunning,
			Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: readyStatus}},
			ContainerStatuses: []corev1.ContainerStatus{cs},
		},
	}
}

func realisticEnvVars(n int) []corev1.EnvVar {
	out := make([]corev1.EnvVar, n)
	for i := range n {
		out[i] = corev1.EnvVar{
			Name:  fmt.Sprintf("PAPRIKA_CONFIG_VAR_%02d", i),
			Value: fmt.Sprintf("value-payload-%02d-abcdef0123456789", i),
		}
	}
	return out
}

func realisticManagedFields(manager string) []metav1.ManagedFieldsEntry {
	return []metav1.ManagedFieldsEntry{{
		Manager:   manager,
		Operation: metav1.ManagedFieldsOperationApply,
		FieldsV1:  &metav1.FieldsV1{Raw: []byte(`{"f:metadata":{"f:labels":{}},"f:spec":{"f:containers":{}},"f:status":{"f:conditions":{}}}`)},
	}}
}
