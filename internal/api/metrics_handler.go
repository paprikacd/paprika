// Package api provides the Paprika API server handlers and middleware.
package apiserver

import (
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/benebsworth/paprika/internal/metrics"
)

const maxCachedMetricLabels = 1024

type metricLabelKey struct {
	method string
	path   string
	status int
}

type cachedMetricHandles struct {
	duration prometheus.Observer
	total    prometheus.Counter
}

var (
	metricHandleCache      sync.Map
	metricHandleCacheCount atomic.Int64
	responseWriterPool     = sync.Pool{
		New: func() any {
			return &responseWriter{}
		},
	}
)

// MetricsHandler returns an HTTP handler for Prometheus metrics.
func MetricsHandler() http.Handler {
	return promhttp.Handler()
}

type metricsMiddleware struct {
	next http.Handler
}

// MetricsMiddleware wraps an HTTP handler with metrics collection.
func MetricsMiddleware(next http.Handler) http.Handler {
	return &metricsMiddleware{next: next}
}

func (m *metricsMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rw, ok := responseWriterPool.Get().(*responseWriter)
	if !ok {
		rw = &responseWriter{}
	}
	rw.ResponseWriter = w
	rw.statusCode = http.StatusOK
	m.next.ServeHTTP(rw, r)
	statusCode := rw.statusCode
	rw.ResponseWriter = nil
	responseWriterPool.Put(rw)

	duration := time.Since(start).Seconds()
	path := normalizePath(r.URL.Path)
	recordHTTPRequestMetric(r.Method, path, statusCode, duration)
}

func recordHTTPRequestMetric(method, path string, statusCode int, duration float64) {
	key := metricLabelKey{method: method, path: path, status: statusCode}
	if cached, ok := metricHandleCache.Load(key); ok {
		if handles, valid := cached.(cachedMetricHandles); valid {
			handles.duration.Observe(duration)
			handles.total.Inc()
			return
		}
	}
	status := httpStatusString(statusCode)
	dur := metrics.APIRequestDuration.WithLabelValues(method, path, status)
	tot := metrics.APIRequestTotal.WithLabelValues(method, path, status)
	if metricHandleCacheCount.Load() < maxCachedMetricLabels {
		if _, loaded := metricHandleCache.LoadOrStore(key, cachedMetricHandles{duration: dur, total: tot}); !loaded {
			metricHandleCacheCount.Add(1)
		}
	}
	dur.Observe(duration)
	tot.Inc()
}

var commonHTTPStatuses = map[int]string{
	http.StatusOK:                  "200",
	http.StatusCreated:             "201",
	http.StatusNoContent:           "204",
	http.StatusNotModified:         "304",
	http.StatusBadRequest:          "400",
	http.StatusUnauthorized:        "401",
	http.StatusForbidden:           "403",
	http.StatusNotFound:            "404",
	http.StatusConflict:            "409",
	http.StatusTooManyRequests:     "429",
	http.StatusInternalServerError: "500",
	http.StatusBadGateway:          "502",
	http.StatusServiceUnavailable:  "503",
}

func httpStatusString(code int) string {
	if s, ok := commonHTTPStatuses[code]; ok {
		return s
	}
	return strconv.Itoa(code)
}

// responseWriter records the status code so the metric can label by it.
//
// It must keep the wrapped writer's optional interfaces reachable. A streaming
// RPC — the satellite link, StreamResourceLogs — flushes as it goes, and a
// wrapper that hides Flush turns a working stream into
// "*apiserver.responseWriter does not implement http.Flusher". Unwrap is what
// http.ResponseController walks to find Flush/Hijack/SetReadDeadline, so the
// wrapper stays transparent to anything the handler underneath expects.
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Flush forwards to the wrapped writer so streamed frames reach the client.
func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap exposes the wrapped writer to http.ResponseController.
func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

func normalizePath(path string) string {
	if len(path) > 64 {
		return path[:64]
	}
	return path
}
