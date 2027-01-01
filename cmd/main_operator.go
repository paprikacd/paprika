/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
	"github.com/go-logr/logr"
	"github.com/go-logr/zapr"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/bridges/otelzap"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	gozap "go.uber.org/zap"
	gozapcore "go.uber.org/zap/zapcore"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	crcache "sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	crzap "sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/controller/bootstrap"
	controller "github.com/benebsworth/paprika/internal/controller/pipelines"
	"github.com/benebsworth/paprika/internal/coordinator"
	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/httpx"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/kube"
	"github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/observability"
	"github.com/benebsworth/paprika/internal/ratelimit"
	"github.com/benebsworth/paprika/internal/satellitecontrol"
	"github.com/benebsworth/paprika/internal/sharding"
	"github.com/benebsworth/paprika/internal/stream"
	webhookreceiver "github.com/benebsworth/paprika/internal/webhook/receiver"
)

// operatorCache is the cache surface the operator dependency container needs:
// manifest rendering reads and writes, and shutdown closes the backend.
type operatorCache interface {
	cache.Getter
	cache.Setter
	cache.Closer
}

type operatorDependencies struct {
	cache               operatorCache
	telemetry           *observability.Telemetry
	shardFilter         *sharding.Filter
	broker              *events.Broker
	repoServerAddr      string
	coordinator         *coordinator.Coordinator
	fleetReader         fleet.Reader
	executionJournal    *journal.Store
	pipelineRunRecorder journal.PipelineRunRecorder
	streamEngine        *stream.Engine
	// satelliteTasks is what the release controller dispatches through: the
	// local hub in a single-process deployment, or a dispatcher pointed at the
	// API server's internal listener when the links live in another pod.
	satelliteTasks controller.SatelliteTaskDispatcher
	// satelliteHub tracks live satellite links. It is created in operator mode
	// because the same process both serves the link and dispatches work down it;
	// split mode has the link but no dispatcher in the API pod.
	satelliteHub *satellitecontrol.Hub
}

// bridgeZapWithOTel tees raw's zap core with an otelzap core that forwards
// records to the OTel Logs signal via telemetry's LoggerProvider. When telemetry
// is disabled (or has no LoggerProvider) it returns raw unchanged so there is no
// bridging overhead. The returned logger is functionally identical to the input —
// only an additional OTel-Logs-bridged core is appended via zapcore.NewTee.
func bridgeZapWithOTel(raw *gozap.Logger, telemetry *observability.Telemetry) *gozap.Logger {
	if telemetry == nil || !telemetry.IsTracingEnabled() {
		return raw
	}
	lp := telemetry.LoggerProvider()
	if lp == nil {
		return raw
	}
	return gozap.New(gozapcore.NewTee(
		raw.Core(),
		otelzap.NewCore("paprika", otelzap.WithLoggerProvider(lp)),
	))
}

func buildOperatorDependencies(ctx context.Context, cfg *cliConfig, setupLog logr.Logger) (*operatorDependencies, error) {
	c, err := newCacheFromConfig(ctx, cfg.cacheConfig(), setupLog)
	if err != nil {
		return nil, fmt.Errorf("create cache: %w", err)
	}

	telemetry := observability.NewTelemetry(ctx, observability.ConfigFromEnv())
	if telemetry.IsTracingEnabled() {
		setupLog.Info("OpenTelemetry tracing enabled")
		// Bridge zap logs to the OTel Logs signal (otelzap) so every record is
		// forwarded to the configured OTLP backend alongside traces/metrics.
		// The bridge is only wired when tracing is enabled; otherwise the global
		// LoggerProvider is a no-op and bridging would add overhead for nothing.
		raw := crzap.NewRaw(crzap.UseFlagOptions(&cfg.ZapOptions))
		ctrl.SetLogger(zapr.NewLogger(bridgeZapWithOTel(raw, telemetry)))
	}

	shardFilter := cfg.shardFilter()
	if shardFilter.Enabled() {
		setupLog.Info("Controller sharding enabled", "shard", shardFilter.ShardID(), "total", shardFilter.TotalShards())
	}

	broker, err := newBrokerFromConfig(ctx, cfg.cacheConfig(), setupLog)
	if err != nil {
		return nil, fmt.Errorf("create event broker: %w", err)
	}

	return &operatorDependencies{
		cache:          c,
		telemetry:      telemetry,
		shardFilter:    shardFilter,
		broker:         broker,
		repoServerAddr: cfg.RepoServerAddr,
	}, nil
}

// buildOperatorExecutionJournal selects either the local single-writer journal
// store (monolith mode via --execution-journal-dir, optionally mirrored to a
// Kubernetes ConfigMap via --execution-journal-k8s-configmap) or the
// authenticated remote journal recorder pointed at the API server's internal
// listener (split mode via --execution-journal-url + --execution-journal-token-file).
func buildOperatorExecutionJournal(ctx context.Context, cfg *cliConfig, k8sClient kubernetes.Interface) (*journal.Store, journal.PipelineRunRecorder, error) {
	if err := validateExecutionJournalConfig(cfg); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(cfg.ExecutionJournalDir) != "" {
		store, err := openLocalExecutionJournal(ctx, cfg, k8sClient)
		if err != nil {
			return nil, nil, err
		}
		return store, store, nil
	}
	if remoteURL := strings.TrimSpace(cfg.ExecutionJournalURL); remoteURL != "" {
		token, err := readComponentToken(strings.TrimSpace(cfg.ExecutionJournalTokenFile))
		if err != nil {
			return nil, nil, err
		}
		if token == "" {
			return nil, nil, errors.New("--execution-journal-url requires a non-empty --execution-journal-token-file")
		}
		remote, err := journal.NewRemoteRecorder(remoteURL, token)
		if err != nil {
			return nil, nil, fmt.Errorf("configure remote execution journal recorder: %w", err)
		}
		return nil, remote, nil
	}
	return nil, nil, nil
}

func closeOperatorDependencies(ctx context.Context, deps *operatorDependencies, setupLog logr.Logger) {
	if deps == nil {
		return
	}
	deps.broker.Close()
	if deps.telemetry != nil {
		if shutdownErr := deps.telemetry.Shutdown(ctx); shutdownErr != nil {
			setupLog.Error(shutdownErr, "Failed to shutdown tracing")
		}
	}
	if closeErr := deps.cache.Close(); closeErr != nil {
		setupLog.Error(closeErr, "Failed to close cache")
	}
}

type operatorGovernance struct {
	authCfg          auth.Config
	authz            auth.Authorizer
	k8sClient        kubernetes.Interface
	projectValidator *governance.ProjectValidator
	policyEvaluator  *governance.PolicyEvaluator
	rateLimiter      *ratelimit.ControllerRateLimit
	// capacityProviders is one registry for the whole process: the admission
	// webhook resolves a CapacityProvider's spec.provider against the same set
	// of implementations the API server later reads through, so a provider
	// admission accepts is one this build can actually serve.
	capacityProviders *dataprovider.Registry
}

// newSatelliteTaskDispatcher picks where satellite work is dispatched from.
//
// In a single-process deployment the hub is here, and dispatching through it is
// a channel send. Split mode puts the links in the API server's pod, so this
// process asks that pod instead; the local hub it still creates is empty by
// construction, and leaving the reconciler pointed at it would make every agent
// apply fall back to an inbound endpoint a satellite-only cluster does not have.
func newSatelliteTaskDispatcher(cfg *cliConfig, hub *satellitecontrol.Hub) (controller.SatelliteTaskDispatcher, error) {
	if cfg.SatelliteDispatchAddr == "" {
		return hub, nil
	}
	token, err := readComponentToken(cfg.SatelliteDispatchTokenFile)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("--satellite-dispatch-addr requires --satellite-dispatch-token-file")
	}
	return satellitecontrol.NewRemoteDispatcher(cfg.SatelliteDispatchAddr, token), nil
}

// readComponentToken reads a bearer token a component shares with another.
// An empty path yields an empty token; callers decide whether that is allowed.
func readComponentToken(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the path comes from this process's own flag.
	if err != nil {
		return "", fmt.Errorf("read component token %s: %w", path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

//nolint:cyclop // startup branches on deployment shape, not on business logic.
func runOperatorMode(ctx context.Context, cfg *cliConfig, scheme *runtime.Scheme, setupLog logr.Logger) error {
	opCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	deps, err := buildOperatorDependencies(opCtx, cfg, setupLog)
	if err != nil {
		return fmt.Errorf("build operator dependencies: %w", err)
	}
	defer closeOperatorDependencies(opCtx, deps, setupLog)

	mgr, fleetReader, err := buildOperatorManagerAndFleetRuntime(opCtx, cfg, scheme, setupLog)
	if err != nil {
		return err
	}
	deps.fleetReader = fleetReader

	if coordErr := startCoordinatorIfMode(opCtx, cfg, deps, mgr, setupLog); coordErr != nil {
		return fmt.Errorf("start coordinator: %w", coordErr)
	}

	if err = registerDefaultProjectBootstrap(mgr, cfg.OperatorNamespace); err != nil {
		return fmt.Errorf("register default project bootstrap: %w", err)
	}

	gov, err := newOperatorGovernance(mgr, cfg, setupLog)
	if err != nil {
		return fmt.Errorf("build operator governance: %w", err)
	}
	stopReport, err := keepAccessReport(opCtx, cfg, &gov.authCfg, mgr.GetClient())
	if err != nil {
		return err
	}
	defer stopReport()

	executionJournal, pipelineRunRecorder, err := buildOperatorExecutionJournal(opCtx, cfg, gov.k8sClient)
	if err != nil {
		return err
	}
	deps.executionJournal = executionJournal
	deps.pipelineRunRecorder = pipelineRunRecorder

	deps.satelliteHub = newInstrumentedHub()
	satelliteTasks, err := newSatelliteTaskDispatcher(cfg, deps.satelliteHub)
	if err != nil {
		return err
	}
	deps.satelliteTasks = satelliteTasks
	deps.streamEngine = startRuntimeStreamEngine(opCtx, mgr.GetConfig(), setupLog)

	if err = setupOperatorControllers(opCtx, mgr, gov.k8sClient, cfg.OperatorNamespace, deps, gov.projectValidator, gov.policyEvaluator, gov.rateLimiter, cfg.tuning(), cfg.EnableWebhooks, gov.capacityProviders); err != nil {
		return fmt.Errorf("setup operator controllers: %w", err)
	}

	if operatorConsoleEnabled(cfg.UIAddr) {
		if err := startOperatorUIServer(opCtx, mgr, cfg, gov.k8sClient, gov.authCfg, gov.projectValidator, gov.policyEvaluator, gov.authz, deps.broker, deps.fleetReader, deps.executionJournal, cfg.AuditLogEnabled, gov.capacityProviders, deps.satelliteHub, deps.streamEngine, setupLog); err != nil {
			return fmt.Errorf("start UI server: %w", err)
		}
	} else {
		setupLog.Info("Operator console disabled", "reason", "--ui-bind-address is empty; the api-server serves the console, API, satellite link and token exchange in split mode")
	}
	// The internal listener follows the hub, not the mode: a single-process
	// deployment that is asked to serve component-to-component routes serves
	// them, and split mode's API server does the same from api mode.
	if err := startInternalDispatchServer(opCtx, cfg, deps.satelliteHub, deps.executionJournal, setupLog); err != nil {
		return err
	}

	if operatorInlineWebhookEnabled(cfg.InlineWebhookAddr) {
		if err := startInlineWebhookServer(opCtx, mgr.GetClient(), cfg.InlineWebhookAddr, cfg.WebhookSecret, setupLog); err != nil {
			return fmt.Errorf("start inline webhook server: %w", err)
		}
	} else {
		setupLog.Info("Inline webhook receiver disabled", "reason", "--inline-webhook-bind-address is empty; /webhook is served by the webhook-receiver deployment in split mode")
	}

	registerGauges(setupLog, mgr.GetClient())

	setupLog.Info("Starting manager")
	if err := mgr.Start(opCtx); err != nil {
		return fmt.Errorf("failed to run manager: %w", err)
	}
	return nil
}

func buildOperatorManagerAndFleetRuntime(
	ctx context.Context,
	cfg *cliConfig,
	scheme *runtime.Scheme,
	setupLog logr.Logger,
) (ctrl.Manager, fleet.Reader, error) {
	mgr, err := buildOperatorManagerAndServer(cfg, scheme, setupLog)
	if err != nil {
		return nil, nil, fmt.Errorf("build operator manager and server: %w", err)
	}

	fleetIndex := fleet.NewIndex()
	fleetStore := fleet.NewCacheStore(mgr.GetCache(), scheme)
	fleetRuntime, err := fleet.NewRuntime(mgr.GetCache(), fleetStore, fleetIndex)
	if err != nil {
		return nil, nil, fmt.Errorf("build fleet index runtime: %w", err)
	}
	if err = fleetRuntime.Register(ctx); err != nil {
		return nil, nil, fmt.Errorf("register fleet index informers: %w", err)
	}
	if err = mgr.Add(fleetRuntime); err != nil {
		return nil, nil, fmt.Errorf("register fleet index runtime: %w", err)
	}
	satelliteSource, err := fleet.NewClusterSatelliteSource(ctx, mgr.GetCache())
	if err != nil {
		return nil, nil, fmt.Errorf("build satellite fleet source: %w", err)
	}
	fleetReader, err := fleet.NewSatelliteReader(fleetRuntime.Reader(), satelliteSource)
	if err != nil {
		return nil, nil, fmt.Errorf("build combined fleet reader: %w", err)
	}
	return mgr, fleetReader, nil
}

func registerGauges(setupLog logr.Logger, c client.Client) {
	if err := metrics.RegisterKubernetesGaugeCallbacks(c); err != nil {
		setupLog.Error(err, "Failed to register kubernetes gauge callbacks")
	}
}

func startCoordinatorIfMode(ctx context.Context, cfg *cliConfig, deps *operatorDependencies, mgr ctrl.Manager, setupLog logr.Logger) error {
	if !cfg.CoordinatorMode {
		return nil
	}
	redisAddr := cfg.CacheRedisAddr
	redisPassword := cfg.CacheRedisPassword
	redisDB := cfg.CacheRedisDB

	client := redis.NewClient(&redis.Options{
		Addr:     redisAddr,
		Password: redisPassword,
		DB:       redisDB,
	})
	podName := cfg.ShardIDSource
	if podName == "" {
		var hostErr error
		podName, hostErr = os.Hostname()
		if hostErr != nil {
			return fmt.Errorf("cannot determine pod identity: %w", hostErr)
		}
	}

	c := coordinator.NewCoordinator(client, podName,
		coordinator.WithHeartbeatInterval(cfg.CoordinatorHeartbeat),
		coordinator.WithHeartbeatTTL(cfg.CoordinatorTTL),
	)
	if err := c.Join(ctx); err != nil {
		return fmt.Errorf("coordinator join: %w", err)
	}
	deps.shardFilter.SetMatcher(coordinator.NewRingShardFilter(c.Ring(), podName))
	deps.coordinator = c

	go func() {
		for range c.Events() {
			deps.shardFilter.SetMatcher(coordinator.NewRingShardFilter(c.Ring(), podName))
		}
	}()

	setupLog.Info("Coordinator started",
		"pod", podName,
		"redis", redisAddr,
		"heartbeat", cfg.CoordinatorHeartbeat,
		"ttl", cfg.CoordinatorTTL,
	)
	return nil
}

func buildOperatorManagerAndServer(cfg *cliConfig, scheme *runtime.Scheme, setupLog logr.Logger) (ctrl.Manager, error) {
	tlsOpts := buildOperatorTLSOptions(cfg.EnableHTTP2, setupLog)
	webhookServer := buildOperatorWebhookServer(tlsOpts, cfg.WebhookCertPath, cfg.WebhookCertName, cfg.WebhookCertKey, setupLog)
	metricsServerOptions := buildOperatorMetricsOptions(tlsOpts, cfg.MetricsAddr, cfg.MetricsCertPath, cfg.MetricsCertName, cfg.MetricsCertKey, cfg.SecureMetrics, setupLog)
	return buildOperatorManager(cfg, scheme, &metricsServerOptions, webhookServer)
}

func newOperatorGovernance(mgr ctrl.Manager, cfg *cliConfig, setupLog logr.Logger) (operatorGovernance, error) {
	authCfg, err := authConfigFrom(cfg)
	if err != nil {
		return operatorGovernance{}, err
	}

	resolver := governance.NewProjectResolver(mgr.GetClient())
	projectValidator := governance.NewProjectValidator(resolver, governance.NewClusterResolver(mgr.GetClient()), mgr.GetRESTMapper())
	if cfg.protectsAccess() {
		projectValidator.ProtectAccess()
	}
	policyEvaluator := governance.NewPolicyEvaluator(mgr.GetClient())

	authz, err := buildOperatorAuthorizer(authCfg, mgr.GetCache())
	if err != nil {
		return operatorGovernance{}, fmt.Errorf("build operator authorizer: %w", err)
	}

	mgrCfg := mgr.GetConfig()
	// A typed clientset only ever handles built-in kinds, so it can speak
	// protobuf in both directions. Build from a copy: mgrCfg is the manager's
	// shared config, and every client derived from it later would inherit a
	// mutation made here.
	k8sClient, err := kubernetes.NewForConfig(kube.WithProtobufBothWays(mgrCfg))
	if err != nil {
		return operatorGovernance{}, fmt.Errorf("failed to create kubernetes clientset: %w", err)
	}

	rateLimiter := ratelimit.NewControllerRateLimitWithRates(
		cfg.ReconcileGlobalRate, cfg.ReconcileGlobalBurst,
		cfg.ReconcileAppRate, cfg.ReconcileAppBurst)
	if rateLimiter == nil {
		setupLog.Info("Reconcile rate limiting disabled", "reconcileGlobalRate", cfg.ReconcileGlobalRate)
	} else {
		setupLog.Info("Rate limiting enabled",
			"globalRate", cfg.ReconcileGlobalRate, "globalBurst", cfg.ReconcileGlobalBurst,
			"perAppRate", cfg.ReconcileAppRate, "perAppBurst", cfg.ReconcileAppBurst)
	}

	capacityProviders, err := buildCapacityRegistry(mgr.GetClient())
	if err != nil {
		return operatorGovernance{}, fmt.Errorf("build capacity provider registry: %w", err)
	}

	return operatorGovernance{
		authCfg:           authCfg,
		authz:             authz,
		k8sClient:         k8sClient,
		projectValidator:  projectValidator,
		policyEvaluator:   policyEvaluator,
		rateLimiter:       rateLimiter,
		capacityProviders: capacityProviders,
	}, nil
}

func buildOperatorManager(cfg *cliConfig, scheme *runtime.Scheme, metricsOpts *metricsserver.Options, webhookSrv webhook.Server) (ctrl.Manager, error) {
	restCfg := negotiateProtobuf(ctrl.GetConfigOrDie())
	restCfg.QPS = 50
	restCfg.Burst = 100

	leaderElect := cfg.EnableLeaderElection
	if cfg.CoordinatorMode {
		leaderElect = false
	}

	mgr, err := ctrl.NewManager(restCfg, ctrl.Options{
		Scheme:                 scheme,
		Metrics:                *metricsOpts,
		WebhookServer:          webhookSrv,
		HealthProbeBindAddress: cfg.ProbeAddr,
		PprofBindAddress:       cfg.PprofAddr,
		LeaderElection:         leaderElect,
		LeaderElectionID:       "paprika-operator.paprika.io",
		Cache: crcache.Options{
			SyncPeriod:       ptr.To(cfg.CacheResyncPeriod),
			DefaultTransform: crcache.TransformStripManagedFields(),
		},
		Client: client.Options{
			Cache: &client.CacheOptions{
				// Controllers read Secrets (kubeconfig refs, repository
				// basic auth) and ConfigMaps (artifact refs, inline manifest
				// snapshots) through the delegating client; without DisableFor
				// the first keyed read lazily starts a cluster-wide informer,
				// caching every Secret and ConfigMap (including large Insights
				// dashboards) in RAM. ReleaseReconciler watches owned ConfigMaps
				// with builder.OnlyMetadata so Data/BinaryData is never cached.
				DisableFor: []client.Object{&corev1.Secret{}, &corev1.ConfigMap{}},
			},
		},
		Controller: config.Controller{
			CacheSyncTimeout: cfg.CacheSyncTimeout,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to start manager: %w", err)
	}
	return mgr, nil
}

func buildOperatorAuthorizer(cfg auth.Config, c client.Reader) (auth.Authorizer, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	authz, err := auth.BuildAuthorizer(cfg, c)
	if err != nil {
		return nil, fmt.Errorf("build authorizer: %w", err)
	}
	return authz, nil
}

func registerDefaultProjectBootstrap(mgr ctrl.Manager, operatorNamespace string) error {
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		// Run bootstrapping in a goroutine so that manager startup is not blocked
		// while waiting for the local webhook endpoints to become reachable.
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			bootstrapDefaultProjects(ctx, mgr.GetClient(), operatorNamespace)
		}()
		<-ctx.Done()
		wg.Wait()
		return nil
	})); err != nil {
		return fmt.Errorf("register default appproject bootstrap: %w", err)
	}
	return nil
}

func bootstrapDefaultProjects(ctx context.Context, c client.Client, operatorNamespace string) {
	log := ctrl.Log.WithName("bootstrap")

	if err := ensureProjectWithRetry(ctx, c, operatorNamespace, log); err != nil {
		log.Error(err, "Failed to ensure operator namespace default AppProject")
		return
	}

	var apps pipelinesv1alpha1.ApplicationList
	if err := c.List(ctx, &apps); err != nil {
		log.Error(err, "Failed to list applications during bootstrap")
		return
	}

	seen := map[string]bool{operatorNamespace: true}
	for i := range apps.Items {
		ns := apps.Items[i].Namespace
		if seen[ns] {
			continue
		}
		seen[ns] = true
		if err := ensureProjectWithRetry(ctx, c, ns, log); err != nil {
			log.Error(err, "Failed to ensure default AppProject", "namespace", ns)
		}
	}
}

func ensureProjectWithRetry(ctx context.Context, c client.Client, ns string, log logr.Logger) error {
	if err := wait.ExponentialBackoffWithContext(ctx, wait.Backoff{
		Duration: 1 * time.Second,
		Factor:   2,
		Cap:      30 * time.Second,
		Steps:    20,
	}, func(ctx context.Context) (bool, error) {
		if err := bootstrap.EnsureDefaultAppProject(ctx, c, ns); err != nil {
			if apierrors.IsNotFound(err) {
				log.Info("Skipping default AppProject bootstrap because namespace is missing", "namespace", ns)
				return true, nil
			}
			log.Error(err, "Failed to ensure default AppProject, will retry", "namespace", ns)
			return false, nil
		}
		log.Info("Ensured default AppProject", "namespace", ns)
		return true, nil
	}); err != nil {
		return fmt.Errorf("ensure default AppProject in %q: %w", ns, err)
	}
	return nil
}

// errConsoleAuthDisabled is logged when the operator console serves the API
// with authentication disabled on an address other than loopback.
var errConsoleAuthDisabled = errors.New("operator console serves the API with authentication disabled on a non-loopback address")

// operatorConsoleEnabled reports whether operator mode serves the console. An
// empty --ui-bind-address disables it. Split-mode managers run this way: the
// api-server serves the console, the API and the satellite endpoints there.
func operatorConsoleEnabled(uiAddr string) bool {
	return uiAddr != ""
}

// operatorInlineWebhookEnabled reports whether operator mode starts its inline
// /webhook receiver. An empty --inline-webhook-bind-address disables it.
func operatorInlineWebhookEnabled(addr string) bool {
	return addr != ""
}

// authDisabledBeyondLoopback reports whether a console on uiAddr would serve
// the API with authentication disabled to something other than this host.
func authDisabledBeyondLoopback(uiAddr string, authEnabled bool) bool {
	return !authEnabled && !isLoopbackListenAddr(uiAddr)
}

// warnConsoleAuthDisabled logs an error when a console on uiAddr serves the API
// with authentication disabled on an address other than loopback. Operator mode
// and api mode both serve the console, so both call it. It never stops the
// process: the chart's monolith default (auth.enabled=false), `make run` and the
// kind e2e suite run this way on :3000.
func warnConsoleAuthDisabled(log logr.Logger, uiAddr string, authEnabled bool) {
	if authDisabledBeyondLoopback(uiAddr, authEnabled) {
		log.Error(errConsoleAuthDisabled,
			"Operator console has authentication disabled and listens beyond loopback. Enable it with --auth-enabled=true and a provider (basic or OIDC), or bind --ui-bind-address to 127.0.0.1 or [::1] for local use.",
			"ui-bind-address", uiAddr)
	}
}

// isLoopbackListenAddr reports whether a listen address only accepts loopback
// connections. An empty host (":3000") listens on every interface and is not
// loopback; "localhost" resolves to loopback.
func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func startOperatorUIServer(ctx context.Context, mgr ctrl.Manager, cfg *cliConfig, k8sClient kubernetes.Interface, authCfg auth.Config, projectValidator *governance.ProjectValidator, policyEvaluator *governance.PolicyEvaluator, authz auth.Authorizer, broker *events.Broker, fleetReader fleet.Reader, executionJournal *journal.Store, auditEnabled bool, capacityRegistry *dataprovider.Registry, satelliteHub *satellitecontrol.Hub, streamEngine *stream.Engine, setupLog logr.Logger) error {
	warnConsoleAuthDisabled(setupLog, cfg.UIAddr, authCfg.Enabled)
	uiServer, err := buildOperatorUI(ctx, mgr, cfg, k8sClient, authCfg, projectValidator, policyEvaluator, authz, broker, fleetReader, executionJournal, auditEnabled, capacityRegistry, satelliteHub, streamEngine, setupLog)
	if err != nil {
		return fmt.Errorf("build operator UI server: %w", err)
	}
	go func() {
		if srvErr := runHTTPServer(ctx, uiServer, "UI server", setupLog, nil, true, cfg.APIMaxConns); srvErr != nil {
			setupLog.Error(srvErr, "UI server exited with error")
		}
	}()
	startWorkflowRunWorker(ctx, mgr.GetClient(), cfg.APINamespace, executionJournal, setupLog)
	return nil
}

func startInlineWebhookServer(ctx context.Context, c client.Client, addr, webhookSecret string, setupLog logr.Logger) error {
	webhookSrv := buildInlineWebhookServer(c, addr, webhookSecret)
	go func() {
		if srvErr := runHTTPServer(ctx, webhookSrv, "inline webhook receiver", setupLog, nil, true, 0); srvErr != nil {
			setupLog.Error(srvErr, "Inline webhook receiver exited with error")
		}
	}()
	return nil
}

func buildInlineWebhookServer(c client.Client, addr, secret string) *http.Server {
	handler := webhookreceiver.NewHandler(c, secret)
	webhookMux := http.NewServeMux()
	webhookMux.Handle("/webhook", handler)
	return &http.Server{
		Addr:              addr,
		Handler:           webhookMux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}
}

func buildOperatorUI(ctx context.Context, mgr ctrl.Manager, cfg *cliConfig, k8sClient kubernetes.Interface, authCfg auth.Config, projectValidator *governance.ProjectValidator, policyEvaluator *governance.PolicyEvaluator, authz auth.Authorizer, broker *events.Broker, fleetReader fleet.Reader, executionJournal *journal.Store, auditEnabled bool, capacityRegistry *dataprovider.Registry, satelliteHub *satellitecontrol.Hub, streamEngine *stream.Engine, setupLog logr.Logger) (*http.Server, error) {
	authInterceptor, err := auth.Interceptor(ctx, authCfg, mgr.GetCache())
	if err != nil {
		return nil, fmt.Errorf("failed to build auth interceptor: %w", err)
	}

	if streamEngine == nil {
		streamEngine = startRuntimeStreamEngine(ctx, mgr.GetConfig(), setupLog)
	}
	opts := buildOperatorAPIServerOptions(mgr, cfg, k8sClient, authCfg, projectValidator, policyEvaluator, authz, fleetReader, executionJournal, auditEnabled, capacityRegistry)
	opts = append(opts, apiserver.WithStreamEngine(streamEngine))
	paprikaServer := apiserver.NewPaprikaServer(mgr.GetClient(), broker, opts...)

	otelInterceptor, err := otelconnect.NewInterceptor()
	if err != nil {
		return nil, fmt.Errorf("otelconnect interceptor: %w", err)
	}

	const (
		maxMsgBytes      = 10 * 1024 * 1024 // 10 MiB
		compressMinBytes = 1024
	)
	connectOpts := []connect.HandlerOption{
		connect.WithInterceptors(otelInterceptor, authInterceptor, paprikaServer.AuditInterceptor()),
		connect.WithReadMaxBytes(maxMsgBytes),
		connect.WithCompressMinBytes(compressMinBytes),
	}
	_, connectHandler := v1connect.NewPaprikaServiceHandler(paprikaServer, connectOpts...)

	authHandlers, err := buildOperatorAuthHandlers(ctx, cfg, k8sClient, mgr.GetCache(), authCfg)
	if err != nil {
		return nil, err
	}
	uiHandler, err := apiserver.UIHandler()
	if err != nil {
		return nil, fmt.Errorf("build UI handler: %w", err)
	}
	observationStore, err := newObservationStore(cfg)
	if err != nil {
		return nil, err
	}
	satelliteRegistrar, err := satelliteMuxRegistrar(mgr.GetConfig(), mgr.GetScheme(), satelliteHub, observationStore)
	if err != nil {
		return nil, err
	}
	authHandlers = append(authHandlers, satelliteRegistrar, apiserver.WorkflowPlatformMuxRegistrar(paprikaServer, connectOpts...), apiserver.IntelligenceMuxRegistrar(paprikaServer, connectOpts...), apiserver.StreamMuxRegistrar(paprikaServer, connectOpts...))
	uiMux := buildOperatorUIMux(connectHandler, uiHandler, fleetReader, setupLog, authHandlers...)

	return httpx.WithH2C(&http.Server{
		Addr:              cfg.UIAddr,
		Handler:           otelhttp.NewHandler(apiserver.MetricsMiddleware(uiMux), "paprika-http"),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}), nil
}

func buildOperatorAPIServerOptions(
	mgr ctrl.Manager,
	cfg *cliConfig,
	k8sClient kubernetes.Interface,
	authCfg auth.Config,
	projectValidator *governance.ProjectValidator,
	policyEvaluator *governance.PolicyEvaluator,
	authz auth.Authorizer,
	fleetReader fleet.Reader,
	executionJournal *journal.Store,
	auditEnabled bool,
	capacityRegistry *dataprovider.Registry,
) []apiserver.ServerOption {
	opts := []apiserver.ServerOption{
		apiserver.WithGovernanceValidator(projectValidator),
		apiserver.WithGovernancePolicyEvaluator(policyEvaluator),
		apiserver.WithFleetIndex(fleetReader),
		apiserver.WithK8sClient(k8sClient),
		apiserver.WithRESTMapper(mgr.GetRESTMapper()),
		apiserver.WithCapacityProviders(capacityRegistry),
		apiserver.WithControlPlaneNamespace(cfg.OperatorNamespace),
		apiserver.WithObservabilityGateway(cfg.ObservabilityGatewayAddr, authCfg.TokenSecret, cfg.MCPPublicURL),
		apiserver.WithLogStreamLimit(cfg.APILogStreamLimit),
	}
	if executionJournal != nil {
		opts = append(opts, apiserver.WithExecutionJournal(executionJournal))
	}
	if authz != nil {
		opts = append(opts, apiserver.WithAuthorizer(authz))
	}
	if auditEnabled {
		opts = append(opts, apiserver.WithAuditor(audit.NewLogAuditor()))
	}
	if dc, dErr := dynamic.NewForConfig(mgr.GetConfig()); dErr == nil {
		opts = append(opts, apiserver.WithDynamicClient(dc))
	}
	return opts
}

func buildOperatorAuthHandlers(ctx context.Context, cfg *cliConfig, k8sClient kubernetes.Interface, reader client.Reader, authCfg auth.Config) ([]func(*http.ServeMux), error) {
	handlers, err := buildAuthHandlers(ctx, authCfg, reader, cfg, nil)
	if err != nil {
		return nil, err
	}
	githubHandlers, err := buildGitHubActionsTokenExchangeHandlers(ctx, cfg, k8sClient)
	if err != nil {
		return nil, err
	}
	return append(handlers, githubHandlers...), nil
}

func buildOperatorUIMux(
	connectHandler http.Handler,
	uiHandler http.Handler,
	fleetReader fleet.Reader,
	setupLog logr.Logger,
	extraHandlers ...func(*http.ServeMux),
) *http.ServeMux {
	uiMux := http.NewServeMux()
	uiMux.Handle("/paprika.v1.PaprikaService/", connectHandler)
	// Do not expose the unauthenticated legacy SSE stream. The explicit route is
	// required because the embedded UI is registered as the catch-all handler.
	uiMux.Handle("/events", http.NotFoundHandler())
	uiMux.Handle("/healthz", healthzHandler(setupLog))
	uiMux.Handle("/readyz", readinessHandler(setupLog, fleetReadyChecker(fleetReader)))
	for _, register := range extraHandlers {
		register(uiMux)
	}
	uiMux.Handle("/", uiHandler)
	return uiMux
}

func buildOperatorTLSOptions(enableHTTP2 bool, setupLog logr.Logger) []func(*tls.Config) {
	if enableHTTP2 {
		return nil
	}
	setupLog.Info("Disabling HTTP/2")
	return []func(*tls.Config){func(c *tls.Config) {
		c.NextProtos = []string{"http/1.1"}
	}}
}

func buildOperatorWebhookServer(tlsOpts []func(*tls.Config), certPath, certName, certKey string, setupLog logr.Logger) webhook.Server {
	options := webhook.Options{TLSOpts: tlsOpts}
	if certPath != "" {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", certPath, "webhook-cert-name", certName, "webhook-cert-key", certKey)
		options.CertDir = certPath
		options.CertName = certName
		options.KeyName = certKey
	}
	return webhook.NewServer(options)
}

func buildOperatorMetricsOptions(tlsOpts []func(*tls.Config), bindAddr, certPath, certName, certKey string, secure bool, setupLog logr.Logger) metricsserver.Options {
	options := metricsserver.Options{
		BindAddress:   bindAddr,
		SecureServing: secure,
		TLSOpts:       tlsOpts,
	}
	if secure {
		options.FilterProvider = filters.WithAuthenticationAndAuthorization
	}
	if certPath != "" {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", certPath, "metrics-cert-name", certName, "metrics-cert-key", certKey)
		options.CertDir = certPath
		options.CertName = certName
		options.KeyName = certKey
	}
	return options
}
