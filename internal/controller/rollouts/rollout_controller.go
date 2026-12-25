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

package controller

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/go-logr/logr"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/observability"
	"github.com/benebsworth/paprika/internal/rollout"
	"github.com/benebsworth/paprika/internal/rollout/core"
	"github.com/benebsworth/paprika/internal/rollout/hash"
	"github.com/benebsworth/paprika/internal/traffic"
)

const (
	rolloutFinalizer       = "rollouts.paprika.io/finalizer"
	progressingCondition   = "RolloutProgressing"
	defaultServicePortName = "http"
	// canaryPromoteRequeue is how soon a canary that is being taken to everyone
	// looks again at whether its new stable pods are ready.
	canaryPromoteRequeue = 2 * time.Second
)

// TrafficRouter is the composed interface this controller needs from a traffic
// provider. It is defined on the consumer side so callers depend on the
// fine-grained role interfaces exported by the traffic package rather than a
// single producer-side composed interface.
type TrafficRouter interface {
	traffic.WeightRouter
	traffic.HeaderRouter
	traffic.MirrorRouter
	traffic.Provider
}

// abTestRouter is the smallest interface needed for A/B test traffic
// configuration.
type abTestRouter interface {
	traffic.HeaderRouter
	traffic.Provider
}

// mirrorRouter is the smallest interface needed for mirror traffic
// configuration.
type mirrorRouter interface {
	traffic.MirrorRouter
	traffic.Provider
}

// RolloutReconciler reconciles Rollout resources.
// ClusterClientManager resolves a registered cluster's connection. It is the
// same pool the release controller uses, narrowed to the two calls a rollout
// needs.
type ClusterClientManager interface {
	GetRestConfig(ctx context.Context, secretName, namespace string) (*rest.Config, error)
}

// RolloutStreamGuardian is the optional closed-loop streaming canary judge
// (backed by internal/stream.Engine) that auto-pins active rollouts for live
// pod log tailing + 5s telemetry and returns sub-second canary-vs-stable verdicts.
type RolloutStreamGuardian interface {
	EnsureRolloutWatch(cluster, namespace, rolloutName, application, stableSelector, canarySelector, revision string)
	EvaluateRolloutVerdict(cluster, namespace, rolloutName string) (verdict, reason, capsuleID string)
	CompleteRolloutWatch(cluster, namespace, rolloutName string)
}

type RolloutReconciler struct {
	Client        client.Client
	Scheme        *runtime.Scheme
	DynamicClient dynamic.Interface
	// ClusterMgr resolves registered clusters for rollouts that name one.
	ClusterMgr ClusterClientManager
	// TargetClient and TargetDynamic are the per-reconcile copies pointing at
	// the rollout's own cluster. They stay unset on the shared reconciler so two
	// concurrent rollouts cannot see each other's connections.
	TargetClient   client.Client
	TargetDynamic  dynamic.Interface
	Analyzer       *analysis.CELAnalyzer
	EventRecorder  record.EventRecorder
	EventBroker    *events.Broker
	StreamGuardian RolloutStreamGuardian
	Clock          clock.Clock
}

// +kubebuilder:rbac:groups=rollouts.paprika.io,resources=rollouts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rollouts.paprika.io,resources=rollouts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=rollouts.paprika.io,resources=rollouts/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=replicasets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=networking.istio.io,resources=virtualservices,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;update;patch

func (r *RolloutReconciler) patchStatusOrLog(ctx context.Context, ro *rolloutsv1alpha1.Rollout, log logr.Logger) {
	if err := r.patchStatus(ctx, ro); err != nil {
		log.Error(err, "Failed to patch rollout status")
	}
}

func (r *RolloutReconciler) failRollout(ctx context.Context, ro *rolloutsv1alpha1.Rollout, err error, log logr.Logger) {
	ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseFailed
	ro.Status.Message = err.Error()
	r.patchStatusOrLog(ctx, ro, log)
}

func (r *RolloutReconciler) publishRolloutEvent(ctx context.Context, ro *rolloutsv1alpha1.Rollout) {
	if r.EventBroker == nil || ro.Status.Phase == "" {
		return
	}
	evt, err := events.NewEvent(events.TypeRollout, events.EventPayload{
		ResourceType: events.TypeRollout,
		Name:         ro.Name,
		Namespace:    ro.Namespace,
		Phase:        string(ro.Status.Phase),
		Reason:       "",
		Message:      ro.Status.Message,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
	}, nil)
	if err != nil {
		logf.FromContext(ctx).Error(err, "Failed to create rollout event", "rollout", ro.Name)
		return
	}
	r.EventBroker.Publish(ctx, events.TopicDashboard, evt)
}

// Reconcile handles Rollout reconciliation.
func (r *RolloutReconciler) Reconcile(ctx context.Context, req ctrl.Request) (_ ctrl.Result, spanErr error) {
	ctx, endSpan := observability.ReconcileSpan(ctx, "Rollout", req)
	defer func() { endSpan(spanErr) }()

	log := logf.FromContext(ctx)

	var ro rolloutsv1alpha1.Rollout
	if err := r.Client.Get(ctx, req.NamespacedName, &ro); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Everything below acts on the cluster the workload lives in. Resolving it
	// here keeps the rest of the controller unchanged: the scoped copy carries
	// the target clients, and the workload helpers read them.
	scoped, err := r.forTarget(ctx, &ro)
	if err != nil {
		// Acting on the control plane's cluster instead would report a rollout
		// that succeeded while the real workload never moved.
		ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseFailed
		ro.Status.Message = err.Error()
		r.patchStatusOrLog(ctx, &ro, log)
		return ctrl.Result{}, nil
	}
	return scoped.reconcileLoaded(ctx, &ro)
}

func (r *RolloutReconciler) reconcileLoaded(ctx context.Context, loaded *rolloutsv1alpha1.Rollout) (_ ctrl.Result, spanErr error) {
	log := logf.FromContext(ctx)
	ro := *loaded

	if !controllerutil.ContainsFinalizer(&ro, rolloutFinalizer) {
		controllerutil.AddFinalizer(&ro, rolloutFinalizer)
		if err := r.Client.Update(ctx, &ro); err != nil {
			return ctrl.Result{}, fmt.Errorf("adding rollout finalizer: %w", err)
		}
		return ctrl.Result{Requeue: true}, nil
	}

	if !ro.DeletionTimestamp.IsZero() {
		if r.StreamGuardian != nil {
			r.StreamGuardian.CompleteRolloutWatch(rolloutClusterName(&ro), ro.Namespace, ro.Name)
		}
		return r.handleDeletion(ctx, &ro)
	}

	if ro.Spec.Paused {
		ro.Status.Phase = rolloutsv1alpha1.RolloutPhasePaused
		if err := r.patchStatus(ctx, &ro); err != nil {
			return ctrl.Result{}, err
		}
		r.publishRolloutEvent(ctx, &ro)
		return ctrl.Result{}, nil
	}

	// Latch abort state durably from the annotation; clear only when the
	// annotation is removed AND the pod template has changed.
	r.latchAbort(&ro)

	if err := r.applyDefaults(&ro); err != nil {
		return ctrl.Result{}, fmt.Errorf("applying defaults: %w", err)
	}

	if err := r.resolveTarget(ctx, &ro); err != nil {
		r.failRollout(ctx, &ro, err, log)
		return ctrl.Result{}, fmt.Errorf("resolving target: %w", err)
	}

	strategy, err := rollout.NewStrategy(&ro.Spec.Strategy)
	if err != nil {
		r.failRollout(ctx, &ro, err, log)
		return ctrl.Result{}, fmt.Errorf("creating strategy: %w", err)
	}

	prevStepIdx := ro.Status.CurrentStepIndex

	if observeErr := r.observeReadyReplicas(ctx, &ro); observeErr != nil {
		log.Error(observeErr, "Failed to observe ReplicaSet readiness")
		// Non-fatal: continue with possibly-stale counts.
	}
	inputs := core.NewSyncInputs(r.Clock).WithReadyReplicas(ro.Status.StableReadyReplicas, ro.Status.CanaryReadyReplicas)
	prePromoGate, ranPrePromo := r.evaluatePrePromotionAnalysis(ctx, &ro)
	inputs = inputs.WithPrePromotionAnalysis(prePromoGate)

	result, err := strategy.Sync(ctx, &ro, &ro.Status, inputs)
	if err != nil {
		r.failRollout(ctx, &ro, err, log)
		return ctrl.Result{}, fmt.Errorf("strategy sync: %w", err)
	}

	if err := r.clearPromoteRequest(ctx, &ro, result); err != nil {
		return ctrl.Result{}, err
	}

	if err := r.executeReplicaSetActions(ctx, &ro, result.ReplicaSets); err != nil {
		r.failRollout(ctx, &ro, err, log)
		return ctrl.Result{}, fmt.Errorf("executing replica set actions: %w", err)
	}

	if err := r.pruneReplicaSets(ctx, &ro); err != nil {
		log.Error(err, "Failed to prune ReplicaSets")
		// Non-fatal — don't fail the reconcile.
	}

	if err := r.ensureServices(ctx, &ro, result); err != nil {
		r.failRollout(ctx, &ro, err, log)
		return ctrl.Result{}, fmt.Errorf("ensuring services: %w", err)
	}

	routed := r.reconcileTrafficAndAnalysis(ctx, &ro, result, prePromoGate, ranPrePromo, log)
	r.applyStreamGuardian(&ro, result, log)
	if routed {
		if err := r.retireReplacedReplicaSets(ctx, &ro, result); err != nil {
			return ctrl.Result{}, err
		}
	}

	r.updateStatusFromResult(&ro, result, prevStepIdx)

	if err := r.patchStatus(ctx, &ro); err != nil {
		return ctrl.Result{}, fmt.Errorf("patching rollout status: %w", err)
	}
	r.publishRolloutEvent(ctx, &ro)

	return r.requeueAfterSync(&ro, result), nil
}

// requeueAfterSync says when to look at a rollout again.
func (r *RolloutReconciler) requeueAfterSync(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) ctrl.Result {
	switch {
	case result.Action == core.ActionPause:
		return ctrl.Result{RequeueAfter: 30 * time.Second}
	case result.Action == core.ActionStep:
		return ctrl.Result{RequeueAfter: r.stepRequeueInterval(ro)}
	case result.Action == core.ActionPromote && runsBesideStable(ro):
		return ctrl.Result{RequeueAfter: canaryPromoteRequeue}
	default:
		return ctrl.Result{Requeue: true}
	}
}

// clearPromoteRequest removes the operator's promote annotation once a strategy
// has acted on it. It runs before anything is applied: if the write loses a
// race the reconcile starts over with nothing changed, and one press can never
// move a rollout twice.
func (r *RolloutReconciler) clearPromoteRequest(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) error {
	if !result.PromoteHandled || !core.PromoteRequested(ro) {
		return nil
	}
	// The write answers with the stored object, so it goes through a copy: ro
	// already carries defaults and status this reconcile has yet to save.
	updated := ro.DeepCopy()
	delete(updated.Annotations, core.PromoteAnnotation)
	patch := client.MergeFromWithOptions(ro.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if err := r.Client.Patch(ctx, updated, patch); err != nil {
		return fmt.Errorf("clearing promote request: %w", err)
	}
	ro.Annotations = updated.Annotations
	ro.ResourceVersion = updated.ResourceVersion
	return nil
}

// runsBesideStable reports whether the rollout's strategy runs a new version in
// a canary ReplicaSet beside the stable one. BlueGreen and Rolling retire what
// they replace themselves.
func runsBesideStable(ro *rolloutsv1alpha1.Rollout) bool {
	switch ro.Spec.Strategy.Type {
	case "Canary", "ABTest", "Mirror":
		return true
	default:
		return false
	}
}

// retireReplacedReplicaSets scales away the pods a finished canary, A/B test or
// mirror replaced: the canary's own, and any left on an earlier version. It does
// nothing until the rollout is complete.
func (r *RolloutReconciler) retireReplacedReplicaSets(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) error {
	if result.Action != core.ActionComplete || !runsBesideStable(ro) {
		return nil
	}
	list := &appsv1.ReplicaSetList{}
	if err := r.workload().List(ctx, list, client.InNamespace(ro.Namespace), client.MatchingLabels{"rollouts.paprika.io/rollout": ro.Name}); err != nil {
		return fmt.Errorf("listing replaced ReplicaSets: %w", err)
	}
	kept := make(map[string]bool, len(result.ReplicaSets))
	for i := range result.ReplicaSets {
		kept[result.ReplicaSets[i].Name] = true
	}
	for i := range list.Items {
		rs := &list.Items[i]
		if kept[rs.Name] || (rs.Spec.Replicas != nil && *rs.Spec.Replicas == 0) {
			continue
		}
		rs.Spec.Replicas = ptr.To(int32(0))
		if err := r.workload().Update(ctx, rs); err != nil {
			return fmt.Errorf("retiring ReplicaSet %s: %w", rs.Name, err)
		}
		logf.FromContext(ctx).Info("Retired replaced ReplicaSet", "name", rs.Name)
	}
	return nil
}

// reconcileTrafficAndAnalysis reports whether traffic was routed as asked.
func (r *RolloutReconciler) reconcileTrafficAndAnalysis(
	ctx context.Context,
	ro *rolloutsv1alpha1.Rollout,
	result *core.SyncResult,
	prePromoGate core.AnalysisGateState,
	ranPrePromo bool,
	log logr.Logger,
) bool {
	routed := true
	if err := r.configureTraffic(ctx, ro, result); err != nil {
		routed = false
		log.Error(err, "Failed to configure traffic")
		setCondition(ro, progressingCondition, metav1.ConditionFalse, "TrafficConfigFailed", err.Error())
	} else if !ranPrePromo || prePromoGate.Status != core.AnalysisGateFailed {
		removeCondition(ro, progressingCondition)
	}

	if !ranPrePromo {
		if err := r.runAnalysis(ctx, ro, result); err != nil {
			log.Error(err, "Analysis failed")
		}
	}
	return routed
}

func rolloutClusterName(ro *rolloutsv1alpha1.Rollout) string {
	if ro.Spec.Cluster != nil && ro.Spec.Cluster.Name != "" {
		return ro.Spec.Cluster.Name
	}
	return "in-cluster"
}

func (r *RolloutReconciler) applyStreamGuardian(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, log logr.Logger) {
	if r.StreamGuardian == nil || ro == nil || result == nil {
		return
	}
	cluster := rolloutClusterName(ro)
	if isTerminalRolloutAction(result.Action) {
		r.StreamGuardian.CompleteRolloutWatch(cluster, ro.Namespace, ro.Name)
		return
	}
	appName := ro.Name
	if ro.Spec.Target.Name != "" {
		appName = ro.Spec.Target.Name
	}
	r.StreamGuardian.EnsureRolloutWatch(cluster, ro.Namespace, ro.Name, appName, ro.Status.StableRS, ro.Status.CanaryRS, ro.Status.CurrentPodHash)
	verdict, reason, capsuleID := r.StreamGuardian.EvaluateRolloutVerdict(cluster, ro.Namespace, ro.Name)
	r.enforceStreamGuardianVerdict(ro, result, verdict, reason, capsuleID, log)
}

func isTerminalRolloutAction(action core.Action) bool {
	return action == core.ActionComplete || action == core.ActionAbort || action == core.ActionRollback
}

func (r *RolloutReconciler) enforceStreamGuardianVerdict(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, verdict, reason, capsuleID string, log logr.Logger) {
	if verdict != "rollback" && verdict != "hold" {
		return
	}
	msg := formatGuardianMessage(verdict, reason, capsuleID)
	if verdict == "rollback" {
		log.Info("Streaming Rollout Guardian triggered abort", "rollout", ro.Name, "namespace", ro.Namespace, "capsule", capsuleID, "reason", reason)
		ro.Status.Abort = true
		result.Action = core.ActionAbort
		r.recordGuardianCondition(ro, "StreamingGuardAbort", msg)
		return
	}
	log.Info("Streaming Rollout Guardian holding rollout", "rollout", ro.Name, "namespace", ro.Namespace, "capsule", capsuleID, "reason", reason)
	if result.Action == core.ActionStep || result.Action == core.ActionPromote {
		result.Action = core.ActionPause
	}
	r.recordGuardianCondition(ro, "StreamingGuardHold", msg)
}

func formatGuardianMessage(verdict, reason, capsuleID string) string {
	prefix := "Streaming Rollout Guardian holding progression: "
	if verdict == "rollback" {
		prefix = "Streaming Rollout Guardian triggered abort: "
	}
	if capsuleID != "" {
		return prefix + reason + " (capsule=" + capsuleID + ")"
	}
	return prefix + reason
}

func (r *RolloutReconciler) recordGuardianCondition(ro *rolloutsv1alpha1.Rollout, condReason, msg string) {
	setCondition(ro, progressingCondition, metav1.ConditionFalse, condReason, msg)
	if r.EventRecorder != nil {
		r.EventRecorder.Event(ro, corev1.EventTypeWarning, condReason, msg)
	}
}

// workload returns the client the rollout's own workloads are read and written
// through.
func (r *RolloutReconciler) workload() client.Client {
	if r.TargetClient != nil {
		return r.TargetClient
	}
	return r.Client
}

// workloadDynamic returns the dynamic client for the rollout's cluster, used by
// the traffic router.
func (r *RolloutReconciler) workloadDynamic() dynamic.Interface {
	if r.TargetDynamic != nil {
		return r.TargetDynamic
	}
	return r.DynamicClient
}

// forTarget returns a copy of the reconciler whose workload clients point at the
// cluster the rollout names. A rollout with no cluster resolves to the control
// plane's own cluster, which is what every existing Rollout does.
func (r *RolloutReconciler) forTarget(ctx context.Context, ro *rolloutsv1alpha1.Rollout) (*RolloutReconciler, error) {
	scoped := *r
	scoped.TargetClient = r.Client
	scoped.TargetDynamic = r.DynamicClient
	ref := ro.Spec.Cluster
	if ref == nil || ref.Name == "" {
		return &scoped, nil
	}
	if r.ClusterMgr == nil {
		return nil, fmt.Errorf("rollout names cluster %q but this controller has no cluster manager", ref.Name)
	}
	namespace := ref.Namespace
	if namespace == "" {
		namespace = ro.Namespace
	}
	var cluster clustersv1alpha1.Cluster
	if err := r.Client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: ref.Name}, &cluster); err != nil {
		return nil, fmt.Errorf("resolve rollout cluster %s/%s: %w", namespace, ref.Name, err)
	}
	if cluster.Spec.KubeconfigSecretRef == nil || cluster.Spec.Mode == clustersv1alpha1.ClusterModeAgent {
		return nil, fmt.Errorf("rollout cluster %s/%s needs a direct kubeconfig; a rollout reads and writes workloads it cannot reach through an agent", namespace, ref.Name)
	}
	credentialNamespace := cluster.Spec.KubeconfigSecretRef.Namespace
	if credentialNamespace == "" {
		credentialNamespace = namespace
	}
	config, err := r.ClusterMgr.GetRestConfig(ctx, cluster.Spec.KubeconfigSecretRef.Name, credentialNamespace)
	if err != nil {
		return nil, fmt.Errorf("resolve rollout cluster %s/%s credential: %w", namespace, ref.Name, err)
	}
	targetClient, err := client.New(config, client.Options{Scheme: r.Scheme})
	if err != nil {
		return nil, fmt.Errorf("create rollout client for %s/%s: %w", namespace, ref.Name, err)
	}
	targetDynamic, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create rollout dynamic client for %s/%s: %w", namespace, ref.Name, err)
	}
	scoped.TargetClient = targetClient
	scoped.TargetDynamic = targetDynamic
	return &scoped, nil
}

// latchAbort durably records abort state from the annotation onto status, and
// clears it only when both the annotation is gone AND the pod template has
// moved past the template under which we aborted (status.CurrentPodHash
// differs). This lets operators drop the annotation without immediately
// resuming, while still allowing a template bump to explicitly restart.
func (r *RolloutReconciler) latchAbort(ro *rolloutsv1alpha1.Rollout) {
	if _, hasAnn := ro.Annotations[core.AbortAnnotation]; hasAnn {
		ro.Status.Abort = true
		return
	}
	if !ro.Status.Abort {
		return
	}
	// TODO(perf): CurrentPodHash is advanced by updateStatusFromResult on every
	// reconcile, including aborts. If the operator bumps the template while the
	// abort annotation is still present, the anchor drifts forward and removing
	// the annotation alone won't clear the abort. The documented flow (remove
	// annotation + bump template) works; this note exists so a future reader
	// doesn't trip on the edge case.
	currentHash := hash.Template(ro.Spec.Template.PodTemplateSpec())
	// Don't clear before the first reconcile has stamped a hash.
	if ro.Status.CurrentPodHash != "" && currentHash != ro.Status.CurrentPodHash {
		ro.Status.Abort = false
		ro.Status.CurrentStepIndex = 0
		ro.Status.CurrentStepStartedAt = nil
	}
}

func (r *RolloutReconciler) handleDeletion(ctx context.Context, ro *rolloutsv1alpha1.Rollout) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(ro, rolloutFinalizer) {
		return ctrl.Result{}, nil
	}
	if r.workloadDynamic() != nil && ro.Spec.TrafficRouter != nil {
		if router, err := r.buildRouter(ro); err == nil && router != nil {
			if err := router.RemoveCanary(ctx); err != nil {
				logf.FromContext(ctx).Error(err, "Failed to remove canary route")
			}
		}
	}
	controllerutil.RemoveFinalizer(ro, rolloutFinalizer)
	if err := r.Client.Update(ctx, ro); err != nil {
		return ctrl.Result{}, fmt.Errorf("removing rollout finalizer: %w", err)
	}
	return ctrl.Result{}, nil
}

func (r *RolloutReconciler) applyDefaults(ro *rolloutsv1alpha1.Rollout) error {
	if ro.Spec.Replicas == nil {
		ro.Spec.Replicas = ptr.To(int32(1))
	}
	if ro.Spec.RevisionHistoryLimit == nil {
		ro.Spec.RevisionHistoryLimit = ptr.To(int32(10))
	}

	setServiceDefaults(&ro.Spec.Strategy, ro.Name)

	if ro.Spec.Target.Kind == "" {
		ro.Spec.Target.Kind = "Deployment"
	}
	return nil
}

// stepRequeueInterval returns the time until the current canary step's
// duration elapses, with a 1-second floor (so a 5s step actually requeues in
// ~5s rather than being masked by a 30s floor). Returns 30s for non-canary
// strategies or when the step has no Duration / no start stamp.
func (r *RolloutReconciler) stepRequeueInterval(ro *rolloutsv1alpha1.Rollout) time.Duration {
	const floor = 1 * time.Second
	if ro.Spec.Strategy.Type != "Canary" || ro.Spec.Strategy.Canary == nil {
		return 30 * time.Second
	}
	idx := int(ro.Status.CurrentStepIndex)
	if idx >= len(ro.Spec.Strategy.Canary.Steps) {
		return 30 * time.Second
	}
	step := ro.Spec.Strategy.Canary.Steps[idx]
	if step.Duration == nil || step.Duration.Duration <= 0 {
		return floor
	}
	if ro.Status.CurrentStepStartedAt == nil {
		return floor
	}
	remaining := step.Duration.Duration - r.Clock.Now().Sub(ro.Status.CurrentStepStartedAt.Time)
	if remaining < floor {
		return floor
	}
	return remaining
}

func setServiceDefaults(s *rolloutsv1alpha1.RolloutStrategy, name string) {
	switch s.Type {
	case "Canary":
		if s.Canary != nil {
			if s.Canary.StableService == "" {
				s.Canary.StableService = name + "-stable"
			}
			if s.Canary.CanaryService == "" {
				s.Canary.CanaryService = name + "-canary"
			}
		}
	case "BlueGreen":
		if s.BlueGreen != nil {
			if s.BlueGreen.ActiveService == "" {
				s.BlueGreen.ActiveService = name + "-active"
			}
			if s.BlueGreen.PreviewService == "" {
				s.BlueGreen.PreviewService = name + "-preview"
			}
		}
	case "ABTest":
		if s.ABTest != nil {
			if s.ABTest.StableService == "" {
				s.ABTest.StableService = name + "-stable"
			}
			if s.ABTest.CanaryService == "" {
				s.ABTest.CanaryService = name + "-canary"
			}
		}
	case "Mirror":
		if s.Mirror != nil {
			if s.Mirror.StableService == "" {
				s.Mirror.StableService = name + "-stable"
			}
			if s.Mirror.CanaryService == "" {
				s.Mirror.CanaryService = name + "-canary"
			}
		}
	}
}

func (r *RolloutReconciler) resolveTarget(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	if ro.Spec.Target.Kind != "Deployment" || ro.Spec.Target.Name == "" {
		return nil
	}
	var deploy appsv1.Deployment
	if err := r.workload().Get(ctx, client.ObjectKey{Namespace: ro.Namespace, Name: ro.Spec.Target.Name}, &deploy); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("getting target deployment: %w", err)
	}
	if ro.Spec.Template.Metadata.Labels == nil && len(deploy.Spec.Template.ObjectMeta.Labels) > 0 {
		ro.Spec.Template = rolloutsv1alpha1.RolloutTemplateFromPodTemplate(deploy.Spec.Template)
	}
	return nil
}

// observeReadyReplicas reads the current stable and canary ReplicaSets and
// stores their ReadyReplicas counts on status for strategy consumption.
func (r *RolloutReconciler) observeReadyReplicas(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	if ro.Status.StableRS != "" {
		var stable appsv1.ReplicaSet
		if err := r.workload().Get(ctx, client.ObjectKey{Namespace: ro.Namespace, Name: ro.Status.StableRS}, &stable); err != nil {
			if !apierrors.IsNotFound(err) {
				return fmt.Errorf("observing stable RS: %w", err)
			}
			ro.Status.StableReadyReplicas = 0
		} else {
			ro.Status.StableReadyReplicas = stable.Status.ReadyReplicas
		}
	}
	if ro.Status.CanaryRS != "" {
		var canary appsv1.ReplicaSet
		if err := r.workload().Get(ctx, client.ObjectKey{Namespace: ro.Namespace, Name: ro.Status.CanaryRS}, &canary); err != nil {
			if !apierrors.IsNotFound(err) {
				return fmt.Errorf("observing canary RS: %w", err)
			}
			ro.Status.CanaryReadyReplicas = 0
		} else {
			ro.Status.CanaryReadyReplicas = canary.Status.ReadyReplicas
		}
	}

	// BlueGreen-specific: stamp PreviewHealthyAt once when the preview RS becomes
	// fully ready, so the strategy's AutoPromotionSeconds timeout has an anchor.
	if ro.Spec.Strategy.Type == "BlueGreen" && ro.Spec.Strategy.BlueGreen != nil {
		desired := int32(1)
		if ro.Spec.Replicas != nil {
			desired = *ro.Spec.Replicas
		}
		previewCount := desired
		if ro.Spec.Strategy.BlueGreen.PreviewReplicaCount != nil {
			previewCount = *ro.Spec.Strategy.BlueGreen.PreviewReplicaCount
		}
		if ro.Status.CanaryRS != "" && ro.Status.CanaryReadyReplicas >= previewCount && ro.Status.PreviewHealthyAt == nil {
			now := metav1.NewTime(r.Clock.Now())
			ro.Status.PreviewHealthyAt = &now
		}
	}

	// BlueGreen drain: observe PreviousActiveRS's readiness onto
	// CanaryReadyReplicas so the strategy's drain-exit condition
	// (in.CanaryReadyReplicas == 0) fires. This only runs during drain
	// (PreviousActiveRS != ""); otherwise it would clobber the preview RS's
	// readiness observation recorded above.
	if ro.Status.PreviousActiveRS != "" {
		var prev appsv1.ReplicaSet
		if err := r.workload().Get(ctx, client.ObjectKey{Namespace: ro.Namespace, Name: ro.Status.PreviousActiveRS}, &prev); err != nil {
			if !apierrors.IsNotFound(err) {
				return fmt.Errorf("observing previous active RS: %w", err)
			}
			ro.Status.CanaryReadyReplicas = 0
		} else {
			ro.Status.CanaryReadyReplicas = prev.Status.ReadyReplicas
		}
	}

	return nil
}

func (r *RolloutReconciler) executeReplicaSetActions(ctx context.Context, ro *rolloutsv1alpha1.Rollout, actions []core.ReplicaSetAction) error {
	log := logf.FromContext(ctx)
	desiredRevision := hash.Template(ro.Spec.Template.PodTemplateSpec())

	for _, action := range actions {
		var rs appsv1.ReplicaSet
		err := r.workload().Get(ctx, client.ObjectKey{Namespace: ro.Namespace, Name: action.Name}, &rs)
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("getting ReplicaSet %s: %w", action.Name, err)
		}

		// Always set the RS-level labels (these identify the RS for pruning,
		// traffic selection, etc). The pod-template labels are only mutated
		// when action.Template is non-nil.
		labels := action.Labels
		if labels == nil {
			labels = map[string]string{}
		}

		// Build the desired template only when action.Template is non-nil.
		// A nil Template means "leave the existing RS's pod template alone" —
		// used by AbortResult and by drain/abort paths that scale an existing
		// RS without rolling its template.
		var desiredTemplate corev1.PodTemplateSpec
		if action.Template != nil {
			desiredTemplate = *action.Template
			if desiredTemplate.ObjectMeta.Labels == nil {
				desiredTemplate.ObjectMeta.Labels = map[string]string{}
			}
			for k, v := range labels {
				desiredTemplate.ObjectMeta.Labels[k] = v
			}
		}

		desired := &appsv1.ReplicaSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      action.Name,
				Namespace: ro.Namespace,
				Labels:    labels,
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: rolloutsv1alpha1.GroupVersion.String(),
					Kind:       "Rollout",
					Name:       ro.Name,
					UID:        ro.UID,
					Controller: ptr.To(true),
				}},
			},
			Spec: appsv1.ReplicaSetSpec{
				Replicas: &action.Replicas,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"rollouts.paprika.io/rollout": ro.Name}},
			},
		}
		if action.Template != nil {
			desired.Spec.Template = desiredTemplate
		}

		if err != nil && apierrors.IsNotFound(err) {
			if err := r.workload().Create(ctx, desired); err != nil {
				return fmt.Errorf("creating ReplicaSet %s: %w", action.Name, err)
			}
			log.Info("Created ReplicaSet", "name", desired.Name)
			continue
		}

		rs.Spec.Replicas = desired.Spec.Replicas
		rs.Labels = desired.Labels
		// Strategies build every action from the Rollout's current template. Only
		// the ReplicaSet of that revision may take it: a stable ReplicaSet that
		// did would bring the new version up when an abort scales it back.
		if action.Template != nil && labels["rollouts.paprika.io/revision"] == desiredRevision {
			rs.Spec.Template = desired.Spec.Template
		}
		if err := r.workload().Update(ctx, &rs); err != nil {
			return fmt.Errorf("updating ReplicaSet %s: %w", action.Name, err)
		}
		log.Info("Updated ReplicaSet", "name", rs.Name, "replicas", action.Replicas)
	}
	return nil
}

// pruneReplicaSets deletes old ReplicaSets owned by the Rollout beyond
// Spec.RevisionHistoryLimit. Only RSes already scaled to 0 are pruned (a
// still-serving revision is never deleted). The currently-serving RSes
// (StableRS, CanaryRS, PreviousActiveRS) are always protected.
func (r *RolloutReconciler) pruneReplicaSets(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	log := logf.FromContext(ctx)
	if ro.Spec.RevisionHistoryLimit == nil || *ro.Spec.RevisionHistoryLimit < 0 {
		return nil
	}
	limit := int(*ro.Spec.RevisionHistoryLimit)

	list := &appsv1.ReplicaSetList{}
	if err := r.workload().List(ctx, list, client.InNamespace(ro.Namespace), client.MatchingLabels{"rollouts.paprika.io/rollout": ro.Name}); err != nil {
		return fmt.Errorf("listing owned ReplicaSets: %w", err)
	}

	// Protect the currently-serving RS, any in-flight canary/preview, AND the
	// previous active RS during BlueGreen drain (Chunk 4 stashes the prior
	// active on PreviousActiveRS until the drain completes; pruning it mid-drain
	// would never let the drain-exit condition fire).
	protected := map[string]bool{
		ro.Status.StableRS:         true,
		ro.Status.CanaryRS:         true,
		ro.Status.PreviousActiveRS: true,
	}

	// Candidates: old RSes that are scaled to 0.
	type candidate struct {
		rs        appsv1.ReplicaSet
		createdAt int64
	}
	var cands []candidate
	for i := range list.Items {
		rs := &list.Items[i]
		if protected[rs.Name] {
			continue
		}
		if rs.Spec.Replicas == nil || *rs.Spec.Replicas != 0 {
			continue // still serving; don't delete
		}
		cands = append(cands, candidate{rs: *rs, createdAt: rs.CreationTimestamp.UnixNano()})
	}
	if len(cands) <= limit {
		return nil
	}

	// Sort newest-first so we keep the most recent `limit` entries.
	sort.Slice(cands, func(i, j int) bool {
		return cands[i].createdAt > cands[j].createdAt
	})

	for _, c := range cands[limit:] {
		if err := r.workload().Delete(ctx, &c.rs); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("pruning ReplicaSet %s: %w", c.rs.Name, err)
		}
		log.Info("Pruned ReplicaSet", "name", c.rs.Name)
	}
	return nil
}

func (r *RolloutReconciler) ensureServices(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) error {
	services := r.serviceNames(ro)
	for svcName, role := range services {
		if svcName == "" {
			continue
		}
		selector := serviceSelectorForRole(ro, result, role)
		if err := r.ensureService(ctx, ro, svcName, role, selector); err != nil {
			return fmt.Errorf("ensure service %s: %w", svcName, err)
		}
	}

	r.updateServiceStatus(ro)
	return nil
}

// serviceSelectorForRole builds the Pod selector for a Rollout Service.
// BlueGreen pins ActiveService and PreviewService to the exact target pod
// revision hash so cutover and fast post-promotion switchback move live traffic
// atomically without recreating warm pods or double-serving during drain.
func serviceSelectorForRole(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, role string) map[string]string {
	selector := map[string]string{
		"rollouts.paprika.io/rollout": ro.Name,
	}
	if ro.Spec.Strategy.Type == "BlueGreen" {
		if rev := blueGreenRevisionForRole(ro, result, role); rev != "" {
			selector["rollouts.paprika.io/revision"] = rev
			return selector
		}
	}
	selector["rollouts.paprika.io/"+role] = "true"
	return selector
}

func blueGreenRevisionForRole(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, role string) string {
	if result != nil {
		for _, rs := range result.ReplicaSets {
			if rs.Labels["rollouts.paprika.io/"+role] == "true" {
				if rev := rs.Labels["rollouts.paprika.io/revision"]; rev != "" {
					return rev
				}
			}
		}
	}
	switch role {
	case "active":
		return revisionSuffix(ro.Status.StableRS)
	case "preview":
		return revisionSuffix(ro.Status.CanaryRS)
	default:
		return ""
	}
}

func revisionSuffix(rsName string) string {
	if idx := strings.LastIndex(rsName, "-"); idx >= 0 && idx+1 < len(rsName) {
		return rsName[idx+1:]
	}
	return ""
}

func (r *RolloutReconciler) serviceNames(ro *rolloutsv1alpha1.Rollout) map[string]string {
	switch ro.Spec.Strategy.Type {
	case "BlueGreen":
		bg := ro.Spec.Strategy.BlueGreen
		if bg == nil {
			return nil
		}
		return map[string]string{
			bg.ActiveService:  "active",
			bg.PreviewService: "preview",
		}
	case "Canary", "ABTest", "Mirror":
		var stableSvc, canarySvc string
		switch ro.Spec.Strategy.Type {
		case "Canary":
			if ro.Spec.Strategy.Canary != nil {
				stableSvc = ro.Spec.Strategy.Canary.StableService
				canarySvc = ro.Spec.Strategy.Canary.CanaryService
			}
		case "ABTest":
			if ro.Spec.Strategy.ABTest != nil {
				stableSvc = ro.Spec.Strategy.ABTest.StableService
				canarySvc = ro.Spec.Strategy.ABTest.CanaryService
			}
		case "Mirror":
			if ro.Spec.Strategy.Mirror != nil {
				stableSvc = ro.Spec.Strategy.Mirror.StableService
				canarySvc = ro.Spec.Strategy.Mirror.CanaryService
			}
		}
		return map[string]string{
			stableSvc: "stable",
			canarySvc: "canary",
		}
	}
	return nil
}

func (r *RolloutReconciler) ensureService(ctx context.Context, ro *rolloutsv1alpha1.Rollout, name, role string, selector map[string]string) error {
	var svc corev1.Service
	err := r.workload().Get(ctx, client.ObjectKey{Namespace: ro.Namespace, Name: name}, &svc)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("getting service %s: %w", name, err)
	}

	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ro.Namespace,
			Labels: map[string]string{
				"rollouts.paprika.io/rollout": ro.Name,
				"rollouts.paprika.io/role":    role,
			},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: rolloutsv1alpha1.GroupVersion.String(),
				Kind:       "Rollout",
				Name:       ro.Name,
				UID:        ro.UID,
				Controller: ptr.To(true),
			}},
		},
		Spec: corev1.ServiceSpec{
			Selector: selector,
			Ports: []corev1.ServicePort{{
				Name:       defaultServicePortName,
				Port:       80,
				TargetPort: intstrFromInt(8080),
			}},
		},
	}

	if err != nil && apierrors.IsNotFound(err) {
		return r.workload().Create(ctx, desired)
	}
	svc.Spec.Selector = selector
	svc.Spec.Ports = desired.Spec.Ports
	svc.OwnerReferences = desired.OwnerReferences
	return r.workload().Update(ctx, &svc)
}

func intstrFromInt(i int32) intstr.IntOrString {
	// This helper is only used for the service target port.
	return intstr.IntOrString{Type: intstr.Int, IntVal: i}
}

func (r *RolloutReconciler) updateServiceStatus(ro *rolloutsv1alpha1.Rollout) {
	if ro.Spec.Strategy.Type == "BlueGreen" {
		if bg := ro.Spec.Strategy.BlueGreen; bg != nil {
			ro.Status.ActiveService = bg.ActiveService
			ro.Status.PreviewService = bg.PreviewService
		}
	}
}

func (r *RolloutReconciler) configureTraffic(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) error {
	if ro.Spec.TrafficRouter == nil {
		return nil
	}
	router, err := r.buildRouter(ro)
	if err != nil {
		return fmt.Errorf("build traffic router: %w", err)
	}
	if router == nil {
		return nil
	}

	switch ro.Spec.Strategy.Type {
	case "Canary":
		return r.configureCanaryTraffic(ctx, ro, result, router)
	case "BlueGreen":
		return r.configureBlueGreenTraffic(ctx, ro, result, router)
	case "ABTest":
		return r.configureABTestTraffic(ctx, ro, result, router)
	case "Mirror":
		return r.configureMirrorTraffic(ctx, ro, result, router)
	}
	return nil
}

func (r *RolloutReconciler) configureCanaryTraffic(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, router traffic.WeightRouter) error {
	switch result.Action {
	case core.ActionPromote:
		// The new stable pods are still coming up. Traffic stays where the last
		// step put it until they are ready and the rollout completes.
		return nil
	case core.ActionComplete, core.ActionAbort:
		return router.RemoveCanary(ctx)
	case core.ActionStep:
		return router.SetWeight(ctx, ro.Status.CurrentStepWeight)
	case core.ActionPause:
		// A canary held for its checks needs its share of traffic, or a check on
		// live requests could never pass. One with no ready pod gets none.
		if ro.Status.CanaryReadyReplicas > 0 {
			return router.SetWeight(ctx, ro.Status.CurrentStepWeight)
		}
	}
	return nil
}

func (r *RolloutReconciler) configureBlueGreenTraffic(ctx context.Context, _ *rolloutsv1alpha1.Rollout, result *core.SyncResult, router traffic.WeightRouter) error {
	if result.Action == core.ActionPromote || result.Action == core.ActionComplete || result.Action == core.ActionAbort {
		return router.SetWeight(ctx, 100)
	}
	return nil
}

func (r *RolloutReconciler) configureABTestTraffic(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, router abTestRouter) error {
	if router.Type() == traffic.ProviderGatewayAPI {
		setCondition(ro, progressingCondition, metav1.ConditionFalse, "HeaderRoutingNotSupported", "Gateway API does not support header routing")
		return nil
	}
	if result.Action == core.ActionPromote {
		// The new stable pods are still coming up. Matching requests stay with
		// the version they had until those are ready and the rollout completes.
		return nil
	}
	if result.Action == core.ActionComplete || result.Action == core.ActionAbort {
		for _, route := range ro.Spec.Strategy.ABTest.Routes {
			if err := router.RemoveHeaderRoute(ctx, route.Name); err != nil {
				logf.FromContext(ctx).Error(err, "Failed to remove header route", "route", route.Name)
			}
		}
		return nil
	}
	for _, route := range ro.Spec.Strategy.ABTest.Routes {
		svc := ro.Spec.Strategy.ABTest.StableService
		if route.Service == "canary" {
			svc = ro.Spec.Strategy.ABTest.CanaryService
		}
		if err := router.SetHeaderRoute(ctx, route.Name, route.Value, svc); err != nil {
			return fmt.Errorf("set header route %s: %w", route.Name, err)
		}
	}
	return nil
}

func (r *RolloutReconciler) configureMirrorTraffic(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, router mirrorRouter) error {
	if router.Type() == traffic.ProviderGatewayAPI {
		setCondition(ro, progressingCondition, metav1.ConditionFalse, "HeaderRoutingNotSupported", "Gateway API does not support traffic mirroring")
		return nil
	}
	if result.Action == core.ActionPromote || result.Action == core.ActionComplete || result.Action == core.ActionStep || result.Action == core.ActionAbort {
		return router.RemoveMirror(ctx)
	}
	return router.SetMirror(ctx, ro.Spec.Strategy.Mirror.MirrorPercent)
}

func (r *RolloutReconciler) buildRouter(ro *rolloutsv1alpha1.Rollout) (TrafficRouter, error) {
	if r.workloadDynamic() == nil {
		return nil, nil
	}
	stableSvc, canarySvc := r.routerServiceNames(ro)
	cfg := r.convertTrafficRouter(ro.Spec.TrafficRouter)
	return traffic.NewRouter(cfg, r.workloadDynamic(), stableSvc, canarySvc, ro.Namespace)
}

func (r *RolloutReconciler) routerServiceNames(ro *rolloutsv1alpha1.Rollout) (string, string) {
	switch ro.Spec.Strategy.Type {
	case "Canary":
		if ro.Spec.Strategy.Canary != nil {
			return ro.Spec.Strategy.Canary.StableService, ro.Spec.Strategy.Canary.CanaryService
		}
	case "ABTest":
		if ro.Spec.Strategy.ABTest != nil {
			return ro.Spec.Strategy.ABTest.StableService, ro.Spec.Strategy.ABTest.CanaryService
		}
	case "Mirror":
		if ro.Spec.Strategy.Mirror != nil {
			return ro.Spec.Strategy.Mirror.StableService, ro.Spec.Strategy.Mirror.CanaryService
		}
	case "BlueGreen":
		if ro.Spec.Strategy.BlueGreen != nil {
			return ro.Spec.Strategy.BlueGreen.ActiveService, ro.Spec.Strategy.BlueGreen.PreviewService
		}
	}
	return ro.Name + "-stable", ro.Name + "-canary"
}

func (r *RolloutReconciler) convertTrafficRouter(rt *rolloutsv1alpha1.TrafficRouter) *pipelinesv1alpha1.TrafficRouter {
	if rt == nil {
		return nil
	}
	out := &pipelinesv1alpha1.TrafficRouter{
		Provider: rt.Provider,
	}
	if rt.Istio != nil {
		out.Istio = &pipelinesv1alpha1.IstioRouterConfig{
			VirtualService: rt.Istio.VirtualService,
			Routes:         rt.Istio.Routes,
			Hosts:          rt.Istio.Hosts,
			StableService:  rt.Istio.StableService,
			CanaryService:  rt.Istio.CanaryService,
		}
	}
	if rt.GatewayAPI != nil {
		out.GatewayAPI = &pipelinesv1alpha1.GatewayAPIRouterConfig{
			HTTPRoute:     rt.GatewayAPI.HTTPRoute,
			StableService: rt.GatewayAPI.StableService,
			CanaryService: rt.GatewayAPI.CanaryService,
		}
	}
	return out
}

// evaluatePrePromotionAnalysis runs the checks that decide whether the rollout
// may move on, before its strategy decides. The second result reports whether
// checks ran, in which case they aren't run again after the strategy.
func (r *RolloutReconciler) evaluatePrePromotionAnalysis(ctx context.Context, ro *rolloutsv1alpha1.Rollout) (core.AnalysisGateState, bool) {
	if ro.Spec.Strategy.Type == "Canary" {
		return r.evaluateCanaryStepAnalysis(ctx, ro)
	}
	return r.evaluateBlueGreenPrePromotionAnalysis(ctx, ro)
}

// evaluateCanaryStepAnalysis runs the current step's checks against the canary
// in flight. Without this a failed check was recorded and the canary went on.
func (r *RolloutReconciler) evaluateCanaryStepAnalysis(ctx context.Context, ro *rolloutsv1alpha1.Rollout) (core.AnalysisGateState, bool) {
	notConfigured := core.AnalysisGateState{Status: core.AnalysisGateNotConfigured}
	cfg := ro.Spec.Strategy.Canary
	idx := int(ro.Status.CurrentStepIndex)
	if cfg == nil || idx >= len(cfg.Steps) || core.IsAborted(ro, &ro.Status) || !canaryInFlight(ro) {
		return notConfigured, false
	}
	checks := cfg.Analysis
	if cfg.Steps[idx].Analysis != nil {
		checks = cfg.Steps[idx].Analysis
	}
	if checks == nil || len(checks.Checks) == 0 {
		return notConfigured, false
	}
	if ro.Status.CanaryReadyReplicas == 0 {
		return core.AnalysisGateState{Status: core.AnalysisGatePending, Message: "no canary pod is ready yet"}, false
	}
	if r.Analyzer == nil {
		return core.AnalysisGateState{Status: core.AnalysisGatePending, Message: "analysis runner is not configured"}, false
	}
	if err := r.executeAnalysisChecks(ctx, ro, checks); err != nil {
		return core.AnalysisGateState{Status: core.AnalysisGateFailed, Message: err.Error()}, true
	}
	return core.AnalysisGateState{Status: core.AnalysisGatePassed}, true
}

// canaryInFlight reports whether the canary on record runs the desired template
// and has yet to replace a different stable version.
func canaryInFlight(ro *rolloutsv1alpha1.Rollout) bool {
	desired := hash.Template(ro.Spec.Template.PodTemplateSpec())
	return ro.Status.CanaryRS != "" && revisionSuffix(ro.Status.CanaryRS) == desired &&
		revisionSuffix(ro.Status.StableRS) != desired
}

func (r *RolloutReconciler) evaluateBlueGreenPrePromotionAnalysis(ctx context.Context, ro *rolloutsv1alpha1.Rollout) (core.AnalysisGateState, bool) {
	if ro.Spec.Strategy.Type != "BlueGreen" || ro.Spec.Strategy.BlueGreen == nil {
		return core.AnalysisGateState{Status: core.AnalysisGateNotConfigured}, false
	}
	analysisCfg := ro.Spec.Strategy.BlueGreen.Analysis
	if analysisCfg == nil || len(analysisCfg.Checks) == 0 {
		return core.AnalysisGateState{Status: core.AnalysisGateNotConfigured}, false
	}
	if ro.Status.CanaryRS == "" || core.IsAborted(ro, &ro.Status) {
		return core.AnalysisGateState{Status: core.AnalysisGateNotConfigured}, false
	}
	if ro.Status.PreviewHealthyAt == nil {
		return core.AnalysisGateState{
			Status:  core.AnalysisGatePending,
			Message: "preview ReplicaSet is not yet ready",
		}, false
	}
	if r.Analyzer == nil {
		return core.AnalysisGateState{
			Status:  core.AnalysisGatePending,
			Message: "analysis runner is not configured",
		}, false
	}
	if err := r.executeAnalysisChecks(ctx, ro, analysisCfg); err != nil {
		return core.AnalysisGateState{
			Status:  core.AnalysisGateFailed,
			Message: err.Error(),
		}, true
	}
	return core.AnalysisGateState{Status: core.AnalysisGatePassed}, true
}

func (r *RolloutReconciler) runAnalysis(ctx context.Context, ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) error {
	if r.Analyzer == nil {
		return nil
	}
	analysisCfg := r.analysisForResult(ro, result)
	if analysisCfg == nil || len(analysisCfg.Checks) == 0 {
		return nil
	}
	return r.executeAnalysisChecks(ctx, ro, analysisCfg)
}

func (r *RolloutReconciler) executeAnalysisChecks(ctx context.Context, ro *rolloutsv1alpha1.Rollout, analysisCfg *rolloutsv1alpha1.RolloutAnalysis) error {
	now := r.nowUTC()
	results := r.Analyzer.RunChecks(ctx, ro.Namespace, convertAnalysisChecks(analysisCfg.Checks))
	checks := make([]rolloutsv1alpha1.RolloutCheckEvidence, 0, len(results)+1)
	var firstFailure string
	for i := range results {
		checkSpec := &analysisCfg.Checks[i]
		ev := engine.CheckEvidenceFromAnalysisResult(checkSpec, &results[i], now)
		checks = append(checks, ev)
		if !checkSpec.DryRun && ev.Outcome != rolloutsv1alpha1.RolloutCheckPass && firstFailure == "" {
			firstFailure = results[i].Message
			if firstFailure == "" {
				firstFailure = ev.IneligibleReason
			}
		}
	}
	checks = append(checks, engine.BuildReadyReplicasCheck(ro, now))
	receipt := engine.EvaluateRolloutDecision(ro, checks, "rollout-controller", now)
	engine.AppendRolloutDecisionReceipt(&ro.Status, &receipt, 0)

	if firstFailure != "" {
		setCondition(ro, progressingCondition, metav1.ConditionFalse, "AnalysisFailed", firstFailure)
		return errors.New(firstFailure)
	}
	if receipt.Outcome == rolloutsv1alpha1.RolloutDecisionBlocked || receipt.Outcome == rolloutsv1alpha1.RolloutDecisionInconclusive {
		setCondition(ro, progressingCondition, metav1.ConditionFalse, "AnalysisFailed", receipt.Message)
		return errors.New(receipt.Message)
	}
	return nil
}

func (r *RolloutReconciler) nowUTC() time.Time {
	if r.Clock != nil {
		return r.Clock.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *RolloutReconciler) analysisForResult(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) *rolloutsv1alpha1.RolloutAnalysis {
	var analysis *rolloutsv1alpha1.RolloutAnalysis
	switch ro.Spec.Strategy.Type {
	case "Canary":
		if ro.Spec.Strategy.Canary != nil {
			analysis = ro.Spec.Strategy.Canary.Analysis
		}
		if result.Action == core.ActionStep {
			idx := int(ro.Status.CurrentStepIndex)
			if ro.Spec.Strategy.Canary != nil && idx < len(ro.Spec.Strategy.Canary.Steps) && ro.Spec.Strategy.Canary.Steps[idx].Analysis != nil {
				analysis = ro.Spec.Strategy.Canary.Steps[idx].Analysis
			}
		}
	case "BlueGreen":
		if ro.Spec.Strategy.BlueGreen != nil {
			analysis = ro.Spec.Strategy.BlueGreen.Analysis
		}
	case "ABTest":
		if ro.Spec.Strategy.ABTest != nil {
			analysis = ro.Spec.Strategy.ABTest.Analysis
		}
	case "Mirror":
		if ro.Spec.Strategy.Mirror != nil {
			analysis = ro.Spec.Strategy.Mirror.Analysis
		}
	}
	return analysis
}

func (r *RolloutReconciler) updateStatusFromResult(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult, prevStepIdx int32) {
	prevPhase := ro.Status.Phase
	ro.Status.Phase = result.Phase
	ro.Status.Message = result.Message
	ro.Status.ObservedGeneration = ro.Generation
	ro.Status.CurrentPodHash = hash.Template(ro.Spec.Template.PodTemplateSpec())

	for _, rs := range result.ReplicaSets {
		if rs.Labels["rollouts.paprika.io/stable"] == "true" || rs.Labels["rollouts.paprika.io/active"] == "true" {
			ro.Status.StableRS = rs.Name
		}
		if rs.Labels["rollouts.paprika.io/canary"] == "true" || rs.Labels["rollouts.paprika.io/preview"] == "true" {
			ro.Status.CanaryRS = rs.Name
		}
		if rs.Labels["rollouts.paprika.io/draining"] == "true" {
			ro.Status.PreviousActiveRS = rs.Name
		}
	}

	if ro.Spec.Strategy.Type == "Canary" && ro.Spec.Strategy.Canary != nil {
		idx := int(ro.Status.CurrentStepIndex)
		if idx < len(ro.Spec.Strategy.Canary.Steps) {
			ro.Status.CurrentStepWeight = ro.Spec.Strategy.Canary.Steps[idx].SetWeight
		}
	}

	if prevPhase != result.Phase {
		r.recordTransitionDecisionReceipt(ro, result)
	}

	if r.EventRecorder != nil {
		if ro.Spec.Strategy.Type == "Canary" && ro.Spec.Strategy.Canary != nil {
			metrics.RolloutCanaryWeightGauge.WithLabelValues(ro.Name, ro.Namespace).Set(float64(ro.Status.CurrentStepWeight))
		}
		// Only count actual step transitions (forward progress), not re-reconciles
		// while waiting on a step's Duration.
		if result.Action == core.ActionStep && ro.Status.CurrentStepIndex > prevStepIdx {
			metrics.RolloutCanaryStepTotal.WithLabelValues(ro.Name, ro.Namespace).Inc()
		}
		if prevPhase != "" && prevPhase != result.Phase {
			metrics.RolloutPhaseTotal.WithLabelValues(ro.Name, ro.Namespace, string(result.Phase)).Inc()
		}
	}
}

func (r *RolloutReconciler) recordTransitionDecisionReceipt(ro *rolloutsv1alpha1.Rollout, result *core.SyncResult) {
	now := r.nowUTC()
	readyCheck := engine.BuildReadyReplicasCheck(ro, now)
	switch result.Action {
	case core.ActionAbort:
		r.recordAbortDecisionReceipt(ro, result.Message, readyCheck, now)
	case core.ActionComplete:
		rec := engine.EvaluateRolloutDecision(ro, []rolloutsv1alpha1.RolloutCheckEvidence{readyCheck}, "rollout-controller", now)
		rec.Reason = "RolloutCompleted"
		if result.Message != "" {
			rec.Message = result.Message
		}
		engine.AppendRolloutDecisionReceipt(&ro.Status, &rec, 0)
	case core.ActionNone, core.ActionCreateStable, core.ActionPromote, core.ActionStep, core.ActionPause, core.ActionRollback:
	}
}

func (r *RolloutReconciler) recordAbortDecisionReceipt(
	ro *rolloutsv1alpha1.Rollout,
	message string,
	readyCheck rolloutsv1alpha1.RolloutCheckEvidence,
	now time.Time,
) {
	actor := ro.Annotations[engine.RolloutAbortActorAnnotationKey]
	if actor == "" {
		rec := engine.EvaluateRolloutDecision(ro, []rolloutsv1alpha1.RolloutCheckEvidence{readyCheck}, "rollout-controller", now)
		rec.Outcome = rolloutsv1alpha1.RolloutDecisionAborted
		rec.Reason = "RolloutAborted"
		rec.Message = message
		engine.AppendRolloutDecisionReceipt(&ro.Status, &rec, 0)
		return
	}
	if len(ro.Status.DecisionReceipts) > 0 &&
		ro.Status.DecisionReceipts[0].Outcome == rolloutsv1alpha1.RolloutDecisionAborted &&
		ro.Status.DecisionReceipts[0].Authority == rolloutsv1alpha1.RolloutAuthorityHumanApproval {
		return
	}
	rec := engine.BuildHumanRolloutDecisionReceipt(
		ro,
		rolloutsv1alpha1.RolloutDecisionAborted,
		actor,
		"RolloutAborted",
		message,
		[]rolloutsv1alpha1.RolloutCheckEvidence{readyCheck},
		now,
	)
	engine.AppendRolloutDecisionReceipt(&ro.Status, &rec, 0)
}

func (r *RolloutReconciler) patchStatus(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	return r.Client.Status().Update(ctx, ro)
}

// SetupWithManager sets up the controller with the Manager.
func (r *RolloutReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Client = mgr.GetClient()
	if r.Clock == nil {
		r.Clock = clock.Real{}
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&rolloutsv1alpha1.Rollout{}).
		Owns(&appsv1.ReplicaSet{}).
		Owns(&corev1.Service{}).
		Complete(r)
}

func setCondition(ro *rolloutsv1alpha1.Rollout, typ string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&ro.Status.Conditions, metav1.Condition{
		Type:               typ,
		Status:             status,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
}

func removeCondition(ro *rolloutsv1alpha1.Rollout, typ string) {
	for i, c := range ro.Status.Conditions {
		if c.Type == typ {
			ro.Status.Conditions = append(ro.Status.Conditions[:i], ro.Status.Conditions[i+1:]...)
			return
		}
	}
}

func convertAnalysisChecks(checks []rolloutsv1alpha1.AnalysisCheck) []pipelinesv1alpha1.AnalysisCheck {
	out := make([]pipelinesv1alpha1.AnalysisCheck, len(checks))
	for i, c := range checks {
		out[i] = pipelinesv1alpha1.AnalysisCheck{
			Name:                c.Name,
			Type:                c.Type,
			URL:                 c.URL,
			HTTPHeaders:         c.HTTPHeaders,
			SuccessThreshold:    c.SuccessThreshold,
			TimeoutSeconds:      c.TimeoutSeconds,
			RequestCount:        c.RequestCount,
			Metric:              c.Metric,
			PodSelector:         c.PodSelector,
			Threshold:           c.Threshold,
			WindowSeconds:       c.WindowSeconds,
			Address:             c.Address,
			Query:               c.Query,
			SuccessCondition:    c.SuccessCondition,
			FailureCondition:    c.FailureCondition,
			DryRun:              c.DryRun,
			Unit:                c.Unit,
			MinSamples:          c.MinSamples,
			MinCoveragePercent:  c.MinCoveragePercent,
			MaxStalenessSeconds: c.MaxStalenessSeconds,
		}
	}
	return out
}
