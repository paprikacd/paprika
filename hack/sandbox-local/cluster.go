package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	projectapi "github.com/benebsworth/paprika/api/core/v1alpha1"
	api "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/sandbox/placement"
)

type options struct {
	root, assets, consoleDir, agentArchive, poolFile string
	pools                                            placement.Catalog
	kind, serve                                      bool
}

type cluster struct {
	dir, kubeconfig, kubectl string
	cfg                      *rest.Config
	scheme                   *runtime.Scheme
	stop                     func() error
}

func command(ctx context.Context, binary string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, binary, args...).CombinedOutput() //nolint:gosec // Only local fixture tools and explicit argv are used.
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(binary), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (c *cluster) kube(ctx context.Context, args ...string) (string, error) {
	base := make([]string, 0, 5+len(args))
	base = append(base, "--kubeconfig", c.kubeconfig, "--cache-dir", filepath.Join(c.dir, "discovery"), "--request-timeout=20s")
	return command(ctx, c.kubectl, append(base, args...)...)
}

func newCluster(ctx context.Context, o *options, dir string) (_ *cluster, result error) {
	c := &cluster{dir: dir, kubeconfig: filepath.Join(dir, "kubeconfig"), scheme: runtime.NewScheme()}
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, projectapi.AddToScheme, api.AddToScheme} {
		if err := add(c.scheme); err != nil {
			return nil, fmt.Errorf("register scheme: %w", err)
		}
	}
	if o.kind {
		if err := c.startKind(ctx); err != nil {
			return nil, err
		}
	} else {
		if err := c.startEnvtest(o.assets); err != nil {
			return nil, err
		}
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, c.stop())
		}
	}()
	if err := c.install(ctx, o.root); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *cluster) startKind(ctx context.Context) error {
	name := filepath.Base(c.dir)
	c.kubectl = "kubectl"
	// Never select or adopt an existing cluster. The private kubeconfig is used
	// for creation, every subsequent kubectl operation, and deletion.
	clusters, err := command(ctx, "kind", "get", "clusters")
	if err != nil {
		return err
	}
	for _, existing := range strings.Fields(clusters) {
		if existing == name {
			return fmt.Errorf("kind cluster %s already exists", name)
		}
	}
	c.stop = func() error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		defer cancel()
		_, deleteErr := command(cleanup, "kind", "delete", "cluster", "--name", name, "--kubeconfig", c.kubeconfig)
		return deleteErr
	}
	if _, err = command(ctx, "kind", "create", "cluster", "--name", name, "--kubeconfig", c.kubeconfig, "--wait", "120s"); err != nil {
		return errors.Join(err, c.stop())
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", c.kubeconfig)
	if err != nil {
		return errors.Join(fmt.Errorf("read private kind config: %w", err), c.stop())
	}
	c.cfg = cfg
	got, err := c.kube(ctx, "config", "current-context")
	if err != nil {
		return errors.Join(err, c.stop())
	}
	if got != "kind-"+name {
		return errors.Join(fmt.Errorf("unexpected private kind context %q", got), c.stop())
	}
	return nil
}

func (c *cluster) startEnvtest(assets string) error {
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	server := env.ControlPlane.GetAPIServer()
	// A node-free control plane has no in-cluster API Service endpoint.
	server.Configure().Set("advertise-address", "127.0.0.1")
	server.Configure().Set("endpoint-reconciler-type", "none")
	if assets == "" {
		cache, err := envtest.SetupEnvtestDefaultBinaryAssetsDirectory()
		if err != nil {
			return fmt.Errorf("locate envtest binary cache: %w", err)
		}
		env.BinaryAssetsDirectory = cache
		env.DownloadBinaryAssets = true
		env.DownloadBinaryAssetsVersion = "1.37.0"
	} else {
		dir, err := filepath.Abs(assets)
		if err != nil {
			return fmt.Errorf("resolve envtest binaries: %w", err)
		}
		server.Path = filepath.Join(dir, "kube-apiserver")
		env.ControlPlane.Etcd = &envtest.Etcd{Path: filepath.Join(dir, "etcd")}
		env.ControlPlane.KubectlPath = filepath.Join(dir, "kubectl")
	}
	cfg, err := env.Start()
	if err != nil {
		return fmt.Errorf("start private Kubernetes API and etcd: %w", err)
	}
	c.cfg, c.stop, c.kubectl = cfg, env.Stop, env.ControlPlane.KubectlPath
	admin, err := env.AddUser(envtest.User{Name: "paprika-local-admin", Groups: []string{"system:masters"}}, nil)
	if err != nil {
		return errors.Join(fmt.Errorf("create local administrator: %w", err), c.stop())
	}
	data, err := admin.KubeConfig()
	if err != nil {
		return errors.Join(fmt.Errorf("build local kubeconfig: %w", err), c.stop())
	}
	if err = os.WriteFile(c.kubeconfig, data, 0600); err != nil {
		return errors.Join(fmt.Errorf("write private kubeconfig: %w", err), c.stop())
	}
	return nil
}

func (c *cluster) install(ctx context.Context, root string) error {
	base := filepath.Join(root, "config", "crd", "bases")
	crds := []string{"core.paprika.io_appprojects", "sandboxes.paprika.io_sandboxes", "sandboxes.paprika.io_sandboxruns"}
	args := make([]string, 0, 3+2*len(crds))
	args = append(args, "apply", "--server-side", "--validate=strict")
	for _, name := range crds {
		args = append(args, "-f", filepath.Join(base, name+".yaml"))
	}
	if _, err := c.kube(ctx, args...); err != nil {
		return err
	}
	if _, err := c.kube(ctx, "wait", "--for=condition=Established", "--timeout=30s", "crd/appprojects.core.paprika.io", "crd/sandboxes.sandboxes.paprika.io", "crd/sandboxruns.sandboxes.paprika.io"); err != nil {
		return err
	}
	if _, err := c.kube(ctx, "apply", "--server-side", "-f", filepath.Join(root, "config", "rbac", "sandbox_editor_role.yaml"), "-f", filepath.Join(root, "hack", "sandbox-local", "fixtures.yaml")); err != nil {
		return err
	}
	return nil
}

func (c *cluster) clientFor(identity string) (client.Client, error) {
	cfg := rest.CopyConfig(c.cfg)
	if identity != "" {
		cfg.Impersonate = rest.ImpersonationConfig{UserName: identity, Groups: []string{"system:authenticated"}}
	}
	cl, err := client.New(cfg, client.Options{Scheme: c.scheme})
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	return cl, nil
}
