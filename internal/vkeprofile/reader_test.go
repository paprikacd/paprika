package vkeprofile

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

type recordedRequest struct {
	method string
	path   string
	query  url.Values
	body   string
}

func TestReaderPaginatesEveryListAndUsesGETOnly(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	requests := make([]recordedRequest, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := make([]byte, request.ContentLength)
		if request.ContentLength > 0 {
			_, _ = request.Body.Read(body)
		}
		mu.Lock()
		requests = append(requests, recordedRequest{request.Method, request.URL.Path, request.URL.Query(), string(body)})
		mu.Unlock()

		if request.URL.Path == "/api/v1/namespaces/kube-system" {
			writeJSON(t, writer, map[string]any{
				"apiVersion": "v1", "kind": "Namespace",
				"metadata": map[string]any{"name": "kube-system", "uid": "cluster-uid", "resourceVersion": "1"},
			})
			return
		}
		continuation := request.URL.Query().Get("continue")
		metadata := map[string]any{"resourceVersion": "rv-stable"}
		items := []any{map[string]any{"metadata": map[string]any{"name": "one", "namespace": "apps"}}}
		if continuation == "" {
			metadata["continue"] = "next"
		} else if continuation == "next" {
			items = []any{map[string]any{"metadata": map[string]any{"name": "two", "namespace": "apps"}}}
		} else {
			http.Error(writer, "bad continuation", http.StatusBadRequest)
			return
		}
		writeJSON(t, writer, map[string]any{
			"apiVersion": apiVersionForPath(request.URL.Path),
			"kind":       kindForPath(request.URL.Path),
			"metadata":   metadata,
			"items":      items,
		})
	}))
	defer server.Close()

	reader, err := NewReader(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	ctx := context.Background()
	options := metav1.ListOptions{LabelSelector: "app=paprika", Limit: 7}

	namespace, err := reader.GetNamespace(ctx, "kube-system")
	require.NoError(t, err)
	require.Equal(t, "cluster-uid", string(namespace.UID))

	pods, err := reader.ListPods(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, pods.Items, 2)
	nodes, err := reader.ListNodes(ctx, options)
	require.NoError(t, err)
	require.Len(t, nodes.Items, 2)
	deployments, err := reader.ListDeployments(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, deployments.Items, 2)
	statefulSets, err := reader.ListStatefulSets(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, statefulSets.Items, 2)
	daemonSets, err := reader.ListDaemonSets(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, daemonSets.Items, 2)
	replicaSets, err := reader.ListReplicaSets(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, replicaSets.Items, 2)
	jobs, err := reader.ListJobs(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, jobs.Items, 2)
	cronJobs, err := reader.ListCronJobs(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, cronJobs.Items, 2)
	metrics, err := reader.ListPodMetrics(ctx, "apps", options)
	require.NoError(t, err)
	require.Len(t, metrics.Items, 2)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, requests, 19)
	allowed := map[string]bool{
		"/api/v1/namespaces/kube-system":                    true,
		"/api/v1/namespaces/apps/pods":                      true,
		"/api/v1/nodes":                                     true,
		"/apis/apps/v1/namespaces/apps/deployments":         true,
		"/apis/apps/v1/namespaces/apps/statefulsets":        true,
		"/apis/apps/v1/namespaces/apps/daemonsets":          true,
		"/apis/apps/v1/namespaces/apps/replicasets":         true,
		"/apis/batch/v1/namespaces/apps/jobs":               true,
		"/apis/batch/v1/namespaces/apps/cronjobs":           true,
		"/apis/metrics.k8s.io/v1beta1/namespaces/apps/pods": true,
	}
	for _, request := range requests {
		require.Equal(t, http.MethodGet, request.method)
		require.True(t, allowed[request.path], request.path)
		require.Empty(t, request.body)
		require.NotEqual(t, "true", request.query.Get("watch"))
		if request.path != "/api/v1/namespaces/kube-system" {
			require.Equal(t, "200", request.query.Get("limit"))
		}
	}
}

func TestReaderAllNamespaceListsUseClusterPathsAndExactIdentity(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	paths := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		paths = append(paths, request.URL.Path)
		mu.Unlock()
		writeJSON(t, writer, map[string]any{
			"apiVersion": apiVersionForPath(request.URL.Path),
			"kind":       kindForPath(request.URL.Path),
			"metadata":   map[string]any{"resourceVersion": "rv"},
			"items": []any{
				map[string]any{"metadata": map[string]any{"name": "shared", "namespace": "apps", "uid": "apps-uid"}},
				map[string]any{"metadata": map[string]any{"name": "shared", "namespace": "system", "uid": "system-uid"}},
			},
		})
	}))
	defer server.Close()

	reader, err := NewReader(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	ctx := context.Background()
	options := metav1.ListOptions{}
	pods, err := reader.ListPods(ctx, "", options)
	require.NoError(t, err)
	require.Len(t, pods.Items, 2)
	_, err = reader.ListDeployments(ctx, "", options)
	require.NoError(t, err)
	_, err = reader.ListStatefulSets(ctx, "", options)
	require.NoError(t, err)
	_, err = reader.ListDaemonSets(ctx, "", options)
	require.NoError(t, err)
	_, err = reader.ListReplicaSets(ctx, "", options)
	require.NoError(t, err)
	_, err = reader.ListJobs(ctx, "", options)
	require.NoError(t, err)
	_, err = reader.ListCronJobs(ctx, "", options)
	require.NoError(t, err)
	_, err = reader.ListPodMetrics(ctx, "", options)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.ElementsMatch(t, []string{
		"/api/v1/pods",
		"/apis/apps/v1/deployments",
		"/apis/apps/v1/statefulsets",
		"/apis/apps/v1/daemonsets",
		"/apis/apps/v1/replicasets",
		"/apis/batch/v1/jobs",
		"/apis/batch/v1/cronjobs",
		"/apis/metrics.k8s.io/v1beta1/pods",
	}, paths)

	identity, err := namespacedPageIdentity(&metav1.ObjectMeta{Namespace: "apps", Name: "shared", UID: "apps-uid"}, "")
	require.NoError(t, err)
	require.Equal(t, "apps\x00shared", identity.key)
	_, err = namespacedPageIdentity(&metav1.ObjectMeta{Name: "shared", UID: "uid"}, "")
	require.ErrorContains(t, err, "namespace")
}

func TestReaderAllNamespaceDuplicateIdentityStillFailsClosed(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writeJSON(t, writer, map[string]any{
			"apiVersion": "v1", "kind": "PodList", "metadata": map[string]any{"resourceVersion": "rv"},
			"items": []any{
				map[string]any{"metadata": map[string]any{"name": "duplicate", "namespace": "apps", "uid": "uid-a"}},
				map[string]any{"metadata": map[string]any{"name": "duplicate", "namespace": "apps", "uid": "uid-b"}},
			},
		})
	}))
	defer server.Close()
	reader, err := NewReader(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	_, err = reader.ListPods(context.Background(), "", metav1.ListOptions{})
	require.ErrorContains(t, err, "conflicting UID")
}

func TestReaderRejectsBrokenPaginationAndFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		secondPage func(map[string]any)
		status     int
		want       string
	}{
		{name: "empty resource version", secondPage: func(page map[string]any) {
			listMetadata(page)["resourceVersion"] = ""
		}, want: "resourceVersion"},
		{name: "changed resource version", secondPage: func(page map[string]any) {
			listMetadata(page)["resourceVersion"] = "rv-two"
		}, want: "resourceVersion"},
		{name: "repeated continuation", secondPage: func(page map[string]any) {
			listMetadata(page)["continue"] = "next"
		}, want: "continuation"},
		{name: "second page failure", status: http.StatusInternalServerError, want: "failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Query().Get("continue") == "" {
					writeJSON(t, writer, listPage("v1", "PodList", "rv-one", "next"))
					return
				}
				if tt.status != 0 {
					http.Error(writer, "failed", tt.status)
					return
				}
				page := listPage("v1", "PodList", "rv-one", "")
				if tt.secondPage != nil {
					tt.secondPage(page)
				}
				writeJSON(t, writer, page)
			}))
			defer server.Close()
			reader, err := NewReader(&rest.Config{Host: server.URL})
			require.NoError(t, err)
			_, err = reader.ListPods(context.Background(), "apps", metav1.ListOptions{})
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestReaderRejectsInitialContinuationAndMetricsFailure(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "metrics unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	reader, err := NewReader(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	_, err = reader.ListPods(context.Background(), "apps", metav1.ListOptions{Continue: "caller-token"})
	require.ErrorContains(t, err, "continuation")
	_, err = reader.ListPodMetrics(context.Background(), "apps", metav1.ListOptions{})
	require.ErrorContains(t, err, "unable to handle")
}

func TestReaderAllowsUnversionedPodMetricsOnly(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !strings.Contains(request.URL.Path, "metrics.k8s.io") {
			writeJSON(t, writer, listPage("v1", "PodList", "", ""))
			return
		}
		continuation := request.URL.Query().Get("continue")
		metadata := map[string]any{}
		name := "one"
		if continuation == "" {
			metadata["continue"] = "next"
		} else {
			name = "two"
		}
		writeJSON(t, writer, map[string]any{
			"apiVersion": "metrics.k8s.io/v1beta1",
			"kind":       "PodMetricsList",
			"metadata":   metadata,
			"items": []any{map[string]any{
				"metadata":   map[string]any{"namespace": "apps", "name": name},
				"timestamp":  "2026-08-10T00:00:00Z",
				"window":     "30s",
				"containers": []any{},
			}},
		})
	}))
	defer server.Close()

	reader, err := NewReader(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	metrics, err := reader.ListPodMetrics(context.Background(), "apps", metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, metrics.Items, 2)
	require.Empty(t, metrics.ResourceVersion)

	_, err = reader.ListPods(context.Background(), "apps", metav1.ListOptions{})
	require.ErrorContains(t, err, "resourceVersion")
}

func TestReaderRejectsMalformedEmptyContinuationButAcceptsTerminalPage(t *testing.T) {
	t.Parallel()
	malformed := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		page := listPage("v1", "PodList", "rv", "")
		remaining := int64(1)
		listMetadata(page)["remainingItemCount"] = remaining
		writeJSON(t, writer, page)
	}))
	defer malformed.Close()
	reader, err := NewReader(&rest.Config{Host: malformed.URL})
	require.NoError(t, err)
	_, err = reader.ListPods(context.Background(), "apps", metav1.ListOptions{})
	require.ErrorContains(t, err, "empty continuation")

	terminal := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writeJSON(t, writer, listPage("v1", "PodList", "rv", ""))
	}))
	defer terminal.Close()
	reader, err = NewReader(&rest.Config{Host: terminal.URL})
	require.NoError(t, err)
	pods, err := reader.ListPods(context.Background(), "apps", metav1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, pods.Items)
}

type paginationTestObject struct{ key, uid string }

func TestReaderPaginationBoundsAndDuplicateIdentities(t *testing.T) {
	t.Parallel()
	identity := func(object *paginationTestObject) (pageIdentity, error) {
		return pageIdentity{key: object.key, uid: object.uid}, nil
	}
	fetchPages := func(pages [][]paginationTestObject, tokens []string) func(context.Context, metav1.ListOptions) ([]paginationTestObject, metav1.ListMeta, error) {
		position := 0
		return func(context.Context, metav1.ListOptions) ([]paginationTestObject, metav1.ListMeta, error) {
			page := pages[position]
			token := tokens[position]
			position++
			return page, metav1.ListMeta{ResourceVersion: "rv", Continue: token}, nil
		}
	}

	t.Run("page boundary and one over", func(t *testing.T) {
		limits := readerPaginationLimits{maxPages: 2, maxItems: 10, maxContinuationBytes: 10}
		items, _, err := paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "a"}}, {{key: "b"}}}, []string{"next", ""}), identity)
		require.NoError(t, err)
		require.Len(t, items, 2)
		_, _, err = paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "a"}}, {{key: "b"}}}, []string{"next", "still-more"}), identity)
		require.ErrorContains(t, err, "page limit")
	})

	t.Run("item boundary and one over", func(t *testing.T) {
		limits := readerPaginationLimits{maxPages: 3, maxItems: 3, maxContinuationBytes: 10}
		items, _, err := paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "a"}, {key: "b"}}, {{key: "c"}}}, []string{"next", ""}), identity)
		require.NoError(t, err)
		require.Len(t, items, 3)
		_, _, err = paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "a"}, {key: "b"}}, {{key: "c"}, {key: "d"}}}, []string{"next", ""}), identity)
		require.ErrorContains(t, err, "item limit")
	})

	t.Run("continuation boundary and one over", func(t *testing.T) {
		limits := readerPaginationLimits{maxPages: 3, maxItems: 10, maxContinuationBytes: 4}
		_, _, err := paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "a"}}, {{key: "b"}}}, []string{"1234", ""}), identity)
		require.NoError(t, err)
		_, _, err = paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "a"}}}, []string{"12345"}), identity)
		require.ErrorContains(t, err, "continuation token byte limit")
	})

	for _, tt := range []struct {
		name   string
		second paginationTestObject
		want   string
	}{
		{"same UID", paginationTestObject{key: "apps/api", uid: "uid-a"}, "duplicate"},
		{"conflicting UID", paginationTestObject{key: "apps/api", uid: "uid-b"}, "conflicting UID"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			limits := readerPaginationLimits{maxPages: 3, maxItems: 10, maxContinuationBytes: 10}
			_, _, err := paginateWithLimits(context.Background(), "objects", metav1.ListOptions{}, limits, fetchPages([][]paginationTestObject{{{key: "apps/api", uid: "uid-a"}}, {tt.second}}, []string{"next", ""}), identity)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestReaderProductionBoundsAreLightweight(t *testing.T) {
	t.Parallel()
	require.Equal(t, 50, readerMaxPages)
	require.Equal(t, 10_000, readerMaxItems)
	require.Equal(t, 4<<10, readerMaxContinuationBytes)
	require.Equal(t, int64(32<<20), readerMaxResponseBytes)
}

func TestResponseBodyLimitExactAndOneOver(t *testing.T) {
	t.Parallel()
	const limit int64 = 128
	requestSize := int64(0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(writer, strings.Repeat("x", int(requestSize)))
		require.NoError(t, err)
	}))
	defer server.Close()
	client := server.Client()
	client.Transport = responseBodyLimitRoundTripper{base: client.Transport, maxBytes: limit}

	requestSize = limit
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	response, err := client.Do(request) //nolint:gosec // httptest URL is process-local and controlled by this test.
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Len(t, body, int(limit))
	require.NoError(t, response.Body.Close())

	requestSize = limit + 1
	request, err = http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	response, err = client.Do(request) //nolint:gosec // httptest URL is process-local and controlled by this test.
	require.NoError(t, err)
	_, err = io.ReadAll(response.Body)
	require.ErrorContains(t, err, "response body byte limit")
	require.NoError(t, response.Body.Close())
}

func TestReaderAppliesFiveSecondPageDeadline(t *testing.T) {
	t.Parallel()
	deadlines := make(chan time.Duration, 1)
	transport := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		deadline, ok := request.Context().Deadline()
		if !ok {
			deadlines <- 0
		} else {
			deadlines <- time.Until(deadline)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"apiVersion":"v1","kind":"PodList","metadata":{"resourceVersion":"rv"},"items":[]}`)),
			Request:    request,
		}, nil
	})
	reader, err := NewReader(&rest.Config{
		Host: "https://kubernetes.invalid",
		WrapTransport: func(http.RoundTripper) http.RoundTripper {
			return transport
		},
	})
	require.NoError(t, err)
	_, err = reader.ListPods(context.Background(), "apps", metav1.ListOptions{})
	require.NoError(t, err)
	require.InDelta(t, 5*time.Second, <-deadlines, float64(750*time.Millisecond))
}

func TestReaderRejectsRedirects(t *testing.T) {
	t.Parallel()
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("redirect target must not be reached")
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, target.URL+"/stolen", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	reader, err := NewReader(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	_, err = reader.ListPods(context.Background(), "apps", metav1.ListOptions{})
	require.ErrorContains(t, err, "redirect")
}

func writeJSON(t *testing.T, writer http.ResponseWriter, value any) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	require.NoError(t, json.NewEncoder(writer).Encode(value))
}

func listPage(apiVersion, kind, resourceVersion, continuation string) map[string]any {
	metadata := map[string]any{"resourceVersion": resourceVersion}
	if continuation != "" {
		metadata["continue"] = continuation
	}
	return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": metadata, "items": []any{}}
}

func listMetadata(page map[string]any) map[string]any {
	metadata, ok := page["metadata"].(map[string]any)
	if !ok {
		panic("test list page metadata has unexpected type")
	}
	return metadata
}

func apiVersionForPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/apis/apps/"):
		return "apps/v1"
	case strings.HasPrefix(path, "/apis/batch/"):
		return "batch/v1"
	case strings.HasPrefix(path, "/apis/metrics.k8s.io/"):
		return "metrics.k8s.io/v1beta1"
	default:
		return "v1"
	}
}

func kindForPath(path string) string {
	resource := path[strings.LastIndex(path, "/")+1:]
	if strings.HasPrefix(path, "/apis/metrics.k8s.io/") && resource == "pods" {
		return "PodMetricsList"
	}
	kinds := map[string]string{
		"pods": "PodList", "nodes": "NodeList", "deployments": "DeploymentList",
		"statefulsets": "StatefulSetList", "daemonsets": "DaemonSetList", "replicasets": "ReplicaSetList",
		"jobs": "JobList", "cronjobs": "CronJobList",
	}
	if kind := kinds[resource]; kind != "" {
		return kind
	}
	panic(fmt.Sprintf("unexpected path %q", path))
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}
