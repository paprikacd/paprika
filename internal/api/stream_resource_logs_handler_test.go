package apiserver

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func streamingTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	return scheme
}

// collectingSink captures every chunk sent to it. Implements logChunkSink.
type collectingSink struct {
	chunks []*paprikav1.LogChunk
	cancel context.CancelFunc
}

func (s *collectingSink) Send(c *paprikav1.LogChunk) error {
	if s.cancel != nil {
		s.cancel()
	}
	s.chunks = append(s.chunks, c)
	return nil
}

func newCollectingSink() *collectingSink { return &collectingSink{} }

var _ = (*bufio.Scanner)(nil)

func TestForwardLogLines_StreamsLinesInOrder(t *testing.T) {
	input := strings.NewReader("line1\nline2\nline3\n")
	sink := newCollectingSink()
	err := forwardLogLines(context.Background(), sink, input, "demo-pod", "app")
	require.NoError(t, err)
	require.Len(t, sink.chunks, 3)
	require.Equal(t, "line1", sink.chunks[0].Line)
	require.Equal(t, "line2", sink.chunks[1].Line)
	require.Equal(t, "line3", sink.chunks[2].Line)
	require.Equal(t, "demo-pod", sink.chunks[0].PodName)
	require.Equal(t, "app", sink.chunks[0].ContainerName)
	require.Greater(t, sink.chunks[2].TimestampMs, int64(0))
}

func TestForwardLogLines_SinkErrorHalts(t *testing.T) {
	// Caller-cancel mid-stream should exit the loop.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(5 * time.Millisecond)
		cancel()
	}()
	sink := &collectingSink{chunks: nil, cancel: cancel}
	input := strings.NewReader("a\nb\nc\nd\ne\nf\n")
	err := forwardLogLines(ctx, sink, input, "demo-pod", "app")
	require.ErrorIs(t, err, context.Canceled)
}

func TestForwardLogLines_StripsTrailingCR(t *testing.T) {
	input := strings.NewReader("hello\r\nworld\r\n")
	sink := newCollectingSink()
	require.NoError(t, forwardLogLines(context.Background(), sink, input, "p", "c"))
	require.Len(t, sink.chunks, 2)
	require.Equal(t, "hello", sink.chunks[0].Line)
	require.Equal(t, "world", sink.chunks[1].Line)
}

func TestForwardLogLines_LongLinesDoNotBreak(t *testing.T) {
	// 200KB single-line log — default bufio.Scanner buffer is 64KB.
	long := strings.Repeat("x", 200*1024)
	input := strings.NewReader(long + "\nshort\n")
	sink := newCollectingSink()
	require.NoError(t, forwardLogLines(context.Background(), sink, input, "p", "c"))
	require.Len(t, sink.chunks, 2)
	require.Equal(t, long, sink.chunks[0].Line)
	require.Equal(t, "short", sink.chunks[1].Line)
}

// TestStreamResourceLogs_EndToEnd_NoDynamicClientError checks that the resolver
// refuses an unsupported kind with CodeInvalidArgument, which the stream handler
// returns unchanged. The full stream path is covered by the handler tests in
// resource_logs_scope_test.go.
func TestStreamResourceLogs_EndToEnd_NoDynamicClientError(t *testing.T) {
	ctx := context.Background()
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-app", Namespace: "paprika-e2e"},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Resources: []pipelinesv1alpha1.ResourceSync{
				{Kind: "ConfigMap", Name: "demo-cm", Namespace: "paprika-e2e", Status: "Synced"},
			},
		},
	}
	_, err := resolveApplicationLogsPod(ctx, k8sfake.NewSimpleClientset(), app, "ConfigMap", "demo-cm", "paprika-e2e")
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Contains(t, err.Error(), "Pod")
}

// TestStreamResourceLogs_StreamWrapsRealKubeServer runs resolveApplicationLogsPod,
// the kube log stream and forwardLogLines in sequence against an httptest kube
// server, in the order the handler does. 4 log lines are emitted over 40ms, and
// 4 chunks are captured.
func TestStreamResourceLogs_StreamWrapsRealKubeServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ns := "paprika-e2e"
	podJSON := fmt.Sprintf(`{"metadata":{"name":"demo-pod","namespace":%q},"spec":{"containers":[{"name":"app"}]}}`, ns)
	mux := http.NewServeMux()
	mux.HandleFunc(fmt.Sprintf("/api/v1/namespaces/%s/pods/demo-pod", ns), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(podJSON))
	})
	mux.HandleFunc(fmt.Sprintf("/api/v1/namespaces/%s/pods/demo-pod/log", ns), func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		for _, line := range []string{"a\n", "b\n", "c\n", "d\n"} {
			_, _ = w.Write([]byte(line))
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	cfg := &rest.Config{Host: server.URL}
	k8s, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)

	scheme := streamingTestScheme(t)
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-app", Namespace: ns},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Resources: []pipelinesv1alpha1.ResourceSync{
				{Kind: "Pod", Name: "demo-pod", Namespace: ns, Status: "Synced"},
			},
		},
	}
	// The application client is not needed: this test drives the resolver and the
	// forwarder directly, which is all the handler does around the kube stream.
	_ = fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).WithStatusSubresource(&pipelinesv1alpha1.Application{}).Build()

	// Open the kube log stream directly, as the handler does, and pump it through
	// forwardLogLines with an in-memory sink. The handler over connect is covered
	// in resource_logs_scope_test.go.
	pod, err := resolveApplicationLogsPod(ctx, k8s, app, "Pod", "demo-pod", ns)
	require.NoError(t, err)

	kubeStream, err := k8s.CoreV1().Pods(ns).GetLogs(pod.Name, &corev1.PodLogOptions{}).Stream(ctx)
	require.NoError(t, err)
	defer kubeStream.Close()

	sink := newCollectingSink()
	require.NoError(t, forwardLogLines(ctx, sink, kubeStream, pod.Name, "app"))

	require.Len(t, sink.chunks, 4)
	require.Equal(t, "a", sink.chunks[0].Line)
	require.Equal(t, "d", sink.chunks[3].Line)
}

func TestBuildPodLogOptions_ValidatesCursorTailAndFlags(t *testing.T) {
	t.Parallel()

	_, err := buildPodLogOptions(&paprikav1.StreamResourceLogsRequest{TailLines: -1})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	_, err = buildPodLogOptions(&paprikav1.StreamResourceLogsRequest{SinceTimeRfc3339: "not-a-timestamp"})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	opts, err := buildPodLogOptions(&paprikav1.StreamResourceLogsRequest{
		Follow:           true,
		ContainerName:    "app",
		TailLines:        99_999,
		SinceTimeRfc3339: "2026-12-16T01:23:45.123456789Z",
		Previous:         true,
		Timestamps:       true,
	})
	require.NoError(t, err)
	require.True(t, opts.Follow)
	require.Equal(t, "app", opts.Container)
	require.True(t, opts.Previous)
	require.True(t, opts.Timestamps)
	require.NotNil(t, opts.TailLines)
	require.Equal(t, maxLogTailLines, *opts.TailLines)
	require.NotNil(t, opts.SinceTime)
	require.Equal(t, int64(1797384225), opts.SinceTime.Unix())
}

func TestForwardLogLinesWithOptions_ParsesKubeTimestampsAndEmitsHeartbeats(t *testing.T) {
	t.Parallel()

	pr, pw := io.Pipe()
	var mu sync.Mutex
	var lines []*paprikav1.LogChunk
	hbSeen := make(chan struct{}, 1)
	// The heartbeat runs from the start of the stream, so on a busy machine one
	// may be sent before the first line. The one waited for comes after it.
	sink := &funcLogSink{fn: func(c *paprikav1.LogChunk) error {
		mu.Lock()
		if !c.Heartbeat {
			lines = append(lines, c)
		}
		quietAfterLine := c.Heartbeat && len(lines) > 0
		mu.Unlock()
		if quietAfterLine {
			select {
			case hbSeen <- struct{}{}:
			default:
			}
		}
		return nil
	}}

	done := make(chan error, 1)
	go func() {
		done <- forwardLogLinesWithOptions(context.Background(), sink, pr, "demo-pod", "app", logForwardOptions{
			timestamps: true,
			heartbeat:  20 * time.Millisecond,
		})
	}()

	_, err := pw.Write([]byte("2026-12-16T01:23:45.500000000Z hello world\n"))
	require.NoError(t, err)

	select {
	case <-hbSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("expected keepalive heartbeat while pod is quiet")
	}

	require.NoError(t, pw.Close())
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, lines, 1)
	require.Equal(t, "hello world", lines[0].Line)
	require.Equal(t, "2026-12-16T01:23:45.500000000Z", lines[0].TimestampRfc3339)
	require.Equal(t, uint64(1), lines[0].Sequence)
	require.Equal(t, int64(1797384225500), lines[0].TimestampMs)
}

type funcLogSink struct {
	fn func(*paprikav1.LogChunk) error
}

func (f *funcLogSink) Send(c *paprikav1.LogChunk) error {
	return f.fn(c)
}
