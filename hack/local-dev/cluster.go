package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	clustersv1 "github.com/benebsworth/paprika/api/clusters/v1"
	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	clustersv1beta1 "github.com/benebsworth/paprika/api/clusters/v1beta1"
	corev1api "github.com/benebsworth/paprika/api/core/v1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	corev1beta1 "github.com/benebsworth/paprika/api/core/v1beta1"
	featureflagsv1alpha1 "github.com/benebsworth/paprika/api/featureflags/v1alpha1"
	observabilityv1 "github.com/benebsworth/paprika/api/observability/v1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	observabilityv1beta1 "github.com/benebsworth/paprika/api/observability/v1beta1"
	pipelinesv1 "github.com/benebsworth/paprika/api/pipelines/v1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	pipelinesv1beta1 "github.com/benebsworth/paprika/api/pipelines/v1beta1"
	policyv1alpha1 "github.com/benebsworth/paprika/api/policy/v1alpha1"
	providersv1alpha1 "github.com/benebsworth/paprika/api/providers/v1alpha1"
	rolloutsv1 "github.com/benebsworth/paprika/api/rollouts/v1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	rolloutsv1beta1 "github.com/benebsworth/paprika/api/rollouts/v1beta1"
	sandboxesv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

type localCluster struct {
	stateDir    string
	kubeconfig  string
	proxyURL    string
	scheme      *runtime.Scheme
	restConfig  *rest.Config
	ctrlClient  client.Client
	k8sClient   kubernetes.Interface
	dynClient   dynamic.Interface
	restMapper  meta.RESTMapper
	env         *envtest.Environment
	proxyServer *http.Server
}

func newLocalScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(appsv1.AddToScheme(scheme))
	utilruntime.Must(autoscalingv2.AddToScheme(scheme))
	utilruntime.Must(batchv1.AddToScheme(scheme))
	utilruntime.Must(corev1.AddToScheme(scheme))
	utilruntime.Must(networkingv1.AddToScheme(scheme))
	utilruntime.Must(pipelinesv1alpha1.AddToScheme(scheme))
	utilruntime.Must(pipelinesv1beta1.AddToScheme(scheme))
	utilruntime.Must(pipelinesv1.AddToScheme(scheme))
	utilruntime.Must(corev1alpha1.AddToScheme(scheme))
	utilruntime.Must(corev1beta1.AddToScheme(scheme))
	utilruntime.Must(corev1api.AddToScheme(scheme))
	utilruntime.Must(clustersv1alpha1.AddToScheme(scheme))
	utilruntime.Must(clustersv1beta1.AddToScheme(scheme))
	utilruntime.Must(clustersv1.AddToScheme(scheme))
	utilruntime.Must(rolloutsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(rolloutsv1beta1.AddToScheme(scheme))
	utilruntime.Must(rolloutsv1.AddToScheme(scheme))
	utilruntime.Must(observabilityv1alpha1.AddToScheme(scheme))
	utilruntime.Must(observabilityv1beta1.AddToScheme(scheme))
	utilruntime.Must(observabilityv1.AddToScheme(scheme))
	utilruntime.Must(featureflagsv1alpha1.AddToScheme(scheme))
	utilruntime.Must(providersv1alpha1.AddToScheme(scheme))
	utilruntime.Must(policyv1alpha1.AddToScheme(scheme))
	utilruntime.Must(sandboxesv1alpha1.AddToScheme(scheme))
	return scheme
}

func discoverEnvtestAssets(repoRoot, explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if fromEnv := strings.TrimSpace(os.Getenv("KUBEBUILDER_ASSETS")); fromEnv != "" {
		return fromEnv
	}
	k8sDir := filepath.Join(repoRoot, "bin", "k8s")
	entries, err := os.ReadDir(k8sDir)
	if err != nil {
		return ""
	}
	var candidates []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		full := filepath.Join(k8sDir, entry.Name())
		if _, statErr := os.Stat(filepath.Join(full, "kube-apiserver")); statErr == nil {
			candidates = append(candidates, full)
		}
	}
	sort.Strings(candidates)
	if len(candidates) == 0 {
		return ""
	}
	return candidates[len(candidates)-1]
}

// startLocalCluster launches a private envtest kube-apiserver + etcd with all
// Paprika CRDs installed, wrapped behind a transparent Pod-Log proxy so both
// PaprikaServer and `kubectl logs -f` get live container logs.
func startLocalCluster(
	ctx context.Context,
	repoRoot, stateDir, assetsDir string,
	logHandler func(w http.ResponseWriter, r *http.Request, namespace, podName string),
) (*localCluster, error) {
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		return nil, fmt.Errorf("create local state dir: %w", err)
	}
	env, err := buildEnvtestEnvironment(repoRoot, assetsDir)
	if err != nil {
		return nil, err
	}

	rawCfg, err := env.Start()
	if err != nil {
		return nil, fmt.Errorf("start envtest kube-apiserver: %w", err)
	}
	rawCfg.QPS = 200
	rawCfg.Burst = 400

	proxyURL, proxySrv, err := startPodLogProxy(ctx, rawCfg, logHandler)
	if err != nil {
		closeLogged("envtest", env.Stop)
		return nil, fmt.Errorf("start pod-log proxy: %w", err)
	}

	lc, err := buildClusterClients(stateDir, proxyURL, env, proxySrv)
	if err != nil {
		closeLogged("pod-log proxy", proxySrv.Close)
		closeLogged("envtest", env.Stop)
		return nil, err
	}
	return lc, nil
}

func buildEnvtestEnvironment(repoRoot, assetsDir string) (*envtest.Environment, error) {
	crdDir := filepath.Join(repoRoot, "config", "crd", "bases")
	env := &envtest.Environment{
		UseExistingCluster:       ptr.To(false),
		CRDDirectoryPaths:        []string{crdDir},
		ErrorIfCRDPathMissing:    true,
		AttachControlPlaneOutput: false,
	}
	apiSrv := env.ControlPlane.GetAPIServer()
	apiSrv.Configure().Set("advertise-address", "127.0.0.1")
	apiSrv.Configure().Set("endpoint-reconciler-type", "none")

	resolvedAssets := discoverEnvtestAssets(repoRoot, assetsDir)
	if resolvedAssets != "" {
		absAssets, err := filepath.Abs(resolvedAssets)
		if err != nil {
			return nil, fmt.Errorf("resolve envtest assets: %w", err)
		}
		apiSrv.Path = filepath.Join(absAssets, "kube-apiserver")
		env.ControlPlane.Etcd = &envtest.Etcd{Path: filepath.Join(absAssets, "etcd")}
		env.ControlPlane.KubectlPath = filepath.Join(absAssets, "kubectl")
		slog.Info("starting private envtest Kubernetes API", "assets", absAssets)
		return env, nil
	}
	cacheDir, err := envtest.SetupEnvtestDefaultBinaryAssetsDirectory()
	if err != nil {
		return nil, fmt.Errorf("locate envtest binary cache: %w", err)
	}
	env.BinaryAssetsDirectory = cacheDir
	env.DownloadBinaryAssets = true
	env.DownloadBinaryAssetsVersion = "1.37.0"
	slog.Info("starting private envtest Kubernetes API (auto-assets)", "cache", cacheDir)
	return env, nil
}

func buildClusterClients(
	stateDir, proxyURL string,
	env *envtest.Environment,
	proxySrv *http.Server,
) (*localCluster, error) {
	proxyCfg := &rest.Config{
		Host:  proxyURL,
		QPS:   200,
		Burst: 400,
	}
	scheme := newLocalScheme()
	httpClient, err := rest.HTTPClientFor(proxyCfg)
	if err != nil {
		return nil, fmt.Errorf("build k8s http client: %w", err)
	}
	mapper, err := apiutil.NewDynamicRESTMapper(proxyCfg, httpClient)
	if err != nil {
		return nil, fmt.Errorf("build dynamic REST mapper: %w", err)
	}
	ctrlClient, err := client.New(proxyCfg, client.Options{Scheme: scheme, Mapper: mapper})
	if err != nil {
		return nil, fmt.Errorf("build controller-runtime client: %w", err)
	}
	k8sClient, err := kubernetes.NewForConfig(proxyCfg)
	if err != nil {
		return nil, fmt.Errorf("build kubernetes clientset: %w", err)
	}
	dynClient, err := dynamic.NewForConfig(proxyCfg)
	if err != nil {
		return nil, fmt.Errorf("build dynamic client: %w", err)
	}

	kubeconfigPath := filepath.Join(stateDir, "kubeconfig")
	if err := writeProxyKubeconfig(kubeconfigPath, proxyURL); err != nil {
		return nil, fmt.Errorf("write local kubeconfig: %w", err)
	}

	return &localCluster{
		stateDir:    stateDir,
		kubeconfig:  kubeconfigPath,
		proxyURL:    proxyURL,
		scheme:      scheme,
		restConfig:  proxyCfg,
		ctrlClient:  ctrlClient,
		k8sClient:   k8sClient,
		dynClient:   dynClient,
		restMapper:  mapper,
		env:         env,
		proxyServer: proxySrv,
	}, nil
}

func (c *localCluster) Close() error {
	var errs []error
	if c.proxyServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := c.proxyServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs = append(errs, err)
		}
	}
	if c.env != nil {
		if err := c.env.Stop(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func startPodLogProxy(
	ctx context.Context,
	upstreamCfg *rest.Config,
	logHandler func(w http.ResponseWriter, r *http.Request, namespace, podName string),
) (string, *http.Server, error) {
	targetURL, err := url.Parse(upstreamCfg.Host)
	if err != nil {
		return "", nil, fmt.Errorf("parse upstream apiserver URL: %w", err)
	}
	transport, err := rest.TransportFor(upstreamCfg)
	if err != nil {
		return "", nil, fmt.Errorf("build upstream apiserver transport: %w", err)
	}
	reverseProxy := httputil.NewSingleHostReverseProxy(targetURL)
	reverseProxy.Transport = transport
	reverseProxy.FlushInterval = 50 * time.Millisecond

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ns, pod, ok := parsePodLogPath(r.URL.Path); ok && r.Method == http.MethodGet && logHandler != nil {
			logHandler(w, r, ns, pod)
			return
		}
		reverseProxy.ServeHTTP(w, r)
	})

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("listen pod-log proxy: %w", err)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if srvErr := srv.Serve(ln); srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
			slog.Warn("pod-log proxy stopped", "error", srvErr)
		}
	}()
	return "http://" + ln.Addr().String(), srv, nil
}

// parsePodLogPath matches /api/v1/namespaces/{ns}/pods/{pod}/log.
func parsePodLogPath(path string) (namespace, podName string, ok bool) {
	const prefix = "/api/v1/namespaces/"
	const suffix = "/log"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", "", false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	parts := strings.Split(trimmed, "/")
	if len(parts) != 3 || parts[1] != "pods" || parts[0] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[0], parts[2], true
}

func writeProxyKubeconfig(path, serverURL string) error {
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["paprika-local"] = &clientcmdapi.Cluster{
		Server:                serverURL,
		InsecureSkipTLSVerify: true,
	}
	cfg.AuthInfos["paprika-local-admin"] = &clientcmdapi.AuthInfo{
		Username: "paprika-local-admin",
	}
	cfg.Contexts["paprika-local"] = &clientcmdapi.Context{
		Cluster:  "paprika-local",
		AuthInfo: "paprika-local-admin",
	}
	cfg.CurrentContext = "paprika-local"
	if err := clientcmd.WriteToFile(*cfg, path); err != nil {
		return fmt.Errorf("write kubeconfig %s: %w", path, err)
	}
	return nil
}
