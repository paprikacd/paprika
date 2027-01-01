// Package reposerver provides a dedicated source resolution and rendering service.
package reposerver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	paprika "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/cache"
	"github.com/benebsworth/paprika/internal/controller/pipelines"
	"github.com/benebsworth/paprika/internal/engine"
	"github.com/benebsworth/paprika/internal/httpx"
	"github.com/benebsworth/paprika/internal/mtls"
)

// repoCache is the smallest cache interface needed by the repo server.
type repoCache interface {
	cache.Getter
	cache.Setter
	cache.PrefixDeleter
}

// Server provides cached source resolution and manifest rendering.
type Server struct {
	v1connect.UnimplementedPaprikaServiceHandler
	renderer    pipelines.SourceResolvingRenderer
	workDir     string
	cache       repoCache
	invalidator *cache.Invalidator
}

// NewServer creates a repo server with the given working directory and cache.
func NewServer(workDir string, c repoCache) *Server {
	return NewServerWithClient(workDir, c, nil)
}

// NewServerWithClient creates a repo server with the given working directory, cache, and Kubernetes client.
func NewServerWithClient(workDir string, c repoCache, k8sClient client.Client) *Server {
	base := engine.NewHelmSDKRendererWithClient(workDir, k8sClient)
	s := &Server{
		renderer: engine.NewCachedTemplateRenderer(base, c, workDir, 0),
		workDir:  workDir,
		cache:    c,
	}
	if c != nil {
		s.invalidator = cache.NewInvalidator(c)
	}
	return s
}

// ResolveSource resolves a template source.
func (s *Server) ResolveSource(ctx context.Context, req *connect.Request[paprikav1.ResolveSourceRequest]) (*connect.Response[paprikav1.ResolveSourceResponse], error) {
	log := log.FromContext(ctx)
	log.Info("Resolving source", "namespace", req.Msg.Namespace, "name", req.Msg.Name)

	tmpl, err := decodeTemplate(req.Msg.Type, req.Msg.SpecJson)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("decode template: %w", err))
	}
	tmpl.Namespace = req.Msg.Namespace
	tmpl.Name = req.Msg.Name

	result, err := s.renderer.ResolveSource(ctx, tmpl)
	if err != nil {
		log.Error(err, "Failed to resolve source", "namespace", req.Msg.Namespace, "name", req.Msg.Name, "type", req.Msg.Type)
		return nil, fmt.Errorf("resolve source: %w", err)
	}
	if result == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("source type %q produced no result", req.Msg.Type))
	}
	log.Info("Resolved source", "namespace", req.Msg.Namespace, "name", req.Msg.Name, "hash", result.Hash, "revision", result.Revision)

	return connect.NewResponse(&paprikav1.ResolveSourceResponse{
		LocalPath: result.LocalPath,
		Hash:      result.Hash,
		Revision:  result.Revision,
	}), nil
}

// Render renders a template into manifests.
func (s *Server) Render(ctx context.Context, req *connect.Request[paprikav1.RenderRequest]) (*connect.Response[paprikav1.RenderResponse], error) {
	log := log.FromContext(ctx)
	log.Info("Rendering template", "namespace", req.Msg.Namespace, "name", req.Msg.Name)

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
		log.Error(err, "Failed to render template", "namespace", req.Msg.Namespace, "name", req.Msg.Name, "type", req.Msg.Type)
		return nil, fmt.Errorf("render template: %w", err)
	}

	return connect.NewResponse(&paprikav1.RenderResponse{Manifests: manifests}), nil
}

// Handler returns an HTTP handler for the repo server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	_, handler := v1connect.NewPaprikaServiceHandler(s, connect.WithReadMaxBytes(10*1024*1024))
	mux.Handle("/paprika.v1.PaprikaService/", handler)
	mux.HandleFunc("/invalidate", s.handleInvalidate)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("ok")); err != nil {
			log.FromContext(r.Context()).Error(err, "Failed to write healthz response")
		}
	})
	return mux
}

type invalidateRequest struct {
	SourceType string `json:"sourceType"`
	SourceURL  string `json:"sourceUrl"`
	Revision   string `json:"revision"`
}

const (
	maxInvalidateBodyBytes   = 64 << 10
	reposerverMaxHeaderBytes = 64 << 10
)

func (s *Server) handleInvalidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.invalidator == nil {
		http.Error(w, "cache invalidation not available", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxInvalidateBodyBytes)
	var req invalidateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if err := s.invalidator.Invalidate(r.Context(), req.SourceType, req.SourceURL, req.Revision); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
		log.FromContext(r.Context()).Error(err, "Failed to write invalidate response")
	}
}

// Run starts the repo server on the given address.
func (s *Server) Run(ctx context.Context, addr string) error {
	srv := httpx.WithH2C(&http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    reposerverMaxHeaderBytes,
	})
	log.FromContext(ctx).Info("Starting repo server", "addr", addr)
	go func() {
		<-ctx.Done()
		if err := srv.Close(); err != nil {
			log.FromContext(ctx).Error(err, "Failed to close repo server")
		}
	}()
	cert, key, tlsCfg, ok, err := mtls.ServerTLSConfig()
	if err != nil {
		return fmt.Errorf("repo server tls config error: %w", err)
	}
	if ok {
		mtls.ApplyToServer(srv, tlsCfg)
		log.FromContext(ctx).Info("Starting repo server with TLS", "addr", addr, "cert", cert, "key", key, "requireClientCert", tlsCfg.ClientCAs != nil)
		if err := srv.ListenAndServeTLS(cert, key); err != nil && err != http.ErrServerClosed {
			return fmt.Errorf("repo server error: %w", err)
		}
		return nil
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("repo server error: %w", err)
	}
	return nil
}

func (s *Server) ListPipelines(ctx context.Context, req *connect.Request[paprikav1.ListPipelinesRequest]) (*connect.Response[paprikav1.ListPipelinesResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListPipelines"))
}

func (s *Server) ListReleases(ctx context.Context, req *connect.Request[paprikav1.ListReleasesRequest]) (*connect.Response[paprikav1.ListReleasesResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListReleases"))
}

func (s *Server) ListStages(ctx context.Context, req *connect.Request[paprikav1.ListStagesRequest]) (*connect.Response[paprikav1.ListStagesResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListStages"))
}

func (s *Server) ListApplications(ctx context.Context, req *connect.Request[paprikav1.ListApplicationsRequest]) (*connect.Response[paprikav1.ListApplicationsResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListApplications"))
}

// ListPolicies is not implemented by the repo server.
func (s *Server) ListPolicies(ctx context.Context, req *connect.Request[paprikav1.ListPoliciesRequest]) (*connect.Response[paprikav1.ListPoliciesResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListPolicies"))
}

func (s *Server) GetApplication(ctx context.Context, req *connect.Request[paprikav1.GetApplicationRequest]) (*connect.Response[paprikav1.GetApplicationResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetApplication"))
}

func (s *Server) SyncApplication(ctx context.Context, req *connect.Request[paprikav1.SyncApplicationRequest]) (*connect.Response[paprikav1.SyncApplicationResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement SyncApplication"))
}

func (s *Server) ApproveGate(ctx context.Context, req *connect.Request[paprikav1.ApproveGateRequest]) (*connect.Response[paprikav1.ApproveGateResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ApproveGate"))
}

// ListGateStatus is not implemented by the repo server.
func (s *Server) ListGateStatus(ctx context.Context, req *connect.Request[paprikav1.ListGateStatusRequest]) (*connect.Response[paprikav1.ListGateStatusResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListGateStatus"))
}

// RejectGate is not implemented by the repo server.
func (s *Server) RejectGate(ctx context.Context, req *connect.Request[paprikav1.RejectGateRequest]) (*connect.Response[paprikav1.RejectGateResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement RejectGate"))
}

// ApplyBundle is not implemented by the repo server.
func (s *Server) ApplyBundle(ctx context.Context, req *connect.Request[paprikav1.ApplyBundleRequest]) (*connect.Response[paprikav1.ApplyBundleResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ApplyBundle"))
}

// RollbackRelease is not implemented by the repo server.
func (s *Server) RollbackRelease(ctx context.Context, req *connect.Request[paprikav1.RollbackReleaseRequest]) (*connect.Response[paprikav1.RollbackReleaseResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement RollbackRelease"))
}

// ListApplicationSets is not implemented by the repo server.
func (s *Server) ListApplicationSets(ctx context.Context, req *connect.Request[paprikav1.ListApplicationSetsRequest]) (*connect.Response[paprikav1.ListApplicationSetsResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListApplicationSets"))
}

// GetApplicationSet is not implemented by the repo server.
func (s *Server) GetApplicationSet(ctx context.Context, req *connect.Request[paprikav1.GetApplicationSetRequest]) (*connect.Response[paprikav1.GetApplicationSetResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetApplicationSet"))
}

// ListNotificationConfigs is not implemented by the repo server.
func (s *Server) ListNotificationConfigs(ctx context.Context, req *connect.Request[paprikav1.ListNotificationConfigsRequest]) (*connect.Response[paprikav1.ListNotificationConfigsResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListNotificationConfigs"))
}

func decodeTemplate(sourceType string, data []byte) (*paprika.Template, error) {
	if len(data) == 0 {
		return nil, errors.New("empty spec json")
	}
	var spec paprika.TemplateSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("unmarshal spec: %w", err)
	}
	spec.Type = sourceType
	return &paprika.Template{Spec: spec}, nil
}

func decodeValues(data []byte) (map[string]string, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var values map[string]string
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("unmarshal values: %w", err)
	}
	return values, nil
}

var _ v1connect.PaprikaServiceHandler = (*Server)(nil)

// ListRollouts is not implemented by the repo server.
func (s *Server) ListRollouts(ctx context.Context, _ *connect.Request[paprikav1.ListRolloutsRequest]) (*connect.Response[paprikav1.ListRolloutsResponse], error) {
	log.FromContext(ctx).Info("ListRollouts not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListRollouts"))
}

// GetRollout is not implemented by the repo server.
func (s *Server) GetRollout(ctx context.Context, _ *connect.Request[paprikav1.GetRolloutRequest]) (*connect.Response[paprikav1.GetRolloutResponse], error) {
	log.FromContext(ctx).Info("GetRollout not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetRollout"))
}

// PromoteRollout is not implemented by the repo server.
func (s *Server) PromoteRollout(ctx context.Context, _ *connect.Request[paprikav1.PromoteRolloutRequest]) (*connect.Response[paprikav1.PromoteRolloutResponse], error) {
	log.FromContext(ctx).Info("PromoteRollout not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement PromoteRollout"))
}

// AbortRollout is not implemented by the repo server.
func (s *Server) AbortRollout(ctx context.Context, _ *connect.Request[paprikav1.AbortRolloutRequest]) (*connect.Response[paprikav1.AbortRolloutResponse], error) {
	log.FromContext(ctx).Info("AbortRollout not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement AbortRollout"))
}

// ListAnalysisRuns is not implemented by the repo server.
func (s *Server) ListAnalysisRuns(ctx context.Context, _ *connect.Request[paprikav1.ListAnalysisRunsRequest]) (*connect.Response[paprikav1.ListAnalysisRunsResponse], error) {
	log.FromContext(ctx).Info("ListAnalysisRuns not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListAnalysisRuns"))
}

// GetAnalysisRun is not implemented by the repo server.
func (s *Server) GetAnalysisRun(ctx context.Context, _ *connect.Request[paprikav1.GetAnalysisRunRequest]) (*connect.Response[paprikav1.GetAnalysisRunResponse], error) {
	log.FromContext(ctx).Info("GetAnalysisRun not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetAnalysisRun"))
}

// GetPipeline is not implemented by the repo server.
func (s *Server) GetPipeline(ctx context.Context, _ *connect.Request[paprikav1.GetPipelineRequest]) (*connect.Response[paprikav1.GetPipelineResponse], error) {
	log.FromContext(ctx).Info("GetPipeline not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetPipeline"))
}

// RetryStep is not implemented by the repo server.
func (s *Server) RetryStep(ctx context.Context, _ *connect.Request[paprikav1.RetryStepRequest]) (*connect.Response[paprikav1.RetryStepResponse], error) {
	log.FromContext(ctx).Info("RetryStep not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement RetryStep"))
}

// SkipStep is not implemented by the repo server.
func (s *Server) SkipStep(ctx context.Context, _ *connect.Request[paprikav1.SkipStepRequest]) (*connect.Response[paprikav1.SkipStepResponse], error) {
	log.FromContext(ctx).Info("SkipStep not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement SkipStep"))
}

// CancelPipeline is not implemented by the repo server.
func (s *Server) CancelPipeline(ctx context.Context, _ *connect.Request[paprikav1.CancelPipelineRequest]) (*connect.Response[paprikav1.CancelPipelineResponse], error) {
	log.FromContext(ctx).Info("CancelPipeline not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement CancelPipeline"))
}

// GetStepLogs is not implemented by the repo server.
func (s *Server) GetStepLogs(ctx context.Context, _ *connect.Request[paprikav1.GetStepLogsRequest]) (*connect.Response[paprikav1.GetStepLogsResponse], error) {
	log.FromContext(ctx).Info("GetStepLogs not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetStepLogs"))
}

// GetResource is not implemented by the repo server.
func (s *Server) GetResource(ctx context.Context, _ *connect.Request[paprikav1.GetResourceRequest]) (*connect.Response[paprikav1.GetResourceResponse], error) {
	log.FromContext(ctx).Info("GetResource not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetResource"))
}

// GetResourceTree is not implemented by the repo server.
func (s *Server) GetResourceTree(ctx context.Context, _ *connect.Request[paprikav1.GetResourceTreeRequest]) (*connect.Response[paprikav1.GetResourceTreeResponse], error) {
	log.FromContext(ctx).Info("GetResourceTree not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetResourceTree"))
}

// GetResourceLogs is not implemented by the repo server.
func (s *Server) GetResourceLogs(ctx context.Context, _ *connect.Request[paprikav1.GetResourceLogsRequest]) (*connect.Response[paprikav1.GetResourceLogsResponse], error) {
	log.FromContext(ctx).Info("GetResourceLogs not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetResourceLogs"))
}

// GetResourceTreeDetailed is not implemented by the repo server.
func (s *Server) GetResourceTreeDetailed(ctx context.Context, _ *connect.Request[paprikav1.GetResourceTreeDetailedRequest]) (*connect.Response[paprikav1.GetResourceTreeDetailedResponse], error) {
	log.FromContext(ctx).Info("GetResourceTreeDetailed not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetResourceTreeDetailed"))
}

// StreamResourceLogs is not implemented by the repo server.
func (s *Server) StreamResourceLogs(ctx context.Context, _ *connect.Request[paprikav1.StreamResourceLogsRequest], _ *connect.ServerStream[paprikav1.LogChunk]) error {
	log.FromContext(ctx).Info("StreamResourceLogs not implemented on repo server")
	return connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement StreamResourceLogs"))
}

// Investigate is not implemented by the repo server.
func (s *Server) Investigate(ctx context.Context, _ *connect.Request[paprikav1.InvestigateRequest]) (*connect.Response[paprikav1.InvestigateResponse], error) {
	log.FromContext(ctx).Info("Investigate not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement Investigate"))
}

// ListInvestigatorPlugins is not implemented by the repo server.
func (s *Server) ListInvestigatorPlugins(ctx context.Context, _ *connect.Request[paprikav1.ListInvestigatorPluginsRequest]) (*connect.Response[paprikav1.ListInvestigatorPluginsResponse], error) {
	log.FromContext(ctx).Info("ListInvestigatorPlugins not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListInvestigatorPlugins"))
}

// GetArtifact is not implemented by the repo server.
func (s *Server) GetArtifact(ctx context.Context, _ *connect.Request[paprikav1.GetArtifactRequest]) (*connect.Response[paprikav1.GetArtifactResponse], error) {
	log.FromContext(ctx).Info("GetArtifact not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement GetArtifact"))
}

// ListArtifacts is not implemented by the repo server.
func (s *Server) ListArtifacts(ctx context.Context, _ *connect.Request[paprikav1.ListArtifactsRequest]) (*connect.Response[paprikav1.ListArtifactsResponse], error) {
	log.FromContext(ctx).Info("ListArtifacts not implemented on repo server")
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("repo server does not implement ListArtifacts"))
}
