package insights

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
)

const insightsGzipMinBytes = 1024

var insightsGzipPool = sync.Pool{
	New: func() any {
		w, err := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		if err != nil {
			return nil
		}
		return w
	},
}

// withGzipCompression compresses eligible JSON API responses when the caller
// advertises gzip support via Accept-Encoding. Small responses (<1 KiB),
// non-JSON content, HEAD/204/304 responses, and already-encoded payloads pass
// through untouched.
func withGzipCompression(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		gw := &gzipBufferingWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(gw, r)
		gw.finish()
	})
}

func acceptsGzip(header string) bool {
	return strings.Contains(strings.ToLower(header), "gzip")
}

type gzipBufferingWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	passthrough bool
	buf         bytes.Buffer
	gz          *gzip.Writer
}

func (g *gzipBufferingWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.status = code
	g.wroteHeader = true
	if !g.shouldBuffer() {
		g.passthrough = true
		g.ResponseWriter.WriteHeader(code)
	}
}

func (g *gzipBufferingWriter) shouldBuffer() bool {
	if g.status == http.StatusNoContent || g.status == http.StatusNotModified || g.status < http.StatusOK {
		return false
	}
	if g.Header().Get("Content-Encoding") != "" {
		return false
	}
	ct := strings.ToLower(g.Header().Get("Content-Type"))
	return ct == "" || strings.HasPrefix(ct, "application/json")
}

func (g *gzipBufferingWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.passthrough {
		return g.writeRaw(p)
	}
	if g.gz != nil {
		return g.writeCompressed(p)
	}
	if g.buf.Len()+len(p) < insightsGzipMinBytes {
		return g.writeBuffered(p)
	}
	if !g.shouldBuffer() || g.startGzip() != nil {
		g.flushPassthrough()
		return g.writeRaw(p)
	}
	return g.writeCompressed(p)
}

func (g *gzipBufferingWriter) writeRaw(p []byte) (int, error) {
	n, err := g.ResponseWriter.Write(p)
	if err != nil {
		return n, fmt.Errorf("write insights response: %w", err)
	}
	return n, nil
}

func (g *gzipBufferingWriter) writeCompressed(p []byte) (int, error) {
	n, err := g.gz.Write(p)
	if err != nil {
		return n, fmt.Errorf("write gzip insights response: %w", err)
	}
	return n, nil
}

func (g *gzipBufferingWriter) writeBuffered(p []byte) (int, error) {
	n, err := g.buf.Write(p)
	if err != nil {
		return n, fmt.Errorf("buffer insights response: %w", err)
	}
	return n, nil
}

func (g *gzipBufferingWriter) startGzip() error {
	h := g.Header()
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	g.ResponseWriter.WriteHeader(g.status)
	gz, ok := insightsGzipPool.Get().(*gzip.Writer)
	if !ok || gz == nil {
		var err error
		gz, err = gzip.NewWriterLevel(g.ResponseWriter, gzip.BestSpeed)
		if err != nil {
			return fmt.Errorf("create gzip writer: %w", err)
		}
	} else {
		gz.Reset(g.ResponseWriter)
	}
	g.gz = gz
	if g.buf.Len() > 0 {
		if _, err := g.gz.Write(g.buf.Bytes()); err != nil {
			return fmt.Errorf("flush buffered gzip prefix: %w", err)
		}
		g.buf.Reset()
	}
	return nil
}

func (g *gzipBufferingWriter) flushPassthrough() {
	g.passthrough = true
	g.ResponseWriter.WriteHeader(g.status)
	if g.buf.Len() > 0 {
		if _, err := g.ResponseWriter.Write(g.buf.Bytes()); err != nil { // #nosec G705 -- flushes handler's buffered application/json bytes verbatim
			slog.Debug("could not flush passthrough insights response", "error", err)
		}
		g.buf.Reset()
	}
}

func (g *gzipBufferingWriter) finish() {
	if g.gz != nil {
		if err := g.gz.Close(); err != nil {
			slog.Debug("could not close gzip insights response", "error", err)
		}
		g.gz.Reset(io.Discard)
		insightsGzipPool.Put(g.gz)
		g.gz = nil
		return
	}
	if g.passthrough || !g.wroteHeader {
		return
	}
	g.ResponseWriter.WriteHeader(g.status)
	if g.buf.Len() > 0 {
		if _, err := g.ResponseWriter.Write(g.buf.Bytes()); err != nil { // #nosec G705 -- flushes handler's buffered application/json bytes verbatim
			slog.Debug("could not flush buffered insights response", "error", err)
		}
		g.buf.Reset()
	}
}
