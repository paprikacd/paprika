package pipelines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	logr "github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	agentclient "github.com/benebsworth/paprika/internal/agentclient"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/engine/hooks"
	"github.com/benebsworth/paprika/internal/gates"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/health"
	"github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/observability"
	"github.com/benebsworth/paprika/internal/policy"
	"github.com/benebsworth/paprika/internal/ratelimit"
	"github.com/benebsworth/paprika/internal/sharding"
	"github.com/benebsworth/paprika/internal/traffic"
)

const (
	releaseFinalizer   = "paprika.io/release-cleanup"
	rollbackAnnotation = "paprika.io/rollback-requested"
	// rollbackRequestedCondition marks a failed release whose own canary
	// settings ask for the previous release back (analysis.rollbackOnFail).
	rollbackRequestedCondition = "RollbackRequested"
	resyncAnnotation           = "paprika.io/resync"
	// hookAttemptAnnotation marks a hook object with the release UID and
	// HookAttempt that applied it. See hookAttemptID.
	hookAttemptAnnotation = "app.paprika.io/hook-attempt"
)

// Hook execution lifecycle states mirrored on Release.Status.HookStatuses.
const (
	hookStatusRunning    = "Running"
	hookStatusSucceeded  = "Succeeded"
	hookStatusFailed     = "Failed"
	hookStatusTerminated = "Terminated"
)

const (
	defaultHookTimeout     = 5 * time.Minute
	hookPhaseRequeue       = 10 * time.Second
	hookDeletePolicyBefore = "BeforeHookCreation"
)

// errHookPhasePending is returned by executeHooks when at least one hook is
// still Running. Callers must persist status and requeue without advancing
// the release phase.
var errHookPhasePending = errors.New("hook phase still in progress")

// errSyncWavePending is returned when a sync wave's resources exist but have
// not reached Healthy yet. Like errHookPhasePending it must not mark the
// release failed — the caller requeues and the apply is re-run idempotently.
var errSyncWavePending = errors.New("sync wave waiting for resources to become healthy")

const (
	// syncWaveAnnotation orders sync-phase resources into waves applied in
	// ascending order; each wave is health-gated before the next applies.
	syncWaveAnnotation = "paprika.io/sync-wave"
	// argoSyncWaveAnnotation is honored for Argo CD manifest portability.
	argoSyncWaveAnnotation = "argocd.argoproj.io/sync-wave"
	// waveGateStampAnnotation records when the release first parked on a wave
	// gate so the wait is bounded by the hook timeout budget.
	waveGateStampAnnotation = "paprika.io/wave-gate-started"
	// syncResourcesAnnotation carries the SyncResources RPC's selector payload
	// on the Release; the apply filters to those resources and the annotation
	// clears on a successful filtered apply.
	syncResourcesAnnotation = "paprika.io/sync-resources"
)

// syncResourceSelector identifies one resource in a selective sync.
type syncResourceSelector struct {
	Group     string `json:"group"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// syncResourcesPayload is the JSON body of paprika.io/sync-resources.
type syncResourcesPayload struct {
	Resources []syncResourceSelector `json:"resources"`
	// Prune additionally deletes the selected resources that are absent from
	// the desired set — Argo's "sync these, and remove them if unmanaged".
	Prune  bool   `json:"prune"`
	Reason string `json:"reason"`
}

var managedGVRs = []schema.GroupVersionResource{
	{Group: "apps", Version: "v1", Resource: "deployments"},
	{Group: "apps", Version: "v1", Resource: "statefulsets"},
	{Group: "batch", Version: "v1", Resource: "cronjobs"},
	{Group: "", Version: "v1", Resource: "serviceaccounts"},
	{Group: "", Version: "v1", Resource: "services"},
	{Group: "", Version: "v1", Resource: "persistentvolumeclaims"},
	{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
	{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
}

var knownGVRs = map[string]schema.GroupVersionResource{
	"Deployment":            {Group: "apps", Version: "v1", Resource: "deployments"},
	"StatefulSet":           {Group: "apps", Version: "v1", Resource: "statefulsets"},
	"Service":               {Group: "", Version: "v1", Resource: "services"},
	"Ingress":               {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
	"ConfigMap":             {Group: "", Version: "v1", Resource: "configmaps"},
	"Secret":                {Group: "", Version: "v1", Resource: "secrets"},
	"Namespace":             {Group: "", Version: "v1", Resource: "namespaces"},
	"Job":                   {Group: "batch", Version: "v1", Resource: "jobs"},
	"CronJob":               {Group: "batch", Version: "v1", Resource: "cronjobs"},
	"Pod":                   {Group: "", Version: "v1", Resource: "pods"},
	"ServiceAccount":        {Group: "", Version: "v1", Resource: "serviceaccounts"},
	"HTTPRoute":             {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
	"ClusterRole":           {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"},
	"ClusterRoleBinding":    {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"},
	"Role":                  {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"},
	"RoleBinding":           {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"},
	"PersistentVolumeClaim": {Group: "", Version: "v1", Resource: "persistentvolumeclaims"},
}

// TrafficRouterFactory creates a traffic router for the given configuration.
// The release controller only performs canary weight routing, so it depends on
// the smallest role interface, traffic.WeightRouter.
type TrafficRouterFactory func(cfg *paprikav1.TrafficRouter, client dynamic.Interface, stableSvc, canarySvc, ns string) (traffic.WeightRouter, error)

// ReleaseReconciler reconciles Release resources.
type ReleaseReconciler struct {
	client client.Client
	// apiReader reads the API server without the informer cache. Status
	// retries use it after a conflict, when the cache is known to be stale.
	apiReader             client.Reader
	Scheme                *runtime.Scheme
	K8sClient             kubernetes.Interface
	Namespace             string
	RestConfig            *rest.Config
	ClusterMgr            ClusterClientGetter
	DynamicClient         dynamic.Interface
	Resolver              engine.GVRResolver
	GateExecutor          GateExecutor
	ApprovalGateEvaluator ApprovalGateEvaluator
	Analyzer              Analyzer
	TemplateRenderer      AllTemplatesRenderer
	TrafficRouterFactory  TrafficRouterFactory
	ShardFilter           *sharding.Filter
	RateLimiter           *ratelimit.ControllerRateLimit
	AgentClientBuilder    func(baseURL string) AgentApplier
	// SatelliteTasks dispatches work down a live satellite link. Nil in split
	// mode, where the API pod holds the links and this controller has no route
	// to it; agent clusters then fall back to the inbound agent endpoint.
	SatelliteTasks    SatelliteTaskDispatcher
	EventRecorder     record.EventRecorder
	ProjectValidator  *governance.ProjectValidator
	PolicyEvaluator   *governance.PolicyEvaluator
	ConftestEvaluator ConftestEvaluator
	EventBroker       *events.Broker
	Clock             clock.Clock
	// MaxConcurrentWorkers bounds parallel reconciles; <=0 uses the default.
	MaxConcurrentWorkers int
}

// NewReleaseReconciler returns a ReleaseReconciler initialized with the given
// Kubernetes client. Callers should set the exported dependencies before calling
// SetupWithManager.
func NewReleaseReconciler(c client.Client) *ReleaseReconciler {
	return &ReleaseReconciler{client: c}
}

// +kubebuilder:rbac:groups=clusters.paprika.io,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=releases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=releases/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=releases/finalizers,verbs=update
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=conftestpolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=stages,verbs=get;list;watch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=templates,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=limitranges,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=resourcequotas,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=serviceaccounts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=persistentvolumeclaims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=ingresses;networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.istio.io,resources=virtualservices,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=referencegrants,verbs=get;list;watch;create;update;patch;delete
// cert-manager Certificates are applyable for the same reason HTTPRoutes are:
// a chart that exposes a service over TLS declares both, and without this the
// whole release fails to apply with a forbidden error on the Certificate.
// +kubebuilder:rbac:groups=cert-manager.io,resources=certificates,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=applications,verbs=get;update;patch
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=applications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get
// +kubebuilder:rbac:groups=core,resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apiextensions.k8s.io,resources=customresourcedefinitions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterroles,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=clusterrolebindings,verbs=get;list;watch;create;update;patch;delete
// The release controller must hold the exact read permissions delegated to
// managed Kubernetes telemetry collectors; Kubernetes rejects escalation when
// applying their ClusterRoles. The collector reads kubelet resource metrics
// through the TLS-verified API proxy and watches workload scheduling state.
// +kubebuilder:rbac:groups=core,resources=nodes/proxy,verbs=get
// +kubebuilder:rbac:groups=core,resources=replicationcontrollers,verbs=get;list;watch
// +kubebuilder:rbac:groups=apps,resources=daemonsets,verbs=get;list;watch
// +kubebuilder:rbac:groups=autoscaling,resources=horizontalpodautoscalers,verbs=get;list;watch

// Reconcile handles Release reconciliation.
//
//nolint:cyclop // release lifecycle branches are intentional.
func (r *ReleaseReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, spanErr error) {
	ctx, endSpan := observability.ReconcileSpan(ctx, "Release", req)
	defer func() { endSpan(spanErr) }()

	result := resultSuccess
	start := metrics.Timer(r.Clock)
	defer func() {
		metrics.RecordControllerReconcile("release", result, metrics.Since(r.Clock, start))
	}()

	logger := logf.FromContext(ctx)
	if r.ShardFilter != nil && !r.ShardFilter.Matches(req.Namespace) {
		logger.Info("Skipping release not in shard", "namespace", req.Namespace, "shard", r.ShardFilter.ShardID())
		return ctrl.Result{}, nil
	}

	if r.RateLimiter != nil {
		if !r.RateLimiter.AllowGlobal() {
			logger.Info("Global rate limit exceeded, requeueing", "release", req.Name)
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}
		if !r.RateLimiter.AllowApp(ratelimit.ReconcileKey(req.Namespace, req.Name)) {
			logger.Info("Per-application rate limit exceeded, requeueing", "release", req.Name)
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}
	}

	release, getErr := r.getRelease(ctx, req)
	if getErr != nil {
		result = resultError
		return ctrl.Result{}, getErr
	}
	if release.Name == "" {
		return ctrl.Result{}, nil
	}

	// V(1): releases requeue continuously during promotion — at info level the
	// zap allocation churn measurably feeds GC at fleet scale.
	logger.V(1).Info("Reconciling Release",
		"namespace", release.Namespace,
		"name", release.Name,
		"phase", release.Status.Phase,
		"generation", release.Generation,
		"observedGeneration", release.Status.ObservedGeneration)

	if !release.DeletionTimestamp.IsZero() {
		return r.handleReleaseDeletion(ctx, &release)
	}

	if !controllerutil.ContainsFinalizer(&release, releaseFinalizer) {
		if err := r.ensureReleaseFinalizer(ctx, &release); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
	}

	return r.reconcileReleasePhase(ctx, req, &release, start, &result)
}

func (r *ReleaseReconciler) reconcileReleasePhase(ctx context.Context, req ctrl.Request, release *paprikav1.Release, start time.Time, result *string) (ctrl.Result, error) {
	if res, handled, err := r.handleResyncAnnotation(ctx, release, result); handled {
		return res, err
	}

	// Handle rollback requests before checking for terminal phases so that a
	// failed release with OnFailure=rollback, or any release annotated with
	// paprika.io/rollback-requested, can be rolled back.
	if r.shouldRollback(release) {
		return r.handleFailedRollback(ctx, release, result)
	}

	if r.isReleaseTerminal(release) {
		return ctrl.Result{}, nil
	}

	if release.Status.Phase == paprikav1.ReleasePending {
		return r.handlePendingPhase(ctx, release, result)
	}

	if release.Status.Phase == paprikav1.ReleaseAwaitingApproval {
		return r.handleAwaitingApprovalPhase(ctx, release, result)
	}

	if err := r.checkConcurrentRelease(ctx, release); err != nil {
		*result = resultError
		return ctrl.Result{}, err
	}

	if release.Status.Phase == "" {
		return r.initiateRelease(ctx, release, req.Namespace, result)
	}

	if release.Status.Phase == paprikav1.ReleasePromoting {
		return r.handlePromotingPhase(ctx, release, result)
	}

	if release.Status.Phase == paprikav1.ReleaseCanarying {
		return r.reconcileCanary(ctx, release, start, result)
	}

	if release.Status.Phase == paprikav1.ReleaseVerifying {
		return r.handleVerifyingPhase(ctx, release, result)
	}

	return ctrl.Result{}, nil
}

func (r *ReleaseReconciler) getRelease(ctx context.Context, req ctrl.Request) (paprikav1.Release, error) {
	var release paprikav1.Release
	if err := r.client.Get(ctx, req.NamespacedName, &release); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return release, fmt.Errorf("getting release: %w", err)
		}
		return release, nil
	}
	return release, nil
}

func (r *ReleaseReconciler) ensureReleaseFinalizer(ctx context.Context, release *paprikav1.Release) error {
	if controllerutil.ContainsFinalizer(release, releaseFinalizer) {
		return nil
	}
	// RetryOnConflict with a fresh Get: status writers (and the initial
	// status update racing the create reconcile) bump resourceVersion
	// constantly, so updating the reconcile-fetched object conflicts.
	retryErr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current paprikav1.Release
		if err := r.client.Get(ctx, client.ObjectKeyFromObject(release), &current); err != nil {
			return fmt.Errorf("getting release for finalizer: %w", err)
		}
		if controllerutil.ContainsFinalizer(&current, releaseFinalizer) {
			return nil
		}
		controllerutil.AddFinalizer(&current, releaseFinalizer)
		if err := r.client.Update(ctx, &current); err != nil {
			return fmt.Errorf("adding release finalizer: %w", err)
		}
		return nil
	})
	if retryErr != nil {
		return fmt.Errorf("adding release finalizer after conflict retries: %w", retryErr)
	}
	return nil
}

func (r *ReleaseReconciler) handleReleaseDeletion(ctx context.Context, release *paprikav1.Release) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(release, releaseFinalizer) {
		return ctrl.Result{}, nil
	}
	if err := r.cleanup(ctx, release); err != nil {
		return ctrl.Result{}, fmt.Errorf("cleaning up release: %w", err)
	}
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current paprikav1.Release
		if err := r.client.Get(ctx, client.ObjectKeyFromObject(release), &current); err != nil {
			if apierrors.IsNotFound(err) {
				// Already gone — nothing left to unfinalize.
				return nil
			}
			return fmt.Errorf("getting release for finalizer removal: %w", err)
		}
		if !controllerutil.ContainsFinalizer(&current, releaseFinalizer) {
			return nil
		}
		controllerutil.RemoveFinalizer(&current, releaseFinalizer)
		if err := r.client.Update(ctx, &current); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("removing release finalizer: %w", err)
		}
		return nil
	}); err != nil {
		return ctrl.Result{}, fmt.Errorf("removing release finalizer after conflict retries: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *ReleaseReconciler) isReleaseTerminal(release *paprikav1.Release) bool {
	return release.Status.Phase == paprikav1.ReleaseComplete ||
		release.Status.Phase == paprikav1.ReleaseFailed ||
		release.Status.Phase == paprikav1.ReleaseRolledBack ||
		release.Status.Phase == paprikav1.ReleaseSuperseded
}

func (r *ReleaseReconciler) handleResyncAnnotation(ctx context.Context, release *paprikav1.Release, result *string) (res ctrl.Result, handled bool, err error) {
	if _, ok := release.Annotations[resyncAnnotation]; !ok {
		return ctrl.Result{}, false, nil
	}

	if r.isReleaseTerminal(release) {
		oldPhase := release.Status.Phase
		release.Status.Phase = paprikav1.ReleasePending
		// Reset canary progress so the re-run starts the canary from step 0.
		// Stale CanaryStepIndex/CanaryStepStartedAt from the previous run
		// would otherwise skip canary steps and instantly trip the progress
		// deadline on the resurrected release.
		release.Status.CanaryWeight = 0
		release.Status.CanaryStepIndex = 0
		release.Status.CanaryStepStartedAt = nil
		release.Status.CompletedAt = nil
		// A new attempt must run its hooks again. Carrying Succeeded skips
		// migration; carrying Failed makes every explicit retry fail immediately.
		release.Status.HookStatuses = nil
		release.Status.HookAttempt++
		for _, condition := range []string{"Failed", "VerificationFailed", "CanaryFailed", "CanaryPromotionFailed", "CanaryAnalysis", rollbackRequestedCondition, "RolledBack"} {
			meta.RemoveStatusCondition(&release.Status.Conditions, condition)
		}
		if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
			*result = resultError
			return ctrl.Result{}, true, fmt.Errorf("resetting release phase to pending: %w", err)
		}
	}

	patch := client.MergeFrom(release.DeepCopy())
	delete(release.Annotations, resyncAnnotation)
	if err := r.client.Patch(ctx, release, patch); err != nil {
		*result = resultError
		return ctrl.Result{}, true, fmt.Errorf("clearing resync annotation: %w", err)
	}
	return ctrl.Result{RequeueAfter: 1 * time.Second}, true, nil
}

func (r *ReleaseReconciler) hasCanarySteps(stage *paprikav1.Stage) bool {
	return stage.Spec.Canary != nil && len(stage.Spec.Canary.Steps) > 0
}

func (r *ReleaseReconciler) transitionToVerifying(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	oldPhase := release.Status.Phase
	release.Status.Phase = paprikav1.ReleaseVerifying
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Verifying").Inc()
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to transition to verifying: %w", err)
	}
	return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
}

func (r *ReleaseReconciler) getCanaryInterval(canaryCfg *paprikav1.CanaryConfig) time.Duration {
	if canaryCfg.IntervalSeconds > 0 {
		return time.Duration(canaryCfg.IntervalSeconds) * time.Second
	}
	return 30 * time.Second
}

func (r *ReleaseReconciler) shouldRollback(release *paprikav1.Release) bool {
	// Already rolled-back or superseded releases should not be re-processed.
	if release.Status.Phase == paprikav1.ReleaseRolledBack ||
		release.Status.Phase == paprikav1.ReleaseSuperseded {
		return false
	}
	if release.Spec.OnFailure != nil && release.Spec.OnFailure.Action == rollbackAction {
		if _, ok := release.Annotations[rollbackAnnotation]; ok {
			return true
		}
	}
	if hasReleaseConditionTrue(release.Status.Conditions, "RollbackBlocked") {
		return false
	}
	if release.Status.Phase != paprikav1.ReleaseFailed {
		return false
	}
	return hasReleaseConditionTrue(release.Status.Conditions, rollbackRequestedCondition) ||
		(release.Spec.OnFailure != nil && release.Spec.OnFailure.Action == rollbackAction)
}

func hasReleaseConditionTrue(conditions []metav1.Condition, condType string) bool {
	for i := len(conditions) - 1; i >= 0; i-- {
		if conditions[i].Type == condType {
			return conditions[i].Status == metav1.ConditionTrue
		}
	}
	return false
}

// concurrentReleaseRequeue is how often a release parked behind another release
// re-checks. Nothing notifies a release when the one ahead of it finishes, so
// without a requeue it waits for an unrelated event.
const concurrentReleaseRequeue = 10 * time.Second

func (r *ReleaseReconciler) handlePendingPhase(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	hasActiveConcurrent, err := r.hasActiveConcurrentRelease(ctx, release)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("checking active concurrent release: %w", err)
	}
	if hasActiveConcurrent {
		return ctrl.Result{RequeueAfter: concurrentReleaseRequeue}, nil
	}
	oldPhase := release.Status.Phase
	release.Status.Phase = paprikav1.ReleasePromoting
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Promoting").Inc()
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to transition from pending to promoting: %w", err)
	}
	return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
}

func (r *ReleaseReconciler) handleAwaitingApprovalPhase(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	approved, rejected, err := r.checkApprovalGates(ctx, release)
	if err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("checking approval gates: %w", err)
	}
	if rejected {
		return r.failRelease(ctx, release, result)
	}
	if approved {
		oldPhase := release.Status.Phase
		release.Status.Phase = paprikav1.ReleasePromoting
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Promoting").Inc()
		if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("failed to transition from awaiting approval to promoting: %w", err)
		}
		return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
	}
	return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
}

func (r *ReleaseReconciler) initiateRelease(ctx context.Context, release *paprikav1.Release, namespace string, result *string) (ctrl.Result, error) {
	var stage paprikav1.Stage
	if err := r.client.Get(ctx, types.NamespacedName{Name: release.Spec.Target, Namespace: namespace}, &stage); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("target stage %q not found: %w", release.Spec.Target, err)
	}

	oldPhase := release.Status.Phase
	release.Status.Phase = paprikav1.ReleasePromoting
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Promoting").Inc()
	release.Status.CurrentStage = release.Spec.Target
	release.Status.PromotionHistory = append(release.Status.PromotionHistory, paprikav1.PromotionEntry{
		Stage:     release.Spec.Target,
		Result:    "Pending",
		Timestamp: metav1.Now(),
	})
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to set release promoting: %w", err)
	}
	return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
}

// requeueForHooks persists the in-memory HookStatuses (so progress survives
// the next reconcile's re-fetch) and returns a requeue Result. The release
// phase is NOT advanced: the caller leaves it in Promoting so the next
// reconcile re-enters executeHooks and resumes the re-entrancy state machine.
func (r *ReleaseReconciler) requeueForHooks(
	ctx context.Context,
	release *paprikav1.Release,
	oldPhase paprikav1.ReleasePhase,
	result *string,
) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	log.Info("Promotion waiting on hooks; requeuing", "release", release.Name)
	if patchErr := r.patchReleaseStatus(ctx, release, oldPhase); patchErr != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to patch release status during hook wait: %w", patchErr)
	}
	return ctrl.Result{RequeueAfter: hookPhaseRequeue}, nil
}

// managementPolicyRequeueInterval is how often a release parked on a withheld
// policy rechecks. It is minutes, not seconds: the only thing that changes the
// answer is an operator editing a Cluster, and polling faster would just add
// status writes without shortening anyone's wait in practice.
const managementPolicyRequeueInterval = 5 * time.Minute

// requeueForManagementPolicy parks a release whose target withholds the action
// it needs. The phase stays Promoting — the release has not failed, it is
// waiting — and a condition names the refused action and the effective policy
// set so the fix is a specific edit rather than a guess.
func (r *ReleaseReconciler) requeueForManagementPolicy(
	ctx context.Context,
	release *paprikav1.Release,
	oldPhase paprikav1.ReleasePhase,
	cause error,
	result *string,
) (ctrl.Result, error) {
	logf.FromContext(ctx).Info("Promotion is waiting on the target's management policies",
		"release", release.Name, "reason", cause.Error())
	meta.SetStatusCondition(&release.Status.Conditions, metav1.Condition{
		Type:               "PromotionPolicyWithheld",
		Status:             metav1.ConditionTrue,
		Reason:             "ManagementPolicyRefused",
		Message:            cause.Error(),
		ObservedGeneration: release.Generation,
		LastTransitionTime: metav1.Now(),
	})
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to record withheld management policy: %w", err)
	}
	return ctrl.Result{RequeueAfter: managementPolicyRequeueInterval}, nil
}

func (r *ReleaseReconciler) handlePromotingPhase(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	oldPhase := release.Status.Phase

	approved, rejected, err := r.checkApprovalGates(ctx, release)
	if err != nil {
		log.Error(err, "Failed to check approval gates", "release", release.Name)
		r.recordFailure(release, "ApprovalGateError", err)
		release.Status.Phase = paprikav1.ReleaseFailed
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Failed").Inc()
		if updateErr := r.patchReleaseStatus(ctx, release, oldPhase); updateErr != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("failed to set release failed: %w", updateErr)
		}
		return ctrl.Result{}, nil
	}
	if rejected {
		return r.failRelease(ctx, release, result)
	}
	if !approved {
		release.Status.Phase = paprikav1.ReleaseAwaitingApproval
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "AwaitingApproval").Inc()
		if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("failed to transition to awaiting approval: %w", err)
		}
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
	}

	if err := r.promote(ctx, release); err != nil {
		if errors.Is(err, ErrManagementPolicyWithheld) {
			return r.requeueForManagementPolicy(ctx, release, oldPhase, err, result)
		}
		if errors.Is(err, errHookPhasePending) || errors.Is(err, errSyncWavePending) {
			return r.requeueForHooks(ctx, release, oldPhase, result)
		}
		if errors.Is(err, errConftestBlocked) {
			// Conftest gate blocked promotion (fail-closed). The gate has already recorded the
			// ConftestPassed=False condition and patched status; leave the release non-terminal
			// (Promoting) so the next reconcile re-evaluates after the policy/manifest is fixed.
			log.Info("Promotion blocked by conftest gate; requeuing", "release", release.Name, "err", err)
			return ctrl.Result{RequeueAfter: conftestBlockedRequeueInterval}, nil
		}
		log.Error(err, "Promotion failed", "release", release.Name)
		r.recordFailure(release, "PromotionFailed", err)
		release.Status.Phase = paprikav1.ReleaseFailed
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Failed").Inc()
		if updateErr := r.patchReleaseStatus(ctx, release, oldPhase); updateErr != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("failed to set release failed: %w", updateErr)
		}
		return ctrl.Result{}, nil
	}

	return r.advanceAfterPromotion(ctx, release, oldPhase, result)
}

// advanceAfterPromotion selects the delivery strategy the promoted release now
// follows: an advanced Rollout, a canary ladder, or straight verification.
func (r *ReleaseReconciler) advanceAfterPromotion(
	ctx context.Context,
	release *paprikav1.Release,
	oldPhase paprikav1.ReleasePhase,
	result *string,
) (ctrl.Result, error) {
	var stage paprikav1.Stage
	stageErr := r.client.Get(ctx, types.NamespacedName{Name: release.Spec.Target, Namespace: release.Namespace}, &stage)
	if stageErr == nil {
		if policyErr := r.rolloutPolicyError(ctx, &stage, release.Namespace); policyErr != nil {
			return r.requeueForManagementPolicy(ctx, release, oldPhase, policyErr, result)
		}
		if stage.Spec.RolloutStrategy != nil {
			return r.reconcileRolloutManagedRelease(ctx, release, &stage, result)
		}
	}

	switch {
	case stageErr == nil && stage.Spec.Canary != nil && len(stage.Spec.Canary.Steps) > 0:
		release.Status.Phase = paprikav1.ReleaseCanarying
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Canarying").Inc()
		release.Status.CanaryStepIndex = 0
		release.Status.CanaryWeight = stage.Spec.Canary.Steps[0]
	default:
		release.Status.Phase = paprikav1.ReleaseVerifying
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Verifying").Inc()
	}
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to update release phase: %w", err)
	}
	return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
}

func (r *ReleaseReconciler) reconcileRolloutManagedRelease(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, result *string) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	rolloutName := release.Name + "-rollout"

	var ro rolloutsv1alpha1.Rollout
	err := r.client.Get(ctx, types.NamespacedName{Name: rolloutName, Namespace: release.Namespace}, &ro)
	if err != nil && !apierrors.IsNotFound(err) {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("getting rollout %s: %w", rolloutName, err)
	}

	expected := r.buildRollout(release, stage, rolloutName)
	if apierrors.IsNotFound(err) {
		if err := r.client.Create(ctx, expected); err != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("creating rollout %s: %w", rolloutName, err)
		}
		release.Status.RolloutRef = rolloutName
		release.Status.Phase = paprikav1.ReleaseCanarying
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Canarying").Inc()
		if err := r.patchReleaseStatus(ctx, release, release.Status.Phase); err != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("updating release status: %w", err)
		}
		return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
	}

	ro.Spec = expected.Spec
	ro.Labels = expected.Labels
	if err := r.client.Update(ctx, &ro); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("updating rollout %s: %w", rolloutName, err)
	}

	release.Status.RolloutRef = rolloutName
	oldPhase := release.Status.Phase
	switch ro.Status.Phase {
	case rolloutsv1alpha1.RolloutPhaseHealthy:
		release.Status.Phase = paprikav1.ReleaseVerifying
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Verifying").Inc()
	case rolloutsv1alpha1.RolloutPhaseFailed, rolloutsv1alpha1.RolloutPhaseDegraded:
		release.Status.Phase = paprikav1.ReleaseFailed
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Failed").Inc()
	case rolloutsv1alpha1.RolloutPhaseRolledBack:
		release.Status.Phase = paprikav1.ReleaseRolledBack
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "RolledBack").Inc()
	default:
		release.Status.Phase = paprikav1.ReleaseCanarying
	}

	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("patching release status: %w", err)
	}
	log.Info("Rollout-managed release reconciled", "rollout", rolloutName, "phase", release.Status.Phase)
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *ReleaseReconciler) buildRollout(release *paprikav1.Release, stage *paprikav1.Stage, name string) *rolloutsv1alpha1.Rollout {
	ro := &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: release.Namespace,
			Labels:    release.Labels,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: paprikav1.GroupVersion.String(),
				Kind:       "Release",
				Name:       release.Name,
				UID:        release.UID,
				Controller: ptr(true),
			}},
		},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Target: rolloutsv1alpha1.RolloutTarget{
				Kind: "Deployment",
				Name: release.Name + "-deployment",
			},
			Strategy:      *stage.Spec.RolloutStrategy,
			TrafficRouter: convertRolloutTrafficRouter(stage.Spec.TrafficRouter),
		},
	}
	return ro
}

func convertRolloutTrafficRouter(tr *paprikav1.TrafficRouter) *rolloutsv1alpha1.TrafficRouter {
	if tr == nil {
		return nil
	}
	out := &rolloutsv1alpha1.TrafficRouter{
		Provider: tr.Provider,
	}
	if tr.Istio != nil {
		out.Istio = &rolloutsv1alpha1.IstioRouterConfig{
			VirtualService: tr.Istio.VirtualService,
			Routes:         tr.Istio.Routes,
			Hosts:          tr.Istio.Hosts,
			StableService:  tr.Istio.StableService,
			CanaryService:  tr.Istio.CanaryService,
		}
	}
	if tr.GatewayAPI != nil {
		out.GatewayAPI = &rolloutsv1alpha1.GatewayAPIRouterConfig{
			HTTPRoute:     tr.GatewayAPI.HTTPRoute,
			StableService: tr.GatewayAPI.StableService,
			CanaryService: tr.GatewayAPI.CanaryService,
		}
	}
	return out
}

func (r *ReleaseReconciler) handleVerifyingPhase(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	if r.verify(ctx, release) {
		return r.completeRelease(ctx, release, result)
	}
	return r.failRelease(ctx, release, result)
}

func (r *ReleaseReconciler) completeRelease(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	oldPhase := release.Status.Phase
	release.Status.Phase = paprikav1.ReleaseComplete
	completedAt := metav1.NewTime(r.now())
	release.Status.CompletedAt = &completedAt
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Complete").Inc()
	if len(release.Status.PromotionHistory) > 0 {
		release.Status.PromotionHistory[len(release.Status.PromotionHistory)-1].Result = "Passed"
	}
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to set release complete: %w", err)
	}
	// The auto-retry cap counts CONSECUTIVE failed automatic re-runs: a
	// successful completion clears the counter so future legitimate resyncs
	// (self-heal, inline updates) start from a clean slate. Best-effort.
	if _, ok := release.Annotations[autoRetryCountAnnotation]; ok {
		patch := client.MergeFrom(release.DeepCopy())
		delete(release.Annotations, autoRetryCountAnnotation)
		if err := r.client.Patch(ctx, release, patch); err != nil {
			logf.FromContext(ctx).Error(err, "Failed to clear auto-retry counter on completed release", "release", release.Name)
		}
	}
	return ctrl.Result{}, nil
}

func (r *ReleaseReconciler) failRelease(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	oldPhase := release.Status.Phase
	release.Status.Phase = paprikav1.ReleaseFailed
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Failed").Inc()
	if len(release.Status.PromotionHistory) > 0 {
		release.Status.PromotionHistory[len(release.Status.PromotionHistory)-1].Result = "Failed"
	}
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to set release failed: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *ReleaseReconciler) handleFailedRollback(ctx context.Context, release *paprikav1.Release, result *string) (ctrl.Result, error) {
	if err := r.rollback(ctx, release); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("rollback failed: %w", err)
	}
	if release.Status.Phase == paprikav1.ReleaseRolledBack {
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "RolledBack").Inc()
	}
	return ctrl.Result{}, nil
}

func (r *ReleaseReconciler) patchReleaseStatus(ctx context.Context, release *paprikav1.Release, oldPhase paprikav1.ReleasePhase) error {
	desiredStatus := release.Status.DeepCopy()
	attempt := 0
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		// See patchAppStatusPreserving: after a conflict the cached copy is
		// stale, so the retry reads the API server.
		reader := client.Reader(r.client)
		if attempt > 0 && r.apiReader != nil {
			reader = r.apiReader
		}
		attempt++
		var fresh paprikav1.Release
		if err := reader.Get(ctx, types.NamespacedName{Name: release.Name, Namespace: release.Namespace}, &fresh); err != nil {
			return fmt.Errorf("fetching release for status update: %w", err)
		}
		fresh.Status = *desiredStatus
		fresh.Status.ObservedGeneration = fresh.Generation
		if err := r.client.Status().Update(ctx, &fresh); err != nil {
			return fmt.Errorf("updating release status: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("patching release status: %w", err)
	}

	if release.Status.Phase != oldPhase {
		metrics.ReleaseTransitions.Add(ctx, 1, metric.WithAttributes(
			attribute.String("from", string(oldPhase)),
			attribute.String("to", string(release.Status.Phase)),
		))
	}

	r.publishReleaseEvent(ctx, release, oldPhase)
	return nil
}

func (r *ReleaseReconciler) publishReleaseEvent(ctx context.Context, release *paprikav1.Release, oldPhase paprikav1.ReleasePhase) {
	if r.EventBroker == nil {
		return
	}
	if release.Status.Phase == oldPhase {
		return
	}
	phase := release.Status.Phase
	if phase != paprikav1.ReleaseComplete && phase != paprikav1.ReleaseFailed && phase != paprikav1.ReleaseRolledBack {
		return
	}
	reason := ""
	message := ""
	if len(release.Status.Conditions) > 0 {
		c := release.Status.Conditions[len(release.Status.Conditions)-1]
		reason = c.Reason
		message = c.Message
	}
	evt, err := events.NewEvent(events.TypeRelease, events.EventPayload{
		ResourceType:  events.TypeRelease,
		Name:          release.Name,
		Namespace:     release.Namespace,
		Phase:         string(release.Status.Phase),
		PreviousPhase: string(oldPhase),
		Reason:        reason,
		Message:       message,
		Timestamp:     metav1.Now().UTC().Format(time.RFC3339),
	}, r.Clock)
	if err != nil {
		logf.FromContext(ctx).Error(err, "Failed to create release event", "release", release.Name)
		return
	}
	r.EventBroker.Publish(ctx, events.TopicDashboard, evt)
}

func (r *ReleaseReconciler) hasActiveConcurrentRelease(ctx context.Context, release *paprikav1.Release) (bool, error) {
	var releaseList paprikav1.ReleaseList
	if err := r.client.List(ctx, &releaseList, client.InNamespace(release.Namespace)); err != nil {
		return false, fmt.Errorf("listing releases: %w", err)
	}

	for i := range releaseList.Items {
		other := &releaseList.Items[i]
		if other.Name == release.Name {
			continue
		}
		if other.Spec.Target == release.Spec.Target &&
			(other.Status.Phase == paprikav1.ReleasePromoting ||
				other.Status.Phase == paprikav1.ReleaseVerifying ||
				other.Status.Phase == paprikav1.ReleaseAwaitingApproval) {
			return true, nil
		}
	}
	return false, nil
}

func (r *ReleaseReconciler) checkConcurrentRelease(ctx context.Context, release *paprikav1.Release) error {
	hasActive, err := r.hasActiveConcurrentRelease(ctx, release)
	if err != nil {
		return fmt.Errorf("check concurrent releases: %w", err)
	}
	if hasActive && release.Status.Phase == "" {
		oldPhase := release.Status.Phase
		release.Status.Phase = paprikav1.ReleasePending
		if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
			return fmt.Errorf("failed to set release pending: %w", err)
		}
	}
	return nil
}

func (r *ReleaseReconciler) hasInlineManifests(release *paprikav1.Release) bool {
	return release.Spec.ManifestSource != nil && release.Spec.ManifestSource.ConfigMapRef != ""
}

func (r *ReleaseReconciler) promote(ctx context.Context, release *paprikav1.Release) error {
	log := logf.FromContext(ctx)

	stage, err := r.fetchStage(ctx, release)
	if err != nil {
		return fmt.Errorf("fetch stage: %w", err)
	}

	// Refuse before rendering: a target that withholds Apply does not need its
	// manifests rendered, governed or snapshotted. applyManifestsForCluster
	// checks again at the write, which covers the paths that do not come through
	// here.
	policies, err := r.policiesForStage(ctx, stage, release.Namespace)
	if err != nil {
		return err
	}
	if !policies.allows(paprikav1.ManagementPolicyApply) {
		return policies.refusal(paprikav1.ManagementPolicyApply)
	}

	log.Info("Rendering release manifests", "stage", stage.Name)
	manifests, snapshotName, err := r.renderManifests(ctx, release, stage)
	if err != nil {
		return fmt.Errorf("render manifests: %w", err)
	}
	log.Info("Rendered release manifests", "stage", stage.Name, "bytes", len(manifests))

	// Governance gate: parse, normalize, validate, evaluate policies.
	manifestObjects, err := parseManifests(manifests)
	if err != nil {
		return fmt.Errorf("parse manifests: %w", err)
	}
	normalizeManifestNamespaces(manifestObjects, release.Namespace)
	app, err := r.runGovernanceGate(ctx, release, manifestObjects)
	if err != nil {
		return fmt.Errorf("run governance gate: %w", err)
	}
	if gateErr := r.runConftestGate(ctx, release, app, manifestObjects); gateErr != nil {
		return fmt.Errorf("run conftest gate: %w", gateErr)
	}

	project := app.Spec.Project
	if project == "" {
		project = defaultProjectName
	}

	if err := r.storeManifestSnapshot(ctx, release, stage, snapshotName, project, manifests); err != nil {
		return fmt.Errorf("store manifest snapshot: %w", err)
	}
	release.Status.RenderedManifestSnapshot = snapshotName

	// Fast path: no hook annotation substring → identical to pre-hook behavior.
	// Hook path: classify, partition, execute phases in order (PreSync → Sync → PostSync),
	// with SyncFail invoked on failure of any phase.
	if !bytes.Contains(manifests, []byte(paprikav1.HookAnnotation)) {
		if err := r.applyPromotedManifests(ctx, release, stage, manifests); err != nil {
			return fmt.Errorf("apply promoted manifests: %w", err)
		}
		log.Info("Applied rendered manifests to cluster", "stage", stage.Name, "bytes", len(manifests))
	} else {
		if err := r.executeHookPhases(ctx, release, stage, manifests, manifestObjects, log); err != nil {
			return fmt.Errorf("execute hook phases: %w", err)
		}
	}

	log.Info("Promotion rendered manifests", "stage", stage.Name, "bytes", len(manifests))
	return nil
}

// executeHookPhases runs the PreSync → Sync → PostSync phase sequence for a
// release whose manifests contain hook annotations. On any phase failure
// (other than errHookPhasePending) the SyncFail hooks are invoked best-effort
// before the wrapped error is returned. The Sync-phase docs are filtered out
// of the original manifest set (hooks excluded) before being applied.
func (r *ReleaseReconciler) executeHookPhases(
	ctx context.Context,
	release *paprikav1.Release,
	stage *paprikav1.Stage,
	manifests []byte,
	manifestObjects []*unstructured.Unstructured,
	log logr.Logger,
) error {
	paired, err := hooks.PairWithBytes(manifestObjects, manifests)
	if err != nil {
		return fmt.Errorf("pair hook manifests: %w", err)
	}
	bucket, err := hooks.ClassifyPaired(paired)
	if err != nil {
		return fmt.Errorf("classify hook manifests: %w", err)
	}

	dynClient, err := r.dynClientForStage(ctx, stage, release.Namespace)
	if err != nil {
		return fmt.Errorf("resolve dynamic client for hooks: %w", err)
	}

	if err := r.executeHooks(ctx, release, dynClient, bucket.PreSync, hooks.PhasePreSync); err != nil {
		if errors.Is(err, errHookPhasePending) {
			return err
		}
		r.runSyncFailHooks(ctx, release, dynClient, bucket)
		return fmt.Errorf("pre-sync hooks: %w", err)
	}

	syncDocs := bucket.SyncDocs()
	if err := r.applyPromotedManifests(ctx, release, stage, syncDocs); err != nil {
		if errors.Is(err, errHookPhasePending) || errors.Is(err, errSyncWavePending) {
			return err
		}
		r.runSyncFailHooks(ctx, release, dynClient, bucket)
		return fmt.Errorf("apply promoted manifests: %w", err)
	}
	log.Info("Applied sync-phase manifests", "stage", stage.Name, "bytes", len(syncDocs))

	if err := r.executeHooks(ctx, release, dynClient, bucket.PostSync, hooks.PhasePostSync); err != nil {
		if errors.Is(err, errHookPhasePending) {
			return err
		}
		r.runSyncFailHooks(ctx, release, dynClient, bucket)
		return fmt.Errorf("post-sync hooks: %w", err)
	}
	return nil
}

// runSyncFailHooks invokes SyncFail-phase hooks best-effort. Errors are logged
// but never propagated: SyncFail is itself the error-handling phase, so a
// failure here must not mask the original cause.
func (r *ReleaseReconciler) runSyncFailHooks(
	ctx context.Context,
	release *paprikav1.Release,
	dynClient dynamic.Interface,
	bucket *hooks.Bucket,
) {
	if len(bucket.SyncFail) == 0 {
		return
	}
	log := logf.FromContext(ctx)
	if err := r.executeHooks(ctx, release, dynClient, bucket.SyncFail, hooks.PhaseSyncFail); err != nil && !errors.Is(err, errHookPhasePending) {
		log.Error(err, "SyncFail hooks failed", "release", release.Name)
	}
}

func (r *ReleaseReconciler) renderManifests(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage) (manifests []byte, snapshotName string, err error) {
	if r.hasInlineManifests(release) {
		manifests, err = r.loadManifestsFromConfigMap(ctx, release)
		if err != nil {
			return nil, "", fmt.Errorf("load inline manifests: %w", err)
		}
		return manifests, release.Spec.ManifestSource.ConfigMapRef, nil
	}

	templates, err := r.fetchStageTemplates(ctx, release, stage)
	if err != nil {
		return nil, "", err
	}
	params := r.buildPromoteParams(release)
	manifests, err = r.TemplateRenderer.RenderAll(ctx, templates, params)
	if err != nil {
		return nil, "", fmt.Errorf("template rendering failed: %w", err)
	}
	return manifests, release.Name + "-manifest-snapshot", nil
}

func parseManifests(bundle []byte) ([]*unstructured.Unstructured, error) {
	docs := engine.SplitYAMLDocuments(bundle)
	var out []*unstructured.Unstructured
	for _, doc := range docs {
		obj := &unstructured.Unstructured{}
		if err := k8syaml.Unmarshal(doc, &obj.Object); err != nil {
			return nil, fmt.Errorf("unmarshal manifest: %w", err)
		}
		if obj.Object != nil {
			out = append(out, obj)
		}
	}
	return out, nil
}

func normalizeManifestNamespaces(objects []*unstructured.Unstructured, ns string) {
	for _, obj := range objects {
		if obj.GetNamespace() == "" {
			obj.SetNamespace(ns)
		}
	}
}

// errNoApplicationOwner marks a standalone Release — created directly rather
// than by an Application — so callers can degrade gracefully instead of
// failing the release.
var errNoApplicationOwner = errors.New("no Application owner reference")

func isPipelinesAPIVersion(v string) bool {
	switch v {
	case "pipelines.paprika.io/v1alpha1", "pipelines.paprika.io/v1beta1", "pipelines.paprika.io/v1":
		return true
	default:
		return false
	}
}

func (r *ReleaseReconciler) resolveOwningApplication(ctx context.Context, release *paprikav1.Release) (*paprikav1.Application, error) {
	for _, ref := range release.OwnerReferences {
		if isPipelinesAPIVersion(ref.APIVersion) && ref.Kind == "Application" {
			var app paprikav1.Application
			if err := r.client.Get(ctx, types.NamespacedName{Namespace: release.Namespace, Name: ref.Name}, &app); err != nil {
				return nil, fmt.Errorf("get application %s/%s: %w", release.Namespace, ref.Name, err)
			}
			return &app, nil
		}
	}
	return nil, fmt.Errorf("release %s/%s: %w", release.Namespace, release.Name, errNoApplicationOwner)
}

func (r *ReleaseReconciler) resolveStageServer(ctx context.Context, release *paprikav1.Release) (string, error) {
	var stage paprikav1.Stage
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: release.Namespace, Name: release.Spec.Target}, &stage); err != nil {
		if apierrors.IsNotFound(err) {
			return "", nil
		}
		return "", fmt.Errorf("get stage %s/%s: %w", release.Namespace, release.Spec.Target, err)
	}
	resolved, err := r.resolveClusterRef(ctx, &stage.Spec.Cluster, release.Namespace)
	if err != nil {
		return "", fmt.Errorf("resolve cluster ref: %w", err)
	}
	return resolved.Server, nil
}

func (r *ReleaseReconciler) setReleaseGovernanceCondition(release *paprikav1.Release, status bool, reason, message string) {
	conditionStatus := metav1.ConditionTrue
	if !status {
		conditionStatus = metav1.ConditionFalse
	}
	meta.SetStatusCondition(&release.Status.Conditions, metav1.Condition{
		Type:               governanceCheckedCondition,
		Status:             conditionStatus,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
}

//nolint:cyclop,nestif // governance gate has sequential validation branches.
func (r *ReleaseReconciler) runGovernanceGate(ctx context.Context, release *paprikav1.Release, manifestObjects []*unstructured.Unstructured) (*paprikav1.Application, error) {
	log := logf.FromContext(ctx)

	app, err := r.resolveOwningApplication(ctx, release)
	if err != nil {
		log.Info("Release has no Application owner reference; using default project for governance",
			"release", release.Name, "namespace", release.Namespace, "error", err)
		projectName := release.Labels["app.paprika.io/project"]
		if projectName == "" {
			projectName = defaultProjectName
		}
		app = &paprikav1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: release.Name, Namespace: release.Namespace},
			Spec:       paprikav1.ApplicationSpec{Project: projectName},
		}
	}
	if r.ProjectValidator == nil || r.PolicyEvaluator == nil {
		return app, nil
	}

	projectName := app.Spec.Project
	if projectName == "" {
		projectName = defaultProjectName
	}

	project, err := r.ProjectValidator.ResolveProject(ctx, app.Namespace, projectName)
	if err != nil {
		return nil, fmt.Errorf("resolve appproject: %w", err)
	}

	stageServer, err := r.resolveStageServer(ctx, release)
	if err != nil {
		return nil, fmt.Errorf("resolve stage server: %w", err)
	}

	if violations, err := r.ProjectValidator.ValidateBundle(ctx, project, app.Spec.Source, app.Spec.Stages, app.Namespace, stageServer, manifestObjects); err != nil {
		return nil, fmt.Errorf("validate bundle: %w", err)
	} else if blocking := violations.Blocking(); len(blocking) > 0 {
		r.setReleaseGovernanceCondition(release, false, projectViolationReason, blocking[0].Message)
		if r.EventRecorder != nil {
			r.EventRecorder.Eventf(release, corev1.EventTypeWarning, projectViolationReason, "%s", blocking[0].Message)
		}
		if patchErr := r.patchReleaseStatus(ctx, release, release.Status.Phase); patchErr != nil {
			log.Error(patchErr, "Failed to patch release status after project violation", "release", release.Name, "namespace", release.Namespace)
		}
		return nil, fmt.Errorf("project boundary violation: %s", blocking[0].Message)
	}

	if violations, err := r.PolicyEvaluator.Evaluate(ctx, projectName, manifestObjects, policy.EvaluateOptions{Namespace: release.Namespace, ApplicationName: app.Name}); err != nil {
		return nil, fmt.Errorf("evaluate policies: %w", err)
	} else if blocking := violations.Blocking(); len(blocking) > 0 {
		r.setReleaseGovernanceCondition(release, false, policyViolationReason, blocking[0].Message)
		if r.EventRecorder != nil {
			r.EventRecorder.Eventf(release, corev1.EventTypeWarning, policyViolationReason, "%s", blocking[0].Message)
		}
		if patchErr := r.patchReleaseStatus(ctx, release, release.Status.Phase); patchErr != nil {
			log.Error(patchErr, "Failed to patch release status after policy violation", "release", release.Name, "namespace", release.Namespace)
		}
		return nil, fmt.Errorf("policy violation: %s", blocking[0].Message)
	} else if warnings := violations.Warnings(); len(warnings) > 0 {
		r.setReleaseGovernanceCondition(release, true, passedReason, "Governance checks passed with warnings: "+warnings[0].Message)
		if r.EventRecorder != nil {
			r.EventRecorder.Eventf(release, corev1.EventTypeWarning, "PolicyWarning", "%s", warnings[0].Message)
		}
	} else {
		r.setReleaseGovernanceCondition(release, true, passedReason, "Governance checks passed")
	}
	return app, nil
}

func (r *ReleaseReconciler) applyManifestsWithCredentialNamespace(ctx context.Context, manifests []byte, namespace, credentialNamespace, kubeconfigSecret, appName, releaseName string, opts *paprikav1.SyncOptions, sel *syncResourcesPayload, policies policySet) error {
	log := logf.FromContext(ctx)

	dynClient, err := r.resolveDynamicClient(ctx, kubeconfigSecret, credentialNamespace)
	if err != nil {
		return fmt.Errorf("failed to create dynamic client: %w", err)
	}

	docs := engine.SplitYAMLDocuments(manifests)
	selective := sel != nil && len(sel.Resources) > 0
	applied, err := r.applyAllDocuments(ctx, log, dynClient, docs, namespace, appName, releaseName, opts, sel)
	if err != nil {
		return fmt.Errorf("apply all documents: %w", err)
	}
	log.Info("Successfully applied manifests", "count", applied, "selective", selective)

	if selective {
		// A filtered apply can never full-prune — unselected resources aren't
		// in this pass's desired set and would all be deleted. Selective
		// prune instead removes the selected resources that are absent from
		// the desired manifests (surgical removal).
		if sel.Prune {
			if err := r.pruneSelectedResources(ctx, log, dynClient, sel.Resources, docs, namespace, appName); err != nil {
				return fmt.Errorf("selective prune: %w", err)
			}
		}
		r.clearSyncResourcesAnnotation(ctx, namespace, releaseName)
		return nil
	}

	if opts != nil && opts.Prune {
		r.pruneAfterApply(ctx, log, dynClient, docs, namespace, appName, opts, policies)
	}
	return nil
}

// pruneAfterApply collects resources the desired set no longer names.
//
// Prune is its own policy because adopting an existing cluster usually wants
// Apply without it: the manifests converge, and a resource an operator has not
// migrated into source yet is not deleted for them. A prune failure never fails
// the release — the apply already happened, and garbage collection is not the
// release's contract.
func (r *ReleaseReconciler) pruneAfterApply(
	ctx context.Context,
	log logr.Logger,
	dynClient dynamic.Interface,
	docs [][]byte,
	namespace, appName string,
	opts *paprikav1.SyncOptions,
	policies policySet,
) {
	if !policies.allows(paprikav1.ManagementPolicyPrune) {
		log.Info("Prune is withheld by the effective management policies; stale resources were left in place",
			"namespace", namespace, "app", appName)
		return
	}
	pruned, err := r.pruneStaleResources(ctx, log, dynClient, docs, namespace, appName, opts)
	if err != nil {
		log.Error(err, "Failed to prune stale resources after apply")
	}
	if pruned > 0 {
		log.Info("Pruned stale resources after apply", "count", pruned)
	}
}

func (r *ReleaseReconciler) fetchStage(ctx context.Context, release *paprikav1.Release) (*paprikav1.Stage, error) {
	var stage paprikav1.Stage
	if err := r.client.Get(ctx, types.NamespacedName{Name: release.Spec.Target, Namespace: release.Namespace}, &stage); err != nil {
		return nil, fmt.Errorf("failed to fetch stage %q: %w", release.Spec.Target, err)
	}
	return &stage, nil
}

func (r *ReleaseReconciler) loadManifestsFromConfigMap(ctx context.Context, release *paprikav1.Release) ([]byte, error) {
	var cm corev1.ConfigMap
	if err := r.client.Get(ctx, types.NamespacedName{
		Name:      release.Spec.ManifestSource.ConfigMapRef,
		Namespace: release.Namespace,
	}, &cm); err != nil {
		return nil, fmt.Errorf("fetch manifest snapshot %q: %w", release.Spec.ManifestSource.ConfigMapRef, err)
	}
	data, ok := cm.Data["manifests.yaml"]
	if !ok {
		return nil, fmt.Errorf("manifest snapshot %q missing manifests.yaml key", cm.Name)
	}
	if artifact := release.Spec.ManifestSource.Artifact; artifact != nil {
		if err := validateInlineArtifactReleaseSnapshot(&cm, release, ""); err != nil {
			return nil, fmt.Errorf("validate inline artifact release: %w", err)
		}
	}
	return []byte(data), nil
}

func (r *ReleaseReconciler) buildPromoteParams(release *paprikav1.Release) map[string]string {
	params := map[string]string{
		"release-name": release.Name,
	}
	if release.Spec.From != "" {
		params["from"] = release.Spec.From
	}
	for k, v := range release.Spec.Parameters {
		params[k] = v
	}
	return params
}

func (r *ReleaseReconciler) applyPromotedManifests(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, manifests []byte) error {
	resolvedCluster, err := r.resolveClusterRef(ctx, &stage.Spec.Cluster, release.Namespace)
	if err != nil {
		return fmt.Errorf("failed to resolve cluster ref: %w", err)
	}
	sel, err := parseSyncResourcesPayload(release.GetAnnotations()[syncResourcesAnnotation])
	if err != nil {
		return fmt.Errorf("invalid %s annotation: %w", syncResourcesAnnotation, err)
	}
	policies, err := r.policiesForStage(ctx, stage, release.Namespace)
	if err != nil {
		return err
	}
	appName := release.Labels["app.paprika.io/name"]
	return r.applyManifestsForCluster(ctx, release.Namespace, &resolvedCluster, appName, release.Name, manifests, release.Spec.SyncOptions, sel, policies)
}

// parseSyncResourcesPayload decodes the selective-sync annotation; absent or
// empty means a full sync (nil payload).
func parseSyncResourcesPayload(raw string) (*syncResourcesPayload, error) {
	if raw == "" {
		return nil, nil
	}
	var p syncResourcesPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	return &p, nil
}

func (r *ReleaseReconciler) applyManifestsForCluster(ctx context.Context, namespace string, cluster *paprikav1.ClusterRef, appName, releaseName string, manifests []byte, opts *paprikav1.SyncOptions, sel *syncResourcesPayload, policies policySet) error {
	start := time.Now()
	selective := sel != nil && len(sel.Resources) > 0
	var err error

	// The Apply gate sits here, at the one place every manifest write passes
	// through, rather than at each caller. A target whose effective policies
	// withhold Apply is a target nothing writes to, which is what makes Observe
	// mode more than a label.
	if !policies.allows(paprikav1.ManagementPolicyApply) {
		return policies.refusal(paprikav1.ManagementPolicyApply)
	}

	if cluster.Mode == paprikav1.ClusterModeAgent || cluster.AgentAddress != "" {
		err = r.applyToAgentTarget(ctx, cluster, namespace, appName, manifests, sel)
	} else {
		err = r.applyManifestsWithCredentialNamespace(ctx, manifests, namespace,
			clusterCredentialNamespace(cluster, namespace), cluster.KubeconfigSecret,
			appName, releaseName, opts, sel, policies)
	}
	if selective {
		metrics.SelectiveSyncTotal.Add(ctx, 1, metric.WithAttributes(
			attribute.String("app", appName),
			attribute.String("result", map[bool]string{true: "ok", false: "error"}[err == nil]),
		))
	}
	if err == nil && selective {
		r.clearSyncResourcesAnnotation(ctx, namespace, releaseName)
	}

	metrics.SyncDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("app", appName),
	))
	if err != nil {
		metrics.SyncErrors.Add(ctx, 1, metric.WithAttributes(attribute.String("app", appName)))
	}

	return err
}

// applyToAgentTarget sends the bundle to an agent-mode cluster, preferring a
// live satellite link over the inbound agent endpoint.
func (r *ReleaseReconciler) applyToAgentTarget(
	ctx context.Context,
	cluster *paprikav1.ClusterRef,
	namespace, appName string,
	manifests []byte,
	sel *syncResourcesPayload,
) error {
	filtered, err := selectiveAgentManifests(manifests, sel, namespace)
	if err != nil {
		return err
	}
	dispatched, linkErr := r.applyViaSatelliteLink(ctx, cluster, namespace, appName, filtered)
	if dispatched {
		return linkErr
	}
	return r.applyViaAgent(ctx, cluster, namespace, appName, filtered)
}

// selectiveAgentManifests trims the manifest set to the selected documents
// for agent dispatch. Selective prune is refused — the agent apply path has
// no live-state reads, so there is nothing to diff the deletion against.
func selectiveAgentManifests(manifests []byte, sel *syncResourcesPayload, namespace string) ([]byte, error) {
	if sel == nil || len(sel.Resources) == 0 {
		return manifests, nil
	}
	if sel.Prune {
		return nil, errors.New("selective prune is not supported on agent-mode clusters")
	}
	filtered, err := filterDocsBySelectors(engine.SplitYAMLDocuments(manifests), sel.Resources, namespace)
	if err != nil {
		return nil, fmt.Errorf("selective sync filter: %w", err)
	}
	return bytes.Join(filtered, []byte("\n---\n")), nil
}

func (r *ReleaseReconciler) applyViaAgent(ctx context.Context, cluster *paprikav1.ClusterRef, namespace, appName string, manifests []byte) error {
	baseURL := cluster.AgentAddress
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://%s.%s.svc.cluster.local:8083", cluster.Name, cluster.Namespace)
	}
	builder := r.AgentClientBuilder
	if builder == nil {
		builder = func(baseURL string) AgentApplier {
			return agentclient.NewControllerClient(baseURL, nil)
		}
	}
	cli := builder(baseURL)
	resp, err := cli.Apply(ctx, &agentserver.ApplyRequest{
		Namespace: namespace,
		AppName:   appName,
		Manifests: manifests,
	})
	if err != nil {
		return fmt.Errorf("agent apply to %s failed: %w", baseURL, err)
	}
	if len(resp.Errors) > 0 {
		return fmt.Errorf("agent apply to %s returned errors: %v", baseURL, resp.Errors)
	}
	return nil
}

func (r *ReleaseReconciler) resolveDynamicClient(ctx context.Context, kubeconfigSecret, namespace string) (dynamic.Interface, error) {
	if kubeconfigSecret != "" {
		if r.ClusterMgr == nil {
			return nil, errors.New("remote cluster connection manager is not configured")
		}
		dynClient, err := r.ClusterMgr.GetClient(ctx, kubeconfigSecret, namespace)
		if err != nil {
			return nil, fmt.Errorf("getting cluster client: %w", err)
		}
		return dynClient, nil
	}
	if r.RestConfig == nil {
		return nil, errors.New("local cluster connection configuration is not available")
	}
	dynClient, err := dynamic.NewForConfig(r.RestConfig)
	if err != nil {
		return nil, fmt.Errorf("creating dynamic client: %w", err)
	}
	return dynClient, nil
}

// resolveClusterRef resolves a stage's cluster reference and asserts that the
// target can accept an apply.
func (r *ReleaseReconciler) resolveClusterRef(ctx context.Context, ref *paprikav1.ClusterRef, defaultNs string) (paprikav1.ClusterRef, error) {
	out, cluster, err := r.lookupClusterRef(ctx, ref, defaultNs)
	if err != nil {
		return out, err
	}
	// A satellite-only cluster has no inbound endpoint, but a live link can
	// carry an apply down it. Whether one is attached decides if this target is
	// deployable, so resolution has to ask the dispatcher rather than the spec.
	hasLiveLink := cluster != nil && r.SatelliteTasks != nil && r.SatelliteTasks.Connected(
		types.NamespacedName{Namespace: cluster.Namespace, Name: cluster.Name})
	return validatedClusterRef(&out, cluster, hasLiveLink)
}

// resolveClusterRefForRead resolves the same reference without asserting an
// apply transport.
//
// Reads and applies have different capabilities: a diff needs a live read
// transport, which a satellite does not expose, and whether an apply is
// currently possible says nothing about that. Asking the apply question first
// makes a missing link look like a diff failure.
func (r *ReleaseReconciler) resolveClusterRefForRead(ctx context.Context, ref *paprikav1.ClusterRef, defaultNs string) (paprikav1.ClusterRef, error) {
	out, _, err := r.lookupClusterRef(ctx, ref, defaultNs)
	return out, err
}

// lookupClusterRef fills a stage's cluster reference from the registration
// without judging any transport.
func (r *ReleaseReconciler) lookupClusterRef(ctx context.Context, ref *paprikav1.ClusterRef, defaultNs string) (paprikav1.ClusterRef, *clustersv1alpha1.Cluster, error) {
	if ref.Name == "" {
		out := *ref
		return out, nil, nil
	}
	ns := ref.Namespace
	if ns == "" {
		ns = defaultNs
	}

	var cluster clustersv1alpha1.Cluster
	if err := r.client.Get(ctx, types.NamespacedName{Name: ref.Name, Namespace: ns}, &cluster); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return *ref, nil, fmt.Errorf("getting cluster %s/%s: %w", ns, ref.Name, err)
		}
		if ref.KubeconfigSecret == "" && ref.AgentAddress == "" && ref.Mode != paprikav1.ClusterModeInCluster {
			return *ref, nil, fmt.Errorf("cluster %s/%s is not registered and has no explicit deployment transport", ns, ref.Name)
		}
		return *ref, nil, nil
	}

	out := *ref
	if cluster.Spec.Disabled || cluster.Status.Phase == clustersv1alpha1.ClusterPhaseDisabled {
		return out, nil, fmt.Errorf("cluster %s/%s is disabled", ns, ref.Name)
	}
	if ref.Mode != "" && ref.Mode != cluster.Spec.Mode {
		return out, nil, fmt.Errorf("cluster ref mode %q does not match registered cluster %s/%s mode %q", ref.Mode, ns, ref.Name, cluster.Spec.Mode)
	}
	out.Mode = cluster.Spec.Mode
	out.Namespace = ns
	if cluster.Spec.KubeconfigSecretRef != nil {
		if key := cluster.Spec.KubeconfigSecretRef.Key; key != "" && key != "kubeconfig" {
			return out, nil, fmt.Errorf("cluster %s/%s deployment transport requires kubeconfigSecretRef.key to be kubeconfig", ns, ref.Name)
		}
		out.KubeconfigSecret = cluster.Spec.KubeconfigSecretRef.Name
		if cluster.Spec.KubeconfigSecretRef.Namespace != "" {
			out.Namespace = cluster.Spec.KubeconfigSecretRef.Namespace
		}
	}
	if cluster.Spec.Server != "" {
		out.Server = cluster.Spec.Server
	}
	if cluster.Spec.ServiceAccount != "" {
		out.ServiceAccount = cluster.Spec.ServiceAccount
	}
	return out, &cluster, nil
}

func validatedClusterRef(ref *paprikav1.ClusterRef, registered *clustersv1alpha1.Cluster, hasLiveLink bool) (paprikav1.ClusterRef, error) {
	err := validateClusterApplyTransport(ref, registered, hasLiveLink)
	return *ref, err
}

func clusterCredentialNamespace(cluster *paprikav1.ClusterRef, defaultNamespace string) string {
	if cluster.Namespace != "" {
		return cluster.Namespace
	}
	return defaultNamespace
}

func validateClusterApplyTransport(ref *paprikav1.ClusterRef, registered *clustersv1alpha1.Cluster, hasLiveLink bool) error {
	if ref.KubeconfigSecret != "" && ref.AgentAddress != "" {
		return errors.New("cluster cannot combine kubeconfigSecret and agentAddress deployment transports")
	}
	if ref.Mode == "" {
		if registered != nil {
			return errors.New("registered cluster has no deployment mode")
		}
		switch {
		case ref.AgentAddress != "":
			ref.Mode = paprikav1.ClusterModeAgent
		case ref.KubeconfigSecret != "":
			ref.Mode = paprikav1.ClusterModeDirect
		case ref.Server != "":
			return errors.New("remote cluster server requires a kubeconfigSecret deployment transport")
		default:
			return nil
		}
	}
	switch ref.Mode {
	case paprikav1.ClusterModeInCluster:
		if ref.KubeconfigSecret != "" || ref.AgentAddress != "" {
			return errors.New("in-cluster mode cannot use a remote deployment transport")
		}
	case paprikav1.ClusterModeDirect:
		return validateDirectClusterTransport(ref, registered)
	case paprikav1.ClusterModeAgent:
		return validateAgentClusterTransport(ref, registered, hasLiveLink)
	default:
		return fmt.Errorf("cluster deployment mode %q is unsupported", ref.Mode)
	}
	return nil
}

func validateDirectClusterTransport(ref *paprikav1.ClusterRef, registered *clustersv1alpha1.Cluster) error {
	if ref.AgentAddress != "" {
		return errors.New("direct cluster mode cannot use agentAddress")
	}
	if ref.KubeconfigSecret == "" || (registered != nil && (registered.Spec.KubeconfigSecretRef == nil || registered.Spec.KubeconfigSecretRef.Name == "")) {
		return errors.New("direct cluster deployment requires a kubeconfigSecretRef")
	}
	return nil
}

func validateAgentClusterTransport(ref *paprikav1.ClusterRef, registered *clustersv1alpha1.Cluster, hasLiveLink bool) error {
	if ref.KubeconfigSecret != "" {
		return errors.New("agent cluster mode cannot use kubeconfigSecret")
	}
	if ref.AgentAddress != "" {
		return nil
	}
	switch {
	case registered != nil && registered.Spec.Satellite == nil:
		// A classic agent registration with no satellite block is reached through
		// the agent Service the chart deploys beside it, as it always was.
		return nil
	case registered != nil && hasLiveLink:
		// A satellite-only cluster has no inbound endpoint, but its outbound link
		// can carry the apply. Dispatch is what makes the target deployable, so the
		// check is against a live link rather than the spec.
		return nil
	default:
		return errors.New("satellite observation transport cannot apply manifests without a live link; connect the satellite, or configure an explicit agentAddress or a direct cluster kubeconfigSecretRef")
	}
}

func (r *ReleaseReconciler) applyAllDocuments(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, docs [][]byte, namespace, appName, releaseName string, opts *paprikav1.SyncOptions, sel *syncResourcesPayload) (int, error) {
	objs := make([]map[string]interface{}, 0, len(docs))
	for _, doc := range docs {
		if obj, ok := r.parseManifest(doc); ok {
			objs = append(objs, obj)
		}
	}
	if sel != nil && len(sel.Resources) > 0 {
		filtered := objs[:0]
		for _, obj := range objs {
			if matchesAnySelector(obj, sel.Resources, namespace) {
				filtered = append(filtered, obj)
			}
		}
		log.Info("Selective sync: filtered documents", "total", len(objs), "selected", len(filtered), "reason", sel.Reason)
		objs = filtered
	}

	// Pre-flight: dry-run every document through the apiserver's admission
	// chain before mutating anything, so a bad manifest fails the release
	// atomically instead of leaving a half-applied set.
	if opts != nil && opts.ServerSideValidate {
		if err := r.dryRunValidateDocuments(ctx, log, dynClient, objs, namespace, appName, releaseName); err != nil {
			return 0, err
		}
	}

	// Fast path: no wave annotations → identical to pre-wave behavior.
	if !hasSyncWaveAnnotation(objs) {
		applied := 0
		for _, obj := range objs {
			ok, err := r.applyDocument(ctx, log, dynClient, obj, namespace, appName, releaseName, opts)
			if err != nil {
				return applied, fmt.Errorf("apply document: %w", err)
			}
			if ok {
				applied++
			}
		}
		return applied, nil
	}

	return r.applyBySyncWaves(ctx, log, dynClient, objs, namespace, appName, releaseName, opts)
}

// filterDocsBySelectors keeps only the raw documents whose parsed object
// matches a selector — used to trim the manifest set before dispatching to an
// agent-mode cluster. Unparseable documents can't match and are dropped.
func filterDocsBySelectors(docs [][]byte, sels []syncResourceSelector, defaultNS string) ([][]byte, error) {
	out := make([][]byte, 0, len(docs))
	for _, doc := range docs {
		var obj map[string]interface{}
		if err := k8syaml.Unmarshal(doc, &obj); err != nil {
			return nil, fmt.Errorf("parse manifest for selective filter: %w", err)
		}
		if obj == nil {
			continue
		}
		if matchesAnySelector(obj, sels, defaultNS) {
			out = append(out, doc)
		}
	}
	return out, nil
}

// matchesAnySelector reports whether a parsed manifest object is named by any
// selector. Selector group/version fields are optional — when set they must
// match the object's apiVersion; kind and name always match; namespace falls
// back to the release namespace like apply does.
func matchesAnySelector(obj map[string]interface{}, sels []syncResourceSelector, defaultNS string) bool {
	u := &unstructured.Unstructured{Object: obj}
	objGroup, objVersion := parseAPIVersion(u.GetAPIVersion())
	objNS := u.GetNamespace()
	if objNS == "" {
		objNS = defaultNS
	}
	for _, s := range sels {
		if s.Kind != "" && s.Kind != u.GetKind() {
			continue
		}
		if s.Name != "" && s.Name != u.GetName() {
			continue
		}
		if s.Group != "" && s.Group != objGroup {
			continue
		}
		if s.Version != "" && s.Version != objVersion {
			continue
		}
		if s.Namespace != "" && s.Namespace != objNS {
			continue
		}
		return true
	}
	return false
}

// clearSyncResourcesAnnotation removes the selector payload once a filtered
// apply has succeeded — pending/error paths keep it so the next reconcile
// still applies the same subset.
func (r *ReleaseReconciler) clearSyncResourcesAnnotation(ctx context.Context, namespace, releaseName string) {
	patch := client.RawPatch(types.MergePatchType, []byte(fmt.Sprintf(
		`{"metadata":{"annotations":{%q:null}}}`, syncResourcesAnnotation)))
	rel := &paprikav1.Release{ObjectMeta: metav1.ObjectMeta{Name: releaseName, Namespace: namespace}}
	if err := r.client.Patch(ctx, rel, patch); err != nil {
		logf.FromContext(ctx).Error(err, "selective sync: failed to clear annotation", "release", releaseName)
	}
}

// pruneSelectedResources deletes managed resources named by the selectors
// that are absent from the desired manifest set — selective-sync prune.
func (r *ReleaseReconciler) pruneSelectedResources(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, sels []syncResourceSelector, docs [][]byte, namespace, appName string) error {
	desired := map[string]bool{}
	for _, doc := range docs {
		obj, ok := r.parseManifest(doc)
		if !ok {
			continue
		}
		u := &unstructured.Unstructured{Object: obj}
		ns := u.GetNamespace()
		if ns == "" {
			ns = namespace
		}
		desired[u.GetAPIVersion()+"/"+u.GetKind()+"/"+ns+"/"+u.GetName()] = true
	}
	for _, sel := range sels {
		u := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": sel.Group + "/" + sel.Version,
			"kind":       sel.Kind,
			"metadata":   map[string]interface{}{"name": sel.Name, "namespace": sel.Namespace},
		}}
		if sel.Group == "" {
			u.SetAPIVersion(sel.Version)
		}
		ns := sel.Namespace
		if ns == "" {
			ns = namespace
		}
		if desired[u.GetAPIVersion()+"/"+u.GetKind()+"/"+ns+"/"+u.GetName()] {
			continue // selected and still desired — applied, not pruned
		}
		if err := r.deleteSelectedResource(ctx, log, dynClient, u, ns, appName); err != nil {
			return err
		}
	}
	return nil
}

// deleteSelectedResource removes one managed resource by selector identity,
// refusing when the live object lacks the app's management labels.
func (r *ReleaseReconciler) deleteSelectedResource(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, u *unstructured.Unstructured, namespace, appName string) error {
	live, err := r.getLiveObject(ctx, dynClient, u, namespace)
	if err != nil {
		return err
	}
	if live == nil {
		return nil
	}
	lbl := live.GetLabels()
	if lbl[engine.ManagedByLabelKey] != engine.ManagedByLabelValue || lbl[engine.ApplicationNameLabelKey] != appName {
		return fmt.Errorf("refusing to prune %s/%s: not managed by app %s", u.GetKind(), u.GetName(), appName)
	}
	group, version := parseAPIVersion(u.GetAPIVersion())
	gvr, err := r.gvrFromKind(u.GetKind(), group, version)
	if err != nil {
		return err
	}
	if err := dynClient.Resource(gvr).Namespace(namespace).Delete(ctx, u.GetName(), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("prune %s/%s: %w", u.GetKind(), u.GetName(), err)
	}
	log.Info("Selective pruned resource", "kind", u.GetKind(), "name", u.GetName(), "namespace", namespace)
	metrics.PruneTotal.WithLabelValues(appName, namespace, u.GetKind()).Inc()
	return nil
}

// dryRunValidateDocuments server-side-apply dry-runs every parsed document so
// admission webhooks, schema validation, and quota-style rejections surface
// before the first real mutation. All violations are collected — the release
// error names every offending resource rather than only the first.
//
// Known limitation (shared with Argo CD): a CRD and its CRs in the same
// release can't validate together — the CRD must exist for the CR's dry-run
// to type-check.
func (r *ReleaseReconciler) dryRunValidateDocuments(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, objs []map[string]interface{}, namespace, appName, releaseName string) error {
	var violations []string
	for _, obj := range objs {
		if err := r.dryRunApplyDocument(ctx, dynClient, obj, namespace, appName, releaseName); err != nil {
			violations = append(violations, err.Error())
		}
	}
	result := "pass"
	if len(violations) > 0 {
		result = "fail"
		const maxReport = 5
		shown := violations
		if len(violations) > maxReport {
			shown = violations[:maxReport]
		}
		metrics.DryRunValidationTotal.Add(ctx, 1, metric.WithAttributes(
			attribute.String("app", appName), attribute.String("result", result),
		))
		return fmt.Errorf("server-side validation failed for %d resource(s): %s",
			len(violations), strings.Join(shown, "; "))
	}
	metrics.DryRunValidationTotal.Add(ctx, 1, metric.WithAttributes(
		attribute.String("app", appName), attribute.String("result", result),
	))
	log.Info("Server-side validation passed", "documents", len(objs))
	return nil
}

// dryRunApplyDocument prepares the object exactly like applyDocument (labels,
// target namespace, GVR) then issues a DryRun:All apply — the same admission
// path the real apply takes, without persisting.
func (r *ReleaseReconciler) dryRunApplyDocument(ctx context.Context, dynClient dynamic.Interface, obj map[string]interface{}, namespace, appName, releaseName string) error {
	kind, ok := obj["kind"].(string)
	if !ok || kind == "" {
		return errors.New("manifest has missing or invalid kind")
	}
	metadata, ok := obj["metadata"].(map[string]interface{})
	if !ok || metadata == nil {
		return errors.New("manifest metadata is not an object")
	}
	name, ok := metadata["name"].(string)
	if !ok || name == "" {
		return errors.New("manifest metadata.name is not a string")
	}

	setPaprikaLabels(metadata, appName, releaseName)
	targetNamespace := ""
	if isClusterScopedKind(kind) {
		delete(metadata, "namespace")
		obj["metadata"] = metadata
	} else {
		targetNamespace = setTargetNamespace(obj, metadata, namespace)
	}
	group, version := parseAPIVersion(fmt.Sprintf("%v", obj["apiVersion"]))
	gvr, err := r.gvrFromKind(kind, group, version)
	if err != nil {
		return fmt.Errorf("%s %s/%s: unknown resource type: %w", kind, targetNamespace, name, err)
	}

	var ri dynamic.ResourceInterface = dynClient.Resource(gvr)
	if targetNamespace != "" {
		ri = dynClient.Resource(gvr).Namespace(targetNamespace)
	}
	u := &unstructured.Unstructured{Object: obj}
	if _, err := ri.Apply(ctx, name, u, metav1.ApplyOptions{
		FieldManager: "paprika", DryRun: []string{metav1.DryRunAll},
	}); err != nil {
		return fmt.Errorf("%s %s/%s: %w", kind, targetNamespace, name, err)
	}
	return nil
}

// applyBySyncWaves applies parsed objects in ascending sync-wave order
// (paprika.io/sync-wave, default 0). Between waves, the reconciler waits for
// the just-applied resources to report Healthy via AssessObject; a wave still
// converging returns errSyncWavePending so the release requeues and the apply
// resumes idempotently. The gate is bounded by the release's hook timeout —
// measured from a wave-gate stamp annotation — so a permanently unhealthy
// wave fails the release instead of parking it forever.
func (r *ReleaseReconciler) applyBySyncWaves(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, objs []map[string]interface{}, namespace, appName, releaseName string, opts *paprikav1.SyncOptions) (int, error) {
	waves, err := groupBySyncWave(objs)
	if err != nil {
		return 0, err
	}

	applied := 0
	for i, waveObjs := range waves {
		for _, obj := range waveObjs {
			ok, err := r.applyDocument(ctx, log, dynClient, obj, namespace, appName, releaseName, opts)
			if err != nil {
				return applied, fmt.Errorf("apply document: %w", err)
			}
			if ok {
				applied++
			}
		}
		if i == len(waves)-1 {
			break // no gate after the final wave — health is tracked async
		}
		if err := r.gateSyncWave(ctx, log, dynClient, waveObjs, namespace, releaseName, appName); err != nil {
			return applied, err
		}
	}
	return applied, nil
}

// groupBySyncWave buckets objects by ascending wave index, preserving
// document order within each wave. A malformed wave value fails the release —
// silently defaulting would hide a config error.
func groupBySyncWave(objs []map[string]interface{}) ([][]map[string]interface{}, error) {
	seen := map[int]bool{}
	waves := []int{}
	byWave := map[int][]map[string]interface{}{}
	for _, obj := range objs {
		u := &unstructured.Unstructured{Object: obj}
		w, err := syncWaveOf(u)
		if err != nil {
			return nil, err
		}
		if !seen[w] {
			seen[w] = true
			waves = append(waves, w)
		}
		byWave[w] = append(byWave[w], obj)
	}
	sort.Ints(waves)
	out := make([][]map[string]interface{}, len(waves))
	for i, w := range waves {
		out[i] = byWave[w]
	}
	return out, nil
}

func hasSyncWaveAnnotation(objs []map[string]interface{}) bool {
	for _, obj := range objs {
		u := &unstructured.Unstructured{Object: obj}
		if _, ok := u.GetAnnotations()[syncWaveAnnotation]; ok {
			return true
		}
		if _, ok := u.GetAnnotations()[argoSyncWaveAnnotation]; ok {
			return true
		}
	}
	return false
}

func syncWaveOf(u *unstructured.Unstructured) (int, error) {
	raw := u.GetAnnotations()[syncWaveAnnotation]
	if raw == "" {
		raw = u.GetAnnotations()[argoSyncWaveAnnotation]
	}
	if raw == "" {
		return 0, nil
	}
	w, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid sync-wave value %q on %s/%s: %w", raw, u.GetKind(), u.GetName(), err)
	}
	return w, nil
}

// gateSyncWave blocks the next wave until every resource in the current wave
// reports Healthy via the shared assessor. Degraded fails the release;
// anything not yet Healthy returns errSyncWavePending, bounded by
// waveGateDeadline.
func (r *ReleaseReconciler) gateSyncWave(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, objs []map[string]interface{}, namespace, releaseName, appName string) error {
	var pending []string
	for _, obj := range objs {
		u := &unstructured.Unstructured{Object: obj}
		ns := u.GetNamespace()
		if ns == "" && !isClusterScopedKind(u.GetKind()) {
			ns = namespace
		}
		live, err := r.getLiveObject(ctx, dynClient, u, ns)
		if err != nil {
			return err
		}
		if live == nil {
			pending = append(pending, u.GetKind()+"/"+u.GetName())
			continue
		}
		h := health.AssessObject(live)
		switch paprikav1.HealthStatus(h.Health) {
		case paprikav1.HealthHealthy:
		case paprikav1.HealthDegraded:
			return fmt.Errorf("sync wave resource %s/%s is Degraded: %s", u.GetKind(), u.GetName(), h.Message)
		default:
			pending = append(pending, fmt.Sprintf("%s/%s (%s)", u.GetKind(), u.GetName(), h.Health))
		}
	}
	if len(pending) == 0 {
		waited := r.clearWaveGateStamp(ctx, namespace, releaseName)
		if waited > 0 {
			metrics.SyncWaveWaitDuration.Record(ctx, waited.Seconds(), metric.WithAttributes(
				attribute.String("app", appName),
			))
		}
		return nil
	}
	log.Info("Sync wave resources not yet healthy; waiting", "pending", pending, "release", releaseName)
	return r.syncWavePendingOrTimeout(ctx, namespace, releaseName)
}

// getLiveObject fetches the live object for a desired manifest object.
// Returns (nil, nil) when the resource does not exist.
func (r *ReleaseReconciler) getLiveObject(ctx context.Context, dynClient dynamic.Interface, u *unstructured.Unstructured, namespace string) (*unstructured.Unstructured, error) {
	group, version := parseAPIVersion(u.GetAPIVersion())
	gvr, err := r.gvrFromKind(u.GetKind(), group, version)
	if err != nil {
		return nil, fmt.Errorf("resolve GVR for %s/%s: %w", u.GetKind(), u.GetName(), err)
	}
	var ri dynamic.ResourceInterface = dynClient.Resource(gvr)
	if !isClusterScopedKind(u.GetKind()) {
		ri = dynClient.Resource(gvr).Namespace(namespace)
	}
	live, err := ri.Get(ctx, u.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get %s/%s: %w", u.GetKind(), u.GetName(), err)
	}
	return live, nil
}

// clearWaveGateStamp removes the gate-start stamp once a wave passes so a
// later wave's timeout doesn't measure from a stale early stamp. It returns
// how long the gate was parked (zero when no stamp was present).
func (r *ReleaseReconciler) clearWaveGateStamp(ctx context.Context, namespace, releaseName string) time.Duration {
	release, err := r.getReleaseForWaveGate(ctx, namespace, releaseName)
	if err != nil {
		return 0
	}
	raw := release.GetAnnotations()[waveGateStampAnnotation]
	if raw == "" {
		return 0
	}
	waited := time.Duration(0)
	if since, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
		waited = time.Since(since)
	}
	patch := client.RawPatch(types.MergePatchType, []byte(fmt.Sprintf(
		`{"metadata":{"annotations":{%q:null}}}`, waveGateStampAnnotation)))
	if err := r.client.Patch(ctx, release, patch); err != nil {
		logf.FromContext(ctx).Error(err, "wave gate: failed to clear stamp", "release", release.Name)
	}
	return waited
}

// syncWavePendingOrTimeout bounds the wave wait: the first pending reconcile
// stamps paprika.io/wave-gate-started on the Release; a wave pending past the
// hook-timeout budget fails instead of parking forever. The stamp clears on
// gate success via clearWaveGateStamp.
func (r *ReleaseReconciler) syncWavePendingOrTimeout(ctx context.Context, namespace, releaseName string) error {
	release, err := r.getReleaseForWaveGate(ctx, namespace, releaseName)
	if err != nil {
		// Can't bound the wait without the release — still prefer the safe
		// pending path over a spurious failure.
		logf.FromContext(ctx).Error(err, "wave gate: release lookup failed; treating as pending", "release", releaseName)
		return errSyncWavePending
	}
	timeout := r.hookTimeout(release)
	if timeout == 0 {
		return errSyncWavePending // fire-and-forget: no gate bound
	}
	raw := release.GetAnnotations()[waveGateStampAnnotation]
	if raw == "" {
		r.stampWaveGate(ctx, release)
		return errSyncWavePending
	}
	since, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		r.stampWaveGate(ctx, release) // malformed stamp: restart the clock
		return errSyncWavePending
	}
	if time.Since(since) > timeout {
		return fmt.Errorf("sync wave did not become healthy within %s", timeout)
	}
	return errSyncWavePending
}

func (r *ReleaseReconciler) getReleaseForWaveGate(ctx context.Context, namespace, releaseName string) (*paprikav1.Release, error) {
	var release paprikav1.Release
	if err := r.client.Get(ctx, types.NamespacedName{Name: releaseName, Namespace: namespace}, &release); err != nil {
		return nil, fmt.Errorf("get release %s/%s: %w", namespace, releaseName, err)
	}
	return &release, nil
}

// stampWaveGate records the wave-gate start on the Release (merge patch; a
// conflict is harmless — the next pending reconcile retries the stamp).
func (r *ReleaseReconciler) stampWaveGate(ctx context.Context, release *paprikav1.Release) {
	patch := client.RawPatch(types.MergePatchType, []byte(fmt.Sprintf(
		`{"metadata":{"annotations":{%q:%q}}}`,
		waveGateStampAnnotation, time.Now().UTC().Format(time.RFC3339))))
	if err := r.client.Patch(ctx, release, patch); err != nil {
		logf.FromContext(ctx).Error(err, "wave gate: failed to stamp release", "release", release.Name)
	}
}

func (r *ReleaseReconciler) parseManifest(doc []byte) (map[string]interface{}, bool) {
	var obj map[string]interface{}
	if err := k8syaml.Unmarshal(doc, &obj); err != nil {
		return nil, false
	}
	if obj == nil {
		return nil, false
	}
	if kind, ok := obj["kind"].(string); !ok || kind == "" {
		return nil, false
	}
	return obj, true
}

// pruneStaleResources deletes live resources that carry Paprika management
// labels for the given app but are no longer present in the applied manifest
// set. Only ownerless resources are pruned; controller-generated children
// (e.g. a Knative Route's ExternalName Service) are skipped. Only namespaced
// resources are considered, so cluster-scoped resources (Namespaces,
// ClusterRoles, CRDs) are never touched. Resources annotated with
// paprika.io/prune: "false" are never pruned regardless of ownership.
// Every branch below is a reason not to delete something, and keeping them in
// one place is the property that matters in code that prunes.
//
//nolint:gocognit,gocyclo // deletion guards read better together.
func (r *ReleaseReconciler) pruneStaleResources(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, docs [][]byte, namespace, appName string, opts *paprikav1.SyncOptions) (int, error) {
	if appName == "" {
		return 0, nil
	}

	// Build the desired key set from the applied documents, using the same
	// apiVersion-qualified identity as the diff engine so a Knative Service
	// and a core Service with the same name do not collide.
	desiredKeys := make(map[string]bool)
	gvrSet := make(map[schema.GroupVersionResource]struct{})
	for _, doc := range docs {
		obj, ok := r.parseManifest(doc)
		if !ok {
			continue
		}
		u := &unstructured.Unstructured{Object: obj}
		ns := u.GetNamespace()
		if ns == "" && !isClusterScopedKind(u.GetKind()) {
			ns = namespace
		}
		key := fmt.Sprintf("%s/%s/%s/%s", u.GetAPIVersion(), u.GetKind(), ns, u.GetName())
		desiredKeys[key] = true

		group, version := parseAPIVersion(u.GetAPIVersion())
		if gvr, err := r.gvrFromKind(u.GetKind(), group, version); err == nil {
			gvrSet[gvr] = struct{}{}
		}
	}
	// A kind that disappears from the bundle entirely still has live objects to
	// collect. Deriving the candidates from the desired set alone means removing
	// the last Service of an application prunes nothing, which is the case prune
	// exists for. The managed-kind table is the same floor release cleanup uses
	// when a snapshot is unavailable.
	for _, gvr := range managedGVRs {
		gvrSet[gvr] = struct{}{}
	}

	selector := labels.Set{
		engine.ManagedByLabelKey:       engine.ManagedByLabelValue,
		engine.ApplicationNameLabelKey: appName,
	}.String()
	deleteOpts := metav1.DeleteOptions{PropagationPolicy: propagationPolicy(opts)}
	pruned := 0

	// Cluster-scoped kinds eligible for pruning. Only these kinds are
	// considered; Namespaces, CRDs, and other critical cluster resources
	// are never pruned.
	pruneClusterKinds := map[string]bool{"ClusterRole": true, "ClusterRoleBinding": true}
	if opts != nil && len(opts.PruneClusterScopedKinds) > 0 {
		pruneClusterKinds = make(map[string]bool, len(opts.PruneClusterScopedKinds))
		for _, k := range opts.PruneClusterScopedKinds {
			pruneClusterKinds[k] = true
		}
	}

	for gvr := range gvrSet {
		// Try namespaced list first; if it fails, try cluster-scoped list
		// for eligible kinds.
		list, err := dynClient.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: selector,
		})
		if err != nil {
			if !pruneClusterKinds[gvrResourceKind(gvr)] {
				continue
			}
			list, err = dynClient.Resource(gvr).List(ctx, metav1.ListOptions{
				LabelSelector: selector,
			})
			if err != nil {
				continue
			}
		}
		for i := range list.Items {
			item := &list.Items[i]
			if len(item.GetOwnerReferences()) > 0 {
				continue
			}
			if item.GetAnnotations()["paprika.io/prune"] == "false" {
				continue
			}
			key := fmt.Sprintf("%s/%s/%s/%s", item.GetAPIVersion(), item.GetKind(), item.GetNamespace(), item.GetName())
			if desiredKeys[key] {
				continue
			}
			log.Info("Pruning stale resource", "kind", item.GetKind(), "name", item.GetName(), "namespace", item.GetNamespace())
			var deleteErr error
			if item.GetNamespace() == "" {
				deleteErr = dynClient.Resource(gvr).Delete(ctx, item.GetName(), deleteOpts)
			} else {
				deleteErr = dynClient.Resource(gvr).Namespace(item.GetNamespace()).Delete(ctx, item.GetName(), deleteOpts)
			}
			if deleteErr != nil {
				if apierrors.IsNotFound(deleteErr) {
					continue
				}
				return pruned, fmt.Errorf("pruning %s/%s: %w", gvr.Resource, item.GetName(), deleteErr)
			}
			pruned++
			metrics.PruneTotal.WithLabelValues(appName, namespace, item.GetKind()).Inc()
		}
	}

	return pruned, nil
}

// gvrResourceKind returns the singular Kind name for a GVR resource name.
// This is a heuristic: it capitalizes the first letter and strips the
// trailing "s" (or "es" for known plurals). It is only used for the
// cluster-scoped prune eligibility check, where a false negative simply
// skips pruning (safe).
func gvrResourceKind(gvr schema.GroupVersionResource) string {
	r := gvr.Resource
	switch r {
	case "clusterroles":
		return "ClusterRole"
	case "clusterrolebindings":
		return "ClusterRoleBinding"
	case "customresourcedefinitions":
		return "CustomResourceDefinition"
	case "namespaces":
		return "Namespace"
	}
	if strings.HasSuffix(r, "es") && len(r) > 2 {
		r = r[:len(r)-2]
	} else if strings.HasSuffix(r, "s") && len(r) > 1 {
		r = r[:len(r)-1]
	}
	if r == "" {
		return ""
	}
	return strings.ToUpper(r[:1]) + r[1:]
}

// handling, CRD ordering, server-side apply and its conflict retries.
//
//nolint:cyclop,gocyclo // apply branches on sync options, CRD ordering and retries.
func (r *ReleaseReconciler) applyDocument(ctx context.Context, log logr.Logger, dynClient dynamic.Interface, obj map[string]interface{}, namespace, appName, releaseName string, opts *paprikav1.SyncOptions) (bool, error) {
	kind, ok := obj["kind"].(string)
	if !ok || kind == "" {
		return false, errors.New("manifest has missing or invalid kind")
	}
	apiVersion, ok := obj["apiVersion"].(string)
	if !ok {
		return false, errors.New("manifest apiVersion is not a string")
	}
	group, version := parseAPIVersion(apiVersion)

	metadata, ok := obj["metadata"].(map[string]interface{})
	if !ok || metadata == nil {
		return false, errors.New("manifest metadata is not an object")
	}
	name, ok := metadata["name"].(string)
	if !ok || name == "" {
		return false, errors.New("manifest metadata.name is not a string")
	}

	setPaprikaLabels(metadata, appName, releaseName)
	targetNamespace := ""
	if isClusterScopedKind(kind) {
		delete(metadata, "namespace")
		obj["metadata"] = metadata
	} else {
		targetNamespace = setTargetNamespace(obj, metadata, namespace)
	}

	gvr, err := r.gvrFromKind(kind, group, version)
	if err != nil {
		log.Error(err, "Could not determine GVR, skipping", "kind", kind, "apiVersion", apiVersion)
		return false, nil
	}

	unstructuredObj := &unstructured.Unstructured{Object: obj}
	resource := dynClient.Resource(gvr)
	var ri dynamic.ResourceInterface = resource
	if targetNamespace != "" {
		ri = resource.Namespace(targetNamespace)
	}

	//nolint:nestif // out-of-sync check is inherently conditional
	if opts != nil && opts.ApplyOutOfSyncOnly {
		live, getErr := ri.Get(ctx, name, metav1.GetOptions{})
		if getErr == nil {
			inSync, syncErr := resourceInSync(unstructuredObj, live)
			if syncErr != nil {
				return false, fmt.Errorf("check resource sync for %s/%s: %w", kind, name, syncErr)
			}
			if inSync {
				log.Info("Skipping in-sync resource", "kind", kind, "name", name, "namespace", targetNamespace)
				return true, nil
			}
		}
	}

	if opts != nil && opts.Replace {
		return r.replaceDocument(ctx, log, ri, unstructuredObj, kind, name), nil
	}

	force := opts != nil && opts.Force
	_, err = ri.Apply(ctx, name, unstructuredObj, metav1.ApplyOptions{FieldManager: "paprika", Force: force})
	if apierrors.IsConflict(err) && !force {
		// A field-manager conflict means the object was mutated out-of-band
		// (kubectl apply/set/edit take field ownership away from us). Git is
		// the owner of record for rendered resources, so reclaim ownership:
		// without this a single manual kubectl touch wedges every subsequent
		// apply and the release loops forever while drift never converges.
		log.Info("Apply conflict, retrying with force to reclaim field ownership",
			"kind", kind, "name", name, "namespace", targetNamespace, "conflict", err.Error())
		_, err = ri.Apply(ctx, name, unstructuredObj, metav1.ApplyOptions{FieldManager: "paprika", Force: true})
	}
	if err != nil {
		log.Error(err, "Failed to apply resource", "kind", kind, "name", name)
		return false, fmt.Errorf("apply %s %s/%s: %w", kind, targetNamespace, name, err)
	}
	return true, nil
}

func (r *ReleaseReconciler) replaceDocument(ctx context.Context, log logr.Logger, ri dynamic.ResourceInterface, obj *unstructured.Unstructured, kind, name string) bool {
	live, err := ri.Get(ctx, name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		log.Error(err, "Failed to get resource for replace", "kind", kind, "name", name)
		return false
	}

	if live != nil {
		obj.SetResourceVersion(live.GetResourceVersion())
		_, err = ri.Update(ctx, obj, metav1.UpdateOptions{})
	} else {
		_, err = ri.Create(ctx, obj, metav1.CreateOptions{})
	}
	if err != nil {
		log.Error(err, "Failed to replace resource", "kind", kind, "name", name)
		return false
	}
	return true
}

func resourceInSync(desired, live *unstructured.Unstructured) (bool, error) {
	for key, desiredVal := range desired.Object {
		if key == "apiVersion" || key == "kind" {
			continue
		}
		if key == "metadata" {
			desiredMeta, ok := desiredVal.(map[string]interface{})
			if !ok {
				return false, errors.New("desired metadata is not an object")
			}
			liveMeta, ok := live.Object["metadata"].(map[string]interface{})
			if !ok {
				return false, errors.New("live metadata is not an object")
			}
			if !metadataInSync(desiredMeta, liveMeta) {
				return false, nil
			}
			continue
		}
		liveVal, ok := live.Object[key]
		if !ok {
			if isEmptyValue(desiredVal) {
				continue
			}
			return false, nil
		}
		if !equality.Semantic.DeepEqual(desiredVal, liveVal) {
			return false, nil
		}
	}
	return true, nil
}

func metadataInSync(desiredMeta, liveMeta map[string]interface{}) bool {
	ignored := map[string]bool{
		"name": true, "namespace": true, "resourceVersion": true, "uid": true,
		"creationTimestamp": true, "generation": true, "managedFields": true,
	}
	for key, desiredVal := range desiredMeta {
		if ignored[key] {
			continue
		}
		liveVal, ok := liveMeta[key]
		if !ok {
			if isEmptyValue(desiredVal) {
				continue
			}
			return false
		}
		if !equality.Semantic.DeepEqual(desiredVal, liveVal) {
			return false
		}
	}
	return true
}

func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	switch val := v.(type) {
	case string:
		return val == ""
	case map[string]interface{}:
		return len(val) == 0
	case []interface{}:
		return len(val) == 0
	}
	return false
}

func setPaprikaLabels(metadata map[string]interface{}, appName, releaseName string) {
	labelsRaw, ok := metadata["labels"].(map[string]interface{})
	if !ok || labelsRaw == nil {
		labelsRaw = make(map[string]interface{})
		metadata["labels"] = labelsRaw
	}
	labelsRaw[engine.ManagedByLabelKey] = engine.ManagedByLabelValue
	if appName != "" {
		labelsRaw[engine.ApplicationNameLabelKey] = appName
	}
	if releaseName != "" {
		labelsRaw[engine.ReleaseNameLabelKey] = releaseName
	}
}

func parseAPIVersion(apiVersion string) (group, version string) {
	parts := strings.Split(apiVersion, "/")
	switch len(parts) {
	case 2:
		return parts[0], parts[1]
	case 1:
		return "", parts[0]
	}
	return "", ""
}

func setTargetNamespace(obj, metadata map[string]interface{}, fallback string) string {
	if ns, ok := metadata["namespace"].(string); ok && ns != "" {
		return ns
	}
	metadata["namespace"] = fallback
	obj["metadata"] = metadata
	return fallback
}

func isClusterScopedKind(kind string) bool {
	switch kind {
	case "APIService", "ClusterRole", "ClusterRoleBinding", "ComputeClass", "CustomResourceDefinition", "GatewayClass", "Namespace", "Node", "PersistentVolume", "PriorityClass", "StorageClass", "ValidatingWebhookConfiguration", "MutatingWebhookConfiguration":
		return true
	default:
		return false
	}
}

// gvrFromKind resolves a GroupVersionResource for a kind. The resolver call
// is deliberately not tied to the caller's context: this runs during apply and
// prune, and a resolution cancelled halfway leaves the reconciler unable to
// name the resource it was about to act on. Threading a context through the
// call sites changes cancellation behaviour in the apply path, so it belongs
// in its own change rather than in a rollout.
//
//nolint:contextcheck // deliberate background context; see above.
func (r *ReleaseReconciler) gvrFromKind(kind, group, version string) (schema.GroupVersionResource, error) {
	if r.Resolver != nil {
		gvr, err := r.Resolver.Resolve(context.Background(), group, version, kind)
		if err != nil {
			return gvr, fmt.Errorf("resolve %s/%s kind %s: %w", group, version, kind, err)
		}
		return gvr, nil
	}

	// Known kinds cover core resources and common aliases. Do not let a kind
	// alias override the API group from the manifest: Knative also defines a
	// Service, but it must resolve to serving.knative.dev/services.
	if group == "" {
		if gvr, ok := knownGVRs[kind]; ok {
			return gvr, nil
		}
	} else if gvr, ok := knownGVRs[kind]; ok && gvr.Group == group && gvr.Version == version {
		return gvr, nil
	}

	if group == "" || version == "" {
		return schema.GroupVersionResource{}, fmt.Errorf("cannot determine GVR for kind %s with apiVersion %s/%s", kind, group, version)
	}

	resourceName := strings.ToLower(kind) + "s"
	return schema.GroupVersionResource{Group: group, Version: version, Resource: resourceName}, nil
}

// dynClientForStage routes hooks through the same registration and credentials
// as workload apply. The agent apply API does not support hook lifecycle reads.
func (r *ReleaseReconciler) dynClientForStage(ctx context.Context, stage *paprikav1.Stage, namespace string) (dynamic.Interface, error) {
	return r.dynamicClientForStage(ctx, stage, namespace, "hook lifecycle")
}

func (r *ReleaseReconciler) dynamicClientForStage(ctx context.Context, stage *paprikav1.Stage, namespace, operation string) (dynamic.Interface, error) {
	cluster, err := r.resolveClusterRef(ctx, &stage.Spec.Cluster, namespace)
	if err != nil {
		return nil, err
	}
	return r.dynamicClientForResolvedCluster(ctx, &cluster, namespace, operation)
}

func (r *ReleaseReconciler) dynamicClientForResolvedCluster(ctx context.Context, cluster *paprikav1.ClusterRef, namespace, operation string) (dynamic.Interface, error) {
	if cluster.Mode == paprikav1.ClusterModeAgent || cluster.AgentAddress != "" {
		return nil, fmt.Errorf("%s is not supported by the agent apply transport; configure a direct cluster kubeconfigSecretRef", operation)
	}
	if cluster.KubeconfigSecret == "" && r.DynamicClient != nil {
		return r.DynamicClient, nil
	}
	return r.resolveDynamicClient(ctx, cluster.KubeconfigSecret, clusterCredentialNamespace(cluster, namespace))
}

// executeHooks runs the given phase's hook resources in YAML declaration
// order, honoring the re-entrancy contract:
//
//	Existing HookStatus | Action
//	-------------------+-----------------------------------------------
//	Succeeded          | Skip
//	Failed/Terminated  | Abort phase (caller runs SyncFail)
//	Running            | Poll. Done→Succeeded/Failed. Timeout→Terminated.
//	                   | Still running→errHookPhasePending. No re-apply/delete.
//	(no entry)         | BeforeHookCreation delete (if policy), apply, stamp
//	                   | Running. Fire-and-forget when timeout==0 or no checker.
//	                   | Otherwise poll once.
//
// Returns nil when all hooks in the phase have reached Succeeded.
// Returns errHookPhasePending (sentinel) when at least one hook is still
// Running and needs another reconcile.
// Returns a wrapped error when any hook has Failed/Terminated or apply/poll
// fails — the caller should run SyncFail.
func (r *ReleaseReconciler) executeHooks(
	ctx context.Context,
	release *paprikav1.Release,
	dynClient dynamic.Interface,
	resources []hooks.Resource,
	phase hooks.Phase,
) error {
	timeout := r.hookTimeout(release)
	for _, res := range resources {
		obj := res.Obj
		if obj.GetNamespace() == "" && !isClusterScopedKind(obj.GetKind()) {
			obj.SetNamespace(release.Namespace)
		}
		idx, hs := findHookStatus(release, obj, phase)

		switch {
		case hs == nil:
			if err := r.applyNewHook(ctx, dynClient, release, idx, res, phase, timeout); err != nil {
				return fmt.Errorf("apply new hook %s/%s: %w", obj.GetKind(), obj.GetName(), err)
			}
		case hs.Status == hookStatusSucceeded:
			continue
		case hs.Status == hookStatusFailed || hs.Status == hookStatusTerminated:
			return fmt.Errorf("hook %s/%s phase %s previously %s: %s",
				obj.GetKind(), obj.GetName(), phase, hs.Status, hs.Message)
		case hs.Status == hookStatusRunning:
			if err := r.pollRunningHook(ctx, dynClient, release, idx, hs, obj, phase, timeout); err != nil {
				return fmt.Errorf("poll running hook %s/%s: %w", obj.GetKind(), obj.GetName(), err)
			}
		default:
			return fmt.Errorf("hook %s/%s phase %s in unknown status %q",
				obj.GetKind(), obj.GetName(), phase, hs.Status)
		}
	}
	return nil
}

// applyNewHook handles first-sighting apply + initial poll. Returns nil on
// success (terminal Succeeded), errHookPhasePending when still Running, or a
// wrapped error on failure.
func (r *ReleaseReconciler) applyNewHook(
	ctx context.Context,
	dynClient dynamic.Interface,
	release *paprikav1.Release,
	idx int,
	res hooks.Resource,
	phase hooks.Phase,
	timeout time.Duration,
) error {
	log := logf.FromContext(ctx)
	obj := res.Obj

	// A cached Release can lag behind the Running status that an earlier
	// reconcile stamped. The hook object carries the attempt identity, so the
	// Job this attempt created is adopted here instead of deleted and applied
	// again.
	var adopted *unstructured.Unstructured
	if beforeHookCreation(res.DeletePolicy) {
		live, err := r.deleteExistingHook(ctx, dynClient, obj, release, timeout)
		if err != nil {
			return fmt.Errorf("before-hook-creation delete %s/%s: %w",
				obj.GetKind(), obj.GetName(), err)
		}
		adopted = live
	}
	if adopted == nil {
		if err := r.applyHookObject(ctx, dynClient, obj, release); err != nil {
			return fmt.Errorf("apply hook %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
	} else {
		log.Info("Hook already applied by this attempt; adopting it", "kind", obj.GetKind(),
			"name", obj.GetName(), "phase", phase)
	}

	checker := hooks.CompletionFor(obj.GroupVersionKind().String())
	if timeout == 0 || checker == nil {
		setHookStatus(release, idx, obj, phase, hookStatusSucceeded,
			"applied (fire-and-forget)", r.Clock.Now())
		log.Info("Hook applied (fire-and-forget)", "kind", obj.GetKind(),
			"name", obj.GetName(), "phase", phase)
		return nil
	}

	startedAt := r.Clock.Now()
	if adopted != nil {
		if created := adopted.GetCreationTimestamp(); !created.IsZero() {
			startedAt = created.Time
		}
	}
	idx = setHookStatus(release, idx, obj, phase, hookStatusRunning, "", startedAt)
	done, succeeded, msg, err := r.pollHook(ctx, dynClient, obj)
	if err != nil {
		return fmt.Errorf("poll hook %s/%s: %w", obj.GetKind(), obj.GetName(), err)
	}
	if !done {
		return errHookPhasePending
	}
	status := hookStatusSucceeded
	if !succeeded {
		status = hookStatusFailed
	}
	setHookStatus(release, idx, obj, phase, status, msg, r.Clock.Now())
	if status != hookStatusSucceeded {
		return fmt.Errorf("hook %s/%s failed: %s", obj.GetKind(), obj.GetName(), msg)
	}
	log.Info("Hook completed", "kind", obj.GetKind(), "name", obj.GetName(), "phase", phase)
	return nil
}

// pollRunningHook polls an already-Running hook without re-applying or
// deleting. Returns nil on success (terminal Succeeded), errHookPhasePending
// when still running, or a wrapped error on failure/timeout. The status is
// stamped before returning on any terminal transition.
func (r *ReleaseReconciler) pollRunningHook(
	ctx context.Context,
	dynClient dynamic.Interface,
	release *paprikav1.Release,
	idx int,
	hs *paprikav1.HookStatus,
	obj *unstructured.Unstructured,
	phase hooks.Phase,
	timeout time.Duration,
) error {
	log := logf.FromContext(ctx)
	done, succeeded, msg, err := r.pollHook(ctx, dynClient, obj)
	if err != nil {
		return fmt.Errorf("poll hook %s/%s: %w", obj.GetKind(), obj.GetName(), err)
	}
	if !done {
		if hs.StartedAt != nil && r.Clock.Now().Sub(hs.StartedAt.Time) > timeout {
			setHookStatus(release, idx, obj, phase, hookStatusTerminated, "hook timed out", r.Clock.Now())
			log.Info("Hook timed out", "kind", obj.GetKind(), "name", obj.GetName(),
				"phase", phase, "timeout", timeout)
			return fmt.Errorf("hook %s/%s timed out after %s", obj.GetKind(), obj.GetName(), timeout)
		}
		return errHookPhasePending
	}
	status := hookStatusSucceeded
	if !succeeded {
		status = hookStatusFailed
	}
	setHookStatus(release, idx, obj, phase, status, msg, r.Clock.Now())
	if status != hookStatusSucceeded {
		return fmt.Errorf("hook %s/%s failed: %s", obj.GetKind(), obj.GetName(), msg)
	}
	log.Info("Hook completed", "kind", obj.GetKind(), "name", obj.GetName(), "phase", phase)
	return nil
}

// findHookStatus returns the index and pointer to the existing HookStatus for
// the given object+phase, or (-1, nil) if none. Matching is by Kind/Name/
// Namespace/Phase.
func findHookStatus(release *paprikav1.Release, obj *unstructured.Unstructured, phase hooks.Phase) (int, *paprikav1.HookStatus) {
	for i := range release.Status.HookStatuses {
		hs := &release.Status.HookStatuses[i]
		if hs.Kind == obj.GetKind() &&
			hs.Name == obj.GetName() &&
			hs.Namespace == obj.GetNamespace() &&
			hs.Phase == string(phase) {
			return i, hs
		}
	}
	return -1, nil
}

func hookSyncWave(obj *unstructured.Unstructured) int32 {
	if obj == nil {
		return 0
	}
	w, err := syncWaveOf(obj)
	if err != nil {
		return 0
	}
	if w > math.MaxInt32 {
		return math.MaxInt32
	}
	if w < math.MinInt32 {
		return math.MinInt32
	}
	return int32(w)
}

// setHookStatus upserts the HookStatus for obj+phase. When idx==-1 the entry
// is appended (with StartedAt stamped). When idx>=0 the existing entry is
// updated. CompletedAt is stamped only for terminal statuses
// (Succeeded/Failed/Terminated). Returns the resulting index.
func setHookStatus(
	release *paprikav1.Release,
	idx int,
	obj *unstructured.Unstructured,
	phase hooks.Phase,
	status, msg string,
	now time.Time,
) int {
	metaNow := metav1.Time{Time: now}
	wave := hookSyncWave(obj)
	if idx == -1 {
		hs := paprikav1.HookStatus{
			Kind:      obj.GetKind(),
			Name:      obj.GetName(),
			Namespace: obj.GetNamespace(),
			Phase:     string(phase),
			Status:    status,
			StartedAt: &metaNow,
			Message:   msg,
			SyncWave:  wave,
		}
		if isTerminalHookStatus(status) {
			hs.CompletedAt = &metaNow
		}
		release.Status.HookStatuses = append(release.Status.HookStatuses, hs)
		return len(release.Status.HookStatuses) - 1
	}
	hs := &release.Status.HookStatuses[idx]
	hs.Status = status
	hs.Message = msg
	if obj != nil {
		hs.SyncWave = wave
	}
	if isTerminalHookStatus(status) {
		hs.CompletedAt = &metaNow
	}
	return idx
}

func isTerminalHookStatus(s string) bool {
	return s == hookStatusSucceeded || s == hookStatusFailed || s == hookStatusTerminated
}

// pollHook consults the registered completion checker for obj's GVK. When no
// checker is registered, the hook is treated as immediately Succeeded
// (fire-and-forget).
func (r *ReleaseReconciler) pollHook(
	ctx context.Context,
	dynClient dynamic.Interface,
	obj *unstructured.Unstructured,
) (done, succeeded bool, msg string, err error) {
	checker := hooks.CompletionFor(obj.GroupVersionKind().String())
	if checker == nil {
		return true, true, "no completion checker registered; treated as succeeded", nil
	}
	return checker(ctx, dynClient, obj.GetNamespace(), obj.GetName())
}

// beforeHookCreation accepts a comma-separated policy list, including whitespace.
// An absent policy defaults to replacing the prior hook.
func beforeHookCreation(value string) bool {
	if strings.TrimSpace(value) == "" {
		return true
	}
	for _, policy := range strings.Split(value, ",") {
		if strings.TrimSpace(policy) == hookDeletePolicyBefore {
			return true
		}
	}
	return false
}

// deleteExistingHook waits across reconciles for foreground deletion. Applying
// after merely accepting DELETE races Job finalizers and can overlap migrations.
// A live hook that the current attempt of release applied is returned instead
// of deleted, so a reconcile that works from a stale status adopts it.
func (r *ReleaseReconciler) deleteExistingHook(ctx context.Context, dynClient dynamic.Interface, obj *unstructured.Unstructured, release *paprikav1.Release, timeout time.Duration) (*unstructured.Unstructured, error) {
	group, version := parseAPIVersion(obj.GetAPIVersion())
	gvr, err := r.gvrFromKind(obj.GetKind(), group, version)
	if err != nil {
		return nil, fmt.Errorf("resolve GVR: %w", err)
	}
	ri := dynClient.Resource(gvr).Namespace(obj.GetNamespace())
	live, err := ri.Get(ctx, obj.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get prior hook: %w", err)
	}
	if deletedAt := live.GetDeletionTimestamp(); deletedAt != nil {
		if timeout <= 0 {
			timeout = defaultHookTimeout
		}
		if r.Clock.Now().Sub(deletedAt.Time) > timeout {
			return nil, fmt.Errorf("prior hook %s/%s deletion timed out after %s; inspect finalizers", obj.GetKind(), obj.GetName(), timeout)
		}
		return nil, errHookPhasePending
	}
	if hookBelongsToAttempt(live, release) {
		return live, nil
	}
	policy := metav1.DeletePropagationForeground
	uid := live.GetUID()
	err = ri.Delete(ctx, obj.GetName(), metav1.DeleteOptions{
		PropagationPolicy: &policy,
		Preconditions:     &metav1.Preconditions{UID: &uid},
	})
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
		return nil, fmt.Errorf("delete hook %s/%s: %w", obj.GetKind(), obj.GetName(), err)
	}
	return nil, errHookPhasePending
}

// hookAttemptID identifies one hook run of a release: the release UID plus
// its HookAttempt counter. Every explicit retry increments the counter, so a
// hook object from an earlier attempt never matches the current one.
func hookAttemptID(release *paprikav1.Release) string {
	return string(release.UID) + "/" + strconv.FormatInt(release.Status.HookAttempt, 10)
}

// hookBelongsToAttempt reports whether live was applied by the current attempt
// of release. Objects applied by older controllers carry no attempt
// annotation, so they are replaced as before.
func hookBelongsToAttempt(live *unstructured.Unstructured, release *paprikav1.Release) bool {
	if live.GetLabels()[engine.ReleaseNameLabelKey] != release.Name {
		return false
	}
	attempt, ok := live.GetAnnotations()[hookAttemptAnnotation]
	return ok && attempt == hookAttemptID(release)
}

// setHookAttemptAnnotation stamps the attempt identity on hook metadata.
func setHookAttemptAnnotation(metadata map[string]interface{}, attempt string) {
	annotations, ok := metadata["annotations"].(map[string]interface{})
	if !ok || annotations == nil {
		annotations = make(map[string]interface{})
		metadata["annotations"] = annotations
	}
	annotations[hookAttemptAnnotation] = attempt
}

// applyHookObject stamps paprika labels on the hook metadata and applies it
// via server-side apply so it is tracked for cleanup-on-release-delete.
func (r *ReleaseReconciler) applyHookObject(
	ctx context.Context,
	dynClient dynamic.Interface,
	obj *unstructured.Unstructured,
	release *paprikav1.Release,
) error {
	appName := release.Labels[engine.ApplicationNameLabelKey]
	metadata, ok := obj.Object["metadata"].(map[string]interface{})
	if !ok || metadata == nil {
		return errors.New("hook metadata is not an object")
	}
	setPaprikaLabels(metadata, appName, release.Name)
	setHookAttemptAnnotation(metadata, hookAttemptID(release))

	if obj.GetNamespace() == "" {
		obj.SetNamespace(release.Namespace)
	}

	group, version := parseAPIVersion(obj.GetAPIVersion())
	gvr, err := r.gvrFromKind(obj.GetKind(), group, version)
	if err != nil {
		return fmt.Errorf("resolve GVR: %w", err)
	}

	ri := dynClient.Resource(gvr).Namespace(obj.GetNamespace())
	if _, err := ri.Apply(ctx, obj.GetName(), obj, metav1.ApplyOptions{FieldManager: "paprika"}); err != nil {
		return fmt.Errorf("server-side apply: %w", err)
	}
	return nil
}

// hookTimeout reads HookTimeoutSeconds from the release spec, defaulting to
// defaultHookTimeout (300s). Returns 0 only when explicitly set to 0
// (fire-and-forget).
func (r *ReleaseReconciler) hookTimeout(release *paprikav1.Release) time.Duration {
	if release.Spec.SyncOptions != nil && release.Spec.SyncOptions.HookTimeoutSeconds > 0 {
		return time.Duration(release.Spec.SyncOptions.HookTimeoutSeconds) * time.Second
	}
	if release.Spec.SyncOptions != nil && release.Spec.SyncOptions.HookTimeoutSeconds == 0 {
		// Explicit fire-and-forget.
		return 0
	}
	return defaultHookTimeout
}

func (r *ReleaseReconciler) storeManifestSnapshot(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, name, project string, manifests []byte) error {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: release.Namespace,
			Labels: map[string]string{
				engine.ManagedByLabelKey:       engine.ManagedByLabelValue,
				engine.ApplicationNameLabelKey: release.Labels[engine.ApplicationNameLabelKey],
				releaseLabelKey:                release.Name,
				"app.paprika.io/project":       project,
			},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: paprikav1.GroupVersion.String(),
				Kind:       "Release",
				Name:       release.Name,
				UID:        release.UID,
				Controller: ptr(true),
			}},
		},
		Data: map[string]string{"manifests.yaml": string(manifests)},
	}

	existing := &corev1.ConfigMap{}
	if err := r.client.Get(ctx, types.NamespacedName{Name: name, Namespace: release.Namespace}, existing); err == nil {
		existing.Data = cm.Data
		existing.Labels = cm.Labels
		if err := r.client.Update(ctx, existing); err != nil {
			return fmt.Errorf("updating manifest snapshot: %w", err)
		}
		return nil
	}

	if err := r.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("creating manifest snapshot: %w", err)
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

func (r *ReleaseReconciler) verify(ctx context.Context, release *paprikav1.Release) bool {
	log := logf.FromContext(ctx)

	gateConfigs := release.Spec.Verify
	if len(gateConfigs) == 0 {
		return true
	}

	for _, cfg := range gateConfigs {
		gateCfg := gates.GateConfig{
			Type:     cfg.Type,
			Endpoint: cfg.Endpoint,
			Timeout:  cfg.Timeout,
		}
		result := r.GateExecutor.Execute(ctx, gateCfg)
		if !result.Passed {
			log.Info("Gate failed", "type", cfg.Type, "message", result.Message)
			return false
		}
		log.Info("Gate passed", "type", cfg.Type, "message", result.Message)
	}

	return true
}

func (r *ReleaseReconciler) rollback(ctx context.Context, release *paprikav1.Release) error {
	log := logf.FromContext(ctx)

	appName := release.Labels[engine.ApplicationNameLabelKey]
	if appName == "" {
		return errors.New("release missing app.paprika.io/name label")
	}

	if rawBinding := release.Annotations[engine.RollbackBindingAnnotation]; rawBinding != "" {
		return r.executeBoundRollback(ctx, release, rawBinding)
	}

	prevRelease, err := r.findRollbackTarget(ctx, release, appName)
	if err != nil {
		return fmt.Errorf("find rollback target: %w", err)
	}
	if prevRelease == nil {
		log.Info("No previous release available for rollback", "release", release.Name)
		return r.markRolledBack(ctx, release, "", "No previous release with a manifest snapshot")
	}

	snapshotName := r.releaseSnapshotName(prevRelease)
	if snapshotName == "" {
		return r.markRolledBack(ctx, release, "", "Previous release has no manifest snapshot")
	}

	var cm corev1.ConfigMap
	if getErr := r.client.Get(ctx, types.NamespacedName{
		Name:      snapshotName,
		Namespace: release.Namespace,
	}, &cm); getErr != nil {
		return fmt.Errorf("fetch rollback manifest snapshot %q: %w", snapshotName, getErr)
	}
	manifests := []byte(cm.Data["manifests.yaml"])
	log.Info("Rolling back to previous release snapshot", "release", release.Name, "previous", prevRelease.Name, "snapshot", snapshotName, "bytes", len(manifests))

	stage, err := r.fetchStage(ctx, release)
	if err != nil {
		return fmt.Errorf("fetch stage for rollback: %w", err)
	}
	if err := r.restoreSnapshot(ctx, release, stage, manifests); err != nil {
		return err
	}

	if err := r.markRolledBack(ctx, release, prevRelease.Name, "Rolled back to previous release"); err != nil {
		return fmt.Errorf("mark rolled back: %w", err)
	}

	if err := r.patchApplicationReleaseRef(ctx, release, prevRelease.Name); err != nil {
		return fmt.Errorf("patch application releaseRef after rollback: %w", err)
	}

	return nil
}

// restoreSnapshot sends all traffic back to the stable service and puts the
// previous manifests back. Traffic goes first, because it is what takes people
// off the failing version, but trouble with either one doesn't hold up the
// other: the release stays Failed and the rollback is tried again.
func (r *ReleaseReconciler) restoreSnapshot(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, manifests []byte) error {
	routeErr := r.returnTrafficToStable(ctx, release, stage)
	if err := r.applyPromotedManifests(ctx, release, stage, manifests); err != nil {
		return errors.Join(routeErr, fmt.Errorf("apply rollback manifests: %w", err))
	}
	return routeErr
}

func (r *ReleaseReconciler) returnTrafficToStable(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage) error {
	if release.Status.CanaryWeight == 0 {
		return nil // no step ever moved traffic
	}
	router, err := r.routerForStage(ctx, stage, release)
	if err != nil {
		return fmt.Errorf("return traffic to stable: %w", err)
	}
	if router == nil {
		return nil
	}
	// A route that no longer exists sends nobody to the canary.
	if err := router.RemoveCanary(ctx); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("return traffic to stable: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) executeBoundRollback(ctx context.Context, release *paprikav1.Release, rawBinding string) error {
	log := logf.FromContext(ctx)
	binding, err := engine.UnmarshalRollbackBinding(rawBinding)
	if err != nil {
		return r.recordRollbackBlocked(ctx, release, "InvalidBinding", err.Error())
	}

	target, err := r.fetchOptionalRelease(ctx, release.Namespace, binding.RestoreRelease)
	if err != nil {
		return fmt.Errorf("fetch bound restore release %q: %w", binding.RestoreRelease, err)
	}
	snapshotCM, err := r.fetchOptionalConfigMap(ctx, release.Namespace, binding.SnapshotName)
	if err != nil {
		return fmt.Errorf("fetch bound restore snapshot %q: %w", binding.SnapshotName, err)
	}
	stage, err := r.fetchOptionalStage(ctx, release.Namespace, release.Spec.Target)
	if err != nil {
		return fmt.Errorf("fetch bound target stage %q: %w", release.Spec.Target, err)
	}

	if valErr := engine.ValidateRollbackBinding(binding, release, target, snapshotCM, stage); valErr != nil {
		log.Info("Bound rollback rejected before apply",
			"currentRelease", release.Name,
			"currentReleaseUID", string(release.UID),
			"restoreRelease", binding.RestoreRelease,
			"snapshot", binding.SnapshotName,
			"planVersion", binding.PlanVersion,
			"reason", valErr.Error(),
		)
		return r.recordRollbackBlocked(ctx, release, "BindingValidationFailed", valErr.Error())
	}

	manifests := []byte(snapshotCM.Data["manifests.yaml"])
	log.Info("Executing bound rollback to reviewed snapshot",
		"currentRelease", release.Name,
		"currentReleaseUID", string(release.UID),
		"restoreRelease", target.Name,
		"restoreReleaseUID", string(target.UID),
		"snapshot", snapshotCM.Name,
		"snapshotHash", binding.SnapshotHash,
		"planVersion", binding.PlanVersion,
		"bytes", len(manifests),
	)

	if err := r.restoreSnapshot(ctx, release, stage, manifests); err != nil {
		return err
	}

	msg := fmt.Sprintf("Rolled back to %s (snapshot %s, plan %s)", target.Name, snapshotCM.Name, binding.PlanVersion)
	if err := r.markRolledBack(ctx, release, target.Name, msg); err != nil {
		return fmt.Errorf("mark rolled back: %w", err)
	}

	if err := r.patchApplicationReleaseRef(ctx, release, target.Name); err != nil {
		return fmt.Errorf("patch application releaseRef after bound rollback: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) fetchOptionalRelease(ctx context.Context, namespace, name string) (*paprikav1.Release, error) {
	var rel paprikav1.Release
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &rel); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get release %s/%s: %w", namespace, name, err)
	}
	return &rel, nil
}

func (r *ReleaseReconciler) fetchOptionalConfigMap(ctx context.Context, namespace, name string) (*corev1.ConfigMap, error) {
	var cm corev1.ConfigMap
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get configmap %s/%s: %w", namespace, name, err)
	}
	return &cm, nil
}

func (r *ReleaseReconciler) fetchOptionalStage(ctx context.Context, namespace, name string) (*paprikav1.Stage, error) {
	var stage paprikav1.Stage
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &stage); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get stage %s/%s: %w", namespace, name, err)
	}
	return &stage, nil
}

func (r *ReleaseReconciler) recordRollbackBlocked(ctx context.Context, release *paprikav1.Release, reason, message string) error {
	patch := client.MergeFrom(release.DeepCopy())
	delete(release.Annotations, rollbackAnnotation)
	delete(release.Annotations, engine.RollbackBindingAnnotation)
	if err := r.client.Patch(ctx, release, patch); err != nil {
		return fmt.Errorf("clearing stale rollback request annotations: %w", err)
	}

	oldPhase := release.Status.Phase
	release.Status.Conditions = append(release.Status.Conditions, metav1.Condition{
		Type:               "RollbackBlocked",
		Status:             metav1.ConditionTrue,
		LastTransitionTime: metav1.Now(),
		Reason:             reason,
		Message:            truncateConditionMessage(message),
	})
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		return fmt.Errorf("recording blocked rollback condition: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) releaseSnapshotName(release *paprikav1.Release) string {
	return engine.ReleaseSnapshotName(release)
}

func (r *ReleaseReconciler) findRollbackTarget(ctx context.Context, release *paprikav1.Release, appName string) (*paprikav1.Release, error) {
	var list paprikav1.ReleaseList
	if err := r.client.List(ctx, &list,
		client.InNamespace(release.Namespace),
		client.MatchingLabels{engine.ApplicationNameLabelKey: appName},
	); err != nil {
		return nil, fmt.Errorf("list releases for rollback: %w", err)
	}

	candidates := r.collectRollbackCandidates(release, &list)
	return engine.SelectControllerRollbackTarget(candidates), nil
}

func (r *ReleaseReconciler) collectRollbackCandidates(release *paprikav1.Release, list *paprikav1.ReleaseList) []*paprikav1.Release {
	return engine.CollectRollbackCandidates(release, list)
}

// recordFailure writes WHY a release failed onto the release itself.
//
// Without this the reason exists only in the controller log: the phase becomes
// Failed with no condition, rollback then appends its own "RolledBack"
// condition, and `kubectl describe release` shows a terminal release with no
// explanation. Diagnosing then means correlating controller logs by timestamp,
// which is exactly the moment when logs have usually rotated. The operator
// should be able to read the cause off the object.
func (r *ReleaseReconciler) recordFailure(release *paprikav1.Release, reason string, err error) {
	release.Status.Conditions = append(release.Status.Conditions, metav1.Condition{
		Type:               "Failed",
		Status:             metav1.ConditionTrue,
		LastTransitionTime: metav1.Now(),
		Reason:             reason,
		Message:            truncateConditionMessage(err.Error()),
	})
}

// truncateConditionMessage keeps a message inside the 32KiB the API server
// allows for a condition message, leaving room for the rest of the object.
func truncateConditionMessage(msg string) string {
	const limit = 2048
	if len(msg) <= limit {
		return msg
	}
	return msg[:limit] + "… (truncated)"
}

func (r *ReleaseReconciler) markRolledBack(ctx context.Context, release *paprikav1.Release, rolledBackTo, message string) error {
	oldPhase := release.Status.Phase

	// Spend the release's automatic retry budget. Without this, the
	// application's replacement-release flow adopts the rolled-back release
	// (same desired identity) and auto-resyncs it — resurrecting a release the
	// operator or analysis just rolled back and re-running the canary that was
	// meant to stop. With the cap spent, adoption parks the app in
	// holdExhaustedRelease (which keeps polling the source: a new commit
	// yields a new identity and un-parks cleanly), and an explicit
	// paprika.io/manual-sync on the Application still bypasses the cap.
	if release.Annotations[autoRetryCountAnnotation] != strconv.Itoa(maxReleaseAutoRetries) {
		patch := client.MergeFrom(release.DeepCopy())
		if release.Annotations == nil {
			release.Annotations = map[string]string{}
		}
		release.Annotations[autoRetryCountAnnotation] = strconv.Itoa(maxReleaseAutoRetries)
		if err := r.client.Patch(ctx, release, patch); err != nil {
			return fmt.Errorf("stamp rollback retry cap: %w", err)
		}
	}

	release.Status.Phase = paprikav1.ReleaseRolledBack
	release.Status.RolledBackTo = rolledBackTo
	release.Status.Conditions = append(release.Status.Conditions, metav1.Condition{
		Type:               "RolledBack",
		Status:             metav1.ConditionTrue,
		LastTransitionTime: metav1.Now(),
		Reason:             "Rollback",
		Message:            message,
	})
	if len(release.Status.PromotionHistory) > 0 {
		release.Status.PromotionHistory[len(release.Status.PromotionHistory)-1].Result = "RolledBack"
	}
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		return fmt.Errorf("update rolled-back status: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) patchApplicationReleaseRef(ctx context.Context, release *paprikav1.Release, releaseRef string) error {
	appName := release.Labels[engine.ApplicationNameLabelKey]
	if appName == "" {
		return errors.New("release missing app.paprika.io/name label")
	}
	// The application controller writes status on its own reconcile loop —
	// retry on conflict instead of erroring out of the whole rollback.
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var app paprikav1.Application
		if err := r.client.Get(ctx, types.NamespacedName{Name: appName, Namespace: release.Namespace}, &app); err != nil {
			return fmt.Errorf("get application for rollback patch: %w", err)
		}
		if app.Status.ReleaseRef == releaseRef {
			return nil
		}
		app.Status.ReleaseRef = releaseRef
		if err := r.client.Status().Update(ctx, &app); err != nil {
			return fmt.Errorf("update application releaseRef: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("patch application releaseRef for rollback: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) cleanup(ctx context.Context, release *paprikav1.Release) error {
	log := logf.FromContext(ctx)
	if err := r.cleanupManagedResources(ctx, release); err != nil {
		return err
	}

	if release.Status.RolloutRef != "" {
		ro := &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{
				Name:      release.Status.RolloutRef,
				Namespace: release.Namespace,
			},
		}
		if err := r.client.Delete(ctx, ro); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting rollout child: %w", err)
		}
		log.Info("Deleted Rollout child", "rollout", release.Status.RolloutRef)
	}

	// Delete the manifest snapshot last — cleanupManagedResources reads it to
	// scope deletion to the GVRs this release actually applied.
	cmName := release.Status.RenderedManifestSnapshot
	shared, err := r.snapshotReferencedElsewhere(ctx, release, cmName)
	if err != nil {
		return err
	}
	if shared {
		log.Info("Keeping manifest snapshot ConfigMap referenced by another object", "configmap", cmName)
	} else if cmName != "" {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cmName,
				Namespace: release.Namespace,
			},
		}
		if err := r.client.Delete(ctx, cm); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting manifest snapshot ConfigMap: %w", err)
		}
		log.Info("Deleted manifest snapshot ConfigMap", "configmap", cmName)
	}

	return nil
}

// snapshotReferencedElsewhere reports whether a ConfigMap snapshot is still
// used by an Application (inline source) or by another Release. Externally
// published bundles can be shared by several Releases, so the first Release to
// be deleted must not remove the bundle under the others. A deleting Release
// still needs its snapshot until resource cleanup finishes. Retaining a shared
// bundle during concurrent finalization is safer than removing that record
// before another reconciler has cleaned its cross-namespace resources.
func (r *ReleaseReconciler) snapshotReferencedElsewhere(ctx context.Context, release *paprikav1.Release, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	var releases paprikav1.ReleaseList
	if err := r.client.List(ctx, &releases, client.InNamespace(release.Namespace)); err != nil {
		return false, fmt.Errorf("list releases for snapshot references: %w", err)
	}
	for i := range releases.Items {
		other := &releases.Items[i]
		if other.Name == release.Name {
			continue
		}
		if other.Status.RenderedManifestSnapshot == name ||
			(other.Spec.ManifestSource != nil && other.Spec.ManifestSource.ConfigMapRef == name) {
			return true, nil
		}
	}
	var apps paprikav1.ApplicationList
	if err := r.client.List(ctx, &apps, client.InNamespace(release.Namespace)); err != nil {
		return false, fmt.Errorf("list applications for snapshot references: %w", err)
	}
	for i := range apps.Items {
		if inline := apps.Items[i].Spec.Source.Inline; inline != nil && inline.ConfigMapRef == name {
			return true, nil
		}
	}
	return false, nil
}

func (r *ReleaseReconciler) cleanupManagedResources(ctx context.Context, release *paprikav1.Release) error {
	log := logf.FromContext(ctx)
	labelSelector := labels.Set{engine.ReleaseNameLabelKey: release.Name}.String()
	targets, err := r.cleanupTargetClients(ctx, release)
	if err != nil {
		return fmt.Errorf("resolve release cleanup targets: %w", err)
	}
	// Delete is separable from Apply so deleting an Application cannot destroy a
	// cluster's workloads unless the operator said it may. A withheld Delete
	// leaves the resources in place and lets the finalizer finish: the
	// alternative — blocking deletion forever — makes an unowned release
	// impossible to remove.
	targets = r.deletePermittedTargets(ctx, log, release, targets)

	scopes, fromSnapshot, err := r.cleanupScopesFromSnapshot(ctx, release)
	if err != nil {
		return fmt.Errorf("resolve cleanup scope from snapshot: %w", err)
	}
	if !fromSnapshot {
		// No snapshot to read: fall back to the common kinds in the release
		// namespace. This is a guess, not a record of what was applied.
		for _, gvr := range managedGVRs {
			scopes = append(scopes, cleanupScope{gvr: gvr, namespaces: []string{release.Namespace}})
		}
	}

	deleteOpts := metav1.DeleteOptions{PropagationPolicy: propagationPolicy(release.Spec.SyncOptions)}
	for _, target := range targets {
		for _, scope := range scopes {
			for _, ns := range scope.namespaces {
				if err := r.deleteLabelledIn(ctx, target, scope.gvr, ns, labelSelector, &deleteOpts, !fromSnapshot); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// deletePermittedTargets drops cleanup targets whose effective policies withhold
// Delete, logging each one. It is a separate step so the reason a cluster's
// resources survived a release deletion is in the log beside the deletion, not
// inferred later from leftover objects.
func (r *ReleaseReconciler) deletePermittedTargets(
	ctx context.Context,
	log logr.Logger,
	release *paprikav1.Release,
	targets []dynamic.Interface,
) []dynamic.Interface {
	stage, err := r.fetchStage(ctx, release)
	if err != nil {
		// No stage means a standalone release, which has no registration to read
		// a ceiling from and therefore keeps full management.
		return targets
	}
	policies, policyErr := r.policiesForStage(ctx, stage, release.Namespace)
	if policyErr != nil {
		log.Error(policyErr, "Could not resolve management policies for release cleanup; skipping cleanup")
		return nil
	}
	if policies.allows(paprikav1.ManagementPolicyDelete) {
		return targets
	}
	log.Info("Release cleanup is withheld by the effective management policies; managed resources were left in place",
		"release", release.Name, "target", policies.target)
	return nil
}

// deleteLabelledIn deletes the objects of one resource in one namespace that
// carry this release's label. When guessed is true the namespace and resource
// were not recorded by the release, so a Forbidden list is skipped instead of
// failing the cleanup.
func (r *ReleaseReconciler) deleteLabelledIn(ctx context.Context, target dynamic.Interface, gvr schema.GroupVersionResource, namespace, labelSelector string, deleteOpts *metav1.DeleteOptions, guessed bool) error {
	log := logf.FromContext(ctx)
	items, err := target.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	if err != nil {
		// The API may not be installed on this cluster (e.g. httproutes
		// without Gateway API, or a CRD removed after apply) — nothing to
		// clean up for it.
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		if guessed && apierrors.IsForbidden(err) {
			log.Info("Skipping cleanup of a resource the controller cannot list", "resource", gvr.Resource, "namespace", namespace)
			return nil
		}
		return fmt.Errorf("listing %s in %s: %w", gvr.Resource, namespace, err)
	}
	for _, item := range items.Items {
		if err := target.Resource(gvr).Namespace(namespace).Delete(ctx, item.GetName(), *deleteOpts); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting %s/%s: %w", gvr.Resource, item.GetName(), err)
		}
		log.Info("Deleted managed resource", "resource", gvr.Resource, "namespace", namespace, "name", item.GetName())
	}
	return nil
}

func (r *ReleaseReconciler) cleanupTargetClients(ctx context.Context, release *paprikav1.Release) ([]dynamic.Interface, error) {
	stages := make(map[string]struct{})
	for _, name := range []string{release.Spec.Target, release.Spec.From, release.Status.CurrentStage} {
		if name != "" {
			stages[name] = struct{}{}
		}
	}
	for _, promotion := range release.Status.PromotionHistory {
		if promotion.Stage != "" {
			stages[promotion.Stage] = struct{}{}
		}
	}
	if len(stages) == 0 {
		// Old standalone releases without any stage reference could only have
		// used the local transport. No missing reference is treated as local.
		if r.DynamicClient != nil {
			return []dynamic.Interface{r.DynamicClient}, nil
		}
		if r.RestConfig == nil {
			return nil, nil
		}
		local, err := r.resolveDynamicClient(ctx, "", release.Namespace)
		if err != nil {
			return nil, err
		}
		return []dynamic.Interface{local}, nil
	}
	names := make([]string, 0, len(stages))
	for name := range stages {
		names = append(names, name)
	}
	sort.Strings(names)
	seen := make(map[string]struct{})
	result := make([]dynamic.Interface, 0, len(stages))
	for _, name := range names {
		var stage paprikav1.Stage
		if err := r.client.Get(ctx, types.NamespacedName{Namespace: release.Namespace, Name: name}, &stage); err != nil {
			return nil, fmt.Errorf("get stage %s/%s for resource cleanup: %w", release.Namespace, name, err)
		}
		if agentTargetedStage(ctx, r.client, &stage.Spec.Cluster, release.Namespace) {
			// The agent apply transport has no delete path, so there is nothing to
			// collect and no client to collect it with. Refusing here blocks the
			// finalizer forever and makes the release impossible to delete, which is
			// strictly worse than leaving the workloads behind: the stage owns them
			// natively, and the next apply converges them.
			logf.FromContext(ctx).Info("Release cleanup left resources in place: the stage's apply transport has no delete path",
				"release", release.Name, "namespace", release.Namespace, "stage", name,
				"cluster", stage.Spec.Cluster.Name)
			continue
		}
		cluster, err := r.resolveClusterRef(ctx, &stage.Spec.Cluster, release.Namespace)
		if err != nil {
			return nil, fmt.Errorf("resolve stage %s cleanup cluster: %w", name, err)
		}
		key := "in-cluster"
		if cluster.KubeconfigSecret != "" {
			key = "direct:" + clusterCredentialNamespace(&cluster, release.Namespace) + "/" + cluster.KubeconfigSecret
		} else if cluster.Mode == paprikav1.ClusterModeAgent || cluster.AgentAddress != "" {
			key = "agent:" + cluster.AgentAddress + ":" + cluster.Namespace + "/" + cluster.Name
		}
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		target, err := r.dynamicClientForResolvedCluster(ctx, &cluster, release.Namespace, "resource cleanup")
		if err != nil {
			return nil, fmt.Errorf("stage %s cleanup target: %w", name, err)
		}
		seen[key] = struct{}{}
		result = append(result, target)
	}
	return result, nil
}

// agentTargetedStage reports whether a stage deploys through a transport with
// no resource-deletion path: an explicit agent address, an agent-mode ref, or a
// registration whose mode is agent. A lookup failure reports false so the
// normal resolution path raises the real error instead of masking it.
func agentTargetedStage(ctx context.Context, reader client.Reader, ref *paprikav1.ClusterRef, defaultNs string) bool {
	if ref.AgentAddress != "" || ref.Mode == paprikav1.ClusterModeAgent {
		return true
	}
	if ref.Name == "" {
		return false
	}
	ns := ref.Namespace
	if ns == "" {
		ns = defaultNs
	}
	var cluster clustersv1alpha1.Cluster
	if err := reader.Get(ctx, types.NamespacedName{Namespace: ns, Name: ref.Name}, &cluster); err != nil {
		return false
	}
	return cluster.Spec.Mode == clustersv1alpha1.ClusterModeAgent
}

func propagationPolicy(opts *paprikav1.SyncOptions) *metav1.DeletionPropagation {
	if opts == nil || opts.PrunePropagationPolicy == "" {
		return nil
	}
	switch opts.PrunePropagationPolicy {
	case "Foreground":
		prop := metav1.DeletePropagationForeground
		return &prop
	case "Background":
		prop := metav1.DeletePropagationBackground
		return &prop
	case "Orphan":
		prop := metav1.DeletePropagationOrphan
		return &prop
	}
	return nil
}

// cleanupScope names one resource type and the namespaces the release applied
// objects of that type to.
type cleanupScope struct {
	gvr        schema.GroupVersionResource
	namespaces []string
}

// cleanupScopesFromSnapshot reads the rendered manifests the release applied
// and returns, for each namespaced resource type, the namespaces it was applied
// to. An object without metadata.namespace was applied to the release
// namespace. The bool is false when no snapshot exists, so the caller can fall
// back. Any other read error is returned: cleaning up from a guess after a
// transient error would leave applied objects behind.
func (r *ReleaseReconciler) cleanupScopesFromSnapshot(ctx context.Context, release *paprikav1.Release) ([]cleanupScope, bool, error) {
	cmName := release.Status.RenderedManifestSnapshot
	if cmName == "" {
		return nil, false, nil
	}
	var cm corev1.ConfigMap
	if err := r.client.Get(ctx, types.NamespacedName{Name: cmName, Namespace: release.Namespace}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("get manifest snapshot %s/%s: %w", release.Namespace, cmName, err)
	}
	manifests, ok := cm.Data["manifests.yaml"]
	if !ok {
		return nil, false, nil
	}

	seen := map[schema.GroupVersionResource]map[string]struct{}{}
	var order []schema.GroupVersionResource
	for _, doc := range engine.SplitYAMLDocuments([]byte(manifests)) {
		obj, ok := r.parseManifest(doc)
		if !ok {
			continue
		}
		kind, ok := obj["kind"].(string)
		if !ok {
			return nil, false, errors.New("manifest kind is not a string")
		}
		apiVersion, ok := obj["apiVersion"].(string)
		if !ok {
			return nil, false, errors.New("manifest apiVersion is not a string")
		}
		if isClusterScopedKind(kind) {
			// Cluster-scoped objects are never listed in a namespace.
			continue
		}
		group, version := parseAPIVersion(apiVersion)
		gvr, err := r.gvrFromKind(kind, group, version)
		if err != nil {
			continue
		}
		ns := release.Namespace
		if md, ok := obj["metadata"].(map[string]interface{}); ok {
			if n, ok := md["namespace"].(string); ok && n != "" {
				ns = n
			}
		}
		if seen[gvr] == nil {
			seen[gvr] = map[string]struct{}{}
			order = append(order, gvr)
		}
		seen[gvr][ns] = struct{}{}
	}

	out := make([]cleanupScope, 0, len(order))
	for _, gvr := range order {
		namespaces := make([]string, 0, len(seen[gvr]))
		for ns := range seen[gvr] {
			namespaces = append(namespaces, ns)
		}
		sort.Strings(namespaces)
		out = append(out, cleanupScope{gvr: gvr, namespaces: namespaces})
	}
	if len(out) == 0 {
		return nil, false, nil
	}
	return out, true, nil
}

func (r *ReleaseReconciler) applyTrafficWeight(ctx context.Context, stage *paprikav1.Stage, release *paprikav1.Release, weight int, log logr.Logger, result *string) error {
	router, routerErr := r.routerForStage(ctx, stage, release)
	if routerErr != nil {
		log.Error(routerErr, "Failed to create traffic router")
		*result = resultError
		return routerErr
	}
	if router == nil {
		return nil
	}
	if weight > 100 {
		return fmt.Errorf("canary weight exceeds 100: %d", weight)
	}
	if err := router.SetWeight(ctx, int32(weight)); err != nil { //nolint:gosec // validated weight <= 100 above
		log.Error(err, "Failed to set traffic weight", "weight", weight)
		*result = resultError
		return fmt.Errorf("setting traffic weight: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) reconcileCanary(ctx context.Context, release *paprikav1.Release, _ time.Time, result *string) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var stage paprikav1.Stage
	if err := r.client.Get(ctx, types.NamespacedName{Name: release.Spec.Target, Namespace: release.Namespace}, &stage); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to fetch stage: %w", err)
	}

	if !r.hasCanarySteps(&stage) {
		return r.transitionToVerifying(ctx, release, result)
	}
	canaryCfg := stage.Spec.Canary

	stepIdx := release.Status.CanaryStepIndex
	if stepIdx >= len(canaryCfg.Steps) {
		return r.handleCanaryPromotion(ctx, release, &stage, result)
	}

	if requeue, ok := r.checkCanaryThrottle(log, release, canaryCfg, stepIdx); ok {
		return requeue, nil
	}

	// Workload readiness gate: do not advance to the next step until the
	// workloads applied at the previous step have converged on the target
	// cluster. Waiting reconciles requeue WITHOUT touching CanaryStepIndex or
	// CanaryStepStartedAt; exceeding the progress deadline fails the release.
	if res, blocked, err := r.gateCanaryAdvance(ctx, release, &stage, canaryCfg, result); blocked || err != nil {
		return res, err
	}

	currentWeight := canaryCfg.Steps[stepIdx]
	log.Info("Canary step", "release", release.Name, "step", stepIdx, "weight", currentWeight)
	metrics.CanaryStepTotal.WithLabelValues(release.Name, release.Namespace, stage.Name).Inc()
	metrics.CanaryWeightGauge.WithLabelValues(release.Name, release.Namespace, stage.Name).Set(float64(currentWeight))

	return r.advanceCanaryStep(ctx, release, &stage, canaryCfg, stepIdx, currentWeight, log, result)
}

func (r *ReleaseReconciler) advanceCanaryStep(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, canaryCfg *paprikav1.CanaryConfig, stepIdx, currentWeight int, log logr.Logger, result *string) (ctrl.Result, error) {
	// Analysis evaluates the state produced by the previously applied step.
	// At stepIdx 0 nothing has been applied yet — there are no canary pods or
	// traffic to measure — so checks like podMetrics would fail spuriously on
	// an empty selector rather than measuring real canary health.
	if stepIdx > 0 {
		if stop, analysisErr := r.runCanaryAnalysisForStage(ctx, release, stage, canaryCfg, result, log); analysisErr != nil {
			return ctrl.Result{}, analysisErr
		} else if stop {
			return ctrl.Result{}, nil
		}
	}

	if err := r.applyCanaryWeight(ctx, release, stage, currentWeight); err != nil {
		log.Error(err, "Failed to apply canary weight")
		*result = resultError
		return ctrl.Result{}, err
	}

	if err := r.applyTrafficWeight(ctx, stage, release, currentWeight, log, result); err != nil {
		return ctrl.Result{}, err
	}

	release.Status.CanaryWeight = currentWeight
	release.Status.CanaryStepIndex = stepIdx + 1
	now := metav1.NewTime(r.now())
	release.Status.CanaryStepStartedAt = &now

	// Persist the step advance BEFORE any promotion attempt: the promotion
	// readiness gate may requeue without another status write, and the
	// progress deadline is anchored on the persisted CanaryStepStartedAt.
	if err := r.patchReleaseStatus(ctx, release, release.Status.Phase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to update canary status: %w", err)
	}

	if r.canPromoteCanary(stepIdx, canaryCfg.Steps, currentWeight) {
		return r.handleCanaryPromotion(ctx, release, stage, result)
	}

	return ctrl.Result{RequeueAfter: r.getCanaryInterval(canaryCfg)}, nil
}

func (r *ReleaseReconciler) now() time.Time {
	if r.Clock != nil {
		return r.Clock.Now()
	}
	return time.Now()
}

func (r *ReleaseReconciler) checkCanaryThrottle(log logr.Logger, release *paprikav1.Release, canaryCfg *paprikav1.CanaryConfig, stepIdx int) (ctrl.Result, bool) {
	if stepIdx <= 0 || release.Status.CanaryStepStartedAt == nil {
		return ctrl.Result{}, false
	}
	interval := r.getCanaryInterval(canaryCfg)
	nextStepAt := release.Status.CanaryStepStartedAt.Add(time.Duration(stepIdx) * interval)
	if r.now().Before(nextStepAt) {
		log.Info("Waiting for canary interval", "release", release.Name, "step", stepIdx, "nextAt", nextStepAt)
		return ctrl.Result{RequeueAfter: nextStepAt.Sub(r.now())}, true
	}
	return ctrl.Result{}, false
}

func (r *ReleaseReconciler) canPromoteCanary(stepIdx int, steps []int, currentWeight int) bool {
	return stepIdx+1 >= len(steps) || currentWeight >= 100
}

func (r *ReleaseReconciler) routerForStage(ctx context.Context, stage *paprikav1.Stage, release *paprikav1.Release) (traffic.WeightRouter, error) {
	if stage.Spec.TrafficRouter == nil {
		return nil, nil
	}
	stableSvc := ""
	canarySvc := ""
	if stage.Spec.TrafficRouter.Provider == traffic.ProviderGatewayAPI && stage.Spec.TrafficRouter.GatewayAPI != nil {
		stableSvc = stage.Spec.TrafficRouter.GatewayAPI.StableService
		canarySvc = stage.Spec.TrafficRouter.GatewayAPI.CanaryService
	} else if stage.Spec.TrafficRouter.Provider == traffic.ProviderIstio && stage.Spec.TrafficRouter.Istio != nil {
		stableSvc = stage.Spec.TrafficRouter.Istio.StableService
		canarySvc = stage.Spec.TrafficRouter.Istio.CanaryService
	}
	if stableSvc == "" {
		stableSvc = release.Name + "-stable"
	}
	if canarySvc == "" {
		canarySvc = release.Name + "-canary"
	}
	targetClient, err := r.dynamicClientForStage(ctx, stage, release.Namespace, "traffic routing")
	if err != nil {
		return nil, fmt.Errorf("resolve traffic routing target: %w", err)
	}
	routerObj, err := r.TrafficRouterFactory(stage.Spec.TrafficRouter, targetClient, stableSvc, canarySvc, release.Namespace)
	if err != nil {
		return nil, fmt.Errorf("creating traffic router: %w", err)
	}
	return routerObj, nil
}

func (r *ReleaseReconciler) runCanaryAnalysis(ctx context.Context, release *paprikav1.Release, canaryCfg *paprikav1.CanaryConfig, result *string, log logr.Logger) (bool, error) {
	if canaryCfg.Analysis == nil || len(canaryCfg.Analysis.Checks) == 0 {
		return false, nil
	}

	if r.Analyzer == nil {
		return false, errors.New("analysis checks configured but no analyzer is available")
	}
	results := r.Analyzer.RunChecks(ctx, release.Namespace, canaryCfg.Analysis.Checks)

	var failedChecks []string
	advisory := 0
	for _, chkResult := range results {
		// Results arrive in goroutine completion order — use the type stamped
		// on the result, not the check index, for metric labels.
		resultLabel := "failed"
		if chkResult.Passed {
			resultLabel = "passed"
		}
		metrics.AnalysisCheckTotal.WithLabelValues(release.Name, release.Namespace, chkResult.Type, resultLabel).Inc()
		if chkResult.Passed {
			log.Info("PDV check passed", "message", chkResult.Message)
			continue
		}
		if chkResult.Evidence != nil && chkResult.Evidence.DryRun {
			log.Info("PDV dry-run check failed", "message", chkResult.Message)
			advisory++
			continue
		}
		log.Info("PDV check failed", "message", chkResult.Message)
		failedChecks = append(failedChecks, fmt.Sprintf("%s: %s", chkResult.Name, chkResult.Message))
	}

	// Surface the run on the Release itself — results were previously only
	// visible in metrics/logs, leaving operators blind after the fact.
	summary := fmt.Sprintf("%d/%d checks passed", len(results)-len(failedChecks)-advisory, len(results))
	if advisory > 0 {
		summary += fmt.Sprintf("; %d dry-run failed", advisory)
	}
	if len(failedChecks) > 0 {
		summary += "; failed: " + strings.Join(failedChecks, "; ")
	}
	meta.SetStatusCondition(&release.Status.Conditions, metav1.Condition{
		Type:               "CanaryAnalysis",
		Status:             metav1.ConditionTrue,
		Reason:             "ChecksEvaluated",
		Message:            summary,
		LastTransitionTime: metav1.NewTime(r.now()),
	})
	if r.EventRecorder != nil {
		eventType := corev1.EventTypeNormal
		if len(failedChecks) > 0 {
			eventType = corev1.EventTypeWarning
		}
		r.EventRecorder.Eventf(release, eventType, "CanaryAnalysis", "%s", summary)
	}

	if len(failedChecks) > 0 {
		return true, r.failCanaryAnalysis(ctx, release, canaryCfg.Analysis.RollbackOnFail, failedChecks[0], result)
	}
	return false, nil
}

// failCanaryAnalysis stops a canary whose checks failed. The release is Failed
// either way, so no further step is applied and traffic stays where the last
// one put it. With restore set, the next reconcile also puts the previous
// release back, as OnFailure=rollback does.
func (r *ReleaseReconciler) failCanaryAnalysis(ctx context.Context, release *paprikav1.Release, restore bool, message string, result *string) error {
	log := logf.FromContext(ctx)
	// A release that belongs to no application has no earlier one to go back to.
	restore = restore && release.Labels[engine.ApplicationNameLabelKey] != ""
	log.Info("Stopping canary: analysis failed", "release", release.Name, "restorePrevious", restore)
	oldPhase := release.Status.Phase
	release.Status.Phase = paprikav1.ReleaseFailed
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Failed").Inc()
	if restore {
		// Recorded on the release rather than read from the stage later, so the
		// restore survives a restart and a stage edited in the meantime.
		meta.SetStatusCondition(&release.Status.Conditions, metav1.Condition{
			Type:               rollbackRequestedCondition,
			Status:             metav1.ConditionTrue,
			LastTransitionTime: metav1.NewTime(r.now()),
			Reason:             "AnalysisFailed",
			Message:            "canary.analysis.rollbackOnFail is on",
		})
	}
	release.Status.Conditions = append(release.Status.Conditions, metav1.Condition{
		Type:               "CanaryFailed",
		Status:             metav1.ConditionTrue,
		LastTransitionTime: metav1.Now(),
		Reason:             "AnalysisFailed",
		Message:            message,
	})
	if len(release.Status.PromotionHistory) > 0 {
		release.Status.PromotionHistory[len(release.Status.PromotionHistory)-1].Result = "CanaryFailed"
	}
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return fmt.Errorf("failed to set release failed: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) handleCanaryPromotion(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, result *string) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// Workload readiness gate: never promote to Verifying/Complete while the
	// final canary step's workloads have not converged. An unpullable image or
	// crash-looping rollout blocks here until the progress deadline fails the
	// release (and OnFailure=rollback restores the previous good release).
	if res, blocked, err := r.gateCanaryAdvance(ctx, release, stage, stage.Spec.Canary, result); blocked || err != nil {
		return res, err
	}

	oldPhase := release.Status.Phase
	if err := r.promoteCanary(ctx, release, stage); err != nil {
		if errors.Is(err, errConftestBlocked) {
			// Conftest gate blocked canary promotion (fail-closed). The gate has already
			// recorded the ConftestPassed=False condition and patched status; leave the
			// release non-terminal so the next reconcile re-evaluates after the policy/
			// manifest is fixed. Mirrors handlePromotingPhase's retryable-block handling.
			log.Info("Canary promotion blocked by conftest gate; requeuing", "release", release.Name, "err", err)
			return ctrl.Result{RequeueAfter: conftestBlockedRequeueInterval}, nil
		}
		log.Error(err, "Failed to promote canary to stable")
		release.Status.Phase = paprikav1.ReleaseFailed
		metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Failed").Inc()
		release.Status.Conditions = append(release.Status.Conditions, metav1.Condition{
			Type:               "CanaryPromotionFailed",
			Status:             metav1.ConditionTrue,
			LastTransitionTime: metav1.Now(),
			Reason:             "PromotionFailed",
			Message:            fmt.Sprintf("Canary promotion failed: %v", err),
		})
		if updateErr := r.patchReleaseStatus(ctx, release, oldPhase); updateErr != nil {
			*result = resultError
			return ctrl.Result{}, fmt.Errorf("failed to set release failed: %w", updateErr)
		}
		return ctrl.Result{}, nil
	}
	release.Status.Phase = paprikav1.ReleaseVerifying
	metrics.ReleasePhaseTotal.WithLabelValues(release.Name, release.Namespace, "Verifying").Inc()
	release.Status.CanaryWeight = 100
	metrics.CanaryWeightGauge.WithLabelValues(release.Name, release.Namespace, stage.Name).Set(100)
	if err := r.patchReleaseStatus(ctx, release, oldPhase); err != nil {
		*result = resultError
		return ctrl.Result{}, fmt.Errorf("failed to transition to verifying: %w", err)
	}
	return ctrl.Result{RequeueAfter: 5 * time.Millisecond}, nil
}

//nolint:cyclop // canary weight rendering + governance + apply.
func (r *ReleaseReconciler) applyCanaryWeight(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage, weight int) error {
	log := logf.FromContext(ctx)

	templates, err := r.fetchStageTemplates(ctx, release, stage)
	if err != nil {
		return err
	}

	params := map[string]string{
		"release-name": release.Name,
	}
	if release.Spec.From != "" {
		params["from"] = release.Spec.From
	}
	for k, v := range release.Spec.Parameters {
		params[k] = v
	}
	params["features.canary.enabled"] = "true"
	params["canaryWeight"] = strconv.Itoa(weight)

	manifests, err := r.TemplateRenderer.RenderAll(ctx, templates, params)
	if err != nil {
		return fmt.Errorf("canary template rendering failed: %w", err)
	}

	manifestObjects, err := parseManifests(manifests)
	if err != nil {
		return fmt.Errorf("parse manifests: %w", err)
	}
	normalizeManifestNamespaces(manifestObjects, release.Namespace)
	app, err := r.runGovernanceGate(ctx, release, manifestObjects)
	if err != nil {
		return fmt.Errorf("run governance gate: %w", err)
	}
	if gateErr := r.runConftestGate(ctx, release, app, manifestObjects); gateErr != nil {
		return fmt.Errorf("run conftest gate: %w", gateErr)
	}
	project := app.Spec.Project
	if project == "" {
		project = defaultProjectName
	}

	snapshotName := fmt.Sprintf("%s-canary-%d", stage.Name, weight)
	if storeErr := r.storeManifestSnapshot(ctx, release, stage, snapshotName, project, manifests); storeErr != nil {
		return fmt.Errorf("failed to store canary manifest snapshot: %w", storeErr)
	}

	policies, policyErr := r.policiesForStage(ctx, stage, release.Namespace)
	if policyErr != nil {
		return policyErr
	}
	resolvedCluster, err := r.resolveClusterRef(ctx, &stage.Spec.Cluster, release.Namespace)
	if err != nil {
		return fmt.Errorf("failed to resolve cluster ref: %w", err)
	}
	appName := release.Labels["app.paprika.io/name"]
	if err := r.applyManifestsForCluster(ctx, release.Namespace, &resolvedCluster, appName, release.Name, manifests, release.Spec.SyncOptions, nil, policies); err != nil {
		return fmt.Errorf("failed to apply canary manifests: %w", err)
	}

	log.Info("Applied canary manifests", "stage", stage.Name, "weight", weight)
	return nil
}

//nolint:cyclop // canary promotion rendering + governance + apply + cleanup.
func (r *ReleaseReconciler) promoteCanary(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage) error {
	log := logf.FromContext(ctx)

	templates, err := r.fetchStageTemplates(ctx, release, stage)
	if err != nil {
		return fmt.Errorf("fetch stage templates: %w", err)
	}

	manifests, err := r.TemplateRenderer.RenderAll(ctx, templates, r.promotionParams(release))
	if err != nil {
		return fmt.Errorf("canary promotion template rendering failed: %w", err)
	}

	manifestObjects, err := parseManifests(manifests)
	if err != nil {
		return fmt.Errorf("parse manifests: %w", err)
	}
	normalizeManifestNamespaces(manifestObjects, release.Namespace)
	app, err := r.runGovernanceGate(ctx, release, manifestObjects)
	if err != nil {
		return fmt.Errorf("run governance gate: %w", err)
	}
	if gateErr := r.runConftestGate(ctx, release, app, manifestObjects); gateErr != nil {
		return fmt.Errorf("run conftest gate: %w", gateErr)
	}
	project := app.Spec.Project
	if project == "" {
		project = defaultProjectName
	}

	snapshotName := stage.Name + "-manifest-snapshot"
	if storeErr := r.storeManifestSnapshot(ctx, release, stage, snapshotName, project, manifests); storeErr != nil {
		return fmt.Errorf("failed to store promoted manifest snapshot: %w", storeErr)
	}

	policies, policyErr := r.policiesForStage(ctx, stage, release.Namespace)
	if policyErr != nil {
		return policyErr
	}
	resolvedCluster, err := r.resolveClusterRef(ctx, &stage.Spec.Cluster, release.Namespace)
	if err != nil {
		return fmt.Errorf("failed to resolve cluster ref: %w", err)
	}
	appName := release.Labels["app.paprika.io/name"]
	if err := r.applyManifestsForCluster(ctx, release.Namespace, &resolvedCluster, appName, release.Name, manifests, release.Spec.SyncOptions, nil, policies); err != nil {
		return fmt.Errorf("failed to apply promoted manifests: %w", err)
	}

	if err := r.removeCanaryRoutes(ctx, stage, release, log); err != nil {
		return fmt.Errorf("remove canary routes: %w", err)
	}

	if err := r.cleanupCanaryResources(ctx, release.Namespace); err != nil {
		log.Error(err, "Failed to clean up some canary resources")
	}

	log.Info("Promoted canary to stable, cleaned up canary resources", "stage", stage.Name)
	return nil
}

func (r *ReleaseReconciler) fetchStageTemplates(ctx context.Context, release *paprikav1.Release, stage *paprikav1.Stage) ([]paprikav1.Template, error) {
	var templates []paprikav1.Template
	for _, tmplName := range stage.Spec.Templates {
		var tmpl paprikav1.Template
		if err := r.client.Get(ctx, types.NamespacedName{Name: tmplName, Namespace: release.Namespace}, &tmpl); err != nil {
			return nil, fmt.Errorf("failed to fetch template %q: %w", tmplName, err)
		}
		stampTemplateSourceIdentity(&tmpl, release.Annotations[sourceHashAnnotation], release.Annotations[sourceRevisionAnnotation])
		templates = append(templates, tmpl)
	}
	return templates, nil
}

func stampTemplateSourceIdentity(tmpl *paprikav1.Template, hash, revision string) {
	if hash != "" {
		tmpl.Status.SourceHash = hash
	}
	if revision != "" {
		tmpl.Status.SourceRevision = revision
		if tmpl.Spec.Type == paprikav1.SourceTypeGit && tmpl.Spec.Git != nil {
			tmpl.Spec.Git.Revision = revision
		}
	}
}

func (r *ReleaseReconciler) promotionParams(release *paprikav1.Release) map[string]string {
	params := map[string]string{
		"release-name": release.Name,
	}
	if release.Spec.From != "" {
		params["from"] = release.Spec.From
	}
	for k, v := range release.Spec.Parameters {
		params[k] = v
	}
	params["canaryWeight"] = "0"
	return params
}

func (r *ReleaseReconciler) removeCanaryRoutes(ctx context.Context, stage *paprikav1.Stage, release *paprikav1.Release, log logr.Logger) error {
	router, routerErr := r.routerForStage(ctx, stage, release)
	if routerErr != nil {
		log.Error(routerErr, "Failed to create traffic router for cleanup")
		return nil
	}
	if router == nil {
		return nil
	}
	if err := router.RemoveCanary(ctx); err != nil {
		log.Error(err, "Failed to remove canary routes")
		return fmt.Errorf("failed to remove canary routes: %w", err)
	}
	return nil
}

func (r *ReleaseReconciler) cleanupCanaryResources(ctx context.Context, namespace string) error {
	dynClient, err := dynamic.NewForConfig(r.RestConfig)
	if err != nil {
		return fmt.Errorf("failed to create dynamic client: %w", err)
	}

	log := logf.FromContext(ctx)
	var errs []error

	deployGVR := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	svcGVR := schema.GroupVersionResource{Group: "", Version: "v1", Resource: "services"}
	ingressGVR := schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}

	for _, gvr := range []schema.GroupVersionResource{deployGVR, svcGVR, ingressGVR} {
		resources, err := dynClient.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: "track=canary",
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to list canary %s: %w", gvr.Resource, err))
			continue
		}
		for _, item := range resources.Items {
			log.Info("Deleting canary resource", "kind", gvr.Resource, "name", item.GetName())
			if err := dynClient.Resource(gvr).Namespace(namespace).Delete(ctx, item.GetName(), metav1.DeleteOptions{}); err != nil {
				errs = append(errs, fmt.Errorf("failed to delete canary %s/%s: %w", gvr.Resource, item.GetName(), err))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("errors during canary cleanup: %w", errors.Join(errs...))
	}
	return nil
}

func (r *ReleaseReconciler) effectiveApprovalGates(app *paprikav1.Application, stage *paprikav1.Stage) []*gates.ApprovalGate {
	target := stage.Spec.Name
	var out []*gates.ApprovalGate
	if app != nil {
		for i := range app.Spec.ApprovalGates {
			g := &app.Spec.ApprovalGates[i]
			if !g.Required {
				continue
			}
			if g.Stage != "" && g.Stage != target {
				continue
			}
			out = append(out, convertApprovalGate(g))
		}
	}
	for i := range stage.Spec.ApprovalGates {
		g := &stage.Spec.ApprovalGates[i]
		if !g.Required {
			continue
		}
		out = append(out, convertApprovalGate(g))
	}
	return out
}

//nolint:unused // will be consumed by promotion flow in Chunk 3 continuation.
func convertApprovalGate(g *paprikav1.ApprovalGate) *gates.ApprovalGate {
	return &gates.ApprovalGate{
		Name:            g.Name,
		Stage:           g.Stage,
		Type:            g.Type,
		Required:        g.Required,
		URL:             g.URL,
		Method:          g.Method,
		Headers:         g.Headers,
		Body:            g.Body,
		SuccessStatus:   g.SuccessStatus,
		SlackWebhookURL: g.SlackWebhookURL,
		SlackChannel:    g.SlackChannel,
	}
}

//nolint:unused // will be consumed by promotion flow in Chunk 3 continuation.
func (r *ReleaseReconciler) findGateStatus(app *paprikav1.Application, name string) *paprikav1.GateStatus {
	for i := range app.Status.Gates {
		if app.Status.Gates[i].Name == name {
			return &app.Status.Gates[i]
		}
	}
	return nil
}

//nolint:unused // will be consumed by promotion flow in Chunk 3 continuation.
func (r *ReleaseReconciler) syncApplicationGateStatus(ctx context.Context, app *paprikav1.Application, statuses []paprikav1.GateStatus) error {
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var fresh paprikav1.Application
		if err := r.client.Get(ctx, types.NamespacedName{Name: app.Name, Namespace: app.Namespace}, &fresh); err != nil {
			return fmt.Errorf("fetch application for gate sync: %w", err)
		}
		fresh.Status.Gates = statuses
		if err := r.client.Status().Update(ctx, &fresh); err != nil {
			return fmt.Errorf("update application gate status: %w", err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("sync application gate status: %w", err)
	}
	return nil
}

//nolint:unused // will be consumed by promotion flow in Chunk 3 continuation.
func (r *ReleaseReconciler) checkApprovalGates(ctx context.Context, release *paprikav1.Release) (approved, rejected bool, err error) {
	log := logf.FromContext(ctx)
	app, err := r.resolveOwningApplication(ctx, release)
	if err != nil {
		if !errors.Is(err, errNoApplicationOwner) {
			return false, false, fmt.Errorf("resolve owning application: %w", err)
		}
		// Standalone Release: no Application owner means only stage-level
		// approval gates can apply, and there is no app status to sync.
		app = nil
	}
	stage, err := r.fetchStage(ctx, release)
	if err != nil {
		return false, false, fmt.Errorf("fetch stage: %w", err)
	}

	gateList := r.effectiveApprovalGates(app, stage)
	if len(gateList) == 0 {
		return true, false, nil
	}

	payload := &gates.ApprovalGatePayload{
		Namespace: release.Namespace,
		Release:   release.Name,
		Stage:     stage.Spec.Name,
	}
	if app != nil {
		payload.Application = app.Name
	}

	statuses := make([]paprikav1.GateStatus, 0, len(gateList))
	anyPending := false
	anyRejected := false

	for _, g := range gateList {
		var current *paprikav1.GateStatus
		if app != nil {
			current = r.findGateStatus(app, g.Name)
		}
		currentStatus := ""
		if current != nil {
			currentStatus = current.Status
		}
		result := r.ApprovalGateEvaluator.Evaluate(ctx, g, payload, currentStatus)
		status := paprikav1.GateStatus{
			Name:   g.Name,
			Stage:  g.Stage,
			Type:   g.Type,
			Status: result.Status,
		}
		if result.Status == paprikav1.GateStatusApproved {
			status.ApprovedBy = result.ApprovedBy
		} else {
			status.Message = result.Message
		}
		statuses = append(statuses, status)
		if result.Status == paprikav1.GateStatusPending {
			anyPending = true
		}
		if result.Status == paprikav1.GateStatusRejected {
			anyRejected = true
		}
		log.Info("Evaluated approval gate", "gate", g.Name, "type", g.Type, "status", result.Status)
	}

	if app != nil {
		if err := r.syncApplicationGateStatus(ctx, app, statuses); err != nil {
			return false, false, fmt.Errorf("sync gate status: %w", err)
		}
	}

	if anyRejected {
		return false, true, nil
	}
	if anyPending {
		return false, false, nil
	}
	return true, false, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *ReleaseReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.client = mgr.GetClient()
	r.apiReader = mgr.GetAPIReader()
	if err := ctrl.NewControllerManagedBy(mgr).
		For(&paprikav1.Release{}).
		Owns(&corev1.ConfigMap{}, builder.OnlyMetadata).
		WithOptions(controller.Options{MaxConcurrentReconciles: maxConcurrentOr(r.MaxConcurrentWorkers, 5)}).
		Named("release").
		Complete(r); err != nil {
		return fmt.Errorf("unable to create release controller: %w", err)
	}
	return nil
}
