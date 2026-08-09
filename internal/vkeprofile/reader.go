package vkeprofile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"
)

const (
	readerPageLimit   int64 = 200
	readerPageTimeout       = 5 * time.Second
	// These caps cover 10,000 objects per resource while bounding a small-cluster
	// profile to at most 50 API round trips and 32 MiB of decoded input per page.
	readerMaxPages                   = 50
	readerMaxItems                   = 10_000
	readerMaxContinuationBytes       = 4 << 10
	readerMaxResponseBytes     int64 = 32 << 20
)

type readerPaginationLimits struct {
	maxPages                  int
	maxItems                  int
	maxContinuationBytes      int
	allowEmptyResourceVersion bool
}

var defaultReaderPaginationLimits = readerPaginationLimits{
	maxPages: readerMaxPages, maxItems: readerMaxItems, maxContinuationBytes: readerMaxContinuationBytes,
}

type pageIdentity struct{ key, uid string }

type ClusterReader interface {
	GetNamespace(context.Context, string) (*corev1.Namespace, error)
	ListPods(context.Context, string, metav1.ListOptions) (*corev1.PodList, error)
	ListNodes(context.Context, metav1.ListOptions) (*corev1.NodeList, error)
	ListDeployments(context.Context, string, metav1.ListOptions) (*appsv1.DeploymentList, error)
	ListStatefulSets(context.Context, string, metav1.ListOptions) (*appsv1.StatefulSetList, error)
	ListDaemonSets(context.Context, string, metav1.ListOptions) (*appsv1.DaemonSetList, error)
	ListReplicaSets(context.Context, string, metav1.ListOptions) (*appsv1.ReplicaSetList, error)
	ListJobs(context.Context, string, metav1.ListOptions) (*batchv1.JobList, error)
	ListCronJobs(context.Context, string, metav1.ListOptions) (*batchv1.CronJobList, error)
	ListPodMetrics(context.Context, string, metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error)
}

// Reader is a typed, GET-only Kubernetes reader. It deliberately exposes no
// mutation-capable clients through its public API.
type Reader struct {
	kubernetes kubernetes.Interface
	metrics    metricsclient.Interface
}

func NewReader(config *rest.Config) (*Reader, error) {
	if config == nil {
		return nil, errors.New("reader config is nil")
	}
	configCopy := rest.CopyConfig(config)
	baseHTTPClient, err := rest.HTTPClientFor(configCopy)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes HTTP client: %w", err)
	}
	// HTTPClientFor may return http.DefaultClient. Clone before installing the
	// redirect policy so constructing a Reader never mutates global state.
	httpClientCopy := *baseHTTPClient
	httpClient := &httpClientCopy
	httpClient.Transport = responseBodyLimitRoundTripper{base: httpClient.Transport, maxBytes: readerMaxResponseBytes}
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return errors.New("kubernetes API redirect rejected")
	}
	clientset, err := kubernetes.NewForConfigAndClient(configCopy, httpClient)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes typed client: %w", err)
	}
	metricset, err := metricsclient.NewForConfigAndClient(configCopy, httpClient)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes metrics client: %w", err)
	}
	return &Reader{kubernetes: clientset, metrics: metricset}, nil
}

type responseBodyLimitRoundTripper struct {
	base     http.RoundTripper
	maxBytes int64
}

func (transport responseBodyLimitRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	base := transport.base
	if base == nil {
		base = http.DefaultTransport
	}
	response, err := base.RoundTrip(request)
	if err != nil {
		return response, fmt.Errorf("request Kubernetes API response: %w", err)
	}
	if response == nil || response.Body == nil {
		return response, nil
	}
	response.Body = &responseBodyLimitReadCloser{body: response.Body, remaining: transport.maxBytes, maxBytes: transport.maxBytes}
	return response, nil
}

type responseBodyLimitReadCloser struct {
	body      io.ReadCloser
	remaining int64
	maxBytes  int64
}

//nolint:wrapcheck // io.Reader requires preserving io.EOF exactly.
func (body *responseBodyLimitReadCloser) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if body.remaining > 0 {
		if int64(len(buffer)) > body.remaining {
			buffer = buffer[:body.remaining]
		}
		count, err := body.body.Read(buffer)
		body.remaining -= int64(count)
		return count, err
	}
	var probe [1]byte
	count, err := body.body.Read(probe[:])
	if count > 0 {
		return 0, fmt.Errorf("response body byte limit %d exceeded", body.maxBytes)
	}
	return 0, err
}

func (body *responseBodyLimitReadCloser) Close() error {
	if err := body.body.Close(); err != nil {
		return fmt.Errorf("close Kubernetes API response body: %w", err)
	}
	return nil
}

func (r *Reader) GetNamespace(ctx context.Context, name string) (*corev1.Namespace, error) {
	pageCtx, cancel := context.WithTimeout(ctx, readerPageTimeout)
	defer cancel()
	result, err := r.kubernetes.CoreV1().Namespaces().Get(pageCtx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get namespace %q: %w", name, err)
	}
	return result, nil
}

func (r *Reader) ListPods(ctx context.Context, namespace string, options metav1.ListOptions) (*corev1.PodList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "pods", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]corev1.Pod, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.CoreV1().Pods(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request pods page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *corev1.Pod) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &corev1.PodList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListNodes(ctx context.Context, options metav1.ListOptions) (*corev1.NodeList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "nodes", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]corev1.Node, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.CoreV1().Nodes().List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request nodes page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *corev1.Node) (pageIdentity, error) { return clusterPageIdentity(&item.ObjectMeta) })
	return &corev1.NodeList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListDeployments(ctx context.Context, namespace string, options metav1.ListOptions) (*appsv1.DeploymentList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "deployments", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]appsv1.Deployment, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.AppsV1().Deployments(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request deployments page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *appsv1.Deployment) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &appsv1.DeploymentList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListStatefulSets(ctx context.Context, namespace string, options metav1.ListOptions) (*appsv1.StatefulSetList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "statefulsets", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]appsv1.StatefulSet, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.AppsV1().StatefulSets(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request statefulsets page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *appsv1.StatefulSet) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &appsv1.StatefulSetList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListDaemonSets(ctx context.Context, namespace string, options metav1.ListOptions) (*appsv1.DaemonSetList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "daemonsets", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]appsv1.DaemonSet, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.AppsV1().DaemonSets(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request daemonsets page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *appsv1.DaemonSet) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &appsv1.DaemonSetList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListReplicaSets(ctx context.Context, namespace string, options metav1.ListOptions) (*appsv1.ReplicaSetList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "replicasets", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]appsv1.ReplicaSet, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.AppsV1().ReplicaSets(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request replicasets page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *appsv1.ReplicaSet) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &appsv1.ReplicaSetList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListJobs(ctx context.Context, namespace string, options metav1.ListOptions) (*batchv1.JobList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "jobs", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]batchv1.Job, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.BatchV1().Jobs(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request jobs page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *batchv1.Job) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &batchv1.JobList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListCronJobs(ctx context.Context, namespace string, options metav1.ListOptions) (*batchv1.CronJobList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "cronjobs", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]batchv1.CronJob, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.BatchV1().CronJobs(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request cronjobs page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *batchv1.CronJob) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &batchv1.CronJobList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListPodMetrics(ctx context.Context, namespace string, options metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	limits := defaultReaderPaginationLimits
	limits.allowEmptyResourceVersion = true
	items, meta, err := paginateWithLimits(ctx, "pod metrics", options, limits, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]metricsv1beta1.PodMetrics, metav1.ListMeta, error) {
		page, listErr := r.metrics.MetricsV1beta1().PodMetricses(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request pod metrics page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	}, func(item *metricsv1beta1.PodMetrics) (pageIdentity, error) {
		return namespacedPageIdentity(&item.ObjectMeta, namespace)
	})
	return &metricsv1beta1.PodMetricsList{ListMeta: meta, Items: items}, err
}

func namespacedPageIdentity(metadata *metav1.ObjectMeta, namespace string) (pageIdentity, error) {
	objectNamespace := metadata.Namespace
	if objectNamespace == "" && namespace != "" {
		objectNamespace = namespace
	}
	if objectNamespace == "" || (namespace != "" && objectNamespace != namespace) || metadata.Name == "" {
		return pageIdentity{}, fmt.Errorf("object identity is outside namespace %q or has empty name", namespace)
	}
	return pageIdentity{key: objectNamespace + "\x00" + metadata.Name, uid: string(metadata.UID)}, nil
}

func clusterPageIdentity(metadata *metav1.ObjectMeta) (pageIdentity, error) {
	if metadata.Name == "" {
		return pageIdentity{}, errors.New("cluster object identity has empty name")
	}
	return pageIdentity{key: metadata.Name, uid: string(metadata.UID)}, nil
}

//nolint:gocritic // ListOptions copy prevents caller mutation.
func paginate[T any](
	ctx context.Context,
	resourceName string,
	options metav1.ListOptions,
	fetch func(context.Context, metav1.ListOptions) ([]T, metav1.ListMeta, error),
	identity func(*T) (pageIdentity, error),
) ([]T, metav1.ListMeta, error) {
	return paginateWithLimits(ctx, resourceName, options, defaultReaderPaginationLimits, fetch, identity)
}

//nolint:cyclop,gocognit,gocritic,gocyclo // Explicit bounded pagination protocol state machine.
func paginateWithLimits[T any](
	ctx context.Context,
	resourceName string,
	options metav1.ListOptions,
	limits readerPaginationLimits,
	fetch func(context.Context, metav1.ListOptions) ([]T, metav1.ListMeta, error),
	identity func(*T) (pageIdentity, error),
) ([]T, metav1.ListMeta, error) {
	if options.Continue != "" {
		return nil, metav1.ListMeta{}, fmt.Errorf("%s: caller continuation token is not allowed", resourceName)
	}
	if limits.maxPages <= 0 || limits.maxItems <= 0 || limits.maxContinuationBytes <= 0 {
		return nil, metav1.ListMeta{}, errors.New("reader pagination limits must be positive")
	}
	options.Limit = readerPageLimit
	options.Watch = false
	seen := make(map[string]struct{})
	identities := make(map[string]string)
	var all []T
	var stableResourceVersion string
	resourceVersionSet := false
	pageCount := 0
	for {
		if pageCount >= limits.maxPages {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s page limit %d exceeded", resourceName, limits.maxPages)
		}
		pageCount++
		pageCtx, cancel := context.WithTimeout(ctx, readerPageTimeout)
		items, metadata, err := fetch(pageCtx, options)
		cancel()
		if err != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s page: %w", resourceName, err)
		}
		if metadata.ResourceVersion == "" && !limits.allowEmptyResourceVersion {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s page has empty resourceVersion", resourceName)
		}
		if !resourceVersionSet {
			stableResourceVersion = metadata.ResourceVersion
			resourceVersionSet = true
		} else if metadata.ResourceVersion != stableResourceVersion {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s resourceVersion changed from %q to %q", resourceName, stableResourceVersion, metadata.ResourceVersion)
		}
		if len(items) > limits.maxItems-len(all) {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s item limit %d exceeded", resourceName, limits.maxItems)
		}
		for itemIndex := range items {
			itemIdentity, identityErr := identity(&items[itemIndex])
			if identityErr != nil {
				return nil, metav1.ListMeta{}, fmt.Errorf("list %s item identity: %w", resourceName, identityErr)
			}
			if priorUID, duplicate := identities[itemIdentity.key]; duplicate {
				if priorUID != itemIdentity.uid {
					return nil, metav1.ListMeta{}, fmt.Errorf("list %s has conflicting UID for duplicate object identity %q", resourceName, itemIdentity.key)
				}
				return nil, metav1.ListMeta{}, fmt.Errorf("list %s has duplicate object identity %q", resourceName, itemIdentity.key)
			}
			identities[itemIdentity.key] = itemIdentity.uid
		}
		all = append(all, items...)
		if metadata.Continue == "" {
			if metadata.RemainingItemCount != nil && *metadata.RemainingItemCount > 0 {
				return nil, metav1.ListMeta{}, fmt.Errorf("list %s page has empty continuation token with %d remaining items", resourceName, *metadata.RemainingItemCount)
			}
			return all, metav1.ListMeta{ResourceVersion: stableResourceVersion}, nil
		}
		if len(metadata.Continue) > limits.maxContinuationBytes {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s continuation token byte limit %d exceeded", resourceName, limits.maxContinuationBytes)
		}
		if metadata.Continue == options.Continue {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s repeated continuation token %q", resourceName, metadata.Continue)
		}
		if _, duplicate := seen[metadata.Continue]; duplicate {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s repeated continuation token %q", resourceName, metadata.Continue)
		}
		seen[metadata.Continue] = struct{}{}
		options.Continue = metadata.Continue
	}
}
