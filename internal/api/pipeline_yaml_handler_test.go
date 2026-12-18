package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
)

func newPipelineYAMLTestServer(t *testing.T, authz auth.Authorizer, objs ...client.Object) (*PaprikaServer, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, pipelinesv1alpha1.AddToScheme(scheme))
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	var opts []ServerOption
	if authz != nil {
		opts = append(opts, WithAuthorizer(authz))
	}
	return NewPaprikaServer(fakeClient, nil, opts...), fakeClient
}

func TestValidatePipelineYAML_ValidAndExecutionWaves(t *testing.T) {
	srv, _ := newPipelineYAMLTestServer(t, nil)

	raw := `
apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: build-and-ship
  namespace: prod
spec:
  maxParallel: 2
  steps:
    - name: checkout
      image: alpine/git:2.47
      script: git clone https://example.invalid/repo.git
    - name: lint
      image: golang:1.25
      depends: [checkout]
      script: golangci-lint run
    - name: test
      image: golang:1.25
      depends: [checkout]
      script: go test ./...
    - name: package
      image: gcr.io/kaniko-project/executor:v1.23.0
      depends: [lint, test]
      script: /kaniko/executor
      outputs:
        - name: app-image
          path: oci://registry.example.invalid/app:v1
`
	resp, err := srv.ValidatePipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ValidatePipelineYAMLRequest{
		Namespace: "prod",
		Yaml:      raw,
	}))
	require.NoError(t, err)
	assert.True(t, resp.Msg.Valid)
	assert.Equal(t, "build-and-ship", resp.Msg.PipelineName)
	assert.Equal(t, "prod", resp.Msg.PipelineNamespace)
	assert.Equal(t, int32(2), resp.Msg.MaxParallel)
	assert.Empty(t, resp.Msg.Issues)
	require.Len(t, resp.Msg.Waves, 3)
	assert.Equal(t, []string{"checkout"}, resp.Msg.Waves[0].StepNames)
	assert.Equal(t, []string{"lint", "test"}, resp.Msg.Waves[1].StepNames)
	assert.Equal(t, []string{"package"}, resp.Msg.Waves[2].StepNames)
	assert.Contains(t, resp.Msg.NormalizedYaml, "name: build-and-ship")
}

func TestValidatePipelineYAML_ReportsCycleAndFieldErrors(t *testing.T) {
	srv, _ := newPipelineYAMLTestServer(t, nil)

	cycleYAML := `
metadata:
  name: cyclic-pipe
  namespace: prod
spec:
  steps:
    - name: a
      image: alpine:3.20
      depends: [b]
      script: echo a
    - name: b
      image: alpine:3.20
      depends: [a]
      script: echo b
      outputs:
        - name: bad
          path: s3://unsupported/path
`
	resp, err := srv.ValidatePipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ValidatePipelineYAMLRequest{
		Namespace: "prod",
		Yaml:      cycleYAML,
	}))
	require.NoError(t, err)
	assert.False(t, resp.Msg.Valid)
	assert.Empty(t, resp.Msg.Waves)

	fields := make([]string, 0, len(resp.Msg.Issues))
	for _, issue := range resp.Msg.Issues {
		fields = append(fields, issue.Field)
	}
	assert.Contains(t, fields, "spec.steps")
	assert.Contains(t, fields, "spec.steps[1].outputs[0].path")
}

func TestValidatePipelineYAML_LoadExistingPipeline(t *testing.T) {
	existing := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "release-pipe",
			Namespace: "staging",
			Labels:    map[string]string{"app.paprika.io/project": "payments"},
		},
		Spec: pipelinesv1alpha1.PipelineSpec{
			MaxParallel: 3,
			Steps: []pipelinesv1alpha1.PipelineStep{
				{
					Name:    "build",
					Image:   "golang:1.25",
					Script:  "go build ./...",
					Timeout: 300,
					Retry:   1,
				},
			},
		},
	}
	srv, _ := newPipelineYAMLTestServer(t, nil, existing)

	resp, err := srv.ValidatePipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ValidatePipelineYAMLRequest{
		Namespace:        "staging",
		LoadPipelineName: "release-pipe",
	}))
	require.NoError(t, err)
	assert.True(t, resp.Msg.Valid)
	assert.Equal(t, "release-pipe", resp.Msg.PipelineName)
	assert.Equal(t, "staging", resp.Msg.PipelineNamespace)
	assert.Contains(t, resp.Msg.NormalizedYaml, "timeout: 300")
	assert.Contains(t, resp.Msg.NormalizedYaml, "retry: 1")
	require.Len(t, resp.Msg.Waves, 1)
	assert.Equal(t, []string{"build"}, resp.Msg.Waves[0].StepNames)
}

func TestApplyPipelineYAML_DryRunCreateAndConfirmUpdate(t *testing.T) {
	srv, fakeClient := newPipelineYAMLTestServer(t, nil)

	manifest := `
apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: nightly-ci
  namespace: ci
spec:
  steps:
    - name: test
      image: golang:1.25
      script: go test ./...
`
	// Dry-run create returns unified diff without persisting.
	dryResp, err := srv.ApplyPipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{
		Namespace: "ci",
		Project:   "platform",
		Yaml:      manifest,
		Confirm:   false,
	}))
	require.NoError(t, err)
	assert.False(t, dryResp.Msg.Applied)
	assert.True(t, dryResp.Msg.DryRun)
	assert.Equal(t, "create", dryResp.Msg.Action)
	assert.Contains(t, dryResp.Msg.Diff, "+  name: nightly-ci")

	var check pipelinesv1alpha1.Pipeline
	err = fakeClient.Get(t.Context(), client.ObjectKey{Namespace: "ci", Name: "nightly-ci"}, &check)
	assert.Error(t, err, "dry-run must not create Pipeline CR")

	// Confirmed create persists the CR with project label.
	createResp, err := srv.ApplyPipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{
		Namespace: "ci",
		Project:   "platform",
		Yaml:      manifest,
		Confirm:   true,
	}))
	require.NoError(t, err)
	assert.True(t, createResp.Msg.Applied)
	assert.False(t, createResp.Msg.DryRun)
	assert.Equal(t, "create", createResp.Msg.Action)

	require.NoError(t, fakeClient.Get(t.Context(), client.ObjectKey{Namespace: "ci", Name: "nightly-ci"}, &check))
	assert.Equal(t, "platform", check.Labels["app.paprika.io/project"])

	// Update after execution warns operator and emits diff.
	check.Status.Phase = pipelinesv1alpha1.PipelineSucceeded
	require.NoError(t, fakeClient.Update(t.Context(), &check))

	updatedManifest := `
apiVersion: pipelines.paprika.io/v1alpha1
kind: Pipeline
metadata:
  name: nightly-ci
  namespace: ci
spec:
  maxParallel: 4
  steps:
    - name: test
      image: golang:1.25
      script: go test -race ./...
`
	updatePreview, err := srv.ApplyPipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{
		Namespace: "ci",
		Project:   "platform",
		Yaml:      updatedManifest,
		Confirm:   false,
	}))
	require.NoError(t, err)
	assert.Equal(t, "update", updatePreview.Msg.Action)
	assert.Contains(t, updatePreview.Msg.Diff, "+  maxParallel: 4")
	require.NotEmpty(t, updatePreview.Msg.Validation.Issues)
	assert.Equal(t, "warning", updatePreview.Msg.Validation.Issues[0].Severity)
}

func TestApplyPipelineYAML_RejectsUnauthorizedAndNamespaceMismatch(t *testing.T) {
	deny := &auth.DenyAllAuthorizer{}
	srv, _ := newPipelineYAMLTestServer(t, deny)

	manifest := `
metadata:
  name: secure-pipe
  namespace: prod
spec:
  steps:
    - name: run
      image: alpine:3.20
      script: echo ok
`
	// Namespace mismatch fails validation before mutating.
	mismatch, err := srv.ApplyPipelineYAML(context.Background(), connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{
		Namespace: "staging",
		Yaml:      manifest,
		Confirm:   true,
	}))
	require.NoError(t, err)
	assert.False(t, mismatch.Msg.Applied)
	assert.False(t, mismatch.Msg.Validation.Valid)

	// Matching namespace hits authorizer and is denied.
	_, err = srv.ApplyPipelineYAML(context.Background(), connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{
		Namespace: "prod",
		Project:   "default",
		Yaml:      manifest,
		Confirm:   true,
	}))
	require.Error(t, err)
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestValidatePipelineYAML_AcceptsServedAPIVersionsAndRejectsUnknown(t *testing.T) {
	srv, _ := newPipelineYAMLTestServer(t, nil)

	for _, version := range []string{"pipelines.paprika.io/v1alpha1", "pipelines.paprika.io/v1beta1", "pipelines.paprika.io/v1"} {
		manifest := "apiVersion: " + version + `
kind: Pipeline
metadata:
  name: multi-ver-pipe
  namespace: prod
spec:
  steps:
    - name: run
      image: alpine:3.20
      script: echo ok
`
		resp, err := srv.ValidatePipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ValidatePipelineYAMLRequest{
			Namespace: "prod",
			Yaml:      manifest,
		}))
		require.NoError(t, err)
		assert.True(t, resp.Msg.Valid, "expected %s to be accepted", version)
		assert.Empty(t, resp.Msg.Issues, "expected no validation issues for %s", version)
	}

	unknownManifest := `
apiVersion: pipelines.paprika.io/v2
kind: Pipeline
metadata:
  name: multi-ver-pipe
  namespace: prod
spec:
  steps:
    - name: run
      image: alpine:3.20
      script: echo ok
`
	resp, err := srv.ValidatePipelineYAML(t.Context(), connect.NewRequest(&paprikav1.ValidatePipelineYAMLRequest{
		Namespace: "prod",
		Yaml:      unknownManifest,
	}))
	require.NoError(t, err)
	assert.False(t, resp.Msg.Valid)
	require.NotEmpty(t, resp.Msg.Issues)
	assert.Equal(t, "apiVersion", resp.Msg.Issues[0].Field)
}

func TestHasPipelineOwnerRef_ServedVersions(t *testing.T) {
	for _, version := range []string{"pipelines.paprika.io/v1alpha1", "pipelines.paprika.io/v1beta1", "pipelines.paprika.io/v1"} {
		refs := []metav1.OwnerReference{{APIVersion: version, Kind: "Pipeline", Name: "build"}}
		assert.True(t, hasPipelineOwnerRef(refs, "build"), "expected %s owner ref to match", version)
	}
	assert.False(t, hasPipelineOwnerRef([]metav1.OwnerReference{{APIVersion: "pipelines.paprika.io/v2", Kind: "Pipeline", Name: "build"}}, "build"))
}
