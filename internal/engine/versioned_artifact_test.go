package engine

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	testArtifactRevision   = "f7b4d6a0123456789abcdef0123456789abcdef0"
	testAPIImage           = "ghcr.io/example/checkout-api@sha256:8ac40000000000000000000000000000000000000000000000000000000091bf"
	testWorkerImage        = "ghcr.io/example/checkout-worker@sha256:0ed200000000000000000000000000000000000000000000000000000000b462"
	testMismatchedAPIImage = "ghcr.io/example/checkout-api@sha256:1111000000000000000000000000000000000000000000000000000000009999"
)

func sampleValidArtifact() *pipelinesv1alpha1.InlineArtifact {
	return &pipelinesv1alpha1.InlineArtifact{
		Repository: "https://github.com/example/checkout.git",
		Revision:   testArtifactRevision,
		Images: map[string]pipelinesv1alpha1.ArtifactImageReference{
			"checkout-api":    testAPIImage,
			"checkout-worker": testWorkerImage,
		},
	}
}

func sampleValidTargetYAML(ns string) []byte {
	return []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: ` + ns + `
  labels:
    app.kubernetes.io/component: checkout-api
spec:
  template:
    spec:
      containers:
        - name: checkout-api
          image: ` + testAPIImage + `
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-worker
  namespace: ` + ns + `
  labels:
    app.kubernetes.io/component: checkout-worker
spec:
  template:
    spec:
      containers:
        - name: checkout-worker
          image: ` + testWorkerImage + `
`)
}

func TestValidateTargetArtifactManifests_ValidAndMismatches(t *testing.T) {
	t.Parallel()

	art := sampleValidArtifact()
	okRes := ValidateTargetArtifactManifests(sampleValidTargetYAML("production"), art, "production", "production")
	require.True(t, okRes.Valid)
	require.Empty(t, okRes.Issues)
	require.Equal(t, "https://github.com/example/checkout", okRes.CanonicalRepository)
	require.Equal(t, ArtifactBindingMatch, okRes.OverallBinding)
	require.Len(t, okRes.Components, 2)
	require.Equal(t, ArtifactBindingMatch, okRes.Components[0].State)
	require.Equal(t, ArtifactBindingMatch, okRes.Components[1].State)

	// Mismatched component digest must mark the precise component and block.
	mismatchYAML := []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: checkout-api
  namespace: production
  labels:
    app.kubernetes.io/component: checkout-api
spec:
  template:
    spec:
      containers:
        - name: checkout-api
          image: ` + testMismatchedAPIImage + `
`)
	badRes := ValidateTargetArtifactManifests(mismatchYAML, art, "production", "production")
	require.False(t, badRes.Valid)
	require.Equal(t, ArtifactBindingMismatch, badRes.OverallBinding)
	require.Equal(t, ArtifactBindingMismatch, badRes.Components[0].State)
	require.Equal(t, ArtifactBindingMissing, badRes.Components[1].State)

	// Cross-namespace workload must be rejected.
	wrongNS := ValidateTargetArtifactManifests(sampleValidTargetYAML("staging"), art, "production", "production")
	require.False(t, wrongNS.Valid)
	require.Equal(t, "NAMESPACE_MISMATCH", wrongNS.Issues[0].Code)

	// Credential-bearing repo URL must be rejected.
	credArt := sampleValidArtifact()
	credArt.Repository = "https://user:secret@github.com/example/checkout"
	credRes := ValidateTargetArtifactManifests(sampleValidTargetYAML("production"), credArt, "production", "production")
	require.False(t, credRes.Valid)
	require.Equal(t, "INVALID_REPOSITORY", credRes.Issues[0].Code)
}

func TestComputeArtifactPublicationToken_DeterministicAndSensitive(t *testing.T) {
	t.Parallel()

	base := &ArtifactPublicationTokenInput{
		ApplicationUID:              "uid-prod-1",
		ApplicationNamespace:        "pipeline-prod",
		ApplicationName:             "checkout",
		ExpectedResourceVersion:     "42",
		ExpectedCurrentManifestHash: "aaa",
		ExpectedCurrentConfigMap:    "checkout-artifact-old",
		ConfigMapName:               DeterministicArtifactConfigMapName("checkout", "1234567890abcdef1234567890abcdef"),
		ManifestHash:                "1234567890abcdef1234567890abcdef",
		Artifact:                    sampleValidArtifact(),
	}
	tok1 := ComputeArtifactPublicationToken(base)
	tok2 := ComputeArtifactPublicationToken(base)
	require.Equal(t, tok1, tok2)
	require.True(t, len(tok1) > 10)

	drifted := *base
	drifted.ExpectedResourceVersion = "43"
	require.NotEqual(t, tok1, ComputeArtifactPublicationToken(&drifted))

	appStg := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "pipeline-stg"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Parameters: map[string]string{"env": "staging"}},
	}
	appProd := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "pipeline-prod"},
		Spec:       pipelinesv1alpha1.ApplicationSpec{Parameters: map[string]string{"env": "production"}},
	}
	idStg, hashStg := ComputeTargetArtifactConfigHash(appStg)
	idProd, hashProd := ComputeTargetArtifactConfigHash(appProd)
	require.NotEqual(t, idStg, idProd)
	require.NotEqual(t, hashStg, hashProd)
}
