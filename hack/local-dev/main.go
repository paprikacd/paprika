package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"github.com/NYTimes/gziphandler"
	"github.com/go-logr/logr"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/httpx"
	"github.com/benebsworth/paprika/internal/insights"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/stream"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	localInsightsServiceToken = "paprika-local-dev-insights-service-token-64bytes-minimum-padding" //nolint:gosec // Local-only loopback token.
	localAlertsWebhookSecret  = "paprika-local-dev-alert-webhook-hmac-secret-key"                  //nolint:gosec // Local-only loopback HMAC key.
	localCacheEpochCookie     = "paprika_local_cache_epoch"
	maxConnectMsgBytes        = 10 * 1024 * 1024
)

type localConfig struct {
	listen       string
	assets       string
	stateDir     string
	envtestDir   string
	evalInterval time.Duration
}

func main() {
	cfg := localConfig{}
	flag.StringVar(&cfg.listen, "listen", "127.0.0.1:3100", "HTTP address for Paprika UI + Connect RPC + Insights + Local Lab")
	flag.StringVar(&cfg.assets, "assets", "ui/out", "Path to compiled Next.js UI export directory")
	flag.StringVar(&cfg.stateDir, "state-dir", "/tmp/paprika-local", "Directory for local kubeconfig, Insights store, and execution journal")
	flag.StringVar(&cfg.envtestDir, "envtest-assets", "", "Optional directory containing kube-apiserver/etcd/kubectl binaries")
	flag.DurationVar(&cfg.evalInterval, "eval-interval", 5*time.Second, "Background Insights alert evaluator tick interval")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runLocalEnv(ctx, cfg)
	stop()
	if err != nil {
		slog.Error("paprika local-dev stopped with error", "error", err)
		os.Exit(1)
	}
}

func closeLogged(label string, fn func() error) {
	if err := fn(); err != nil {
		slog.Debug("local-dev cleanup returned error", "component", label, "error", err)
	}
}

func runLocalEnv(ctx context.Context, cfg localConfig) error {
	repoRoot, assetsDir, err := prepareLocalWorkspace(cfg)
	if err != nil {
		return err
	}

	listenURL := "http://" + cfg.listen
	kubeconfigPath := filepath.Join(cfg.stateDir, "kubeconfig")
	simState := newInitialSimState(listenURL, kubeconfigPath)

	// 1. Start live mock telemetry backend (Prometheus, Tempo, Observe Gateway Loki/Pyroscope, Alert Webhook Sink).
	telemetrySrv, err := startLocalTelemetryServer(ctx, simState, newLocalObserveMCPProxy(listenURL))
	if err != nil {
		return fmt.Errorf("start telemetry mock: %w", err)
	}
	defer closeLogged("telemetry", telemetrySrv.Close)

	// 2. Start real private envtest Kubernetes API + etcd wrapped behind Pod-Log streaming proxy.
	cluster, err := startLocalCluster(ctx, repoRoot, cfg.stateDir, cfg.envtestDir, telemetrySrv.ServePodLogs)
	if err != nil {
		return fmt.Errorf("start local k8s cluster: %w", err)
	}
	defer closeLogged("cluster", cluster.Close)

	// 3. Open persistent local Execution Journal store and seed Kubernetes + Fleet Index.
	jStore, fleetIndex, err := seedClusterAndIndex(ctx, cfg.stateDir, cluster, telemetrySrv.url, simState)
	if err != nil {
		return err
	}

	// 4. Start real Paprika Insights server + live Alert Evaluator + seed dashboards/alerts/events.
	insightsURL, insightsClose, err := startLocalInsightsServer(ctx, cfg.stateDir, telemetrySrv.url, cfg.evalInterval)
	if err != nil {
		return fmt.Errorf("start insights server: %w", err)
	}
	defer closeLogged("insights", insightsClose)

	if err = seedInsightsWorkspace(ctx, insightsURL, localInsightsServiceToken); err != nil {
		return fmt.Errorf("seed insights workspace: %w", err)
	}

	// 5. Start WorkflowPlatform worker + live Rollout/Sync/Health simulator.
	simulator, err := startLocalBackgroundWorkers(ctx, cluster, fleetIndex, jStore, simState, insightsURL)
	if err != nil {
		return err
	}

	// 6. Boot real-time activity-driven Stream engine (protobuf K8s + CRD metadata + telemetry).
	streamEng := startLocalStreamEngine(ctx, cluster, telemetrySrv.url, insightsURL, simState)
	simulator.SetStreamEngine(streamEng)

	// 7. Wire HTTP mux and live FleetEvent broker on cfg.listen.
	broker := events.NewBroker(logr.Discard())
	defer broker.Close()
	simulator.SetBroker(broker)

	mux, err := buildLocalHTTPMux(ctx, listenURL, cluster, broker, fleetIndex, jStore, streamEng, simulator, insightsURL, assetsDir)
	if err != nil {
		return err
	}

	return serveLocalHTTP(ctx, cfg.listen, listenURL, cluster.kubeconfig, telemetrySrv.url, insightsURL, mux)
}

func prepareLocalWorkspace(cfg localConfig) (repoRoot, assetsDir string, err error) {
	repoRoot, err = findRepoRoot()
	if err != nil {
		return "", "", err
	}
	assetsDir = cfg.assets
	if !filepath.IsAbs(assetsDir) {
		assetsDir = filepath.Join(repoRoot, assetsDir)
	}
	if _, statErr := os.Stat(filepath.Join(assetsDir, "index.html")); statErr != nil {
		return "", "", fmt.Errorf("UI bundle missing at %s (run `cd ui && npm run build` first): %w", assetsDir, statErr)
	}
	if rmErr := os.RemoveAll(cfg.stateDir); rmErr != nil {
		return "", "", fmt.Errorf("clean local state dir: %w", rmErr)
	}
	if mkErr := os.MkdirAll(cfg.stateDir, 0o750); mkErr != nil {
		return "", "", fmt.Errorf("create local state dir: %w", mkErr)
	}
	return repoRoot, assetsDir, nil
}

func seedClusterAndIndex(
	ctx context.Context,
	stateDir string,
	cluster *localCluster,
	telemetryURL string,
	simState *SimState,
) (*journal.Store, *fleet.Index, error) {
	journalDir := filepath.Join(stateDir, "journal")
	jStore, err := journal.Open(journal.StoreOptions{Dir: journalDir})
	if err != nil {
		return nil, nil, fmt.Errorf("open execution journal: %w", err)
	}
	if seedErr := seedLocalKubernetesCluster(ctx, cluster.ctrlClient, jStore, telemetryURL, simState); seedErr != nil {
		return nil, nil, fmt.Errorf("seed local kubernetes cluster: %w", seedErr)
	}
	fleetIndex := fleet.NewIndex()
	rebuilder := fleet.NewRebuilder(fleetIndex, fleet.NewCacheStore(cluster.ctrlClient, cluster.scheme))
	rebuildRes, err := rebuilder.Rebuild(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("initial fleet index rebuild: %w", err)
	}
	snap, snapErr := fleetIndex.LoadSnapshot()
	if snapErr == nil {
		slog.Info("fleet index hydrated",
			"applications", len(snap.Applications),
			"clusters", len(snap.Clusters),
			"projectionErrors", rebuildRes.ProjectionErrorCount,
		)
	}
	return jStore, fleetIndex, nil
}

func startLocalBackgroundWorkers(
	ctx context.Context,
	cluster *localCluster,
	fleetIndex *fleet.Index,
	jStore *journal.Store,
	simState *SimState,
	insightsURL string,
) (*localSimulator, error) {
	wfWorker, err := workflows.NewRunWorker(&workflows.WorkerConfig{
		Client:       cluster.ctrlClient,
		Journal:      jStore,
		PollInterval: 3 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("init workflow worker: %w", err)
	}
	go wfWorker.Run(ctx)

	simulator := newLocalSimulator(
		cluster.ctrlClient,
		cluster.scheme,
		fleetIndex,
		jStore,
		simState,
		insightsURL,
		localInsightsServiceToken,
	)
	go simulator.Run(ctx)
	return simulator, nil
}

func buildLocalHTTPMux(
	ctx context.Context,
	listenURL string,
	cluster *localCluster,
	broker *events.Broker,
	fleetIndex *fleet.Index,
	jStore *journal.Store,
	streamEng *stream.Engine,
	simulator *localSimulator,
	insightsURL, assetsDir string,
) (*http.ServeMux, error) {
	paprikaSrv := apiserver.NewPaprikaServer(
		cluster.ctrlClient,
		broker,
		apiserver.WithFleetIndex(fleetIndex),
		apiserver.WithK8sClient(cluster.k8sClient),
		apiserver.WithDynamicClient(cluster.dynClient),
		apiserver.WithRESTMapper(cluster.restMapper),
		apiserver.WithExecutionJournal(jStore),
		apiserver.WithStreamEngine(streamEng),
		apiserver.WithLogStreamLimit(64),
		apiserver.WithControlPlaneNamespace("paprika-system"),
	)
	streamBudget := newLocalHTTP1StreamBudget()
	connectOpts := []connect.HandlerOption{
		connect.WithInterceptors(apiserver.K8sErrorInterceptor(), streamBudget),
		connect.WithReadMaxBytes(maxConnectMsgBytes),
	}

	mux := http.NewServeMux()
	apiPath, apiHandler := v1connect.NewPaprikaServiceHandler(paprikaSrv, connectOpts...)
	mux.Handle(apiPath, apiHandler)
	apiserver.WorkflowPlatformMuxRegistrar(paprikaSrv, connectOpts...)(mux)
	apiserver.IntelligenceMuxRegistrar(paprikaSrv, connectOpts...)(mux)
	apiserver.StreamMuxRegistrar(paprikaSrv, connectOpts...)(mux)

	insightsProxy, err := buildLocalInsightsProxy(insightsURL)
	if err != nil {
		return nil, fmt.Errorf("build insights proxy: %w", err)
	}
	mux.Handle("/api/insights", insightsProxy)
	mux.Handle("/api/insights/", insightsProxy)

	mcpBackend := http.NewServeMux()
	mcpBackend.Handle(apiPath, apiHandler)
	apiserver.StreamMuxRegistrar(paprikaSrv, connectOpts...)(mcpBackend)

	if mcpErr := registerLocalMCP(ctx, mux, listenURL, insightsURL, cluster.ctrlClient, mcpBackend); mcpErr != nil {
		return nil, fmt.Errorf("register local MCP servers: %w", mcpErr)
	}

	simulator.RegisterHTTP(mux)
	mux.HandleFunc("/_local-lab/widget.js", serveLocalLabWidget)
	mux.HandleFunc("/auth/config", auth.PublicConfigHandler(auth.Config{}, nil))
	mux.Handle("/events", http.NotFoundHandler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if _, wErr := io.WriteString(w, "ok\n"); wErr != nil {
			slog.Debug("healthz write failed", "error", wErr)
		}
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if _, wErr := io.WriteString(w, "ready\n"); wErr != nil {
			slog.Debug("readyz write failed", "error", wErr)
		}
	})

	uiHandler, err := newInjectedStaticUIHandler(assetsDir)
	if err != nil {
		return nil, fmt.Errorf("init UI static handler: %w", err)
	}
	mux.Handle("/", uiHandler)
	return mux, nil
}

func serveLocalHTTP(
	ctx context.Context,
	listenAddr, listenURL, kubeconfig, telemetryURL, insightsURL string,
	mux http.Handler,
) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listenAddr, err)
	}

	bootEpoch := strconv.FormatInt(time.Now().UnixNano(), 36)
	httpSrv := httpx.WithH2C(&http.Server{
		Addr:              listenAddr,
		Handler:           withLocalHTTP1Marker(withLocalCacheEpoch(bootEpoch, mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	})

	printStartupBanner(listenURL, kubeconfig, telemetryURL, insightsURL)

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpSrv.Serve(ln)
	}()

	select {
	case serveErr := <-errCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("serve local HTTP: %w", serveErr)
		}
		return nil
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if shutErr := httpSrv.Shutdown(shutCtx); shutErr != nil {
			slog.Debug("http server shutdown error", "error", shutErr)
		}
		return nil
	}
}

func startLocalInsightsServer(
	ctx context.Context,
	stateDir, telemetryURL string,
	evalInterval time.Duration,
) (insightsURL string, closeFn func() error, err error) {
	insightsDir := filepath.Join(stateDir, "insights")
	store, err := insights.OpenStore(insightsDir)
	if err != nil {
		return "", nil, fmt.Errorf("open insights store: %w", err)
	}
	if evalInterval < 2*time.Second {
		evalInterval = 5 * time.Second
	}
	cfg := insights.Config{
		Token:            localInsightsServiceToken,
		ObservabilityURL: telemetryURL,
		Providers: []insights.ProviderConfig{
			{ID: "prometheus-local", Name: "Prometheus (Local Mock K8s)", Type: "prometheus", URL: telemetryURL, MinStepSeconds: 15},
			{ID: "tempo-local", Name: "Tempo Traces (Local Mock K8s)", Type: "tempo", URL: telemetryURL},
		},
		Alerting: &insights.AlertingConfig{
			EvalInterval:  evalInterval,
			WebhookURL:    telemetryURL + "/local-webhook/alerts",
			WebhookSecret: localAlertsWebhookSecret,
		},
	}
	srv, err := insights.NewServer(cfg, store) //nolint:contextcheck // insights.NewServer does not accept a context.
	if err != nil {
		return "", nil, fmt.Errorf("init insights server: %w", err)
	}
	srv.StartAlertEvaluator(ctx)

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("listen insights server: %w", err)
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if srvErr := httpSrv.Serve(ln); srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
			slog.Warn("local insights server stopped", "error", srvErr)
		}
	}()
	closeFn = func() error {
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if shutErr := httpSrv.Shutdown(shutCtx); shutErr != nil {
			return fmt.Errorf("shutdown insights server: %w", shutErr)
		}
		return nil
	}
	return "http://" + ln.Addr().String(), closeFn, nil
}

func buildLocalInsightsProxy(insightsURL string) (http.Handler, error) {
	target, err := url.Parse(insightsURL)
	if err != nil {
		return nil, fmt.Errorf("parse insights URL: %w", err)
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = "/api" + strings.TrimPrefix(pr.In.URL.Path, "/api/insights")
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Set("Authorization", "Bearer "+localInsightsServiceToken)
			pr.Out.Header.Set("X-Paprika-Observe-Token", "paprika-local-observe-token")
			if pr.Out.Header.Get("X-Insights-Revision-Author") == "" {
				pr.Out.Header.Set("X-Insights-Revision-Author", "local-operator")
			}
		},
	}
	return rp, nil
}

func newInjectedStaticUIHandler(assetsDir string) (http.Handler, error) {
	abs, err := filepath.Abs(assetsDir)
	if err != nil {
		return nil, fmt.Errorf("resolve assets dir: %w", err)
	}
	assets := os.DirFS(abs)
	const widgetTag = `<script src="/_local-lab/widget.js" defer></script>`

	return gziphandler.GzipHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		cleaned := cleanLocalRequestPath(r.URL.Path)
		// Local-dev runs with interactive auth disabled; redirect root and /login
		// directly into the dashboard so operators never hit the login dead-end.
		if isLocalEntryRedirectPath(cleaned) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			http.Redirect(w, r, safeLocalReturnTo(r.URL.Query().Get("return_to")), http.StatusFound) //nolint:gosec // safeLocalReturnTo restricts redirect targets to same-origin /dashboard/ paths.
			return
		}
		assetPath, ok := resolveUIExportAsset(assets, cleaned)
		if !ok {
			serveLocalNotFound(w, r, assets, widgetTag)
			return
		}
		if strings.HasSuffix(assetPath, ".html") {
			if !serveInjectedHTML(w, r, assets, assetPath, widgetTag, http.StatusOK) {
				http.NotFound(w, r)
			}
			return
		}
		w.Header().Set("Cache-Control", staticAssetCacheControl(assetPath))
		http.ServeFileFS(w, r, assets, assetPath) //nolint:gosec // assetPath is validated against os.DirFS via resolveUIExportAsset.
	})), nil
}

func cleanLocalRequestPath(rawPath string) string {
	cleaned := strings.TrimPrefix(path.Clean("/"+rawPath), "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}

func isLocalEntryRedirectPath(cleaned string) bool {
	return cleaned == "" || cleaned == "index.html" || cleaned == "login" || cleaned == "login/index.html"
}

func safeLocalReturnTo(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "/dashboard/") || strings.HasPrefix(trimmed, "//") || strings.ContainsAny(trimmed, "\\\r\n") {
		return "/dashboard/"
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(path.Clean(u.Path), "/dashboard") {
		return "/dashboard/"
	}
	return trimmed
}

const localHeadCacheGuardTag = `<script data-paprika-local-rsc-guard>(function(){var f=window.fetch;if(typeof f==="function"){window.fetch=function(i,n){try{var u=new URL(typeof i==="string"?i:i instanceof URL?i.href:i&&i.url||"",location.href);if(u.origin===location.origin&&u.pathname.endsWith(".txt")){var o=Object.assign({},n||{},{cache:"reload"});return f.call(this,i,o)}}catch(e){}return f.apply(this,arguments)}}function recover(){try{var k="paprika_local_chunk_reload",now=Date.now(),prev=Number(sessionStorage.getItem(k)||"0");if(now-prev<10000)return;sessionStorage.setItem(k,String(now));location.reload()}catch(e){}}window.addEventListener("error",function(e){var t=e&&e.target,m=e&&e.message||"";if((t&&t.tagName==="SCRIPT"&&String(t.src||"").indexOf("/_next/static/")!==-1)||/ChunkLoadError|Failed to load chunk|Loading chunk/i.test(m))recover()},true);window.addEventListener("unhandledrejection",function(e){var r=e&&e.reason,m=typeof r==="string"?r:(r&&r.message)||"";if(/ChunkLoadError|Failed to load chunk|Loading chunk/i.test(m))recover()})})()</script>`

// withLocalCacheEpoch sends Clear-Site-Data: "cache" once per server boot ONLY
// when a returning browser presents an outdated boot-epoch cookie, avoiding a
// ~2s Chromium disk-cache purge stall on fresh cookieless sessions and subresources.
func withLocalCacheEpoch(bootEpoch string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLocalDocumentCacheCheckPath(r) {
			c, err := r.Cookie(localCacheEpochCookie)
			if err == nil && c.Value != bootEpoch {
				w.Header().Set("Clear-Site-Data", `"cache"`)
			}
			if err != nil || c.Value != bootEpoch {
				http.SetCookie(w, &http.Cookie{ //nolint:gosec // Loopback HTTP cache-epoch marker; Secure cannot be set on plaintext http://127.0.0.1.
					Name:     localCacheEpochCookie,
					Value:    bootEpoch,
					Path:     "/",
					HttpOnly: true,
					SameSite: http.SameSiteLaxMode,
				})
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalDocumentCacheCheckPath(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/_next/static/") ||
		strings.HasPrefix(p, "/brand/") ||
		strings.HasPrefix(p, "/_local-lab/") ||
		strings.HasPrefix(p, "/api/") ||
		strings.HasPrefix(p, "/auth/") ||
		strings.HasPrefix(p, "/paprika.") {
		return false
	}
	return true
}

func serveInjectedHTML(w http.ResponseWriter, r *http.Request, assets fs.FS, assetPath, widgetTag string, status int) bool {
	data, err := fs.ReadFile(assets, assetPath)
	if err != nil {
		return false
	}
	injected := injectLocalHTMLShims(data, localHeadCacheGuardTag, widgetTag)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		if _, wErr := w.Write(injected); wErr != nil { //nolint:gosec // Serves static local-dev HTML with trusted local widget tag.
			slog.Debug("write injected html failed", "asset", assetPath, "error", wErr)
		}
	}
	return true
}

func serveLocalNotFound(w http.ResponseWriter, r *http.Request, assets fs.FS, widgetTag string) {
	if strings.HasPrefix(cleanLocalRequestPath(r.URL.Path), "_next/static/") {
		w.Header().Set("Clear-Site-Data", `"cache"`)
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		slog.Warn("local-dev missing static chunk; requesting browser cache clear", "path", r.URL.Path)
		http.NotFound(w, r)
		return
	}
	if isRegularExportFile(assets, "404.html") && serveInjectedHTML(w, r, assets, "404.html", widgetTag, http.StatusNotFound) {
		return
	}
	http.NotFound(w, r)
}

func staticAssetCacheControl(assetPath string) string {
	if strings.HasPrefix(assetPath, "_next/static/") {
		return "public, max-age=31536000, immutable"
	}
	// Next.js RSC route payloads (__next.*.txt, index.txt) and unversioned
	// assets change on every rebuild; never mark them immutable or client-side
	// <Link> navigation stalls on stale chunk references.
	return "no-cache, no-store, must-revalidate"
}

func resolveUIExportAsset(assets fs.FS, requestPath string) (string, bool) {
	if requestPath == "" {
		return "index.html", true
	}
	if isRegularExportFile(assets, requestPath) {
		return requestPath, true
	}
	if path.Ext(requestPath) == "" {
		for _, candidate := range []string{requestPath + ".html", path.Join(requestPath, "index.html")} {
			if isRegularExportFile(assets, candidate) {
				return candidate, true
			}
		}
	}
	return "", false
}

func isRegularExportFile(assets fs.FS, name string) bool {
	info, err := fs.Stat(assets, name)
	return err == nil && info.Mode().IsRegular()
}

func injectLocalHTMLShims(html []byte, headTag, bodyTag string) []byte {
	withHead := injectLocalHeadScript(html, headTag)
	return injectLocalLabScript(withHead, bodyTag)
}

func injectLocalHeadScript(html []byte, scriptTag string) []byte {
	idx := bytes.Index(html, []byte("<head>"))
	if idx < 0 {
		return html
	}
	pos := idx + len("<head>")
	out := make([]byte, 0, len(html)+len(scriptTag))
	out = append(out, html[:pos]...)
	out = append(out, []byte(scriptTag)...)
	out = append(out, html[pos:]...)
	return out
}

func injectLocalLabScript(html []byte, scriptTag string) []byte {
	idx := bytes.LastIndex(html, []byte("</body>"))
	if idx < 0 {
		return append(append([]byte(nil), html...), []byte(scriptTag)...)
	}
	out := make([]byte, 0, len(html)+len(scriptTag))
	out = append(out, html[:idx]...)
	out = append(out, []byte(scriptTag)...)
	out = append(out, html[idx:]...)
	return out
}

func findRepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not find paprika repository root (go.mod)")
		}
		dir = parent
	}
}

func printStartupBanner(listenURL, kubeconfig, telemetryURL, insightsURL string) {
	fmt.Printf(`
========================================================================
🌶️  PAPRIKA LOCAL MOCK K8S + TELEMETRY + ROLLOUT + MCP LAB IS READY
========================================================================
  Console URL:      %s/dashboard/
  Live Stream:      %s/dashboard/stream/
  Tracing RCA Demo: %s/dashboard/insights/?dashboard=tracing-alert-correlation
  Alerts Console:   %s/dashboard/insights/?panel=alerts
  Events & Correl.: %s/dashboard/insights/?panel=events
  Health & Alerts:  %s/dashboard/application/?namespace=commerce&name=checkout-api&tab=health
  Resources / Logs: %s/dashboard/application/?namespace=commerce&name=checkout-api&tab=resources
  Insights Board:   %s/dashboard/insights/?dashboard=checkout-api-overview
  Observability GW: %s/dashboard/observability/
  Rollouts Board:   %s/dashboard/rollouts/
  Intelligence:     %s/dashboard/pipelines/intelligence/
  Clusters:         %s/dashboard/clusters/

  Fleet MCP:        %s/mcp
  Observe/Insights: %s/observe/mcp
  Observe REST API: %s/observe/api/providers  (usage, catalog, query, explore)
  Insights REST:    %s/api/insights/alert-rules  (instances, events, dashboards)
  Local Kubeconfig: %s
  Try kubectl:      kubectl --kubeconfig %s get applications,rollouts,pods,events -A
  Try pod logs:     kubectl --kubeconfig %s logs -n commerce checkout-api-canary-6d9a2e1f8-z8q1 -c checkout -f
  Internal Svc:     telemetry=%s  insights=%s
  Floating Drawer:  Click "🌶️ Local Lab" (bottom-right) to trigger rollouts & scenarios!
========================================================================
`, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, listenURL, kubeconfig, kubeconfig, kubeconfig, telemetryURL, insightsURL)
}
