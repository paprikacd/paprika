package apiserver

import (
	"net/http"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/paprika/intelligence/v1/intelligencev1connect"
)

// IntelligenceServer exposes IntelligenceService backed by PaprikaServer's
// shared Kubernetes client, clock, RBAC authorizer, and #246 execution journal.
type IntelligenceServer struct {
	*PaprikaServer
}

// NewIntelligenceServer wraps a PaprikaServer to serve IntelligenceService.
func NewIntelligenceServer(s *PaprikaServer) *IntelligenceServer {
	return &IntelligenceServer{PaprikaServer: s}
}

// IntelligenceMuxRegistrar returns a ServeMux registrar mounting
// /paprika.intelligence.v1.IntelligenceService/ with the same Connect interceptors.
func IntelligenceMuxRegistrar(s *PaprikaServer, opts ...connect.HandlerOption) func(*http.ServeMux) {
	path, handler := intelligencev1connect.NewIntelligenceServiceHandler(NewIntelligenceServer(s), opts...)
	return func(mux *http.ServeMux) {
		mux.Handle(path, handler)
	}
}
