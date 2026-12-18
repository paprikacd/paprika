package pipelines

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func newPreflightReconciler(t *testing.T, objs ...client.Object) *ApplicationReconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	require.NoError(t, paprikav1.AddToScheme(scheme))

	return &ApplicationReconciler{
		client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build(),
	}
}

func TestApplicationReconciler_runReleasePreflight_passesWithExistingReferences(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repo := &corev1alpha1.Repository{
		ObjectMeta: metav1.ObjectMeta{Name: "app-repo", Namespace: "default"},
		Spec: corev1alpha1.RepositorySpec{
			Type: corev1alpha1.RepositoryTypeGit,
			URL:  "https://github.com/example/app",
			SecretRef: &corev1alpha1.SecretRef{
				Name: "repo-creds",
			},
		},
	}
	r := newPreflightReconciler(t,
		repo,
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "repo-creds", Namespace: "default"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "runtime-env", Namespace: "default"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "pull-secret", Namespace: "default"}},
	)
	stage := &paprikav1.ApplicationPromotionStage{
		Name: "prod",
		Parameters: map[string]string{
			"imagePullSecrets[0].name": "pull-secret",
		},
	}
	app := &paprikav1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"},
		Spec: paprikav1.ApplicationSpec{
			Source: paprikav1.ApplicationSource{
				Type:    paprikav1.SourceTypeGit,
				RepoRef: "app-repo",
			},
			Parameters: map[string]string{
				"secretEnv.existingSecret": "runtime-env",
			},
			HealthChecks: []paprikav1.HealthCheck{{
				Name:       "api",
				Expression: "true",
				HTTPProbe:  &paprikav1.HTTPProbe{URL: "https://api.example.com/health"},
			}},
		},
	}

	got, err := r.runReleasePreflight(ctx, app, stage)
	require.NoError(t, err)
	require.True(t, got.passed)

	cond := meta.FindStatusCondition(app.Status.Conditions, releasePreflightCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Equal(t, preflightPassedReason, cond.Reason)
}

func TestApplicationReconciler_runReleasePreflight_reportsDeterministicFailures(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	r := newPreflightReconciler(t)
	stage := &paprikav1.ApplicationPromotionStage{
		Name: "prod",
		Parameters: map[string]string{
			"imagePullSecrets[0].name": "missing-pull-secret",
		},
	}
	app := &paprikav1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"},
		Spec: paprikav1.ApplicationSpec{
			Source: paprikav1.ApplicationSource{
				Type: paprikav1.SourceTypeHelm,
				Chart: paprikav1.ChartRef{
					Repo: "https://charts.example.com",
					Name: "app",
				},
			},
			Parameters: map[string]string{
				"secretEnv.existingSecret": "missing-runtime-env",
			},
			HealthChecks: []paprikav1.HealthCheck{{
				Name:       "api",
				Expression: "true",
				HTTPProbe:  &paprikav1.HTTPProbe{URL: "ftp://api.example.com/health"},
			}},
		},
	}

	got, err := r.runReleasePreflight(ctx, app, stage)
	require.NoError(t, err)
	require.False(t, got.passed)
	require.True(t, strings.Contains(got.message, `secret "missing-runtime-env" referenced by secretEnv.existingSecret does not exist`), got.message)
	require.True(t, strings.Contains(got.message, `secret "missing-pull-secret" referenced by imagePullSecrets[0].name does not exist`), got.message)
	require.True(t, strings.Contains(got.message, `health check "api" httpProbe.url must use http or https`), got.message)

	cond := meta.FindStatusCondition(app.Status.Conditions, releasePreflightCondition)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, preflightFailedReason, cond.Reason)
}

func TestValidateReleasePreflightSource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source paprikav1.ApplicationSource
		want   string
	}{
		{
			name:   "git requires location",
			source: paprikav1.ApplicationSource{Type: paprikav1.SourceTypeGit},
			want:   "git source requires repoRef or repoUrl",
		},
		{
			name:   "oci requires url",
			source: paprikav1.ApplicationSource{Type: paprikav1.SourceTypeOCI},
			want:   "oci source requires oci.url or image",
		},
		{
			name:   "valid helm chart",
			source: paprikav1.ApplicationSource{Type: paprikav1.SourceTypeHelm, Chart: paprikav1.ChartRef{Repo: "https://charts.example.com", Name: "app"}},
			want:   "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := validateReleasePreflightSource(&tc.source)
			if tc.want == "" {
				require.Empty(t, got)
				return
			}
			require.Contains(t, got, tc.want)
		})
	}
}
