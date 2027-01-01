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

// Package main is the entry point for the Paprika operator and API server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"reflect"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
	"github.com/go-logr/logr"
	mapstructure "github.com/go-viper/mapstructure/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"golang.org/x/net/netutil"
	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/component-base/metrics/legacyregistry"
	_ "k8s.io/component-base/metrics/prometheus/restclient" // emit rest_client_* client-go metrics
	ctrl "sigs.k8s.io/controller-runtime"
	crcache "sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	"golang.org/x/crypto/bcrypt"

	clustersv1 "github.com/benebsworth/paprika/api/clusters/v1"
	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	clustersv1beta1 "github.com/benebsworth/paprika/api/clusters/v1beta1"
	corev1api "github.com/benebsworth/paprika/api/core/v1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	corev1beta1 "github.com/benebsworth/paprika/api/core/v1beta1"
	featureflagsv1alpha1 "github.com/benebsworth/paprika/api/featureflags/v1alpha1"
	observabilityv1 "github.com/benebsworth/paprika/api/observability/v1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	observabilityv1beta1 "github.com/benebsworth/paprika/api/observability/v1beta1"
	pipelinesv1 "github.com/benebsworth/paprika/api/pipelines/v1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	pipelinesv1beta1 "github.com/benebsworth/paprika/api/pipelines/v1beta1"
	policyv1alpha1 "github.com/benebsworth/paprika/api/policy/v1alpha1"
	providersv1alpha1 "github.com/benebsworth/paprika/api/providers/v1alpha1"
	rolloutsv1 "github.com/benebsworth/paprika/api/rollouts/v1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	rolloutsv1beta1 "github.com/benebsworth/paprika/api/rollouts/v1beta1"
	sandboxesv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/api/mcp"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/clusterconfig"
	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/httpx"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/kube"
	"github.com/benebsworth/paprika/internal/memlimit"
	"github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/mtls"
	"github.com/benebsworth/paprika/internal/observability"
	"github.com/benebsworth/paprika/internal/obsstore"
	"github.com/benebsworth/paprika/internal/reposerver"
	reposerverclient "github.com/benebsworth/paprika/internal/reposerverclient"
	"github.com/benebsworth/paprika/internal/satellitecontrol"
	"github.com/benebsworth/paprika/internal/sharding"
	"github.com/benebsworth/paprika/internal/stream"
	buildinfo "github.com/benebsworth/paprika/internal/version"
	webhookreceiver "github.com/benebsworth/paprika/internal/webhook/receiver"
	"github.com/benebsworth/paprika/internal/workflows"
)

const (
	defaultReadHeaderTimeout = 10 * time.Second
	serverShutdownTimeout    = 5 * time.Second
	defaultRedisAddr         = "localhost:6379"
	defaultCacheSyncTimeout  = 2 * time.Minute
	apiCacheDisabledReason   = "fleet queries are unavailable because --api-cache-enabled=false"

	// apiServerMaxHeaderBytes bounds the request line + header bytes the API
	// server (startAPIServer) will read, including the query string —
	// net/http otherwise defaults this to 1MB. Fix round 3, Finding 1: an
	// unauthenticated GET /mcp/authorize with a huge `state` or `scope`
	// query param used to be bounded only by that 1MB default before ever
	// reaching mcp.redirectToConsent's own (much smaller) length checks;
	// this cuts the window an attacker has to push bytes at the server in
	// the first place. 64KB comfortably covers any legitimate request this
	// server handles (large bearer tokens, cookies, long query strings)
	// while being far below the point where it threatens memory or the
	// shared cache.
	apiServerMaxHeaderBytes = 64 * 1024

	// apiServerIdleTimeout closes keep-alive connections after this much
	// idle time. Required pairing with --api-max-conns: without it, 128
	// clients holding idle keep-alive connections would exhaust every
	// listener slot and starve new connections permanently.
	apiServerIdleTimeout = 90 * time.Second
)

func newScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(pipelinesv1alpha1.AddToScheme(scheme))
	utilruntime.Must(pipelinesv1beta1.AddToScheme(scheme))
	utilruntime.Must(pipelinesv1.AddToScheme(scheme))
	utilruntime.Must(featureflagsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(clustersv1alpha1.AddToScheme(scheme))
	utilruntime.Must(clustersv1beta1.AddToScheme(scheme))
	utilruntime.Must(clustersv1.AddToScheme(scheme))
	utilruntime.Must(corev1alpha1.AddToScheme(scheme))
	utilruntime.Must(corev1beta1.AddToScheme(scheme))
	utilruntime.Must(corev1api.AddToScheme(scheme))
	utilruntime.Must(policyv1alpha1.AddToScheme(scheme))
	utilruntime.Must(providersv1alpha1.AddToScheme(scheme))
	utilruntime.Must(rolloutsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(rolloutsv1beta1.AddToScheme(scheme))
	utilruntime.Must(rolloutsv1.AddToScheme(scheme))
	utilruntime.Must(observabilityv1alpha1.AddToScheme(scheme))
	utilruntime.Must(observabilityv1beta1.AddToScheme(scheme))
	utilruntime.Must(observabilityv1.AddToScheme(scheme))
	utilruntime.Must(sandboxesv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
	return scheme
}

// cliConfig is the app config consumed throughout the binary. Every field is
// populated by the viper mapping in newManagerViper: mapstructure tags name
// the viper key, which is the flag name for flag-backed settings and a
// kebab-case key for env-only settings.
type cliConfig struct {
	ObservabilityDiscoveryEnabled bool          `mapstructure:"observability-discovery-enabled"`
	MetricsAddr                   string        `mapstructure:"metrics-bind-address"`
	MetricsCertPath               string        `mapstructure:"metrics-cert-path"`
	MetricsCertName               string        `mapstructure:"metrics-cert-name"`
	MetricsCertKey                string        `mapstructure:"metrics-cert-key"`
	WebhookCertPath               string        `mapstructure:"webhook-cert-path"`
	WebhookCertName               string        `mapstructure:"webhook-cert-name"`
	WebhookCertKey                string        `mapstructure:"webhook-cert-key"`
	ProbeAddr                     string        `mapstructure:"health-probe-bind-address"`
	UIAddr                        string        `mapstructure:"ui-bind-address"`
	WebhookAddr                   string        `mapstructure:"webhook-bind-address"`
	InlineWebhookAddr             string        `mapstructure:"inline-webhook-bind-address"`
	PprofAddr                     string        `mapstructure:"pprof-bind-address"`
	PprofMutexProfileFraction     int           `mapstructure:"pprof-mutex-profile-fraction"`
	PprofBlockProfileRate         int           `mapstructure:"pprof-block-profile-rate"`
	OperatorNamespace             string        `mapstructure:"operator-namespace"`
	APINamespace                  string        `mapstructure:"api-namespace"`
	Mode                          string        `mapstructure:"mode"`
	K8sAPIServer                  string        `mapstructure:"k8s-api-server"`
	K8sTokenFile                  string        `mapstructure:"k8s-token-file"`
	RepoServerAddr                string        `mapstructure:"repo-server-addr"`
	InternalBindAddr              string        `mapstructure:"internal-bind-address"`
	InternalTokenFile             string        `mapstructure:"internal-token-file"`
	SatelliteDispatchAddr         string        `mapstructure:"satellite-dispatch-addr"`
	SatelliteDispatchTokenFile    string        `mapstructure:"satellite-dispatch-token-file"`
	RepoWorkDir                   string        `mapstructure:"repo-workdir"`
	ObservabilityGatewayAddr      string        `mapstructure:"observability-gateway-addr"`
	ObsProviderProbeInterval      time.Duration `mapstructure:"obs-provider-probe-interval"`
	AgentClusterID                string        `mapstructure:"agent-cluster-id"`
	SatelliteControlPlaneURL      string        `mapstructure:"satellite-control-plane-url"`
	SatelliteClusterName          string        `mapstructure:"satellite-cluster-name"`
	SatelliteClusterNamespace     string        `mapstructure:"satellite-cluster-namespace"`
	SatelliteDisplayName          string        `mapstructure:"satellite-display-name"`
	SatelliteTokenFile            string        `mapstructure:"satellite-token-file"`
	SatelliteCAFile               string        `mapstructure:"satellite-ca-file"`
	SatelliteHeartbeatInterval    time.Duration `mapstructure:"satellite-heartbeat-interval"`
	SatelliteStateNamespace       string        `mapstructure:"satellite-state-namespace"`
	SatelliteObservationStore     string        `mapstructure:"satellite-observation-store"`
	SatelliteRedisAddr            string        `mapstructure:"satellite-redis-addr"`
	SatelliteRedisPasswordFile    string        `mapstructure:"satellite-redis-password-file"`
	SatelliteRedisDB              int           `mapstructure:"satellite-redis-db"`
	SatelliteFailoverTimeout      time.Duration `mapstructure:"satellite-failover-timeout"`
	SatelliteAutonomyInterval     time.Duration `mapstructure:"satellite-autonomy-interval"`
	SatelliteBatchInterval        time.Duration `mapstructure:"satellite-batch-interval"`
	SatelliteManagementPolicies   []string      `mapstructure:"satellite-management-policies"`
	SatelliteAutonomy             string        `mapstructure:"satellite-autonomy"`
	SatelliteStreamEnabled        bool          `mapstructure:"satellite-stream-enabled"`
	WebhookSecret                 string        `mapstructure:"webhook-secret"`
	AuthRBACRules                 string        `mapstructure:"auth-rbac-rules"`
	AuthAuthorizationMode         string        `mapstructure:"auth-authorization-mode"`
	AuthAllowedSubjects           string        `mapstructure:"auth-allowed-subjects"`
	AuthAuthorizationOwners       string        `mapstructure:"auth-authorization-owners"`
	AuthAuthorizationAgentRole    string        `mapstructure:"auth-authorization-agent-role"`
	AuthReportConfigMap           string        `mapstructure:"auth-report-configmap"`
	AuthReportNamespace           string        `mapstructure:"auth-report-namespace"`
	AuthProtectAccess             bool          `mapstructure:"auth-protect-access"`
	CacheBackend                  string        `mapstructure:"cache-backend"`
	CacheRedisAddr                string        `mapstructure:"cache-redis-addr"`
	CacheRedisPassword            string        `mapstructure:"cache-redis-password"`
	CacheRedisDB                  int           `mapstructure:"cache-redis-db"`
	ShardID                       int           `mapstructure:"shard-id"`
	ShardTotal                    int           `mapstructure:"shard-total"`
	ShardIDSource                 string        `mapstructure:"shard-id-source"`
	APIMaxConns                   int           `mapstructure:"api-max-conns"`
	APILogStreamLimit             int           `mapstructure:"api-log-stream-limit"`
	ExecutionJournalDir           string        `mapstructure:"execution-journal-dir"`
	ExecutionJournalK8sConfigMap  string        `mapstructure:"execution-journal-k8s-configmap"`
	ExecutionJournalURL           string        `mapstructure:"execution-journal-url"`
	ExecutionJournalTokenFile     string        `mapstructure:"execution-journal-token-file"`
	ObsQueryConcurrency           int           `mapstructure:"observability-query-concurrency"`
	ObsQueryProviderConcurrency   int           `mapstructure:"observability-query-provider-concurrency"`
	ObsQueryQueue                 int           `mapstructure:"observability-query-queue"`
	ObsQueryProviderQueue         int           `mapstructure:"observability-query-provider-queue"`
	ObsQueryQueueWait             time.Duration `mapstructure:"observability-query-queue-wait"`
	ObsHTTPWorkSlots              int           `mapstructure:"observability-http-work-slots"`
	ObsHTTPCatalogSlots           int           `mapstructure:"observability-http-catalog-slots"`
	ObsHTTPDashboardSlots         int           `mapstructure:"observability-http-dashboard-slots"`
	ObsHTTPIntakeSlots            int           `mapstructure:"observability-http-intake-slots"`
	ObsHTTPAdmissionWait          time.Duration `mapstructure:"observability-http-admission-wait"`
	AuditLogEnabled               bool          `mapstructure:"audit-enabled"`

	EnableLeaderElection bool `mapstructure:"leader-elect"`
	SecureMetrics        bool `mapstructure:"metrics-secure"`
	EnableHTTP2          bool `mapstructure:"enable-http2"`
	APICacheEnabled      bool `mapstructure:"api-cache-enabled"`

	CacheSyncTimeout      time.Duration `mapstructure:"cache-sync-timeout"`
	AuthEnabled           bool          `mapstructure:"auth-enabled"`
	EnableWebhooks        bool          `mapstructure:"enable-webhooks"`
	AuthBasicUsername     string        `mapstructure:"auth-basic-username"`
	AuthBasicPassword     string        `mapstructure:"auth-basic-password"`
	AuthBasicPasswordHash string        `mapstructure:"auth-basic-password-hash"`
	AuthOIDCIssuerURL     string        `mapstructure:"auth-oidc-issuer-url"`
	AuthOIDCClientID      string        `mapstructure:"auth-oidc-client-id"`
	AuthOIDCClientSecret  string        `mapstructure:"auth-oidc-client-secret"`
	AuthOIDCRedirectURL   string        `mapstructure:"auth-oidc-redirect-url"`
	AuthTokenSecret       string        `mapstructure:"auth-token-secret"`

	GitHubActionsTokenExchangeEnabled                 bool          `mapstructure:"github-actions-token-exchange-enabled"`
	GitHubActionsTokenExchangeAudience                string        `mapstructure:"github-actions-token-exchange-audience"`
	GitHubActionsTokenExchangeRepository              string        `mapstructure:"github-actions-token-exchange-repository"`
	GitHubActionsTokenExchangeEnvironment             string        `mapstructure:"github-actions-token-exchange-environment"`
	GitHubActionsTokenExchangeSubject                 string        `mapstructure:"github-actions-token-exchange-subject"`
	GitHubActionsTokenExchangeAllowedEventNames       []string      `mapstructure:"github-actions-token-exchange-allowed-event-names"`
	GitHubActionsTokenExchangeRef                     string        `mapstructure:"github-actions-token-exchange-ref"`
	GitHubActionsTokenExchangeAllowedWorkflowRefs     []string      `mapstructure:"github-actions-token-exchange-allowed-workflow-refs"`
	GitHubActionsTokenExchangeJobWorkflowRef          string        `mapstructure:"github-actions-token-exchange-job-workflow-ref"`
	GitHubActionsTokenExchangeServiceAccountNamespace string        `mapstructure:"github-actions-token-exchange-service-account-namespace"`
	GitHubActionsTokenExchangeServiceAccountName      string        `mapstructure:"github-actions-token-exchange-service-account-name"`
	GitHubActionsTokenExchangeTTL                     time.Duration `mapstructure:"github-actions-token-exchange-token-ttl"`

	CoordinatorMode      bool          `mapstructure:"coordinator-mode"`
	CoordinatorHeartbeat time.Duration `mapstructure:"coordinator-heartbeat"`
	CoordinatorTTL       time.Duration `mapstructure:"coordinator-ttl"`

	AppMaxConcurrentReconciles      int           `mapstructure:"application-max-concurrent-reconciles"`
	ReleaseMaxConcurrentReconciles  int           `mapstructure:"release-max-concurrent-reconciles"`
	StageMaxConcurrentReconciles    int           `mapstructure:"stage-max-concurrent-reconciles"`
	PipelineMaxConcurrentReconciles int           `mapstructure:"pipeline-max-concurrent-reconciles"`
	AppTransientRequeue             time.Duration `mapstructure:"application-transient-requeue"`
	AppSourceResolveTTL             time.Duration `mapstructure:"application-source-resolve-ttl"`
	AppRepoServerTimeout            time.Duration `mapstructure:"application-repo-server-timeout"`
	CacheResyncPeriod               time.Duration `mapstructure:"cache-resync-period"`
	ReconcileGlobalRate             float64       `mapstructure:"reconcile-global-rate"`
	ReconcileGlobalBurst            int           `mapstructure:"reconcile-global-burst"`
	ReconcileAppRate                float64       `mapstructure:"reconcile-app-rate"`
	ReconcileAppBurst               int           `mapstructure:"reconcile-app-burst"`

	MCPEnabled                 bool          `mapstructure:"mcp-enabled"`
	MCPBindAddress             string        `mapstructure:"mcp-bind-address"`
	MCPAccessTokenTTL          time.Duration `mapstructure:"mcp-access-token-ttl"`
	MCPRefreshTokenTTL         time.Duration `mapstructure:"mcp-refresh-token-ttl"`
	MCPOAuthClientID           string        `mapstructure:"mcp-oauth-client-id"`
	MCPOAuthRedirectURIs       []string      `mapstructure:"mcp-oauth-redirect-uris"`
	MCPPublicURL               string        `mapstructure:"mcp-public-url"`
	MCPClientRegistryConfigMap string        `mapstructure:"mcp-client-registry-configmap"`
	MCPClientRegistryNamespace string        `mapstructure:"mcp-client-registry-namespace"`
	MCPSessionSecret           string        `mapstructure:"mcp-session-secret"`
	MCPSessionNamespace        string        `mapstructure:"mcp-session-namespace"`
	MCPIdentitySecret          string        `mapstructure:"mcp-identity-secret"`
	MCPIdentityNamespace       string        `mapstructure:"mcp-identity-namespace"`
	MCPSignInMaxAge            time.Duration `mapstructure:"mcp-sign-in-max-age"`
	MCPIncludeSignals          bool          `mapstructure:"mcp-include-signals"`

	// ZapOptions is bound directly by the zap flag set, not through viper.
	ZapOptions zap.Options `mapstructure:"-"`
}

func main() {
	if err := run(ctrl.SetupSignalHandler(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if _, printErr := fmt.Fprintln(os.Stderr, "Failed to start:", err); printErr != nil {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 1 && args[0] == "gke-exec-credential" {
		return runGKEExecCredential(ctx, os.Getenv("KUBERNETES_EXEC_INFO"), stdout, googleGKEToken)
	}
	if len(args) > 0 && args[0] == "fleet-direct-probe" {
		return runFleetDirectProbe(ctx, args[1:], stdout)
	}
	//nolint:contextcheck // ctx reaches start via ExecuteContext -> cmd.Context()
	cmd, _, _ := newManagerCommand(startManager)
	cmd.SetArgs(args)
	cmd.SetIn(stdin)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.ExecuteContext(ctx); err != nil {
		return fmt.Errorf("execute command: %w", err)
	}
	return nil
}

// newManagerCommand builds the cobra command tree. The root command runs
// --mode dispatch (backward compatible with the pre-cobra invocation); the
// mode subcommands are the same modes expressed idiomatically. All flags are
// persistent on the root so `manager api --metrics-...` parses identically to
// `manager --mode=api --metrics-...`. start is the post-config bootstrap,
// injected so tests can observe the resolved config without booting servers.
func newManagerCommand(start func(context.Context, *cliConfig) error) (*cobra.Command, *cliConfig, *viper.Viper) {
	cfg := &cliConfig{ZapOptions: zap.Options{Development: false}}
	v := newManagerViper()

	root := &cobra.Command{
		Use:           "manager",
		Short:         "Paprika manager — operator, API, webhook, repo-server, agent, satellite and observability-gateway modes",
		Version:       buildinfo.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return loadManagerConfig(cmd, v, cfg)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return start(cmd.Context(), cfg)
		},
	}

	registerManagerFlags(root.PersistentFlags(), &cfg.ZapOptions)
	if err := v.BindPFlags(root.PersistentFlags()); err != nil {
		panic(fmt.Errorf("bind flags: %w", err))
	}

	for _, mode := range []string{"operator", "api", "webhook", "repo-server", "agent", "satellite", "observability-gateway"} {

		root.AddCommand(&cobra.Command{
			Use:   mode,
			Short: fmt.Sprintf("Run in %s mode (equivalent to --mode=%s)", mode, mode),
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				cfg.Mode = mode
				return start(cmd.Context(), cfg)
			},
		})
	}
	return root, cfg, v
}

// startManager is the shared post-config bootstrap for every mode.
func startManager(ctx context.Context, cfg *cliConfig) error {
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&cfg.ZapOptions)))
	setupLog := ctrl.Log.WithName("setup")
	memlimit.Apply(setupLog.Info)
	setupLog.Info("starting paprika", "version", buildinfo.Version,
		"commit", buildinfo.Commit, "built", buildinfo.Date, "mode", cfg.Mode)
	scheme := newScheme()

	if err := metrics.RegisterCollectors(crmetrics.Registry); err != nil {
		return fmt.Errorf("register metrics collectors: %w", err)
	}
	configureRuntimeProfiling(cfg, setupLog)

	return dispatchMode(ctx, cfg, scheme, setupLog)
}

// loadManagerConfig resolves the merged configuration onto cfg. Precedence
// (highest first): explicit flag, environment variable, --config file,
// flag/viper default.
func loadManagerConfig(_ *cobra.Command, v *viper.Viper, cfg *cliConfig) error {
	if configFile := v.GetString("config"); configFile != "" {
		v.SetConfigFile(configFile)
		if err := v.ReadInConfig(); err != nil {
			return fmt.Errorf("read config file %q: %w", configFile, err)
		}
	}
	if err := v.Unmarshal(cfg, viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(),
		stringToTrimmedSliceHook(","),
	))); err != nil {
		return fmt.Errorf("decode config: %w", err)
	}
	return nil
}

// stringToTrimmedSliceHook decodes a comma-separated string (from env vars
// or scalar YAML values) into []string, trimming whitespace and dropping
// empty elements — matching the historical commaSeparatedValues behavior.
func stringToTrimmedSliceHook(sep string) mapstructure.DecodeHookFunc {
	return func(from, to reflect.Type, data interface{}) (interface{}, error) {
		if from.Kind() != reflect.String ||
			to.Kind() != reflect.Slice || to.Elem().Kind() != reflect.String {
			return data, nil
		}
		raw, ok := data.(string)
		if !ok {
			return data, nil
		}
		if strings.TrimSpace(raw) == "" {
			return []string{}, nil
		}
		var out []string
		for part := range strings.SplitSeq(raw, sep) {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
		return out, nil
	}
}

// parseManagerConfig is the test-only path: parse args and resolve config
// without executing the command tree (which would start a server).
func parseManagerConfig(args []string, stderr io.Writer) (*cliConfig, error) {
	cmd, cfg, v := newManagerCommand(startManager)
	cmd.SetErr(stderr)
	if err := cmd.ParseFlags(args); err != nil {
		return nil, fmt.Errorf("parse flags: %w", err)
	}
	if err := loadManagerConfig(cmd, v, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func dispatchMode(ctx context.Context, cfg *cliConfig, scheme *runtime.Scheme, setupLog logr.Logger) error {
	if err := validateDispatchConfig(cfg); err != nil {
		return err
	}

	switch cfg.Mode {
	case "satellite":
		return runSatelliteMode(ctx, cfg, setupLog)
	case "observability-gateway":
		return runObservabilityGatewayMode(ctx, cfg, scheme, setupLog)
	case "agent":
		return runAgentMode(ctx, cfg.UIAddr, cfg.ProbeAddr, cfg.AgentClusterID, cfg.MetricsAddr, cfg.PprofAddr, setupLog)
	case "repo-server":
		return runRepoServerMode(ctx, cfg.UIAddr, cfg.ProbeAddr, cfg.RepoWorkDir, cfg.MetricsAddr, cfg.PprofAddr, scheme, setupLog, cfg.cacheConfig(), nil, nil)
	case "api":
		return runAPIMode(ctx, cfg, scheme, setupLog, nil)
	case "webhook":
		return runWebhookMode(ctx, cfg, cfg.WebhookAddr, cfg.ProbeAddr, cfg.WebhookSecret, scheme, setupLog, cfg.cacheConfig())
	default:
		return runOperatorMode(ctx, cfg, scheme, setupLog)
	}
}

// validateDispatchConfig runs the checks every mode shares before
// dispatchMode starts one.
func validateDispatchConfig(cfg *cliConfig) error {
	if err := validateMode(cfg.Mode); err != nil {
		return fmt.Errorf("validate mode: %w", err)
	}
	if err := validateCoordinatorConfig(cfg); err != nil {
		return err
	}
	if err := validateExecutionJournalConfig(cfg); err != nil {
		return err
	}
	return validateControllerTuning(cfg)
}

func validateExecutionJournalConfig(cfg *cliConfig) error {
	dir := strings.TrimSpace(cfg.ExecutionJournalDir)
	cmName := strings.TrimSpace(cfg.ExecutionJournalK8sConfigMap)
	remoteURL := strings.TrimSpace(cfg.ExecutionJournalURL)
	tokenFile := strings.TrimSpace(cfg.ExecutionJournalTokenFile)
	if dir != "" && remoteURL != "" {
		return errors.New("--execution-journal-dir and --execution-journal-url are mutually exclusive")
	}
	if cmName != "" {
		if dir == "" {
			return errors.New("--execution-journal-k8s-configmap requires --execution-journal-dir")
		}
		if remoteURL != "" {
			return errors.New("--execution-journal-k8s-configmap and --execution-journal-url are mutually exclusive")
		}
	}
	if remoteURL != "" {
		if cfg.Mode != "operator" {
			return errors.New("--execution-journal-url is only supported in 'operator' mode")
		}
		if tokenFile == "" {
			return errors.New("--execution-journal-url requires --execution-journal-token-file")
		}
	}
	return nil
}

func openLocalExecutionJournal(ctx context.Context, cfg *cliConfig, k8sClient kubernetes.Interface) (*journal.Store, error) {
	dir := strings.TrimSpace(cfg.ExecutionJournalDir)
	if dir == "" {
		return nil, nil
	}
	opts := journal.StoreOptions{Dir: dir, BootstrapContext: ctx}
	if cmName := strings.TrimSpace(cfg.ExecutionJournalK8sConfigMap); cmName != "" {
		mirror, err := journal.NewKubeConfigMapMirror(k8sClient, cfg.OperatorNamespace, cmName)
		if err != nil {
			return nil, fmt.Errorf("configure execution journal ConfigMap mirror: %w", err)
		}
		opts.Mirror = mirror
	}
	store, err := journal.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open execution journal store: %w", err)
	}
	return store, nil
}

func (cfg *cliConfig) cacheConfig() cache.Config {
	backend := cfg.CacheBackend
	if backend == "" {
		backend = cache.BackendMemory
	}
	addr := cfg.CacheRedisAddr
	if addr == "" {
		addr = defaultRedisAddr
	}
	return cache.Config{
		Backend:       backend,
		RedisAddr:     addr,
		RedisPassword: cfg.CacheRedisPassword,
		RedisDB:       cfg.CacheRedisDB,
	}
}

func (cfg *cliConfig) shardFilter() *sharding.Filter {
	return sharding.NewFilter(cfg.ShardID, cfg.ShardTotal)
}

func validateMode(mode string) error {
	if mode != "operator" && mode != "api" && mode != "webhook" && mode != "repo-server" && mode != "agent" && mode != "satellite" && mode != "observability-gateway" {
		return fmt.Errorf("invalid mode: %s (must be 'operator', 'api', 'webhook', 'repo-server', 'agent', 'satellite', or 'observability-gateway')", mode)
	}
	return nil
}

// registerControllerTuningFlags exposes reconcile-rate knobs: worker
// concurrency per controller, the transient requeue used by in-flight
// Application states, the informer full-resync period, and the reconcile
// token-bucket limits. Steady-state polling stays per-application via
// spec.source.pollInterval.
func registerControllerTuningFlags(fs *pflag.FlagSet) {
	fs.Int("application-max-concurrent-reconciles", 8,
		"Maximum parallel Application reconciles. Reconciles are cached-read and diff "+
			"dominated; a wider pool drains burst resyncs without queue delay.")
	fs.Int("release-max-concurrent-reconciles", 5,
		"Maximum parallel Release reconciles.")
	fs.Int("stage-max-concurrent-reconciles", 3,
		"Maximum parallel Stage reconciles.")
	fs.Int("pipeline-max-concurrent-reconciles", 3,
		"Maximum parallel Pipeline reconciles.")
	fs.Duration("application-transient-requeue", 5*time.Second,
		"Requeue interval for in-flight Application states (pending, building, releasing) "+
			"and the steady-state poll fallback when spec.source.pollInterval is unset.")
	fs.Duration("application-source-resolve-ttl", time.Minute,
		"How long a source resolve (git fetch) result is reused by the steady-state "+
			"application poll. 0 resolves the source on every poll. Sync triggers "+
			"always bypass the cache.")
	fs.Duration("application-repo-server-timeout", time.Minute,
		"Upper bound on each repo-server call (source resolve, render) the Application "+
			"controller makes. A call that times out is retried on a later reconcile and is "+
			"never repeated with the local renderer: the repo server finishes its fetch "+
			"after the client gives up. Release rendering keeps PAPRIKA_REPO_SERVER_TIMEOUT.")
	fs.Duration("cache-resync-period", time.Hour,
		"Full resync period for the manager's informer cache.")
	fs.Float64("reconcile-global-rate", 100,
		"Global reconcile token-bucket refill rate (reconciles/sec). <=0 disables "+
			"reconcile rate limiting entirely.")
	fs.Int("reconcile-global-burst", 200,
		"Global reconcile token-bucket burst size.")
	fs.Float64("reconcile-app-rate", 10,
		"Per-application reconcile token-bucket refill rate (reconciles/sec).")
	fs.Int("reconcile-app-burst", 20,
		"Per-application reconcile token-bucket burst size.")
}

// controllerTuning carries the reconcile-rate flags into the controller setup
// chain without growing every setup signature.
type controllerTuning struct {
	appMaxConcurrent      int
	releaseMaxConcurrent  int
	stageMaxConcurrent    int
	pipelineMaxConcurrent int
	appTransientRequeue   time.Duration
	appSourceResolveTTL   time.Duration
	appRepoServerTimeout  time.Duration
}

// validateControllerTuning rejects values that would wedge or thrash the
// reconcile loops: zero workers, a poll interval too tight to be sane, or a
// rate limiter that can never refill.
func validateControllerTuning(cfg *cliConfig) error {
	concurrencies := map[string]int{
		"application-max-concurrent-reconciles": cfg.AppMaxConcurrentReconciles,
		"release-max-concurrent-reconciles":     cfg.ReleaseMaxConcurrentReconciles,
		"stage-max-concurrent-reconciles":       cfg.StageMaxConcurrentReconciles,
		"pipeline-max-concurrent-reconciles":    cfg.PipelineMaxConcurrentReconciles,
	}
	for flag, v := range concurrencies {
		if v < 1 {
			return fmt.Errorf("--%s must be >= 1, got %d", flag, v)
		}
	}
	durations := map[string][2]time.Duration{
		"application-transient-requeue":   {time.Second, 24 * time.Hour},
		"application-source-resolve-ttl":  {0, 24 * time.Hour},
		"application-repo-server-timeout": {time.Second, time.Hour},
		"cache-resync-period":             {time.Minute, 1<<63 - 1},
	}
	values := map[string]time.Duration{
		"application-transient-requeue":   cfg.AppTransientRequeue,
		"application-source-resolve-ttl":  cfg.AppSourceResolveTTL,
		"application-repo-server-timeout": cfg.AppRepoServerTimeout,
		"cache-resync-period":             cfg.CacheResyncPeriod,
	}
	for flag, bounds := range durations {
		if v := values[flag]; v < bounds[0] || v > bounds[1] {
			return fmt.Errorf("--%s must be in [%s, %s], got %s", flag, bounds[0], bounds[1], v)
		}
	}
	return validateServingLimits(cfg)
}

// validateServingLimits rejects values that silently remove throughput or
// memory protections: zero bursts stall the token buckets, and a nonpositive
// connection cap would silently disable it — that unbounded accept queue is
// what OOM-killed a 96Mi api-server under a conn flood.
func validateServingLimits(cfg *cliConfig) error {
	if cfg.ReconcileGlobalBurst < 1 || cfg.ReconcileAppBurst < 1 {
		return fmt.Errorf("reconcile rate-limit bursts must be >= 1 (global=%d, app=%d)", cfg.ReconcileGlobalBurst, cfg.ReconcileAppBurst)
	}
	if cfg.ReconcileGlobalRate > 0 && cfg.ReconcileAppRate <= 0 {
		return fmt.Errorf("--reconcile-app-rate must be > 0 when rate limiting is enabled, got %v", cfg.ReconcileAppRate)
	}
	if cfg.APIMaxConns < 1 {
		return fmt.Errorf("--api-max-conns must be >= 1, got %d", cfg.APIMaxConns)
	}
	if cfg.APILogStreamLimit < 1 {
		return fmt.Errorf("--api-log-stream-limit must be >= 1, got %d", cfg.APILogStreamLimit)
	}
	return nil
}

func (cfg *cliConfig) tuning() controllerTuning {
	return controllerTuning{
		appMaxConcurrent:      cfg.AppMaxConcurrentReconciles,
		releaseMaxConcurrent:  cfg.ReleaseMaxConcurrentReconciles,
		stageMaxConcurrent:    cfg.StageMaxConcurrentReconciles,
		pipelineMaxConcurrent: cfg.PipelineMaxConcurrentReconciles,
		appTransientRequeue:   cfg.AppTransientRequeue,
		appSourceResolveTTL:   cfg.AppSourceResolveTTL,
		appRepoServerTimeout:  cfg.AppRepoServerTimeout,
	}
}

func registerCoordinatorFlags(fs *pflag.FlagSet) {
	fs.Bool("coordinator-mode", false,
		"Enable Redis-backed coordinator for active-active sharding (requires PAPRIKA_REDIS_ADDR). "+
			"Each replica processes a subset of namespaces via consistent hash ring.")
	fs.Duration("coordinator-heartbeat", 15*time.Second,
		"Coordinator heartbeat interval. How often replicas refresh their registration.")
	fs.Duration("coordinator-ttl", 30*time.Second,
		"Coordinator heartbeat TTL. Must be greater than --coordinator-heartbeat. "+
			"Stale replicas are removed after this duration.")
}

func validateCoordinatorConfig(cfg *cliConfig) error {
	if !cfg.CoordinatorMode {
		return nil
	}
	if cfg.CacheRedisAddr == "" {
		return errors.New("--coordinator-mode requires PAPRIKA_REDIS_ADDR environment variable")
	}
	if cfg.CoordinatorHeartbeat >= cfg.CoordinatorTTL {
		return fmt.Errorf("--coordinator-heartbeat (%v) must be less than --coordinator-ttl (%v)", cfg.CoordinatorHeartbeat, cfg.CoordinatorTTL)
	}
	return nil
}

// newManagerViper wires the config resolution for cliConfig. Flag names are
// the viper keys; every flag automatically answers to the conventional
// PAPRIKA_<FLAG_NAME> env var via AutomaticEnv, and env-only keys (no flag
// equivalent) plus env vars whose names predate that convention are bound
// explicitly below.
func newManagerViper() *viper.Viper {
	v := viper.New()
	v.SetEnvPrefix("PAPRIKA")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()

	// Env-only keys whose PAPRIKA_<key> env name matches the convention —
	// a bare BindEnv resolves them via the prefix.
	for _, key := range []string{
		"webhook-secret",
		"auth-rbac-rules",
		"auth-allowed-subjects",
		"auth-authorization-mode",
		"auth-authorization-owners",
		"auth-authorization-agent-role",
		"auth-report-configmap",
		"auth-report-namespace",
		"auth-protect-access",
		"cache-backend",
		"audit-enabled",
		"shard-id",
		"shard-total",
		"mcp-public-url",
		"github-actions-token-exchange-enabled",
		"github-actions-token-exchange-audience",
		"github-actions-token-exchange-repository",
		"github-actions-token-exchange-environment",
		"github-actions-token-exchange-subject",
		"github-actions-token-exchange-allowed-event-names",
		"github-actions-token-exchange-ref",
		"github-actions-token-exchange-allowed-workflow-refs",
		"github-actions-token-exchange-job-workflow-ref",
		"github-actions-token-exchange-service-account-namespace",
		"github-actions-token-exchange-service-account-name",
		"github-actions-token-exchange-token-ttl",
	} {
		if err := v.BindEnv(key); err != nil {
			panic(fmt.Errorf("bind env %s: %w", key, err))
		}
	}

	// Keys whose legacy env names deviate from the convention. Each binding
	// lists the legacy name first, then the conventional name, so both work.
	for key, envs := range map[string][]string{
		"auth-oidc-client-secret": {"PAPRIKA_OIDC_CLIENT_SECRET", "PAPRIKA_AUTH_OIDC_CLIENT_SECRET"},
		"auth-oidc-redirect-url":  {"PAPRIKA_OIDC_REDIRECT_URL", "PAPRIKA_AUTH_OIDC_REDIRECT_URL"},
		"enable-webhooks":         {"ENABLE_WEBHOOKS", "PAPRIKA_ENABLE_WEBHOOKS"},
		"cache-redis-addr":        {"PAPRIKA_REDIS_ADDR", "PAPRIKA_CACHE_REDIS_ADDR"},
		"cache-redis-password":    {"PAPRIKA_REDIS_PASSWORD", "PAPRIKA_CACHE_REDIS_PASSWORD"},
		"cache-redis-db":          {"PAPRIKA_REDIS_DB", "PAPRIKA_CACHE_REDIS_DB"},
		// shard-id-source is the pod's shard identity label: the explicit
		// PAPRIKA_SHARD_ID assignment wins, then the pod name.
		"shard-id-source": {"PAPRIKA_SHARD_ID", "POD_NAME", "PAPRIKA_SHARD_ID_SOURCE"},
	} {
		if err := v.BindEnv(append([]string{key}, envs...)...); err != nil {
			panic(fmt.Errorf("bind env %s: %w", key, err))
		}
	}

	v.SetDefault("enable-webhooks", true)
	v.SetDefault("cache-backend", cache.BackendMemory)
	v.SetDefault("github-actions-token-exchange-token-ttl", 15*time.Minute)
	return v
}

// registerManagerFlags defines every manager flag on the cobra flag set.
// Values are not bound into cliConfig here — viper resolves the merged
// flag/env/config-file value per key and Unmarshal maps it onto cliConfig.
func registerManagerFlags(fs *pflag.FlagSet, zapOpts *zap.Options) {
	fs.String("config", "",
		"Path to an optional YAML config file using flag-name keys (e.g. metrics-bind-address: :8443). "+
			"Explicit flags and environment variables override the file.")
	fs.String("metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	fs.String("health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	registerPprofFlags(fs)
	fs.Bool("leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	fs.Duration("cache-sync-timeout", 2*time.Minute,
		"Maximum time to wait for caches to sync on startup before exiting. "+
			"Default 2m; raise this for large clusters or many CRDs (e.g. 5m) to avoid "+
			"CrashLoopBackOff due to slow initial list calls on small API servers.")
	fs.Bool("api-cache-enabled", true,
		"Enable the informer-backed API client cache. Set false only for local tests or emergency debugging.")
	registerCoordinatorFlags(fs)
	fs.Bool("metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	fs.String("webhook-cert-path", "", "The directory that contains the webhook certificate.")
	fs.String("webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	fs.String("webhook-cert-key", "tls.key", "The name of the webhook key file.")
	fs.String("metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	fs.String("metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	fs.String("metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	fs.Bool("enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	fs.String("operator-namespace", "paprika-system",
		"The namespace where the operator runs (used for manifest snapshots and step jobs).")
	fs.String("api-namespace", "", "Restrict standalone API and observability reads to one namespace. Empty retains cluster-wide behavior; Kubernetes RBAC remains required.")
	fs.String("ui-bind-address", ":3000",
		"The address the UI dashboard server binds to. In 'operator' mode an empty value disables the "+
			"console, along with the API routes it serves (the satellite link and the GitHub Actions token "+
			"exchange); split-mode managers run this way. Operator and api modes log an error when the console serves the API "+
			"with authentication disabled on a non-loopback address.")
	fs.String("internal-bind-address", "",
		"The address the API server's internal listener binds to, serving component-to-component routes. Empty disables it. Only used in 'api' mode.")
	fs.String("internal-token-file", "",
		"Path to the bearer token the internal listener requires. An internal listener with no token refuses every request.")
	fs.String("satellite-dispatch-addr", "",
		"Address of the API server's internal listener, used in split mode so the controller can dispatch satellite tasks. Empty uses the in-process hub.")
	fs.String("satellite-dispatch-token-file", "",
		"Path to the bearer token for --satellite-dispatch-addr.")
	fs.Int("api-max-conns", 128,
		"Maximum number of concurrent TCP connections the UI/API server accepts. "+
			"Bounds connection and in-flight request memory on small pods; excess "+
			"connections wait in the kernel accept queue. 0 disables the limit.")
	fs.Int("api-log-stream-limit", 8,
		"Maximum number of open StreamResourceLogs calls (follow or not) per caller subject. "+
			"Every Basic-auth caller with the same username shares one count. Must be at least 1.")
	registerControllerTuningFlags(fs)
	fs.String("mode", "operator",
		"Running mode: 'operator' (controllers + API), 'api' (API server only), 'webhook' (webhook receiver only), 'repo-server' (repo server only), 'agent' (apply agent), 'satellite' (outbound state reporting), or 'observability-gateway' (observability MCP). "+
			"The mode subcommands are equivalent: 'manager api' == 'manager --mode=api'.")
	fs.String("k8s-api-server", "",
		"Kubernetes API server URL. Only used in 'api' mode.")
	fs.String("k8s-token-file", "",
		"Path to Kubernetes service account token. Only used in 'api' mode.")
	fs.String("webhook-bind-address", ":8080",
		"The address the webhook receiver binds to. Only used in 'webhook' mode.")
	fs.String("inline-webhook-bind-address", ":8080",
		"The address the operator's inline webhook receiver (/webhook) binds to in 'operator' mode. "+
			"Empty disables it; split-mode managers run this way because the webhook-receiver deployment serves /webhook.")
	registerRepoServerFlags(fs)
	registerObservabilityCapacityFlags(fs)
	fs.String("agent-cluster-id", "",
		"Cluster ID for the in-cluster agent. Only used in 'agent' mode.")
	registerSatelliteFlags(fs)
	fs.Bool("auth-enabled", false,
		"Enable authentication and authorization for the API server.")
	fs.String("auth-basic-username", "",
		"Basic auth username. Only used when --auth-enabled=true.")
	fs.String("auth-basic-password", "",
		"Basic auth plain-text password (deprecated: use --auth-basic-password-hash instead).")
	fs.String("auth-basic-password-hash", "",
		"Basic auth SHA-256 password hash (hex). Only used when --auth-enabled=true.")
	fs.String("auth-oidc-issuer-url", "",
		"OIDC issuer URL. Only used when --auth-enabled=true.")
	fs.String("auth-oidc-client-id", "",
		"OIDC client ID. Only used when --auth-enabled=true.")
	fs.String("auth-oidc-client-secret", "",
		"OIDC client secret. Prefer setting via PAPRIKA_OIDC_CLIENT_SECRET env var to avoid process-list exposure.")
	fs.String("auth-oidc-redirect-url", "",
		"OIDC redirect URL. Only used when --auth-enabled=true.")
	fs.String("auth-token-secret", "",
		"Secret key for signing self-issued auth tokens. Required for basic auth login flow. "+
			"Prefer setting via PAPRIKA_AUTH_TOKEN_SECRET env var.")
	registerMCPFlags(fs)

	zapFlags := flag.NewFlagSet("zap", flag.ContinueOnError)
	zapOpts.BindFlags(zapFlags)
	fs.AddGoFlagSet(zapFlags)
}

// registerMCPFlags registers the six --mcp-* flags.
//
// mcpPublicURL is deliberately not a --mcp-* flag: the design spec's
// configuration table lists exactly six, none of them a public/external base
// URL. It is still required (NewServer validates it as an absolute URL,
// embedded verbatim in RFC 9728/8414 discovery metadata, and used as the
// minted token's "iss" claim), so it is sourced as the env-only
// PAPRIKA_MCP_PUBLIC_URL config key. It deliberately has NO default: a
// loopback fallback would let a misconfigured production deployment silently
// advertise "http://localhost:..." as its authorization server to every MCP
// client and mint tokens claiming to be issued by it — exactly the kind of
// fail-open behavior the rest of this MCP config (--mcp-enabled without
// auth, empty TokenSecret, empty ClientID) refuses to allow. Callers MUST
// set PAPRIKA_MCP_PUBLIC_URL to the real externally-reachable URL (behind
// TLS/ingress); validateMCPConfig rejects --mcp-enabled=true when it is
// unset.
func registerMCPFlags(fs *pflag.FlagSet) {
	fs.Bool("observability-discovery-enabled", true, "Discover annotated Services and create provider CRs; disable for a query-only least-privilege gateway")
	fs.Bool("mcp-enabled", false,
		"Enable the MCP (Model Context Protocol) server, exposing fleet tools to MCP clients. "+
			"Off by default: this is the first surface that lets a language model mutate fleet state, "+
			"and it refuses to start unless --auth-enabled=true.")
	fs.String("mcp-bind-address", ":8090",
		"Address advertised for the MCP server. Routes are mounted on the same shared API mux as "+
			"the rest of the API server, not a separate listener; this flag is retained for the "+
			"deployment-facing address it documents.")
	fs.Duration("mcp-access-token-ttl", 24*time.Hour,
		"MCP OAuth access token lifetime.")
	fs.Duration("mcp-refresh-token-ttl", 720*time.Hour,
		"MCP OAuth refresh token lifetime.")
	fs.String("mcp-oauth-client-id", "",
		"Statically registered OAuth client ID accepted by the MCP authorization server. Required "+
			"when --mcp-enabled=true.")
	fs.StringSlice("mcp-oauth-redirect-uris", nil,
		"Comma-separated exact-match allowlist of OAuth redirect URIs accepted by the MCP "+
			"authorization server. Required when --mcp-enabled=true.")
	fs.String("mcp-client-registry-configmap", "", "Pre-created ConfigMap retaining public dynamic OAuth client registrations across restarts.")
	fs.String("mcp-client-registry-namespace", "", "Namespace of the persistent MCP client registry ConfigMap.")
	fs.String("mcp-session-secret", "", "Pre-created Secret retaining encrypted MCP OAuth sessions across restarts.")
	fs.String("mcp-session-namespace", "", "Namespace of the persistent MCP OAuth session Secret.")
	fs.String("mcp-identity-secret", "", "Pre-created Secret, shared by the fleet and Observe MCP surfaces, retaining the groups people last signed in with. Agent access renews by them.")
	fs.String("mcp-identity-namespace", "", "Namespace of the shared MCP identity Secret.")
	fs.Duration("mcp-sign-in-max-age", mcp.DefaultSignInMaxAge,
		"How long an agent can go on renewing its access after its owner last signed in to Paprika.")
	fs.Bool("mcp-include-signals", false,
		"Also offer the observability gateway's tools at /mcp, so one agent connection can cover the fleet and its "+
			"signals. The person still chooses each on the consent page. Requires PAPRIKA_OBSERVABILITY_GATEWAY_ADDR.")
}

func registerRepoServerFlags(fs *pflag.FlagSet) {
	fs.String("repo-server-addr", "",
		"Address of the repo server. When set, controllers delegate source resolution/rendering to it.")
	fs.String("repo-workdir", "",
		"Working directory for the repo server. Only used in 'repo-server' mode.")
	fs.String("observability-gateway-addr", "",
		"Address of the observability gateway (e.g. http://paprika-observability-gateway.paprika-e2e.svc.cluster.local:8090). "+
			"When set, the console's observability usage surface proxies the gateway's per-tool counters; "+
			"when empty, GetObservabilityUsage answers NOT_CONFIGURED.")
	fs.Duration("obs-provider-probe-interval", 5*time.Minute,
		"How often the observability gateway probes registered providers and writes reachability status onto their CRs (0 disables status writes)")
	fs.String("execution-journal-dir", "",
		"Directory for durable append-oriented deployment execution journal storage (empty disables durable journal recording).")
	fs.String("execution-journal-k8s-configmap", "",
		"Optional Kubernetes ConfigMap name in --operator-namespace mirroring --execution-journal-dir across pod restarts without requiring a PVC.")
	fs.String("execution-journal-url", "",
		"Internal base URL of the API server's execution journal ingest listener, used in split mode by operator controllers. Mutually exclusive with --execution-journal-dir.")
	fs.String("execution-journal-token-file", "",
		"Path to the bearer token protecting the internal execution journal ingest endpoint (required with --execution-journal-url; optional dedicated token on the API server internal listener).")
}

// registerObservabilityCapacityFlags sizes the observability gateway's query
// path. The defaults are the built-in values, so an unset flag changes nothing.
// resolveObservabilityCapacity (cmd/main_observability_gateway.go) checks the
// combination at startup and logs where each derived value came from.
// docs/guides/observability-gateway.md ("End-to-end capacity") has the table.
// Duration flags in a --config file need a unit: a bare integer is read as
// nanoseconds.
func registerObservabilityCapacityFlags(fs *pflag.FlagSet) {
	fs.Int("observability-query-concurrency", 4,
		"Observability queries executing at once across all providers, per gateway process (1-1024). "+
			"Also the default for the work pool, and the cap on the dashboard pool.")
	fs.Int("observability-query-provider-concurrency", 0,
		"Observability queries executing at once per provider (1 to observability-query-concurrency). "+
			"0 means min(2, observability-query-concurrency). Provider listing runs under the same per-provider bulkhead as the 'catalog' pseudo-provider, so 1 also serialises listings.")
	fs.Int("observability-query-queue", 32,
		"Observability queries waiting for an execution slot across all providers (0-65536). 0 rejects at once when the budget is full, and then the provider queue must also be 0.")
	fs.Int("observability-query-provider-queue", 8,
		"Observability queries waiting for one provider's slot. Must not exceed observability-query-queue.")
	fs.Duration("observability-query-queue-wait", 5*time.Second,
		"Longest an observability query waits for an execution slot. Must be above 0 and below the 30s request timeout. The 30s execution budget starts after the wait, so one MCP request can take the admission wait + 2s MCP rate queue + this wait + 30s. The sum must not exceed 40s, which leaves 5s before the 45s HTTP write timeout.")
	fs.Int("observability-http-work-slots", 0,
		"HTTP slots for MCP data-tool requests (0-65536). 0 means observability-query-concurrency. Explicit values may go up to concurrency + queue, beyond which the budget refuses first. Up to observability-query-queue requests may wait at the edge for a slot, so the edge holds the same burst the budget can queue (4 running + 32 waiting at defaults).")
	fs.Int("observability-http-catalog-slots", 0,
		"HTTP slots for provider discovery and MCP handshakes (0-65536). 0 follows observability-http-work-slots. Keep it large enough that handshakes are not queued behind data requests.")
	fs.Int("observability-http-dashboard-slots", 0,
		"HTTP slots for orchestration tools, query_dashboard and render_dashboard, which run nested data requests (0-65536). 0 means min(2, observability-query-concurrency). Explicit values may go up to observability-query-concurrency. This pool does not follow the per-provider flag.")
	fs.Int("observability-http-intake-slots", 0,
		"Slots held while a request body is read and classified, released before its pool wait (0-65536). 0 means twice observability-http-work-slots. Intake is not a cap on all in-flight requests.")
	fs.Duration("observability-http-admission-wait", time.Second,
		"One deadline per request, shared by its intake and pool waits. Must be at most 5s. 0s refuses at once. A refused request gets 429 with Retry-After: 1. Must not exceed observability-query-queue-wait.")
}

func buildAPIServerOptions(
	authCfg auth.Config,
	authzReader client.Reader,
	k8sClient kubernetes.Interface,
	auditLogEnabled bool,
	projectValidator *governance.ProjectValidator,
	policyEvaluator *governance.PolicyEvaluator,
	restConfig *rest.Config,
) ([]apiserver.ServerOption, error) {
	opts := []apiserver.ServerOption{
		apiserver.WithGovernanceValidator(projectValidator),
		apiserver.WithGovernancePolicyEvaluator(policyEvaluator),
	}
	if authCfg.Enabled {
		authz, err := auth.BuildAuthorizer(authCfg, authzReader)
		if err != nil {
			return nil, fmt.Errorf("build authorizer: %w", err)
		}
		opts = append(opts, apiserver.WithAuthorizer(authz))
	}
	if auditLogEnabled {
		opts = append(opts, apiserver.WithAuditor(audit.NewLogAuditor()))
	}
	opts = append(opts, apiserver.WithK8sClient(k8sClient))
	if restConfig != nil {
		if dc, err := dynamic.NewForConfig(restConfig); err == nil {
			opts = append(opts, apiserver.WithDynamicClient(dc))
		}
		if mapper, err := apiutil.NewDynamicRESTMapper(restConfig, nil); err == nil {
			opts = append(opts, apiserver.WithRESTMapper(mapper))
		}
	}
	return opts, nil
}

type apiCacheLifecycle interface {
	Start(context.Context) error
	WaitForCacheSync(context.Context) bool
}

type fleetRuntimeLifecycle interface {
	Start(context.Context) error
	WaitReady(context.Context) error
}

// runFleetCacheLifecycle owns the cache, fleet runtime, and main API server
// under one cancelable error group. The main API does not start until the
// cache has synced and the initial fleet snapshot has been installed.
func runFleetCacheLifecycle(
	ctx context.Context,
	apiCache apiCacheLifecycle,
	fleetRuntime fleetRuntimeLifecycle,
	syncTimeout time.Duration,
	serve func(context.Context) error,
) error {
	if syncTimeout <= 0 {
		syncTimeout = defaultCacheSyncTimeout
	}
	lifecycleCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, groupCtx := errgroup.WithContext(lifecycleCtx)
	group.Go(func() error {
		return runLifecycleComponent(groupCtx, "API informer cache", apiCache.Start)
	})
	group.Go(func() error {
		return runLifecycleComponent(groupCtx, "fleet runtime", fleetRuntime.Start)
	})

	started := time.Now()
	syncCtx, syncCancel := context.WithTimeout(groupCtx, syncTimeout)
	if ok := apiCache.WaitForCacheSync(syncCtx); !ok {
		syncErr := syncCtx.Err()
		if syncErr == nil {
			syncErr = errors.New("cache sync failed")
		}
		syncCancel()
		cancel()
		return errors.Join(fmt.Errorf("sync API informer cache within %s: %w", syncTimeout, syncErr), group.Wait())
	}
	metrics.APICacheSyncDuration.Record(groupCtx, time.Since(started).Milliseconds())
	if err := fleetRuntime.WaitReady(syncCtx); err != nil {
		syncCancel()
		cancel()
		return errors.Join(fmt.Errorf("initialize fleet index: %w", err), group.Wait())
	}
	syncCancel()

	group.Go(func() error {
		return runLifecycleComponent(groupCtx, "API server", serve)
	})
	if err := group.Wait(); err != nil {
		return fmt.Errorf("run API lifecycle: %w", err)
	}
	return nil
}

func runLifecycleComponent(
	ctx context.Context,
	name string,
	start func(context.Context) error,
) error {
	if err := start(ctx); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if ctx.Err() == nil {
		return fmt.Errorf("%s stopped unexpectedly", name)
	}
	return nil
}

//nolint:cyclop // API startup assembles the fleet runtime, handler and listeners.
func runAPIMode(ctx context.Context, cfg *cliConfig, scheme *runtime.Scheme, setupLog logr.Logger, probeAddrCh chan<- string) error {
	apiCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	telemetry := observability.NewTelemetry(apiCtx, observability.ConfigFromEnv())
	defer func() { _ = telemetry.Shutdown(apiCtx) }() //nolint:errcheck // shutdown in defer; error is best-effort

	clients, err := buildAPIClients(apiCtx, cfg, scheme, setupLog)
	if err != nil {
		return err
	}
	stopReport, err := keepAPIAccessReport(apiCtx, cfg, clients)
	if err != nil {
		return err
	}
	defer stopReport()
	// One store instance serves both sides: the report handler writes observations
	// and the fleet source reads them. "kubernetes" is nil here, which keeps the
	// status-only path unchanged.
	observationStore, err := newObservationStore(cfg)
	if err != nil {
		return err
	}
	fleetRuntime, err := prepareStandaloneFleetRuntime(apiCtx, clients, scheme, observationStore)
	if err != nil {
		return err
	}

	broker, err := newBrokerFromConfig(apiCtx, cfg.cacheConfig(), setupLog)
	if err != nil {
		return fmt.Errorf("create event broker: %w", err)
	}
	defer broker.Close()

	bundle, err := buildConnectHandler(apiCtx, clients.client, clients.k8sClient, clients.restConfig, broker, clients.fleetReader, clients.authCfg, clients.authzReader, clients.interceptor, cfg, setupLog)
	if err != nil {
		return err
	}
	paprikaServer := bundle.server
	connectHandler := bundle.connectHandler

	// The hub lives here in split mode: satellites connect to the API server's
	// public route, so this process is the only one that can answer "is this
	// cluster's link up".
	hub := newInstrumentedHub()
	mcpBackend := http.NewServeMux()
	mcpBackend.Handle("/", connectHandler)
	bundle.streamRegistrar(mcpBackend)
	extraMuxHandlers, mcpCache, err := buildAPIExtraMuxHandlers(apiCtx, cfg, mcpBackend, clients, setupLog, hub, observationStore)
	defer closeMCPCacheIfPresent(mcpCache, setupLog)
	if err != nil {
		return err
	}
	extraMuxHandlers = append(extraMuxHandlers, bundle.workflowRegistrar, bundle.intelligenceRegistrar, bundle.streamRegistrar)

	ready := fleetReadyChecker(clients.fleetReader)
	mux, muxErr := buildAPIMux(connectHandler, paprikaServer.Broker(), setupLog, ready, extraMuxHandlers...)
	if muxErr != nil {
		return fmt.Errorf("build API mux: %w", muxErr)
	}
	wrappedHandler := otelhttp.NewHandler(apiserver.MetricsMiddleware(mux), "paprika-http")
	healthMux := buildHealthMux(setupLog, ready)

	healthSrv := buildHealthProbeServer(healthMux, cfg.ProbeAddr)
	go func() {
		if srvErr := runHTTPServer(apiCtx, healthSrv, "health probe server", setupLog, probeAddrCh, false, 0); srvErr != nil {
			setupLog.Error(srvErr, "Health probe server exited with error")
		}
	}()

	startMetricsServer(apiCtx, cfg.MetricsAddr, setupLog)
	startPprofServer(apiCtx, cfg.PprofAddr, setupLog)
	if err := startInternalDispatchServer(apiCtx, cfg, hub, bundle.executionJournal, setupLog); err != nil {
		return err
	}

	// The api-server serves the console on --ui-bind-address, so it gets the same
	// authentication warning that operator mode logs for its console.
	warnConsoleAuthDisabled(setupLog, cfg.UIAddr, clients.authCfg.Enabled)
	if clients.cacheBundle == nil {
		startWorkflowRunWorker(apiCtx, clients.client, cfg.APINamespace, bundle.executionJournal, setupLog)
		return startAPIServer(apiCtx, wrappedHandler, cfg.UIAddr, cfg.APIMaxConns, setupLog)
	}
	return runFleetCacheLifecycle(
		apiCtx,
		clients.cacheBundle.Cache,
		fleetRuntime,
		cfg.CacheSyncTimeout,
		func(ctx context.Context) error {
			setupLog.Info("API informer cache and fleet index ready")
			startWorkflowRunWorker(ctx, clients.client, cfg.APINamespace, bundle.executionJournal, setupLog)
			return startAPIServer(ctx, wrappedHandler, cfg.UIAddr, cfg.APIMaxConns, setupLog)
		},
	)
}

// startWorkflowRunWorker starts the bounded background WorkflowPlatform run
// worker that leases persisted workflow runs, expires due timer waits, opens
// human-review waits for approval-gated/side-effect steps, and executes safe
// read-only diagnostic steps.
func startWorkflowRunWorker(ctx context.Context, apiClient client.Client, namespace string, executionJournal *journal.Store, setupLog logr.Logger) {
	worker, err := workflows.NewRunWorker(&workflows.WorkerConfig{
		Client:    apiClient,
		Namespace: namespace,
		Journal:   executionJournal,
	})
	if err != nil {
		setupLog.Error(err, "Workflow run worker disabled; failed to initialize")
		return
	}
	go worker.Run(ctx)
	setupLog.Info("Workflow run worker started", "namespace", namespace)
}

// startInternalDispatchServer serves the component-to-component routes when the
// operator asked for them. An address without a token is refused at startup: a
// listener that came up without one would be reachable by anything in the
// cluster and would push manifests into satellites or inject execution journal
// records.
func startInternalDispatchServer(ctx context.Context, cfg *cliConfig, hub *satellitecontrol.Hub, executionJournal *journal.Store, setupLog logr.Logger) error {
	if cfg.InternalBindAddr == "" {
		return nil
	}
	handler, err := buildInternalDispatchHandler(cfg, hub, executionJournal)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.InternalBindAddr,
		Handler:           handler,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}
	go func() {
		if srvErr := runHTTPServer(ctx, srv, "internal dispatch server", setupLog, nil, false, 0); srvErr != nil {
			setupLog.Error(srvErr, "Internal dispatch server exited with error")
		}
	}()
	return nil
}

func buildInternalDispatchHandler(cfg *cliConfig, hub *satellitecontrol.Hub, executionJournal *journal.Store) (http.Handler, error) {
	internalToken, err := readComponentToken(strings.TrimSpace(cfg.InternalTokenFile))
	if err != nil {
		return nil, err
	}
	journalToken, err := readComponentToken(strings.TrimSpace(cfg.ExecutionJournalTokenFile))
	if err != nil {
		return nil, err
	}
	if journalToken == "" && executionJournal != nil {
		journalToken = internalToken
	}
	if internalToken == "" && journalToken == "" {
		return nil, errors.New("--internal-bind-address requires --internal-token-file or --execution-journal-token-file")
	}

	mux := http.NewServeMux()
	if hub != nil && internalToken != "" {
		mux.Handle(satellitecontrol.InternalDispatchPrefix, satellitecontrol.NewInternalHandler(hub, internalToken))
	}
	if journalToken != "" {
		mux.Handle(journal.InternalIngestPrefix, journal.NewInternalHandler(executionJournal, journalToken))
	}
	return mux, nil
}

// buildAPIExtraMuxHandlers assembles the registrars mounted onto the shared
// API mux alongside the Connect handler — auth, the GitHub Actions token
// exchange, and (when enabled) MCP — split out of runAPIMode to keep that
// function under the repo's cyclop budget.
//
// It also returns the MCP cache it creates (nil when MCP is disabled) so
// the caller can close it on shutdown — this function only builds the
// handlers that reference the cache, it does not own the server's
// lifetime, so it must not close the cache itself.
func buildAPIExtraMuxHandlers(
	apiCtx context.Context,
	cfg *cliConfig,
	connectHandler http.Handler,
	clients *apiClients,
	setupLog logr.Logger,
	hub *satellitecontrol.Hub,
	observationStore obsstore.Store,
) ([]func(*http.ServeMux), *cache.Cache, error) {
	mcpHandlers, identities, mcpCache, err := buildAPIMCPSurface(apiCtx, cfg, connectHandler, clients, setupLog)
	if err != nil {
		return nil, mcpCache, err
	}
	extraMuxHandlers, err := buildAuthHandlers(apiCtx, clients.authCfg, clients.authzReader, cfg, recordSignIns(identities))
	if err != nil {
		return nil, mcpCache, err
	}
	githubExchangeHandlers, err := buildGitHubActionsTokenExchangeHandlers(apiCtx, cfg, clients.k8sClient)
	if err != nil {
		return nil, mcpCache, err
	}
	extraMuxHandlers = append(extraMuxHandlers, githubExchangeHandlers...)
	dashboard, err := buildTautauDashboardHandler(apiCtx, clients.authCfg, clients.authzReader)
	if err != nil {
		return nil, mcpCache, err
	}
	extraMuxHandlers = append(extraMuxHandlers, dashboard...)
	satelliteRegistrar, err := satelliteMuxRegistrar(clients.restConfig, clients.client.Scheme(), hub, observationStore)
	if err != nil {
		return nil, mcpCache, err
	}
	extraMuxHandlers = append(extraMuxHandlers, satelliteRegistrar)
	return append(extraMuxHandlers, mcpHandlers...), mcpCache, nil
}

// buildAPIMCPSurface builds the fleet MCP surface, when enabled, and the store
// that sign-ins are recorded in. That store can exist with the fleet surface
// disabled: a gateway-only install still needs the API server's sign-ins. The
// returned cache is the caller's to close, on error too.
func buildAPIMCPSurface(ctx context.Context, cfg *cliConfig, connectHandler http.Handler, clients *apiClients, setupLog logr.Logger) (
	handlers []func(*http.ServeMux), identities *mcp.IdentityStore, mcpCache *cache.Cache, err error,
) {
	var clientRegistry mcp.DynamicClientRegistry
	if cfg.MCPEnabled {
		if mcpCache, err = newAPIMCPCache(ctx, cfg, clients, setupLog); err != nil {
			return nil, nil, mcpCache, err
		}
		if clientRegistry, err = newMCPClientRegistry(ctx, cfg, clients.client, "/mcp"); err != nil {
			return nil, nil, mcpCache, err
		}
	}
	if identities, err = newAPIMCPIdentityStore(ctx, cfg, clients, mcpCache); err != nil {
		return nil, nil, mcpCache, err
	}
	handlers, err = buildMCPHandlers(ctx, cfg, connectHandler, clients.authCfg, mcpCache, clientRegistry, identities)
	if err != nil {
		return nil, nil, mcpCache, err
	}
	return handlers, identities, mcpCache, nil
}

// closeMCPCacheIfPresent closes the MCP cache built by
// buildAPIExtraMuxHandlers, if any (mcpCache is nil whenever MCP is
// disabled, or when buildAPIExtraMuxHandlers failed before creating one).
// Split out of runAPIMode, and always deferred unconditionally, so the
// nil check does not add a branch to runAPIMode itself and push it over
// the repo's cyclop budget.
func closeMCPCacheIfPresent(mcpCache *cache.Cache, setupLog logr.Logger) {
	if mcpCache == nil {
		return
	}
	if closeErr := mcpCache.Close(); closeErr != nil {
		setupLog.Error(closeErr, "Failed to close MCP cache")
	}
}

func prepareStandaloneFleetRuntime(
	ctx context.Context,
	clients *apiClients,
	scheme *runtime.Scheme,
	observationStore obsstore.Store,
) (*fleet.Runtime, error) {
	if clients.cacheBundle == nil {
		return nil, nil
	}
	fleetIndex := fleet.NewIndex()
	fleetStore := fleet.NewCacheStore(clients.cacheBundle.Cache, scheme)
	fleetRuntime, err := fleet.NewRuntime(clients.cacheBundle.Cache, fleetStore, fleetIndex)
	if err != nil {
		return nil, fmt.Errorf("build fleet index runtime: %w", err)
	}
	if err = fleetRuntime.Register(ctx); err != nil {
		return nil, fmt.Errorf("register fleet index informers: %w", err)
	}
	satelliteSource, err := fleet.NewClusterSatelliteSource(ctx, clients.cacheBundle.Cache)
	if err != nil {
		return nil, fmt.Errorf("build satellite fleet source: %w", err)
	}
	if observationStore != nil {
		// Applications come from the store; identity and connection state still
		// come from the registration.
		satelliteSource.SetObservationReader(observationStore)
	}
	clients.fleetReader, err = fleet.NewSatelliteReader(fleetRuntime.Reader(), satelliteSource)
	if err != nil {
		return nil, fmt.Errorf("build combined fleet reader: %w", err)
	}
	return fleetRuntime, nil
}

type apiClients struct {
	client      client.Client
	k8sClient   kubernetes.Interface
	restConfig  *rest.Config
	authCfg     auth.Config
	authzReader client.Reader
	interceptor connect.Interceptor
	cacheBundle *apiCacheBundle
	fleetReader fleet.Reader
}

//nolint:cyclop // Each client the API needs is built, and can fail, in turn.
func buildAPIClients(ctx context.Context, cfg *cliConfig, scheme *runtime.Scheme, setupLog logr.Logger) (*apiClients, error) {
	if err := validateAPINamespace(cfg.APINamespace); err != nil {
		return nil, err
	}
	config, err := buildAPIConfig(cfg.K8sAPIServer, cfg.K8sTokenFile)
	if err != nil {
		return nil, fmt.Errorf("build API config: %w", err)
	}

	var (
		apiClient   client.Client
		cacheBundle *apiCacheBundle
		fleetReader fleet.Reader
	)
	if cfg.APICacheEnabled {
		cacheBundle, err = createAPICacheBundle(ctx, config, scheme, cfg.APINamespace)
		if cacheBundle != nil {
			apiClient = cacheBundle.Client
		}
	} else {
		setupLog.Info("API informer cache disabled; using direct Kubernetes client")
		apiClient, err = createAPIClient(config, scheme)
		fleetReader = fleet.NewUnavailableReader(apiCacheDisabledReason)
	}
	if err != nil {
		return nil, fmt.Errorf("create API client: %w", err)
	}
	apiClient = namespaceScopedAPIClient(apiClient, cfg.APINamespace)

	k8sClient, err := createK8sClient(config)
	if err != nil {
		return nil, err
	}

	authCfg, err := authConfigFrom(cfg)
	if err != nil {
		return nil, err
	}
	// Prefer the informer cache for authorization reads so ProjectAuthorizer
	// can resolve AppProjects straight from the informer store instead of a
	// deep copy per check — this lookup runs per candidate per request.
	authzReader := client.Reader(apiClient)
	if cacheBundle != nil && cfg.APINamespace == "" {
		authzReader = cacheBundle.Cache
	}
	authInterceptor, err := auth.Interceptor(ctx, authCfg, authzReader)
	if err != nil {
		return nil, fmt.Errorf("failed to build auth interceptor: %w", err)
	}

	return &apiClients{
		client:      apiClient,
		k8sClient:   k8sClient,
		restConfig:  config,
		authCfg:     authCfg,
		authzReader: authzReader,
		interceptor: authInterceptor,
		cacheBundle: cacheBundle,
		fleetReader: fleetReader,
	}, nil
}

type connectBundle struct {
	server                *apiserver.PaprikaServer
	connectHandler        http.Handler
	executionJournal      *journal.Store
	workflowRegistrar     func(*http.ServeMux)
	intelligenceRegistrar func(*http.ServeMux)
	streamRegistrar       func(*http.ServeMux)
}

func buildConnectHandler(ctx context.Context, apiClient client.Client, k8sClient kubernetes.Interface, restConfig *rest.Config, broker *events.Broker, fleetReader fleet.Reader, authCfg auth.Config, authzReader client.Reader, authInterceptor connect.Interceptor, cfg *cliConfig, setupLog logr.Logger) (*connectBundle, error) {
	resolver := governance.NewProjectResolver(apiClient)
	projectValidator := governance.NewProjectValidator(resolver, governance.NewClusterResolver(apiClient), nil)
	if cfg.protectsAccess() {
		projectValidator.ProtectAccess()
	}
	policyEvaluator := governance.NewPolicyEvaluator(apiClient)

	opts, err := buildAPIServerOptions(authCfg, authzReader, k8sClient, cfg.AuditLogEnabled, projectValidator, policyEvaluator, restConfig)
	if err != nil {
		return nil, err
	}
	opts = append(opts, apiserver.WithFleetIndex(fleetReader))
	capacityRegistry, err := buildCapacityRegistry(apiClient)
	if err != nil {
		return nil, err
	}
	opts = append(opts,
		apiserver.WithCapacityProviders(capacityRegistry),
		apiserver.WithControlPlaneNamespace(cfg.OperatorNamespace),
		apiserver.WithObservabilityGateway(cfg.ObservabilityGatewayAddr, authCfg.TokenSecret, cfg.MCPPublicURL),
		apiserver.WithLogStreamLimit(cfg.APILogStreamLimit),
	)
	journalStore, jErr := openLocalExecutionJournal(ctx, cfg, k8sClient)
	if jErr != nil {
		return nil, jErr
	}
	if journalStore != nil {
		opts = append(opts, apiserver.WithExecutionJournal(journalStore))
	}
	streamEngine := startRuntimeStreamEngine(ctx, restConfig, setupLog)
	opts = append(opts, apiserver.WithStreamEngine(streamEngine))
	paprikaServer := apiserver.NewPaprikaServer(apiClient, broker, opts...)

	otelInterceptor, err := otelconnect.NewInterceptor()
	if err != nil {
		return nil, fmt.Errorf("otelconnect interceptor: %w", err)
	}

	const (
		maxMsgBytes      = 10 * 1024 * 1024 // 10 MiB
		compressMinBytes = 1024
	)
	connectOpts := []connect.HandlerOption{
		connect.WithInterceptors(otelInterceptor, apiserver.K8sErrorInterceptor(), authInterceptor, paprikaServer.AuditInterceptor()),
		connect.WithReadMaxBytes(maxMsgBytes),
		connect.WithCompressMinBytes(compressMinBytes),
	}
	_, connectHandler := v1connect.NewPaprikaServiceHandler(paprikaServer, connectOpts...)
	return &connectBundle{
		server:                paprikaServer,
		connectHandler:        connectHandler,
		executionJournal:      journalStore,
		workflowRegistrar:     apiserver.WorkflowPlatformMuxRegistrar(paprikaServer, connectOpts...),
		intelligenceRegistrar: apiserver.IntelligenceMuxRegistrar(paprikaServer, connectOpts...),
		streamRegistrar:       apiserver.StreamMuxRegistrar(paprikaServer, connectOpts...),
	}, nil
}

// startRuntimeStreamEngine boots Paprika's activity-driven real-time stream
// engine backed by Kubernetes protobuf built-in watchers, protobuf
// PartialObjectMetadata CRD watchers, dynamic pod log tailing, and optional
// Insights alert polling.
func applyStreamCaptureEnv(cfg *stream.FlightRecorderConfig) {
	if captureDir := strings.TrimSpace(os.Getenv("PAPRIKA_STREAM_CAPTURE_DIR")); captureDir != "" {
		cfg.Dir = captureDir
	}
	if rawMB := strings.TrimSpace(os.Getenv("PAPRIKA_STREAM_CAPTURE_MAX_MB")); rawMB != "" {
		if mb, err := strconv.ParseInt(rawMB, 10, 64); err == nil && mb > 0 {
			cfg.MaxDiskBytes = mb << 20
		}
	}
	if rawMax := strings.TrimSpace(os.Getenv("PAPRIKA_STREAM_CAPTURE_MAX_CAPSULES")); rawMax != "" {
		if n, err := strconv.Atoi(rawMax); err == nil && n > 0 {
			cfg.MaxCapsules = n
		}
	}
}

func startRuntimeStreamEngine(ctx context.Context, restConfig *rest.Config, setupLog logr.Logger) *stream.Engine {
	streamCfg := stream.DefaultConfig()
	applyStreamCaptureEnv(&streamCfg.FlightRecorder)
	eng := stream.NewEngine(&streamCfg)
	go func() {
		<-ctx.Done()
		eng.Close()
	}()
	if restConfig != nil {
		streamer := stream.NewK8sStreamer(eng)
		if err := streamer.AttachCluster(ctx, &stream.ClusterSource{
			Name:       "in-cluster",
			RestConfig: restConfig,
		}); err != nil {
			setupLog.Error(err, "Failed to attach in-cluster protobuf/CRD streamer")
		} else {
			go streamer.RunLogTailer(ctx)
		}
	}
	if insightsURL := strings.TrimSpace(os.Getenv("PAPRIKA_INSIGHTS_URL")); insightsURL != "" {
		poller := stream.NewTelemetryPoller(eng, &stream.TelemetryPollerConfig{
			InsightsURL:   insightsURL,
			InsightsToken: os.Getenv("PAPRIKA_INSIGHTS_TOKEN"),
			ClusterName:   "in-cluster",
		})
		go poller.Run(ctx)
	}
	return eng
}

// buildCapacityRegistry registers the capacity providers this build ships.
//
// Both read a cluster through the same two seams: one client cache, so a
// fleet's connection pools stay warm across requests, and one cluster config
// resolver, so a read scoped to a remote fleet cluster is served from that
// cluster's own credentials rather than from the control plane's. A provider
// registered here is still inert until an operator binds it — a CapacityProvider
// plus a DataProviderBinding — which is what keeps "installed" and "configured"
// different facts.
func buildCapacityRegistry(apiClient client.Client) (*dataprovider.Registry, error) {
	clients := kube.NewClients()
	configs := clusterconfig.NewResolver(apiClient)

	registry := dataprovider.NewRegistry()
	for _, source := range []dataprovider.CapacitySource{
		dataprovider.NewKubernetesCapacity(clients, configs),
		dataprovider.NewMetricsServer(clients, configs),
	} {
		if err := registry.RegisterCapacity(source); err != nil {
			return nil, fmt.Errorf("registering capacity provider: %w", err)
		}
	}

	return registry, nil
}

func buildTautauDashboardHandler(ctx context.Context, cfg auth.Config, reader client.Reader) ([]func(*http.ServeMux), error) {
	address := os.Getenv("PAPRIKA_TAUTAU_DASHBOARD_URL")
	if address == "" {
		return nil, nil
	}
	handler, err := apiserver.NewUsageDashboardHandler(ctx, cfg, reader, address, "tautau")
	if err != nil {
		return nil, fmt.Errorf("configure tautau dashboard: %w", err)
	}
	return []func(*http.ServeMux){func(mux *http.ServeMux) {
		mux.Handle(apiserver.TautauDashboardPath, handler)
	}}, nil
}

// onSignIn, when set, is told of every completed login and session renewal.
func buildAuthHandlers(ctx context.Context, authCfg auth.Config, reader client.Reader, cfg *cliConfig, onSignIn auth.SignInObserver) ([]func(*http.ServeMux), error) {
	var handlers []func(*http.ServeMux)
	issuer := ""
	if cfg.ObservabilityGatewayAddr != "" {
		issuer = cfg.MCPPublicURL
		if os.Getenv("PAPRIKA_INSIGHTS_URL") != "" && issuer == "" {
			return nil, errors.New("insights observability integration requires --mcp-public-url matching the gateway issuer")
		}
	}
	insightsHandler, err := apiserver.NewInsightsProxy(ctx, authCfg, os.Getenv("PAPRIKA_INSIGHTS_URL"), os.Getenv("PAPRIKA_INSIGHTS_TOKEN"), apiserver.InsightsProxyOptions{ObservabilityIssuer: issuer, Projects: reader})
	if err != nil {
		return nil, fmt.Errorf("configure Insights proxy: %w", err)
	}
	handlers = append(handlers, func(mux *http.ServeMux) {
		mux.Handle(apiserver.InsightsPrefix+"/", insightsHandler)
	})

	oidcAuth, err := buildConsoleOIDCAuthenticator(ctx, authCfg)
	if err != nil {
		return nil, err
	}
	if oidcAuth != nil {
		oidcAuth.ObserveSignIns(onSignIn)
		handlers = append(handlers, func(mux *http.ServeMux) {
			mux.HandleFunc("/auth/login", oidcAuth.LoginHandler())
			mux.HandleFunc("/auth/token", oidcAuth.TokenHandler())
			mux.HandleFunc("/auth/refresh", oidcAuth.RefreshHandler())
			mux.HandleFunc("/auth/logout", oidcAuth.LogoutHandler())
		})
	}
	handlers = append(handlers, func(mux *http.ServeMux) {
		mux.HandleFunc("/auth/config", auth.PublicConfigHandler(authCfg, oidcAuth))
	})

	if authCfg.BasicAuth != nil && authCfg.Enabled && len(authCfg.TokenSecret) > 0 {
		secret := authCfg.TokenSecret
		basicCfg := *authCfg.BasicAuth
		handlers = append(handlers, func(mux *http.ServeMux) {
			mux.HandleFunc("/auth/basic-login", auth.BasicLoginHandler(basicCfg, secret, onSignIn))
		})
	}

	return handlers, nil
}

func buildConsoleOIDCAuthenticator(ctx context.Context, authCfg auth.Config) (*auth.OIDCAuthenticator, error) {
	if authCfg.OIDC == nil {
		return nil, nil
	}
	oidcAuth, err := auth.NewOIDCAuthenticator(ctx, authCfg.OIDC)
	if err != nil {
		return nil, fmt.Errorf("create OIDC authenticator: %w", err)
	}
	if err := oidcAuth.EnableBrowserSessions(authCfg.TokenSecret); err != nil {
		return nil, fmt.Errorf("configure browser sessions: %w", err)
	}
	return oidcAuth.Only(authCfg.SignIns()), nil
}

func buildGitHubActionsTokenExchangeHandlers(ctx context.Context, cfg *cliConfig, k8sClient kubernetes.Interface) ([]func(*http.ServeMux), error) {
	if !cfg.GitHubActionsTokenExchangeEnabled {
		return nil, nil
	}
	verifier, err := apiserver.NewGitHubActionsTokenVerifier(ctx, cfg.GitHubActionsTokenExchangeAudience)
	if err != nil {
		return nil, fmt.Errorf("create GitHub Actions token verifier: %w", err)
	}
	handler := apiserver.NewGitHubActionsTokenExchangeHandler(&apiserver.GitHubActionsTokenExchangeConfig{
		Audience:                cfg.GitHubActionsTokenExchangeAudience,
		Repository:              cfg.GitHubActionsTokenExchangeRepository,
		Environment:             cfg.GitHubActionsTokenExchangeEnvironment,
		Subject:                 cfg.GitHubActionsTokenExchangeSubject,
		AllowedEventNames:       cfg.GitHubActionsTokenExchangeAllowedEventNames,
		Ref:                     cfg.GitHubActionsTokenExchangeRef,
		AllowedWorkflowRefs:     cfg.GitHubActionsTokenExchangeAllowedWorkflowRefs,
		JobWorkflowRef:          cfg.GitHubActionsTokenExchangeJobWorkflowRef,
		ServiceAccountNamespace: cfg.GitHubActionsTokenExchangeServiceAccountNamespace,
		ServiceAccountName:      cfg.GitHubActionsTokenExchangeServiceAccountName,
		ServiceAccountTokenTTL:  cfg.GitHubActionsTokenExchangeTTL,
	}, verifier, apiserver.NewKubernetesServiceAccountTokenIssuer(k8sClient))

	return []func(*http.ServeMux){
		func(mux *http.ServeMux) {
			mux.Handle("/auth/github-actions/token", handler)
		},
	}, nil
}

// mcpConfirmationTTL is the two-phase destructive-write confirmation
// window, fixed by the design spec at 60s
// (docs/superpowers/specs/2026-09-11-mcp-server-design.md).
const mcpConfirmationTTL = 60 * time.Second

// buildMCPHandlers builds the MCP server's registrars, matching
// buildAuthHandlers' shape so it slots into runAPIMode's extraMuxHandlers
// alongside it. It returns nothing when MCP is disabled (the default,
// TestBuildMCPHandlersReturnsNothingWhenDisabled) and fails loudly rather
// than start MCP without authentication (TestBuildMCPHandlersRequiresAuthEnabled).
//
// Two further checks close carry-forwards from Task 13's review
// (task-15-report.md, CF1 and CF2):
//
//   - CF1: mcp.ServerConfig.Client is deliberately not part of
//     mcp.NewServer's own required-field validation — a server built
//     without one still serves tools/list and the unauthenticated-401 path,
//     it only fails a tools/call, cleanly (see ServerConfig.Client's doc
//     comment). That is the right behaviour for a package that must support
//     Client-less tests, but a PRODUCTION server built here must always
//     carry a real one, or the whole tool surface silently never works.
//     This function always constructs one over connectHandler.
//   - CF2: nothing in the mcp package enforces that its HMAC Secret is the
//     SAME secret the console API's self-signed authenticator validates
//     against. If auth is enabled via OIDC/basic auth alone with no
//     TokenSecret configured, buildAuthnAuthz (internal/api/auth) never
//     builds a self-signed authenticator at all, and every MCP token this
//     server mints — and every bearer /mcp/authorize needs — would be
//     unverifiable. This function asserts authCfg.TokenSecret is non-empty
//     and passes exactly that slice as ServerConfig.Secret.
//
// validateMCPConfig runs buildMCPHandlers' fail-closed preconditions, split
// out to keep buildMCPHandlers itself under the repo's cyclop budget. Every
// check here returns a startup error rather than letting the MCP server run
// in a shape that would silently misbehave (unauthenticated, unverifiable
// tokens, or no cache for confirmations/authorization codes).
func validateMCPConfig(cfg *cliConfig, authCfg auth.Config, mcpCache *cache.Cache) error {
	if !authCfg.Enabled {
		return errors.New("mcp: --mcp-enabled requires --auth-enabled=true; " +
			"refusing to serve an unauthenticated MCP surface")
	}
	if len(authCfg.TokenSecret) == 0 {
		return errors.New("mcp: --mcp-enabled requires a non-empty auth token secret " +
			"(--auth-token-secret / PAPRIKA_AUTH_TOKEN_SECRET); the MCP server signs and verifies " +
			"tokens with the same secret the console API's self-signed authenticator uses")
	}
	if cfg.MCPOAuthClientID == "" {
		return errors.New("mcp: --mcp-oauth-client-id is required when --mcp-enabled=true")
	}
	if len(cfg.MCPOAuthRedirectURIs) == 0 {
		return errors.New("mcp: --mcp-oauth-redirect-uris is required when --mcp-enabled=true")
	}
	if cfg.MCPPublicURL == "" {
		return errors.New("mcp: PAPRIKA_MCP_PUBLIC_URL is required when --mcp-enabled=true; " +
			"it is embedded in RFC 9728/8414 discovery metadata and used as the minted token's " +
			"issuer, so it must be set explicitly to the real externally-reachable URL rather than " +
			"silently defaulting to a loopback address")
	}
	if mcpCache == nil {
		return errors.New("mcp: no cache configured; the MCP server requires one for " +
			"confirmations, authorization codes, and refresh tokens")
	}
	return nil
}

func mcpAuditor(cfg *cliConfig) audit.Auditor {
	if cfg.AuditLogEnabled {
		return audit.NewLogAuditor()
	}
	return audit.NoopAuditor{}
}

// mcpSignals reads where the observability gateway is, for --mcp-include-signals.
func mcpSignals(cfg *cliConfig) (*mcp.SignalsConfig, error) {
	if !cfg.MCPIncludeSignals {
		return nil, nil
	}
	addr := strings.TrimRight(strings.TrimSpace(os.Getenv("PAPRIKA_OBSERVABILITY_GATEWAY_ADDR")), "/")
	if addr == "" {
		return nil, errors.New("mcp: --mcp-include-signals requires PAPRIKA_OBSERVABILITY_GATEWAY_ADDR")
	}
	return &mcp.SignalsConfig{
		Endpoint:  addr + observabilityGatewayRoutePrefix + "/mcp",
		Transport: httpx.ConnectTransport(addr),
		// The gateway offers authoring under the same condition.
		Authoring: os.Getenv("PAPRIKA_INSIGHTS_URL") != "",
	}, nil
}

func buildMCPHandlers(
	ctx context.Context,
	cfg *cliConfig,
	connectHandler http.Handler,
	authCfg auth.Config,
	mcpCache *cache.Cache,
	clientRegistry mcp.DynamicClientRegistry,
	identities *mcp.IdentityStore,
) ([]func(*http.ServeMux), error) {
	if !cfg.MCPEnabled {
		return nil, nil
	}
	if err := validateMCPConfig(cfg, authCfg, mcpCache); err != nil {
		return nil, err
	}

	// OAuth signs access tokens with this deployment's public URL as issuer.
	// Require the same issuer when verifying so tokens from another Paprika
	// instance cannot be replayed here, even if the signing secret is shared.
	authenticator, err := auth.NewSelfSignedAuthenticatorForAudience(authCfg.TokenSecret, mcp.MCPTokenAudience, cfg.MCPPublicURL)
	if err != nil {
		return nil, fmt.Errorf("mcp: build authenticator: %w", err)
	}

	// consoleAuthenticator authenticates the OAuth authorize/consent surface
	// (GET /mcp/authorize, POST /mcp/authorize/consent) as a console user —
	// the same Google OIDC + Paprika self-signed stack the console API
	// itself uses (auth.BuildAuthenticator), never the MCP-audience-only
	// authenticator above. Using that one here would be circular: the only
	// thing that ever mints an MCP-audience token is /mcp/token, which
	// itself requires a code /mcp/authorize issues — no client could ever
	// complete the flow. See mcp.ServerConfig.ConsoleAuthenticator's doc
	// comment for the full rationale.
	consoleAuthenticator, err := auth.BuildAuthenticator(ctx, authCfg)
	if err != nil {
		return nil, fmt.Errorf("mcp: build console authenticator: %w", err)
	}

	agentAuthorizer, err := auth.BuildInstallAuthorizer(&authCfg)
	if err != nil {
		return nil, fmt.Errorf("mcp: build authorizer: %w", err)
	}

	// mcpClient re-enters connectHandler — the SAME otel -> auth -> audit ->
	// PaprikaServer chain that serves console requests — over an in-memory
	// RoundTripper rather than a network call. See the package doc for why:
	// this is what keeps MCP from needing its own, second authorization path.
	inProcHTTP := &http.Client{Transport: mcp.NewInProcessTransport(connectHandler)}
	mcpClient := v1connect.NewPaprikaServiceClient(inProcHTTP, "http://mcp-in-process")
	streamClient := streamv1connect.NewStreamServiceClient(inProcHTTP, "http://mcp-in-process")
	registry, err := fleetToolRegistry(streamClient)
	if err != nil {
		return nil, err
	}

	signals, err := mcpSignals(cfg)
	if err != nil {
		return nil, err
	}

	srv, err := mcp.NewServer(mcp.ServerConfig{
		Signals:               signals,
		Registry:              registry,
		Authenticator:         authenticator.Only(authCfg.SignIns()),
		ConsoleAuthenticator:  consoleAuthenticator,
		SignIns:               authCfg.SignIns(),
		Confirmer:             mcp.NewConfirmer(mcpCache, mcpConfirmationTTL),
		Auditor:               mcpAuditor(cfg),
		Cache:                 mcpCache,
		Secret:                authCfg.TokenSecret,
		PublicURL:             cfg.MCPPublicURL,
		ClientID:              cfg.MCPOAuthClientID,
		RedirectURIs:          cfg.MCPOAuthRedirectURIs,
		AccessTTL:             cfg.MCPAccessTokenTTL,
		RefreshTTL:            cfg.MCPRefreshTokenTTL,
		Identities:            identities,
		SignInMaxAge:          cfg.MCPSignInMaxAge,
		AgentAuthorizer:       agentAuthorizer,
		DynamicClientRegistry: clientRegistry,
		Client:                mcpClient,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp: build server: %w", err)
	}

	return []func(*http.ServeMux){
		func(mux *http.ServeMux) {
			mux.Handle("/mcp", srv.Handler())
		},
		srv.RegisterOAuthRoutes,
	}, nil
}

func fleetToolRegistry(streamClient streamv1connect.StreamServiceClient) (*mcp.Registry, error) {
	registry := mcp.NewRegistry()
	if err := mcp.RegisterReadTools(registry); err != nil {
		return nil, fmt.Errorf("mcp: register read tools: %w", err)
	}
	if err := mcp.RegisterWriteTools(registry); err != nil {
		return nil, fmt.Errorf("mcp: register write tools: %w", err)
	}
	if err := mcp.RegisterStreamTools(registry, streamClient); err != nil {
		return nil, fmt.Errorf("mcp: register stream tools: %w", err)
	}
	return registry, nil
}

func buildWebhookCacheInvalidator(ctx context.Context, cacheCfg cache.Config, setupLog logr.Logger) *cache.Invalidator {
	cacheClient, err := cache.New(ctx, cacheCfg)
	if err != nil {
		setupLog.Error(err, "Failed to create webhook cache client, continuing without cache invalidation")
		return nil
	}
	if pingErr := cacheClient.Ping(ctx); pingErr != nil {
		setupLog.Error(pingErr, "Webhook cache ping failed, continuing without cache invalidation")
		if closeErr := cacheClient.Close(); closeErr != nil {
			setupLog.Error(closeErr, "Failed to close webhook cache client after ping failure")
		}
		return nil
	}
	// Intentionally NOT deferring cacheClient.Close() here — the returned
	// Invalidator wraps the client and its lifetime is managed by the caller.
	return cache.NewInvalidator(cacheClient)
}

func runWebhookMode(ctx context.Context, cfg *cliConfig, webhookAddr, probeAddr, webhookSecret string, scheme *runtime.Scheme, setupLog logr.Logger, cacheCfg cache.Config) error {
	whCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	telemetry := observability.NewTelemetry(whCtx, observability.ConfigFromEnv())
	defer func() { _ = telemetry.Shutdown(whCtx) }() //nolint:errcheck // shutdown in defer; error is best-effort

	config, err := rest.InClusterConfig()
	if err != nil {
		config = ctrl.GetConfigOrDie()
	}
	config = clusterconfig.WithClientRateLimits(config)

	apiClient, err := createAPIClient(config, scheme)
	if err != nil {
		return fmt.Errorf("create API client: %w", err)
	}

	inv := buildWebhookCacheInvalidator(whCtx, cacheCfg, setupLog)

	var repoClient *reposerverclient.Client
	if cfg.RepoServerAddr != "" {
		repoClient = reposerverclient.New(cfg.RepoServerAddr)
	}
	handler := webhookreceiver.NewHandlerWithCacheAndRepo(apiClient, webhookSecret, inv, repoClient)

	mux := http.NewServeMux()
	mux.Handle("/webhook", handler)
	mux.Handle("/healthz", healthzHandler(setupLog))
	mux.Handle("/readyz", healthzHandler(setupLog))

	healthMux := buildHealthMux(setupLog, healthz.Ping)
	healthSrv := buildHealthProbeServer(healthMux, probeAddr)
	go func() {
		if srvErr := runHTTPServer(whCtx, healthSrv, "health probe server", setupLog, nil, false, 0); srvErr != nil {
			setupLog.Error(srvErr, "Health probe server exited with error")
		}
	}()

	startMetricsServer(ctx, cfg.MetricsAddr, setupLog)
	startPprofServer(ctx, cfg.PprofAddr, setupLog)

	server := &http.Server{
		Addr:              webhookAddr,
		Handler:           mux,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}
	return runHTTPServer(whCtx, server, "webhook receiver", setupLog, nil, true, 0)
}

func runRepoServerMode(ctx context.Context, addr, probeAddr, workDir, metricsAddr, pprofAddr string, scheme *runtime.Scheme, setupLog logr.Logger, cacheCfg cache.Config, probeAddrCh chan<- string, k8sClient client.Client) error {
	if workDir == "" {
		workDir = "/tmp/paprika-repo"
	}

	c, err := newCacheFromConfig(ctx, cacheCfg, setupLog)
	if err != nil {
		return fmt.Errorf("create cache: %w", err)
	}
	defer func() {
		if closeErr := c.Close(); closeErr != nil {
			setupLog.Error(closeErr, "Failed to close cache")
		}
	}()

	if k8sClient == nil {
		cfg, err := ctrl.GetConfig()
		if err != nil {
			return fmt.Errorf("get k8s config: %w", err)
		}
		k8sClient, err = client.New(clusterconfig.WithClientRateLimits(negotiateProtobuf(cfg)), client.Options{Scheme: scheme})
		if err != nil {
			return fmt.Errorf("create k8s client: %w", err)
		}
	}

	srv := reposerver.NewServerWithClient(workDir, c, k8sClient)

	rsCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	telemetry := observability.NewTelemetry(rsCtx, observability.ConfigFromEnv())
	defer func() { _ = telemetry.Shutdown(rsCtx) }() //nolint:errcheck // shutdown in defer; error is best-effort

	healthMux := buildHealthMux(setupLog, healthz.Ping)
	healthSrv := buildHealthProbeServer(healthMux, probeAddr)
	go func() {
		if srvErr := runHTTPServer(rsCtx, healthSrv, "health probe server", setupLog, probeAddrCh, false, 0); srvErr != nil {
			setupLog.Error(srvErr, "Health probe server exited with error")
		}
	}()

	startMetricsServer(ctx, metricsAddr, setupLog)
	startPprofServer(ctx, pprofAddr, setupLog)

	if err := srv.Run(rsCtx, addr); err != nil {
		return fmt.Errorf("repo server run: %w", err)
	}
	return nil
}

func runAgentMode(ctx context.Context, addr, probeAddr, clusterID, metricsAddr, pprofAddr string, setupLog logr.Logger) error {
	if clusterID == "" {
		clusterID = "default"
	}

	cfg, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("load in-cluster config: %w", err)
	}
	cfg = clusterconfig.WithClientRateLimits(cfg)

	srv, err := agentserver.NewServer(clusterID, cfg)
	if err != nil {
		return fmt.Errorf("create agent server: %w", err)
	}

	agentCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	telemetry := observability.NewTelemetry(agentCtx, observability.ConfigFromEnv())
	defer func() { _ = telemetry.Shutdown(agentCtx) }() //nolint:errcheck // shutdown in defer; error is best-effort

	healthMux := buildHealthMux(setupLog, healthz.Ping)
	healthSrv := buildHealthProbeServer(healthMux, probeAddr)
	go func() {
		if srvErr := runHTTPServer(agentCtx, healthSrv, "health probe server", setupLog, nil, false, 0); srvErr != nil {
			setupLog.Error(srvErr, "Health probe server exited with error")
		}
	}()

	startMetricsServer(ctx, metricsAddr, setupLog)
	startPprofServer(ctx, pprofAddr, setupLog)

	if err := srv.Run(agentCtx, addr); err != nil {
		return fmt.Errorf("agent server run: %w", err)
	}
	return nil
}

// client-go's default rate limit (5 QPS / 10 burst) is tuned for a quiet
// controller; the API server issues uncached reads and writes per request and
// needs the same headroom operator mode sets on its manager config.
const (
	apiClientQPS   = 50
	apiClientBurst = 100
)

func buildAPIConfig(k8sAPIServer, k8sTokenFile string) (*rest.Config, error) {
	if k8sAPIServer == "" {
		config, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("get in-cluster config (use --k8s-api-server): %w", err)
		}
		return negotiateProtobuf(withAPIRateLimits(config)), nil
	}

	token, err := readBearerToken(k8sTokenFile)
	if err != nil {
		return nil, err
	}
	cfg := &rest.Config{
		Host:            k8sAPIServer,
		BearerToken:     token,
		TLSClientConfig: rest.TLSClientConfig{Insecure: false},
	}
	return negotiateProtobuf(withAPIRateLimits(cfg)), nil
}

func withAPIRateLimits(cfg *rest.Config) *rest.Config {
	cfg.QPS = apiClientQPS
	cfg.Burst = apiClientBurst
	return cfg
}

func readBearerToken(k8sTokenFile string) (string, error) {
	if k8sTokenFile == "" {
		// #nosec G304 -- hardcoded in-cluster token path
		data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/token")
		if err != nil {
			return "", fmt.Errorf("no token file or in-cluster token: %w", err)
		}
		return string(data), nil
	}
	// #nosec G304 -- k8sTokenFile is from a command-line flag
	data, err := os.ReadFile(k8sTokenFile)
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	return string(data), nil
}

func createAPIClient(config *rest.Config, scheme *runtime.Scheme) (client.Client, error) {
	apiClient, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create k8s client: %w", err)
	}
	return apiClient, nil
}

type apiCacheBundle struct {
	Cache  crcache.Cache
	Client client.Client
}

// createAPICacheBundle constructs and warms the standalone API cache without
// starting it. Callers must register every informer handler before taking
// ownership of Cache.Start.
func createAPICacheBundle(ctx context.Context, config *rest.Config, scheme *runtime.Scheme, namespace string) (*apiCacheBundle, error) {
	apiCache, err := crcache.New(config, crcache.Options{
		Scheme:            scheme,
		DefaultTransform:  crcache.TransformStripManagedFields(),
		DefaultNamespaces: apiCacheNamespaceOptions(namespace),
	})
	if err != nil {
		return nil, fmt.Errorf("create k8s cache: %w", err)
	}

	warmObjects := []client.Object{
		&pipelinesv1alpha1.Application{},
		&pipelinesv1alpha1.ApplicationSet{},
		&pipelinesv1alpha1.Pipeline{},
		&pipelinesv1alpha1.Release{},
		&pipelinesv1alpha1.Stage{},
		&pipelinesv1alpha1.NotificationConfig{},
		&pipelinesv1alpha1.AnalysisRun{},
		&pipelinesv1alpha1.Artifact{},
		&rolloutsv1alpha1.Rollout{},
		&corev1alpha1.AppProject{},
		&corev1alpha1.Repository{},
		&clustersv1alpha1.Cluster{},
		&featureflagsv1alpha1.FeatureFlag{},
		&featureflagsv1alpha1.FeatureFlagBinding{},
	}
	directReadObjects := []client.Object{&corev1.Secret{}, &corev1.ConfigMap{}}
	if namespace == "" {
		warmObjects = append(warmObjects, &policyv1alpha1.Policy{})
	} else {
		// Policy is cluster-scoped: DefaultNamespaces cannot restrict its
		// informer. A namespace-only identity must not need that watch to
		// start serving. Explicit policy reads still reach Kubernetes and
		// fail closed under its real RBAC instead of inventing an empty set.
		directReadObjects = append(directReadObjects, &policyv1alpha1.Policy{})
	}
	for _, obj := range warmObjects {
		if _, informerErr := apiCache.GetInformer(ctx, obj); informerErr != nil {
			return nil, fmt.Errorf("create informer for %T: %w", obj, informerErr)
		}
	}

	apiClient, err := client.New(config, client.Options{
		Scheme: scheme,
		Cache: &client.CacheOptions{
			Reader: apiCache,
			// Reads of types outside the warmed set would otherwise lazily
			// start cluster-wide informers at request time — a Secret informer
			// caches every Secret in the cluster for what is a keyed GET of a
			// kubeconfig ref, and a ConfigMap informer does the same for the
			// occasional artifact lookup. Route both straight to the API.
			DisableFor: directReadObjects,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create cache-backed k8s client: %w", err)
	}
	return &apiCacheBundle{Cache: apiCache, Client: apiClient}, nil
}

func createK8sClient(config *rest.Config) (kubernetes.Interface, error) {
	k8sClient, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create k8s clientset: %w", err)
	}
	return k8sClient, nil
}

func buildAPIMux(
	connectHandler http.Handler,
	_ *events.Broker,
	log logr.Logger,
	ready healthz.Checker,
	extraHandlers ...func(*http.ServeMux),
) (*http.ServeMux, error) {
	mux := http.NewServeMux()
	mux.Handle("/paprika.v1.PaprikaService/", connectHandler)
	// Raw browser SSE is intentionally disabled until an authorized WatchEvents
	// transport is available. Keep the exact route fail-closed so the UI catch-all
	// cannot accidentally serve index.html with a 200 response.
	mux.Handle("/events", http.NotFoundHandler())
	mux.Handle("/healthz", healthzHandler(log))
	mux.Handle("/readyz", readinessHandler(log, ready))
	// Register extra handlers before the / catch-all so specific routes win.
	for _, h := range extraHandlers {
		h(mux)
	}
	uiHandler, err := apiserver.UIHandler()
	if err != nil {
		return nil, fmt.Errorf("build UI handler: %w", err)
	}
	mux.Handle("/", uiHandler)
	return mux, nil
}

func buildHealthMux(log logr.Logger, ready healthz.Checker) *http.ServeMux {
	healthMux := http.NewServeMux()
	healthMux.Handle("/healthz", healthzHandler(log))
	healthMux.Handle("/readyz", readinessHandler(log, ready))
	return healthMux
}

func fleetReadyChecker(reader fleet.Reader) healthz.Checker {
	return func(_ *http.Request) error {
		if reader == nil {
			return errors.New("fleet reader is not configured")
		}
		return reader.CheckReady()
	}
}

func readinessHandler(log logr.Logger, check healthz.Checker) http.HandlerFunc {
	if check == nil {
		check = healthz.Ping
	}
	return func(w http.ResponseWriter, req *http.Request) {
		if err := check(req); err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			// #nosec G705 -- readiness errors are HTML-escaped and served as plain text.
			if _, writeErr := fmt.Fprintln(w, html.EscapeString(err.Error())); writeErr != nil {
				log.Error(writeErr, "Failed to write readiness response")
			}
			return
		}
		healthzHandler(log)(w, req)
	}
}

func healthzHandler(log logr.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, err := fmt.Fprintln(w, "ok"); err != nil {
			log.Error(err, "Failed to write healthz response")
		}
	}
}

func buildHealthProbeServer(healthMux *http.ServeMux, probeAddr string) *http.Server {
	return &http.Server{
		Addr:              probeAddr,
		Handler:           healthMux,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}
}

func startMetricsServer(ctx context.Context, addr string, setupLog logr.Logger) {
	if addr == "0" || addr == "" {
		return
	}
	mux := http.NewServeMux()
	// The restclient blank import makes client-go emit rest_client_* metrics
	// (request latency, rate-limiter wait, transport cache stats) into the
	// component-base legacy registry — gather it alongside ours so /metrics
	// shows how hard Kubernetes API calls are being throttled. The legacy
	// registry also carries go_*/process_* collectors that our registry
	// already emits, so only the rest_client_* families pass through.
	mux.Handle("/metrics", promhttp.HandlerFor(
		prometheus.Gatherers{
			crmetrics.Registry,
			metrics.PrefixGatherer(legacyregistry.DefaultGatherer, "rest_client_"),
		},
		promhttp.HandlerOpts{},
	))
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}
	go func() {
		setupLog.Info("Starting metrics server", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			setupLog.Error(err, "Metrics server exited with error")
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serverShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			setupLog.Error(err, "Failed to shutdown metrics server")
		}
	}()
}

// registerPprofFlags registers the opt-in profiling server and contention
// sampling flags.
func registerPprofFlags(fs *pflag.FlagSet) {
	fs.String("pprof-bind-address", "", "The address the pprof debug endpoint binds to "+
		"(e.g. 127.0.0.1:6060 serves /debug/pprof/* and /debug/runtime to processes in the pod, and to kubectl port-forward). "+
		"Empty disables it. Off by default because it "+
		"exposes heap, goroutine and execution-trace internals; enable only for profiling.")
	fs.Int("pprof-mutex-profile-fraction", 0,
		"Sampling rate passed to runtime.SetMutexProfileFraction when --pprof-bind-address is enabled "+
			"(0 disables mutex contention profiling; e.g. 5 samples 1 in 5 contention events).")
	fs.Int("pprof-block-profile-rate", 0,
		"Sampling rate in nanoseconds passed to runtime.SetBlockProfileRate when --pprof-bind-address is enabled "+
			"(0 disables goroutine blocking profiling; e.g. 100000 samples waits >=100µs).")
}

// configureRuntimeProfiling enables optional Go mutex and block contention
// sampling when the pprof server is explicitly enabled. Leaving both rates at
// 0 preserves zero runtime profiling overhead in production.
func configureRuntimeProfiling(cfg *cliConfig, setupLog logr.Logger) {
	if cfg == nil || cfg.PprofAddr == "" {
		return
	}
	if cfg.PprofMutexProfileFraction > 0 {
		goruntime.SetMutexProfileFraction(cfg.PprofMutexProfileFraction)
		setupLog.Info("Enabled runtime mutex profiling", "fraction", cfg.PprofMutexProfileFraction)
	}
	if cfg.PprofBlockProfileRate > 0 {
		goruntime.SetBlockProfileRate(cfg.PprofBlockProfileRate)
		setupLog.Info("Enabled runtime block profiling", "rate_ns", cfg.PprofBlockProfileRate)
	}
}

func newPprofMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	mux.HandleFunc("/debug/runtime", handleDebugRuntime)
	return mux
}

// handleDebugRuntime returns a zero-STW runtime/metrics footprint snapshot as
// JSON for live profiling and memory-pressure triage without invoking
// runtime.ReadMemStats.
func handleDebugRuntime(w http.ResponseWriter, _ *http.Request) {
	payload, err := json.Marshal(metrics.ReadRuntimeFootprint())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(payload); err != nil {
		ctrl.Log.WithName("pprof").Error(err, "failed to write /debug/runtime response")
	}
}

// startPprofServer serves the net/http/pprof handlers and /debug/runtime on
// their own listener, gated by --pprof-bind-address. The handlers expose heap,
// goroutine, mutex, block and execution-trace internals, so the listener is
// unauthenticated and must stay off in anything but a deliberate profiling
// session. Disabled when addr is empty.
func startPprofServer(ctx context.Context, addr string, setupLog logr.Logger) {
	if addr == "" {
		return
	}
	mux := newPprofMux()
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	}
	go func() {
		setupLog.Info("Starting pprof server", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			setupLog.Error(err, "pprof server exited with error")
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serverShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			setupLog.Error(err, "Failed to shutdown pprof server")
		}
	}()
}

func startAPIServer(ctx context.Context, handler http.Handler, uiAddr string, maxConns int, log logr.Logger) error {
	server := httpx.WithH2C(&http.Server{
		Addr:              uiAddr,
		Handler:           handler,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       apiServerIdleTimeout,
		MaxHeaderBytes:    apiServerMaxHeaderBytes,
	})
	return runHTTPServer(ctx, server, "API server", log, nil, true, maxConns)
}

func runHTTPServer(ctx context.Context, srv *http.Server, name string, log logr.Logger, boundAddrCh chan<- string, useMTLS bool, maxConns int) error {
	go func() {
		<-ctx.Done()
		// Use WithoutCancel so the shutdown deadline is independent of the
		// already-cancelled parent context while preserving its values.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serverShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error(err, "Failed to shutdown server", "name", name)
		}
	}()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("%s listen error: %w", name, err)
	}
	if maxConns > 0 {
		ln = netutil.LimitListener(ln, maxConns)
	}
	if boundAddrCh != nil {
		select {
		case boundAddrCh <- ln.Addr().String():
		case <-ctx.Done():
		}
	}
	log.Info("Starting "+name, "addr", ln.Addr().String())
	return serveListener(ln, srv, name, useMTLS, log)
}

// serveListener serves HTTP on ln, optionally with TLS (and mutual TLS when
// PAPRIKA_TLS_CA is configured) when useMTLS is true and the mTLS env vars are
// set. It falls back to plaintext serving otherwise.
func serveListener(ln net.Listener, srv *http.Server, name string, useMTLS bool, log logr.Logger) error {
	if useMTLS {
		cert, key, tlsCfg, ok, err := mtls.ServerTLSConfig()
		if err != nil {
			return fmt.Errorf("%s tls config error: %w", name, err)
		}
		if ok {
			mtls.ApplyToServer(srv, tlsCfg)
			log.Info("Starting "+name+" with TLS", "cert", cert, "key", key, "requireClientCert", tlsCfg.ClientCAs != nil)
			if err := srv.ServeTLS(ln, cert, key); err != nil && err != http.ErrServerClosed {
				return fmt.Errorf("%s error: %w", name, err)
			}
			return nil
		}
	}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("%s error: %w", name, err)
	}
	return nil
}

func newBrokerFromConfig(ctx context.Context, cacheCfg cache.Config, log logr.Logger) (*events.Broker, error) {
	if cacheCfg.Backend != cache.BackendRedis {
		return events.NewBroker(log), nil
	}
	client := redis.NewClient(&redis.Options{
		Addr:     cacheCfg.RedisAddr,
		Password: cacheCfg.RedisPassword,
		DB:       cacheCfg.RedisDB,
	})
	if err := client.Ping(ctx).Err(); err != nil {
		if closeErr := client.Close(); closeErr != nil {
			return nil, fmt.Errorf("redis ping failed; close failed: %w", errors.Join(err, closeErr))
		}
		return nil, fmt.Errorf("redis ping failed: %w", err)
	}
	broker, err := events.NewRedisBrokerWithContext(ctx, client, log)
	if err != nil {
		return nil, fmt.Errorf("create redis event broker: %w", err)
	}
	return broker, nil
}

func newCacheFromConfig(ctx context.Context, cacheCfg cache.Config, setupLog logr.Logger) (*cache.Cache, error) {
	c, err := cache.New(ctx, cacheCfg)
	if err != nil {
		return nil, fmt.Errorf("create cache: %w", err)
	}
	if pingErr := c.Ping(ctx); pingErr != nil {
		setupLog.Error(pingErr, "Cache ping failed, falling back to in-memory")
		if closeErr := c.Close(); closeErr != nil {
			setupLog.Error(closeErr, "Failed to close cache after ping failure")
		}
		c, err = cache.New(ctx, cache.Config{Backend: cache.BackendMemory})
		if err != nil {
			return nil, fmt.Errorf("create in-memory cache: %w", err)
		}
		return c, nil
	}
	return c, nil
}

// protectsAccess reports whether applications need their project's leave to
// deploy AppProjects. The controller has no auth settings of its own in split
// mode, so the chart tells it separately.
func (cfg *cliConfig) protectsAccess() bool {
	return cfg.AuthProtectAccess || (cfg.AuthEnabled && auth.Mode(cfg.AuthAuthorizationMode) == auth.ModeEnforce)
}

// authConfigFrom reads the auth settings every server mode shares.
func authConfigFrom(cfg *cliConfig) (auth.Config, error) {
	authCfg, err := buildAuthConfig(cfg.AuthEnabled, cfg.AuthBasicUsername, cfg.AuthBasicPassword, cfg.AuthBasicPasswordHash,
		cfg.AuthOIDCIssuerURL, cfg.AuthOIDCClientID, cfg.AuthOIDCClientSecret, cfg.AuthOIDCRedirectURL,
		cfg.AuthTokenSecret, cfg.AuthRBACRules)
	if err != nil || !authCfg.Enabled {
		return authCfg, err
	}
	authCfg.Roles = &auth.RoleConfig{
		Mode: auth.Mode(cfg.AuthAuthorizationMode), AgentRole: auth.Role(cfg.AuthAuthorizationAgentRole), Refusals: auth.NewRefusalReport(),
	}
	if cfg.AuditLogEnabled {
		authCfg.Roles.Refused = apiserver.AuditRefusals(audit.NewLogAuditor())
	}
	if cfg.AuthAuthorizationOwners != "" {
		if err = json.Unmarshal([]byte(cfg.AuthAuthorizationOwners), &authCfg.Roles.Owners); err != nil {
			return auth.Config{}, fmt.Errorf("parse auth.authorization.owners: %w", err)
		}
	}
	if authCfg.Roles.SignIns, err = signInListFrom(cfg.AuthAllowedSubjects, &authCfg); err != nil {
		return auth.Config{}, err
	}
	return authCfg, nil
}

func signInListFrom(allowed string, authCfg *auth.Config) (*auth.SignInList, error) {
	if allowed == "" {
		return nil, nil
	}
	var subjects []string
	if err := json.Unmarshal([]byte(allowed), &subjects); err != nil {
		// Starting without the list would let everyone in.
		return nil, fmt.Errorf("parse auth.allowedSubjects: %w", err)
	}
	list, err := auth.NewSignInList(subjects, authCfg.Roles.Owners)
	if err != nil {
		return nil, fmt.Errorf("read the sign-in list: %w", err)
	}
	if authCfg.BasicAuth != nil {
		list = list.Letting(authCfg.BasicAuth.Username)
	}
	return list, nil
}

func buildAuthConfig(enabled bool, basicUsername, basicPassword, basicPasswordHash, oidcIssuerURL, oidcClientID, oidcClientSecret, oidcRedirectURL, tokenSecret, rbacRules string) (auth.Config, error) {
	cfg := auth.Config{
		Enabled: enabled,
	}
	if !enabled {
		return cfg, nil
	}
	if tokenSecret != "" {
		cfg.TokenSecret = []byte(tokenSecret)
	}
	if basicUsername != "" {
		passHash := basicPasswordHash
		if passHash == "" && basicPassword != "" {
			h, err := bcrypt.GenerateFromPassword([]byte(basicPassword), bcrypt.DefaultCost)
			if err != nil {
				panic(err)
			}
			passHash = string(h)
		}
		cfg.BasicAuth = &auth.BasicAuthConfig{
			Username:     basicUsername,
			PasswordHash: passHash,
		}
	}
	if oidcIssuerURL != "" {
		cfg.OIDC = &auth.OIDCConfig{
			IssuerURL:    oidcIssuerURL,
			ClientID:     oidcClientID,
			ClientSecret: oidcClientSecret,
			RedirectURL:  oidcRedirectURL,
			Scopes:       []string{"openid", "profile", "email"},
		}
	}
	if rbacRules != "" {
		var rules []auth.RBACRule
		if err := json.Unmarshal([]byte(rbacRules), &rules); err != nil {
			// Running without the rules would decide access from project roles
			// alone, which is not what the operator asked for.
			return auth.Config{}, fmt.Errorf("parse --auth-rbac-rules: %w", err)
		}
		cfg.RBACRules = rules
	}
	return cfg, nil
}
