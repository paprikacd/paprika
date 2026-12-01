package apiserver

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandbox "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	pb "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func TestWorkloadProjectBoundaries(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	require.NoError(t, sandbox.AddToScheme(scheme))
	box := &sandbox.Sandbox{ObjectMeta: metav1.ObjectMeta{Namespace: "research", Name: "analysis", UID: "current"},
		Spec: sandbox.SandboxSpec{ProjectRef: "red"}, Status: sandbox.SandboxStatus{Phase: sandbox.SandboxReady}}
	hidden := box.DeepCopy()
	hidden.Name, hidden.UID, hidden.Spec.ProjectRef = "other", "hidden", "blue"
	hidden.Labels = map[string]string{projectLabelKey: "red"}
	otherNamespace := box.DeepCopy()
	otherNamespace.Namespace, otherNamespace.UID = "another", "separate"
	run := func(name string, pin, observed types.UID) client.Object {
		return &sandbox.SandboxRun{ObjectMeta: metav1.ObjectMeta{Namespace: box.Namespace, Name: name},
			Spec:   sandbox.SandboxRunSpec{SandboxRef: sandbox.SandboxReference{Name: "analysis", UID: pin}},
			Status: sandbox.SandboxRunStatus{SandboxUID: observed}}
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(box, hidden, otherNamespace, run("claimed", "", "current"),
		run("pinned", "current", ""), run("replaced", "", "old"), run("unclaimed", "", ""), run("mismatch", "old", "current")).Build()
	az := auth.NewRBACAuthorizer([]auth.RBACRule{{Subjects: []string{"reader"}, Resources: []string{"workloads"}, Actions: []string{"read"}, Projects: []string{"red"}, Namespaces: []string{"research"}}})
	s := NewPaprikaServer(cl, nil, WithAuthorizer(az))
	ctx := auth.WithPrincipal(t.Context(), &auth.Principal{Subject: "reader"})
	list, err := s.ListWorkloads(ctx, connect.NewRequest(&pb.ListWorkloadsRequest{}))
	require.NoError(t, err)
	require.Len(t, list.Msg.Workloads, 1)
	assert.Equal(t, "current", list.Msg.Workloads[0].Uid)
	detail, err := s.GetWorkload(ctx, connect.NewRequest(&pb.GetWorkloadRequest{Namespace: box.Namespace, Name: box.Name, Uid: "current"}))
	require.NoError(t, err)
	assert.False(t, detail.Msg.CanManage)
	require.Len(t, detail.Msg.Runs, 2)
	assert.Equal(t, "claimed", detail.Msg.Runs[0].Name)
	assert.Equal(t, "pinned", detail.Msg.Runs[1].Name)
	_, err = s.GetWorkload(ctx, connect.NewRequest(&pb.GetWorkloadRequest{Namespace: hidden.Namespace, Name: hidden.Name, Uid: "hidden"}))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	_, err = s.TerminateWorkload(ctx, connect.NewRequest(&pb.TerminateWorkloadRequest{Namespace: box.Namespace, Name: box.Name, Uid: "current"}))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = s.CreateWorkloadRun(ctx, connect.NewRequest(&pb.CreateWorkloadRunRequest{Namespace: box.Namespace, Name: box.Name, Uid: "current"}))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = s.CreateWorkload(ctx, connect.NewRequest(&pb.CreateWorkloadRequest{Namespace: "research", Name: "denied", Project: "red"}))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestWorkloadObservationsAndIncarnation(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	require.NoError(t, sandbox.AddToScheme(scheme))
	box := &sandbox.Sandbox{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "box", UID: "new"},
		Spec: sandbox.SandboxSpec{ProjectRef: "research"}, Status: sandbox.SandboxStatus{Phase: sandbox.SandboxReady}}
	assert.Nil(t, projectWorkload(box).Usage)
	box.Status.Usage = &sandbox.SandboxUsage{ObservedAt: metav1.Now(), CPUMillicores: ptr(int64(0)), AccruedCharge: &sandbox.SandboxCharge{Currency: "AUD"}}
	s := NewPaprikaServer(fake.NewClientBuilder().WithScheme(scheme).WithObjects(box).Build(), nil)
	w := projectWorkload(box)
	require.NotNil(t, w.Usage.CpuMillicores)
	assert.Zero(t, *w.Usage.CpuMillicores)
	assert.Nil(t, w.Usage.MemoryBytes)
	assert.Equal(t, "AUD", w.Usage.AccruedCharge.Currency)
	assert.Zero(t, w.Usage.AccruedCharge.AmountMicros)
	ctx := t.Context()
	_, err := s.CreateWorkloadRun(ctx, connect.NewRequest(&pb.CreateWorkloadRunRequest{Namespace: "test", Name: "box", Uid: "old", RunName: "job", Command: []string{"true"}, TimeoutSeconds: 5}))
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	_, err = s.TerminateWorkload(ctx, connect.NewRequest(&pb.TerminateWorkloadRequest{Namespace: "test", Name: "box", Uid: "old"}))
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.NoError(t, s.client.Get(ctx, client.ObjectKeyFromObject(box), &sandbox.Sandbox{}))
	var runs sandbox.SandboxRunList
	require.NoError(t, s.client.List(ctx, &runs))
	assert.Empty(t, runs.Items)
}
