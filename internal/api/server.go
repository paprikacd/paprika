//nolint:dupl // repetitive list filtering patterns
package apiserver

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/go-logr/logr"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/singleflight"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	policyv1alpha1 "github.com/benebsworth/paprika/api/policy/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/clock"
	"github.com/benebsworth/paprika/internal/controller/pipelines"
	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/fleet"
	"github.com/benebsworth/paprika/internal/governance"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/kube"
	paprikametrics "github.com/benebsworth/paprika/internal/metrics"
	"github.com/benebsworth/paprika/internal/stream"
)

// ServerOption configures a PaprikaServer via functional options.
type ServerOption func(*PaprikaServer)

// WithRenderer sets the template renderer for ResolveSource and Render methods.
func WithRenderer(r pipelines.SourceResolvingRenderer) ServerOption {
	return func(s *PaprikaServer) { s.renderer = r }
}

// WithAuthorizer sets the project/RBAC authorizer for server-side access checks.
func WithAuthorizer(a auth.Authorizer) ServerOption {
	return func(s *PaprikaServer) { s.authorizer = a }
}

// WithLogStreamLimit sets how many StreamResourceLogs calls one principal
// subject may hold open at once. Zero or less keeps the default of 8. Calls past
// the limit end with ResourceExhausted.
func WithLogStreamLimit(n int) ServerOption {
	return func(s *PaprikaServer) { s.logStreamLimit = n }
}

// WithFleetIndex sets the narrow immutable fleet query surface.
func WithFleetIndex(reader fleet.Reader) ServerOption {
	return func(s *PaprikaServer) { s.fleetIndex = reader }
}

// WithClock sets the clock used for annotation timestamps.
func WithClock(clk clock.Clock) ServerOption {
	return func(s *PaprikaServer) { s.Clock = clk }
}

// WithK8sClient sets the raw Kubernetes clientset used for Pod logs and Job
// operations that the controller-runtime client does not expose directly.
func WithK8sClient(c kubernetes.Interface) ServerOption {
	return func(s *PaprikaServer) { s.k8sClient = c }
}

// WithDynamicClient sets the dynamic Kubernetes client used for reading live
// resource manifests of arbitrary GVK in GetResource.
func WithDynamicClient(c dynamic.Interface) ServerOption {
	return func(s *PaprikaServer) { s.dynamicClient = c }
}

// WithRESTMapper sets the RESTMapper used to resolve arbitrary Kubernetes
// kinds for dynamic resource lookups.
func WithRESTMapper(m meta.RESTMapper) ServerOption {
	return func(s *PaprikaServer) { s.restMapper = m }
}

// WithCapacityProviders sets the registry of capacity data providers the
// console's capacity meters are served from. When unset, every capacity field
// reports DATA_STATE_NOT_CONFIGURED, which is the honest answer for an install
// that has bound no provider.
func WithCapacityProviders(registry *dataprovider.Registry) ServerOption {
	return func(s *PaprikaServer) { s.capacityProviders = registry }
}

// WithCapacityHistory attaches a bounded aggregate capacity history store for
// historical saturation and capacity scenario comparisons (F18 / #233).
func WithCapacityHistory(store *dataprovider.CapacityHistoryStore) ServerOption {
	return func(s *PaprikaServer) { s.capacityHistory = store }
}

// WithExecutionJournal attaches a durable append-oriented execution journal
// store powering GetDeploymentExecutionJournal, ListSourceEvents, and
// ListPipelineRuns / GetPipelineRun. When unset, those surfaces report
// DATA_STATE_NOT_CONFIGURED honestly.
func WithExecutionJournal(store *journal.Store) ServerOption {
	return func(s *PaprikaServer) { s.executionJournal = store }
}

// WithStreamEngine attaches the real-time activity-driven telemetry, Kubernetes
// protobuf/CRD, and anomaly-correlation stream Engine powering StreamService.
func WithStreamEngine(eng *stream.Engine) ServerOption {
	return func(s *PaprikaServer) { s.streamEngine = eng }
}

// WithControlPlaneNamespace sets the namespace this control plane runs in,
// which is the only namespace permitted to host a Global-scoped
// DataProviderBinding. Leave it unset and no Global binding is honoured at
// all — see DataProviderBinding.ScopeIsPermitted for why that is the safe
// default rather than an inconvenient one.
func WithControlPlaneNamespace(namespace string) ServerOption {
	return func(s *PaprikaServer) { s.controlPlaneNamespace = namespace }
}

// WithAuditor sets the audit logger used to record mutating API operations.
// If not set, auditing is disabled (NoopAuditor).
func WithAuditor(a audit.Auditor) ServerOption {
	return func(s *PaprikaServer) { s.Auditor = a }
}

// WithObservabilityGateway points the console's observability surface at
// the in-cluster observability gateway and supplies the credentials the
// server uses to call it: the HMAC token secret the gateway shares with the
// console's self-signed authenticator, and the public URL the gateway
// validates as token issuer (the same --mcp-public-url value the gateway
// binary is started with). An empty addr leaves GetObservabilityUsage in
// its NOT_CONFIGURED shell — "installed" and "wired" stay different facts.
func WithObservabilityGateway(addr string, tokenSecret []byte, issuer string) ServerOption {
	return func(s *PaprikaServer) {
		s.observabilityGatewayAddr = addr
		s.observabilityGatewayTokenSecret = tokenSecret
		s.observabilityGatewayIssuer = issuer
	}
}

// PaprikaServer implements the PaprikaService connectrpc handler.
type PaprikaServer struct {
	client                          client.Client
	k8sClient                       kubernetes.Interface
	dynamicClient                   dynamic.Interface
	restMapper                      meta.RESTMapper
	broker                          *events.Broker
	renderer                        pipelines.SourceResolvingRenderer
	evaluator                       Evaluator
	governanceValidator             *governance.ProjectValidator
	governancePolicyEvaluator       *governance.PolicyEvaluator
	authorizer                      auth.Authorizer
	fleetIndex                      fleet.Reader
	capacityProviders               *dataprovider.Registry
	capacityHistory                 *dataprovider.CapacityHistoryStore
	executionJournal                *journal.Store
	controlPlaneNamespace           string
	observabilityGatewayAddr        string
	observabilityGatewayTokenSecret []byte
	observabilityGatewayIssuer      string
	// Auditor records structured audit events for mutating API operations. When
	// nil, the AuditInterceptor falls back to a NoopAuditor.
	Auditor audit.Auditor
	Clock   clock.Clock

	// kubeClients caches one client set per remote cluster so a console
	// drill-down reuses a connection pool instead of dialling per request. It is
	// created on first use unless injected through WithKubeClients.
	kubeClients     *kube.Clients
	kubeClientsOnce sync.Once

	// followRecheckInterval is how often a follow-mode log stream
	// re-authenticates and re-authorizes its caller. Zero means
	// defaultFollowRecheckInterval. Tests set it to a short duration.
	followRecheckInterval time.Duration

	// logStreams counts the open StreamResourceLogs calls of each principal
	// subject. fleetStreams counts open StreamFleetEvents calls and watchStreams
	// counts open StreamService.WatchStream calls separately so dashboard tabs,
	// live Stream console views, and pod log tails never starve one another.
	logStreams     logStreamSlots
	fleetStreams   logStreamSlots
	watchStreams   logStreamSlots
	logStreamLimit int

	// streamHeartbeatInterval overrides the default keepalive heartbeat cadence
	// for streaming RPCs in tests. Zero uses the request/default cadence (20s).
	streamHeartbeatInterval time.Duration

	streamEngine     *stream.Engine
	streamEngineOnce sync.Once

	// treeFlight, treeDetailFlight, and capacityFlight coalesce concurrent live
	// Kubernetes and capacity-provider fan-outs for already-authorized reads.
	treeFlight       singleflight.Group
	treeDetailFlight singleflight.Group
	capacityFlight   singleflight.Group

	workflowConfigCache     *workflowConfigMapCache
	workflowConfigCacheOnce sync.Once
}

// NewPaprikaServer creates a new PaprikaServer with the given Kubernetes client.
// If broker is nil, an in-memory broker is created. Pass a Redis UniversalClient
// via NewPaprikaServerWithRedis to fan-out events across API server replicas.
func NewPaprikaServer(c client.Client, broker *events.Broker, opts ...ServerOption) *PaprikaServer {
	if broker == nil {
		broker = events.NewBroker(logr.Discard())
	}
	s := &PaprikaServer{client: c, broker: broker, Clock: clock.Real{}}
	for _, opt := range opts {
		opt(s)
	}
	if s.Clock == nil {
		s.Clock = clock.Real{}
	}
	if s.capacityHistory == nil {
		s.capacityHistory = dataprovider.NewCapacityHistoryStore(dataprovider.DefaultCapacityHistoryMaxSamples)
	}
	return s
}

// NewPaprikaServerWithRedis creates an API server backed by Redis pub/sub events.
func NewPaprikaServerWithRedis(ctx context.Context, c client.Client, redisClient redis.UniversalClient, opts ...ServerOption) (*PaprikaServer, error) {
	broker, err := events.NewRedisBrokerWithContext(ctx, redisClient, logr.Discard())
	if err != nil {
		return nil, fmt.Errorf("create redis broker: %w", err)
	}
	s := &PaprikaServer{client: c, broker: broker, Clock: clock.Real{}}
	for _, opt := range opts {
		opt(s)
	}
	if s.Clock == nil {
		s.Clock = clock.Real{}
	}
	if s.capacityHistory == nil {
		s.capacityHistory = dataprovider.NewCapacityHistoryStore(dataprovider.DefaultCapacityHistoryMaxSamples)
	}
	return s, nil
}

func (s *PaprikaServer) now() time.Time {
	if s.Clock != nil {
		return s.Clock.Now()
	}
	return time.Now()
}

// auditor returns the configured Auditor, or a NoopAuditor when none is set so
// callers never need a nil check.
func (s *PaprikaServer) auditor() audit.Auditor {
	if s.Auditor == nil {
		return audit.NoopAuditor{}
	}
	return s.Auditor
}

// AuditInterceptor returns a connect unary interceptor that records audit
// events for mutating RPCs via the server's Auditor. Install it after the auth
// interceptor so the authenticated principal is available.
func (s *PaprikaServer) AuditInterceptor() connect.UnaryInterceptorFunc {
	return NewAuditInterceptor(s.auditor(), s.broker)
}

func (s *PaprikaServer) authorizeApplication(ctx context.Context, action auth.Action, app *pipelinesv1alpha1.Application) error {
	project := app.Spec.Project
	if project == "" {
		project = defaultProjectName
	}
	return s.authorizeProject(auth.WithApplication(ctx, app.Name), action, auth.ResourceApplications, app.Namespace, project)
}

// authorizeProjectFromLabels reports whether the caller may read an object in
// the project its label names. Use authorizeLabeledProject for anything else.
func (s *PaprikaServer) authorizeProjectFromLabels(ctx context.Context, obj client.Object, resource auth.Resource) bool {
	return s.authorizeLabeledProject(ctx, auth.ActionRead, resource, obj) == nil
}

// authorizeLabeledProject authorizes action on resource in the project an
// object's label names, or the default project without one.
func (s *PaprikaServer) authorizeLabeledProject(ctx context.Context, action auth.Action, resource auth.Resource, obj client.Object) error {
	project := obj.GetLabels()[projectLabelKey]
	if _, byRole := s.authorizer.(auth.ApplicationScoper); byRole && project == "" {
		// An object from someone's own manifests carries its application's name
		// only. Rules without roles keep reading it as the default project.
		app, err := s.owningApplication(ctx, obj)
		if err != nil {
			return err
		}
		if app != nil {
			project = app.Spec.Project
		}
	}
	if project == "" {
		project = defaultProjectName
	}
	if app := obj.GetLabels()[engine.ApplicationNameLabelKey]; app != "" {
		ctx = auth.WithApplication(ctx, app)
	}
	return s.authorizeProject(ctx, action, resource, obj.GetNamespace(), project)
}

// owningApplication reads the application an object's label names. It returns
// nil when the label is missing or the application no longer exists. Any other
// read error is returned, so a caller never decides access without the answer.
func (s *PaprikaServer) owningApplication(ctx context.Context, obj client.Object) (*pipelinesv1alpha1.Application, error) {
	name := obj.GetLabels()[engine.ApplicationNameLabelKey]
	if name == "" {
		return nil, nil
	}
	var app pipelinesv1alpha1.Application
	err := s.client.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: name}, &app)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting application %s/%s: %w", obj.GetNamespace(), name, err)
	}
	return &app, nil
}

func (s *PaprikaServer) authorizeProject(ctx context.Context, action auth.Action, resource auth.Resource, namespace, project string) error {
	if s.authorizer == nil {
		return nil
	}
	p := auth.PrincipalFromContext(ctx)
	if p == nil {
		return fmt.Errorf("no principal in context: %w", auth.ErrUnauthorized)
	}
	if err := s.authorizer.Authorize(ctx, p, action, resource, namespace, project); err != nil {
		return fmt.Errorf("authorize %s %s in project %q: %w", action, resource, project, err)
	}
	return nil
}

var _ v1connect.PaprikaServiceHandler = (*PaprikaServer)(nil)

// ListArtifacts returns a list of artifacts, optionally filtered by the owning
// pipeline. Artifacts without a project label are skipped, and each artifact is
// authorized via its project label before being returned.
func (s *PaprikaServer) ListArtifacts(
	ctx context.Context,
	req *connect.Request[paprikav1.ListArtifactsRequest],
) (*connect.Response[paprikav1.ListArtifactsResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.ArtifactList
	if err := s.client.List(ctx, &list, client.InNamespace(req.Msg.Namespace)); err != nil {
		recordAPIList(ctx, "artifacts", started, 0, err)
		return nil, fmt.Errorf("listing artifacts: %w", err)
	}
	artifacts := make([]*paprikav1.ArtifactRef, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceArtifacts)
	for i := range list.Items {
		a := &list.Items[i]
		if req.Msg.PipelineName != nil && *req.Msg.PipelineName != "" {
			if !hasPipelineOwnerRef(a.OwnerReferences, *req.Msg.PipelineName) {
				continue
			}
		}
		if a.GetLabels()[projectLabelKey] == "" {
			continue
		}
		if !authCache.allowsLabeled(ctx, a) {
			continue
		}
		artifacts = append(artifacts, convertArtifactToArtifactRef(a, nil))
	}
	recordAPIList(ctx, "artifacts", started, len(artifacts), nil)
	return connect.NewResponse(&paprikav1.ListArtifactsResponse{Artifacts: artifacts}), nil
}

// GetArtifact returns a single artifact by name and namespace. For configmap
// artifacts it fetches the backing ConfigMap to populate the resolved reference
// and a download URL (capped at 256 KiB of raw value).
func (s *PaprikaServer) GetArtifact(
	ctx context.Context,
	req *connect.Request[paprikav1.GetArtifactRequest],
) (*connect.Response[paprikav1.GetArtifactResponse], error) {
	var a pipelinesv1alpha1.Artifact
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &a); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("artifact %s/%s not found", req.Msg.Namespace, req.Msg.Name))
		}
		return nil, fmt.Errorf("getting artifact: %w", err)
	}
	if a.GetLabels()[projectLabelKey] == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("artifact %s/%s has no project label", a.Namespace, a.Name))
	}
	if !s.authorizeProjectFromLabels(ctx, &a, auth.ResourceArtifacts) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}

	var cm *corev1.ConfigMap
	if a.Spec.Type == "configmap" {
		if name, _, err := pipelines.ParseConfigMapReference(a.Spec.Reference); err == nil {
			var fetched corev1.ConfigMap
			if err := s.client.Get(ctx, client.ObjectKey{Namespace: a.Namespace, Name: name}, &fetched); err == nil {
				cm = &fetched
			}
		}
	}

	resp := &paprikav1.GetArtifactResponse{
		Artifact: convertArtifactToArtifactRef(&a, cm),
	}
	if cm != nil {
		resp.DownloadUrl = artifactDownloadURL(&a, cm)
	}
	return connect.NewResponse(resp), nil
}

// hasPipelineOwnerRef reports whether refs contains an owner reference to a
// Pipeline with the given name in any served pipelines.paprika.io version.
func hasPipelineOwnerRef(refs []metav1.OwnerReference, name string) bool {
	for i := range refs {
		ref := &refs[i]
		if isPipelinesAPIVersion(ref.APIVersion) && ref.Kind == pipelineKind && ref.Name == name {
			return true
		}
	}
	return false
}

// isPipelinesAPIVersion reports whether v is one of the served
// pipelines.paprika.io API versions (v1alpha1, v1beta1, or v1).
func isPipelinesAPIVersion(v string) bool {
	switch v {
	case "pipelines.paprika.io/v1alpha1", "pipelines.paprika.io/v1beta1", "pipelines.paprika.io/v1":
		return true
	default:
		return false
	}
}

// Broker returns the event broker used by the API server.
func (s *PaprikaServer) Broker() *events.Broker {
	return s.broker
}

func recordAPIList(ctx context.Context, resource string, started time.Time, count int, err error) {
	attr := attribute.String("resource", resource)
	paprikametrics.APIListDuration.Record(ctx, time.Since(started).Milliseconds(), metric.WithAttributes(attr))
	paprikametrics.APIListItems.Record(ctx, int64(count), metric.WithAttributes(attr))
	if err != nil {
		paprikametrics.APIListErrors.Add(ctx, 1, metric.WithAttributes(attr))
	}
}

// ListPipelines returns a list of pipelines.
func (s *PaprikaServer) ListPipelines(
	ctx context.Context,
	req *connect.Request[paprikav1.ListPipelinesRequest],
) (*connect.Response[paprikav1.ListPipelinesResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.PipelineList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "pipelines", started, 0, err)
		return nil, fmt.Errorf("listing pipelines: %w", err)
	}
	projectFilter := strings.TrimSpace(req.Msg.Project)
	pipelines := make([]*paprikav1.Pipeline, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourcePipelines)
	for i := range list.Items {
		p := &list.Items[i]
		if projectFilter != "" && p.GetLabels()[projectLabelKey] != projectFilter {
			continue
		}
		if !authCache.allowsLabeled(ctx, p) {
			continue
		}
		pipelines = append(pipelines, convertPipeline(p))
	}
	recordAPIList(ctx, "pipelines", started, len(pipelines), nil)
	return connect.NewResponse(&paprikav1.ListPipelinesResponse{Pipelines: pipelines}), nil
}

// ResolveSource resolves a template source. Requires a renderer (via WithRenderer).
func (s *PaprikaServer) ResolveSource(
	ctx context.Context,
	req *connect.Request[paprikav1.ResolveSourceRequest],
) (*connect.Response[paprikav1.ResolveSourceResponse], error) {
	if s.renderer == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("resolveSource is not available on this server"))
	}
	tmpl, err := decodeTemplate(req.Msg.Type, req.Msg.SpecJson)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("decode template: %w", err))
	}
	tmpl.Namespace = req.Msg.Namespace
	tmpl.Name = req.Msg.Name
	result, err := s.renderer.ResolveSource(ctx, tmpl)
	if err != nil {
		return nil, fmt.Errorf("resolve source: %w", err)
	}
	if result == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("source type %q produced no result", req.Msg.Type))
	}
	return connect.NewResponse(&paprikav1.ResolveSourceResponse{
		LocalPath: result.LocalPath,
		Hash:      result.Hash,
		Revision:  result.Revision,
	}), nil
}

// Render renders a template into manifests. Requires a renderer (via WithRenderer).
func (s *PaprikaServer) Render(
	ctx context.Context,
	req *connect.Request[paprikav1.RenderRequest],
) (*connect.Response[paprikav1.RenderResponse], error) {
	if s.renderer == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("render is not available on this server"))
	}
	tmpl, err := decodeTemplate(req.Msg.Type, req.Msg.SpecJson)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("decode template: %w", err))
	}
	tmpl.Namespace = req.Msg.Namespace
	tmpl.Name = req.Msg.Name
	values, err := decodeValues(req.Msg.ValuesJson)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("decode values: %w", err))
	}
	manifests, err := s.renderer.Render(ctx, tmpl, values)
	if err != nil {
		return nil, fmt.Errorf("render template: %w", err)
	}
	manifests, err = redactSecretManifests(manifests)
	if err != nil {
		// The error names the document's position only, never its text.
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return connect.NewResponse(&paprikav1.RenderResponse{Manifests: manifests}), nil
}

// ListReleases returns a list of releases.
func (s *PaprikaServer) ListReleases(
	ctx context.Context,
	req *connect.Request[paprikav1.ListReleasesRequest],
) (*connect.Response[paprikav1.ListReleasesResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.ReleaseList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "releases", started, 0, err)
		return nil, fmt.Errorf("listing releases: %w", err)
	}
	matched := make([]*pipelinesv1alpha1.Release, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceReleases)
	for i := range list.Items {
		rel := &list.Items[i]
		if !releaseMatchesListRequest(ctx, rel, req.Msg, authCache) {
			continue
		}
		matched = append(matched, rel)
	}
	sortRawReleasesByNewest(matched)
	total := len(matched)
	page := paginateRawReleases(matched, req.Msg.PageOffset, req.Msg.PageSize)
	releases := make([]*paprikav1.Release, len(page))
	for i, rel := range page {
		releases[i] = convertRelease(rel)
	}
	recordAPIList(ctx, "releases", started, len(releases), nil)
	return connect.NewResponse(&paprikav1.ListReleasesResponse{Releases: releases, TotalCount: safeInt32(total)}), nil
}

func releaseMatchesListRequest(
	ctx context.Context,
	rel *pipelinesv1alpha1.Release,
	req *paprikav1.ListReleasesRequest,
	authCache *listReadAuthCache,
) bool {
	labels := rel.GetLabels()
	if req.ApplicationName != "" && labels[engine.ApplicationNameLabelKey] != req.ApplicationName {
		return false
	}
	if req.Project != "" && labels[projectLabelKey] != req.Project {
		return false
	}
	return authCache.allowsLabeled(ctx, rel)
}

func sortRawReleasesByNewest(releases []*pipelinesv1alpha1.Release) {
	sort.SliceStable(releases, func(i, j int) bool {
		ci := releases[i].CreationTimestamp.Unix()
		cj := releases[j].CreationTimestamp.Unix()
		if ci == cj {
			return releases[i].Name < releases[j].Name
		}
		return ci > cj
	})
}

func paginateRawReleases(releases []*pipelinesv1alpha1.Release, pageOffset, pageSize int32) []*pipelinesv1alpha1.Release {
	if pageOffset <= 0 && pageSize <= 0 {
		return releases
	}
	total := len(releases)
	offset := max(0, min(int(pageOffset), total))
	limit := total
	if pageSize > 0 {
		limit = min(int(pageSize), 500)
	}
	end := min(offset+limit, total)
	return releases[offset:end]
}

// ListStages returns a list of stages.
func (s *PaprikaServer) ListStages(
	ctx context.Context,
	req *connect.Request[paprikav1.ListStagesRequest],
) (*connect.Response[paprikav1.ListStagesResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.StageList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "stages", started, 0, err)
		return nil, fmt.Errorf("listing stages: %w", err)
	}
	stages := make([]*paprikav1.Stage, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceStages)
	for i := range list.Items {
		st := &list.Items[i]
		if !authCache.allowsLabeled(ctx, st) {
			continue
		}
		stages = append(stages, convertStage(st))
	}
	recordAPIList(ctx, "stages", started, len(stages), nil)
	return connect.NewResponse(&paprikav1.ListStagesResponse{Stages: stages}), nil
}

// ListApplications returns a list of applications.
func (s *PaprikaServer) ListApplications(
	ctx context.Context,
	req *connect.Request[paprikav1.ListApplicationsRequest],
) (*connect.Response[paprikav1.ListApplicationsResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.ApplicationList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "applications", started, 0, err)
		return nil, fmt.Errorf("listing applications: %w", err)
	}
	applications := make([]*paprikav1.Application, 0, len(list.Items))
	for i := range list.Items {
		app := &list.Items[i]
		if err := s.authorizeApplication(ctx, auth.ActionRead, app); err != nil {
			continue
		}
		applications = append(applications, convertApplication(app))
	}
	recordAPIList(ctx, "applications", started, len(applications), nil)
	return connect.NewResponse(&paprikav1.ListApplicationsResponse{Applications: applications}), nil
}

// ListPolicies returns a list of cluster-scoped policies.
func (s *PaprikaServer) ListPolicies(
	ctx context.Context,
	req *connect.Request[paprikav1.ListPoliciesRequest],
) (*connect.Response[paprikav1.ListPoliciesResponse], error) {
	started := time.Now()
	var list policyv1alpha1.PolicyList
	if err := s.client.List(ctx, &list); err != nil {
		recordAPIList(ctx, "policies", started, 0, err)
		return nil, fmt.Errorf("listing policies: %w", err)
	}
	policies := make([]*paprikav1.Policy, 0, len(list.Items))
	for i := range list.Items {
		p := &list.Items[i]
		policies = append(policies, &paprikav1.Policy{
			Name:          p.Name,
			Severity:      string(p.Spec.Severity),
			DefaultAction: string(p.Spec.DefaultAction),
			Description:   p.Spec.Description,
		})
	}
	recordAPIList(ctx, "policies", started, len(policies), nil)
	return connect.NewResponse(&paprikav1.ListPoliciesResponse{Policies: policies}), nil
}

// ListApplicationSets returns a list of ApplicationSets.
func (s *PaprikaServer) ListApplicationSets(
	ctx context.Context,
	req *connect.Request[paprikav1.ListApplicationSetsRequest],
) (*connect.Response[paprikav1.ListApplicationSetsResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.ApplicationSetList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "applicationsets", started, 0, err)
		return nil, fmt.Errorf("listing applicationsets: %w", err)
	}
	sets := make([]*paprikav1.ApplicationSet, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceApplications)
	for i := range list.Items {
		a := &list.Items[i]
		if a.GetLabels()[projectLabelKey] == "" {
			continue
		}
		if !authCache.allowsLabeled(ctx, a) {
			continue
		}
		sets = append(sets, convertApplicationSet(a))
	}
	recordAPIList(ctx, "applicationsets", started, len(sets), nil)
	return connect.NewResponse(&paprikav1.ListApplicationSetsResponse{Applicationsets: sets}), nil
}

// ListNotificationConfigs returns a list of NotificationConfigs.
func (s *PaprikaServer) ListNotificationConfigs(
	ctx context.Context,
	req *connect.Request[paprikav1.ListNotificationConfigsRequest],
) (*connect.Response[paprikav1.ListNotificationConfigsResponse], error) {
	started := time.Now()
	var list pipelinesv1alpha1.NotificationConfigList
	opts := []client.ListOption{}
	if req.Msg.Namespace != nil {
		opts = append(opts, client.InNamespace(*req.Msg.Namespace))
	}
	if err := s.client.List(ctx, &list, opts...); err != nil {
		recordAPIList(ctx, "notificationconfigs", started, 0, err)
		return nil, fmt.Errorf("listing notification configs: %w", err)
	}
	configs := make([]*paprikav1.NotificationConfig, 0, len(list.Items))
	authCache := s.newListReadAuthCache(auth.ResourceApplications)
	for i := range list.Items {
		if !authCache.allowsLabeled(ctx, &list.Items[i]) {
			continue
		}
		configs = append(configs, convertNotificationConfig(&list.Items[i]))
	}
	recordAPIList(ctx, "notificationconfigs", started, len(configs), nil)
	return connect.NewResponse(&paprikav1.ListNotificationConfigsResponse{NotificationConfigs: configs}), nil
}

func convertNotificationConfig(c *pipelinesv1alpha1.NotificationConfig) *paprikav1.NotificationConfig {
	triggers := make([]*paprikav1.NotificationTrigger, 0, len(c.Spec.Triggers))
	for _, t := range c.Spec.Triggers {
		triggers = append(triggers, &paprikav1.NotificationTrigger{
			ResourceType: t.ResourceType,
			Phase:        t.Phase,
			Reason:       t.Reason,
		})
	}
	destinations := make([]*paprikav1.NotificationDestination, 0, len(c.Spec.Destinations))
	for _, d := range c.Spec.Destinations {
		destinations = append(destinations, &paprikav1.NotificationDestination{
			Name:            d.Name,
			WebhookUrl:      d.WebhookURL,
			SlackWebhookUrl: d.SlackWebhookURL,
			Email:           d.Email,
			SecretRef:       d.SecretRef,
			Headers:         d.Headers,
		})
	}
	deliveries := make([]*paprikav1.NotificationDelivery, 0, len(c.Status.Deliveries))
	for _, d := range c.Status.Deliveries {
		entry := &paprikav1.NotificationDelivery{
			DestinationName: d.DestinationName,
			Phase:           d.Phase,
			Success:         d.Success,
			Error:           d.Error,
		}
		if d.SentAt != nil {
			entry.SentAtUnixMs = d.SentAt.UnixMilli()
		}
		deliveries = append(deliveries, entry)
	}
	cfg := &paprikav1.NotificationConfig{
		Name:         c.Name,
		Namespace:    c.Namespace,
		Triggers:     triggers,
		Destinations: destinations,
		Template:     c.Spec.Template,
		Deliveries:   deliveries,
	}
	if c.Spec.SMTP != nil {
		cfg.Smtp = &paprikav1.SMTPConfig{
			Host:          c.Spec.SMTP.Host,
			Port:          safeInt32(c.Spec.SMTP.Port),
			From:          c.Spec.SMTP.From,
			TlsEnabled:    c.Spec.SMTP.TLSEnabled,
			AuthSecretRef: c.Spec.SMTP.AuthSecretRef,
		}
	}
	if c.Spec.RateLimit != nil {
		cfg.RateLimit = &paprikav1.NotificationRateLimit{
			MinInterval: c.Spec.RateLimit.MinInterval,
		}
	}
	return cfg
}

// GetApplicationSet returns a single ApplicationSet by name and namespace.
func (s *PaprikaServer) GetApplicationSet(
	ctx context.Context,
	req *connect.Request[paprikav1.GetApplicationSetRequest],
) (*connect.Response[paprikav1.GetApplicationSetResponse], error) {
	var set pipelinesv1alpha1.ApplicationSet
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &set); err != nil {
		return nil, fmt.Errorf("getting applicationset: %w", err)
	}
	if err := s.authorizeLabeledProject(ctx, auth.ActionRead, auth.ResourceApplications, &set); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return connect.NewResponse(&paprikav1.GetApplicationSetResponse{
		Applicationset: convertApplicationSet(&set),
	}), nil
}

// GetApplication returns a single application by name and namespace.
func (s *PaprikaServer) GetApplication(
	ctx context.Context,
	req *connect.Request[paprikav1.GetApplicationRequest],
) (*connect.Response[paprikav1.GetApplicationResponse], error) {
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &app); err != nil {
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return connect.NewResponse(&paprikav1.GetApplicationResponse{
		Application: convertApplication(&app),
	}), nil
}

// SyncApplication triggers a resync of an application.
func (s *PaprikaServer) SyncApplication(
	ctx context.Context,
	req *connect.Request[paprikav1.SyncApplicationRequest],
) (*connect.Response[paprikav1.SyncApplicationResponse], error) {
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &app); err != nil {
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionWrite, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	if app.Annotations == nil {
		app.Annotations = make(map[string]string)
	}
	app.Annotations["paprika.io/sync"] = strconv.FormatInt(s.now().UnixNano(), 10)
	app.Annotations["paprika.io/manual-sync"] = strconv.FormatInt(s.now().UnixNano(), 10)
	if err := s.client.Update(ctx, &app); err != nil {
		return nil, fmt.Errorf("triggering sync: %w", err)
	}

	var refreshed pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &refreshed); err != nil {
		return nil, fmt.Errorf("getting refreshed application: %w", err)
	}

	s.recordApplicationJournalEvent(ctx, &refreshed, &journal.EventRecord{
		Category:      journal.CategorySource,
		Operation:     "Sync",
		Title:         "Manual sync requested",
		Status:        journal.StatusStarted,
		ResultSummary: "Manual resync requested via API",
		SourceEvent: &journal.SourceEventFacts{
			Kind:          "manual_sync",
			SourceType:    refreshed.Spec.Source.Type,
			RepositoryURL: refreshed.Spec.Source.RepoURL,
			Reference:     refreshed.Spec.Source.Revision,
			Provider:      "api",
			Outcome:       "accepted",
			TriggeredApps: []string{refreshed.Namespace + "/" + refreshed.Name},
		},
	})

	return connect.NewResponse(&paprikav1.SyncApplicationResponse{
		Application: convertApplication(&refreshed),
	}), nil
}

// PaprikaServer RBAC for approval gates.
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=applications/status,verbs=get;update;patch

// ApproveGate approves a manual approval gate for an application.
func (s *PaprikaServer) ApproveGate(
	ctx context.Context,
	req *connect.Request[paprikav1.ApproveGateRequest],
) (*connect.Response[paprikav1.ApproveGateResponse], error) {
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &app); err != nil {
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionWrite, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	found := false
	for i, g := range app.Status.Gates {
		if g.Name == req.Msg.Gate {
			app.Status.Gates[i].Status = pipelinesv1alpha1.GateStatusApproved
			app.Status.Gates[i].ApprovedBy = gateApprover(ctx)
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("gate %s not found", req.Msg.Gate)
	}

	if err := s.client.Status().Update(ctx, &app); err != nil {
		return nil, fmt.Errorf("updating gate status: %w", err)
	}

	var refreshed pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &refreshed); err != nil {
		return nil, fmt.Errorf("getting refreshed application: %w", err)
	}

	return connect.NewResponse(&paprikav1.ApproveGateResponse{
		Application: convertApplication(&refreshed),
	}), nil
}

// gateApprover names the person approving a gate the way people recognise them:
// a sign-in provider's subject is often only a number.
func gateApprover(ctx context.Context) string {
	p := auth.PrincipalFromContext(ctx)
	if p == nil {
		return "api"
	}
	if p.EmailVerified && p.Email != "" {
		return p.Email
	}
	return firstNonEmpty(p.Subject, "api")
}

// ListGateStatus returns the approval gate statuses for an application.
func (s *PaprikaServer) ListGateStatus(
	ctx context.Context,
	req *connect.Request[paprikav1.ListGateStatusRequest],
) (*connect.Response[paprikav1.ListGateStatusResponse], error) {
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &app); err != nil {
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionRead, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return connect.NewResponse(&paprikav1.ListGateStatusResponse{Gates: convertGateStatuses(app.Status.Gates)}), nil
}

// RejectGate rejects a manual approval gate for an application.
func (s *PaprikaServer) RejectGate(
	ctx context.Context,
	req *connect.Request[paprikav1.RejectGateRequest],
) (*connect.Response[paprikav1.RejectGateResponse], error) {
	var app pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &app); err != nil {
		return nil, fmt.Errorf("getting application: %w", err)
	}
	if err := s.authorizeApplication(ctx, auth.ActionWrite, &app); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}

	found := false
	for i := range app.Status.Gates {
		if app.Status.Gates[i].Name == req.Msg.Gate {
			app.Status.Gates[i].Status = pipelinesv1alpha1.GateStatusRejected
			app.Status.Gates[i].ApprovedBy = ""
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("gate %s not found", req.Msg.Gate)
	}

	if err := s.client.Status().Update(ctx, &app); err != nil {
		return nil, fmt.Errorf("updating gate status: %w", err)
	}

	var refreshed pipelinesv1alpha1.Application
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &refreshed); err != nil {
		return nil, fmt.Errorf("getting refreshed application: %w", err)
	}

	return connect.NewResponse(&paprikav1.RejectGateResponse{
		Application: convertApplication(&refreshed),
	}), nil
}

// PaprikaServer RBAC for RollbackRelease.
// +kubebuilder:rbac:groups=pipelines.paprika.io,resources=releases,verbs=get;update;patch

// PaprikaServer RBAC for Rollout RPCs.
// +kubebuilder:rbac:groups=rollouts.paprika.io,resources=rollouts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=rollouts.paprika.io,resources=rollouts/status,verbs=get;update;patch

// RollbackRelease requests the release controller to roll a release back to the
// previous viable snapshot. It works for both failed and healthy releases by
// setting a rollback annotation and ensuring the release's OnFailure action is
// configured to rollback.
func (s *PaprikaServer) RollbackRelease(
	ctx context.Context,
	req *connect.Request[paprikav1.RollbackReleaseRequest],
) (*connect.Response[paprikav1.RollbackReleaseResponse], error) {
	var release pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &release); err != nil {
		return nil, fmt.Errorf("getting release: %w", err)
	}

	app, err := s.authorizeReleaseRollbackWrite(ctx, &release)
	if err != nil {
		return nil, err
	}

	var bound *engine.RollbackBinding
	if hasRollbackBindingFields(req.Msg) {
		bound, err = s.prepareBoundRollback(ctx, &release, app, req.Msg)
		if err != nil {
			return nil, err
		}
	}

	if err := s.stampRollbackRequest(&release, bound); err != nil {
		return nil, err
	}
	if err := s.client.Update(ctx, &release); err != nil {
		if apierrors.IsConflict(err) {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				errors.New("release changed concurrently while requesting rollback; refresh rollback plan and retry"))
		}
		return nil, fmt.Errorf("requesting rollback: %w", err)
	}

	var refreshed pipelinesv1alpha1.Release
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: req.Msg.Namespace, Name: req.Msg.Name}, &refreshed); err != nil {
		return nil, fmt.Errorf("getting refreshed release: %w", err)
	}
	return connect.NewResponse(buildRollbackReleaseResponse(&refreshed, bound)), nil
}

func (s *PaprikaServer) authorizeReleaseRollbackWrite(
	ctx context.Context,
	release *pipelinesv1alpha1.Release,
) (*pipelinesv1alpha1.Application, error) {
	app, err := s.owningApplication(ctx, release)
	if err != nil {
		if s.authorizer == nil {
			// Nothing to decide, so a rollback doesn't wait for the answer.
			return nil, nil
		}
		return nil, err
	}
	if app == nil {
		err = s.authorizeLabeledProject(ctx, auth.ActionWrite, auth.ResourceReleases, release)
	} else {
		err = s.authorizeApplication(ctx, auth.ActionWrite, app)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return app, nil
}

func (s *PaprikaServer) stampRollbackRequest(release *pipelinesv1alpha1.Release, bound *engine.RollbackBinding) error {
	if release.Annotations == nil {
		release.Annotations = make(map[string]string)
	}
	release.Annotations[rollbackAnnotation] = strconv.FormatInt(s.now().UnixNano(), 10)
	if bound != nil {
		rawBinding, err := engine.MarshalRollbackBinding(bound)
		if err != nil {
			return fmt.Errorf("encoding rollback binding: %w", err)
		}
		release.Annotations[engine.RollbackBindingAnnotation] = rawBinding
	}
	if release.Spec.OnFailure == nil {
		release.Spec.OnFailure = &pipelinesv1alpha1.FailureAction{}
	}
	release.Spec.OnFailure.Action = "rollback"
	return nil
}

func buildRollbackReleaseResponse(refreshed *pipelinesv1alpha1.Release, bound *engine.RollbackBinding) *paprikav1.RollbackReleaseResponse {
	resp := &paprikav1.RollbackReleaseResponse{
		Release:            convertRelease(refreshed),
		CurrentReleaseName: refreshed.Name,
		CurrentReleaseUid:  string(refreshed.UID),
	}
	if bound != nil {
		resp.RestoreReleaseName = bound.RestoreRelease
		resp.RestoreReleaseUid = bound.RestoreReleaseUID
		resp.SnapshotName = bound.SnapshotName
		resp.SnapshotHash = bound.SnapshotHash
		resp.PlanVersion = bound.PlanVersion
	}
	return resp
}
