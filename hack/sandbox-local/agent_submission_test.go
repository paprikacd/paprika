package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"

	agent "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/benebsworth/paprika/internal/agentclient"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

// Exercise the production HTTP apply handler and Kubernetes' real SSA
// preconditions, including a Pod replacement between the read and the write.
func TestAgentControlledPodSubmission(t *testing.T) {
	assets := os.Getenv("KUBEBUILDER_ASSETS")
	if assets == "" {
		t.Skip("make test supplies the envtest binaries")
	}
	ctx := t.Context()
	dir := t.TempDir()
	c := &cluster{dir: dir, kubeconfig: filepath.Join(dir, "kubeconfig")}
	require.NoError(t, c.startEnvtest(assets))
	t.Cleanup(func() { require.NoError(t, c.stop()) })
	kube, err := kubernetes.NewForConfig(c.cfg)
	require.NoError(t, err)
	ns := "default"
	_, err = kube.CoreV1().ServiceAccounts(ns).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "default"}}, metav1.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}
	start := func(cfg *rest.Config) (*agentclient.ControllerClient, *httptest.Server) {
		server, serverErr := agent.NewServer("submission-test", cfg)
		require.NoError(t, serverErr)
		httpServer := httptest.NewServer(server.Handler())
		t.Cleanup(httpServer.Close)
		return agentclient.NewControllerClient(httpServer.URL, httpServer.Client()), httpServer
	}
	first, origin := start(c.cfg)
	owner := metav1.OwnerReference{Kind: "ConfigMap", APIVersion: "v1", Name: "owner", UID: "owner-1", Controller: ptr.To(true)}
	pod := &corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: "work", Namespace: ns, OwnerReferences: []metav1.OwnerReference{owner}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "work", Image: "busybox:1.37"}}},
	}
	raw, err := json.Marshal(pod)
	require.NoError(t, err)
	req := &agent.ApplyRequest{Namespace: ns, AppName: "submission-test", Manifests: raw}
	const submissions = 8
	var wg sync.WaitGroup
	replies := make([]*agent.ApplyResponse, submissions)
	errs := make([]error, submissions)
	for i := range submissions {
		wg.Go(func() { replies[i], errs[i] = first.Apply(ctx, req) })
	}
	wg.Wait()
	for i, reply := range replies {
		require.NoError(t, errs[i])
		require.Empty(t, reply.Errors)
		require.Equal(t, 1, reply.Applied)
	}
	pods := kube.CoreV1().Pods(ns)
	original, err := pods.Get(ctx, pod.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, original.UID)
	// Lose a successful HTTP response after the API has committed the Pod.
	lost := pod.DeepCopy()
	lost.Name = "response-lost"
	lostRaw, err := json.Marshal(lost)
	require.NoError(t, err)
	lostReq := &agent.ApplyRequest{Namespace: ns, Manifests: lostRaw}
	lossy := agentclient.NewControllerClient(origin.URL, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		reply, transportErr := origin.Client().Transport.RoundTrip(r)
		if transportErr != nil {
			return nil, transportErr
		}
		_ = reply.Body.Close()
		return nil, io.ErrUnexpectedEOF
	})})
	_, err = lossy.Apply(ctx, lostReq)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	committed, err := pods.Get(ctx, lost.Name, metav1.GetOptions{})
	require.NoError(t, err)
	origin.Close()

	// Discard the original agent's memory and replay the same delivery.
	restarted, _ := start(c.cfg)
	reply, err := restarted.Apply(ctx, req)
	require.NoError(t, err)
	require.Empty(t, reply.Errors)
	replayed, err := pods.Get(ctx, pod.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, original.UID, replayed.UID)
	recovered, err := restarted.Apply(ctx, lostReq)
	require.NoError(t, err)
	require.Empty(t, recovered.Errors)
	afterLoss, err := pods.Get(ctx, lost.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, committed.UID, afterLoss.UID)

	// The apiserver may commit the POST before an agent stops. Its successor
	// must finish the same UID's submission before exposing it for exec.
	partial := pod.DeepCopy()
	partial.Name = "interrupted-after-create"
	partialBody, err := json.Marshal(partial)
	require.NoError(t, err)
	partialReq := &agent.ApplyRequest{Namespace: ns, Manifests: partialBody}
	unavailable := rest.CopyConfig(c.cfg)
	unavailable.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/pods/"+partial.Name) {
				return nil, io.ErrUnexpectedEOF
			}
			return next.RoundTrip(r)
		})
	})
	interrupted, _ := start(unavailable)
	incomplete, err := interrupted.Apply(ctx, partialReq)
	require.NoError(t, err)
	require.Zero(t, incomplete.Applied)
	require.NotEmpty(t, incomplete.Errors)
	provisional, err := pods.Get(ctx, partial.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.True(t, agent.PodApplyPending(provisional))
	completed, err := restarted.Apply(ctx, partialReq)
	require.NoError(t, err)
	require.Empty(t, completed.Errors)
	observed, err := pods.Get(ctx, partial.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, provisional.UID, observed.UID)
	require.False(t, agent.PodApplyPending(observed))

	// A single create followed by a changed manifest must release its gate.
	gated := pod.DeepCopy()
	gated.Name = "release-gate"
	gated.Spec.SchedulingGates = []corev1.PodSchedulingGate{{Name: "paprika.io/acceptance"}}
	submit := func(manifest *corev1.Pod) {
		t.Helper()
		body, encodeErr := json.Marshal(manifest)
		require.NoError(t, encodeErr)
		res, applyErr := restarted.Apply(ctx, &agent.ApplyRequest{Namespace: ns, Manifests: body})
		require.NoError(t, applyErr)
		require.Empty(t, res.Errors)
		require.Equal(t, 1, res.Applied)
	}
	submit(gated)
	firstApply, err := pods.Get(ctx, gated.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(firstApply.ManagedFields, func(entry metav1.ManagedFieldsEntry) bool {
		return entry.Manager == "paprika" && entry.Operation == metav1.ManagedFieldsOperationApply
	}))
	_, err = pods.Patch(ctx, gated.Name, types.MergePatchType, []byte(`{"metadata":{"annotations":{"observer.paprika.io/id":"external"}}}`),
		metav1.PatchOptions{FieldManager: "independent-observer"})
	require.NoError(t, err)
	gated.Spec.SchedulingGates = nil
	submit(gated)
	ungated, err := pods.Get(ctx, gated.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Empty(t, ungated.Spec.SchedulingGates)
	require.Equal(t, "external", ungated.Annotations["observer.paprika.io/id"])

	for _, replace := range []bool{false, true} {
		name := "delete-between-get-and-patch"
		if replace {
			name = "replace-between-get-and-patch"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			controlled := pod.DeepCopy()
			controlled.Name = name
			manifest, encodeErr := json.Marshal(controlled)
			require.NoError(t, encodeErr)
			deliver := &agent.ApplyRequest{Namespace: ns, Manifests: manifest}
			created, applyErr := restarted.Apply(ctx, deliver)
			require.NoError(t, applyErr)
			require.Empty(t, created.Errors)
			prior, getErr := pods.Get(ctx, name, metav1.GetOptions{})
			require.NoError(t, getErr)

			cfg := rest.CopyConfig(c.cfg)
			var once sync.Once
			var changeErr error
			cfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
				return roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/pods/"+name) {
						once.Do(func() {
							changeErr = pods.Delete(ctx, name, metav1.DeleteOptions{GracePeriodSeconds: ptr.To(int64(0)), Preconditions: &metav1.Preconditions{UID: &prior.UID}})
							if changeErr == nil && replace {
								foreign := controlled.DeepCopy()
								foreign.OwnerReferences = nil
								_, changeErr = pods.Create(ctx, foreign, metav1.CreateOptions{})
							}
						})
						if changeErr != nil {
							return nil, changeErr
						}
					}
					return next.RoundTrip(r)
				})
			})
			racing, _ := start(cfg)
			out, applyErr := racing.Apply(ctx, deliver)
			require.NoError(t, applyErr)
			require.NoError(t, changeErr)
			require.Zero(t, out.Applied)
			require.NotEmpty(t, out.Errors)
			current, getErr := pods.Get(ctx, name, metav1.GetOptions{})
			if !replace {
				require.True(t, apierrors.IsNotFound(getErr), "deleted Pod was recreated: %v", getErr)
				return
			}
			require.NoError(t, getErr)
			require.NotEqual(t, prior.UID, current.UID)
			require.Empty(t, current.OwnerReferences)
			require.Empty(t, current.Labels["app.paprika.io/managed-by"])
		})
	}
}
