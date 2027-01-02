package apiserver

import (
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestWorkflowConfigMapCacheHitsInvalidatesOnResourceVersionAndBoundsSize(t *testing.T) {
	t.Parallel()

	cache := newWorkflowConfigMapCache(3)
	var decodeCalls atomic.Int32
	decoder := func(cm *corev1.ConfigMap) (string, bool) {
		decodeCalls.Add(1)
		return cm.Data["v"], true
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "prod",
			Name:            "case-1",
			UID:             "uid-1",
			ResourceVersion: "10",
		},
		Data: map[string]string{"v": "rev10"},
	}

	v1, ok := decodeCachedWorkflowConfigMap(cache, "incident", cm, decoder)
	require.True(t, ok)
	require.Equal(t, "rev10", v1)
	require.Equal(t, int32(1), decodeCalls.Load())

	// Same UID + ResourceVersion hits cache without calling decoder.
	v2, ok := decodeCachedWorkflowConfigMap(cache, "incident", cm, decoder)
	require.True(t, ok)
	require.Equal(t, "rev10", v2)
	require.Equal(t, int32(1), decodeCalls.Load())

	// Bumped ResourceVersion invalidates and decodes new payload.
	cm.ResourceVersion = "11"
	cm.Data["v"] = "rev11"
	v3, ok := decodeCachedWorkflowConfigMap(cache, "incident", cm, decoder)
	require.True(t, ok)
	require.Equal(t, "rev11", v3)
	require.Equal(t, int32(2), decodeCalls.Load())

	// Empty ResourceVersion bypasses cache cleanly.
	unversioned := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "case-unversioned"},
		Data:       map[string]string{"v": "a"},
	}
	u1, ok := decodeCachedWorkflowConfigMap(cache, "incident", unversioned, decoder)
	require.True(t, ok)
	require.Equal(t, "a", u1)
	unversioned.Data["v"] = "b"
	u2, ok := decodeCachedWorkflowConfigMap(cache, "incident", unversioned, decoder)
	require.True(t, ok)
	require.Equal(t, "b", u2)
	require.Equal(t, int32(4), decodeCalls.Load())

	// Bounded FIFO eviction caps entries at maxEntries (3).
	for i := range 10 {
		item := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:       "prod",
				Name:            fmt.Sprintf("item-%d", i),
				UID:             "uid-evict",
				ResourceVersion: strconv.Itoa(i + 1),
			},
			Data: map[string]string{"v": fmt.Sprintf("v-%d", i)},
		}
		_, ok := decodeCachedWorkflowConfigMap(cache, "incident", item, decoder)
		require.True(t, ok)
	}
	cache.mu.RLock()
	require.Len(t, cache.entries, 3)
	cache.mu.RUnlock()
}
