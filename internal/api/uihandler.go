package apiserver

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/NYTimes/gziphandler"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

func cleanUIPath(p string) string {
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		p = "."
	}
	return p
}

// framableUIPath reports whether a request path is the Insights page. Application pages show one of its widgets in
// an iframe (the embed mode), so this page alone may be framed, and only by the same origin.
func framableUIPath(requestPath string) bool {
	p := cleanUIPath(requestPath)
	return p == "dashboard/insights" || p == "dashboard/insights/index.html"
}

func isUIHTMLRequest(sub fs.FS, requestPath string, info fs.FileInfo) bool {
	if requestPath == "/" || strings.HasSuffix(requestPath, ".html") {
		return true
	}
	if info.IsDir() {
		_, err := fs.Stat(sub, path.Join(cleanUIPath(requestPath), "index.html"))
		return err == nil
	}
	return false
}

// uiHas reports whether an address has a page or a file. Every page is a file in the export, and ids and names travel
// in the query, so everything the console links to has one. A folder with no page of its own, such as /auth/, has none:
// the file server would list what is in it.
func uiHas(sub fs.FS, requestPath string) bool {
	info, err := fs.Stat(sub, cleanUIPath(requestPath))
	return err == nil && (!info.IsDir() || isUIHTMLRequest(sub, requestPath, info))
}

// serveNoSuchPage answers an address the console has no page or file for. The page is the export's own 404.html; a
// bundle without one, such as the stub a fast image build makes, gets the plain answer.
func serveNoSuchPage(w http.ResponseWriter, r *http.Request, page []byte) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	if len(page) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if _, err := w.Write(page); err != nil {
		log.FromContext(r.Context()).Error(err, "Failed to write the no such page answer")
	}
}

// UIHandler returns an HTTP handler that serves the static UI assets, and the console's own page for an address that
// has none.
func UIHandler() (http.Handler, error) {
	sub, err := uiStaticFS()
	if err != nil {
		return nil, fmt.Errorf("open embedded UI files: %w", err)
	}
	return uiHandlerFor(sub)
}

//nolint:cyclop // request routing has several small branches.
func uiHandlerFor(sub fs.FS) (http.Handler, error) {
	fileServer := http.FileServer(http.FS(sub))
	indexPath, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		return nil, fmt.Errorf("read embedded index.html: %w", err)
	}
	noSuchPage, err := fs.ReadFile(sub, "404.html")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read embedded 404.html: %w", err)
	}

	// Compress responses when the client accepts gzip: the embedded bundles
	// are served raw and the JS chunks lose ~70% on the wire. Handlers that
	// set their own Content-Encoding (promhttp on /metrics, the Connect
	// passthrough) pass through untouched.
	return gziphandler.GzipHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if framableUIPath(r.URL.Path) {
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
		}
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if cleanUIPath(r.URL.Path) == "mcp/consent" || strings.HasPrefix(r.URL.Path, "/mcp/consent/") {
			// The consent request and approval screen hand off to an OAuth
			// client on another origin. Keep this authorization page private.
			w.Header().Set("Referrer-Policy", "no-referrer")
		}

		if strings.HasPrefix(r.URL.Path, "/paprika.v1.PaprikaService/") ||
			r.URL.Path == "/healthz" ||
			r.URL.Path == "/readyz" {
			http.DefaultServeMux.ServeHTTP(w, r)
			return
		}

		if r.URL.Path == "/metrics" {
			promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{
				ErrorHandling: promhttp.HTTPErrorOnError,
			}).ServeHTTP(w, r)
			return
		}

		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !uiHas(sub, r.URL.Path) {
			serveNoSuchPage(w, r, noSuchPage)
			return
		}

		f, err := sub.Open(cleanUIPath(r.URL.Path))
		if err != nil {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			if _, err := w.Write(indexPath); err != nil {
				log.FromContext(r.Context()).Error(err, "Failed to write index fallback")
			}
			return
		}
		info, statErr := f.Stat()
		f.Close() //nolint:errcheck,gosec // safe to ignore close error

		if statErr == nil && isUIHTMLRequest(sub, r.URL.Path, info) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		} else if strings.HasPrefix(r.URL.Path, "/_next/static/") || strings.HasPrefix(r.URL.Path, "/kubernetes/70a4bb2d8cc3/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// Next route payloads (.txt) and unversioned assets can change on deployment.
			w.Header().Set("Cache-Control", "no-cache")
		}

		fileServer.ServeHTTP(w, r)
	})), nil
}
