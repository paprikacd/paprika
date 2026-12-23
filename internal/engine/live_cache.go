package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/tools/cache"
)

// LiveResourceCache caches live cluster resources per GVR using shared informers.
type LiveResourceCache struct {
	mu        sync.RWMutex
	factories map[string]informers.GenericInformer
	stopChans map[string]chan struct{}
	// unsynced records GVRs whose informer could not sync, so that a second
	// caller does not pay the sync timeout again to reach the same conclusion.
	// The usual cause is RBAC: the factory watches every namespace, so a
	// controller granted a resource only in the namespaces it deploys to can
	// never establish this watch.
	unsynced      map[string]struct{}
	dynClient     dynamic.Interface
	resyncPeriod  time.Duration
	labelSelector string
	cacheReqs     labels.Requirements
	cacheSelOK    bool
	// syncTimeout bounds the wait for a new informer's initial sync. It is a
	// field rather than a constant only so tests can reach the failure path
	// without waiting the full production timeout.
	syncTimeout time.Duration
}

// NewLiveResourceCache creates a cache for live resources.
func NewLiveResourceCache(dynClient dynamic.Interface) *LiveResourceCache {
	return NewLiveResourceCacheWithLabelSelector(dynClient, "")
}

// NewLiveResourceCacheWithLabelSelector creates a cache whose informers apply a
// server-side label selector (for example "app.paprika.io/managed-by=paprika")
// so unrelated cluster objects are never downloaded or retained in memory.
func NewLiveResourceCacheWithLabelSelector(dynClient dynamic.Interface, labelSelector string) *LiveResourceCache {
	var cacheReqs labels.Requirements
	var cacheSelOK bool
	if labelSelector != "" {
		if parsed, err := labels.Parse(labelSelector); err == nil {
			cacheReqs, cacheSelOK = parsed.Requirements()
		}
	}
	return &LiveResourceCache{
		factories:     make(map[string]informers.GenericInformer),
		stopChans:     make(map[string]chan struct{}),
		unsynced:      make(map[string]struct{}),
		dynClient:     dynClient,
		resyncPeriod:  10 * time.Minute,
		labelSelector: labelSelector,
		cacheReqs:     cacheReqs,
		cacheSelOK:    cacheSelOK,
		syncTimeout:   30 * time.Second,
	}
}

// Get returns live resources matching the selector for the given GVR and namespace.
//
// It returns an error rather than an empty result when the informer has not
// synced. The distinction is the whole point: an empty result means the cluster
// holds none of these, and callers act on that by creating them or reporting
// them missing. A cache that answers "none" when it simply does not know turns
// every resource of that kind into a phantom deletion.
func (c *LiveResourceCache) Get(ctx context.Context, gvr schema.GroupVersionResource, namespace string, selector labels.Selector) ([]unstructured.Unstructured, error) {
	if !c.coversSelector(selector) {
		return nil, fmt.Errorf("selector %q is broader than live cache scope %q", selector, c.labelSelector)
	}
	informer, err := c.getInformer(ctx, gvr)
	if err != nil {
		return nil, err
	}
	lister := informer.Lister()

	var objs []runtime.Object
	if namespace == "" {
		objs, err = lister.List(selector)
	} else {
		objs, err = lister.ByNamespace(namespace).List(selector)
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", gvr, err)
	}

	result := make([]unstructured.Unstructured, 0, len(objs))
	for _, obj := range objs {
		u, ok := obj.(*unstructured.Unstructured)
		if !ok {
			continue
		}
		result = append(result, *u)
	}
	return result, nil
}

func (c *LiveResourceCache) getInformer(ctx context.Context, gvr schema.GroupVersionResource) (informers.GenericInformer, error) {
	key := gvr.String()

	c.mu.RLock()
	inf, ok := c.factories[key]
	_, failed := c.unsynced[key]
	c.mu.RUnlock()
	if failed {
		return nil, fmt.Errorf("informer for %s has not synced", gvr)
	}
	if ok {
		return inf, nil
	}

	c.mu.Lock()
	if _, failed := c.unsynced[key]; failed {
		c.mu.Unlock()
		return nil, fmt.Errorf("informer for %s has not synced", gvr)
	}
	inf, ok = c.factories[key]
	if ok {
		c.mu.Unlock()
		return inf, nil
	}
	c.mu.Unlock()

	// A cluster-wide watch that RBAC denies never syncs. Client-go then
	// retries the list for the whole sync timeout and logs each failure. Ask
	// the API server first, so a controller limited to some namespaces skips
	// the informer at once and callers fall back to namespaced reads.
	if c.clusterWatchDenied(ctx, gvr) {
		c.mu.Lock()
		c.unsynced[key] = struct{}{}
		c.mu.Unlock()
		return nil, fmt.Errorf("informer for %s is not allowed at cluster scope", gvr)
	}

	c.mu.Lock()
	if _, failed := c.unsynced[key]; failed {
		c.mu.Unlock()
		return nil, fmt.Errorf("informer for %s has not synced", gvr)
	}
	if inf, ok = c.factories[key]; ok {
		c.mu.Unlock()
		return inf, nil
	}

	inf, err := c.newGVRInformer(gvr)
	if err != nil {
		c.mu.Unlock()
		return nil, err
	}
	stopCh := make(chan struct{})
	c.factories[key] = inf
	c.stopChans[key] = stopCh
	c.mu.Unlock()

	go inf.Informer().Run(stopCh)
	syncCtx, cancel := context.WithTimeout(ctx, c.syncTimeout)
	defer cancel()
	if !cache.WaitForCacheSync(syncCtx.Done(), inf.Informer().HasSynced) {
		// Tear it down rather than keep a store that will answer "none" to
		// every question. Recorded as unsynced so the next caller fails fast
		// instead of waiting out the timeout again, and falls back to the API.
		c.mu.Lock()
		close(stopCh)
		delete(c.factories, key)
		delete(c.stopChans, key)
		c.unsynced[key] = struct{}{}
		c.mu.Unlock()
		return nil, fmt.Errorf("informer for %s did not sync", gvr)
	}
	return inf, nil
}

func (c *LiveResourceCache) newGVRInformer(gvr schema.GroupVersionResource) (informers.GenericInformer, error) {
	var tweak dynamicinformer.TweakListOptionsFunc
	if c.labelSelector != "" {
		sel := c.labelSelector
		tweak = func(opts *metav1.ListOptions) {
			opts.LabelSelector = sel
		}
	}
	factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(c.dynClient, c.resyncPeriod, metav1.NamespaceAll, tweak)
	inf := factory.ForResource(gvr)
	if err := inf.Informer().SetTransform(stripLiveCacheObject); err != nil {
		return nil, fmt.Errorf("set live cache transform for %s: %w", gvr, err)
	}
	return inf, nil
}

var selfSubjectAccessReviewGVR = schema.GroupVersionResource{Group: "authorization.k8s.io", Version: "v1", Resource: "selfsubjectaccessreviews"}

// clusterWatchDenied reports whether the API server explicitly denies this
// identity list or watch of gvr in every namespace. It returns false when the
// review fails or its answer has no status, so the informer path stays the
// default and decides as before.
func (c *LiveResourceCache) clusterWatchDenied(ctx context.Context, gvr schema.GroupVersionResource) bool {
	for _, verb := range []string{"list", "watch"} {
		review := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "authorization.k8s.io/v1",
			"kind":       "SelfSubjectAccessReview",
			"spec": map[string]interface{}{
				"resourceAttributes": map[string]interface{}{
					"group":    gvr.Group,
					"version":  gvr.Version,
					"resource": gvr.Resource,
					"verb":     verb,
				},
			},
		}}
		answer, err := c.dynClient.Resource(selfSubjectAccessReviewGVR).Create(ctx, review, metav1.CreateOptions{})
		if err != nil || answer == nil {
			return false
		}
		allowed, found, err := unstructured.NestedBool(answer.Object, "status", "allowed")
		if err != nil || !found {
			return false
		}
		if !allowed {
			return true
		}
	}
	return false
}

// Stop halts all informers.
func (c *LiveResourceCache) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ch := range c.stopChans {
		close(ch)
	}
	c.stopChans = make(map[string]chan struct{})
	c.factories = make(map[string]informers.GenericInformer)
}

// coversSelector reports whether every object matching selector is guaranteed
// to be present in this cache's server-side labelSelector scope.
func (c *LiveResourceCache) coversSelector(selector labels.Selector) bool {
	if c.labelSelector == "" {
		return true
	}
	if selector == nil || selector.Empty() {
		return false
	}
	cacheReqs := c.cacheReqs
	cacheOK := c.cacheSelOK
	if !cacheOK {
		cacheSel, err := labels.Parse(c.labelSelector)
		if err != nil {
			return false
		}
		cacheReqs, cacheOK = cacheSel.Requirements()
	}
	queryReqs, queryOK := selector.Requirements()
	if !cacheOK || !queryOK {
		return false
	}
	for _, want := range cacheReqs {
		if !hasRequirement(queryReqs, want) {
			return false
		}
	}
	return true
}

func hasRequirement(reqs labels.Requirements, want labels.Requirement) bool {
	for _, have := range reqs {
		if have.Key() == want.Key() && have.Operator() == want.Operator() && have.Values().Equal(want.Values()) {
			return true
		}
	}
	return false
}

// stripLiveCacheObject drops high-churn, high-memory metadata fields
// (managedFields and kubectl last-applied-configuration) before objects enter
// the informer store. ScalableDiffEngine never compares either field.
func stripLiveCacheObject(obj any) (any, error) {
	u, ok := obj.(*unstructured.Unstructured)
	if !ok || u == nil {
		return obj, nil
	}
	if meta, ok := u.Object["metadata"].(map[string]interface{}); ok {
		delete(meta, "managedFields")
		if anns, ok := meta["annotations"].(map[string]interface{}); ok {
			delete(anns, "kubectl.kubernetes.io/last-applied-configuration")
		}
	}
	return u, nil
}
