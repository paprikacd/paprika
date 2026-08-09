package vkeprofile

import (
	"context"
	"errors"
	"fmt"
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
)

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
	})
	return &corev1.NodeList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListDeployments(ctx context.Context, namespace string, options metav1.ListOptions) (*appsv1.DeploymentList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "deployments", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]appsv1.Deployment, metav1.ListMeta, error) {
		page, listErr := r.kubernetes.AppsV1().Deployments(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request deployments page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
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
	})
	return &batchv1.CronJobList{ListMeta: meta, Items: items}, err
}

func (r *Reader) ListPodMetrics(ctx context.Context, namespace string, options metav1.ListOptions) (*metricsv1beta1.PodMetricsList, error) { //nolint:gocritic // ClusterReader's exact API requires ListOptions by value.
	items, meta, err := paginate(ctx, "pod metrics", options, func(pageCtx context.Context, pageOptions metav1.ListOptions) ([]metricsv1beta1.PodMetrics, metav1.ListMeta, error) {
		page, listErr := r.metrics.MetricsV1beta1().PodMetricses(namespace).List(pageCtx, pageOptions)
		if listErr != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("request pod metrics page: %w", listErr)
		}
		return page.Items, page.ListMeta, nil
	})
	return &metricsv1beta1.PodMetricsList{ListMeta: meta, Items: items}, err
}

//nolint:cyclop,gocritic // Explicit protocol-state checks; ListOptions copy prevents caller mutation.
func paginate[T any](
	ctx context.Context,
	resourceName string,
	options metav1.ListOptions,
	fetch func(context.Context, metav1.ListOptions) ([]T, metav1.ListMeta, error),
) ([]T, metav1.ListMeta, error) {
	if options.Continue != "" {
		return nil, metav1.ListMeta{}, fmt.Errorf("%s: caller continuation token is not allowed", resourceName)
	}
	options.Limit = readerPageLimit
	options.Watch = false
	seen := make(map[string]struct{})
	var all []T
	var stableResourceVersion string
	for {
		pageCtx, cancel := context.WithTimeout(ctx, readerPageTimeout)
		items, metadata, err := fetch(pageCtx, options)
		cancel()
		if err != nil {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s page: %w", resourceName, err)
		}
		if metadata.ResourceVersion == "" {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s page has empty resourceVersion", resourceName)
		}
		if stableResourceVersion == "" {
			stableResourceVersion = metadata.ResourceVersion
		} else if metadata.ResourceVersion != stableResourceVersion {
			return nil, metav1.ListMeta{}, fmt.Errorf("list %s resourceVersion changed from %q to %q", resourceName, stableResourceVersion, metadata.ResourceVersion)
		}
		all = append(all, items...)
		if metadata.Continue == "" {
			if metadata.RemainingItemCount != nil && *metadata.RemainingItemCount > 0 {
				return nil, metav1.ListMeta{}, fmt.Errorf("list %s page has empty continuation token with %d remaining items", resourceName, *metadata.RemainingItemCount)
			}
			return all, metav1.ListMeta{ResourceVersion: stableResourceVersion}, nil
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
