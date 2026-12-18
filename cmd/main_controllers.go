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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	k8sevents "k8s.io/client-go/tools/events"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/api/events"
	"github.com/benebsworth/paprika/internal/arcobserver"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/conftest"
	clusterscontroller "github.com/benebsworth/paprika/internal/controller/clusters"
	corecontroller "github.com/benebsworth/paprika/internal/controller/core"
	featureflagscontroller "github.com/benebsworth/paprika/internal/controller/featureflags"
	observecontroller "github.com/benebsworth/paprika/internal/controller/observe"
	controller "github.com/benebsworth/paprika/internal/controller/pipelines"
	progress "github.com/benebsworth/paprika/internal/controller/pipelines/progress"
	policycontroller "github.com/benebsworth/paprika/internal/controller/policy"
	rolloutscontroller "github.com/benebsworth/paprika/internal/controller/rollouts"
	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/gates"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/health"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/observabilitygateway"
	"github.com/benebsworth/paprika/internal/ratelimit"
	reposerverclient "github.com/benebsworth/paprika/internal/reposerverclient"
	"github.com/benebsworth/paprika/internal/sharding"
	"github.com/benebsworth/paprika/internal/stream"
	"github.com/benebsworth/paprika/internal/syncwindow"
	"github.com/benebsworth/paprika/internal/traffic"
	webhookclustersv1alpha1 "github.com/benebsworth/paprika/internal/webhook/clusters/v1alpha1"
	webhookcorev1alpha1 "github.com/benebsworth/paprika/internal/webhook/core/v1alpha1"
	webhookfeatureflagsv1alpha1 "github.com/benebsworth/paprika/internal/webhook/featureflags/v1alpha1"
	webhookobservabilityv1alpha1 "github.com/benebsworth/paprika/internal/webhook/observability/v1alpha1"
	webhookpipelinesv1alpha1 "github.com/benebsworth/paprika/internal/webhook/pipelines/v1alpha1"
	webhookpolicyv1alpha1 "github.com/benebsworth/paprika/internal/webhook/policy/v1alpha1"
	webhookprovidersv1alpha1 "github.com/benebsworth/paprika/internal/webhook/providers/v1alpha1"
	webhookrollouts "github.com/benebsworth/paprika/internal/webhook/rollouts/v1alpha1"
)

// legacyEventRecorderAdapter bridges the new k8sevents.EventRecorder API to the
// legacy record.EventRecorder interface used by existing reconcilers.
// TODO(GBP-030): migrate reconcilers to k8sevents.EventRecorder and remove this adapter.
type legacyEventRecorderAdapter struct {
	rec k8sevents.EventRecorder
}

func newLegacyEventRecorder(rec k8sevents.EventRecorder) record.EventRecorder {
	return &legacyEventRecorderAdapter{rec: rec}
}

func (a *legacyEventRecorderAdapter) Event(object runtime.Object, eventtype, reason, message string) {
	a.rec.Eventf(object, nil, eventtype, reason, reason, "%s", message)
}

func (a *legacyEventRecorderAdapter) Eventf(object runtime.Object, eventtype, reason, messageFmt string, args ...interface{}) {
	a.rec.Eventf(object, nil, eventtype, reason, reason, messageFmt, args...)
}

func (a *legacyEventRecorderAdapter) AnnotatedEventf(object runtime.Object, annotations map[string]string, eventtype, reason, messageFmt string, args ...interface{}) {
	_ = annotations
	a.rec.Eventf(object, nil, eventtype, reason, reason, messageFmt, args...)
}

// manifestCache is the smallest cache surface needed by controllers that render
// templates through the cached renderer.
type manifestCache interface {
	cache.Getter
	cache.Setter
}

func setupOperatorControllers(ctx context.Context, mgr ctrl.Manager, k8sClient kubernetes.Interface, operatorNamespace string, deps *operatorDependencies, projectValidator *governance.ProjectValidator, policyEvaluator *governance.PolicyEvaluator, rateLimiter *ratelimit.ControllerRateLimit, tuning controllerTuning, enableWebhooks bool, capacityRegistry *dataprovider.Registry) error {
	if err := registerProjectLabelIndexers(ctx, mgr); err != nil {
		return fmt.Errorf("register project label indexers: %w", err)
	}

	if err := setupPipelineControllers(ctx, mgr, k8sClient, operatorNamespace, deps, projectValidator, policyEvaluator, rateLimiter, tuning); err != nil {
		return fmt.Errorf("setup pipeline controllers: %w", err)
	}

	if err := setupNotificationController(mgr, deps.broker); err != nil {
		return fmt.Errorf("setup notification controller: %w", err)
	}

	if err := setupWebhooks(mgr, enableWebhooks, operatorNamespace, capacityRegistry, observabilityConfigValidator()); err != nil {
		return fmt.Errorf("setup webhooks: %w", err)
	}

	if err := setupCoreControllers(mgr); err != nil {
		return fmt.Errorf("setup core controllers: %w", err)
	}
	if err := setupARCObserver(mgr); err != nil {
		return fmt.Errorf("setup ARC observer: %w", err)
	}
	if err := (&observecontroller.ProviderDiscoveryReconciler{}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup observability provider discovery controller: %w", err)
	}
	// +kubebuilder:scaffold:builder

	return setupOperatorHealthChecks(mgr, fleetReadyChecker(deps.fleetReader))
}

func setupOperatorHealthChecks(mgr ctrl.Manager, fleetReady healthz.Checker) error {
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return fmt.Errorf("failed to set up health check: %w", err)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return fmt.Errorf("failed to set up ready check: %w", err)
	}
	if err := mgr.AddReadyzCheck("fleet-index", fleetReady); err != nil {
		return fmt.Errorf("failed to set up fleet index ready check: %w", err)
	}
	return nil
}

func setupARCObserver(mgr ctrl.Manager) error {
	cfg, err := arcobserver.ParseConfig(os.Getenv("PAPRIKA_ARC_OBSERVER_CONFIG"))
	if err != nil {
		return fmt.Errorf("parse ARC observer configuration: %w", err)
	}
	if len(cfg.Sources) == 0 {
		return nil
	}
	publisher, err := arcobserver.NewHTTPPublisher(cfg, os.Getenv("PAPRIKA_ARC_OBSERVER_TOKEN_FILE"), nil)
	if err != nil {
		return fmt.Errorf("configure ARC observer publisher: %w", err)
	}
	// Same REST configuration and ServiceAccount as the manager; no new grants.
	dc, err := dynamic.NewForConfig(mgr.GetConfig())
	if err != nil {
		return arcobserver.ErrInvalidConfig
	}
	if err := mgr.Add(&arcobserver.Runner{Config: cfg, Collector: arcobserver.KubernetesCollector{Client: dc, Usage: cfg.Usage}, Publisher: publisher, Log: ctrl.Log.WithName("arc-observer")}); err != nil {
		return fmt.Errorf("register ARC observer: %w", err)
	}
	return nil
}

func setupPipelineControllers(ctx context.Context, mgr ctrl.Manager, k8sClient kubernetes.Interface, operatorNamespace string, deps *operatorDependencies, projectValidator *governance.ProjectValidator, policyEvaluator *governance.PolicyEvaluator, rateLimiter *ratelimit.ControllerRateLimit, tuning controllerTuning) error {
	controllers := []struct {
		name  string
		setup func() error
	}{
		{"analysisrun", func() error { return setupAnalysisRunController(mgr, k8sClient, operatorNamespace, deps.broker) }},
		{"pipeline", func() error {
			return setupPipelineController(mgr, k8sClient, operatorNamespace, deps.shardFilter, deps.broker, deps.pipelineRunRecorder, tuning.pipelineMaxConcurrent)
		}},
		{"stage", func() error { return setupStageController(mgr, deps.shardFilter, tuning.stageMaxConcurrent) }},
		{"conftestpolicy", func() error { return setupConftestPolicyController(mgr) }},
		{"release", func() error {
			return setupReleaseController(ctx, mgr, k8sClient, operatorNamespace, deps.cache, deps.shardFilter, rateLimiter, projectValidator, policyEvaluator, deps.broker, deps.repoServerAddr, tuning.releaseMaxConcurrent, deps.satelliteTasks)
		}},
		{"rollout", func() error {
			return setupRolloutController(ctx, mgr, k8sClient, operatorNamespace, deps.shardFilter, rateLimiter, projectValidator, policyEvaluator, deps.broker, deps.streamEngine)
		}},
		{"template", func() error { return setupTemplateController(mgr, deps.shardFilter) }},
		{"applicationset", func() error { return setupApplicationSetController(mgr, deps.shardFilter) }},
		{"artifact", func() error { return setupArtifactController(mgr, deps.shardFilter) }},
		{"application", func() error {
			return setupApplicationController(ctx, mgr, k8sClient, operatorNamespace, deps.cache, deps.shardFilter, rateLimiter, projectValidator, deps.broker, deps.repoServerAddr, deps.streamEngine, tuning)
		}},
	}

	for _, c := range controllers {
		if err := c.setup(); err != nil {
			return fmt.Errorf("failed to create controller %s: %w", c.name, err)
		}
	}
	return nil
}

func setupNotificationController(mgr ctrl.Manager, broker *events.Broker) error {
	if err := controller.NewNotificationConfigReconciler(nil, broker, controller.NewNotificationSender(), nil, clock.Real{}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("failed to create controller notification: %w", err)
	}
	return nil
}

func setupPipelineController(mgr ctrl.Manager, k8sClient kubernetes.Interface, operatorNamespace string, shardFilter *sharding.Filter, broker *events.Broker, executionJournal journal.PipelineRunRecorder, maxConcurrent int) error {
	if err := (&controller.PipelineReconciler{
		APIReader: mgr.GetAPIReader(),
		Scheme:    mgr.GetScheme(),
		K8sClient: k8sClient, Namespace: operatorNamespace,
		WorkflowEngine:       workflowRunnerAdapter{engine.NewWorkflowEngine(k8sClient, operatorNamespace)},
		ShardFilter:          shardFilter,
		Clock:                clock.Real{},
		EventBroker:          broker,
		ExecutionJournal:     executionJournal,
		MaxConcurrentWorkers: maxConcurrent,
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up pipeline controller: %w", err)
	}
	return nil
}

// workflowRunnerAdapter adapts the engine.WorkflowEngine to the controller.PipelineRunner
// interface while converting engine.StepProgress to controller progress callback types.
type workflowRunnerAdapter struct {
	engine *engine.WorkflowEngine
}

func (a workflowRunnerAdapter) RunPipeline(ctx context.Context, pipeline *pipelinesv1alpha1.Pipeline, onProgress progress.StepProgressCallback) ([]pipelinesv1alpha1.StepStatus, error) {
	statuses, err := a.engine.RunPipeline(ctx, pipeline, func(ctx context.Context, _ *pipelinesv1alpha1.Pipeline, progress engine.StepProgress) {
		if onProgress != nil {
			onProgress(ctx, pipeline, pipelinesv1alpha1.StepStatus{
				Name:        progress.Name,
				Phase:       progress.Phase,
				StartedAt:   progress.StartedAt,
				CompletedAt: progress.CompletedAt,
			})
		}
	})
	if err != nil {
		return nil, fmt.Errorf("run pipeline: %w", err)
	}
	return statuses, nil
}

func setupStageController(mgr ctrl.Manager, shardFilter *sharding.Filter, maxConcurrent int) error {
	if err := (&controller.StageReconciler{
		Scheme:               mgr.GetScheme(),
		ShardFilter:          shardFilter,
		Clock:                clock.Real{},
		MaxConcurrentWorkers: maxConcurrent,
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up stage controller: %w", err)
	}
	return nil
}

func setupConftestPolicyController(mgr ctrl.Manager) error {
	if err := (&controller.ConftestPolicyReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up conftestpolicy controller: %w", err)
	}
	return nil
}

func newTrafficRouter(cfg *pipelinesv1alpha1.TrafficRouter, client dynamic.Interface, stableSvc, canarySvc, ns string) (traffic.WeightRouter, error) {
	router, err := traffic.NewRouter(cfg, client, stableSvc, canarySvc, ns)
	if err != nil {
		return nil, fmt.Errorf("create traffic router: %w", err)
	}
	return router, nil
}

func newDynamicClientForManager(mgr ctrl.Manager) (dynamic.Interface, error) {
	dc, err := dynamic.NewForConfig(mgr.GetConfig())
	if err != nil {
		return nil, fmt.Errorf("create dynamic client: %w", err)
	}
	return dc, nil
}

func newTemplateRenderer(ctx context.Context, mgr ctrl.Manager, cacheClient manifestCache, workDir, repoServerAddr string, opts ...engine.RepoServerRendererOption) *engine.RepoServerRenderer {
	_ = ctx // reserved for future cancellation/observability
	base := engine.NewHelmSDKRendererWithClient(workDir, mgr.GetClient())
	cached := engine.NewCachedTemplateRenderer(base, cacheClient, workDir, 0)
	return engine.NewRepoServerRenderer(reposerverclient.New(repoServerAddr), cached, opts...)
}

func clientsetFromInterface(k8sClient kubernetes.Interface) (*kubernetes.Clientset, error) {
	cs, ok := k8sClient.(*kubernetes.Clientset)
	if !ok {
		return nil, fmt.Errorf("expected *kubernetes.Clientset, got %T", k8sClient)
	}
	return cs, nil
}

func setupReleaseController(ctx context.Context, mgr ctrl.Manager, k8sClient kubernetes.Interface, operatorNamespace string, cacheClient manifestCache, shardFilter *sharding.Filter, rateLimiter *ratelimit.ControllerRateLimit, projectValidator *governance.ProjectValidator, policyEvaluator *governance.PolicyEvaluator, broker *events.Broker, repoServerAddr string, maxConcurrent int, satelliteTasks controller.SatelliteTaskDispatcher) error {
	dynamicClient, err := newDynamicClientForManager(mgr)
	if err != nil {
		return fmt.Errorf("create dynamic client for release controller: %w", err)
	}
	renderer := newTemplateRenderer(ctx, mgr, cacheClient, "/tmp/paprika-helm", repoServerAddr)
	clusterMgr := controller.NewClusterConnectionPoolWithContext(ctx, mgr.GetClient(), mgr.GetConfig())
	clusterMgr.Clock = clock.Real{}
	releaseRec := controller.NewReleaseReconciler(mgr.GetClient())
	releaseRec.Scheme = mgr.GetScheme()
	releaseRec.K8sClient = k8sClient
	releaseRec.Namespace = operatorNamespace
	releaseRec.DynamicClient = dynamicClient
	releaseRec.RestConfig = mgr.GetConfig()
	if disc, discErr := discovery.NewDiscoveryClientForConfig(mgr.GetConfig()); discErr == nil {
		releaseRec.Resolver = engine.NewCachedGVRResolver(disc)
	}
	releaseRec.ClusterMgr = clusterMgr
	if satelliteTasks != nil {
		// A typed-nil dispatcher in the interface would answer Connected and then
		// panic on Dispatch, so the field stays unset when there is none.
		releaseRec.SatelliteTasks = satelliteTasks
	}
	releaseRec.Clock = clock.Real{}
	releaseRec.GateExecutor = gates.NewExecutor(http.DefaultClient)
	releaseRec.ApprovalGateEvaluator = gates.NewApprovalGateEvaluator(http.DefaultClient)
	releaseRec.Analyzer = analysis.NewCELAnalyzer(k8sClient, operatorNamespace, mgr.GetConfig(), http.DefaultClient)
	releaseRec.TemplateRenderer = renderer
	releaseRec.TrafficRouterFactory = newTrafficRouter
	releaseRec.ShardFilter = shardFilter
	releaseRec.RateLimiter = rateLimiter
	releaseRec.EventRecorder = newLegacyEventRecorder(mgr.GetEventRecorder("release-controller"))
	releaseRec.ProjectValidator = projectValidator
	releaseRec.PolicyEvaluator = policyEvaluator
	releaseRec.ConftestEvaluator = conftest.NewEvaluator(mgr.GetClient())
	releaseRec.EventBroker = broker
	releaseRec.MaxConcurrentWorkers = maxConcurrent
	if err := releaseRec.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up release controller: %w", err)
	}
	return nil
}

func setupRolloutController(ctx context.Context, mgr ctrl.Manager, k8sClient kubernetes.Interface, _ string, shardFilter *sharding.Filter, _ *ratelimit.ControllerRateLimit, _ *governance.ProjectValidator, _ *governance.PolicyEvaluator, broker *events.Broker, streamEngine *stream.Engine) error {
	_ = shardFilter // rollouts inherit the namespace of their parent Release; sharding is applied there.
	dynamicClient, err := newDynamicClientForManager(mgr)
	if err != nil {
		return fmt.Errorf("create dynamic client for rollout controller: %w", err)
	}
	clusterMgr := controller.NewClusterConnectionPoolWithContext(ctx, mgr.GetClient(), mgr.GetConfig())
	clusterMgr.Clock = clock.Real{}
	rec := &rolloutscontroller.RolloutReconciler{
		Scheme:        mgr.GetScheme(),
		ClusterMgr:    clusterMgr,
		DynamicClient: dynamicClient,
		Analyzer:      analysis.NewCELAnalyzer(k8sClient, "paprika-system", mgr.GetConfig(), http.DefaultClient),
		EventRecorder: newLegacyEventRecorder(mgr.GetEventRecorder("rollout-controller")),
		EventBroker:   broker,
		Clock:         clock.Real{},
	}
	if streamEngine != nil {
		rec.StreamGuardian = streamEngine
	}
	if err := rec.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up rollout controller: %w", err)
	}
	return nil
}

func setupTemplateController(mgr ctrl.Manager, shardFilter *sharding.Filter) error {
	if err := (&controller.TemplateReconciler{
		Scheme:      mgr.GetScheme(),
		ShardFilter: shardFilter,
		Clock:       clock.Real{},
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up template controller: %w", err)
	}
	return nil
}

func setupArtifactController(mgr ctrl.Manager, shardFilter *sharding.Filter) error {
	if err := (&controller.ArtifactReconciler{
		Scheme:      mgr.GetScheme(),
		ShardFilter: shardFilter,
		Clock:       clock.Real{},
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up artifact controller: %w", err)
	}
	return nil
}

func setupApplicationSetController(mgr ctrl.Manager, shardFilter *sharding.Filter) error {
	if err := (&controller.ApplicationSetReconciler{
		Scheme:      mgr.GetScheme(),
		ShardFilter: shardFilter,
		Clock:       clock.Real{},
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up applicationset controller: %w", err)
	}
	return nil
}

func setupAnalysisRunController(mgr ctrl.Manager, k8sClient kubernetes.Interface, operatorNamespace string, broker *events.Broker) error {
	if err := (&controller.AnalysisRunReconciler{
		Scheme:        mgr.GetScheme(),
		Analyzer:      analysis.NewCELAnalyzer(k8sClient, operatorNamespace, mgr.GetConfig(), http.DefaultClient),
		EventRecorder: newLegacyEventRecorder(mgr.GetEventRecorder("analysisrun-controller")),
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up analysisrun controller: %w", err)
	}
	return nil
}

func setupApplicationController(ctx context.Context, mgr ctrl.Manager, k8sClient kubernetes.Interface, operatorNamespace string, cacheClient manifestCache, shardFilter *sharding.Filter, rateLimiter *ratelimit.ControllerRateLimit, projectValidator *governance.ProjectValidator, broker *events.Broker, repoServerAddr string, streamEngine *stream.Engine, tuning controllerTuning) error {
	dynClient, err := newDynamicClientForManager(mgr)
	if err != nil {
		return fmt.Errorf("create dynamic client for application controller: %w", err)
	}
	k8sClientset, err := clientsetFromInterface(k8sClient)
	if err != nil {
		return fmt.Errorf("create kubernetes clientset for application controller: %w", err)
	}
	// The Application controller resolves and renders on every poll and holds
	// the Application's work item while it waits, so its repo-server calls are
	// bounded and a timeout is never repeated with a local clone (see
	// engine.WithoutLocalFallbackOnTimeout). A sync annotation set meanwhile is
	// handled as soon as the reconcile returns.
	renderer := newTemplateRenderer(ctx, mgr, cacheClient, "/tmp/paprika-sources", repoServerAddr,
		engine.WithRepoServerCallTimeout(tuning.appRepoServerTimeout), engine.WithoutLocalFallbackOnTimeout())
	diffEngine := engine.NewScalableDiffEngine(dynClient)
	if disc, discErr := discovery.NewDiscoveryClientForConfig(mgr.GetConfig()); discErr == nil {
		diffEngine.SetResolver(engine.NewCachedGVRResolver(disc))
	}
	appClusterMgr := controller.NewClusterConnectionPoolWithContext(ctx, mgr.GetClient(), mgr.GetConfig())
	appClusterMgr.Clock = clock.Real{}
	if err := mgr.Add(manager.RunnableFunc(func(stopCtx context.Context) error {
		<-stopCtx.Done()
		diffEngine.Stop()
		return nil
	})); err != nil {
		return fmt.Errorf("register diff engine shutdown: %w", err)
	}
	appRec := controller.NewApplicationReconciler(mgr.GetClient())
	appRec.Scheme = mgr.GetScheme()
	appRec.K8sClient = k8sClientset
	appRec.Namespace = operatorNamespace
	appRec.RestConfig = mgr.GetConfig()
	appRec.WorkDir = "/tmp/paprika-sources"
	appRec.HealthEval = health.NewCELEvaluator()
	appRec.DiffEngine = diffEngine
	appRec.ResHealth = health.NewResourceHealthChecker(mgr.GetClient())
	appRec.ClusterMgr = appClusterMgr
	appRec.TemplateRenderer = renderer
	appRec.ShardFilter = shardFilter
	appRec.RateLimiter = rateLimiter
	appRec.EventRecorder = newLegacyEventRecorder(mgr.GetEventRecorder("application-controller"))
	appRec.ProjectValidator = projectValidator
	appRec.EventBroker = broker
	appRec.SyncWindowEvaluator = syncwindow.NewEvaluator()
	if streamEngine != nil {
		appRec.WaveBreaker = streamEngine
	}
	appRec.Clock = clock.Real{}
	appRec.MaxConcurrentWorkers = tuning.appMaxConcurrent
	appRec.TransientRequeue = tuning.appTransientRequeue
	appRec.SourceResolveTTL = tuning.appSourceResolveTTL
	if err := appRec.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setting up application controller: %w", err)
	}
	return nil
}

// setupWebhooks mounts every admission handler this build ships.
//
// The manifest and the handler have to land together: config/webhook publishes
// these with failurePolicy=fail, so a ValidatingWebhookConfiguration whose
// handler is not mounted here does not merely lose its validation — it fails
// every create and update of that resource cluster-wide. controlPlaneNamespace
// and capacityRegistry are the two facts the provider validators cannot derive
// from the manager: which namespace may declare a Global-scoped binding, and
// which provider implementations this build actually has.
func setupWebhooks(mgr ctrl.Manager, enableWebhooks bool, controlPlaneNamespace string, capacityRegistry *dataprovider.Registry, observabilityValidator webhookobservabilityv1alpha1.ConfigValidator) error {
	if !enableWebhooks {
		return nil
	}
	if capacityRegistry == nil {
		// Refuse at startup rather than mounting a validator that would panic
		// on the first CapacityProvider it is asked to admit.
		return errors.New("capacity provider registry is required to mount the provider webhooks")
	}
	if observabilityValidator == nil {
		// Same contract as the capacity registry: the ObservabilityProvider
		// webhook delegates each connector's opaque-config judgement to this
		// validator at admission time.
		return errors.New("observability config validator is required to mount the observability provider webhook")
	}
	// +kubebuilder:scaffold:webhook
	webhooks := []struct {
		name string
		fn   func(ctrl.Manager) error
	}{
		{"Pipeline", webhookpipelinesv1alpha1.SetupPipelineWebhookWithManager},
		{"Stage", webhookpipelinesv1alpha1.SetupStageWebhookWithManager},
		{"Release", webhookpipelinesv1alpha1.SetupReleaseWebhookWithManager},
		{"Template", webhookpipelinesv1alpha1.SetupTemplateWebhookWithManager},
		{"Application", webhookpipelinesv1alpha1.SetupApplicationWebhookWithManager},
		{"AnalysisTemplate", webhookpipelinesv1alpha1.SetupAnalysisTemplateWebhookWithManager},
		{"AnalysisRun", webhookpipelinesv1alpha1.SetupAnalysisRunWebhookWithManager},
		{"NotificationConfig", webhookpipelinesv1alpha1.SetupNotificationConfigWebhookWithManager},
		{"ApplicationSet", webhookpipelinesv1alpha1.SetupApplicationSetWebhookWithManager},
		{"ConftestPolicy", webhookpipelinesv1alpha1.SetupConftestPolicyWebhookWithManager},
		{"Artifact", webhookpipelinesv1alpha1.SetupArtifactWebhookWithManager},
		{"AppProject", webhookcorev1alpha1.SetupAppProjectWebhookWithManager},
		{"Repository", webhookcorev1alpha1.SetupRepositoryWebhookWithManager},
		{"Policy", webhookpolicyv1alpha1.SetupPolicyWebhookWithManager},
		{"Rollout", webhookrollouts.SetupRolloutWebhookWithManager},
		{"FeatureFlag", webhookfeatureflagsv1alpha1.SetupFeatureFlagWebhookWithManager},
		{"FeatureFlagBinding", webhookfeatureflagsv1alpha1.SetupFeatureFlagBindingWebhookWithManager},
		{"Cluster", webhookclustersv1alpha1.SetupClusterWebhookWithManager},
		{"CapacityProvider", func(m ctrl.Manager) error {
			return webhookprovidersv1alpha1.SetupCapacityProviderWebhookWithManager(m, capacityRegistry)
		}},
		{"DataProviderBinding", func(m ctrl.Manager) error {
			return webhookprovidersv1alpha1.SetupDataProviderBindingWebhookWithManager(m, controlPlaneNamespace)
		}},
		{"ObservabilityProvider", func(m ctrl.Manager) error {
			return webhookobservabilityv1alpha1.SetupObservabilityProviderWebhookWithManager(m, observabilityValidator)
		}},
	}
	for _, w := range webhooks {
		if err := w.fn(mgr); err != nil {
			return fmt.Errorf("failed to create webhook %s: %w", w.name, err)
		}
	}
	return nil
}

// observabilityConfigValidator is the admission-time config validator the
// ObservabilityProvider webhook delegates to: the connector for the declared
// type judges its own opaque config (the CRD deliberately does not union every
// connector's fields). Wired here — not imported by the webhook package — so
// the webhook stays decoupled from the connector implementations, exactly like
// the capacity provider registry's injection above.
func observabilityConfigValidator() webhookobservabilityv1alpha1.ConfigValidator {
	return func(providerType string, config json.RawMessage) error {
		c, err := observabilitygateway.New(providerType)
		if err != nil {
			return fmt.Errorf("unknown observability provider type: %w", err)
		}
		if err := c.ValidateConfig(config); err != nil {
			return fmt.Errorf("validate observability provider config: %w", err)
		}
		return nil
	}
}

type coreController interface {
	SetupWithManager(ctrl.Manager) error
}

func setupCoreControllers(mgr ctrl.Manager) error {
	controllers := []struct {
		name string
		rec  coreController
	}{
		{"clusters-cluster", &clusterscontroller.ClusterReconciler{Scheme: mgr.GetScheme()}},
		{"core-appproject", &corecontroller.AppProjectReconciler{Scheme: mgr.GetScheme()}},
		{"core-repository", &corecontroller.RepositoryReconciler{Scheme: mgr.GetScheme()}},
		{"policy-policy", &policycontroller.PolicyReconciler{Scheme: mgr.GetScheme(), Clock: clock.Real{}}},
		{"featureflag", &featureflagscontroller.FeatureFlagReconciler{Scheme: mgr.GetScheme(), Clock: clock.Real{}}},
		{"featureflagbinding", &featureflagscontroller.FeatureFlagBindingReconciler{Scheme: mgr.GetScheme(), Clock: clock.Real{}}},
	}
	for _, c := range controllers {
		if err := c.rec.SetupWithManager(mgr); err != nil {
			return fmt.Errorf("failed to create controller %s: %w", c.name, err)
		}
	}
	return nil
}

func registerProjectLabelIndexers(ctx context.Context, mgr ctrl.Manager) error {
	indexer := mgr.GetFieldIndexer()
	types := []client.Object{
		&pipelinesv1alpha1.Release{},
		&pipelinesv1alpha1.Stage{},
		&pipelinesv1alpha1.Pipeline{},
		&pipelinesv1alpha1.Template{},
	}
	for _, t := range types {
		if err := indexer.IndexField(ctx, t, "projectLabel", func(obj client.Object) []string {
			return []string{obj.GetLabels()["app.paprika.io/project"]}
		}); err != nil {
			return fmt.Errorf("index project label for %T: %w", t, err)
		}
	}
	return nil
}
