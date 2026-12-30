package main

import (
	"context"
	"errors"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/benebsworth/paprika/internal/api/auth"
)

// keepAccessReport makes the list of what roles would refuse outlive this
// process, when a ConfigMap for it is configured. stop saves the last of it.
func keepAccessReport(ctx context.Context, cfg *cliConfig, authCfg *auth.Config, objects auth.RefusalObjects) (stop func(), err error) {
	if cfg.AuthReportConfigMap == "" && cfg.AuthReportNamespace == "" {
		return func() {}, nil
	}
	if cfg.AuthReportConfigMap == "" || cfg.AuthReportNamespace == "" {
		return nil, errors.New("PAPRIKA_AUTH_REPORT_CONFIGMAP and PAPRIKA_AUTH_REPORT_NAMESPACE must both be set")
	}
	if authCfg.Roles == nil || authCfg.Roles.Mode != auth.ModeReport {
		return func() {}, nil
	}
	store, err := auth.NewConfigMapRefusals(objects, cfg.AuthReportNamespace, cfg.AuthReportConfigMap)
	if err != nil {
		return nil, fmt.Errorf("keep what roles would refuse: %w", err)
	}
	return authCfg.Roles.Refusals.KeepIn(ctx, store), nil
}

// keepAPIAccessReport reads past the API server's cache, and its namespace
// scope: the list is where Paprika itself runs.
func keepAPIAccessReport(ctx context.Context, cfg *cliConfig, clients *apiClients) (stop func(), err error) {
	direct, err := client.New(negotiateProtobuf(clients.restConfig), client.Options{Scheme: clients.client.Scheme()})
	if err != nil {
		return nil, fmt.Errorf("create access report client: %w", err)
	}
	return keepAccessReport(ctx, cfg, &clients.authCfg, direct)
}
