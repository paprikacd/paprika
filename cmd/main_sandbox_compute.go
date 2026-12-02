package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/pflag"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/benebsworth/paprika/internal/sandbox/kubeagent"
	"github.com/benebsworth/paprika/internal/sandbox/placement"
)

func runSandboxCompute(ctx context.Context, cfg *cliConfig, scheme *runtime.Scheme) error {
	pools, err := sandboxComputeConfig(cfg)
	if err != nil {
		return err
	}
	config, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("load Kubernetes config: %w", err)
	}
	mgr, err := newSandboxComputeManager(cfg, config, scheme)
	if err != nil {
		return err
	}
	// Direct reads fence provisioning and execution against current Kubernetes UIDs.
	cl, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create sandbox client: %w", err)
	}
	agent, err := kubeagent.ThroughPod(config, cfg.SandboxAgentNamespace, cfg.SandboxAgentPod)
	if err != nil {
		return fmt.Errorf("connect to apply agent: %w", err)
	}
	provider, err := kubeagent.New(cfg.SandboxNamespace, cfg.SandboxProject, pools, cl, config, agent)
	if err != nil {
		return fmt.Errorf("create compute provider: %w", err)
	}
	if err = provider.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("configure compute watches: %w", err)
	}
	if err := mgr.Start(ctx); err != nil {
		return fmt.Errorf("run sandbox compute manager: %w", err)
	}
	return nil
}

func newSandboxComputeManager(cfg *cliConfig, config *rest.Config, scheme *runtime.Scheme) (ctrl.Manager, error) {
	mgr, err := ctrl.NewManager(config, ctrl.Options{
		Scheme: scheme, Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{cfg.SandboxNamespace: {}}},
		LeaderElection: true, LeaderElectionID: "paprika-sandbox-compute", LeaderElectionNamespace: cfg.SandboxNamespace,
		Metrics: metrics.Options{BindAddress: cfg.MetricsAddr}, HealthProbeBindAddress: cfg.ProbeAddr,
	})
	if err != nil {
		return nil, fmt.Errorf("create sandbox manager: %w", err)
	}
	if err = mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return nil, fmt.Errorf("register health check: %w", err)
	}
	if err = mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return nil, fmt.Errorf("register readiness check: %w", err)
	}
	return mgr, nil
}

func registerSandboxComputeFlags(fs *pflag.FlagSet) {
	fs.String("sandbox-namespace", "", "Workload namespace for sandbox-compute mode.")
	fs.String("sandbox-project", "", "AppProject admitted by this compute controller.")
	fs.String("sandbox-pools", "", "Operator compute pool YAML for sandbox-compute mode.")
	fs.String("sandbox-agent-namespace", "paprika-agent-system", "Namespace of the Pod running the Paprika apply agent.")
	fs.String("sandbox-agent-pod", "paprika-agent", "Name of the Paprika apply agent Pod listening on port 8083.")
}

func sandboxComputeConfig(cfg *cliConfig) (placement.Catalog, error) {
	if len(validation.IsDNS1123Label(cfg.SandboxNamespace)) != 0 || len(validation.IsDNS1123Subdomain(cfg.SandboxProject)) != 0 {
		return placement.Catalog{}, errors.New("sandbox-compute requires a valid --sandbox-namespace and --sandbox-project")
	}
	if len(validation.IsDNS1123Label(cfg.SandboxAgentNamespace)) != 0 || len(validation.IsDNS1123Subdomain(cfg.SandboxAgentPod)) != 0 {
		return placement.Catalog{}, errors.New("invalid sandbox agent namespace or Pod name")
	}
	data, err := os.ReadFile(cfg.SandboxPools)
	if err != nil {
		return placement.Catalog{}, fmt.Errorf("read --sandbox-pools: %w", err)
	}
	pools, err := placement.Parse(data)
	if err != nil {
		return placement.Catalog{}, fmt.Errorf("configure compute pools: %w", err)
	}
	return pools, nil
}
