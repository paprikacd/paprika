package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"
	"sigs.k8s.io/controller-runtime/pkg/client"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

// The demo uses the lab editor's Kubernetes identity and exposes only Workloads
// RPCs. The admin client and its private kubeconfig stay outside the web server.
func (s *smoke) serveConsole(ctx context.Context, dir string, info io.Writer, step func(context.Context) error) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for local console: %w", err)
	}
	defer listener.Close() //nolint:errcheck // Serve also closes the listener.
	host := listener.Addr().String()
	api := apiserver.NewPaprikaServer(client.NewNamespacedClient(s.editor, namespace), nil)
	_, rpc := v1connect.NewPaprikaServiceHandler(api, connect.WithInterceptors(apiserver.K8sErrorInterceptor()))
	mux := http.NewServeMux()
	for _, path := range []string{v1connect.PaprikaServiceListWorkloadsProcedure, v1connect.PaprikaServiceGetWorkloadProcedure,
		v1connect.PaprikaServiceCreateWorkloadProcedure, v1connect.PaprikaServiceCreateWorkloadRunProcedure, v1connect.PaprikaServiceTerminateWorkloadProcedure} {
		mux.Handle(path, otelhttp.NewHandler(rpc, path, otelhttp.WithPropagators(propagation.TraceContext{})))
	}
	mux.HandleFunc("/paprika.v1.PaprikaService/", http.NotFound)
	mux.HandleFunc("GET /auth/config", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"oidc":{"enabled":false},"basic":{"enabled":false},"session":{"refreshEnabled":false}}`); err != nil {
			return
		}
	})
	if err := mountWorkloadMCP(ctx, mux, rpc, "http://"+host); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(info, "Workloads console: http://%s/dashboard/workloads/?namespace=%s\n", host, namespace); err != nil {
		return fmt.Errorf("print console URL: %w", err)
	}
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	handler := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "local host required", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	group, gctx := errgroup.WithContext(ctx)
	group.Go(func() error { return serve(gctx, step) })
	group.Go(func() error {
		stop := context.AfterFunc(gctx, func() {
			_ = server.Close() //nolint:errcheck // The listener is also closed on return.
		})
		defer stop()
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve local console: %w", err)
		}
		return nil
	})
	if err := group.Wait(); err != nil {
		return fmt.Errorf("run workload console: %w", err)
	}
	return nil
}
