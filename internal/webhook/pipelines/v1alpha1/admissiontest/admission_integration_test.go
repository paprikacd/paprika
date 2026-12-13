package admissiontest

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	pipelinewh "github.com/benebsworth/paprika/internal/webhook/pipelines/v1alpha1"
)

// TestRealAdmissionIntegration boots an envtest API server with TLS-backed
// mutating & validating webhook configurations and verifies live API-server
// registration, TLS handshake, defaulting, valid admission, and invalid
// rejection (#311 A6).
func TestRealAdmissionIntegration(t *testing.T) {
	if err := corev1alpha1.AddToScheme(scheme.Scheme); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	if err := pipelinesv1alpha1.AddToScheme(scheme.Scheme); err != nil {
		t.Fatalf("add pipelines scheme: %v", err)
	}

	root := filepath.Join("..", "..", "..", "..", "..")
	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join(root, "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
		WebhookInstallOptions: envtest.WebhookInstallOptions{
			Paths: []string{filepath.Join(root, "config", "webhook")},
		},
	}
	if binDir := findEnvtestBinaryDir(root); binDir != "" {
		testEnv.BinaryAssetsDirectory = binDir
	}

	cfg, err := testEnv.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() {
		if stopErr := testEnv.Stop(); stopErr != nil {
			t.Errorf("stop envtest: %v", stopErr)
		}
	})

	k8sClient, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatalf("create k8s client: %v", err)
	}

	whOpts := &testEnv.WebhookInstallOptions
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme.Scheme,
		WebhookServer: webhook.NewServer(webhook.Options{
			Host:    whOpts.LocalServingHost,
			Port:    whOpts.LocalServingPort,
			CertDir: whOpts.LocalServingCertDir,
		}),
		LeaderElection: false,
		Metrics:        metricsserver.Options{BindAddress: "0"},
	})
	if err != nil {
		t.Fatalf("create manager: %v", err)
	}

	for _, reg := range []func(ctrl.Manager) error{
		pipelinewh.SetupPipelineWebhookWithManager,
		pipelinewh.SetupApplicationWebhookWithManager,
		pipelinewh.SetupStageWebhookWithManager,
		pipelinewh.SetupReleaseWebhookWithManager,
		pipelinewh.SetupTemplateWebhookWithManager,
		pipelinewh.SetupArtifactWebhookWithManager,
	} {
		if err := reg(mgr); err != nil {
			t.Fatalf("register webhook: %v", err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	mgrDone := make(chan error, 1)
	go func() { mgrDone <- mgr.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if startErr := <-mgrDone; startErr != nil {
			t.Errorf("manager exit: %v", startErr)
		}
	})

	waitForWebhookTLS(ctx, t, whOpts.LocalServingHost, whOpts.LocalServingPort)
	assertPipelineAdmissionRoundTrip(ctx, t, k8sClient)
	assertStageAdmissionRoundTrip(ctx, t, k8sClient)
	assertArtifactAdmissionRoundTrip(ctx, t, k8sClient)
}

func waitForWebhookTLS(ctx context.Context, t *testing.T, host string, port int) {
	t.Helper()
	// #nosec G402 -- connecting to local envtest webhook server with self-signed cert
	tlsDialer := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: time.Second},
		Config:    &tls.Config{InsecureSkipVerify: true},
	}
	addr := fmt.Sprintf("%s:%d", host, port)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := tlsDialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("webhook TLS server at %s did not become ready", addr)
}

func assertPipelineAdmissionRoundTrip(ctx context.Context, t *testing.T, cl client.Client) {
	t.Helper()
	invalid := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "invalid-empty-steps", Namespace: "default"},
		Spec:       pipelinesv1alpha1.PipelineSpec{Steps: []pipelinesv1alpha1.PipelineStep{}},
	}
	if err := cl.Create(ctx, invalid); err == nil {
		t.Fatal("expected validating webhook to reject Pipeline with empty steps over API server")
	}

	valid := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "valid-pipeline", Namespace: "default"},
		Spec: pipelinesv1alpha1.PipelineSpec{
			Steps: []pipelinesv1alpha1.PipelineStep{
				{Name: "build", Image: "alpine:3.20", Script: "echo ok"},
			},
		},
	}
	if err := cl.Create(ctx, valid); err != nil {
		t.Fatalf("expected valid Pipeline to pass mutating+validating admission: %v", err)
	}
}

func assertStageAdmissionRoundTrip(ctx context.Context, t *testing.T, cl client.Client) {
	t.Helper()
	valid := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-stage", Namespace: "default"},
		Spec: pipelinesv1alpha1.StageSpec{
			Name:      "prod",
			Ring:      1,
			Templates: []string{"web"},
		},
	}
	if err := cl.Create(ctx, valid); err != nil {
		t.Fatalf("expected valid Stage to pass admission: %v", err)
	}
}

func assertArtifactAdmissionRoundTrip(ctx context.Context, t *testing.T, cl client.Client) {
	t.Helper()
	invalid := &pipelinesv1alpha1.Artifact{
		ObjectMeta: metav1.ObjectMeta{Name: "invalid-artifact", Namespace: "default"},
		Spec:       pipelinesv1alpha1.ArtifactSpec{Type: "oci", Reference: ""},
	}
	if err := cl.Create(ctx, invalid); err == nil {
		t.Fatal("expected validating webhook to reject Artifact with empty reference")
	}
	valid := &pipelinesv1alpha1.Artifact{
		ObjectMeta: metav1.ObjectMeta{Name: "valid-artifact", Namespace: "default"},
		Spec:       pipelinesv1alpha1.ArtifactSpec{Type: "oci", Reference: "ghcr.io/paprikacd/demo:v1"},
	}
	if err := cl.Create(ctx, valid); err != nil {
		t.Fatalf("expected valid Artifact to pass admission: %v", err)
	}
}

func findEnvtestBinaryDir(root string) string {
	if env := os.Getenv("KUBEBUILDER_ASSETS"); env != "" {
		return env
	}
	basePath := filepath.Join(root, "bin", "k8s")
	entries, err := os.ReadDir(basePath)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return filepath.Join(basePath, entry.Name())
		}
	}
	return ""
}
