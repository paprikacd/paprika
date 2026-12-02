package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	sandbox "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	apiserver "github.com/benebsworth/paprika/internal/api"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type consoleAddress chan string

func (c consoleAddress) Write(p []byte) (int, error) {
	c <- string(p)
	return len(p), nil
}

func TestLocalWorkloadConsole(t *testing.T) {
	assets := os.Getenv("KUBEBUILDER_ASSETS")
	if assets == "" {
		t.Skip("make test supplies the envtest binaries")
	}
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute)
	defer stop()
	root := filepath.Join("..", "..")
	c, err := newCluster(ctx, &options{assets: assets, root: root}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.stop()) })
	lab, err := newSmoke(c)
	require.NoError(t, err)
	require.NoError(t, lab.waitForFixtureRoles(ctx))
	checkIndependentProviderReports(t, lab)
	addr := make(consoleAddress, 1)
	done := make(chan error, 1)
	go func() { done <- lab.serveConsole(ctx, filepath.Join(root, "ui", "out"), addr, lab.emulator.step) }()
	defer func() { stop(); assert.NoError(t, <-done) }()
	var url string
	select {
	case msg := <-addr:
		url = strings.Split(strings.TrimPrefix(msg, "Workloads console: "), "/dashboard")[0]
	case <-ctx.Done():
		t.Fatal("console did not start")
	}
	checkExportedWorkloadsPage(ctx, t, root, url)
	service := v1connect.NewPaprikaServiceClient(http.DefaultClient, url)
	workload, err := service.CreateWorkload(ctx, connect.NewRequest(&pb.CreateWorkloadRequest{
		Namespace: namespace, Project: project, Name: "console-build", Cpu: "500m", Memory: "256Mi",
		Image: "busybox:1.37", EgressPolicy: "deny", MaxLifetimeSeconds: 600,
	}))
	require.NoError(t, err)
	w := workload.Msg.Workload
	require.NotEmpty(t, w.Uid)
	get := connect.NewRequest(&pb.GetWorkloadRequest{Namespace: namespace, Name: w.Name, Uid: w.Uid})
	require.Eventually(t, func() bool {
		d, getErr := service.GetWorkload(ctx, get)
		return getErr == nil && d.Msg.Workload.Phase == string(sandbox.SandboxReady) && d.Msg.Workload.Adapter == adapter
	}, 15*time.Second, 200*time.Millisecond)
	detail, err := service.GetWorkload(ctx, get)
	require.NoError(t, err)
	assert.Nil(t, detail.Msg.Workload.Usage)
	run := &pb.CreateWorkloadRunRequest{Namespace: namespace, Name: w.Name, Uid: w.Uid, RunName: "console-echo", Command: []string{"/bin/echo", "console receipt"}, TimeoutSeconds: 30}
	_, err = service.CreateWorkloadRun(ctx, connect.NewRequest(run))
	require.NoError(t, err)
	_, err = service.CreateWorkloadRun(ctx, connect.NewRequest(run))
	require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
	require.Eventually(t, func() bool {
		d, getErr := service.GetWorkload(ctx, get)
		return getErr == nil && len(d.Msg.Runs) == 1 && d.Msg.Runs[0].Phase == "Succeeded" && d.Msg.Runs[0].ExitCode != nil && *d.Msg.Runs[0].ExitCode == 0
	}, 15*time.Second, 200*time.Millisecond)
	failed := createRejectedPlacement(ctx, t, service)
	checkConsoleObservations(t, lab, service, get)
	_, err = service.TerminateWorkload(ctx, connect.NewRequest(&pb.TerminateWorkloadRequest{Namespace: namespace, Name: failed.Name, Uid: failed.Uid}))
	require.NoError(t, err)
	_, err = service.TerminateWorkload(ctx, connect.NewRequest(&pb.TerminateWorkloadRequest{Namespace: namespace, Name: w.Name, Uid: "older-instance"}))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	_, err = service.TerminateWorkload(ctx, connect.NewRequest(&pb.TerminateWorkloadRequest{Namespace: namespace, Name: w.Name, Uid: w.Uid}))
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		// Omitting namespace follows the same route as the unscoped browser page.
		result, err := service.ListWorkloads(ctx, connect.NewRequest(&pb.ListWorkloadsRequest{}))
		return err == nil && len(result.Msg.Workloads) == 0
	}, 15*time.Second, 200*time.Millisecond)
}

func checkConsoleObservations(t *testing.T, lab *smoke, service v1connect.PaprikaServiceClient, get *connect.Request[pb.GetWorkloadRequest]) {
	t.Helper()
	var box sandbox.Sandbox
	require.NoError(t, lab.admin.Get(t.Context(), client.ObjectKey{Namespace: get.Msg.Namespace, Name: get.Msg.Name}, &box))
	zero := int64(0)
	box.Status.Usage = &sandbox.SandboxUsage{ObservedAt: metav1.Now(), CPUMillicores: &zero, AccruedCharge: &sandbox.SandboxCharge{Currency: "AUD", AmountMicros: 1500}}
	require.NoError(t, lab.admin.Status().Update(t.Context(), &box))
	result, err := service.GetWorkload(t.Context(), get)
	require.NoError(t, err)
	u := result.Msg.Workload.Usage
	require.NotNil(t, u)
	require.NotNil(t, u.CpuMillicores)
	assert.Zero(t, *u.CpuMillicores)
	assert.Nil(t, u.MemoryBytes)
	assert.Equal(t, int64(1500), u.AccruedCharge.AmountMicros)
	assert.Equal(t, "AUD", u.AccruedCharge.Currency)
}

// A provider rejection remains inspectable alongside a healthy instance.
func createRejectedPlacement(ctx context.Context, t *testing.T, service v1connect.PaprikaServiceClient) *pb.Workload {
	t.Helper()
	created, err := service.CreateWorkload(ctx, connect.NewRequest(&pb.CreateWorkloadRequest{
		Namespace: namespace, Project: project, Name: "image-review", Image: "unsupported:test", EgressPolicy: "deny",
		Cpu: "1", Memory: "128Mi", MaxLifetimeSeconds: 600,
	}))
	require.NoError(t, err)
	box := created.Msg.Workload
	require.Eventually(t, func() bool {
		detail, getErr := service.GetWorkload(ctx, connect.NewRequest(&pb.GetWorkloadRequest{Namespace: namespace, Name: box.Name, Uid: box.Uid}))
		return getErr == nil && detail.Msg.Workload.Phase == "Failed" && len(detail.Msg.Conditions) == 1 && detail.Msg.Conditions[0].Reason == "UnsupportedRequest"
	}, 10*time.Second, 200*time.Millisecond)
	return box
}

func checkExportedWorkloadsPage(ctx context.Context, t *testing.T, root, url string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, "ui", "out", "dashboard", "workloads", "index.html")); os.IsNotExist(err) {
		t.Log("UI export absent; exercising live RPCs only")
		return
	}
	get := func(path string) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+path, http.NoBody)
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return string(body)
	}
	html := get("/dashboard/workloads/")
	require.Contains(t, html, "<title>Workloads")
	chunk := regexp.MustCompile(`<script src="(/_next/static/[^"]+\.js)"`).FindStringSubmatch(html)
	require.Len(t, chunk, 2)
	require.NotEmpty(t, get(chunk[1]))
	t.Log("served Workloads HTML and its JavaScript from the same address as the live API")
}

// Exercise adapter-authored /status on admitted Kubernetes objects before the
// local compute reconciler starts. These fixtures represent independent meters.
func checkIndependentProviderReports(t *testing.T, lab *smoke) {
	t.Helper()
	api := apiserver.NewPaprikaServer(client.NewNamespacedClient(lab.editor, namespace), nil)
	_, handler := v1connect.NewPaprikaServiceHandler(api, connect.WithInterceptors(apiserver.K8sErrorInterceptor()))
	server := httptest.NewServer(handler)
	defer server.Close()
	console := v1connect.NewPaprikaServiceClient(server.Client(), server.URL)
	cpu, memory := int64(125), int64(64<<20)
	type binding struct {
		adapter, region, capability, currency string
		cpu, memory                           *int64
	}
	bindings := []binding{
		{"compute-a", "local-a", "snapshot", "AUD", &cpu, nil},
		{"pool-b", "local-b", "guest-agent", "USD", nil, &memory},
	}
	ctx := t.Context()
	for _, b := range bindings {
		created, err := console.CreateWorkload(ctx, connect.NewRequest(&pb.CreateWorkloadRequest{
			Namespace: namespace, Project: project, Name: b.adapter, Image: "fixture:test", Cpu: "1", Memory: "256Mi", MaxLifetimeSeconds: 600,
			ProviderLabels: map[string]string{"compute.example/pool": b.adapter},
		}))
		require.NoError(t, err)
		var box sandbox.Sandbox
		require.NoError(t, lab.emulator.api.Get(ctx, client.ObjectKey{Namespace: namespace, Name: b.adapter}, &box))
		require.Equal(t, created.Msg.Workload.Uid, string(box.UID))
		box.Status.Phase = sandbox.SandboxReady
		box.Status.ProviderRef = &sandbox.ProviderReference{Adapter: b.adapter, ID: "instance-" + b.adapter, Region: b.region}
		box.Status.Capabilities = []string{b.capability}
		box.Status.Usage = &sandbox.SandboxUsage{ObservedAt: metav1.Now(), CPUMillicores: b.cpu, MemoryBytes: b.memory,
			AccruedCharge: &sandbox.SandboxCharge{AmountMicros: 1250, Currency: b.currency}}
		require.NoError(t, lab.emulator.api.Status().Update(ctx, &box))
	}
	result, err := console.ListWorkloads(ctx, connect.NewRequest(&pb.ListWorkloadsRequest{Namespace: namespace}))
	require.NoError(t, err)
	require.Len(t, result.Msg.Workloads, len(bindings))
	for i, item := range result.Msg.Workloads {
		b := bindings[i] // inventory is sorted by namespace and workload name
		assert.Equal(t, b.adapter, item.Adapter)
		assert.Equal(t, b.region, item.Region)
		assert.Equal(t, []string{b.capability}, item.Capabilities)
		assert.Equal(t, "compute.example/pool="+b.adapter, item.PlacementSelector)
		require.NotNil(t, item.Usage)
		assert.Equal(t, b.cpu, item.Usage.CpuMillicores)
		assert.Equal(t, b.memory, item.Usage.MemoryBytes)
		require.NotNil(t, item.Usage.AccruedCharge)
		assert.Equal(t, b.currency, item.Usage.AccruedCharge.Currency)
		_, deleteErr := console.TerminateWorkload(ctx, connect.NewRequest(&pb.TerminateWorkloadRequest{Namespace: namespace, Name: item.Name, Uid: item.Uid}))
		require.NoError(t, deleteErr)
	}
	t.Log("two adapter status fixtures preserved distinct bindings, capabilities, partial measurements and currencies")
}
