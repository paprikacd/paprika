package v1alpha1

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	extensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Exercise the shipped role and sample manifests against Kubernetes' normal
// discovery, server-side apply, admission and status-subresource paths.
func TestSandboxKubernetesAPI(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("make test and make test-race supply the envtest binaries")
	}
	env := &envtest.Environment{
		UseExistingCluster: ptr.To(false),
		CRDs: []*extensionsv1.CustomResourceDefinition{
			readCRD(t, "sandboxes"), readCRD(t, "sandboxruns"),
		},
	}
	// This node-free API listens on loopback and has no in-cluster Service endpoint.
	args := env.ControlPlane.GetAPIServer().Configure()
	args.Set("advertise-address", "127.0.0.1")
	args.Set("endpoint-reconciler-type", "none")
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, rbacv1.AddToScheme(scheme))
	admin, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	const namespace = "sandbox-contract"
	const username = "sandbox-sample-editor"
	require.NoError(t, admin.Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}))
	var role rbacv1.ClusterRole
	readYAML(t, "rbac/sandbox_editor_role.yaml", &role)
	require.NoError(t, admin.Create(t.Context(), &role))
	require.NoError(t, admin.Create(t.Context(), &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "sample-editor", Namespace: namespace},
		Subjects:   []rbacv1.Subject{{Kind: "User", APIGroup: rbacv1.GroupName, Name: username}},
		RoleRef:    rbacv1.RoleRef{Kind: "ClusterRole", APIGroup: rbacv1.GroupName, Name: role.Name},
	}))
	user, err := env.AddUser(envtest.User{Name: username}, nil)
	require.NoError(t, err)
	editor, err := client.New(user.Config(), client.Options{Scheme: scheme})
	require.NoError(t, err)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.NoError(c, editor.List(t.Context(), &SandboxList{}, client.InNamespace(namespace)))
	}, 10*time.Second, 50*time.Millisecond)
	kubectl, err := user.Kubectl()
	require.NoError(t, err)
	for range 2 {
		_, stderr, applyErr := kubectl.Run("apply", "--server-side", "--validate=strict", "-n", namespace, "-k", filepath.Join(configDir, "samples/sandboxes"))
		msg, err := io.ReadAll(stderr)
		require.NoError(t, err)
		require.NoError(t, applyErr, "%s", msg)
	}
	testPersistedSandbox(t, admin, editor, client.ObjectKey{Namespace: namespace, Name: "build-session"})
	testPersistedRun(t, admin, editor, client.ObjectKey{Namespace: namespace, Name: "build-session-hello"})
	require.True(t, apierrors.IsForbidden(editor.List(t.Context(), &SandboxRunList{}, client.InNamespace("default"))))
}

func testPersistedSandbox(t *testing.T, admin, editor client.Client, key client.ObjectKey) {
	t.Helper()
	ctx := t.Context()
	var box Sandbox
	require.NoError(t, editor.Get(ctx, key, &box))
	require.NotNil(t, box.Spec.Lifecycle)
	require.EqualValues(t, 7200, box.Spec.Lifecycle.MaxLifetimeSeconds)
	require.NotNil(t, box.Spec.Execution)
	require.Equal(t, "preferred", box.Spec.Execution.AgentMode)
	require.NotNil(t, box.Spec.ProviderSelector)
	require.Empty(t, box.Status.Phase)

	box.Spec.Lifecycle.MaxLifetimeSeconds = 1800
	box.Status.Phase = SandboxReady
	require.NoError(t, editor.Update(ctx, &box))
	// Decode into a fresh object so an absent status cannot retain submitted fields.
	box = Sandbox{}
	require.NoError(t, editor.Get(ctx, key, &box))
	require.EqualValues(t, 1800, box.Spec.Lifecycle.MaxLifetimeSeconds)
	require.Empty(t, box.Status.Phase, "ordinary updates cannot publish controller observations")
	box.Status.ProviderRef = &ProviderReference{Adapter: "test", ID: "instance-a"}
	require.True(t, apierrors.IsForbidden(editor.Status().Update(ctx, &box)))
	gen := box.Generation
	require.NoError(t, admin.Status().Update(ctx, &box))
	box = Sandbox{}
	require.NoError(t, editor.Get(ctx, key, &box))
	require.NotNil(t, box.Status.ProviderRef)
	require.Equal(t, "instance-a", box.Status.ProviderRef.ID)
	require.Equal(t, gen, box.Generation)
	box.Status.ProviderRef.ID = "instance-b"
	require.True(t, apierrors.IsInvalid(admin.Status().Update(ctx, &box)), "a bound instance cannot be replaced")
	require.True(t, apierrors.IsInvalid(admin.Status().Patch(ctx, &box, client.RawPatch(types.MergePatchType, []byte(`{"status":null}`)))), "clearing status cannot unbind an instance")
	require.NoError(t, editor.Delete(ctx, &box))
	require.True(t, apierrors.IsNotFound(admin.Get(ctx, key, &Sandbox{})))
}

func testPersistedRun(t *testing.T, admin, editor client.Client, key client.ObjectKey) {
	t.Helper()
	ctx := t.Context()
	var run SandboxRun
	require.NoError(t, editor.Get(ctx, key, &run))
	require.EqualValues(t, 600, run.Spec.TimeoutSeconds)
	require.NotNil(t, run.Spec.RetryPolicy)
	require.EqualValues(t, 1, run.Spec.RetryPolicy.MaxAttempts)
	require.Nil(t, run.Status.ExitCode)
	run.Spec.SandboxRef.Name = "elsewhere"
	require.True(t, apierrors.IsInvalid(editor.Update(ctx, &run)))
	invalid := &SandboxRun{ObjectMeta: metav1.ObjectMeta{Name: key.Name + "-invalid", Namespace: key.Namespace}, Spec: run.Spec}
	invalid.Spec.SandboxRef.Name = "other/session"
	err := editor.Create(ctx, invalid)
	require.True(t, apierrors.IsInvalid(err))
	require.ErrorContains(t, err, "spec.sandboxRef.name")

	run = SandboxRun{}
	require.NoError(t, admin.Get(ctx, key, &run))
	extraNamespace := client.RawPatch(types.MergePatchType, []byte(`{"spec":{"sandboxRef":{"namespace":"other"}}}`))
	err = editor.Patch(ctx, &run, extraNamespace, &client.PatchOptions{FieldValidation: metav1.FieldValidationStrict})
	require.Error(t, err, "strict field validation must reject an explicit namespace")
	require.True(t, apierrors.IsBadRequest(err) || apierrors.IsInvalid(err), "%v", err)
	require.ErrorContains(t, err, "spec.sandboxRef.namespace")
	run.Status.Phase = RunSucceeded
	run.Status.ExitCode = ptr.To(int32(0))
	require.NoError(t, admin.Status().Update(ctx, &run))
	run = SandboxRun{}
	require.NoError(t, editor.Get(ctx, key, &run))
	require.Equal(t, ptr.To(int32(0)), run.Status.ExitCode)
	require.NoError(t, editor.Delete(ctx, &run))
	require.True(t, apierrors.IsNotFound(admin.Get(ctx, key, &SandboxRun{})))
}
