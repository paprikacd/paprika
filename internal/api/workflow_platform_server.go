package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"connectrpc.com/connect"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/paprika/workflows/v1/workflowsv1connect"
)

// WorkflowPlatformServer exposes WorkflowPlatformService backed by PaprikaServer's
// shared Kubernetes client, clock, RBAC authorizer, and #246 execution journal.
type WorkflowPlatformServer struct {
	*PaprikaServer
}

// NewWorkflowPlatformServer wraps a PaprikaServer to serve WorkflowPlatformService.
func NewWorkflowPlatformServer(s *PaprikaServer) *WorkflowPlatformServer {
	return &WorkflowPlatformServer{PaprikaServer: s}
}

// WorkflowPlatformMuxRegistrar returns a ServeMux registrar mounting
// /paprika.workflows.v1.WorkflowPlatformService/ with the same Connect interceptors.
func WorkflowPlatformMuxRegistrar(s *PaprikaServer, opts ...connect.HandlerOption) func(*http.ServeMux) {
	path, handler := workflowsv1connect.NewWorkflowPlatformServiceHandler(NewWorkflowPlatformServer(s), opts...)
	return func(mux *http.ServeMux) {
		mux.Handle(path, handler)
	}
}

func loadTypedWorkflowConfigMap[T any](
	ctx context.Context,
	k8sClient client.Client,
	ns, cmName, kindLabel, id string,
	decode func(*corev1.ConfigMap) (T, bool),
) (T, *corev1.ConfigMap, error) {
	var zero T
	if k8sClient == nil {
		return zero, nil, connect.NewError(connect.CodeUnavailable, errors.New("kubernetes client not configured"))
	}
	var cm corev1.ConfigMap
	if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: cmName}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return zero, nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s %q not found in namespace %q", kindLabel, id, ns))
		}
		return zero, nil, fmt.Errorf("get %s %s/%s: %w", kindLabel, ns, id, err)
	}
	val, ok := decode(&cm)
	if !ok {
		return zero, nil, connect.NewError(connect.CodeInternal, fmt.Errorf("corrupt %s payload in ConfigMap %s/%s", kindLabel, ns, cmName))
	}
	return val, &cm, nil
}

type workflowRecordMeta[T any] struct {
	KindLabel string
	KindValue string
	LabelName string
	Decode    func(*corev1.ConfigMap) (T, bool)
	Meta      func(T) (ns, proj, id string, updatedAt time.Time)
}

func listAuthorizedWorkflowConfigMaps[T any](
	ctx context.Context,
	s *PaprikaServer,
	namespace, project string,
	spec workflowRecordMeta[T],
) ([]T, error) {
	if s.client == nil {
		return nil, nil
	}
	var list corev1.ConfigMapList
	opts := []client.ListOption{client.MatchingLabels{spec.KindLabel: spec.KindValue}}
	if namespace != "" {
		opts = append(opts, client.InNamespace(namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, fmt.Errorf("list %s: %w", spec.LabelName, err)
	}
	var recs []T
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	cmCache := s.ensureWorkflowConfigCache()
	for i := range list.Items {
		cm := &list.Items[i]
		rec, ok := decodeCachedWorkflowConfigMap(cmCache, spec.KindValue, cm, spec.Decode)
		if !ok {
			continue
		}
		recNS, recProj, _, _ := spec.Meta(rec)
		if project != "" && recProj != project {
			continue
		}
		if !authCache.allowsNamespaceProject(ctx, recNS, recProj) {
			continue
		}
		recs = append(recs, rec)
	}
	sort.Slice(recs, func(i, j int) bool {
		_, _, idI, tsI := spec.Meta(recs[i])
		_, _, idJ, tsJ := spec.Meta(recs[j])
		if tsI.Equal(tsJ) {
			return idI < idJ
		}
		return tsI.After(tsJ)
	})
	return recs, nil
}

func decodeCachedWorkflowConfigMap[T any](
	cache *workflowConfigMapCache,
	kind string,
	cm *corev1.ConfigMap,
	decode func(*corev1.ConfigMap) (T, bool),
) (T, bool) {
	var zero T
	if key, cacheable := workflowConfigCacheKeyFor(kind, cm); cacheable {
		if cached, hit := cache.get(&key); hit {
			if typed, ok := cached.(T); ok {
				return typed, true
			}
		}
		rec, ok := decode(cm)
		if !ok {
			return zero, false
		}
		cache.put(&key, rec)
		return rec, true
	}
	return decode(cm)
}
