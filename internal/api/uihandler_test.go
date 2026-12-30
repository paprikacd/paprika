package apiserver

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// findAnEmbeddedStaticChunk returns the path (relative to the UI root, as a
// request path) of an arbitrary real /_next/static/chunks/*.js file in the
// embedded bundle. Content-hashed chunk filenames change on every UI
// rebuild, so tests must discover a real one rather than hardcoding a
// filename from a previous build — a stale hardcoded name silently starts
// exercising the SPA-fallback branch instead of the immutable-asset branch
// it was meant to test.
func findAnEmbeddedStaticChunk(t *testing.T) string {
	t.Helper()
	sub, err := uiStaticFS()
	if err != nil {
		t.Fatalf("open embedded UI files: %v", err)
	}
	var found string
	if walkErr := fs.WalkDir(sub, "_next/static/chunks", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if found == "" && !entry.IsDir() && strings.HasSuffix(path, ".js") {
			found = path
		}
		return nil
	}); walkErr != nil {
		t.Fatalf("walk embedded static chunks: %v", walkErr)
	}
	if found == "" {
		t.Fatal("no embedded /_next/static/chunks/*.js file found")
	}
	return "/" + found
}

func TestUIHandlerCacheHeaders(t *testing.T) {
	handler, err := UIHandler()
	if err != nil {
		t.Fatalf("UIHandler() error = %v", err)
	}

	tests := []struct {
		name         string
		path         string
		wantContains string
	}{
		{
			name:         "dashboard route html is not immutable",
			path:         "/dashboard/",
			wantContains: "no-cache",
		},
		{name: "route payloads revalidate", path: "/dashboard/index.txt", wantContains: "no-cache"},
		{
			name:         "hashed static chunks are immutable",
			path:         findAnEmbeddedStaticChunk(t),
			wantContains: "immutable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tt.path, nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			got := rec.Header().Get("Cache-Control")
			if !strings.Contains(got, tt.wantContains) {
				t.Fatalf("Cache-Control = %q, want to contain %q", got, tt.wantContains)
			}
		})
	}
}

func serveUI(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return rec
}

func TestAnAddressWithNoPageGetsTheNoSuchPageAnswer(t *testing.T) {
	bundle := fstest.MapFS{
		"index.html":                       {Data: []byte("entry page")},
		"404.html":                         {Data: []byte("no such page")},
		"dashboard/index.html":             {Data: []byte("overview")},
		"dashboard/application/index.html": {Data: []byte("application")},
		"auth/callback/index.html":         {Data: []byte("sign-in callback")},
		"_next/static/chunks/a.js":         {Data: []byte("script")},
	}
	handler, err := uiHandlerFor(bundle)
	if err != nil {
		t.Fatalf("uiHandlerFor() error = %v", err)
	}

	for _, tc := range []struct {
		name, method, target string
		status               int
		body                 string
	}{
		{name: "entry page", target: "/", status: http.StatusOK, body: "entry page"},
		{name: "page", target: "/dashboard/", status: http.StatusOK, body: "overview"},
		{name: "page that names its object in the query", target: "/dashboard/application/?namespace=a&name=no-such-app", status: http.StatusOK, body: "application"},
		{name: "file", target: "/_next/static/chunks/a.js", status: http.StatusOK, body: "script"},
		{name: "unknown page", target: "/dashboard/no-such-page/", status: http.StatusNotFound, body: "no such page"},
		{name: "unknown page without the last slash", target: "/dashboard/no-such-page", status: http.StatusNotFound, body: "no such page"},
		{name: "unknown address outside the console", target: "/no-such-page", status: http.StatusNotFound, body: "no such page"},
		{name: "unknown file", target: "/_next/static/chunks/gone.js", status: http.StatusNotFound, body: "no such page"},
		{name: "folder without a page", target: "/auth/", status: http.StatusNotFound, body: "no such page"},
		{name: "folder without a page or the last slash", target: "/auth", status: http.StatusNotFound, body: "no such page"},
		{name: "head", method: http.MethodHead, target: "/dashboard/no-such-page/", status: http.StatusNotFound, body: "no such page"},
		{name: "a call that writes is left as it was", method: http.MethodPost, target: "/auth/logout", status: http.StatusOK, body: "entry page"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			rec := serveUI(t, handler, method, tc.target)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Body.String(); got != tc.body {
				t.Fatalf("body = %q, want %q", got, tc.body)
			}
			if tc.status == http.StatusNotFound {
				if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
					t.Fatalf("Content-Type = %q, want HTML", got)
				}
				if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
					t.Fatalf("Cache-Control = %q, want no-store", got)
				}
			}
		})
	}
}

func TestABundleWithoutTheNoSuchPageStillAnswers404(t *testing.T) {
	handler, err := uiHandlerFor(fstest.MapFS{"index.html": {Data: []byte("entry page")}})
	if err != nil {
		t.Fatalf("uiHandlerFor() error = %v", err)
	}
	if rec := serveUI(t, handler, http.MethodGet, "/dashboard/no-such-page/"); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "entry page") {
		t.Fatalf("answer = %d %q, want a plain 404", rec.Code, rec.Body.String())
	}
	if rec := serveUI(t, handler, http.MethodGet, "/"); rec.Code != http.StatusOK {
		t.Fatalf("entry page status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// Every page the console was built with opens as itself, with and without the last slash and with an id in its query.
func TestEveryEmbeddedPageOpensAsItself(t *testing.T) {
	sub, err := uiStaticFS()
	if err != nil {
		t.Fatalf("open embedded UI files: %v", err)
	}
	handler, err := UIHandler()
	if err != nil {
		t.Fatalf("UIHandler() error = %v", err)
	}
	pages := 0
	if walkErr := fs.WalkDir(sub, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || entry.Name() != "index.html" {
			return walkErr
		}
		want, readErr := fs.ReadFile(sub, name)
		if readErr != nil {
			return readErr
		}
		address := "/" + strings.TrimSuffix(name, "index.html")
		rec := serveUI(t, handler, http.MethodGet, address+"?namespace=team&name=an-id")
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), want) {
			t.Errorf("%s: status = %d, own page = %t", address, rec.Code, bytes.Equal(rec.Body.Bytes(), want))
		}
		if address != "/" {
			if short := serveUI(t, handler, http.MethodGet, strings.TrimSuffix(address, "/")); short.Code != http.StatusMovedPermanently {
				t.Errorf("%s without its last slash: status = %d, want %d", address, short.Code, http.StatusMovedPermanently)
			}
		}
		pages++
		return nil
	}); walkErr != nil {
		t.Fatalf("walk embedded pages: %v", walkErr)
	}
	if pages < 20 {
		t.Fatalf("found %d embedded pages, want the whole console", pages)
	}
}

func TestUIHandlerGzipNegotiation(t *testing.T) {
	handler, err := UIHandler()
	if err != nil {
		t.Fatalf("UIHandler() error = %v", err)
	}
	chunk := findAnEmbeddedStaticChunk(t)

	newReq := func(acceptEncoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, chunk, nil)
		if acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", acceptEncoding)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		return rec
	}

	plain := newReq("")
	if got := plain.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding = %q, want empty without Accept-Encoding", got)
	}

	gzipped := newReq("gzip")
	if got := gzipped.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if gzipped.Body.Len() >= plain.Body.Len() {
		t.Fatalf("gzipped body (%d) not smaller than plain (%d)", gzipped.Body.Len(), plain.Body.Len())
	}
	zr, err := gzip.NewReader(gzipped.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	decompressed, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	if !bytes.Equal(decompressed, plain.Body.Bytes()) {
		t.Fatal("decompressed body differs from plain response")
	}
}

func TestOAuthConsentPageDoesNotSendReferrers(t *testing.T) {
	handler, err := UIHandler()
	if err != nil {
		t.Fatalf("UIHandler() error = %v", err)
	}
	for _, requestPath := range []string{"/mcp/consent", "/mcp/consent/", "/mcp/consent/index.html"} {
		t.Run(requestPath, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, requestPath+"?rid=private", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Fatalf("Referrer-Policy = %q, want no-referrer", got)
			}
			if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}

func TestOnlyTheInsightsPageMayBeFramedBySameOrigin(t *testing.T) {
	handler, err := UIHandler()
	if err != nil {
		t.Fatalf("UIHandler() error = %v", err)
	}
	cases := []struct {
		path      string
		frame     string
		ancestors string
	}{
		{path: "/dashboard/insights/?dashboard=a&embed=b", frame: "SAMEORIGIN", ancestors: "frame-ancestors 'self'"},
		{path: "/dashboard/insights", frame: "SAMEORIGIN", ancestors: "frame-ancestors 'self'"},
		{path: "/dashboard/insights/index.html", frame: "SAMEORIGIN", ancestors: "frame-ancestors 'self'"},
		{path: "/dashboard/", frame: "DENY"},
		{path: "/dashboard/application/", frame: "DENY"},
		{path: "/dashboard/insights-other/", frame: "DENY"},
		{path: "/dashboard/insights/index.txt", frame: "DENY"},
		{path: "/mcp/consent/", frame: "DENY"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if got := rec.Header().Get("X-Frame-Options"); got != tc.frame {
				t.Fatalf("X-Frame-Options = %q, want %q", got, tc.frame)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != tc.ancestors {
				t.Fatalf("Content-Security-Policy = %q, want %q", got, tc.ancestors)
			}
		})
	}
}

func TestEmbeddedDashboardBundleContainsCommandCenter(t *testing.T) {
	sub, err := uiStaticFS()
	if err != nil {
		t.Fatalf("open embedded UI files: %v", err)
	}

	dashboardHTML, err := fs.ReadFile(sub, "dashboard/index.html")
	if err != nil {
		t.Fatalf("read dashboard HTML: %v", err)
	}

	for _, want := range []string{
		// App-shell nav chrome (sidebar.tsx): present on every dashboard
		// route, so these alone only catch a wholly pre-redesign bundle, not
		// a stale or missing overview body.
		"Operations console",
		"Fleet map",
		"Applications",
		// Fix round 2, Finding 2: the nav-chrome strings above are not
		// specific to the overview route at all — they would still pass
		// against a bundle whose overview body was stale or entirely
		// missing. "Loading the operations overview…" is
		// dashboard/page.tsx's Suspense fallback specifically for the
		// overview route (OverviewView's own static JSX, e.g. its
		// "Operations overview" heading, is behind that Suspense boundary
		// and only renders client-side, so it never reaches the static
		// export's index.html) — it does not appear in any other dashboard
		// route's index.html (e.g. dashboard/map or dashboard/applications
		// render their own distinct fallback text), so it is the strongest
		// overview-specific signal actually present in this static bundle.
		"Loading the operations overview",
	} {
		if !strings.Contains(string(dashboardHTML), want) {
			t.Fatalf("dashboard HTML missing %q; rebuild internal/api/uistatic from ui/out", want)
		}
	}
}

func TestEmbeddedDashboardStaticReferencesExist(t *testing.T) {
	sub, err := uiStaticFS()
	if err != nil {
		t.Fatalf("open embedded UI files: %v", err)
	}

	staticRef := regexp.MustCompile(`(?:href|src)="/(_next/static/[^"]+)"`)
	checked := 0
	if walkErr := fs.WalkDir(sub, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || (!strings.HasSuffix(path, ".html") && !strings.HasSuffix(path, ".txt")) {
			return walkErr
		}
		data, readErr := fs.ReadFile(sub, path)
		if readErr != nil {
			return readErr
		}
		for _, match := range staticRef.FindAllSubmatch(data, -1) {
			assetPath := string(match[1])
			if _, statErr := fs.Stat(sub, assetPath); statErr != nil {
				t.Fatalf("%s references missing embedded asset %q: %v", path, assetPath, statErr)
			}
			checked++
		}
		return nil
	}); walkErr != nil {
		t.Fatalf("walk embedded UI files: %v", walkErr)
	}
	if checked == 0 {
		t.Fatal("embedded UI files did not reference any Next static assets")
	}
}
