package pipelines

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/oci"
)

type recordingOptionsVerifier struct {
	lastRef  string
	lastOpts oci.VerifyOptions
	digest   string
}

func (v *recordingOptionsVerifier) Verify(_ context.Context, ref string) (string, error) {
	v.lastRef = ref
	return v.digest, nil
}

func (v *recordingOptionsVerifier) VerifyWithOptions(_ context.Context, ref string, opts oci.VerifyOptions) (string, error) {
	v.lastRef = ref
	v.lastOpts = opts
	return v.digest, nil
}

func newArtifactRepoScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	return scheme
}

func TestArtifactReconciler_ResolvesRepositoryRefAndCredentials(t *testing.T) {
	scheme := newArtifactRepoScheme(t)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "oci-creds", Namespace: "prod"},
		Data: map[string][]byte{
			"username": []byte("robot-ci"),
			"token":    []byte("secret-token"),
		},
	}
	repo := &corev1alpha1.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "corp-oci", Namespace: "prod"},
		Spec: corev1alpha1.RepositorySpec{
			Type:      corev1alpha1.RepositoryTypeOCI,
			URL:       "oci://registry.example.invalid/paprika",
			Insecure:  true,
			SecretRef: &corev1alpha1.SecretRef{Name: "oci-creds"},
		},
	}
	artifact := &pipelinesv1alpha1.Artifact{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-img", Namespace: "prod"},
		Spec: pipelinesv1alpha1.ArtifactSpec{
			Type:          "oci",
			Reference:     "checkout:v1.2.3",
			RepositoryRef: "corp-oci",
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(artifact).WithObjects(secret, repo, artifact).Build()
	verifier := &recordingOptionsVerifier{digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	rec := &ArtifactReconciler{client: c, Scheme: scheme, Verifier: verifier}

	_, err := rec.Reconcile(t.Context(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "prod", Name: "checkout-img"}})
	require.NoError(t, err)

	assert.Equal(t, "registry.example.invalid/paprika/checkout:v1.2.3", verifier.lastRef)
	assert.Equal(t, "robot-ci", verifier.lastOpts.Username)
	assert.Equal(t, "secret-token", verifier.lastOpts.Password)
	assert.True(t, verifier.lastOpts.PlainHTTP)

	var updated pipelinesv1alpha1.Artifact
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(artifact), &updated))
	assert.True(t, updated.Status.Verified)
	assert.Equal(t, verifier.digest, updated.Status.ResolvedDigest)
}

func TestArtifactReconciler_MissingOrWrongTypeRepositoryFailsCleanly(t *testing.T) {
	scheme := newArtifactRepoScheme(t)
	gitRepo := &corev1alpha1.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "source-git", Namespace: "prod"},
		Spec: corev1alpha1.RepositorySpec{
			Type: corev1alpha1.RepositoryTypeGit,
			URL:  "https://github.com/paprikacd/paprika.git",
		},
	}
	missingArt := &pipelinesv1alpha1.Artifact{
		ObjectMeta: metav1.ObjectMeta{Name: "art-missing", Namespace: "prod"},
		Spec: pipelinesv1alpha1.ArtifactSpec{
			Type:          "oci",
			Reference:     "app:v1",
			RepositoryRef: "does-not-exist",
		},
	}
	wrongTypeArt := &pipelinesv1alpha1.Artifact{
		ObjectMeta: metav1.ObjectMeta{Name: "art-wrong", Namespace: "prod"},
		Spec: pipelinesv1alpha1.ArtifactSpec{
			Type:          "oci",
			Reference:     "app:v1",
			RepositoryRef: "source-git",
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(missingArt, wrongTypeArt).WithObjects(gitRepo, missingArt, wrongTypeArt).Build()
	rec := &ArtifactReconciler{client: c, Scheme: scheme, Verifier: oci.NopVerifier{}}

	_, err := rec.Reconcile(t.Context(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "prod", Name: "art-missing"}})
	require.NoError(t, err)
	var gotMissing pipelinesv1alpha1.Artifact
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(missingArt), &gotMissing))
	assert.False(t, gotMissing.Status.Verified)
	cond := meta.FindStatusCondition(gotMissing.Status.Conditions, "Ready")
	require.NotNil(t, cond)
	assert.Equal(t, "RepositoryNotFound", cond.Reason)

	_, err = rec.Reconcile(t.Context(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "prod", Name: "art-wrong"}})
	require.NoError(t, err)
	var gotWrong pipelinesv1alpha1.Artifact
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(wrongTypeArt), &gotWrong))
	assert.False(t, gotWrong.Status.Verified)
	cond = meta.FindStatusCondition(gotWrong.Status.Conditions, "Ready")
	require.NotNil(t, cond)
	assert.Equal(t, "InvalidRepositoryType", cond.Reason)
}

func TestPipelineReconciler_CreateArtifactResolvesRepositoryRef(t *testing.T) {
	scheme := newArtifactRepoScheme(t)
	repo := &corev1alpha1.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "release-registry", Namespace: "prod"},
		Spec: corev1alpha1.RepositorySpec{
			Type: corev1alpha1.RepositoryTypeOCI,
			URL:  "oci://ghcr.io/paprikacd",
		},
	}
	pipeline := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{Name: "ship-api", Namespace: "prod", UID: "uid-1"},
		Spec: pipelinesv1alpha1.PipelineSpec{
			Steps: []pipelinesv1alpha1.PipelineStep{
				{
					Name:   "build",
					Image:  "golang:1.25",
					Script: "echo ok",
					Outputs: []pipelinesv1alpha1.PipelineOutput{
						{
							Name:          "api-image",
							Path:          "api:v2.0.0",
							RepositoryRef: "release-registry",
						},
					},
				},
			},
		},
		Status: pipelinesv1alpha1.PipelineStatus{LastExecutionID: "run-ship-api"},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(repo, pipeline).Build()
	rec := &PipelineReconciler{client: c, Scheme: scheme}
	require.NoError(t, rec.reconcileArtifacts(t.Context(), pipeline))

	var list pipelinesv1alpha1.ArtifactList
	require.NoError(t, c.List(t.Context(), &list, client.InNamespace("prod")))
	require.Len(t, list.Items, 1)
	assert.Equal(t, "oci", list.Items[0].Spec.Type)
	assert.Equal(t, "ghcr.io/paprikacd/api:v2.0.0", list.Items[0].Spec.Reference)
	assert.Equal(t, "release-registry", list.Items[0].Spec.RepositoryRef)
}
