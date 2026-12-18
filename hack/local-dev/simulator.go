package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/stream"
)

type localSimulator struct {
	mu           sync.Mutex
	client       client.Client
	scheme       *runtime.Scheme
	fleetIndex   *fleet.Index
	journal      *journal.Store
	sim          *SimState
	streamEng    *stream.Engine
	broker       *events.Broker
	insightsURL  string
	insightsTok  string
	httpClient   *http.Client
	lastPromote  map[string]string
	lastAbort    map[string]string
	lastSwitch   map[string]string
	lastSync     map[string]string
	lastAutoStep map[string]time.Time
	lastRefresh  time.Time
	eventCounter int
}

// SetStreamEngine links the live Stream Engine so Local Lab scenario mutations,
// rollout triggers, and recoveries immediately propagate into Rollout Guardian,
// Flight Recorder, and Wave Circuit-Breakers alongside Insights alerts.
func (s *localSimulator) SetStreamEngine(eng *stream.Engine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.streamEng = eng
}

// SetBroker attaches the live FleetEvent broker so simulated rollouts, syncs,
// and Local Lab scenarios push real-time updates to StreamFleetEvents subscribers.
func (s *localSimulator) SetBroker(b *events.Broker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broker = b
}

func newLocalSimulator(
	c client.Client,
	scheme *runtime.Scheme,
	fleetIndex *fleet.Index,
	jStore *journal.Store,
	sim *SimState,
	insightsURL, insightsTok string,
) *localSimulator {
	return &localSimulator{
		client:       c,
		scheme:       scheme,
		fleetIndex:   fleetIndex,
		journal:      jStore,
		sim:          sim,
		insightsURL:  insightsURL,
		insightsTok:  insightsTok,
		httpClient:   &http.Client{Timeout: 6 * time.Second},
		lastPromote:  make(map[string]string),
		lastAbort:    make(map[string]string),
		lastSwitch:   make(map[string]string),
		lastSync:     make(map[string]string),
		lastAutoStep: make(map[string]time.Time),
	}
}

func (s *localSimulator) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

func (s *localSimulator) tick(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()

	dirty := s.reconcileRolloutAnnotations(ctx)
	dirty = s.reconcileAppSyncAnnotations(ctx) || dirty
	dirty = s.reconcileAutoAdvancingRollouts(ctx) || dirty
	if time.Since(s.lastRefresh) >= 12*time.Second {
		s.refreshHealthCheckClocks(ctx)
		s.lastRefresh = time.Now()
		dirty = true
	}
	if dirty {
		s.rebuildFleetIndex(ctx)
	}
}

func (s *localSimulator) rebuildFleetIndex(ctx context.Context) {
	rebuilder := fleet.NewRebuilder(s.fleetIndex, fleet.NewCacheStore(s.client, s.scheme))
	if _, err := rebuilder.Rebuild(ctx); err != nil {
		slog.Warn("local simulator failed to rebuild fleet index", "error", err)
	}
}

func (s *localSimulator) reconcileRolloutAnnotations(ctx context.Context) bool {
	var list rolloutsv1alpha1.RolloutList
	if err := s.client.List(ctx, &list); err != nil {
		return false
	}
	changed := false
	for i := range list.Items {
		if s.reconcileOneRolloutAnnotation(ctx, &list.Items[i]) {
			changed = true
		}
	}
	return changed
}

func (s *localSimulator) reconcileOneRolloutAnnotation(ctx context.Context, ro *rolloutsv1alpha1.Rollout) bool {
	key := ro.Namespace + "/" + ro.Name
	if s.consumeAnnotation(ro.Annotations, "paprika.io/abort", s.lastAbort, key) {
		return s.runRolloutOp(key, "abort", s.applyRolloutAbortLocked(ctx, ro))
	}
	if s.consumeAnnotation(ro.Annotations, "paprika.io/switchback", s.lastSwitch, key) {
		return s.runRolloutOp(key, "switchback", s.applyRolloutSwitchbackLocked(ctx, ro))
	}
	if s.consumeAnnotation(ro.Annotations, "paprika.io/promote", s.lastPromote, key) {
		return s.runRolloutOp(key, "promote", s.applyRolloutPromoteLocked(ctx, ro))
	}
	return false
}

func (s *localSimulator) consumeAnnotation(ann map[string]string, name string, seen map[string]string, key string) bool {
	v := ann[name]
	if v == "" || v == seen[key] {
		return false
	}
	seen[key] = v
	return true
}

func (s *localSimulator) runRolloutOp(key, op string, err error) bool {
	if err != nil {
		slog.Warn("simulate rollout operation failed", "rollout", key, "op", op, "error", err)
		return false
	}
	return true
}

func (s *localSimulator) reconcileAutoAdvancingRollouts(ctx context.Context) bool {
	now := time.Now()
	changed := false
	apps := s.sim.AllApps()
	for i := range apps {
		app := &apps[i]
		if !app.AutoAdvance {
			continue
		}
		key := app.Namespace + "/" + app.Name + "-rollout"
		if last, ok := s.lastAutoStep[key]; ok && now.Sub(last) < 8*time.Second {
			continue
		}
		var ro rolloutsv1alpha1.Rollout
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Name + "-rollout"}, &ro); err != nil {
			continue
		}
		if ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseHealthy || ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseAborted {
			s.sim.UpdateApp(app.Namespace, app.Name, func(p *AppTelemetryProfile) { p.AutoAdvance = false })
			continue
		}
		s.lastAutoStep[key] = now
		if err := s.applyRolloutPromoteLocked(ctx, &ro); err == nil {
			changed = true
		}
	}
	return changed
}

func (s *localSimulator) reconcileAppSyncAnnotations(ctx context.Context) bool {
	var list pipelinesv1alpha1.ApplicationList
	if err := s.client.List(ctx, &list); err != nil {
		return false
	}
	changed := false
	for i := range list.Items {
		app := &list.Items[i]
		key := app.Namespace + "/" + app.Name
		v := app.Annotations["paprika.io/sync-requested"]
		if v == "" || v == s.lastSync[key] {
			continue
		}
		s.lastSync[key] = v
		if err := s.syncApplicationResourcesLocked(ctx, app); err != nil {
			slog.Warn("simulate app sync failed", "app", key, "error", err)
		} else {
			changed = true
		}
	}
	return changed
}

func (s *localSimulator) syncApplicationResourcesLocked(ctx context.Context, app *pipelinesv1alpha1.Application) error {
	if app.Name == "cart-service" {
		s.reconcileCartServiceDriftLocked(ctx, app.Namespace, app.Name)
	}
	app.Status.Synced = true
	app.Status.OutOfSync = 0
	for i := range app.Status.Resources {
		app.Status.Resources[i].Status = "Synced"
	}
	if err := s.client.Status().Update(ctx, app); err != nil {
		return fmt.Errorf("update synced application status: %w", err)
	}
	s.emitK8sEventLocked(ctx, app.Namespace, "Application", app.Name, corev1.EventTypeNormal, "SyncSucceeded", "Synced drifted manifests to desired snapshot revision "+app.Status.Revision)
	s.recordJournal(app.Namespace, app.Name, app.Spec.Project, journal.CategoryApply, "sync_application", "Application synced cleanly", journal.StatusPassed, "Resolved drift across Deployment and ConfigMap")
	s.emitInsightsChartEvent(ctx, "Synced "+app.Namespace+"/"+app.Name, "Drift resolved via Paprika Sync", "deployment", "info", app.Name, "")
	return nil
}

func (s *localSimulator) reconcileCartServiceDriftLocked(ctx context.Context, ns, name string) {
	var dep appsv1.Deployment
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &dep); err == nil {
		dep.Spec.Replicas = ptr.To(int32(3))
		if updErr := s.client.Update(ctx, &dep); updErr != nil {
			slog.Debug("sync deployment spec failed", "app", name, "error", updErr)
		}
		dep.Status.Replicas = 3
		dep.Status.ReadyReplicas = 3
		dep.Status.AvailableReplicas = 3
		dep.Status.UpdatedReplicas = 3
		if stErr := s.client.Status().Update(ctx, &dep); stErr != nil {
			slog.Debug("sync deployment status failed", "app", name, "error", stErr)
		}
	}
	var cm corev1.ConfigMap
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: name + "-config"}, &cm); err == nil && cm.Data != nil {
		cm.Data["ROUTING_MODE"] = "adaptive-cache-v2"
		if cmErr := s.client.Update(ctx, &cm); cmErr != nil {
			slog.Debug("sync configmap failed", "app", name, "error", cmErr)
		}
	}
}

func (s *localSimulator) applyRolloutPromoteLocked(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	now := time.Now().UTC()
	appName := rolloutAppName(ro)
	if ro.Spec.Strategy.Type == "BlueGreen" {
		return s.promoteBlueGreenLocked(ctx, ro, appName, now)
	}
	return s.promoteCanaryStepLocked(ctx, ro, appName, now)
}

func rolloutAppName(ro *rolloutsv1alpha1.Rollout) string {
	if n := ro.Labels["app.paprika.io/name"]; n != "" {
		return n
	}
	return ro.Spec.Target.Name
}

func (s *localSimulator) promoteBlueGreenLocked(ctx context.Context, ro *rolloutsv1alpha1.Rollout, appName string, now time.Time) error {
	prevActive := ro.Status.StableRS
	ro.Status.PreviousActiveRS = prevActive
	ro.Status.StableRS = ro.Status.CanaryRS
	ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseHealthy
	ro.Status.PromotedAt = ptr.To(metav1.NewTime(now))
	ro.Status.Message = "Blue-Green preview promoted to active service; previous RS kept warm for instant switchback"
	ro.Status.DecisionReceipts = prependReceipt(ro.Status.DecisionReceipts, &rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:        fmt.Sprintf("rcpt-bg-%d", now.Unix()),
		Stage:     "production",
		Outcome:   rolloutsv1alpha1.RolloutDecisionAllowed,
		Authority: rolloutsv1alpha1.RolloutAuthorityHumanApproval,
		Actor:     "local-operator",
		Reason:    "BlueGreenPromoted",
		Message:   ro.Status.Message,
		DecidedAt: metav1.NewTime(now),
	})
	if err := s.client.Status().Update(ctx, ro); err != nil {
		return fmt.Errorf("update blue-green rollout status: %w", err)
	}
	s.emitK8sEventLocked(ctx, ro.Namespace, "Rollout", ro.Name, corev1.EventTypeNormal, "BlueGreenPromoted", ro.Status.Message)
	s.recordJournal(ro.Namespace, appName, ro.Labels["paprika.io/project"], journal.CategoryRolloutGate, "bluegreen_promote", "Blue-Green rollout promoted to active", journal.StatusPassed, ro.Status.Message)
	s.emitInsightsChartEvent(ctx, "Blue-Green promoted: "+appName, ro.Status.Message, "deployment", "info", appName, "")
	return nil
}

func (s *localSimulator) promoteCanaryStepLocked(ctx context.Context, ro *rolloutsv1alpha1.Rollout, appName string, now time.Time) error {
	steps := ro.Spec.Strategy.Canary.Steps
	nextIdx := int(ro.Status.CurrentStepIndex) + 1
	if nextIdx >= len(steps) {
		nextIdx = len(steps) - 1
	}
	nextWeight := steps[nextIdx].SetWeight
	completed := nextWeight >= 100 || nextIdx == len(steps)-1
	stepIdx32 := clampStepInt32(nextIdx)

	ro.Status.CurrentStepIndex = stepIdx32
	ro.Status.CurrentStepWeight = nextWeight
	ro.Status.CurrentStepStartedAt = ptr.To(metav1.NewTime(now))
	ro.Status.Abort = false
	if completed {
		ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseHealthy
		ro.Status.Message = fmt.Sprintf("Canary rollout completed at 100%% traffic weight (%d/%d steps)", len(steps), len(steps))
	} else {
		ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseProgressing
		ro.Status.Message = fmt.Sprintf("Canary step %d/%d active at %d%% traffic weight", nextIdx+1, len(steps), nextWeight)
	}
	ro.Status.DecisionReceipts = prependReceipt(ro.Status.DecisionReceipts, &rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:            fmt.Sprintf("rcpt-step-%d", now.UnixNano()),
		Stage:         "production",
		StepIndex:     stepIdx32,
		TrafficWeight: nextWeight,
		Outcome:       rolloutsv1alpha1.RolloutDecisionAllowed,
		Authority:     rolloutsv1alpha1.RolloutAuthorityHumanApproval,
		Actor:         "local-operator",
		Reason:        "CanaryStepPromoted",
		Message:       ro.Status.Message,
		PassedChecks:  2,
		DecidedAt:     metav1.NewTime(now),
	})
	if err := s.client.Status().Update(ctx, ro); err != nil {
		return fmt.Errorf("update canary rollout status: %w", err)
	}

	s.sim.UpdateApp(ro.Namespace, appName, func(p *AppTelemetryProfile) {
		p.CanaryWeight = int(nextWeight)
		if completed {
			if p.CanaryImage != "" {
				p.StableImage = p.CanaryImage
			}
			p.AutoAdvance = false
			if !p.CanaryFailing {
				p.Healthy = true
				p.ErrorRatePct = 0.18
				p.P99LatencyMs = 42
			}
		}
	})
	s.syncAppStatusFromSimLocked(ctx, ro.Namespace, appName, completed)
	s.emitK8sEventLocked(ctx, ro.Namespace, "Rollout", ro.Name, corev1.EventTypeNormal, "CanaryWeightUpdated", ro.Status.Message)
	s.recordJournal(ro.Namespace, appName, ro.Labels["paprika.io/project"], journal.CategoryRolloutGate, "canary_promote", ro.Status.Message, journal.StatusPassed, fmt.Sprintf("weight=%d%% phase=%s", nextWeight, ro.Status.Phase))
	s.emitInsightsChartEvent(ctx, fmt.Sprintf("%s canary → %d%%", appName, nextWeight), ro.Status.Message, "deployment", "info", appName, "")
	return nil
}

func clampStepInt32(v int) int32 {
	if v < 0 {
		return 0
	}
	if v > 10000 {
		return 10000
	}
	return int32(v)
}

func (s *localSimulator) applyRolloutAbortLocked(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	now := time.Now().UTC()
	appName := ro.Labels["app.paprika.io/name"]
	if appName == "" {
		appName = ro.Spec.Target.Name
	}
	ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseAborted
	ro.Status.Abort = true
	ro.Status.CurrentStepWeight = 0
	ro.Status.CanaryReadyReplicas = 0
	ro.Status.Message = "Rollout aborted by operator; 100% traffic restored to stable revision and canary drained"
	ro.Status.DecisionReceipts = prependReceipt(ro.Status.DecisionReceipts, &rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:            fmt.Sprintf("rcpt-abort-%d", now.UnixNano()),
		Stage:         "production",
		StepIndex:     ro.Status.CurrentStepIndex,
		TrafficWeight: 0,
		Outcome:       rolloutsv1alpha1.RolloutDecisionAborted,
		Authority:     rolloutsv1alpha1.RolloutAuthorityHumanApproval,
		Actor:         "local-operator",
		Reason:        "ManualAbort",
		Message:       ro.Status.Message,
		DecidedAt:     metav1.NewTime(now),
	})
	if err := s.client.Status().Update(ctx, ro); err != nil {
		return fmt.Errorf("update aborted rollout status: %w", err)
	}

	// Heal canary pod & app telemetry back to healthy stable baseline so the
	// real Insights alert evaluator resolves firing alerts automatically!
	s.sim.UpdateApp(ro.Namespace, appName, func(p *AppTelemetryProfile) {
		p.CanaryWeight = 0
		p.CanaryFailing = false
		p.AutoAdvance = false
		p.Healthy = true
		p.DegradedReason = ""
		p.IncidentCode = ""
		p.ErrorRatePct = 0.16
		p.P99LatencyMs = 44
		p.PodRestarts = 0
	})
	s.setCanaryPodHealthLocked(ctx, ro.Namespace, appName, true)
	s.syncAppStatusFromSimLocked(ctx, ro.Namespace, appName, true)
	s.emitK8sEventLocked(ctx, ro.Namespace, "Rollout", ro.Name, corev1.EventTypeWarning, "RolloutAborted", ro.Status.Message)
	s.emitK8sEventLocked(ctx, ro.Namespace, "Application", appName, corev1.EventTypeNormal, "TrafficRestoredToStable", "Traffic drained off canary; error rate returning to 0.16% baseline")
	s.recordJournal(ro.Namespace, appName, ro.Labels["paprika.io/project"], journal.CategoryRollback, "rollout_abort", "Rollout aborted and rolled back to stable", journal.StatusPassed, ro.Status.Message)
	s.emitInsightsChartEvent(ctx, "Rollout aborted & rolled back: "+appName, ro.Status.Message, "deployment", "warning", appName, "")
	if s.streamEng != nil {
		s.streamEng.CompleteRolloutWatch("local-k8s", ro.Namespace, appName)
	}
	s.evaluateAppAlertRules(ctx, appName)
	return nil
}

func (s *localSimulator) applyRolloutSwitchbackLocked(ctx context.Context, ro *rolloutsv1alpha1.Rollout) error {
	now := time.Now().UTC()
	appName := rolloutAppName(ro)
	prev := ro.Status.PreviousActiveRS
	if prev == "" {
		prev = ro.Status.StableRS
	}
	ro.Status.StableRS, ro.Status.PreviousActiveRS = prev, ro.Status.StableRS
	ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseRolledBack
	ro.Status.Message = "Instant Blue-Green switchback completed; active service restored to " + ro.Status.StableRS
	ro.Status.DecisionReceipts = prependReceipt(ro.Status.DecisionReceipts, &rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:        fmt.Sprintf("rcpt-sb-%d", now.UnixNano()),
		Stage:     "production",
		Outcome:   rolloutsv1alpha1.RolloutDecisionAborted,
		Authority: rolloutsv1alpha1.RolloutAuthorityHumanApproval,
		Actor:     "local-operator",
		Reason:    "BlueGreenSwitchback",
		Message:   ro.Status.Message,
		DecidedAt: metav1.NewTime(now),
	})
	if err := s.client.Status().Update(ctx, ro); err != nil {
		return fmt.Errorf("update switchback rollout status: %w", err)
	}
	s.emitK8sEventLocked(ctx, ro.Namespace, "Rollout", ro.Name, corev1.EventTypeNormal, "BlueGreenSwitchback", ro.Status.Message)
	s.recordJournal(ro.Namespace, appName, ro.Labels["paprika.io/project"], journal.CategoryRollback, "bluegreen_switchback", "Blue-Green instant switchback completed", journal.StatusPassed, ro.Status.Message)
	s.emitInsightsChartEvent(ctx, "Blue-Green switchback: "+appName, ro.Status.Message, "deployment", "warning", appName, "")
	return nil
}

func (s *localSimulator) setCanaryPodHealthLocked(ctx context.Context, ns, appName string, healthy bool) {
	now := time.Now().UTC()
	var pods corev1.PodList
	if err := s.client.List(ctx, &pods, client.InNamespace(ns), client.MatchingLabels{"app.paprika.io/name": appName}); err != nil {
		return
	}
	profile, _ := s.sim.GetApp(ns, appName)
	for i := range pods.Items {
		pod := &pods.Items[i]
		isLast := i == len(pods.Items)-1
		if !healthy && !strings.Contains(pod.Name, "canary") && !isLast {
			continue
		}
		if healthy {
			markPodHealthy(pod, now)
		} else if isLast {
			markPodDegraded(pod, &profile, now)
		}
		if err := s.client.Status().Update(ctx, pod); err != nil {
			slog.Debug("update simulated pod status failed", "pod", pod.Name, "error", err)
		}
	}
}

func markPodHealthy(pod *corev1.Pod, now time.Time) {
	pod.Status.Message = ""
	for ci := range pod.Status.ContainerStatuses {
		pod.Status.ContainerStatuses[ci].Ready = true
		pod.Status.ContainerStatuses[ci].Started = ptr.To(true)
		pod.Status.ContainerStatuses[ci].RestartCount = 0
		pod.Status.ContainerStatuses[ci].State = corev1.ContainerState{
			Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now)},
		}
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue, Reason: "ContainersReady", LastTransitionTime: metav1.NewTime(now)}}
}

func markPodDegraded(pod *corev1.Pod, profile *AppTelemetryProfile, now time.Time) {
	pod.Status.Message = profile.DegradedReason
	if len(pod.Status.ContainerStatuses) > 0 {
		pod.Status.ContainerStatuses[0].Ready = false
		pod.Status.ContainerStatuses[0].RestartCount = clampStepInt32(max(1, profile.PodRestarts))
		reason := "CrashLoopBackOff"
		if profile.IncidentCode == "OOM_CRASHLOOP" {
			reason = "OOMKilled"
		}
		pod.Status.ContainerStatuses[0].State = corev1.ContainerState{
			Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: profile.DegradedReason},
		}
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse, Reason: "ContainersNotReady", Message: profile.DegradedReason, LastTransitionTime: metav1.NewTime(now)}}
}

func (s *localSimulator) syncAppStatusFromSimLocked(ctx context.Context, ns, appName string, completed bool) {
	now := time.Now().UTC()
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: appName}, &app); err != nil {
		return
	}
	profile, ok := s.sim.GetApp(ns, appName)
	if !ok {
		return
	}
	applyProfileToAppStatus(&app, &profile, completed, now)
	if err := s.client.Status().Update(ctx, &app); err != nil {
		slog.Debug("update simulated application status failed", "app", appName, "error", err)
	}
}

func applyProfileToAppStatus(app *pipelinesv1alpha1.Application, profile *AppTelemetryProfile, completed bool, now time.Time) {
	app.Status.CanaryWeight = profile.CanaryWeight
	app.Status.HealthChecks = buildHealthCheckResults(app.Name, profile, app.Spec.HealthChecks, app.Status.HealthChecks, now)
	if profile.Healthy {
		app.Status.Health = pipelinesv1alpha1.HealthHealthy
		app.Status.Phase = pipelinesv1alpha1.ApplicationCanarying
		if completed || profile.CanaryWeight == 0 || profile.CanaryWeight >= 100 {
			app.Status.Phase = pipelinesv1alpha1.ApplicationHealthy
		}
		for i := range app.Status.ResourceHealth {
			app.Status.ResourceHealth[i].Health = "Healthy"
		}
	} else {
		app.Status.Health = pipelinesv1alpha1.HealthDegraded
		app.Status.Phase = pipelinesv1alpha1.ApplicationDegraded
		for i := range app.Status.ResourceHealth {
			if strings.Contains(app.Status.ResourceHealth[i].Name, "canary") || app.Status.ResourceHealth[i].Kind == "Deployment" {
				app.Status.ResourceHealth[i].Health = "Degraded"
				app.Status.ResourceHealth[i].Message = profile.DegradedReason
			}
		}
	}
	app.Status.Conditions = []metav1.Condition{{
		Type:               string(app.Status.Phase),
		Status:             metav1.ConditionTrue,
		Reason:             conditionReason(app.Status.Health),
		Message:            conditionMessage(profile),
		LastTransitionTime: metav1.NewTime(now),
	}}
}

func (s *localSimulator) refreshHealthCheckClocks(ctx context.Context) {
	now := time.Now().UTC()
	var list pipelinesv1alpha1.ApplicationList
	if err := s.client.List(ctx, &list); err != nil {
		return
	}
	for i := range list.Items {
		app := &list.Items[i]
		if profile, ok := s.sim.GetApp(app.Namespace, app.Name); ok {
			app.Status.HealthChecks = buildHealthCheckResults(app.Name, &profile, app.Spec.HealthChecks, app.Status.HealthChecks, now)
			if err := s.client.Status().Update(ctx, app); err != nil {
				slog.Debug("refresh health check clock failed", "app", app.Name, "error", err)
			}
		}
	}
}

func (s *localSimulator) emitK8sEventLocked(ctx context.Context, ns, kind, name, evtType, reason, message string) {
	s.eventCounter++
	now := time.Now().UTC()
	ev := &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("sim-%s-%d-%d", strings.ToLower(name), now.Unix(), s.eventCounter),
			Namespace: ns,
		},
		InvolvedObject: corev1.ObjectReference{Kind: kind, Name: name, Namespace: ns},
		Type:           evtType,
		Reason:         reason,
		Message:        message,
		FirstTimestamp: metav1.NewTime(now),
		LastTimestamp:  metav1.NewTime(now),
		Count:          1,
		Source:         corev1.EventSource{Component: "paprika-local-simulator"},
	}
	if err := s.client.Create(ctx, ev); err != nil {
		slog.Debug("emit simulated k8s event failed", "reason", reason, "error", err)
	}
	s.publishFleetEventLocked(ctx, ns, kind, name, evtType, reason, message)
}

func (s *localSimulator) publishFleetEventLocked(ctx context.Context, ns, kind, name, evtType, reason, message string) {
	if s.broker == nil {
		return
	}
	evType := events.TypeApplication
	if strings.EqualFold(kind, "Rollout") {
		evType = events.TypeRollout
	}
	phase := "Healthy"
	if strings.EqualFold(evtType, corev1.EventTypeWarning) {
		phase = "Degraded"
	}
	payload, err := json.Marshal(events.EventPayload{
		ResourceType: kind,
		Namespace:    ns,
		Name:         name,
		Phase:        phase,
		Reason:       reason,
		Message:      message,
	})
	if err != nil {
		return
	}
	s.broker.Publish(ctx, events.TopicDashboard, &events.Event{
		Type:      evType,
		Payload:   payload,
		Timestamp: time.Now().UTC(),
	})
}

func (s *localSimulator) recordJournal(ns, app, project string, cat journal.EventCategory, op, title string, st journal.EventStatus, detail string) {
	if s.journal == nil {
		return
	}
	now := time.Now().UTC()
	if _, err := s.journal.Record(&journal.EventRecord{
		Namespace: ns, Application: app, Project: project,
		Category: cat, Operation: op, Title: title, Status: st,
		Actor: "local-simulator", Detail: detail, OccurredAt: now, RecordedAt: now,
	}); err != nil {
		slog.Debug("record simulated journal event failed", "op", op, "error", err)
	}
}

func (s *localSimulator) emitInsightsChartEvent(ctx context.Context, title, desc, category, severity, service, dashboardID string) {
	if dashboardID == "" {
		if p, ok := s.sim.FindAppByName(service); ok {
			dashboardID = p.DashboardID
		}
	}
	evID := fmt.Sprintf("evt-sim-%d", time.Now().UTC().UnixNano())
	body, err := json.Marshal(map[string]any{
		"id":          evID,
		"title":       title,
		"description": desc,
		"category":    category,
		"severity":    severity,
		"timestamp":   time.Now().UTC().Format(time.RFC3339),
		"tags":        []string{"local-sim", category, service},
		"dashboardId": dashboardID,
		"service":     service,
		"author":      "paprika-local-simulator",
		"source":      "deploy",
	})
	if err != nil {
		return
	}
	if reqErr := insightsReq(ctx, s.httpClient, http.MethodPut, s.insightsURL+"/api/events/"+evID, s.insightsTok, body); reqErr != nil {
		slog.Debug("emit insights chart event failed", "eventId", evID, "error", reqErr)
	}
}

func prependReceipt(existing []rolloutsv1alpha1.RolloutDecisionReceipt, next *rolloutsv1alpha1.RolloutDecisionReceipt) []rolloutsv1alpha1.RolloutDecisionReceipt {
	if next == nil {
		return existing
	}
	out := make([]rolloutsv1alpha1.RolloutDecisionReceipt, 0, len(existing)+1)
	out = append(out, *next)
	out = append(out, existing...)
	if len(out) > 16 {
		out = out[:16]
	}
	return out
}

// --- HTTP Control API (/api/local-sim/*) ---

func (s *localSimulator) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/api/local-sim/state", s.handleState)
	mux.HandleFunc("/api/local-sim/rollouts/trigger", s.handleTriggerRollout)
	mux.HandleFunc("/api/local-sim/rollouts/action", s.handleRolloutAction)
	mux.HandleFunc("/api/local-sim/scenarios/", s.handleScenario)
	mux.HandleFunc("/api/local-sim/events/emit", s.handleEmitEvent)
}

func (s *localSimulator) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.sim.Snapshot()
	var ros rolloutsv1alpha1.RolloutList
	if err := s.client.List(r.Context(), &ros); err == nil {
		items := make([]map[string]any, 0, len(ros.Items))
		for i := range ros.Items {
			ro := &ros.Items[i]
			items = append(items, map[string]any{
				"namespace": ro.Namespace,
				"name":      ro.Name,
				"app":       ro.Labels["app.paprika.io/name"],
				"strategy":  ro.Spec.Strategy.Type,
				"phase":     string(ro.Status.Phase),
				"weight":    ro.Status.CurrentStepWeight,
				"step":      ro.Status.CurrentStepIndex,
				"message":   ro.Status.Message,
			})
		}
		snap["rollouts"] = items
	}
	writeJSONResp(w, http.StatusOK, snap)
}

func (s *localSimulator) handleTriggerRollout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Namespace   string `json:"namespace"`
		App         string `json:"app"`
		Mode        string `json:"mode"` // "healthy" or "failing"
		Version     string `json:"version"`
		AutoAdvance bool   `json:"autoAdvance"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.Namespace == "" {
		req.Namespace = "commerce"
	}
	if req.App == "" {
		req.App = "checkout-api"
	}
	if req.Version == "" {
		req.Version = fmt.Sprintf("v2.%d.0-sim", time.Now().Unix()%90+10)
	}
	failing := strings.EqualFold(req.Mode, "failing")

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.triggerRolloutLocked(r.Context(), req.Namespace, req.App, req.Version, failing, req.AutoAdvance); err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.rebuildFleetIndex(r.Context())
	writeJSONResp(w, http.StatusOK, map[string]any{"status": "triggered", "app": req.Namespace + "/" + req.App, "version": req.Version, "failing": failing, "autoAdvance": req.AutoAdvance})
}

func (s *localSimulator) triggerRolloutLocked(ctx context.Context, ns, appName, version string, failing, autoAdvance bool) error {
	now := time.Now().UTC()
	roName := appName + "-rollout"
	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: ns, Name: roName}, &ro); err != nil {
		return fmt.Errorf("rollout %s/%s not found: %w", ns, roName, err)
	}

	if ro.Spec.Strategy.Type == "BlueGreen" {
		ro.Status.Phase = rolloutsv1alpha1.RolloutPhasePaused
		ro.Status.PreviewHealthyAt = ptr.To(metav1.NewTime(now))
		ro.Status.Message = fmt.Sprintf("Blue-Green preview %s deployed and verified healthy; awaiting Promote or Switchback", version)
		ro.Status.Abort = false
	} else {
		ro.Status.CurrentStepIndex = 0
		ro.Status.CurrentStepWeight = 10
		ro.Status.CurrentStepStartedAt = ptr.To(metav1.NewTime(now))
		ro.Status.Abort = false
		if failing {
			ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseDegraded
			ro.Status.Message = fmt.Sprintf("Canary %s started at 10%% and degraded: 5xx error ratio spiked to 14.2%% (> 2.0%%)", version)
		} else {
			ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseProgressing
			ro.Status.Message = fmt.Sprintf("Canary %s started at 10%% traffic weight (healthy)", version)
		}
	}
	ro.Status.DecisionReceipts = prependReceipt(ro.Status.DecisionReceipts, &rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:              fmt.Sprintf("rcpt-trig-%d", now.UnixNano()),
		ReleaseRevision: version,
		Stage:           "production",
		StepIndex:       ro.Status.CurrentStepIndex,
		TrafficWeight:   ro.Status.CurrentStepWeight,
		Outcome:         decisionOutcome(!failing),
		Authority:       rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
		Reason:          "LocalSimRolloutTriggered",
		Message:         ro.Status.Message,
		DecidedAt:       metav1.NewTime(now),
	})
	if err := s.client.Status().Update(ctx, &ro); err != nil {
		return fmt.Errorf("update triggered rollout status: %w", err)
	}

	s.sim.UpdateApp(ns, appName, func(p *AppTelemetryProfile) {
		p.CanaryImage = fmt.Sprintf("ghcr.io/acme/%s:%s", appName, version)
		p.CanaryWeight = int(ro.Status.CurrentStepWeight)
		p.CanaryFailing = failing
		p.AutoAdvance = autoAdvance && !failing
		if failing {
			p.Healthy = false
			p.ErrorRatePct = 14.2
			p.P99LatencyMs = 690
			p.PodRestarts = 4
			p.IncidentCode = "CANARY_5XX_SPIKE"
			p.DegradedReason = fmt.Sprintf("Canary %s returning HTTP 503 due to connection pool saturation", version)
		} else {
			p.Healthy = true
			p.ErrorRatePct = 0.19
			p.P99LatencyMs = 39
			p.PodRestarts = 0
			p.IncidentCode = ""
			p.DegradedReason = ""
		}
	})
	s.setCanaryPodHealthLocked(ctx, ns, appName, !failing)
	s.syncAppStatusFromSimLocked(ctx, ns, appName, false)
	evtType := corev1.EventTypeNormal
	if failing {
		evtType = corev1.EventTypeWarning
	}
	s.emitK8sEventLocked(ctx, ns, "Rollout", roName, evtType, "RolloutTriggered", ro.Status.Message)
	s.recordJournal(ns, appName, ro.Labels["paprika.io/project"], journal.CategoryRolloutGate, "trigger_rollout", "Triggered rollout "+version, statusForBool(!failing), ro.Status.Message)
	s.emitInsightsChartEvent(ctx, fmt.Sprintf("Rollout %s triggered (%s)", version, appName), ro.Status.Message, "deployment", severityForBool(!failing), appName, "")
	if s.streamEng != nil {
		s.streamEng.EnsureRolloutWatch("local-k8s", ns, roName, appName, "stable", "canary", version)
		if failing {
			_, _ = s.streamEng.NotifyApplicationHealth(
				&stream.EntityKey{Cluster: "local-k8s", Namespace: ns, Application: appName, Kind: "Rollout", Name: roName},
				"Degraded", "Degraded", "CanaryRegression", ro.Status.Message,
			)
		}
	}
	s.evaluateAppAlertRules(ctx, appName)
	return nil
}

func (s *localSimulator) handleRolloutAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Action    string `json:"action"` // promote, abort, switchback
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var ro rolloutsv1alpha1.Rollout
	if err := s.client.Get(r.Context(), client.ObjectKey{Namespace: req.Namespace, Name: req.Name}, &ro); err != nil {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	var err error
	switch req.Action {
	case "promote":
		err = s.applyRolloutPromoteLocked(r.Context(), &ro)
	case "abort":
		err = s.applyRolloutAbortLocked(r.Context(), &ro)
	case "switchback":
		err = s.applyRolloutSwitchbackLocked(r.Context(), &ro)
	default:
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "unknown action"})
		return
	}
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.rebuildFleetIndex(r.Context())
	writeJSONResp(w, http.StatusOK, map[string]string{"status": "ok", "action": req.Action})
}

func (s *localSimulator) handleScenario(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/local-sim/scenarios/")
	s.mu.Lock()
	defer s.mu.Unlock()

	var err error
	switch name {
	case "canary-bad-release":
		err = s.triggerRolloutLocked(r.Context(), "commerce", "checkout-api", "v2.15.0-rc3", true, false)
	case "canary-healthy-release":
		err = s.triggerRolloutLocked(r.Context(), "platform", "edge-gateway", "v3.5.0", false, true)
	case "bluegreen-preview":
		err = s.triggerRolloutLocked(r.Context(), "payments", "payments-ledger", "v4.10.0", false, false)
	case "oom-crashloop":
		err = s.injectOOMCrashLoopLocked(r.Context(), "payments", "payments-ledger")
	case "db-latency-spike":
		err = s.injectDBLatencyLocked(r.Context(), "commerce", "checkout-api")
	case "recover-all":
		err = s.recoverAllLocked(r.Context())
	default:
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "unknown scenario " + name})
		return
	}
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.sim.SetScenario(name)
	s.rebuildFleetIndex(r.Context())
	writeJSONResp(w, http.StatusOK, map[string]string{"status": "applied", "scenario": name})
}

func (s *localSimulator) injectOOMCrashLoopLocked(ctx context.Context, ns, appName string) error {
	s.sim.UpdateApp(ns, appName, func(p *AppTelemetryProfile) {
		p.Healthy = false
		p.PodRestarts = 7
		p.ErrorRatePct = 6.8
		p.P99LatencyMs = 420
		p.MemoryMiB = 1020
		p.IncidentCode = "OOM_CRASHLOOP"
		p.DegradedReason = "Pod OOMKilled (RSS 1020Mi exceeded 1Gi limit); 7 restarts in 5m"
	})
	s.setCanaryPodHealthLocked(ctx, ns, appName, false)
	s.syncAppStatusFromSimLocked(ctx, ns, appName, false)
	s.emitK8sEventLocked(ctx, ns, "Pod", appName+"-7f8c9b4d5-c3m7", corev1.EventTypeWarning, "OOMKilling", "Memory cgroup out of memory: Killed process ledger (RSS 1020Mi / 1Gi limit)")
	s.emitK8sEventLocked(ctx, ns, "Application", appName, corev1.EventTypeWarning, "CrashLoopBackOff", "Pod restart storm detected on "+appName+" (7 restarts)")
	s.recordJournal(ns, appName, "payments", journal.CategoryHealth, "oom_crashloop", "OOMKilled pod restart storm injected", journal.StatusFailed, "RSS hit 1Gi container limit; Payments Ledger Pod Restart Storm alert triggered")
	s.emitInsightsChartEvent(ctx, "OOMKill CrashLoop on "+appName, "Container killed by cgroup OOM (1020Mi/1Gi); 7 restarts", "incident", "critical", appName, "")
	if s.streamEng != nil {
		_, _ = s.streamEng.NotifyApplicationHealth(
			&stream.EntityKey{Cluster: "local-k8s", Namespace: ns, Application: appName, Kind: "Pod", Name: appName + "-7f8c9b4d5-c3m7", Pod: appName + "-7f8c9b4d5-c3m7"},
			"Degraded", "Degraded", "OOMKilled", "RSS 1020Mi exceeded 1Gi limit; 7 restarts in 5m",
		)
	}
	s.evaluateAppAlertRules(ctx, appName)
	return nil
}

func (s *localSimulator) injectDBLatencyLocked(ctx context.Context, ns, appName string) error {
	s.sim.UpdateApp(ns, appName, func(p *AppTelemetryProfile) {
		p.Healthy = false
		p.ErrorRatePct = 3.6
		p.P99LatencyMs = 820
		p.IncidentCode = "DB_LATENCY_SPIKE"
		p.DegradedReason = "Downstream postgres-primary replication lag & connection wait spiked p99 to 820ms"
	})
	s.syncAppStatusFromSimLocked(ctx, ns, appName, false)
	s.emitK8sEventLocked(ctx, ns, "Application", appName, corev1.EventTypeWarning, "HealthCheckSlow", "HTTP /deepcheck latency reached 820ms (SLO budget 250ms)")
	s.recordJournal(ns, appName, "commerce", journal.CategoryHealth, "db_latency", "Downstream DB latency spike detected", journal.StatusFailed, "p99 latency rose to 820ms across checkout-api")
	s.emitInsightsChartEvent(ctx, "DB latency spike on "+appName, "postgres-primary connection contention raised p99 to 820ms", "incident", "warning", appName, "")
	if s.streamEng != nil {
		_, _ = s.streamEng.NotifyApplicationHealth(
			&stream.EntityKey{Cluster: "local-k8s", Namespace: ns, Application: appName, Kind: "Application", Name: appName},
			"Degraded", "Degraded", "DBLatencySpike", "postgres-primary connection contention raised p99 to 820ms",
		)
	}
	s.evaluateAppAlertRules(ctx, appName)
	return nil
}

func (s *localSimulator) recoverAllLocked(ctx context.Context) error {
	apps := s.sim.AllApps()
	for i := range apps {
		a := &apps[i]
		s.sim.UpdateApp(a.Namespace, a.Name, func(p *AppTelemetryProfile) {
			p.Healthy = true
			p.CanaryFailing = false
			p.AutoAdvance = false
			p.DegradedReason = ""
			p.IncidentCode = ""
			p.ErrorRatePct = 0.14
			p.P99LatencyMs = 38
			p.PodRestarts = 0
		})
		s.setCanaryPodHealthLocked(ctx, a.Namespace, a.Name, true)
		s.syncAppStatusFromSimLocked(ctx, a.Namespace, a.Name, true)
		var ro rolloutsv1alpha1.Rollout
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: a.Namespace, Name: a.Name + "-rollout"}, &ro); err == nil {
			if ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseDegraded {
				ro.Status.Phase = rolloutsv1alpha1.RolloutPhaseHealthy
				ro.Status.CurrentStepWeight = 0
				ro.Status.Message = "Recovered to stable healthy baseline"
				if stErr := s.client.Status().Update(ctx, &ro); stErr != nil {
					slog.Debug("recover rollout status failed", "rollout", ro.Name, "error", stErr)
				}
			}
		}
	}
	s.emitK8sEventLocked(ctx, "commerce", "Application", "checkout-api", corev1.EventTypeNormal, "Recovered", "All fleet services recovered to healthy baseline; firing alerts resolving")
	s.emitInsightsChartEvent(ctx, "Fleet recovered to healthy baseline", "All injected incidents cleared; firing alerts resolving to normal", "deployment", "info", "checkout-api", "checkout-api-overview")
	s.syncStreamRecovery(ctx)
	return nil
}

func (s *localSimulator) syncStreamRecovery(ctx context.Context) {
	if s.streamEng != nil {
		guards := s.streamEng.RolloutGuardian().Active()
		for i := range guards {
			g := &guards[i]
			s.streamEng.CompleteRolloutWatch(g.Cluster, g.Namespace, g.Application)
		}
		breakers := s.streamEng.WaveBreakers().List()
		for i := range breakers {
			wb := &breakers[i]
			if wb.State == stream.WaveBreakerTripped {
				_, _ = s.streamEng.WaveBreakers().Reset(wb.ID, "local-lab", "Fleet recovered to healthy baseline")
			}
		}
	}
	s.evaluateAppAlertRules(ctx, "")
}

func (s *localSimulator) evaluateAppAlertRules(ctx context.Context, appName string) {
	if s.insightsURL == "" {
		return
	}
	rulesByApp := map[string][]string{
		"checkout-api":          {"checkout-high-5xx", "checkout-p99-latency", "checkout-pod-restarts", "checkout-trace-db-span-errors", "checkout-trace-tail-latency"},
		"payments-ledger":       {"payments-pod-restarts", "payments-p99-latency"},
		"search-indexer":        {"search-shard-latency", "search-shard-trace-fanout"},
		"edge-gateway":          {"edge-gateway-errors"},
		"inventory-worker":      {"inventory-worker-latency"},
		"paprika-control-plane": {"control-plane-p99-latency"},
	}
	var targets []string
	if appName != "" {
		targets = rulesByApp[appName]
	} else {
		for _, ids := range rulesByApp {
			targets = append(targets, ids...)
		}
	}
	for _, ruleID := range targets {
		if err := insightsReq(ctx, s.httpClient, http.MethodPost, s.insightsURL+"/api/alert-rules/"+ruleID+"/evaluate", s.insightsTok, []byte(`{}`)); err != nil {
			slog.Debug("local simulator alert evaluation skipped", "rule", ruleID, "error", err)
		}
	}
}

func (s *localSimulator) handleEmitEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Category    string `json:"category"`
		Severity    string `json:"severity"`
		Service     string `json:"service"`
		DashboardID string `json:"dashboardId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.Title == "" {
		req.Title = "Operator annotation from Local Lab"
	}
	if req.Category == "" {
		req.Category = "deployment"
	}
	if req.Severity == "" {
		req.Severity = "info"
	}
	if req.Service == "" {
		req.Service = "checkout-api"
	}
	s.emitInsightsChartEvent(r.Context(), req.Title, req.Description, req.Category, req.Severity, req.Service, req.DashboardID)
	writeJSONResp(w, http.StatusOK, map[string]string{"status": "emitted"})
}

func decisionOutcome(ok bool) rolloutsv1alpha1.RolloutDecisionOutcome {
	if ok {
		return rolloutsv1alpha1.RolloutDecisionAllowed
	}
	return rolloutsv1alpha1.RolloutDecisionBlocked
}

func statusForBool(ok bool) journal.EventStatus {
	if ok {
		return journal.StatusPassed
	}
	return journal.StatusFailed
}

func severityForBool(ok bool) string {
	if ok {
		return "info"
	}
	return "critical"
}
