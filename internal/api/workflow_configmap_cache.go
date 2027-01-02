package apiserver

import (
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

const defaultWorkflowConfigMapCacheEntries = 1024

type workflowConfigMapCacheKey struct {
	kind            string
	namespace       string
	name            string
	uid             types.UID
	resourceVersion string
}

// workflowConfigMapCache memoizes JSON-decoded read-only ConfigMap records by
// their immutable Kubernetes (UID, ResourceVersion) tuple. Updates bump
// ResourceVersion automatically, so cached entries never go stale.
type workflowConfigMapCache struct {
	mu         sync.RWMutex
	maxEntries int
	entries    map[workflowConfigMapCacheKey]any
	order      []workflowConfigMapCacheKey
	nextEvict  int
}

func newWorkflowConfigMapCache(maxEntries int) *workflowConfigMapCache {
	return &workflowConfigMapCache{
		maxEntries: maxEntries,
		entries:    make(map[workflowConfigMapCacheKey]any),
		order:      make([]workflowConfigMapCacheKey, 0, maxEntries),
	}
}

func (s *PaprikaServer) ensureWorkflowConfigCache() *workflowConfigMapCache {
	if s == nil {
		return nil
	}
	s.workflowConfigCacheOnce.Do(func() {
		s.workflowConfigCache = newWorkflowConfigMapCache(defaultWorkflowConfigMapCacheEntries)
	})
	return s.workflowConfigCache
}

func workflowConfigCacheKeyFor(kind string, cm *corev1.ConfigMap) (workflowConfigMapCacheKey, bool) {
	if cm == nil || cm.ResourceVersion == "" {
		return workflowConfigMapCacheKey{}, false
	}
	return workflowConfigMapCacheKey{
		kind:            kind,
		namespace:       cm.Namespace,
		name:            cm.Name,
		uid:             cm.UID,
		resourceVersion: cm.ResourceVersion,
	}, true
}

func (c *workflowConfigMapCache) get(key *workflowConfigMapCacheKey) (any, bool) {
	if c == nil || key == nil {
		return nil, false
	}
	c.mu.RLock()
	val, ok := c.entries[*key]
	c.mu.RUnlock()
	return val, ok
}

func (c *workflowConfigMapCache) put(key *workflowConfigMapCacheKey, val any) {
	if c == nil || key == nil || c.maxEntries <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	k := *key
	if _, exists := c.entries[k]; exists {
		return
	}
	if len(c.order) < c.maxEntries {
		c.order = append(c.order, k)
		c.entries[k] = val
		return
	}
	evicted := c.order[c.nextEvict]
	delete(c.entries, evicted)
	c.order[c.nextEvict] = k
	c.nextEvict = (c.nextEvict + 1) % c.maxEntries
	c.entries[k] = val
}
