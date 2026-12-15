package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/benebsworth/paprika/internal/insights"
)

type k8sStoreFlags struct {
	namespace  *string
	prefix     *string
	kubeconfig *string
}

func registerK8sStoreFlags(fs *flag.FlagSet) k8sStoreFlags {
	return k8sStoreFlags{
		namespace:  fs.String("k8s-store-namespace", "", "Kubernetes namespace for durable ConfigMap mirroring of dashboards, revisions, saved queries, ownership, and providers"),
		prefix:     fs.String("k8s-store-prefix", "paprika-insights", "ConfigMap name prefix and paprika.io/insights-store label value"),
		kubeconfig: fs.String("k8s-kubeconfig", "", "Optional kubeconfig path when mirroring to Kubernetes outside a cluster"),
	}
}

func (f k8sStoreFlags) openMirror() (insights.ObjectMirror, error) {
	if *f.namespace == "" {
		return nil, nil
	}
	client, err := insights.NewKubeClient(*f.kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("connect kubernetes store: %w", err)
	}
	mirror, err := insights.NewKubeMirror(client, *f.namespace, *f.prefix)
	if err != nil {
		return nil, fmt.Errorf("configure kubernetes store: %w", err)
	}
	return mirror, nil
}

// runSyncK8s synchronizes a local Insights data directory with Kubernetes
// ConfigMaps, seeding any local dashboards, revisions, saved queries,
// ownership records, and providers that are not yet present in Kubernetes.
func runSyncK8s(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync-k8s", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", "", "Local Insights data directory to synchronize")
	k8sFlags := registerK8sStoreFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *dataDir == "" || *k8sFlags.namespace == "" {
		writeLinef(stderr, "sync-k8s requires --data-dir and --k8s-store-namespace\n")
		return 2
	}
	mirror, err := k8sFlags.openMirror()
	if err != nil {
		writeLinef(stderr, "sync-k8s: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := mirror.Bootstrap(ctx, *dataDir); err != nil {
		writeLinef(stderr, "sync-k8s: %v\n", err)
		return 1
	}
	writeLinef(stdout, "synced %s with Kubernetes ConfigMaps in %s (prefix=%s)\n", *dataDir, *k8sFlags.namespace, *k8sFlags.prefix)
	return 0
}

func validateDevListen(dev bool, listen string) error {
	if !dev {
		return nil
	}
	host, _, err := net.SplitHostPort(listen)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !ip.IsLoopback() {
		return errors.New("--dev requires an explicit loopback listen address")
	}
	return nil
}

func openConfiguredService(listen, dataDir string, cfg *insights.Config, k8sStore k8sStoreFlags) (*insights.Server, net.Listener, error) {
	mirror, err := k8sStore.openMirror()
	if err != nil {
		return nil, nil, err
	}
	return openServiceWithMirror(listen, dataDir, cfg, mirror)
}

func writeLinef(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		slog.Debug("write sync-k8s output", "error", err)
	}
}
