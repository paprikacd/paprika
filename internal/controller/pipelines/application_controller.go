package pipelines

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/log"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/health"
	"github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/observability"
	"github.com/benebsworth/paprika/internal/ratelimit"
	"github.com/benebsworth/paprika/internal/repository"
	"github.com/benebsworth/paprika/internal/sharding"
	"github.com/benebsworth/paprika/internal/syncwindow"
)

const (
	defaultRequeue             = 5 * time.Second
	maxReleaseHistory          = 10
	releaseLabelKey            = "app.paprika.io/release"
	defaultHealthCheckInterval = 30 * time.Second

	// syncAnnotation is the canonical annotation used to request an immediate
	// Application sync. It is set by the API (SyncApplication), webhooks, and
	// users who want to force a refresh.
	syncAnnotation = "paprika.io/sync"

	// legacyWebhookTriggerAnnotation was used by early webhook receiver
	// implementations. Kept for backward compatibility.
	legacyWebhookTriggerAnnotation = "paprika.io/webhook-trigger"

	sourceHashAnnotation     = "paprika.io/source-hash"
	sourceRevisionAnnotation = "paprika.io/source-revision"
	maxKubernetesNameLength  = 63

	// autoRetryCountAnnotation tracks, on a Release, how many times the
	// controller has AUTOMATICALLY resurrected it (terminal -> resync) for the
	// same source hash. Manual syncs (paprika.io/manual-sync) reset it, and a
	// successful completion clears it. Operators may also delete the
	// annotation directly to re-arm automatic retries.
	autoRetryCountAnnotation = "paprika.io/auto-retry-count"

	// maxReleaseAutoRetries caps automatic resurrections of a failing release
	// for the same source hash. Once reached the release is left terminal and
	// the Application gets a ReleaseRetriesExhausted condition until the
	// source hash changes or a manual sync is requested.
	maxReleaseAutoRetries = 3

	// releaseRetriesExhaustedCondition is the Application condition type set
	// when the automatic retry budget for the active release is used up.
	releaseRetriesExhaustedCondition = paprikav1.ConditionReleaseRetriesExhausted

	// retryNeededCondition is the Application condition type set when the active
	// release failed or is parked and needs a new source revision or manual retry.
	retryNeededCondition = paprikav1.ConditionRetryNeeded
)

// applicationPhaseConditionTypes is every ApplicationPhase value written as a
// status condition by setApplicationPhase. They form a mutually exclusive set
// — only the current phase may be True.
var applicationPhaseConditionTypes = []string{
	string(paprikav1.ApplicationPending),
	string(paprikav1.ApplicationBuilding),
	string(paprikav1.ApplicationPromoting),
	string(paprikav1.ApplicationCanarying),
	string(paprikav1.ApplicationVerifying),
	string(paprikav1.ApplicationHealthy),
	string(paprikav1.ApplicationDegraded),
	string(paprikav1.ApplicationFailed),
	string(paprikav1.ApplicationRolledBack),
}

// releaseResyncOrigin distinguishes automatic release resurrections (which
// count toward the auto-retry cap) from operator-requested ones (which reset
// it).
type releaseResyncOrigin string

const (
	releaseResyncAutomatic releaseResyncOrigin = "automatic"
	releaseResyncManual    releaseResyncOrigin = "manual"
)

// maxConcurrentOr resolves a configured worker count, falling back to the
// controller's built-in default when unset or non-positive.
func maxConcurrentOr(configured, fallback int) int {
	if configured > 0 {
		return configured
	}
	return fallback
}

// steadyStateRequeue spreads periodic reconciles over [base/2, base*3/2) so
// applications created together do not requeue in lockstep and burst the
// workqueue. The jitter is a deterministic hash of the application identity,
// stable across polls (random jitter would still cluster over time).
func steadyStateRequeue(app *paprikav1.Application, base time.Duration) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(app.Namespace))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(app.Name))
	// int64(uint32) is always safe; uint32(base) would truncate any base over
	// ~4.29s of nanoseconds and silently collapse the jitter window.
	return base/2 + time.Duration(int64(h.Sum32())%int64(base))
}

// manifestParseCache is a bounded content-addressed cache for
// parseDesiredManifests results. Entries are immutable snapshots with
// management labels pre-stamped for (namespace, appName), so diff callers
// can reuse the parsed objects without DeepCopy allocations.
type manifestParseCache struct {
	mu      sync.Mutex
	entries map[[32]byte][]unstructured.Unstructured
}

const manifestParseCacheMax = 4096

// manifestRenderCache memoizes rendered manifest bytes for templates pinned to
// an immutable content identity (non-empty sourceHash) so steady-state drift
// polls reuse the rendered output without repeating repo-server RPCs every
// interval. Entries expire after manifestRenderCacheTTL and errors are never
// cached.
type manifestRenderCache struct {
	mu      sync.Mutex
	entries map[[32]byte]manifestRenderEntry
	now     func() time.Time
}

type manifestRenderEntry struct {
	manifests []byte
	expires   time.Time
}

const (
	manifestRenderCacheMax = 512
	manifestRenderCacheTTL = 5 * time.Minute
)

func newManifestRenderCache(now func() time.Time) *manifestRenderCache {
	return &manifestRenderCache{
		entries: make(map[[32]byte]manifestRenderEntry),
		now:     now,
	}
}

func manifestRenderCacheKey(tmpl *paprikav1.Template, params map[string]string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(tmpl.Namespace))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(tmpl.Name))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(tmpl.Status.SourceHash))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(tmpl.Status.SourceRevision))
	_, _ = h.Write([]byte{0})
	specRaw, err := json.Marshal(tmpl.Spec)
	if err != nil {
		specRaw = []byte(fmt.Sprintf("%+v", tmpl.Spec))
	}
	_, _ = h.Write(specRaw)
	_, _ = h.Write([]byte{0})
	if len(params) > 0 {
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			_, _ = h.Write([]byte(k))
			_, _ = h.Write([]byte{'='})
			_, _ = h.Write([]byte(params[k]))
			_, _ = h.Write([]byte{0})
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func (c *manifestRenderCache) get(key [32]byte) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !e.expires.After(c.now()) {
		return nil, false
	}
	return e.manifests, true
}

func (c *manifestRenderCache) put(key [32]byte, manifests []byte, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= manifestRenderCacheMax {
		c.entries = make(map[[32]byte]manifestRenderEntry, manifestRenderCacheMax)
	}
	c.entries[key] = manifestRenderEntry{
		manifests: manifests,
		expires:   c.now().Add(ttl),
	}
}

func manifestCacheKey(manifests []byte, namespace, appName string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(namespace))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(appName))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(manifests)
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func (c *manifestParseCache) get(manifests []byte, namespace, appName string) ([]unstructured.Unstructured, bool) {
	key := manifestCacheKey(manifests, namespace, appName)
	c.mu.Lock()
	cached, ok := c.entries[key]
	c.mu.Unlock()
	if !ok {
		return nil, false
	}
	out := make([]unstructured.Unstructured, len(cached))
	copy(out, cached)
	return out, true
}

func (c *manifestParseCache) put(manifests []byte, namespace, appName string, parsed []unstructured.Unstructured) {
	key := manifestCacheKey(manifests, namespace, appName)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= manifestParseCacheMax {
		// Cheap reset: stale entries are rare and re-parsing is bounded.
		c.entries = make(map[[32]byte][]unstructured.Unstructured, manifestParseCacheMax)
	}
	c.entries[key] = parsed
}

func (r *ApplicationReconciler) parsedManifests(manifests []byte, namespace, appName string) []unstructured.Unstructured {
	if r.manifestCache != nil {
		if cached, ok := r.manifestCache.get(manifests, namespace, appName); ok {
			return cached
		}
	}
	parsed := parseDesiredManifests(manifests, namespace)
	stampDesiredManagedLabels(parsed, appName)
	if r.manifestCache != nil {
		r.manifestCache.put(manifests, namespace, appName, parsed)
	}
	out := make([]unstructured.Unstructured, len(parsed))
	copy(out, parsed)
	return out
}

func stampDesiredManagedLabels(objs []unstructured.Unstructured, appName string) {
	for i := range objs {
		labels := objs[i].GetLabels()
		if labels == nil {
			labels = make(map[string]string, 2)
		}
		labels[engine.ManagedByLabelKey] = engine.ManagedByLabelValue
		if appName != "" {
			labels[engine.ApplicationNameLabelKey] = appName
		}
		objs[i].SetLabels(labels)
	}
}

// sourceResolveCache memoizes ResolveSource results for the steady-state poll
// path so a Healthy application's unchanged source does not git-fetch on every
// reconcile. Keys fingerprint the template's source spec, so applications
// pointing at the same repo share entries and a spec edit misses naturally.
// Entries expire after the configured TTL; sync-triggered checks bypass it so
// "sync now" always sees the latest commit. Resolve errors are never cached.
type sourceResolveCache struct {
	mu      sync.Mutex
	entries map[[32]byte]sourceResolveEntry
	now     func() time.Time
}

type sourceResolveEntry struct {
	hash, revision string
	expires        time.Time
}

const sourceResolveCacheMax = 1024

func newSourceResolveCache(now func() time.Time) *sourceResolveCache {
	return &sourceResolveCache{entries: make(map[[32]byte]sourceResolveEntry), now: now}
}

func sourceResolveKey(tmpl *paprikav1.Template) [32]byte {
	// Spec-only fingerprint: ResolveSource reads nothing outside the spec, so
	// applications sharing a repo+path share the cache entry. JSON marshalling
	// dereferences pointers and sorts map keys, unlike %#v which prints pointer
	// addresses and produces a different key on every call.
	raw, err := json.Marshal(tmpl.Spec)
	if err != nil {
		raw = []byte(fmt.Sprintf("%+v", tmpl.Spec))
	}
	return sha256.Sum256(raw)
}

func (c *sourceResolveCache) get(key [32]byte) (hash, revision string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, found := c.entries[key]
	if !found || !e.expires.After(c.now()) {
		return "", "", false
	}
	return e.hash, e.revision, true
}

func (c *sourceResolveCache) put(key [32]byte, hash, revision string, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= sourceResolveCacheMax {
		c.entries = make(map[[32]byte]sourceResolveEntry, sourceResolveCacheMax)
	}
	c.entries[key] = sourceResolveEntry{hash: hash, revision: revision, expires: c.now().Add(ttl)}
}

func withProjectLabels(app *paprikav1.Application, labels map[string]string) map[string]string {
	if labels == nil {
		labels = map[string]string{}
	}
	project := app.Spec.Project
	if project == "" {
		project = defaultProjectName
	}
	labels["app.paprika.io/project"] = project
	return labels
}

// WavePromotionGate is an optional closed-loop multi-cluster wave circuit-breaker
// (backed by internal/stream.Engine) that halts upstream-to-downstream promotion
// waves when cross-cluster contagion or a Rollout Guardian rollback is active.
type WavePromotionGate interface {
	ShouldBlockPromotion(cluster, namespace, application, pipeline string) (blocked bool, reason, breakerID string)
}

// ApplicationReconciler reconciles Application resources.
//
//nolint:gocritic // typeDefFirst: free helpers intentionally precede the type.
type ApplicationReconciler struct {
	client              client.Client
	Scheme              *runtime.Scheme
	K8sClient           kubernetes.Interface
	Namespace           string
	RestConfig          *rest.Config
	WorkDir             string
	HealthEval          *health.CELEvaluator
	DiffEngine          DiffEngine
	ResHealth           *health.ResourceHealthChecker
	ClusterMgr          ClusterClientManager
	TemplateRenderer    SourceResolvingRenderer
	ShardFilter         *sharding.Filter
	RateLimiter         *ratelimit.ControllerRateLimit
	EventRecorder       record.EventRecorder
	ProjectValidator    *governance.ProjectValidator
	EventBroker         *events.Broker
	SyncWindowEvaluator syncwindow.Evaluator
	WaveBreaker         WavePromotionGate
	Clock               clock.Clock
	// Helm migration reads must observe the baseline patch immediately, before
	// the informer cache receives its update.
	sourceMetadataReader client.Reader
	// MaxConcurrentWorkers bounds parallel reconciles; <=0 uses the default.
	MaxConcurrentWorkers int
	// TransientRequeue is the interval used for in-flight states (pending,
	// building, releasing) and as the steady-state poll fallback when
	// spec.source.pollInterval is unset. <=0 uses defaultRequeue.
	TransientRequeue time.Duration
	// SourceResolveTTL bounds how long a source resolve (git fetch) result is
	// reused by the steady-state poll. <=0 disables caching and resolves every
	// poll. Sync-triggered checks always bypass the cache.
	SourceResolveTTL time.Duration
	// now returns the current time. Overridden in tests.
	now func() time.Time
	// manifestCache memoizes parsed desired manifests keyed by content hash so
	// a Healthy application's unchanged snapshot is not re-unmarshalled on
	// every poll.
	manifestCache *manifestParseCache
	// renderCache memoizes rendered desired manifests keyed by pinned template
	// identity + params so steady-state drift polls avoid redundant repo-server
	// RPCs.
	renderCache *manifestRenderCache
	// resolveCache memoizes ResolveSource results for the poll path; built
	// lazily so zero-value reconcilers in tests still work.
	resolveCache     *sourceResolveCache
	resolveCacheOnce sync.Once
}

// sourceResolveCache lazily builds the poll-path resolve cache in a
// race-free way for reconcilers constructed without NewApplicationReconciler.
func (r *ApplicationReconciler) sourceResolveCache() *sourceResolveCache {
	r.resolveCacheOnce.Do(func() { r.resolveCache = newSourceResolveCache(r.currentTime) })
	return r.resolveCache
}

// transientRequeue resolves the configured in-flight requeue interval,
// falling back to defaultRequeue when unset or non-positive.
func (r *ApplicationReconciler) transientRequeue() time.Duration {
	if r.TransientRequeue > 0 {
		return r.TransientRequeue
	}
	return defaultRequeue
}

// NewApplicationReconciler returns an ApplicationReconciler initialized with the
// given Kubernetes client. Callers should set the exported dependencies before
// calling SetupWithManager.
func NewApplicationReconciler(c client.Client) *ApplicationReconciler {
	r := &ApplicationReconciler{
		client:        c,
		manifestCache: &manifestParseCache{entries: make(map[[32]byte][]unstructured.Unstructured)},
	}
	r.renderCache = newManifestRenderCache(r.currentTime)
	return r
}

// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=applications,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=applications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=applications/finalizers,verbs=update
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=analysistemplates,verbs=get;list;watch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=analysisruns,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=templates,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=pipelines,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=stages,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=releases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=core.paprika.io,resources=appprojects,verbs=get;list;watch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=artifacts,verbs=get;list;watch
// The diff engine compares these cluster-scoped configuration objects by name
// (named reads, no LIST/WATCH informer), so only get on the desired names.
// +kubebuilder:rbac:groups=scheduling.k8s.io,resources=priorityclasses,verbs=get
// +kubebuilder:rbac:groups=cloud.google.com,resources=computeclasses,verbs=get

// Reconcile handles Application reconciliation.
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, spanErr error) {
	ctx, endSpan := observability.ReconcileSpan(ctx, "Application", req)
	defer func() { endSpan(spanErr) }()

	var app paprikav1.Application
	result := resultSuccess
	start := metrics.Timer(r.Clock)
	defer func() {
		duration := metrics.Since(r.Clock, start)
		metrics.RecordControllerReconcile("application", result, duration)
		metrics.RecordApplicationReconcile(app.Name, app.Namespace, duration)
	}()

	log := log.FromContext(ctx)
	// V(1): at fleet scale this fires for every app on every poll interval —
	// at info level the zap allocation churn measurably feeds GC.
	log.V(1).Info("Reconciling Application", "namespace", req.Namespace, "name", req.Name)

	if err := r.client.Get(ctx, req.NamespacedName, &app); err != nil {
		if k8sErr := client.IgnoreNotFound(err); k8sErr != nil {
			result = resultError
			return ctrl.Result{}, fmt.Errorf("getting application: %w", k8sErr)
		}
		metrics.DeleteHealthMetrics(req.Namespace, req.Name)
		return ctrl.Result{}, nil
	}

	if r.ShardFilter != nil && !r.ShardFilter.Matches(req.Namespace) {
		log.Info("Skipping application not in shard", "namespace", req.Namespace, "shard", r.ShardFilter.ShardID())
		return ctrl.Result{}, nil
	}

	if r.RateLimiter != nil {
		if !r.RateLimiter.AllowGlobal() {
			log.V(1).Info("Global rate limit exceeded, requeueing", "app", app.Name)
			return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
		}
		if !r.RateLimiter.AllowApp(ratelimit.ReconcileKey(req.Namespace, req.Name)) {
			log.V(1).Info("Per-application rate limit exceeded, requeueing", "app", app.Name)
			return ctrl.Result{RequeueAfter: 2 * r.transientRequeue()}, nil
		}
	}

	return r.reconcileObservedApplication(ctx, &app)
}

func (r *ApplicationReconciler) reconcileObservedApplication(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	if !app.DeletionTimestamp.IsZero() {
		metrics.DeleteHealthMetrics(app.Namespace, app.Name)
		return r.finalizeApplication(ctx, app)
	}
	if !hasApplicationFinalizer(app) {
		if err := r.ensureApplicationFinalizer(ctx, app); err != nil {
			return ctrl.Result{}, err
		}
		// Persist lifecycle protection before creating any owned child.
		if !app.DeletionTimestamp.IsZero() {
			return r.finalizeApplication(ctx, app)
		}
	}
	// Probe independently of release progress: deployments and failed releases
	// must not hide downtime by preventing the uptime monitor from running.
	if err := r.reconcileHealthStatus(ctx, app); err != nil {
		return ctrl.Result{}, err
	}
	ctrlResult, err := r.reconcileApp(ctx, app)
	if len(effectiveDeploymentApp(app).Spec.HealthChecks) > 0 {
		delay := nextHealthObservation(app, r.currentTime())
		if ctrlResult.RequeueAfter == 0 || ctrlResult.RequeueAfter > delay {
			ctrlResult.RequeueAfter = delay
		}
	}
	return ctrlResult, err
}

func (r *ApplicationReconciler) isInlineSource(app *paprikav1.Application) bool {
	return app.Spec.Source.Type == paprikav1.SourceTypeInline
}

func (r *ApplicationReconciler) reconcileApp(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	projectName := applicationProjectName(app)
	if result, err := r.prepareReconcile(ctx, app); result != nil || err != nil {
		if err != nil {
			return ctrl.Result{}, err
		}
		return *result, nil
	}

	if r.hasSyncTrigger(app) {
		return r.handleSyncTrigger(ctx, app)
	}

	if appNeedsReplacementReleaseFlow(app.Status.Phase) {
		return r.handleReplacementReleaseFlow(ctx, app)
	}

	r.pruneReleasesIfInline(ctx, app)

	if ctrlResult, err := r.reconcileAppPipeline(ctx, app); ctrlResult != nil || err != nil {
		if err != nil {
			return ctrl.Result{}, err
		}
		return *ctrlResult, nil
	}

	if err := r.reconcileStagesForApp(ctx, app); err != nil {
		return ctrl.Result{}, err
	}

	return r.reconcileAppAfterStages(ctx, app, projectName)
}

func applicationProjectName(app *paprikav1.Application) string {
	if app.Spec.Project == "" {
		return defaultProjectName
	}
	return app.Spec.Project
}

// prepareReconcile runs the deployment preparation and then the triggered
// source step; a non-nil result or error from either ends the reconcile.
func (r *ApplicationReconciler) prepareReconcile(ctx context.Context, app *paprikav1.Application) (*ctrl.Result, error) {
	if result, err := r.prepareApplicationDeployment(ctx, app); result != nil || err != nil {
		return result, err
	}
	return r.prepareTriggeredSource(ctx, app)
}

// Select and admit the candidate before converging shared deployment children.
func (r *ApplicationReconciler) prepareApplicationDeployment(ctx context.Context, app *paprikav1.Application) (*ctrl.Result, error) {
	if result, err := r.reconcilePromotionTrigger(ctx, app); result != nil || err != nil {
		return result, err
	}
	if result, err := r.beginVerifiedPromotion(ctx, app); result != nil || err != nil {
		return result, err
	}
	if err := r.prepareInlineArtifactSource(ctx, app); err != nil {
		r.updatePhase(ctx, app, paprikav1.ApplicationFailed, "InvalidInlineArtifact", err.Error())
		if patchErr := r.patchAppStatus(ctx, app); patchErr != nil {
			return nil, patchErr
		}
		return nil, err
	}
	if !r.isInlineSource(app) {
		if err := r.reconcileTemplate(ctx, app); err != nil {
			log.FromContext(ctx).Error(err, "Failed to reconcile Template")
			r.updatePhase(ctx, app, paprikav1.ApplicationFailed, "TemplateReconciliationFailed", err.Error())
			return nil, err
		}
	}
	return r.prepareTriggeredSource(ctx, app)
}

func (r *ApplicationReconciler) handleReplacementReleaseFlow(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	if err := r.reconcileStagesForApp(ctx, app); err != nil {
		return ctrl.Result{}, err
	}
	return r.handleHealthyPhase(ctx, app)
}

func (r *ApplicationReconciler) reconcileStagesForApp(ctx context.Context, app *paprikav1.Application) error {
	if err := r.reconcileStages(ctx, app); err != nil {
		log.FromContext(ctx).Error(err, "Failed to reconcile Stages")
		r.updatePhase(ctx, app, paprikav1.ApplicationFailed, "StageReconciliationFailed", err.Error())
		return err
	}
	return nil
}

func appNeedsReplacementReleaseFlow(phase paprikav1.ApplicationPhase) bool {
	return phase == paprikav1.ApplicationHealthy ||
		phase == paprikav1.ApplicationRolledBack ||
		phase == paprikav1.ApplicationDegraded
}

func applicationPhaseSyncedEligible(phase paprikav1.ApplicationPhase) bool {
	return phase != paprikav1.ApplicationDegraded &&
		phase != paprikav1.ApplicationFailed &&
		phase != paprikav1.ApplicationRolledBack
}

func (r *ApplicationReconciler) reconcileAppAfterStages(ctx context.Context, app *paprikav1.Application, projectName string) (ctrl.Result, error) {
	blocked, err := r.reconcileGovernance(ctx, app, projectName)
	if err != nil || blocked {
		return ctrl.Result{}, err
	}
	result, err := r.reconcileReleaseFlow(ctx, app)
	if err != nil {
		r.mirrorReleaseGovernanceFailure(ctx, app)
		return ctrl.Result{}, err
	}
	return result, nil
}

func (r *ApplicationReconciler) mirrorReleaseGovernanceFailure(ctx context.Context, app *paprikav1.Application) {
	log := log.FromContext(ctx)
	if app.Status.ReleaseRef == "" {
		return
	}
	var release paprikav1.Release
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Status.ReleaseRef}, &release); err != nil {
		log.Error(err, "Failed to fetch Release for governance failure mirror", "app", app.Name, "release", app.Status.ReleaseRef)
		return
	}
	cond := meta.FindStatusCondition(release.Status.Conditions, governanceCheckedCondition)
	if cond == nil || cond.Status != metav1.ConditionFalse {
		return
	}
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:               governanceCheckedCondition,
		Status:             metav1.ConditionFalse,
		Reason:             governanceViolationReason,
		Message:            cond.Message,
		LastTransitionTime: metav1.Now(),
	})
	if err := r.client.Status().Update(ctx, app); err != nil {
		log.Error(err, "Failed to mirror governance failure to Application", "app", app.Name, "release", release.Name)
	}
}

func (r *ApplicationReconciler) reconcileGovernance(ctx context.Context, app *paprikav1.Application, projectName string) (bool, error) {
	log := log.FromContext(ctx)

	if r.ProjectValidator == nil {
		return false, nil
	}

	project, err := r.ProjectValidator.ResolveProject(ctx, app.Namespace, projectName)
	if err != nil {
		log.Error(err, "Failed to resolve AppProject", "app", app.Name, "namespace", app.Namespace, "project", projectName)
		return r.failGovernance(ctx, app, "ProjectResolutionFailed", err)
	}

	violations, err := r.ProjectValidator.Validate(ctx, app, nil, project)
	if err != nil {
		log.Error(err, "Failed to validate project boundaries", "app", app.Name, "namespace", app.Namespace, "project", projectName)
		return r.failGovernance(ctx, app, "ProjectValidationError", err)
	}

	if blocking := violations.Blocking(); len(blocking) > 0 {
		return r.blockGovernance(ctx, app, blocking[0].Message)
	}
	if warnings := violations.Warnings(); len(warnings) > 0 {
		return r.warnGovernance(ctx, app, warnings[0].Message)
	}
	return r.passGovernance(ctx, app)
}

func (r *ApplicationReconciler) failGovernance(ctx context.Context, app *paprikav1.Application, reason string, err error) (bool, error) {
	if err == nil {
		return false, nil
	}
	// updatePhase mutates app.Status in memory; patchAppStatus persists it.
	r.updatePhase(ctx, app, paprikav1.ApplicationFailed, reason, err.Error())
	if patchErr := r.patchAppStatus(ctx, app); patchErr != nil {
		return false, fmt.Errorf("patch application status after governance failure %s: %w", reason, patchErr)
	}
	return false, err
}

func (r *ApplicationReconciler) blockGovernance(ctx context.Context, app *paprikav1.Application, msg string) (bool, error) {
	setApplicationGovernanceCondition(app, metav1.ConditionFalse, projectViolationReason, msg)
	r.updatePhase(ctx, app, paprikav1.ApplicationFailed, governanceViolationReason, msg)
	if r.EventRecorder != nil {
		r.EventRecorder.Eventf(app, corev1.EventTypeWarning, projectViolationReason, "%s", msg)
	}
	if patchErr := r.patchAppStatus(ctx, app); patchErr != nil {
		return false, fmt.Errorf("patch application status after governance violation: %w", patchErr)
	}
	return true, nil
}

func (r *ApplicationReconciler) warnGovernance(_ context.Context, app *paprikav1.Application, msg string) (bool, error) {
	setApplicationGovernanceCondition(app, metav1.ConditionTrue, passedWithWarningsReason, "Governance checks passed with warnings: "+msg)
	if r.EventRecorder != nil {
		r.EventRecorder.Eventf(app, corev1.EventTypeWarning, "GovernanceWarning", "%s", msg)
	}
	// Status is persisted by reconcileReleaseFlow.
	return false, nil
}

func (r *ApplicationReconciler) passGovernance(_ context.Context, app *paprikav1.Application) (bool, error) {
	setApplicationGovernanceCondition(app, metav1.ConditionTrue, passedReason, "Governance checks passed")
	// Status is persisted by reconcileReleaseFlow.
	return false, nil
}

func setApplicationGovernanceCondition(app *paprikav1.Application, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:               governanceCheckedCondition,
		Status:             status,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
}

func (r *ApplicationReconciler) reconcileReleaseFlow(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	log := log.FromContext(ctx)

	// Approval gates are now evaluated by the Release controller before promotion.

	result, err := r.reconcileRelease(ctx, app)
	if err != nil {
		log.Error(err, "Failed to reconcile Release")
		r.updatePhase(ctx, app, paprikav1.ApplicationFailed, "ReleaseReconciliationFailed", err.Error())
		return ctrl.Result{}, err
	}
	if result.RequeueAfter > 0 {
		return result, nil
	}

	r.evaluateHealth(ctx, app)
	diff := r.evaluateDiff(ctx, app)
	r.evaluateResourceHealth(ctx, app, diff)
	r.recordDeploymentObservation(ctx, app, diff)

	if err := r.reconcileAnalysisRuns(ctx, app); err != nil {
		log.Error(err, "Failed to reconcile analysis runs")
	}

	if err := r.reconcileSelfHeal(ctx, app); err != nil {
		log.Error(err, "Failed to reconcile self-heal")
	}

	if err := r.patchAppStatus(ctx, app); err != nil {
		log.Error(err, "Failed to update application status after evaluation")
	}

	if pruneErr := r.pruneReleaseHistory(ctx, app); pruneErr != nil {
		log.Error(pruneErr, "Failed to prune release history")
	}

	return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
}

// syncTriggerAnnotations are the annotations that request an immediate sync.
var syncTriggerAnnotations = []string{syncAnnotation, resyncAnnotation, legacyWebhookTriggerAnnotation}

func syncTriggerPresent(annotations map[string]string) bool {
	if annotations == nil {
		return false
	}
	for _, key := range syncTriggerAnnotations {
		if _, ok := annotations[key]; ok {
			return true
		}
	}
	return false
}

func (r *ApplicationReconciler) hasSyncTrigger(app *paprikav1.Application) bool {
	return syncTriggerPresent(app.Annotations)
}

func (r *ApplicationReconciler) handleSyncTrigger(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	log := log.FromContext(ctx)
	log.Info("Sync trigger detected")
	manualOverride := app.Annotations[manualSyncAnnotation] != ""
	handled := syncTriggerValues(app.Annotations)

	refresh := r.syncTriggerRefreshesSource(app)
	var refreshed syncSourceRefresh
	if refresh {
		// Bypass the resolve cache: a sync trigger means the operator wants the
		// latest commit now, not a result up to SourceResolveTTL stale.
		//
		// Resolve before consuming the trigger. A repo server that could not
		// answer in time (a cold mirror of a large repository, fetching
		// detached) will answer a later try; clearing the annotation first
		// dropped the request and left the commit to a later poll.
		refreshed.hash, refreshed.revision, refreshed.err = r.resolveSourceHash(ctx, app, true)
		if errors.Is(refreshed.err, engine.ErrRepoServerTimeout) {
			log.Info("Source refresh for sync trigger timed out; keeping the trigger to retry", "error", refreshed.err.Error())
			return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
		}
	}

	if err := r.consumeSyncTrigger(ctx, app, handled); err != nil {
		log.Error(err, "Failed to clear sync trigger annotation")
		return ctrl.Result{}, fmt.Errorf("clearing sync trigger annotation: %w", err)
	}

	if refresh {
		return r.finishSyncTriggerRefresh(ctx, app, refreshed, manualOverride)
	}
	return r.finishSyncTrigger(ctx, app, manualOverride)
}

// syncTriggerValues returns the sync trigger annotations present and their
// values: the requests this reconcile handles.
func syncTriggerValues(annotations map[string]string) map[string]string {
	values := make(map[string]string, len(syncTriggerAnnotations))
	for _, key := range syncTriggerAnnotations {
		if value, ok := annotations[key]; ok {
			values[key] = value
		}
	}
	return values
}

// consumeSyncTrigger removes the sync trigger annotations this reconcile
// handled, and only while they still hold the values it handled. The refresh
// runs before the trigger is consumed, so a deploy can set a new value
// (paprika.io/sync=<sha>-<attempt>) while it resolves: that is a new request
// for a commit this resolve may not have seen, and is left for the next
// reconcile. The write is a merge patch under the read resourceVersion, retried
// on a conflict against a fresh read. On return app is the stored object, as a
// Patch leaves it.
func (r *ApplicationReconciler) consumeSyncTrigger(ctx context.Context, app *paprikav1.Application, handled map[string]string) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var fresh paprikav1.Application
		if err := r.client.Get(ctx, client.ObjectKeyFromObject(app), &fresh); err != nil {
			return fmt.Errorf("fetching application to clear sync trigger: %w", err)
		}
		base := fresh.DeepCopy()
		cleared := false
		for key, value := range handled {
			current, ok := fresh.Annotations[key]
			if !ok {
				continue
			}
			if current != value {
				log.FromContext(ctx).Info("A newer sync trigger arrived during the refresh; leaving it for the next reconcile",
					"annotation", key, "handled", value, "current", current)
				continue
			}
			delete(fresh.Annotations, key)
			cleared = true
		}
		if cleared {
			if err := r.client.Patch(ctx, &fresh, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
				return fmt.Errorf("patching sync trigger annotation: %w", err)
			}
		}
		fresh.DeepCopyInto(app)
		return nil
	})
	if err != nil {
		return fmt.Errorf("consume sync trigger: %w", err)
	}
	return nil
}

// syncSourceRefresh is the forced source resolve a sync trigger runs.
type syncSourceRefresh struct {
	hash, revision string
	err            error
}

// finishSyncTriggerRefresh records the refreshed source of a consumed sync
// trigger and starts a release when the managed content changed. The source is
// recorded only after the trigger is consumed: a recorded hash with the trigger
// still present would make the retry see no change and never start the release.
func (r *ApplicationReconciler) finishSyncTriggerRefresh(ctx context.Context, app *paprikav1.Application, refreshed syncSourceRefresh, manualOverride bool) (ctrl.Result, error) {
	log := log.FromContext(ctx)
	if refreshed.err != nil {
		log.Error(refreshed.err, "Failed to refresh source after sync trigger")
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}
	hadSourceHash := app.Status.SourceHash != ""
	sourceChanged, err := r.recordResolvedSource(ctx, app, refreshed.hash, refreshed.revision)
	if err != nil {
		log.Error(err, "Failed to refresh source after sync trigger")
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}
	if sourceChanged {
		return r.startNewReleaseFlow(ctx, app, manualOverride, "SourceChanged", "source hash changed, creating a new release")
	}
	// If a failed/parked release had no recorded source hash yet (e.g. a failed
	// first release) or an operator explicitly requested a manual retry after a
	// parameter/source change, start a fresh release when the identity changed.
	if (!hadSourceHash && app.Status.SourceHash != "") || manualOverride {
		if changed, _ := releaseIdentityChanged(app); changed {
			return r.startNewReleaseFlow(ctx, app, manualOverride, "ReleaseSpecChanged", "resolved source or release parameters changed, creating a new release")
		}
	}
	return r.finishSyncTrigger(ctx, app, manualOverride)
}

// finishSyncTrigger completes a consumed sync trigger that started no release:
// a manual sync resyncs the current release.
func (r *ApplicationReconciler) finishSyncTrigger(ctx context.Context, app *paprikav1.Application, manualOverride bool) (ctrl.Result, error) {
	log := log.FromContext(ctx)
	if manualOverride {
		if err := r.requestCurrentReleaseResync(ctx, app); err != nil {
			log.Error(err, "Failed to request current release resync")
			return ctrl.Result{}, fmt.Errorf("requesting current release resync: %w", err)
		}
		clearReleaseRetriesExhaustedCondition(app)
		clearRetryNeededCondition(app, "ManualSync", "manual retry requested")
		app.Status.LastReleaseError = ""
		r.setApplicationPhase(ctx, app, paprikav1.ApplicationPending, "ManualSync", "manual sync requested")
		if err := r.patchAppStatus(ctx, app); err != nil {
			log.Error(err, "Failed to update status after manual sync trigger")
			return ctrl.Result{}, fmt.Errorf("updating status after manual sync trigger: %w", err)
		}
	}
	return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
}

func (r *ApplicationReconciler) syncTriggerRefreshesSource(app *paprikav1.Application) bool {
	if r.isInlineSource(app) || promotionTriggered(app) {
		return false
	}
	if app.Status.Phase == paprikav1.ApplicationHealthy {
		return true
	}
	// For failed, degraded, rolled-back, or pending apps with a configured
	// source, a sync trigger re-resolves the source so fixes pushed to a branch
	// (or an updated spec.source.revision) unstick the release instead of
	// re-rendering the stale broken commit.
	if app.Spec.Source.Type == "" {
		return false
	}
	switch app.Status.Phase {
	case paprikav1.ApplicationDegraded,
		paprikav1.ApplicationFailed,
		paprikav1.ApplicationRolledBack,
		paprikav1.ApplicationPending,
		paprikav1.ApplicationHealthy,
		"":
		return true
	case paprikav1.ApplicationBuilding,
		paprikav1.ApplicationPromoting,
		paprikav1.ApplicationCanarying,
		paprikav1.ApplicationVerifying:
		return false
	default:
		return false
	}
}

func (r *ApplicationReconciler) patchAppStatus(ctx context.Context, app *paprikav1.Application) error {
	return r.patchAppStatusPreserving(ctx, app, true)
}

func (r *ApplicationReconciler) patchAppStatusAllowingReleaseRefClear(ctx context.Context, app *paprikav1.Application) error {
	return r.patchAppStatusPreserving(ctx, app, false)
}

func (r *ApplicationReconciler) patchAppStatusPreserving(ctx context.Context, app *paprikav1.Application, preserveReleaseRef bool) error {
	// Backstop cleanup for stale phase conditions on apps parked in one phase
	// (e.g. a held exhausted release): any status write converges conditions
	// to the one true phase condition.
	normalizePhaseConditions(app, "PhaseChanged", "phase "+string(app.Status.Phase)+" is active")
	desiredStatus := app.Status.DeepCopy()
	attempt := 0
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		// The first read uses the cache. After a conflict the cache still holds
		// the stale resourceVersion until the watch event arrives, so every
		// retry inside the backoff window would conflict again. Read the API
		// server instead.
		reader := client.Reader(r.client)
		if attempt > 0 {
			reader = r.applicationCleanupReader()
		}
		attempt++
		var fresh paprikav1.Application
		if err := reader.Get(ctx, types.NamespacedName{Name: app.Name, Namespace: app.Namespace}, &fresh); err != nil {
			return fmt.Errorf("fetching application for status update: %w", err)
		}
		r.adoptConcurrentStatus(app, desiredStatus, &fresh, preserveReleaseRef)
		desiredStatus.ObservedGeneration = fresh.Generation
		if equality.Semantic.DeepEqual(fresh.Status, *desiredStatus) {
			return nil
		}
		if patchBytes, ok := deploymentObservationOnlyPatch(&fresh, desiredStatus); ok {
			if err := r.client.Status().Patch(ctx, &fresh, client.RawPatch(types.MergePatchType, patchBytes)); err != nil {
				return fmt.Errorf("patching application deployment observation: %w", err)
			}
			return nil
		}
		fresh.Status = *desiredStatus
		if err := r.client.Status().Update(ctx, &fresh); err != nil {
			return fmt.Errorf("updating application status: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("patching application status: %w", err)
	}
	return nil
}

type deploymentObservationPatchBody struct {
	DeploymentObservation *paprikav1.ApplicationDeploymentObservation `json:"deploymentObservation"`
}

type deploymentObservationMergePatch struct {
	Metadata *statusPatchMetadata           `json:"metadata,omitempty"`
	Status   deploymentObservationPatchBody `json:"status"`
}

// deploymentObservationOnlyPatch returns a minimal JSON merge patch when the
// sole status difference between fresh and desired is DeploymentObservation.
// Steady-state healthy reconciles advance ObservedAt every 30s; patching that
// single field avoids serializing the entire Application object on Status().Update.
func deploymentObservationOnlyPatch(fresh *paprikav1.Application, desired *paprikav1.ApplicationStatus) ([]byte, bool) {
	if equality.Semantic.DeepEqual(fresh.Status.DeploymentObservation, desired.DeploymentObservation) {
		return nil, false
	}
	probe := fresh.Status
	probe.DeploymentObservation = desired.DeploymentObservation
	if !equality.Semantic.DeepEqual(probe, *desired) {
		return nil, false
	}
	payload := deploymentObservationMergePatch{
		Status: deploymentObservationPatchBody{
			DeploymentObservation: desired.DeploymentObservation,
		},
	}
	if fresh.ResourceVersion != "" {
		payload.Metadata = &statusPatchMetadata{ResourceVersion: fresh.ResourceVersion}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return raw, true
}

// adoptConcurrentStatus carries into desired, and into app, the status fields
// another writer may have set since this reconcile read the Application.
func (r *ApplicationReconciler) adoptConcurrentStatus(app *paprikav1.Application, desired *paprikav1.ApplicationStatus, fresh *paprikav1.Application, preserveReleaseRef bool) {
	// External publishers own the release reference of non-promotion inline apps.
	// A health reconcile may still carry the previous nonempty reference
	// after a publisher selects its replacement. Preserve that fresh choice
	// on every retry, while retaining controller-owned adoption and the
	// explicit release-clear path.
	publisherOwnsReleaseRef := r.isInlineSource(fresh) && !promotionTriggered(fresh)
	if preserveReleaseRef && fresh.Status.ReleaseRef != "" && (desired.ReleaseRef == "" || publisherOwnsReleaseRef) {
		desired.ReleaseRef = fresh.Status.ReleaseRef
		app.Status.ReleaseRef = fresh.Status.ReleaseRef
	}
	// The Release controller can populate gates during this reconcile.
	if len(desired.Gates) == 0 && len(fresh.Status.Gates) > 0 {
		desired.Gates = fresh.Status.Gates
		app.Status.Gates = fresh.Status.Gates
	}
}

func (r *ApplicationReconciler) reconcileAppPipeline(ctx context.Context, app *paprikav1.Application) (*ctrl.Result, error) {
	log := log.FromContext(ctx)
	if awaitingFirstAcceptedDeployment(app) {
		return nil, nil
	}
	original := app
	app = effectiveDeploymentApp(app)
	defer func() { original.Status.PipelineRef = app.Status.PipelineRef }()
	if app.Spec.Build == nil || len(app.Spec.Build.Steps) == 0 {
		app.Status.PipelineRef = ""
		return nil, nil
	}

	if err := r.reconcilePipeline(ctx, app); err != nil {
		log.Error(err, "Failed to reconcile Pipeline")
		r.updatePhase(ctx, app, paprikav1.ApplicationFailed, "PipelineReconciliationFailed", err.Error())
		return nil, err
	}

	pipelinePhase := r.getPipelinePhase(ctx, app)
	switch pipelinePhase {
	case paprikav1.PipelineRunning:
		r.updatePhase(ctx, app, paprikav1.ApplicationBuilding, "PipelineRunning", fmt.Sprintf("pipeline phase: %s", pipelinePhase))
		return &ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	case paprikav1.PipelineFailed, paprikav1.PipelineCancelled:
		r.updatePhase(ctx, app, paprikav1.ApplicationFailed, "PipelineFailed", "pipeline failed")
		return &ctrl.Result{}, nil
	case paprikav1.PipelineSucceeded:
		return nil, nil
	}
	return nil, nil
}

// would scatter the mapping across helpers without removing a decision.
//
//nolint:cyclop // one branch per optional Application field.
func buildTemplateSpec(app *paprikav1.Application) paprikav1.TemplateSpec {
	spec := paprikav1.TemplateSpec{
		Type:       app.Spec.Source.Type,
		Chart:      app.Spec.Source.Chart,
		Namespace:  app.Namespace,
		ValuesFile: app.Spec.Source.ValuesFile,
		RepoRef:    app.Spec.Source.RepoRef,
	}
	if app.Spec.Source.TargetNamespace != "" {
		spec.Namespace = app.Spec.Source.TargetNamespace
	}

	switch app.Spec.Source.Type {
	case paprikav1.SourceTypeGit:
		spec.Git = &paprikav1.GitSourceSpec{
			RepoURL:   app.Spec.Source.RepoURL,
			Revision:  app.Spec.Source.Revision,
			Path:      app.Spec.Source.Path,
			SecretRef: app.Spec.Source.SecretRef,
			FetchTTL:  app.Spec.Source.FetchTTL,
		}
	case paprikav1.SourceTypeS3:
		spec.S3 = &paprikav1.S3SourceSpec{
			Bucket:    app.Spec.Source.Bucket,
			Key:       app.Spec.Source.Key,
			Region:    app.Spec.Source.Region,
			Endpoint:  app.Spec.Source.Endpoint,
			Path:      app.Spec.Source.Path,
			SecretRef: app.Spec.Source.SecretRef,
		}
	case paprikav1.SourceTypeKustomize:
		spec.Kustomize = &paprikav1.KustomizeSourceSpec{
			Path: app.Spec.Source.Path,
		}
	case paprikav1.SourceTypeOCI:
		oci := app.Spec.Source.OCI
		//nolint:staticcheck // backward compatibility for deprecated Image field
		legacyImage := app.Spec.Source.Image
		if oci == nil && legacyImage != "" {
			oci = &paprikav1.OCISourceSpec{URL: legacyImage}
		}
		if oci != nil {
			secretRef := oci.SecretRef
			if secretRef == "" {
				secretRef = app.Spec.Source.SecretRef
			}
			spec.OCI = &paprikav1.OCISourceSpec{
				URL:       oci.URL,
				Tag:       oci.Tag,
				Insecure:  oci.Insecure || app.Spec.Source.Insecure,
				SecretRef: secretRef,
			}
		}
	}

	return spec
}

func (r *ApplicationReconciler) buildTemplateSpec(ctx context.Context, app *paprikav1.Application) paprikav1.TemplateSpec {
	app = effectiveDeploymentApp(app)
	spec := buildTemplateSpec(app)
	if app.Spec.Source.RepoRef == "" {
		return pinTriggeredTemplate(app, &spec)
	}
	resolver := repository.NewResolver(r.client)
	resolved, err := resolver.ResolveTemplate(ctx, app.Namespace, &spec)
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to resolve repository", "repoRef", app.Spec.Source.RepoRef)
		return pinTriggeredTemplate(app, &spec)
	}
	if resolved != nil {
		return pinTriggeredTemplate(app, &resolved.Spec)
	}
	return pinTriggeredTemplate(app, &spec)
}

func (r *ApplicationReconciler) reconcileTemplate(ctx context.Context, app *paprikav1.Application) error {
	if awaitingFirstAcceptedDeployment(app) {
		return nil
	}
	original := app
	app = effectiveDeploymentApp(app)
	defer func() {
		original.Status.TemplateRef = app.Status.TemplateRef
		original.Status.Synced = app.Status.Synced
	}()
	templateName := app.Name + "-template"

	expected := &paprikav1.Template{
		ObjectMeta: metav1.ObjectMeta{
			Name:      templateName,
			Namespace: app.Namespace,
			Labels: withProjectLabels(app, map[string]string{
				engine.ApplicationNameLabelKey: app.Name,
			}),
		},
		Spec: r.buildTemplateSpec(ctx, app),
	}

	if err := ctrl.SetControllerReference(app, expected, r.Scheme); err != nil {
		return fmt.Errorf("failed to set controller reference on template: %w", err)
	}
	if err := r.preserveLegacyHelmConfig(ctx, app, expected); err != nil {
		return err
	}
	if err := r.preserveLegacyRemoteRenderConfig(ctx, app, expected); err != nil {
		return err
	}

	if err := createOrConvergeSpecLabels(ctx, r.client, expected,
		func() *paprikav1.Template { return &paprikav1.Template{} },
		func(t *paprikav1.Template) paprikav1.TemplateSpec { return t.Spec },
		func(t *paprikav1.Template, s paprikav1.TemplateSpec) { t.Spec = s },
		"template"); err != nil {
		return err
	}

	app.Status.TemplateRef = templateName
	if applicationPhaseSyncedEligible(original.Status.Phase) && original.Status.OutOfSync == 0 && !applicationDiffUnavailable(original) {
		app.Status.Synced = true
	} else {
		app.Status.Synced = false
	}
	return nil
}

// createOrConvergeSpecLabels creates expected when absent, otherwise converges
// the existing object's spec and labels inside RetryOnConflict with a fresh
// Get per attempt: the child controllers write status continuously, so an
// update on a previously fetched object conflicts. No-op updates are skipped —
// every Update round-trips through the in-process admission webhooks, and
// doing it unconditionally on each reconcile starves the webhook server under
// load.
func createOrConvergeSpecLabels[O client.Object, S any](
	ctx context.Context,
	c client.Client,
	expected O,
	fresh func() O,
	getSpec func(O) S,
	setSpec func(O, S),
	kind string,
) error {
	existing := fresh()
	err := c.Get(ctx, client.ObjectKeyFromObject(expected), existing)
	if client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to get %s: %w", kind, err)
	}
	if err != nil {
		if cerr := c.Create(ctx, expected); cerr != nil {
			return fmt.Errorf("failed to create %s: %w", kind, cerr)
		}
		return nil
	}
	retryErr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current := fresh()
		if gerr := c.Get(ctx, client.ObjectKeyFromObject(expected), current); gerr != nil {
			return fmt.Errorf("failed to get %s: %w", kind, gerr)
		}
		if !specOrLabelsChanged(getSpec(current), getSpec(expected), current.GetLabels(), expected.GetLabels()) {
			return nil
		}
		setSpec(current, getSpec(expected))
		labels := current.GetLabels()
		if len(labels) == 0 {
			labels = make(map[string]string)
		}
		for k, v := range expected.GetLabels() {
			labels[k] = v
		}
		current.SetLabels(labels)
		if uerr := c.Update(ctx, current); uerr != nil {
			return fmt.Errorf("failed to update %s: %w", kind, uerr)
		}
		return nil
	})
	if retryErr != nil {
		return fmt.Errorf("failed to converge %s: %w", kind, retryErr)
	}
	return nil
}

// specOrLabelsChanged reports whether converging existing to expected would
// actually change the object (spec differs, or expected labels are missing).
func specOrLabelsChanged(existingSpec, expectedSpec any, existingLabels, expectedLabels map[string]string) bool {
	if !equality.Semantic.DeepEqual(existingSpec, expectedSpec) {
		return true
	}
	for k, v := range expectedLabels {
		if existingLabels[k] != v {
			return true
		}
	}
	return false
}

func (r *ApplicationReconciler) reconcilePipeline(ctx context.Context, app *paprikav1.Application) error {
	pipelineName := app.Name + "-pipeline"

	build := app.Spec.Build
	steps := make([]paprikav1.PipelineStep, 0, len(build.Steps))
	for _, s := range build.Steps {
		steps = append(steps, paprikav1.PipelineStep{
			Name:    s.Name,
			Image:   s.Image,
			Script:  s.Script,
			Depends: s.Depends,
			Timeout: s.Timeout,
			Retry:   s.Retry,
		})
	}

	expected := &paprikav1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pipelineName,
			Namespace: app.Namespace,
			Labels: withProjectLabels(app, map[string]string{
				engine.ApplicationNameLabelKey: app.Name,
			}),
		},
		Spec: paprikav1.PipelineSpec{
			Sources:     build.Sources,
			Steps:       steps,
			MaxParallel: build.MaxParallel,
			Artifacts:   build.Artifacts,
		},
	}

	if err := ctrl.SetControllerReference(app, expected, r.Scheme); err != nil {
		return fmt.Errorf("failed to set controller reference on pipeline: %w", err)
	}

	if err := createOrConvergeSpecLabels(ctx, r.client, expected,
		func() *paprikav1.Pipeline { return &paprikav1.Pipeline{} },
		func(p *paprikav1.Pipeline) paprikav1.PipelineSpec { return p.Spec },
		func(p *paprikav1.Pipeline, s paprikav1.PipelineSpec) { p.Spec = s },
		"pipeline"); err != nil {
		return err
	}

	app.Status.PipelineRef = pipelineName
	return nil
}

func (r *ApplicationReconciler) reconcileStages(ctx context.Context, app *paprikav1.Application) error {
	if awaitingFirstAcceptedDeployment(app) {
		return nil
	}
	original := app
	app = effectiveDeploymentApp(app)
	defer func() { original.Status.StageRefs = app.Status.StageRefs }()
	templateName := app.Name + "-template"
	stageRefs := make([]string, 0, len(app.Spec.Stages))

	for i := range app.Spec.Stages {
		stageName := app.Name + "-" + app.Spec.Stages[i].Name
		if err := r.reconcileSingleStage(ctx, app, &app.Spec.Stages[i], templateName, stageName); err != nil {
			return fmt.Errorf("reconcile stage %s: %w", stageName, err)
		}
		stageRefs = append(stageRefs, stageName)
	}

	app.Status.StageRefs = stageRefs
	return nil
}

func (r *ApplicationReconciler) reconcileSingleStage(ctx context.Context, app *paprikav1.Application, promotionStage *paprikav1.ApplicationPromotionStage, templateName, stageName string) error {
	strategy := r.resolveStageStrategy(app, promotionStage)
	stageCanary := r.resolveStageCanary(promotionStage, strategy)

	expected := r.buildStageSpec(app, promotionStage, templateName, stageName, stageCanary)
	if err := ctrl.SetControllerReference(app, expected, r.Scheme); err != nil {
		return fmt.Errorf("failed to set controller reference on stage %s: %w", stageName, err)
	}

	var existing paprikav1.Stage
	err := r.client.Get(ctx, types.NamespacedName{Name: stageName, Namespace: app.Namespace}, &existing)
	if client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to get stage %s: %w", stageName, err)
	}

	if err != nil {
		return r.createStage(ctx, expected, stageName)
	}
	return r.updateStage(ctx, expected, stageName)
}

func (r *ApplicationReconciler) resolveStageStrategy(app *paprikav1.Application, promotionStage *paprikav1.ApplicationPromotionStage) paprikav1.DeliveryStrategy {
	if promotionStage.Strategy != nil {
		return *promotionStage.Strategy
	}
	return app.Spec.Strategy
}

func (r *ApplicationReconciler) resolveStageCanary(promotionStage *paprikav1.ApplicationPromotionStage, strategy paprikav1.DeliveryStrategy) *paprikav1.CanaryConfig {
	canaryConfig := promotionStage.Canary
	if strategy == paprikav1.StrategyCanary && canaryConfig != nil {
		return canaryConfig
	}
	return nil
}

func (r *ApplicationReconciler) buildStageSpec(app *paprikav1.Application, promotionStage *paprikav1.ApplicationPromotionStage, templateName, stageName string, stageCanary *paprikav1.CanaryConfig) *paprikav1.Stage {
	templates := []string{templateName}
	if r.isInlineSource(app) {
		templates = []string{}
	}
	return &paprikav1.Stage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      stageName,
			Namespace: app.Namespace,
			Labels: withProjectLabels(app, map[string]string{
				engine.ManagedByLabelKey:       engine.ManagedByLabelValue,
				engine.ApplicationNameLabelKey: app.Name,
				"app.paprika.io/ring":          strconv.Itoa(promotionStage.Ring),
			}),
		},
		Spec: paprikav1.StageSpec{
			Name:          promotionStage.Name,
			Ring:          promotionStage.Ring,
			Cluster:       promotionStage.Cluster,
			Templates:     templates,
			Gates:         promotionStage.Gates,
			ApprovalGates: promotionStage.ApprovalGates,
			Canary:        stageCanary,
		},
	}
}

func (r *ApplicationReconciler) createStage(ctx context.Context, expected *paprikav1.Stage, stageName string) error {
	if err := r.client.Create(ctx, expected); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("failed to create stage %s: %w", stageName, err)
		}
		// Created concurrently (e.g. by ApplyBundle's ensureStage) between the
		// Get and Create above — adopt it via the update path.
		return r.updateStage(ctx, expected, stageName)
	}
	return nil
}

// updateStage converges the stage on expected. The whole compare-and-update
// runs inside RetryOnConflict with a fresh Get: the Stage controller writes
// status continuously, so an update on a previously fetched object conflicts.
func (r *ApplicationReconciler) updateStage(ctx context.Context, expected *paprikav1.Stage, stageName string) error {
	retryErr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var existing paprikav1.Stage
		if err := r.client.Get(ctx, types.NamespacedName{Name: stageName, Namespace: expected.Namespace}, &existing); err != nil {
			return fmt.Errorf("failed to get stage %s: %w", stageName, err)
		}
		ownersBefore := append([]metav1.OwnerReference(nil), existing.OwnerReferences...)
		if err := updateStageApplicationOwner(&existing, expected); err != nil {
			return fmt.Errorf("failed to update stage %s owner: %w", stageName, err)
		}
		if !specOrLabelsChanged(&existing.Spec, &expected.Spec, existing.Labels, expected.Labels) &&
			equality.Semantic.DeepEqual(ownersBefore, existing.OwnerReferences) {
			return nil
		}
		existing.Spec = expected.Spec
		if len(existing.Labels) == 0 {
			existing.Labels = make(map[string]string)
		}
		for k, v := range expected.Labels {
			existing.Labels[k] = v
		}
		if err := r.client.Update(ctx, &existing); err != nil {
			return fmt.Errorf("failed to update stage %s: %w", stageName, err)
		}
		return nil
	})
	if retryErr != nil {
		return fmt.Errorf("failed to converge stage %s: %w", stageName, retryErr)
	}
	return nil
}

//nolint:cyclop // owner reconciliation explicitly preserves unrelated non-controller references.
func updateStageApplicationOwner(existing, expected *paprikav1.Stage) error {
	var desired *metav1.OwnerReference
	for i := range expected.OwnerReferences {
		if expected.OwnerReferences[i].Controller != nil && *expected.OwnerReferences[i].Controller {
			if desired != nil {
				return errors.New("expected stage has multiple controller owners")
			}
			desired = &expected.OwnerReferences[i]
		}
	}
	if desired == nil {
		return errors.New("expected stage is missing its application controller owner")
	}

	controllerIndex := -1
	for i := range existing.OwnerReferences {
		if existing.OwnerReferences[i].Controller == nil || !*existing.OwnerReferences[i].Controller {
			continue
		}
		if controllerIndex >= 0 {
			return errors.New("existing stage has multiple controller owners")
		}
		controllerIndex = i
	}
	if controllerIndex >= 0 && !sameStageApplicationOwnerIdentity(existing.OwnerReferences[controllerIndex], *desired) {
		return errors.New("existing stage is controlled by another resource")
	}

	replacement := make([]metav1.OwnerReference, 0, len(existing.OwnerReferences)+1)
	inserted := false
	for i := range existing.OwnerReferences {
		if sameStageApplicationOwnerIdentity(existing.OwnerReferences[i], *desired) {
			if !inserted {
				replacement = append(replacement, *desired)
				inserted = true
			}
			continue
		}
		replacement = append(replacement, existing.OwnerReferences[i])
	}
	if !inserted {
		replacement = append(replacement, *desired)
	}
	existing.OwnerReferences = replacement
	return nil
}

//nolint:gocritic // owner references are small immutable identity values here.
func sameStageApplicationOwnerIdentity(left, right metav1.OwnerReference) bool {
	if left.Kind != right.Kind || left.Name != right.Name {
		return false
	}
	if left.APIVersion == right.APIVersion {
		return true
	}
	leftGroup, _, leftHasVersion := strings.Cut(left.APIVersion, "/")
	rightGroup, _, rightHasVersion := strings.Cut(right.APIVersion, "/")
	return leftHasVersion && rightHasVersion && leftGroup == rightGroup
}

//nolint:cyclop,gocyclo // stage/release branching is inherent to the reconcile flow.
func (r *ApplicationReconciler) reconcileRelease(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	manualOverride := app.Annotations[manualSyncAnnotation] != ""
	defer func() {
		if manualOverride {
			if perr := r.clearManualSyncAnnotation(ctx, app); perr != nil {
				log.FromContext(ctx).Error(perr, "Failed to clear manual sync annotation", "app", app.Name)
			}
		}
	}()

	if len(app.Spec.Stages) == 0 {
		return ctrl.Result{}, nil
	}

	if r.isInlineSource(app) && !promotionTriggered(app) && app.Status.ReleaseRef == "" {
		r.updatePhase(ctx, app, paprikav1.ApplicationPending, "AwaitingInlineRelease", "waiting for ApplyBundle to create release")
		if err := r.patchAppStatus(ctx, app); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to patch application status: %w", err)
		}
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}

	deployment := effectiveDeploymentApp(app)
	targetStage := currentStageIn(deployment)
	if targetStage == nil {
		return ctrl.Result{}, nil
	}
	currentReleasePhase := r.getCurrentReleasePhase(ctx, app)

	if currentReleasePhase != "" {
		return r.handleActiveRelease(ctx, app, targetStage, currentReleasePhase)
	}

	if r.isInlineSource(app) && !promotionTriggered(app) && app.Status.ReleaseRef != "" {
		r.updatePhase(ctx, app, paprikav1.ApplicationPending, "AwaitingInlineRelease", "waiting for referenced inline release to start")
		if err := r.patchAppStatus(ctx, app); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to patch application status: %w", err)
		}
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}

	if result := r.applyPolicyGate(ctx, app, targetStage); result != nil {
		return *result, nil
	}
	if result := r.releaseCreationGate(ctx, app, targetStage.Name, manualOverride); result != nil {
		return *result, nil
	}
	if promotionTriggered(app) && !promotionReady(app) {
		r.updatePhase(ctx, app, paprikav1.ApplicationPending, "AwaitingPromotion", "waiting for a verified upstream release")
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}

	release := r.buildRelease(app, targetStage)
	if err := ctrl.SetControllerReference(app, release, r.Scheme); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to set controller reference on release: %w", err)
	}

	if err := r.client.Create(ctx, release); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return r.adoptExistingRelease(ctx, app, targetStage, release.Name)
		}
		return ctrl.Result{}, fmt.Errorf("failed to create release: %w", err)
	}

	app.Status.ReleaseRef = release.Name
	markPromotionStarted(app)
	r.updatePhase(ctx, app, paprikav1.ApplicationPromoting, "ReleaseCreated", "created release for stage "+targetStage.Name)
	return ctrl.Result{}, nil
}

// applyPolicyGate stops before creating a Release for a target that withholds
// Apply. Creating the Release anyway would only produce one that can never
// promote, and an Application stuck in Promoting reads like a stuck rollout
// rather than a read-only target.
func (r *ApplicationReconciler) applyPolicyGate(ctx context.Context, app *paprikav1.Application, stage *paprikav1.ApplicationPromotionStage) *ctrl.Result {
	policies, err := r.policiesForApplicationStage(ctx, stage, app.Namespace)
	if err != nil {
		r.updatePhase(ctx, app, paprikav1.ApplicationPending, "ManagementPolicyUnresolved", err.Error())
		return &ctrl.Result{RequeueAfter: r.transientRequeue()}
	}
	if policies.allows(paprikav1.ManagementPolicyApply) {
		return nil
	}
	r.updatePhase(ctx, app, paprikav1.ApplicationPending, "ManagementPolicyRefused",
		policies.refusal(paprikav1.ManagementPolicyApply).Error())
	return &ctrl.Result{RequeueAfter: managementPolicyRequeueInterval}
}

func (r *ApplicationReconciler) releaseCreationGate(ctx context.Context, app *paprikav1.Application, stageName string, manualOverride bool) *ctrl.Result {
	if automaticReleaseWindowApplies(app, manualOverride) {
		if allowed, res := r.syncWindowAllows(ctx, app, stageName, false); !allowed {
			r.setSyncWindowCondition(app, metav1.ConditionFalse, syncWindowReason(res), res.Reason)
			r.updatePhase(ctx, app, paprikav1.ApplicationPending, "SyncWindowBlocked", res.Reason)
			return &ctrl.Result{RequeueAfter: r.syncWindowRequeueAfter(res.NextTransition)}
		}
	}

	if releaseNeedsManualSync(app, manualOverride) {
		r.updatePhase(ctx, app, paprikav1.ApplicationPending, "AwaitingManualSync", "syncPolicy is Manual")
		return &ctrl.Result{}
	}
	if promotionTriggered(app) && !promotionReady(app) {
		r.updatePhase(ctx, app, paprikav1.ApplicationPending, "AwaitingPromotion", "waiting for a verified upstream release")
		return &ctrl.Result{RequeueAfter: r.transientRequeue()}
	}
	return nil
}

func automaticReleaseWindowApplies(app *paprikav1.Application, manualOverride bool) bool {
	return !manualOverride && app.Spec.SyncPolicy == paprikav1.SyncAuto && len(app.Spec.SyncWindows) > 0
}

func releaseNeedsManualSync(app *paprikav1.Application, manualOverride bool) bool {
	return !manualOverride && (app.Spec.SyncPolicy == paprikav1.SyncManual || manualTriggered(app)) && !promotionReady(app)
}

//nolint:cyclop,nestif // adoption branches on terminal phase, retry-budget exhaustion, and manual override.
func (r *ApplicationReconciler) adoptExistingRelease(ctx context.Context, app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage, releaseName string) (ctrl.Result, error) {
	var release paprikav1.Release
	if err := r.client.Get(ctx, types.NamespacedName{Name: releaseName, Namespace: app.Namespace}, &release); err != nil {
		return ctrl.Result{}, fmt.Errorf("get existing release after create conflict: %w", err)
	}

	app.Status.ReleaseRef = releaseName
	markPromotionStarted(app)
	if applicationReleasePhaseTerminal(release.Status.Phase) {
		manual := manualSyncRequested(app)
		if !manual && releaseAutoRetriesExhausted(app, &release) {
			// Retry cap backstop: do NOT resurrect the release again. Leave it
			// terminal, surface the condition, and park the app in the
			// replacement flow (whose gate keeps polling the source) instead
			// of thrashing create->adopt->resync forever.
			log.FromContext(ctx).Info("Release auto-retry budget exhausted; not resyncing terminal release",
				"release", releaseName, "retries", releaseAutoRetryCount(&release))
			setReleaseRetriesExhaustedCondition(app, &release)
			r.setApplicationPhase(ctx, app, paprikav1.ApplicationRolledBack, releaseRetriesExhaustedCondition,
				"release retry budget exhausted; waiting for a source change or manual sync")
			if err := r.patchAppStatus(ctx, app); err != nil {
				return ctrl.Result{}, fmt.Errorf("patch application status after retry exhaustion: %w", err)
			}
			return ctrl.Result{RequeueAfter: time.Minute}, nil
		}
		origin := releaseResyncAutomatic
		if manual {
			origin = releaseResyncManual
		}
		if err := r.requestReleaseResync(ctx, app.Namespace, releaseName, origin); err != nil {
			return ctrl.Result{}, err
		}
		r.setApplicationPhase(ctx, app, paprikav1.ApplicationPending, "ReleaseResync", "existing terminal release was marked for resync")
		if err := r.patchAppStatus(ctx, app); err != nil {
			return ctrl.Result{}, fmt.Errorf("patch application status for existing release adoption: %w", err)
		}
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}

	if release.Status.Phase != "" {
		return r.handleActiveRelease(ctx, app, targetStage, release.Status.Phase)
	}

	r.setApplicationPhase(ctx, app, paprikav1.ApplicationPromoting, "ReleaseAdopted", "adopted existing release for stage "+targetStage.Name)
	if err := r.patchAppStatus(ctx, app); err != nil {
		return ctrl.Result{}, fmt.Errorf("patch application status for existing release adoption: %w", err)
	}
	return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
}

func (r *ApplicationReconciler) handleActiveRelease(ctx context.Context, app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage, phase paprikav1.ReleasePhase) (ctrl.Result, error) {
	phaseMap := map[paprikav1.ReleasePhase]struct {
		appPhase paprikav1.ApplicationPhase
		reason   string
		requeue  bool
	}{
		paprikav1.ReleasePending:          {paprikav1.ApplicationPromoting, "ReleasePromoting", true},
		paprikav1.ReleasePromoting:        {paprikav1.ApplicationPromoting, "ReleasePromoting", true},
		paprikav1.ReleaseAwaitingApproval: {paprikav1.ApplicationPromoting, "ReleaseAwaitingApproval", true},
		paprikav1.ReleaseCanarying:        {paprikav1.ApplicationCanarying, "ReleaseCanarying", true},
		paprikav1.ReleaseVerifying:        {paprikav1.ApplicationVerifying, "ReleaseVerifying", true},
		paprikav1.ReleaseComplete:         {paprikav1.ApplicationHealthy, "ReleaseComplete", false},
		paprikav1.ReleaseFailed:           {paprikav1.ApplicationDegraded, "ReleaseFailed", true},
		paprikav1.ReleaseRolledBack:       {paprikav1.ApplicationRolledBack, "ReleaseRolledBack", true},
	}

	mapping, ok := phaseMap[phase]
	if !ok {
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}

	// Surface the deployed revision and applied parameters strictly when a
	// release succeeds, keeping them separate from desired spec.parameters and
	// status.sourceRevision if a subsequent release fails to render or roll out.
	release := r.getCurrentRelease(ctx, app)
	msg := applyActiveReleaseOutcome(app, release, phase, mapping.reason+" on stage "+targetStage.Name)
	updatePromotionReleasePhase(app, release)

	r.updatePhase(ctx, app, mapping.appPhase, mapping.reason, msg)

	if mapping.requeue {
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}
	return ctrl.Result{}, nil
}

func applyActiveReleaseOutcome(app *paprikav1.Application, release *paprikav1.Release, phase paprikav1.ReleasePhase, msg string) string {
	switch phase {
	case paprikav1.ReleaseComplete:
		recordAppliedReleaseSnapshot(app, release)
		if app.Status.OutOfSync == 0 && !applicationDiffUnavailable(app) {
			app.Status.Synced = true
		}
	case paprikav1.ReleaseFailed:
		app.Status.Synced = false
		if failureMsg := releaseFailureMessage(release); failureMsg != "" {
			app.Status.LastReleaseError = failureMsg
			msg = msg + ": " + failureMsg
			setRetryNeededCondition(app, release, failureMsg)
		} else {
			setRetryNeededCondition(app, release, msg)
		}
	case paprikav1.ReleaseRolledBack:
		app.Status.Synced = false
		if failureMsg := releaseFailureMessage(release); failureMsg != "" {
			app.Status.LastReleaseError = failureMsg
			msg = msg + ": " + failureMsg
		}
	case paprikav1.ReleasePending,
		paprikav1.ReleasePromoting,
		paprikav1.ReleaseAwaitingApproval,
		paprikav1.ReleaseCanarying,
		paprikav1.ReleaseVerifying,
		paprikav1.ReleaseSuperseded:
		app.Status.LastReleaseError = ""
		clearRetryNeededCondition(app, "Retrying", "release is in progress")
	}
	return msg
}

func (r *ApplicationReconciler) buildRelease(app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage) *paprikav1.Release {
	stableReleaseName := stableApplicationReleaseName(app.Name)
	releaseName := applicationReleaseName(app, targetStage)
	stageName := app.Name + "-" + targetStage.Name
	pipelineName := app.Name + "-pipeline"
	if app.Status.PipelineRef == "" {
		pipelineName = ""
	}

	params := releaseParameters(app, targetStage, stableReleaseName)

	annotations := map[string]string{}
	if app.Status.SourceHash != "" {
		annotations[sourceHashAnnotation] = app.Status.SourceHash
	}
	if app.Status.SourceRevision != "" {
		annotations[sourceRevisionAnnotation] = app.Status.SourceRevision
	}
	if promotionTriggered(app) && app.Status.Promotion != nil {
		candidate := app.Status.Promotion
		annotations["paprika.io/promotion-source-application"] = candidate.SourceApplication.Name
		annotations["paprika.io/promotion-source-namespace"] = candidate.SourceApplication.Namespace
		annotations[promotionSourceUIDAnnotation] = candidate.SourceApplicationUID
		annotations["paprika.io/promotion-source-release"] = candidate.SourceRelease
		annotations[promotionReleaseUIDAnnotation] = candidate.SourceReleaseUID
		annotations["paprika.io/promotion-verification-config"] = candidate.VerificationConfigHash
	}

	return &paprikav1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:        releaseName,
			Namespace:   app.Namespace,
			Annotations: annotations,
			Labels: withProjectLabels(app, map[string]string{
				engine.ManagedByLabelKey:       engine.ManagedByLabelValue,
				engine.ApplicationNameLabelKey: app.Name,
				releaseLabelKey:                releaseName,
			}),
		},
		Spec: paprikav1.ReleaseSpec{
			Pipeline:       pipelineName,
			ManifestSource: inlineReleaseManifestSource(app),
			Target:         stageName,
			Verify:         targetStage.Gates,
			OnFailure:      app.Spec.OnFailure,
			Parameters:     params,
			SyncOptions:    app.Spec.SyncOptions,
		},
	}
}

func stableApplicationReleaseName(appName string) string {
	return truncateKubernetesName(appName + "-release")
}

func applicationReleaseName(app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage) string {
	base := stableApplicationReleaseName(app.Name)
	identity := releaseIdentity(app, targetStage, base)
	if identity == "" {
		identity = multiRingIdentity(app, targetStage)
	}
	if identity == "" {
		return base
	}
	sum := sha256.Sum256([]byte(identity))
	suffix := hex.EncodeToString(sum[:])[:10]
	return addNameSuffix(base, suffix)
}

// multiRingIdentity keeps a multi-ring application's releases distinct even
// when it has no pollable source identity. Without it every ring resolves to
// the same release name, so the next ring would find the completed release
// already there, adopt it, and never deploy. Single-ring applications are
// untouched: their release names must not change under an upgrade.
func multiRingIdentity(app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage) string {
	if targetStage == nil || len(app.Spec.Stages) < 2 {
		return ""
	}
	return "ring=" + targetStage.Name
}

func releaseIdentity(app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage, stableReleaseName string) string {
	deployment := effectiveDeploymentApp(app)
	if deployment != app {
		if current := currentStageIn(deployment); current != nil {
			targetStage = current
		}
	}
	app = deployment
	if !hasReleaseIdentityInput(app, targetStage) {
		return ""
	}

	var b strings.Builder
	appendIdentityField(&b, "sourceHash", app.Status.SourceHash)
	appendIdentityField(&b, "sourceRevision", app.Status.SourceRevision)
	if promotionTriggered(app) && app.Status.Promotion != nil {
		appendIdentityField(&b, "promotionApplicationUID", app.Status.Promotion.SourceApplicationUID)
		appendIdentityField(&b, "promotionReleaseUID", app.Status.Promotion.SourceReleaseUID)
	}
	if targetStage != nil {
		appendIdentityField(&b, "stage", targetStage.Name)
	}
	writeReleaseParametersIdentity(&b, releaseParameters(app, targetStage, stableReleaseName))
	return b.String()
}

func hasReleaseIdentityInput(app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage) bool {
	hasSourceIdentity := app.Status.SourceHash != "" || app.Status.SourceRevision != ""
	hasPromotionIdentity := promotionTriggered(app) && app.Status.Promotion != nil && app.Status.Promotion.SourceReleaseUID != ""
	return hasSourceIdentity || hasPromotionIdentity || len(app.Spec.Parameters) > 0 || (targetStage != nil && len(targetStage.Parameters) > 0)
}

func appendIdentityField(b *strings.Builder, key, value string) {
	if value == "" {
		return
	}
	b.WriteString(key)
	b.WriteByte('=')
	b.WriteString(value)
	b.WriteByte('\n')
}

func writeReleaseParametersIdentity(b *strings.Builder, params map[string]string) {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("param:")
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(params[k])
		b.WriteByte('\n')
	}
}

func releaseParameters(app *paprikav1.Application, targetStage *paprikav1.ApplicationPromotionStage, stableReleaseName string) map[string]string {
	deployment := effectiveDeploymentApp(app)
	if deployment != app {
		if current := currentStageIn(deployment); current != nil {
			targetStage = current
		}
	}
	app = deployment
	params := make(map[string]string, len(app.Spec.Parameters))
	for k, v := range app.Spec.Parameters {
		params[k] = v
	}
	if targetStage != nil {
		for k, v := range targetStage.Parameters {
			params[k] = v
		}
	}
	if _, ok := params["release-name"]; !ok {
		params["release-name"] = stableReleaseName
	}
	return params
}

func releaseIdentityChanged(app *paprikav1.Application) (changed bool, desiredRelease string) {
	// Inline-source applications have no pollable source identity — their
	// release is pushed by ApplyBundle with its own timestamped name, so the
	// hash-derived desired name would always mismatch and loop resyncs.
	if app.Spec.Source.Type == paprikav1.SourceTypeInline {
		return false, ""
	}
	if app.Status.ReleaseRef == "" || len(app.Spec.Stages) == 0 {
		return false, ""
	}
	current := currentStageIn(app)
	if current == nil {
		return false, ""
	}
	desiredRelease = applicationReleaseName(app, current)
	return desiredRelease != "" && app.Status.ReleaseRef != desiredRelease, desiredRelease
}

func addNameSuffix(base, suffix string) string {
	if suffix == "" {
		return truncateKubernetesName(base)
	}
	maxBaseLen := maxKubernetesNameLength - len(suffix) - 1
	if maxBaseLen < 1 {
		return truncateKubernetesName(suffix)
	}
	if len(base) > maxBaseLen {
		base = strings.TrimRight(base[:maxBaseLen], "-")
	}
	return base + "-" + suffix
}

func truncateKubernetesName(name string) string {
	if len(name) <= maxKubernetesNameLength {
		return strings.TrimRight(name, "-")
	}
	return strings.TrimRight(name[:maxKubernetesNameLength], "-")
}

func (r *ApplicationReconciler) getCurrentReleasePhase(ctx context.Context, app *paprikav1.Application) paprikav1.ReleasePhase {
	release := r.getCurrentRelease(ctx, app)
	if release == nil {
		return ""
	}
	return release.Status.Phase
}

func (r *ApplicationReconciler) getCurrentRelease(ctx context.Context, app *paprikav1.Application) *paprikav1.Release {
	if app.Status.ReleaseRef == "" {
		return nil
	}

	var release paprikav1.Release
	if err := r.client.Get(ctx, types.NamespacedName{Name: app.Status.ReleaseRef, Namespace: app.Namespace}, &release); err != nil {
		return nil
	}

	return &release
}

func (r *ApplicationReconciler) getPipelinePhase(ctx context.Context, app *paprikav1.Application) paprikav1.PipelinePhase {
	if app.Status.PipelineRef == "" {
		return paprikav1.PipelineSucceeded
	}

	var pipeline paprikav1.Pipeline
	if err := r.client.Get(ctx, types.NamespacedName{Name: app.Status.PipelineRef, Namespace: app.Namespace}, &pipeline); err != nil {
		return ""
	}

	return pipeline.Status.Phase
}

func (r *ApplicationReconciler) updatePhase(ctx context.Context, app *paprikav1.Application, phase paprikav1.ApplicationPhase, reason, message string) {
	log := log.FromContext(ctx)

	if !r.setApplicationPhase(ctx, app, phase, reason, message) {
		return
	}
	if err := r.patchAppStatus(ctx, app); err != nil {
		log.Error(err, "Failed to update application status", "phase", phase)
	}
}

// setApplicationPhase transitions the application to the given phase, records
// the phase as a status condition, and returns true when anything changed so
// callers persist it. Callers pass the full target phase explicitly rather
// than collapsing transitions — collapsing them would hide which transitions
// are legal.
func (r *ApplicationReconciler) setApplicationPhase(ctx context.Context, app *paprikav1.Application, phase paprikav1.ApplicationPhase, reason, message string) bool {
	previousPhase := app.Status.Phase
	app.Status.Phase = phase
	if phase != paprikav1.ApplicationHealthy {
		app.Status.DeploymentObservation = nil
	}
	if !applicationPhaseSyncedEligible(phase) {
		app.Status.Synced = false
	}

	// Upsert by condition type (like every other controller here) instead of
	// appending: a thrashing release once appended 3.7k conditions and grew
	// the Application object to 641KB, slowing every status write and starving
	// the in-process admission webhooks.
	conditionsChanged := normalizePhaseConditions(app, reason, message)

	if previousPhase == phase {
		// Phase unchanged — still report when stale conditions were retired so
		// callers persist the cleanup.
		return conditionsChanged
	}

	metrics.ApplicationPhaseTotal.WithLabelValues(app.Name, app.Namespace, string(phase)).Inc()

	// ReleaseRetriesExhausted is a latch rather than a phase — it is cleared
	// by clearReleaseRetriesExhaustedCondition when a new release flow starts
	// and, as a backstop, on the transition into Healthy. It must NOT be
	// cleared on every write while Healthy: a Healthy-phase app can hold an
	// exhausted release (holdExhaustedRelease) and the latch is the signal.
	if phase == paprikav1.ApplicationHealthy {
		app.Status.LastReleaseError = ""
		clearRetryNeededCondition(app, "Recovered", "recovered to Healthy")
		if cond := meta.FindStatusCondition(app.Status.Conditions, releaseRetriesExhaustedCondition); cond != nil && cond.Status == metav1.ConditionTrue {
			meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
				Type:               releaseRetriesExhaustedCondition,
				Status:             metav1.ConditionFalse,
				LastTransitionTime: metav1.Now(),
				Reason:             "Recovered",
				Message:            "recovered to Healthy",
			})
		}
	}

	r.syncApplicationStageStatuses(ctx, app)

	r.publishApplicationEvent(ctx, app, reason, previousPhase, message)
	return true
}

func (r *ApplicationReconciler) syncApplicationStageStatuses(ctx context.Context, app *paprikav1.Application) {
	for i := range app.Spec.Stages {
		releasePhase := string(r.getCurrentReleasePhase(ctx, app))
		if releasePhase == "" {
			releasePhase = "Pending"
		}

		s := &app.Spec.Stages[i]
		var found bool
		for j := range app.Status.Stages {
			if app.Status.Stages[j].Name != s.Name {
				continue
			}
			app.Status.Stages[j].Phase = releasePhase
			now := metav1.Now()
			app.Status.Stages[j].UpdatedAt = &now
			found = true
			break
		}
		if !found {
			now := metav1.Now()
			app.Status.Stages = append(app.Status.Stages, paprikav1.ApplicationStageStatus{
				Name:      s.Name,
				Ring:      s.Ring,
				Phase:     releasePhase,
				UpdatedAt: &now,
			})
		}
	}
}

// normalizePhaseConditions makes the condition for app.Status.Phase the only
// phase condition at True: every other phase condition left True by earlier
// transitions is retired to False, and the current phase condition is created
// or re-marked True when missing. Phase conditions are mutually exclusive —
// without this, Promoting=True, Canarying=True, Verifying=True and even
// Healthy=True survive forever alongside the current phase and mislead
// anything reading conditions (fleet attention, kubectl, API consumers).
// It deliberately does not touch the ReleaseRetriesExhausted latch — that is
// not a phase and survives being held under any phase including Healthy.
//
// Returns true when it changed anything so callers can decide to persist.
func normalizePhaseConditions(app *paprikav1.Application, reason, message string) bool {
	phase := string(app.Status.Phase)
	if phase == "" {
		return false
	}

	changed := false
	now := metav1.Now()
	if cond := meta.FindStatusCondition(app.Status.Conditions, phase); cond == nil || cond.Status != metav1.ConditionTrue {
		meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
			Type:               phase,
			ObservedGeneration: app.Generation,
			Status:             metav1.ConditionTrue,
			LastTransitionTime: now,
			Reason:             reason,
			Message:            message,
		})
		changed = true
	}
	for _, other := range applicationPhaseConditionTypes {
		if other == phase {
			continue
		}
		if cond := meta.FindStatusCondition(app.Status.Conditions, other); cond != nil && cond.Status == metav1.ConditionTrue {
			meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
				Type:               other,
				ObservedGeneration: app.Generation,
				Status:             metav1.ConditionFalse,
				LastTransitionTime: now,
				Reason:             "PhaseChanged",
				Message:            "transitioned to " + phase,
			})
			changed = true
		}
	}
	return changed
}

func (r *ApplicationReconciler) publishApplicationEvent(ctx context.Context, app *paprikav1.Application, reason string, previousPhase paprikav1.ApplicationPhase, message string) {
	if r.EventBroker == nil {
		return
	}
	evt, err := events.NewEvent(events.TypeApplication, events.EventPayload{
		ResourceType:  events.TypeApplication,
		Name:          app.Name,
		Namespace:     app.Namespace,
		Phase:         string(app.Status.Phase),
		PreviousPhase: string(previousPhase),
		Reason:        reason,
		Message:       message,
		Timestamp:     r.now().UTC().Format(time.RFC3339),
	}, r.Clock)
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to create application event", "app", app.Name)
		return
	}
	r.EventBroker.Publish(ctx, events.TopicDashboard, evt)
}

func (r *ApplicationReconciler) checkSourceChanged(ctx context.Context, app *paprikav1.Application, forceRefresh bool) (bool, error) {
	if promotionSourceSelectionPending(app) {
		return false, nil
	}
	newHash, newRevision, err := r.resolveSourceHash(ctx, app, forceRefresh)
	if err != nil {
		return false, err
	}
	return r.recordResolvedSource(ctx, app, newHash, newRevision)
}

// recordResolvedSource compares a resolved source identity with the one the
// Application last recorded, records it when the managed content changed, and
// reports whether it did.
func (r *ApplicationReconciler) recordResolvedSource(ctx context.Context, app *paprikav1.Application, newHash, newRevision string) (bool, error) {
	log := log.FromContext(ctx)
	usable, err := validateResolvedSourceIdentity(ctx, app, newHash, newRevision)
	if err != nil {
		return false, err
	}
	if !usable {
		return false, nil
	}

	oldHash := app.Status.SourceHash
	oldRevision := app.Status.SourceRevision

	// Git source hashes embed the resolved commit ("<commit>:<dirHash>").
	// Compare only the content segment so commits that don't touch the managed
	// tree don't count as source changes — otherwise every unrelated push would
	// supersede an in-flight canary and restart it from step 0.
	// When the operator explicitly pins spec.source.revision to a commit SHA that
	// differs from the last recorded revision, honour the explicit pin even if
	// the managed tree hash matches.
	changed := (oldHash != "" && sourceContentHash(oldHash) != sourceContentHash(newHash)) ||
		explicitRevisionPinChanged(app, oldRevision, newRevision)

	if oldHash != "" && !changed {
		// Content unchanged: keep the stored hash/revision pinned to the commit
		// that introduced the current content. Release identity includes
		// SourceRevision, so letting it drift with HEAD would churn releases on
		// every unrelated commit.
		return false, nil
	}

	app.Status.SourceHash = newHash
	app.Status.SourceRevision = newRevision
	if err := r.patchAppStatus(ctx, app); err != nil {
		return false, fmt.Errorf("failed to update source hash: %w", err)
	}

	log.V(1).Info("Source identity checked",
		"namespace", app.Namespace,
		"name", app.Name,
		"oldHash", oldHash,
		"newHash", newHash,
		"oldRevision", oldRevision,
		"newRevision", newRevision,
		"changed", changed)

	if oldHash == "" {
		return false, nil
	}

	return changed, nil
}

func explicitRevisionPinChanged(app *paprikav1.Application, oldRevision, newRevision string) bool {
	return app.Spec.Source.Type == paprikav1.SourceTypeGit &&
		app.Spec.Source.Revision != "" &&
		newRevision != "" &&
		app.Spec.Source.Revision == newRevision &&
		oldRevision != newRevision
}

func promotionSourceSelectionPending(app *paprikav1.Application) bool {
	return promotionTriggered(app) && app.Status.SourceRevision == ""
}

func validateResolvedSourceIdentity(ctx context.Context, app *paprikav1.Application, hash, revision string) (bool, error) {
	if hash == "" && revision == "" {
		log.FromContext(ctx).V(1).Info("Source identity check returned empty result", "namespace", app.Namespace, "name", app.Name)
		return false, nil
	}
	if promotionTriggered(app) && revision != app.Status.SourceRevision {
		return false, fmt.Errorf("promoted source resolved revision %q instead of accepted revision %q", revision, app.Status.SourceRevision)
	}
	return true, nil
}

// sourceContentHash extracts the content-addressed segment of a source hash.
// Git sources produce "<commit>:<dirHash>"; OCI/S3 sources already return a
// bare content hash, which is returned unchanged.
func sourceContentHash(hash string) string {
	if i := strings.LastIndex(hash, ":"); i >= 0 {
		return hash[i+1:]
	}
	return hash
}

func (r *ApplicationReconciler) resolveSourceHash(ctx context.Context, app *paprikav1.Application, forceRefresh bool) (hash, revision string, err error) {
	if r.isInlineSource(app) {
		return "", "", nil
	}

	if isRemoteSourceType(app.Spec.Source.Type) {
		return r.resolveTemplateSource(ctx, app, forceRefresh)
	}

	return r.resolveHelmConfigHash(ctx, app)
}

func isRemoteSourceType(t string) bool {
	switch t {
	case paprikav1.SourceTypeGit, paprikav1.SourceTypeS3, paprikav1.SourceTypeKustomize, paprikav1.SourceTypeOCI:
		return true
	}
	return false
}

// resolveTemplateSource resolves the app's template against the renderer,
// reusing the cached result for the poll path while SourceResolveTTL is fresh.
// forceRefresh (sync triggers) always performs a live resolve.
func (r *ApplicationReconciler) resolveTemplateSource(ctx context.Context, app *paprikav1.Application, forceRefresh bool) (hash, revision string, err error) {
	renderer := r.TemplateRenderer
	if renderer == nil {
		renderer = engine.NewHelmSDKRendererWithClient(r.WorkDir, r.client)
	}

	templateName := app.Name + "-template"
	var tmpl paprikav1.Template
	if getErr := r.client.Get(ctx, types.NamespacedName{Name: templateName, Namespace: app.Namespace}, &tmpl); getErr != nil {
		return "", "", fmt.Errorf("failed to get template for source check: %w", getErr)
	}

	key := sourceResolveKey(&tmpl)
	if !forceRefresh && r.SourceResolveTTL > 0 {
		if cachedHash, cachedRevision, ok := r.sourceResolveCache().get(key); ok {
			resolvedHash, hashErr := r.remoteRenderSourceHash(ctx, app, &tmpl, cachedHash)
			return resolvedHash, cachedRevision, hashErr
		}
	}

	resolveTmpl := &tmpl
	if forceRefresh {
		resolveTmpl = templateFetchingNow(&tmpl)
	}
	result, resolveErr := renderer.ResolveSource(ctx, resolveTmpl)
	if resolveErr != nil {
		return "", "", fmt.Errorf("resolve source: %w", resolveErr)
	}
	if result == nil {
		return "", "", nil
	}
	if r.SourceResolveTTL > 0 {
		r.sourceResolveCache().put(key, result.Hash, result.Revision, r.SourceResolveTTL)
	}
	hash, err = r.remoteRenderSourceHash(ctx, app, &tmpl, result.Hash)
	return hash, result.Revision, err
}

// templateFetchingNow returns tmpl with its Git fetch TTL removed, so the
// resolve fetches the branch from the remote instead of answering from a mirror
// fetched within spec.git.fetchTtl. A sync trigger is usually set seconds after
// the push it is for (BrandBrain's deploy pushes its chart bump, then annotates
// three seconds later), which a 45s TTL would otherwise answer with the
// previous commit. tmpl itself is not modified.
func templateFetchingNow(tmpl *paprikav1.Template) *paprikav1.Template {
	if tmpl.Spec.Git == nil || tmpl.Spec.Git.FetchTTL == "" {
		return tmpl
	}
	out := tmpl.DeepCopy()
	out.Spec.Git.FetchTTL = ""
	return out
}

func (r *ApplicationReconciler) evaluateHealth(ctx context.Context, app *paprikav1.Application) {
	log := log.FromContext(ctx)
	original := app
	app = effectiveDeploymentApp(app)
	if app != original {
		defer func() {
			original.Status.Health = app.Status.Health
			original.Status.HealthChecks = app.Status.HealthChecks
		}()
	}

	if len(app.Spec.HealthChecks) == 0 || r.HealthEval == nil {
		if len(app.Spec.HealthChecks) == 0 {
			if len(app.Status.HealthChecks) > 0 {
				app.Status.Health = ""
			}
			app.Status.HealthChecks = nil
		}
		metrics.DeleteHealthMetrics(app.Namespace, app.Name)
		return
	}

	previous := healthResultsByName(app.Status.HealthChecks)
	results := make([]paprikav1.HealthCheckResult, 0, len(app.Spec.HealthChecks))
	evalResults := make([]health.EvalResult, 0, len(app.Spec.HealthChecks))

	now := metav1.Time{Time: r.currentTime()}
	for _, check := range app.Spec.HealthChecks {
		prev := previous[check.Name]
		fresh := configuredHealthResultFresh(check, prev, now.Time)
		if fresh {
			results = append(results, *prev)
			evalResults = append(evalResults, evalResultFromHealthCheckResult(prev))
			continue
		}

		started := time.Now()
		result := r.evaluateHealthCheck(ctx, check, app)
		duration := time.Since(started)
		metrics.RecordHealthObservation(ctx, app.Namespace, app.Name, check.Name, result.Status, duration)
		evalResults = append(evalResults, result)
		hcr := observationResult(check, prev, result, now, duration)
		results = append(results, hcr)
		log.Info("Health check evaluated", "check", result.Name, "status", result.Status, "message", result.Message)
	}

	app.Status.HealthChecks = results
	app.Status.Health = health.AggregateHealth(evalResults)
	metrics.ReplaceHealthMetrics(app)
}

func healthResultsByName(results []paprikav1.HealthCheckResult) map[string]*paprikav1.HealthCheckResult {
	byName := make(map[string]*paprikav1.HealthCheckResult, len(results))
	for i := range results {
		result := &results[i]
		byName[result.Name] = result
	}
	return byName
}

func healthCheckResultFresh(result *paprikav1.HealthCheckResult, interval string, now time.Time) bool {
	if result == nil {
		return false
	}
	if result.CheckedAt == nil {
		return false
	}
	age := now.Sub(result.CheckedAt.Time)
	return age >= 0 && age < applicationHealthCheckInterval(interval)
}

func applicationHealthCheckInterval(interval string) time.Duration {
	if interval == "" {
		return defaultHealthCheckInterval
	}
	d, err := time.ParseDuration(interval)
	if err != nil || d <= 0 {
		return defaultHealthCheckInterval
	}
	return d
}

func evalResultFromHealthCheckResult(result *paprikav1.HealthCheckResult) health.EvalResult {
	eval := health.EvalResult{
		Name:    result.Name,
		Status:  result.Status,
		Message: result.Message,
	}
	if result.HTTPStatusCode != 0 || result.HTTPBody != "" {
		eval.HTTPResult = &health.HTTPResult{
			StatusCode: result.HTTPStatusCode,
			Body:       result.HTTPBody,
		}
	}
	return eval
}

func (r *ApplicationReconciler) evaluateDiff(ctx context.Context, app *paprikav1.Application) *engine.DiffResult {
	log := log.FromContext(ctx)
	app.Status.DeploymentObservation = nil
	// Reconciler embeddings may deliberately disable drift and live health
	// entirely, retaining persisted status for independent self-heal checks.
	if r.DiffEngine == nil && r.ClusterMgr == nil && r.ResHealth == nil {
		return nil
	}

	diffEngine, stop, remote, err := r.applicationDiffEngine(ctx, app)
	if err != nil {
		if errors.Is(err, errDriftReadsUnsupported) {
			log.V(1).Info("Diff unavailable for this target", "reason", err.Error())
		} else {
			log.Error(err, "Failed to resolve application diff target")
		}
		markApplicationDiffUnavailable(app)
		return nil
	}
	defer stop()
	if diffEngine == nil {
		return nil
	}

	result, err := r.computeApplicationDiff(ctx, app, diffEngine)
	if err != nil {
		if errors.Is(err, errInlineReleaseSuperseded) {
			log.V(1).Info("Deferring application diff until the accepted inline artifact is active", "releaseRef", app.Status.ReleaseRef)
		} else {
			log.Error(err, "Failed to compute application diff")
			app.Status.Synced = false
		}
		if remote {
			markApplicationDiffUnavailable(app)
		}
		return nil
	}

	restoreApplicationDiffAvailability(app, result)
	applyDiffSyncStatus(app, result)

	metrics.OutOfSyncGauge.WithLabelValues(app.Name, app.Namespace).Set(float64(result.OutOfSyncCount()))
	metrics.PrunableGauge.WithLabelValues(app.Name, app.Namespace).Set(float64(len(result.Deleted)))

	r.propagateApplicationHookStatuses(ctx, app)
	return result
}

func applyDiffSyncStatus(app *paprikav1.Application, result *engine.DiffResult) {
	app.Status.Resources = convertDiffToResourceSyncs(result.ResourceSyncs())
	app.Status.OutOfSync = result.OutOfSyncCount()
	app.Status.PrunedResources = len(result.Deleted)
	app.Status.PrunableResources = convertDeletedToResourceSyncs(result.Deleted)
	app.Status.Synced = result.OutOfSyncCount() == 0 && applicationPhaseSyncedEligible(app.Status.Phase)
}

func (r *ApplicationReconciler) computeApplicationDiff(ctx context.Context, app *paprikav1.Application, diff DiffEngine) (*engine.DiffResult, error) {
	app = effectiveDeploymentApp(app)
	manifests, err := r.desiredManifests(ctx, app)
	if err != nil {
		return nil, fmt.Errorf("get desired manifests: %w", err)
	}
	targetNamespace := app.Namespace
	if app.Spec.Source.TargetNamespace != "" {
		targetNamespace = app.Spec.Source.TargetNamespace
	}
	desired := r.parsedManifests(manifests, targetNamespace, app.Name)
	result, err := diff.ComputeDiff(ctx, desired, &engine.DiffOptions{
		Namespace:       targetNamespace,
		LabelSelector:   engine.ManagedByAppSelector(app.Name).String(),
		ApplicationName: app.Name,
	})
	if err != nil {
		return nil, fmt.Errorf("compare desired resources: %w", err)
	}
	return result, nil
}

func restoreApplicationDiffAvailability(app *paprikav1.Application, result *engine.DiffResult) {
	if applicationDiffUnavailable(app) && app.Status.Phase == paprikav1.ApplicationHealthy && result.OutOfSyncCount() == 0 {
		app.Status.Synced = true
	}
	clearApplicationDiffUnavailable(app)
}

func (r *ApplicationReconciler) propagateApplicationHookStatuses(ctx context.Context, app *paprikav1.Application) {
	if app.Status.ReleaseRef == "" {
		app.Status.HookStatuses = nil
	} else {
		var activeRelease paprikav1.Release
		if err := r.client.Get(ctx, types.NamespacedName{Name: app.Status.ReleaseRef, Namespace: app.Namespace}, &activeRelease); err == nil {
			app.Status.HookStatuses = activeRelease.Status.HookStatuses
		} else if apierrors.IsNotFound(err) {
			app.Status.HookStatuses = nil
		} else {
			log.FromContext(ctx).Error(err, "Failed to fetch active Release for hook status propagation")
			app.Status.HookStatuses = nil
		}
	}
}

// parseDesiredManifests splits rendered YAML manifests into unstructured objects,
// defaulting any empty namespace to the application's namespace so that diff
// keys match the live (namespaced) resources.
func parseDesiredManifests(manifests []byte, namespace string) []unstructured.Unstructured {
	docs := engine.SplitYAMLDocuments(manifests)
	desired := make([]unstructured.Unstructured, 0, len(docs))
	for _, doc := range docs {
		var obj map[string]interface{}
		if err := yaml.Unmarshal(doc, &obj); err != nil || obj == nil {
			continue
		}
		u := unstructured.Unstructured{Object: obj}
		if u.GetNamespace() == "" && !isClusterScopedKind(u.GetKind()) {
			u.SetNamespace(namespace)
		}
		desired = append(desired, u)
	}
	return desired
}

func (r *ApplicationReconciler) desiredManifests(ctx context.Context, app *paprikav1.Application) ([]byte, error) {
	if r.isInlineSource(app) {
		return r.loadInlineManifests(ctx, app)
	}

	templateName := app.Name + "-template"
	var tmpl paprikav1.Template
	if err := r.client.Get(ctx, types.NamespacedName{Name: templateName, Namespace: app.Namespace}, &tmpl); err != nil {
		return nil, fmt.Errorf("get template for diff: %w", err)
	}

	renderer := r.TemplateRenderer
	if renderer == nil {
		renderer = engine.NewHelmSDKRendererWithClient(r.WorkDir, r.client)
	}

	renderCtx := r.desiredManifestRenderContext(ctx, app)
	revision := r.driftRenderRevision(ctx, app, &tmpl, renderCtx)
	stampTemplateSourceIdentity(&tmpl, renderCtx.sourceHash, revision)

	var renderKey [32]byte
	cacheable := r.renderCache != nil && renderCtx.sourceHash != ""
	if cacheable {
		renderKey = manifestRenderCacheKey(&tmpl, renderCtx.params)
		if cached, ok := r.renderCache.get(renderKey); ok {
			return cached, nil
		}
	}

	manifests, err := renderer.Render(ctx, &tmpl, renderCtx.params)
	if err != nil {
		return nil, fmt.Errorf("render template for diff: %w", err)
	}
	if cacheable {
		r.renderCache.put(renderKey, manifests, manifestRenderCacheTTL)
	}
	return manifests, nil
}

// driftRenderRevision is the commit the drift render pins: the active
// release's, unless the poll's last resolve (still in the resolve cache) found
// another commit whose managed content is identical by the test
// checkSourceChanged applies before it declines to start a release. Both
// commits render the same manifests, and the resolved one is in the repo
// server's mirror, while the release's may not be.
//
// After a repo-server restart the mirror holds only the branch tip, at depth
// 1. In a monorepo the active release's commit is usually an ancestor of that
// tip (later commits did not touch the chart), and fetching a commit below the
// shallow boundary brings its whole tree: on omega-ha (2026-10-29) the
// brandbrain-api drift render pinned to e5e9b6d48, one commit behind the
// mirrored 29a3f4074 with an identical chart, took about 20 minutes on the repo
// server (brandbrain's tip tree is 10 GB, its chart 102 KB) and held the
// repository lock that every brandbrain resolve, sync triggers included,
// waits on.
func (r *ApplicationReconciler) driftRenderRevision(ctx context.Context, app *paprikav1.Application, tmpl *paprikav1.Template, renderCtx desiredManifestRenderContext) string {
	pinned := renderCtx.sourceRevision
	if !r.driftRenderMayReuseResolve(tmpl, renderCtx) {
		return pinned
	}
	cachedHash, cachedRevision, ok := r.sourceResolveCache().get(sourceResolveKey(tmpl))
	if !ok || cachedRevision == "" || cachedRevision == pinned {
		return pinned
	}
	resolvedHash, err := r.remoteRenderSourceHash(ctx, app, tmpl, cachedHash)
	if err != nil || sourceContentHash(resolvedHash) != sourceContentHash(renderCtx.sourceHash) {
		return pinned
	}
	return cachedRevision
}

// driftRenderMayReuseResolve reports whether a drift render has a pinned Git
// source identity to compare a cached resolve against.
func (r *ApplicationReconciler) driftRenderMayReuseResolve(tmpl *paprikav1.Template, renderCtx desiredManifestRenderContext) bool {
	return renderCtx.sourceRevision != "" && renderCtx.sourceHash != "" && r.SourceResolveTTL > 0 &&
		tmpl.Spec.Type == paprikav1.SourceTypeGit && tmpl.Spec.Git != nil
}

type desiredManifestRenderContext struct {
	params         map[string]string
	releaseName    string
	sourceHash     string
	sourceRevision string
}

func (r *ApplicationReconciler) desiredManifestRenderContext(ctx context.Context, app *paprikav1.Application) desiredManifestRenderContext {
	app = effectiveDeploymentApp(app)
	params := make(map[string]string, len(app.Spec.Parameters)+1)
	for k, v := range app.Spec.Parameters {
		params[k] = v
	}
	renderCtx := desiredManifestRenderContext{
		params:         params,
		releaseName:    app.Name + "-release",
		sourceHash:     app.Status.SourceHash,
		sourceRevision: app.Status.SourceRevision,
	}
	if app.Status.ReleaseRef != "" {
		renderCtx.releaseName = app.Status.ReleaseRef
		var activeRelease paprikav1.Release
		if err := r.client.Get(ctx, types.NamespacedName{Name: renderCtx.releaseName, Namespace: app.Namespace}, &activeRelease); err == nil {
			if promotionTriggered(app) {
				renderCtx.params = map[string]string{}
			}
			mergeActiveReleaseRenderContext(&renderCtx, &activeRelease)
		}
	}
	if _, ok := renderCtx.params["release-name"]; !ok {
		renderCtx.params["release-name"] = renderCtx.releaseName
	}
	return renderCtx
}

func mergeActiveReleaseRenderContext(renderCtx *desiredManifestRenderContext, release *paprikav1.Release) {
	for k, v := range release.Spec.Parameters {
		renderCtx.params[k] = v
	}
	if hash := release.Annotations[sourceHashAnnotation]; hash != "" {
		renderCtx.sourceHash = hash
	}
	if revision := release.Annotations[sourceRevisionAnnotation]; revision != "" {
		renderCtx.sourceRevision = revision
	}
}

func (r *ApplicationReconciler) loadInlineManifests(ctx context.Context, app *paprikav1.Application) ([]byte, error) {
	if app.Status.ReleaseRef == "" {
		return nil, errors.New("no active release for inline source")
	}
	var release paprikav1.Release
	if err := r.client.Get(ctx, types.NamespacedName{Name: app.Status.ReleaseRef, Namespace: app.Namespace}, &release); err != nil {
		return nil, fmt.Errorf("get release for inline manifests: %w", err)
	}
	snapshotName := release.Status.RenderedManifestSnapshot
	if snapshotName == "" && release.Spec.ManifestSource != nil {
		snapshotName = release.Spec.ManifestSource.ConfigMapRef
	}
	if snapshotName == "" {
		return nil, errors.New("release has no manifest snapshot")
	}
	var cm corev1.ConfigMap
	if err := r.client.Get(ctx, types.NamespacedName{Name: snapshotName, Namespace: app.Namespace}, &cm); err != nil {
		return nil, fmt.Errorf("get manifest snapshot: %w", err)
	}
	data, ok := cm.Data["manifests.yaml"]
	if !ok {
		return nil, fmt.Errorf("snapshot %q missing manifests.yaml", snapshotName)
	}
	if err := validateInlineArtifactApplicationSnapshot(&cm, &release, app); err != nil {
		return nil, fmt.Errorf("validate active inline artifact snapshot: %w", err)
	}
	return []byte(data), nil
}

func convertDiffToResourceSyncs(diffs []engine.ResourceDiff) []paprikav1.ResourceSync {
	syncs := make([]paprikav1.ResourceSync, 0, len(diffs))
	for _, d := range diffs {
		syncs = append(syncs, paprikav1.ResourceSync{
			Kind:      d.Kind,
			Name:      d.Name,
			Namespace: d.Namespace,
			Status:    d.Action,
		})
	}
	sort.Slice(syncs, func(i, j int) bool {
		return resourceStatusSortKey(syncs[i].Kind, syncs[i].Namespace, syncs[i].Name, syncs[i].Status, "") <
			resourceStatusSortKey(syncs[j].Kind, syncs[j].Namespace, syncs[j].Name, syncs[j].Status, "")
	})
	return syncs
}

// convertDeletedToResourceSyncs converts Deleted diff entries into a stable
// preview list for status.prunableResources.
func convertDeletedToResourceSyncs(diffs []engine.ResourceDiff) []paprikav1.ResourceSync {
	if len(diffs) == 0 {
		return nil
	}
	syncs := make([]paprikav1.ResourceSync, 0, len(diffs))
	for _, d := range diffs {
		syncs = append(syncs, paprikav1.ResourceSync{
			Kind:      d.Kind,
			Name:      d.Name,
			Namespace: d.Namespace,
			Status:    "Pruned",
		})
	}
	sort.Slice(syncs, func(i, j int) bool {
		return resourceStatusSortKey(syncs[i].Kind, syncs[i].Namespace, syncs[i].Name, syncs[i].Status, "") <
			resourceStatusSortKey(syncs[j].Kind, syncs[j].Namespace, syncs[j].Name, syncs[j].Status, "")
	})
	return syncs
}

func sortResourceHealth(results []paprikav1.ResourceHealth) {
	sort.Slice(results, func(i, j int) bool {
		return resourceStatusSortKey(results[i].Kind, results[i].Namespace, results[i].Name, results[i].Health, results[i].Message) <
			resourceStatusSortKey(results[j].Kind, results[j].Namespace, results[j].Name, results[j].Health, results[j].Message)
	})
}

func resourceStatusSortKey(kind, namespace, name, status, message string) string {
	return strings.Join([]string{kind, namespace, name, status, message}, "\x00")
}

// evaluateResourceHealth assesses each managed resource against the live
// objects the diff already fetched — same snapshot, no second pass through
// the API. When there is no diff result (engine disabled or diff failed) it
// falls back to per-resource reads through the health checker.
func (r *ApplicationReconciler) evaluateResourceHealth(ctx context.Context, app *paprikav1.Application, result *engine.DiffResult) {
	if result == nil && applicationDiffUnavailable(app) {
		markApplicationResourceHealthUnavailable(app)
		return
	}
	liveIndex := resourceHealthLiveIndex(result)
	if liveIndex == nil && r.ResHealth == nil {
		return
	}

	var healthResults []paprikav1.ResourceHealth
	for _, rs := range app.Status.Resources {
		// Skip resources that are no longer desired; health is only meaningful for
		// managed resources regardless of whether they are currently in sync.
		if rs.Status == "Pruned" {
			continue
		}
		var h paprikav1.ResourceHealth
		switch {
		case liveIndex != nil:
			if obj, found := liveIndex[resourceHealthKey(rs.Kind, rs.Namespace, rs.Name)]; found {
				h = health.AssessObject(&obj)
			} else {
				h = paprikav1.ResourceHealth{Kind: rs.Kind, Name: rs.Name, Namespace: rs.Namespace, Health: "Missing"}
			}
		default:
			h = r.ResHealth.Check(ctx, rs.Kind, rs.Name, rs.Namespace)
		}
		healthResults = append(healthResults, h)
	}

	app.Status.ResourceHealth = healthResults
	sortResourceHealth(app.Status.ResourceHealth)
}

func resourceHealthLiveIndex(result *engine.DiffResult) map[string]unstructured.Unstructured {
	if result == nil {
		return nil
	}
	// An empty Live set is still authoritative: every desired resource is
	// missing. Only a nil result (engine disabled or failed) allows separate
	// per-resource reads.
	index := make(map[string]unstructured.Unstructured, len(result.Live))
	for i := range result.Live {
		obj := &result.Live[i]
		index[resourceHealthKey(obj.GetKind(), obj.GetNamespace(), obj.GetName())] = *obj
	}
	return index
}

func resourceHealthKey(kind, namespace, name string) string {
	return kind + "\x00" + namespace + "\x00" + name
}

func (r *ApplicationReconciler) pruneReleaseHistory(ctx context.Context, app *paprikav1.Application) error {
	log := log.FromContext(ctx)

	var list paprikav1.ReleaseList
	if err := r.client.List(ctx, &list,
		client.InNamespace(app.Namespace),
		client.MatchingLabels{engine.ApplicationNameLabelKey: app.Name},
	); err != nil {
		return fmt.Errorf("list releases for pruning: %w", err)
	}

	if len(list.Items) <= maxReleaseHistory {
		return nil
	}

	protected, err := r.promotionReferencedReleases(ctx, app)
	if err != nil {
		return fmt.Errorf("resolve promotion-referenced releases: %w", err)
	}

	// Every terminal release other than the active one is history. Releases
	// written by an external publisher are never marked Superseded, so
	// limiting the candidates to Superseded left old Complete releases
	// occupying history slots forever.
	candidates := prunableReleaseHistory(list.Items, app.Status.ReleaseRef, protected)

	sortReleasesByTimestamp(candidates)
	toDelete := len(list.Items) - maxReleaseHistory
	if toDelete > len(candidates) {
		toDelete = len(candidates)
	}

	for i := 0; i < toDelete; i++ {
		rel := &candidates[i]
		if err := r.client.Delete(ctx, rel); client.IgnoreNotFound(err) != nil {
			log.Error(err, "Failed to prune old release", "release", rel.Name)
			continue
		}
		log.Info("Pruned old release", "release", rel.Name, "phase", rel.Status.Phase)
	}
	return nil
}

// prunableReleaseHistory keeps active, deleting and promotion-referenced
// releases out of the terminal history candidates.
func prunableReleaseHistory(releases []paprikav1.Release, activeRelease string, protected map[string]struct{}) []paprikav1.Release {
	var candidates []paprikav1.Release
	for i := range releases {
		rel := &releases[i]
		if rel.Name == activeRelease || !rel.DeletionTimestamp.IsZero() {
			continue
		}
		if _, ok := protected[rel.Name]; ok {
			continue
		}
		if releasePhasePrunable(rel.Status.Phase) {
			candidates = append(candidates, *rel)
		}
	}
	return candidates
}

// releasePhasePrunable reports whether a release in the phase is finished and
// therefore safe to drop from history once it is no longer active.
func releasePhasePrunable(phase paprikav1.ReleasePhase) bool {
	return phase == paprikav1.ReleaseSuperseded ||
		phase == paprikav1.ReleaseComplete ||
		phase == paprikav1.ReleaseFailed ||
		phase == paprikav1.ReleaseRolledBack
}

// promotionReferencedReleases returns the names of releases of app that a
// downstream Application still references as its promotion source. Pruning one
// of them would break an in-flight or just-finished promotion that identifies
// its candidate by release name and UID.
func (r *ApplicationReconciler) promotionReferencedReleases(ctx context.Context, app *paprikav1.Application) (map[string]struct{}, error) {
	var apps paprikav1.ApplicationList
	if err := r.client.List(ctx, &apps); err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	out := map[string]struct{}{}
	for i := range apps.Items {
		p := apps.Items[i].Status.Promotion
		if p == nil || p.SourceRelease == "" {
			continue
		}
		if p.SourceApplication.Name != app.Name || p.SourceApplication.Namespace != app.Namespace {
			continue
		}
		out[p.SourceRelease] = struct{}{}
	}
	return out, nil
}

func sortReleasesByTimestamp(releases []paprikav1.Release) {
	for i := range releases {
		for j := i + 1; j < len(releases); j++ {
			if releases[j].CreationTimestamp.Before(&releases[i].CreationTimestamp) {
				releases[i], releases[j] = releases[j], releases[i]
			}
		}
	}
}

func (r *ApplicationReconciler) getTargetStage(app *paprikav1.Application) string {
	stage := currentStageIn(app)
	if stage == nil {
		return ""
	}
	return stage.Name
}

// stageOrder returns the stages in ring order, with declaration order breaking
// ties so one ring can hold parallel stages.
func stageOrder(app *paprikav1.Application) []paprikav1.ApplicationPromotionStage {
	stages := make([]paprikav1.ApplicationPromotionStage, len(app.Spec.Stages))
	copy(stages, app.Spec.Stages)
	sort.SliceStable(stages, func(i, j int) bool { return stages[i].Ring < stages[j].Ring })
	return stages
}

// currentStageIn returns the stage the application deploys to now.
//
// status.currentStage records where a multi-ring flow has reached; without it
// the application starts at the lowest ring. Everything that resolves "the
// stage" — release naming, release creation, sync windows, self-heal — goes
// through here, so a ring advance moves one value rather than a dozen call
// sites still pointing at Stages[0].
func currentStageIn(app *paprikav1.Application) *paprikav1.ApplicationPromotionStage {
	if len(app.Spec.Stages) == 0 {
		return nil
	}
	if app.Status.CurrentStage != "" {
		for i := range app.Spec.Stages {
			if app.Spec.Stages[i].Name == app.Status.CurrentStage {
				return &app.Spec.Stages[i]
			}
		}
	}
	first := 0
	for i := range app.Spec.Stages {
		if app.Spec.Stages[i].Ring < app.Spec.Stages[first].Ring {
			first = i
		}
	}
	return &app.Spec.Stages[first]
}

// currentStageIndex is currentStageIn's position in ring order, or -1.
func currentStageIndex(app *paprikav1.Application) int {
	stage := currentStageIn(app)
	if stage == nil {
		return -1
	}
	ordered := stageOrder(app)
	for i := range ordered {
		if ordered[i].Name == stage.Name {
			return i
		}
	}
	return -1
}

// promoteToNextRing advances a multi-ring application once the current ring's
// release completed and nothing in it is degraded.
//
// autoPromote is read from the ring being left, not the one being entered: the
// question is whether the ring just verified may release the next one without
// an operator. The last stage has nothing to release, so a completed final ring
// rests.
func (r *ApplicationReconciler) promoteToNextRing(ctx context.Context, app *paprikav1.Application, active *paprikav1.Release) (bool, error) {
	stages := stageOrder(app)
	index := currentStageIndex(app)
	if index < 0 || index+1 >= len(stages) {
		return false, nil
	}
	if !stages[index].AutoPromote || !ringPromotable(app) {
		return false, nil
	}

	next := stages[index+1]
	release := r.buildRelease(app, &next)
	inheritVerifiedRing(release, active)
	if err := ctrl.SetControllerReference(app, release, r.Scheme); err != nil {
		return false, fmt.Errorf("set controller reference on ring release: %w", err)
	}
	if err := r.client.Create(ctx, release); err != nil && !apierrors.IsAlreadyExists(err) {
		return false, fmt.Errorf("create release for ring %d: %w", next.Ring, err)
	}

	previous := stages[index].Name
	completedRelease := app.Status.ReleaseRef
	app.Status.CurrentStage = next.Name
	app.Status.ReleaseRef = release.Name
	r.updatePhase(ctx, app, paprikav1.ApplicationPromoting, "RingPromoted",
		fmt.Sprintf("ring %s complete; promoting to %s", previous, next.Name))
	// updatePhase persists only when the phase changes, and the ring has to be
	// recorded either way.
	if err := r.persistRingAdvance(ctx, app, completedRelease, next.Name, release.Name); err != nil {
		return false, err
	}
	app.Status.CurrentStage = next.Name
	app.Status.ReleaseRef = release.Name
	log.FromContext(ctx).Info("Promoted application to the next ring",
		"from", previous, "to", next.Name, "ring", next.Ring, "release", release.Name)
	return true, nil
}

// persistRingAdvance records the ring the controller just started.
//
// It is a compare-and-set on the completed release reference rather than a
// plain status write. An inline application's release reference belongs to
// whoever publishes its bundle, and every status write preserves that external
// choice, so a promotion writing the ref directly would be reverted. Comparing
// instead means a publisher that selected a replacement while this ring
// completed keeps it, and the advance is recomputed against the new release.
func (r *ApplicationReconciler) persistRingAdvance(ctx context.Context, app *paprikav1.Application, completedRef, stage, release string) error {
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var fresh paprikav1.Application
		if err := r.client.Get(ctx, types.NamespacedName{Name: app.Name, Namespace: app.Namespace}, &fresh); err != nil {
			return fmt.Errorf("fetching application for ring advance: %w", err)
		}
		if fresh.Status.ReleaseRef != completedRef {
			log.FromContext(ctx).Info("Ring advance left a newer release reference in place",
				"completed", completedRef, "current", fresh.Status.ReleaseRef)
			return nil
		}
		fresh.Status.CurrentStage = stage
		fresh.Status.ReleaseRef = release
		if err := r.client.Status().Update(ctx, &fresh); err != nil {
			return fmt.Errorf("recording ring advance: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("persist ring advance: %w", err)
	}
	return nil
}

// inheritVerifiedRing points the next ring at what the previous ring verified.
//
// For an inline application the manifest source lives on the release, not on the
// application: the publisher writes it when it creates the release, and an
// application with only a ConfigMap reference cannot reconstruct it. Rebuilding
// the source from the application would either ship a different bundle or, as
// inline bundles did, render nothing at all.
func inheritVerifiedRing(next, verified *paprikav1.Release) {
	if verified == nil {
		return
	}
	if next.Spec.ManifestSource == nil && verified.Spec.ManifestSource != nil {
		next.Spec.ManifestSource = verified.Spec.ManifestSource.DeepCopy()
	}
	for _, key := range []string{sourceHashAnnotation, sourceRevisionAnnotation} {
		if next.Annotations[key] == "" {
			next.Annotations[key] = verified.Annotations[key]
		}
	}
}

// ringPromotable reports whether a completed ring is safe to leave behind.
//
// Missing health checks are no opinion, not a failure: an application without
// checks promotes when its release completed and nothing it deployed is
// degraded. Unknown health is also not a reason to stop, or a ring deployed to
// a target with no readable drift would never advance.
func ringPromotable(app *paprikav1.Application) bool {
	if app.Status.Health == paprikav1.HealthDegraded {
		return false
	}
	for i := range app.Status.ResourceHealth {
		if app.Status.ResourceHealth[i].Health == string(paprikav1.HealthDegraded) {
			return false
		}
	}
	return true
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApplicationReconciler) handleHealthyPhase(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	r.pruneReleasesIfInline(ctx, app)
	r.prunePromotionPipelinesQuietly(ctx, app)
	if promotionTriggered(app) || manualTriggered(app) {
		return r.handleTriggeredHealthyPhase(ctx, app)
	}

	if result, err := r.reconcileReplacementActiveRelease(ctx, app); err != nil {
		return ctrl.Result{}, err
	} else if result != nil {
		return *result, nil
	}

	pollInterval := r.effectivePollInterval(ctx, app)
	if result, err := r.pollReplacementSourceOrSpec(ctx, app, pollInterval); err != nil {
		return ctrl.Result{}, err
	} else if result != nil {
		return *result, nil
	}
	if release := r.getCurrentRelease(ctx, app); release != nil && release.Status.Phase == paprikav1.ReleaseComplete {
		return r.finishCompletedRing(ctx, app, release, pollInterval)
	}

	return r.evaluateHealthyApplication(ctx, app, pollInterval)
}

func (r *ApplicationReconciler) pollReplacementSourceOrSpec(ctx context.Context, app *paprikav1.Application, pollInterval time.Duration) (*ctrl.Result, error) {
	logger := log.FromContext(ctx)
	sourceChanged, err := r.checkSourceChanged(ctx, app, false)
	if err != nil {
		logger.Error(err, "Failed to check source changes")
		return &ctrl.Result{RequeueAfter: pollInterval}, nil
	}
	if sourceChanged {
		logger.Info("Source change detected, triggering re-sync", "app", app.Name)
		res, startErr := r.startNewReleaseFlow(ctx, app, false, "SourceChanged", "source hash changed, creating a new release")
		return &res, startErr
	}
	if changed, desiredRelease := releaseIdentityChanged(app); changed {
		logger.Info("Release identity changed, triggering re-sync", "app", app.Name, "currentRelease", app.Status.ReleaseRef, "desiredRelease", desiredRelease)
		res, startErr := r.startNewReleaseFlow(ctx, app, false, "ReleaseSpecChanged", "release parameters changed, creating a new release")
		return &res, startErr
	}
	return nil, nil
}

func (r *ApplicationReconciler) reconcileReplacementActiveRelease(ctx context.Context, app *paprikav1.Application) (*ctrl.Result, error) {
	if app.Status.ReleaseRef == "" {
		return nil, nil
	}
	release := r.getCurrentRelease(ctx, app)
	if release == nil {
		if app.Status.Phase != paprikav1.ApplicationDegraded {
			return nil, nil
		}
		res, err := r.recoverDeletedFailedRelease(ctx, app)
		return &res, err
	}
	switch release.Status.Phase {
	case paprikav1.ReleaseFailed:
		return r.reconcileReplacementFailedRelease(ctx, app, release)
	case paprikav1.ReleaseSuperseded, paprikav1.ReleaseRolledBack:
		return r.reconcileReplacementTerminalRelease(ctx, app, release)
	case paprikav1.ReleaseComplete:
		if app.Status.Phase != paprikav1.ApplicationHealthy {
			r.updatePhase(ctx, app, paprikav1.ApplicationHealthy, "ReleaseComplete", "active release completed")
		}
		return nil, nil
	case paprikav1.ReleasePending, paprikav1.ReleasePromoting, paprikav1.ReleaseCanarying,
		paprikav1.ReleaseVerifying, paprikav1.ReleaseAwaitingApproval:
		return r.reconcileResurrectedRelease(ctx, app, release.Status.Phase)
	default:
		return nil, nil
	}
}

func (r *ApplicationReconciler) reconcileResurrectedRelease(ctx context.Context, app *paprikav1.Application, phase paprikav1.ReleasePhase) (*ctrl.Result, error) {
	if app.Status.Phase != paprikav1.ApplicationDegraded && app.Status.Phase != paprikav1.ApplicationRolledBack {
		return nil, nil
	}
	stage := currentStageIn(app)
	if stage == nil {
		return nil, nil
	}
	res, err := r.handleActiveRelease(ctx, app, stage, phase)
	return &res, err
}

func (r *ApplicationReconciler) reconcileReplacementFailedRelease(ctx context.Context, app *paprikav1.Application, release *paprikav1.Release) (*ctrl.Result, error) {
	if manualSyncRequested(app) {
		if app.Spec.Source.Type != "" {
			if _, err := r.checkSourceChanged(ctx, app, true); err != nil {
				log.FromContext(ctx).Error(err, "Failed to refresh source before manual retry of failed release")
			}
		}
		res, err := r.startNewReleaseFlow(ctx, app, true, "ManualSync", "manual retry requested for failed release")
		return &res, err
	}
	if app.Status.Phase == paprikav1.ApplicationDegraded {
		res, err := r.holdFailedRelease(ctx, app, release)
		return &res, err
	}
	return nil, nil
}

func (r *ApplicationReconciler) reconcileReplacementTerminalRelease(ctx context.Context, app *paprikav1.Application, release *paprikav1.Release) (*ctrl.Result, error) {
	logger := log.FromContext(ctx)
	if !manualSyncRequested(app) && releaseAutoRetriesExhausted(app, release) {
		res, err := r.holdExhaustedRelease(ctx, app, release)
		return &res, err
	}
	if release.Status.Phase == paprikav1.ReleaseSuperseded {
		logger.Info("Active release is superseded, creating replacement release", "release", app.Status.ReleaseRef)
		res, err := r.startNewReleaseFlow(ctx, app, false, "ReleaseSuperseded", "active release was superseded, creating a replacement")
		return &res, err
	}
	logger.Info("Active release is rolled back, creating replacement release", "release", app.Status.ReleaseRef)
	res, err := r.startNewReleaseFlow(ctx, app, manualSyncRequested(app), "ReleaseRolledBack", "active release was rolled back, creating a replacement")
	return &res, err
}

// finishCompletedRing evaluates a ring whose release completed and starts the
// next ring when it is healthy and the ring allowed it.
//
// Health is evaluated before the promotion decision: a ring releases the next
// one only after its own release completed and nothing in it is degraded.
func (r *ApplicationReconciler) finishCompletedRing(ctx context.Context, app *paprikav1.Application, release *paprikav1.Release, pollInterval time.Duration) (ctrl.Result, error) {
	recordAppliedReleaseSnapshot(app, release)
	// A retry started by an older controller may have left the Application
	// Healthy throughout delivery. Verified completion must clear its stale
	// retry warning even when there is no phase transition to do so.
	if releaseRetryRecoveryComplete(app, release) {
		if cond := meta.FindStatusCondition(app.Status.Conditions, releaseRetriesExhaustedCondition); cond != nil && cond.Status == metav1.ConditionTrue {
			meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
				Type: releaseRetriesExhaustedCondition, Status: metav1.ConditionFalse,
				Reason: "Recovered", Message: "active release completed successfully",
				LastTransitionTime: metav1.Now(),
			})
		}
	}
	if app.Status.Phase != paprikav1.ApplicationHealthy {
		r.updatePhase(ctx, app, paprikav1.ApplicationHealthy, "ReleaseComplete", "active release completed")
	}
	result, err := r.evaluateHealthyApplication(ctx, app, pollInterval)
	if err != nil {
		return result, err
	}
	promoted, promoteErr := r.promoteToNextRing(ctx, app, release)
	if promoteErr != nil {
		return ctrl.Result{}, promoteErr
	}
	if promoted {
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}
	return result, nil
}

func releaseRetryRecoveryComplete(app *paprikav1.Application, release *paprikav1.Release) bool {
	if release.Name != app.Status.ReleaseRef || release.Namespace != app.Namespace ||
		release.Status.Phase != paprikav1.ReleaseComplete || release.Status.ObservedGeneration != release.Generation {
		return false
	}
	for _, annotation := range []string{rollbackAnnotation, resyncAnnotation} {
		if _, pending := release.Annotations[annotation]; pending {
			return false
		}
	}
	// Successful completion removes this annotation. Accept an explicit zero
	// too, but never interpret a malformed counter as proof of recovery.
	count, present := release.Annotations[autoRetryCountAnnotation]
	return !present || count == "0"
}

func (r *ApplicationReconciler) handleTriggeredHealthyPhase(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	// Source selection is controlled by promotion or explicit manual sync.
	// Drift and health still use the active release's pinned manifests.
	release := r.getCurrentRelease(ctx, app)
	var phase paprikav1.ReleasePhase
	if release != nil {
		phase = release.Status.Phase
	}
	updatePromotionReleasePhase(app, release)
	if phase == paprikav1.ReleaseComplete {
		return r.finishCompletedRing(ctx, app, release, r.transientRequeue())
	}
	if phase == "" || len(app.Spec.Stages) == 0 {
		return r.evaluateHealthyApplication(ctx, app, r.transientRequeue())
	}
	stage := currentStageIn(app)
	if stage == nil {
		return r.evaluateHealthyApplication(ctx, app, r.transientRequeue())
	}
	result, err := r.handleActiveRelease(ctx, app, stage, phase)
	if err != nil || result.RequeueAfter > 0 {
		if patchErr := r.patchAppStatus(ctx, app); patchErr != nil {
			return ctrl.Result{}, patchErr
		}
		return result, err
	}
	return r.evaluateHealthyApplication(ctx, app, r.transientRequeue())
}

func (r *ApplicationReconciler) evaluateHealthyApplication(ctx context.Context, app *paprikav1.Application, pollInterval time.Duration) (ctrl.Result, error) {
	log := log.FromContext(ctx)

	r.evaluateHealth(ctx, app)
	diff := r.evaluateDiff(ctx, app)
	r.evaluateResourceHealth(ctx, app, diff)
	r.recordDeploymentObservation(ctx, app, diff)
	if err := r.convergeInlineDeployedRevision(ctx, app); err != nil {
		log.Error(err, "Failed to converge deployed inline revision")
	}
	if err := r.reconcileAnalysisRuns(ctx, app); err != nil {
		log.Error(err, "Failed to reconcile analysis runs")
	}
	if err := r.reconcileSelfHeal(ctx, app); err != nil {
		log.Error(err, "Failed to reconcile self-heal")
	}
	if err := r.patchAppStatus(ctx, app); err != nil {
		log.Error(err, "Failed to update application status in Healthy phase")
	}

	return ctrl.Result{RequeueAfter: steadyStateRequeue(app, pollInterval)}, nil
}

// minimumPollInterval is the floor for spec.source.pollInterval. Anything
// smaller spins the workqueue with no dwell, so invalid or too-tight values
// fall back to the transient requeue instead of hot-looping.
const minimumPollInterval = time.Second

// effectivePollInterval resolves spec.source.pollInterval, warning once per
// reconcile on unparseable or sub-floor values rather than silently ignoring
// the field or spinning.
func (r *ApplicationReconciler) effectivePollInterval(ctx context.Context, app *paprikav1.Application) time.Duration {
	fallback := r.transientRequeue()
	raw := app.Spec.Source.PollInterval
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		log.FromContext(ctx).Info("Ignoring invalid spec.source.pollInterval",
			"app", app.Name, "namespace", app.Namespace, "pollInterval", raw, "error", err.Error())
		return fallback
	}
	if d < minimumPollInterval {
		log.FromContext(ctx).Info("spec.source.pollInterval below minimum; using fallback",
			"app", app.Name, "namespace", app.Namespace, "pollInterval", raw, "min", minimumPollInterval.String())
		return fallback
	}
	return d
}

// holdFailedRelease keeps a Degraded Application (whose active Release failed,
// e.g. from a Helm render error) polling its source and watching spec/parameter
// changes so a fix pushed to the tracked branch or a new spec.source.revision
// immediately supersedes the failed Release and deploys cleanly.
func (r *ApplicationReconciler) holdFailedRelease(ctx context.Context, app *paprikav1.Application, release *paprikav1.Release) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	app.Status.Synced = false
	failureMsg := releaseFailureMessage(release)
	app.Status.LastReleaseError = failureMsg
	setRetryNeededCondition(app, release, failureMsg)
	if failureMsg != "" {
		r.setApplicationPhase(ctx, app, paprikav1.ApplicationDegraded, "ReleaseFailed", "release "+release.Name+" failed: "+failureMsg)
	}

	// Keep observing live cluster state read-only without letting self-heal
	// resurrect the failed release.
	diff := r.evaluateDiff(ctx, app)
	r.evaluateResourceHealth(ctx, app, diff)
	r.recordDeploymentObservation(ctx, app, diff)
	app.Status.Synced = false

	pollInterval := r.effectivePollInterval(ctx, app)
	sourceChanged, err := r.checkSourceChanged(ctx, app, false)
	if err != nil {
		logger.Error(err, "Failed to check source changes while release is failed")
	} else if sourceChanged {
		logger.Info("Source change detected after failed release, starting a fresh release flow", "app", app.Name)
		return r.startNewReleaseFlow(ctx, app, false, "SourceChanged", "source changed after failed release, creating a new release")
	}

	if changed, desired := releaseIdentityChanged(app); changed {
		logger.Info("Release identity changed after failed release, starting a fresh release flow",
			"app", app.Name, "currentRelease", app.Status.ReleaseRef, "desiredRelease", desired)
		return r.startNewReleaseFlow(ctx, app, false, "ReleaseSpecChanged", "release parameters or source revision changed after failed release, creating a new release")
	}

	if patchErr := r.patchAppStatus(ctx, app); patchErr != nil {
		logger.Error(patchErr, "Failed to patch application status while holding failed release")
	}
	return ctrl.Result{RequeueAfter: steadyStateRequeue(app, pollInterval)}, nil
}

// recoverDeletedFailedRelease re-resolves the source when a Degraded
// Application's failed Release was deleted, so the replacement Release is
// pinned to the current branch head rather than the stale failing commit.
func (r *ApplicationReconciler) recoverDeletedFailedRelease(ctx context.Context, app *paprikav1.Application) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	if app.Spec.Source.Type != "" && !r.isInlineSource(app) && !promotionTriggered(app) {
		if _, err := r.checkSourceChanged(ctx, app, true); err != nil {
			logger.Error(err, "Failed to refresh source after failed release deletion")
		}
	}
	app.Status.ReleaseRef = ""
	app.Status.LastReleaseError = ""
	clearRetryNeededCondition(app, "ReleaseDeleted", "failed release was removed; creating a fresh release")
	r.setApplicationPhase(ctx, app, paprikav1.ApplicationPending, "ReleaseDeleted", "failed release was removed; re-resolving source for a fresh release")
	if err := r.patchAppStatusAllowingReleaseRefClear(ctx, app); err != nil {
		return ctrl.Result{}, fmt.Errorf("patch application status after failed release deletion: %w", err)
	}
	return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
}

// holdExhaustedRelease is the rest state for an application whose active
// release used up its automatic retry budget. It does not supersede or
// resurrect the terminal release; it keeps polling the source so a new commit
// (new source hash => new release identity => fresh retry budget) starts a
// normal replacement flow, and surfaces ReleaseRetriesExhausted so operators
// know a manual sync (paprika.io/manual-sync) is the other way out.
func (r *ApplicationReconciler) holdExhaustedRelease(ctx context.Context, app *paprikav1.Application, release *paprikav1.Release) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	logger.Info("Release auto-retry budget exhausted; holding terminal release and polling source",
		"release", release.Name, "retries", releaseAutoRetryCount(release))
	// Holding delivery must not freeze observations of the running rollback.
	// Keep this read-only: analysis and self-heal must not resurrect the release.
	diff := r.evaluateDiff(ctx, app)
	r.evaluateResourceHealth(ctx, app, diff)
	r.recordDeploymentObservation(ctx, app, diff)
	app.Status.Synced = false
	failureMsg := releaseFailureMessage(release)
	if failureMsg != "" {
		app.Status.LastReleaseError = failureMsg
	}

	if promotionTriggered(app) || manualTriggered(app) {
		setReleaseRetriesExhaustedCondition(app, release)
		setRetryNeededCondition(app, release, failureMsg)
		if err := r.patchAppStatus(ctx, app); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}

	pollInterval := r.effectivePollInterval(ctx, app)

	sourceChanged, err := r.checkSourceChanged(ctx, app, false)
	if err != nil {
		logger.Error(err, "Failed to check source changes while retry budget exhausted")
	} else if sourceChanged {
		logger.Info("Source change detected after retry exhaustion, starting a fresh release flow", "app", app.Name)
		return r.startNewReleaseFlow(ctx, app, false, "SourceChanged", "source hash changed after retry exhaustion, creating a new release")
	}

	// A parameter or stage change yields a different release identity — that
	// is a NEW release, not a resurrection of the exhausted one, so the cap
	// must not hold it. Without this the app wedges in RolledBack forever,
	// ignoring spec drift until a source commit or manual sync arrives.
	if changed, desired := releaseIdentityChanged(app); changed {
		logger.Info("Release identity changed while retry budget exhausted, starting a fresh release flow",
			"app", app.Name, "currentRelease", app.Status.ReleaseRef, "desiredRelease", desired)
		return r.startNewReleaseFlow(ctx, app, false, "ReleaseSpecChanged",
			"release parameters changed after retry exhaustion, creating a new release")
	}

	setReleaseRetriesExhaustedCondition(app, release)
	setRetryNeededCondition(app, release, failureMsg)
	if patchErr := r.patchAppStatus(ctx, app); patchErr != nil {
		logger.Error(patchErr, "Failed to patch application status while holding exhausted release")
	}
	return ctrl.Result{RequeueAfter: steadyStateRequeue(app, pollInterval)}, nil
}

func (r *ApplicationReconciler) startNewReleaseFlow(ctx context.Context, app *paprikav1.Application, manual bool, reason, message string) (ctrl.Result, error) {
	log := log.FromContext(ctx)
	targetStage := r.getTargetStage(app)
	if allowed, res := r.syncWindowAllows(ctx, app, targetStage, manual); !allowed {
		msg := "Source change detected but " + res.Reason
		log.Info(msg, "app", app.Name)
		r.setSyncWindowCondition(app, metav1.ConditionFalse, syncWindowReason(res), msg)
		if err := r.patchAppStatus(ctx, app); err != nil {
			log.Error(err, "Failed to patch sync-window status")
		}
		return ctrl.Result{RequeueAfter: r.syncWindowRequeueAfter(res.NextTransition)}, nil
	}

	r.setSyncWindowCondition(app, metav1.ConditionTrue, "Allowed", "Source change within sync window")
	clearReleaseRetriesExhaustedCondition(app)
	clearRetryNeededCondition(app, "NewReleaseFlow", "a new release flow was started")
	app.Status.LastReleaseError = ""
	if !manual {
		// A new source revision goes through every ring again. Without this reset
		// a commit made while the fleet sat on the last ring would deploy straight
		// to production and skip the rings that verify it.
		app.Status.CurrentStage = ""
	}
	if err := r.supersedeCurrentRelease(ctx, app); err != nil {
		return ctrl.Result{}, fmt.Errorf("supersede current release: %w", err)
	}
	if app.Status.ReleaseRef != "" {
		return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
	}
	r.setApplicationPhase(ctx, app, paprikav1.ApplicationPending, reason, message)
	if err := r.patchAppStatusAllowingReleaseRefClear(ctx, app); err != nil {
		return ctrl.Result{}, fmt.Errorf("patch application status for new release: %w", err)
	}
	return ctrl.Result{RequeueAfter: r.transientRequeue()}, nil
}

func (r *ApplicationReconciler) requestCurrentReleaseResync(ctx context.Context, app *paprikav1.Application) error {
	if app.Status.ReleaseRef == "" {
		return nil
	}
	// Only handleSyncTrigger's manual-override path reaches this helper, so
	// the resync is operator-requested: it resets the auto-retry counter.
	if err := r.requestReleaseResync(ctx, app.Namespace, app.Status.ReleaseRef, releaseResyncManual); err != nil {
		return fmt.Errorf("request current release resync: %w", err)
	}
	return nil
}

func (r *ApplicationReconciler) requestReleaseResync(ctx context.Context, namespace, releaseName string, origin releaseResyncOrigin) error {
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var release paprikav1.Release
		if err := r.client.Get(ctx, types.NamespacedName{Name: releaseName, Namespace: namespace}, &release); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("get release: %w", err)
		}
		if release.Annotations == nil {
			release.Annotations = map[string]string{}
		}
		release.Annotations[resyncAnnotation] = strconv.FormatInt(r.currentTime().Unix(), 10)
		delete(release.Annotations, rollbackAnnotation)
		// Retry accounting: automatic resurrections increment the counter
		// (cleared again when the release completes); manual syncs reset it.
		// A human annotating paprika.io/resync directly on the Release never
		// passes through here, so it neither counts nor resets — it simply
		// bypasses the cap for that one run.
		if origin == releaseResyncManual {
			delete(release.Annotations, autoRetryCountAnnotation)
		} else {
			release.Annotations[autoRetryCountAnnotation] = strconv.Itoa(releaseAutoRetryCount(&release) + 1)
		}
		if err := r.client.Update(ctx, &release); err != nil {
			return fmt.Errorf("update release resync annotation: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("request release resync: %w", err)
	}
	return nil
}

// releaseAutoRetryCount parses the auto-retry counter annotation, treating a
// missing or malformed value as zero.
func releaseAutoRetryCount(release *paprikav1.Release) int {
	count, err := strconv.Atoi(release.Annotations[autoRetryCountAnnotation])
	if err != nil || count < 0 {
		return 0
	}
	return count
}

// manualSyncRequested reports whether the operator has requested a manual
// sync on the Application, which bypasses (and resets) the auto-retry cap.
func manualSyncRequested(app *paprikav1.Application) bool {
	return app.Annotations[manualSyncAnnotation] != ""
}

// releaseAutoRetriesExhausted reports whether the release has used up its
// automatic retry budget for the application's CURRENT source hash. A new
// source hash produces a new release identity (and a fresh counter), so the
// cap only binds while the failing source is unchanged.
func releaseAutoRetriesExhausted(app *paprikav1.Application, release *paprikav1.Release) bool {
	if releaseAutoRetryCount(release) < maxReleaseAutoRetries {
		return false
	}
	return release.Annotations[sourceHashAnnotation] == app.Status.SourceHash
}

// setReleaseRetriesExhaustedCondition records on the Application that the
// active release's automatic retry budget is spent and tells the operator how
// to proceed.
func setReleaseRetriesExhaustedCondition(app *paprikav1.Application, release *paprikav1.Release) {
	outcome := fmt.Sprintf("failed %d automatic retries", releaseAutoRetryCount(release))
	if release.Status.Phase == paprikav1.ReleaseRolledBack {
		// A rollback spends the whole budget at once (markRolledBack), so the
		// count says nothing about how often the release was tried.
		outcome = "was rolled back and is not retried automatically"
	}
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:   releaseRetriesExhaustedCondition,
		Status: metav1.ConditionTrue,
		Reason: "AutoRetryLimitReached",
		Message: fmt.Sprintf(
			"release %s %s for source hash %q; fix the source and push a new revision, or annotate the Application with %s to retry manually",
			release.Name, outcome, app.Status.SourceHash, manualSyncAnnotation),
		LastTransitionTime: metav1.Now(),
	})
}

// clearReleaseRetriesExhaustedCondition flips the exhausted condition to False
// when a new release flow starts (new source, changed parameters, or manual
// sync).
func clearReleaseRetriesExhaustedCondition(app *paprikav1.Application) {
	if meta.FindStatusCondition(app.Status.Conditions, releaseRetriesExhaustedCondition) == nil {
		return
	}
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:               releaseRetriesExhaustedCondition,
		Status:             metav1.ConditionFalse,
		Reason:             "NewReleaseFlow",
		Message:            "a new release flow was started",
		LastTransitionTime: metav1.Now(),
	})
}

// recordAppliedReleaseSnapshot records the source revision and parameter set
// from a Release that actually succeeded and applied to the cluster. Subsequent
// failing Releases leave these fields untouched so operators and deploy tooling
// can distinguish applied state from desired spec.
func recordAppliedReleaseSnapshot(app *paprikav1.Application, release *paprikav1.Release) {
	if release == nil {
		return
	}
	if rev := release.Annotations[sourceRevisionAnnotation]; rev != "" {
		app.Status.Revision = rev
		app.Status.AppliedRevision = rev
	}
	app.Status.AppliedParameters = appliedParametersFromRelease(app, release)
	app.Status.LastReleaseError = ""
	clearRetryNeededCondition(app, "Recovered", "active release completed successfully")
}

// appliedParametersFromRelease copies the applied Release's parameters,
// omitting the controller-synthesized "release-name" entry unless the user
// explicitly declared it on the Application or stage spec.
func appliedParametersFromRelease(app *paprikav1.Application, release *paprikav1.Release) map[string]string {
	if len(release.Spec.Parameters) == 0 {
		return nil
	}
	_, explicitAppReleaseName := app.Spec.Parameters["release-name"]
	var explicitStageReleaseName bool
	if stage := currentStageIn(app); stage != nil {
		_, explicitStageReleaseName = stage.Parameters["release-name"]
	}
	out := make(map[string]string, len(release.Spec.Parameters))
	for k, v := range release.Spec.Parameters {
		if k == "release-name" && !explicitAppReleaseName && !explicitStageReleaseName {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// releaseFailureMessage extracts the most recent failure message recorded on a
// Release's status conditions so it can be surfaced directly on the Application.
func releaseFailureMessage(release *paprikav1.Release) string {
	if release == nil {
		return ""
	}
	for i := len(release.Status.Conditions) - 1; i >= 0; i-- {
		cond := release.Status.Conditions[i]
		if cond.Message == "" {
			continue
		}
		switch cond.Type {
		case "Failed", "CanaryFailed", "CanaryPromotionFailed", "VerificationFailed", "RolledBack":
			if cond.Status == metav1.ConditionTrue {
				return cond.Message
			}
		case governanceCheckedCondition, "ConftestPassed":
			if cond.Status == metav1.ConditionFalse {
				return cond.Message
			}
		}
	}
	return ""
}

// setRetryNeededCondition records on the Application that the active Release
// failed or is parked and needs a new source revision or an explicit retry,
// surfacing the Release's actual failure message and exact retry command.
func setRetryNeededCondition(app *paprikav1.Application, release *paprikav1.Release, failureMsg string) {
	reason := "ReleaseFailed"
	releaseName := app.Status.ReleaseRef
	if release != nil {
		releaseName = release.Name
		if release.Status.Phase == paprikav1.ReleaseRolledBack {
			reason = "ReleaseRolledBack"
		}
	}
	var detail string
	if failureMsg != "" {
		detail = fmt.Sprintf("release %s failed: %s; ", releaseName, failureMsg)
	} else {
		detail = fmt.Sprintf("release %s is parked in phase %s; ", releaseName, app.Status.Phase)
	}
	msg := truncateConditionMessage(fmt.Sprintf(
		"%spush a fix to the tracked source or run 'paprika apps retry %s -n %s' (or annotate %s and %s)",
		detail, app.Name, app.Namespace, syncAnnotation, manualSyncAnnotation))
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:               retryNeededCondition,
		Status:             metav1.ConditionTrue,
		Reason:             reason,
		Message:            msg,
		LastTransitionTime: metav1.Now(),
	})
}

func clearRetryNeededCondition(app *paprikav1.Application, reason, message string) {
	if meta.FindStatusCondition(app.Status.Conditions, retryNeededCondition) == nil {
		return
	}
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:               retryNeededCondition,
		Status:             metav1.ConditionFalse,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
}

func (r *ApplicationReconciler) supersedeCurrentRelease(ctx context.Context, app *paprikav1.Application) error {
	releaseRef := app.Status.ReleaseRef
	if releaseRef == "" {
		return nil
	}
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var release paprikav1.Release
		if err := r.client.Get(ctx, types.NamespacedName{Name: releaseRef, Namespace: app.Namespace}, &release); err != nil {
			if apierrors.IsNotFound(err) {
				app.Status.ReleaseRef = ""
				return nil
			}
			return fmt.Errorf("get release: %w", err)
		}
		if !applicationReleasePhaseTerminal(release.Status.Phase) {
			return nil
		}
		if release.Status.Phase != paprikav1.ReleaseSuperseded {
			release.Status.Phase = paprikav1.ReleaseSuperseded
			if err := r.client.Status().Update(ctx, &release); err != nil {
				return fmt.Errorf("update release phase: %w", err)
			}
		}
		app.Status.ReleaseRef = ""
		return nil
	}); err != nil {
		return fmt.Errorf("supersede release %s: %w", releaseRef, err)
	}
	return nil
}

func applicationReleasePhaseTerminal(phase paprikav1.ReleasePhase) bool {
	return phase == paprikav1.ReleaseComplete ||
		phase == paprikav1.ReleaseFailed ||
		phase == paprikav1.ReleaseRolledBack ||
		phase == paprikav1.ReleaseSuperseded
}

func (r *ApplicationReconciler) pruneReleasesIfInline(ctx context.Context, app *paprikav1.Application) {
	if !r.isInlineSource(app) {
		return
	}
	if err := r.pruneOldReleases(ctx, app); err != nil {
		log.FromContext(ctx).Error(err, "Failed to prune old releases")
	}
}

func (r *ApplicationReconciler) pruneOldReleases(ctx context.Context, app *paprikav1.Application) error {
	all, err := r.listReleasesSorted(ctx, app)
	if err != nil {
		return fmt.Errorf("list releases: %w", err)
	}
	if len(all) <= maxReleaseHistory {
		return nil
	}

	keep := r.selectReleasesToKeep(all, app.Status.ReleaseRef)
	protected, err := r.promotionReferencedReleases(ctx, app)
	if err != nil {
		return fmt.Errorf("resolve promotion-referenced releases: %w", err)
	}
	for name := range protected {
		keep[name] = struct{}{}
	}
	deleted, err := r.deleteReleases(ctx, all, keep, app)
	if err != nil {
		return fmt.Errorf("delete releases: %w", err)
	}
	if deleted > 0 {
		r.recordEvent(app, corev1.EventTypeNormal, "PrunedReleases", fmt.Sprintf("Pruned %d old releases", deleted))
	}
	return nil
}

func (r *ApplicationReconciler) listReleasesSorted(ctx context.Context, app *paprikav1.Application) ([]*paprikav1.Release, error) {
	var list paprikav1.ReleaseList
	if err := r.client.List(ctx, &list,
		client.InNamespace(app.Namespace),
		client.MatchingLabels{engine.ApplicationNameLabelKey: app.Name},
	); err != nil {
		return nil, fmt.Errorf("listing releases for pruning: %w", err)
	}

	all := make([]*paprikav1.Release, 0, len(list.Items))
	for i := range list.Items {
		all = append(all, &list.Items[i])
	}

	// Sort newest first.
	sort.Slice(all, func(i, j int) bool {
		return all[i].CreationTimestamp.After(all[j].CreationTimestamp.Time)
	})
	return all, nil
}

func (r *ApplicationReconciler) selectReleasesToKeep(all []*paprikav1.Release, activeRef string) map[string]struct{} {
	keep := map[string]struct{}{}
	r.protectActiveRelease(all, activeRef, keep)
	r.protectLatestNonSuperseded(all, keep)
	r.fillHistoryLimit(all, keep)
	return keep
}

func (r *ApplicationReconciler) protectActiveRelease(all []*paprikav1.Release, activeRef string, keep map[string]struct{}) {
	for _, rel := range all {
		if rel.Name == activeRef {
			keep[rel.Name] = struct{}{}
			return
		}
	}
}

func (r *ApplicationReconciler) protectLatestNonSuperseded(all []*paprikav1.Release, keep map[string]struct{}) {
	for _, rel := range all {
		if _, ok := keep[rel.Name]; ok {
			continue
		}
		if rel.Status.Phase != paprikav1.ReleaseSuperseded {
			keep[rel.Name] = struct{}{}
			return
		}
	}
}

func (r *ApplicationReconciler) fillHistoryLimit(all []*paprikav1.Release, keep map[string]struct{}) {
	kept := 0
	for _, rel := range all {
		if _, ok := keep[rel.Name]; ok {
			kept++
			continue
		}
		if kept < maxReleaseHistory {
			keep[rel.Name] = struct{}{}
			kept++
		}
	}
}

func (r *ApplicationReconciler) deleteReleases(ctx context.Context, all []*paprikav1.Release, keep map[string]struct{}, app *paprikav1.Application) (int, error) {
	deleted := 0
	for _, rel := range all {
		if _, ok := keep[rel.Name]; ok {
			continue
		}
		if err := r.client.Delete(ctx, rel); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			r.recordEvent(app, corev1.EventTypeWarning, "PruneReleaseFailed", fmt.Sprintf("Failed to prune release %s: %v", rel.Name, err))
			return deleted, fmt.Errorf("deleting release %s: %w", rel.Name, err)
		}
		deleted++
	}
	return deleted, nil
}

func (r *ApplicationReconciler) recordEvent(app *paprikav1.Application, eventType, reason, message string) {
	if r.EventRecorder != nil {
		r.EventRecorder.Event(app, eventType, reason, message)
	}
}

func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.client = mgr.GetClient()
	r.sourceMetadataReader = mgr.GetAPIReader()
	if r.now == nil {
		if r.Clock != nil {
			r.now = r.Clock.Now
		} else {
			r.now = time.Now
		}
	}
	if r.SyncWindowEvaluator == nil {
		r.SyncWindowEvaluator = syncwindow.NewEvaluator()
	}
	if r.manifestCache == nil {
		r.manifestCache = &manifestParseCache{entries: make(map[[32]byte][]unstructured.Unstructured)}
	}
	if r.renderCache == nil {
		r.renderCache = newManifestRenderCache(r.currentTime)
	}

	if err := ctrl.NewControllerManagedBy(mgr).
		// Observation-only status writes are this controller's own echo; the
		// reconcile that wrote them already scheduled the next one.
		For(&paprikav1.Application{}, builder.WithPredicates(applicationUpdateFilter())).
		Owns(&paprikav1.Template{}).
		Owns(&paprikav1.Pipeline{}).
		Owns(&paprikav1.Stage{}).
		Owns(&paprikav1.Release{}).
		Owns(&paprikav1.AnalysisRun{}).
		WithOptions(controller.Options{
			// Reconciles are dominated by cached reads and diff computation,
			// not CPU; a wider worker pool drains bursts (fleet rollouts,
			// resync storms) without piling up queue delay.
			MaxConcurrentReconciles: maxConcurrentOr(r.MaxConcurrentWorkers, 8),
			RecoverPanic:            ptr(true),
		}).
		Named("application").
		Complete(r); err != nil {
		return fmt.Errorf("setting up application controller: %w", err)
	}
	return nil
}

func (r *ApplicationReconciler) evaluateHealthCheck(ctx context.Context, check paprikav1.HealthCheck, app *paprikav1.Application) health.EvalResult {
	if check.SLO != nil {
		if _, _, err := health.SLODurations(check); err != nil {
			return health.EvalResult{Name: check.Name, Status: paprikav1.HealthUnknown, Message: err.Error()}
		}
	}
	result := r.HealthEval.Evaluate(ctx, check, app)
	if check.SLO == nil || result.HTTPResult == nil || result.HTTPResult.Reason != "" {
		return result
	}
	expected := check.HTTPProbe.ExpectedStatus
	if expected == 0 {
		expected = http.StatusOK
	}
	if result.HTTPResult.StatusCode != expected {
		result.Status = paprikav1.HealthDegraded
		result.Message = fmt.Sprintf("Expected HTTP %d, received HTTP %d", expected, result.HTTPResult.StatusCode)
	}
	return result
}

func configuredHealthResultFresh(check paprikav1.HealthCheck, previous *paprikav1.HealthCheckResult, now time.Time) bool {
	if previous == nil || previous.ConfigurationHash != health.MeasurementHash(check) || previous.CheckedAt == nil || now.Before(previous.CheckedAt.Time) {
		return false
	}
	if check.SLO == nil {
		return healthCheckResultFresh(previous, check.Interval, now)
	}
	_, period, err := health.SLODurations(check)
	return err == nil && now.Unix()/int64(period/time.Second) == previous.CheckedAt.Unix()/int64(period/time.Second)
}

func observationResult(check paprikav1.HealthCheck, prev *paprikav1.HealthCheckResult, result health.EvalResult, now metav1.Time, duration time.Duration) paprikav1.HealthCheckResult {
	hcr := paprikav1.HealthCheckResult{
		Name:                result.Name,
		Status:              result.Status,
		Message:             result.Message,
		CheckedAt:           &now,
		ConfigurationHash:   health.MeasurementHash(check),
		ConsecutiveFailures: nextHealthFailureCount(check, prev, result.Status, now.Time),
		DurationMillis:      duration.Milliseconds(),
	}
	health.CaptureEvidence(check, prev, result, &hcr)
	if check.SLO != nil {
		var history *paprikav1.SLOHistory
		if prev != nil {
			history = prev.SLOHistory
		}
		hcr.SLOHistory = health.RecordSLO(check, history, result.Status, now.Time)
	}
	return hcr
}
