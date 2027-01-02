package insights

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithGzipCompressionCompressesLargeJSONAndSkipsSmallOrUnsupported(t *testing.T) {
	t.Parallel()

	seriesData := strings.Repeat("metric-point-1234567890,", 200)
	largePayload := map[string]any{
		"series": seriesData,
	}
	smallPayload := map[string]string{"status": "ok"}

	handler := withGzipCompression(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			writeJSON(w, http.StatusOK, largePayload)
		case "/small":
			writeJSON(w, http.StatusOK, smallPayload)
		case "/not-modified":
			w.WriteHeader(http.StatusNotModified)
		case "/binary":
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat("x", 4096)))
		}
	}))

	// Large JSON with Accept-Encoding: gzip should be compressed and decode cleanly.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/large", http.NoBody)
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip, got %q", rec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("expected Vary: Accept-Encoding, got %q", rec.Header().Get("Vary"))
	}
	rawLen := len(seriesData)
	if rec.Body.Len() >= rawLen/4 {
		t.Fatalf("expected high gzip compression ratio; compressed=%d raw=%d", rec.Body.Len(), rawLen)
	}
	gr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("open gzip reader: %v", err)
	}
	defer func() { _ = gr.Close() }()
	decodedBytes, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(decodedBytes, &decoded); err != nil {
		t.Fatalf("unmarshal decoded JSON: %v", err)
	}
	if decoded["series"] != largePayload["series"] {
		t.Fatalf("decoded JSON payload mismatch")
	}

	// Small JSON stays uncompressed.
	smallReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/small", http.NoBody)
	smallReq.Header.Set("Accept-Encoding", "gzip")
	smallRec := httptest.NewRecorder()
	handler.ServeHTTP(smallRec, smallReq)
	if smallRec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected small payload uncompressed, got %q", smallRec.Header().Get("Content-Encoding"))
	}

	// Non-JSON (image/png) stays uncompressed.
	binReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/binary", http.NoBody)
	binReq.Header.Set("Accept-Encoding", "gzip")
	binRec := httptest.NewRecorder()
	handler.ServeHTTP(binRec, binReq)
	if binRec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected binary payload uncompressed, got %q", binRec.Header().Get("Content-Encoding"))
	}

	// 304 Not Modified stays empty and uncompressed.
	nmReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/not-modified", http.NoBody)
	nmReq.Header.Set("Accept-Encoding", "gzip")
	nmRec := httptest.NewRecorder()
	handler.ServeHTTP(nmRec, nmReq)
	if nmRec.Code != http.StatusNotModified || nmRec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("unexpected 304 response: code=%d encoding=%q", nmRec.Code, nmRec.Header().Get("Content-Encoding"))
	}
}

func TestWithGzipCompressionCaseInsensitiveHeadersAndChunkedThreshold(t *testing.T) {
	t.Parallel()

	chunk := []byte(strings.Repeat("a", 400))
	handler := withGzipCompression(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "Application/JSON; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		for range 4 {
			_, _ = w.Write(chunk)
		}
	}))

	for range 3 {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/chunked", http.NoBody)
		req.Header.Set("Accept-Encoding", "br, GZIP, deflate")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("expected Content-Encoding: gzip, got %q", rec.Header().Get("Content-Encoding"))
		}
		gr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatalf("open gzip reader: %v", err)
		}
		body, err := io.ReadAll(gr)
		_ = gr.Close()
		if err != nil {
			t.Fatalf("read gzip body: %v", err)
		}
		if len(body) != 1600 {
			t.Fatalf("expected 1600 decoded bytes, got %d", len(body))
		}
	}
}

type discardResponseWriter struct {
	header http.Header
	code   int
}

func (d *discardResponseWriter) Header() http.Header         { return d.header }
func (d *discardResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (d *discardResponseWriter) WriteHeader(code int)        { d.code = code }

func BenchmarkWithGzipCompressionSmallJSON(b *testing.B) {
	payload := []byte(`{"status":"ok","count":42}`)
	handler := withGzipCompression(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/small", http.NoBody)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	rw := &discardResponseWriter{header: make(http.Header, 4)}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		clear(rw.header)
		handler.ServeHTTP(rw, req)
	}
}

func BenchmarkWithGzipCompressionLargeJSON(b *testing.B) {
	payload := []byte(`{"series":"` + strings.Repeat("metric-point-1234567890,", 200) + `"}`)
	handler := withGzipCompression(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/large", http.NoBody)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	rw := &discardResponseWriter{header: make(http.Header, 4)}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		clear(rw.header)
		handler.ServeHTTP(rw, req)
	}
}
