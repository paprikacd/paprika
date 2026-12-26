package governance

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func makeAppProject() *corev1alpha1.AppProject {
	return &corev1alpha1.AppProject{
		Spec: corev1alpha1.AppProjectSpec{
			SourceRepos:  []string{"https://github.com/acme/*"},
			Repositories: []string{"payments-repo"},
			Destinations: []corev1alpha1.AppProjectDestination{
				{Server: "https://kubernetes.default.svc", Namespace: "payments-*"},
			},
			Kinds: []string{"Deployment", "Service"},
		},
	}
}

func TestProjectValidator_Validate_AllowsCompliant(t *testing.T) {
	v := NewProjectValidator(nil, &ClusterServerResolver{}, nil)
	app := &pipelinesv1alpha1.Application{
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:    pipelinesv1alpha1.SourceTypeGit,
				RepoURL: "https://github.com/acme/payments.git",
				RepoRef: "payments-repo",
			},
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{
				{Name: "prod", Ring: 1, Cluster: pipelinesv1alpha1.ClusterRef{Server: "https://kubernetes.default.svc"}},
			},
		},
	}
	violations, err := v.Validate(context.Background(), app, nil, makeAppProject())
	require.NoError(t, err)
	assert.Empty(t, violations)
}

func TestProjectValidator_Validate_SkipsRepoAuthForInlineSource(t *testing.T) {
	v := NewProjectValidator(nil, &ClusterServerResolver{}, nil)
	app := &pipelinesv1alpha1.Application{
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:   pipelinesv1alpha1.SourceTypeInline,
				Inline: &pipelinesv1alpha1.InlineSourceSpec{ConfigMapRef: "snapshot"},
			},
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{
				{Name: "prod", Ring: 1, Cluster: pipelinesv1alpha1.ClusterRef{Server: "https://kubernetes.default.svc"}},
			},
		},
	}
	project := makeAppProject()
	// Restrict the project so that a git source would be denied.
	project.Spec.SourceRepos = []string{"https://github.com/other/*"}
	violations, err := v.Validate(context.Background(), app, nil, project)
	require.NoError(t, err)
	assert.Empty(t, violations)
}

func TestProjectValidator_Validate_RejectsBadKind(t *testing.T) {
	v := NewProjectValidator(nil, &ClusterServerResolver{}, nil)
	app := &pipelinesv1alpha1.Application{
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: "payments",
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:    pipelinesv1alpha1.SourceTypeGit,
				RepoURL: "https://github.com/acme/payments.git",
			},
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{{Name: "prod", Ring: 1}},
		},
	}
	manifests := []*unstructured.Unstructured{
		{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]interface{}{"name": "app", "namespace": "payments-prod"}}},
	}
	violations, err := v.Validate(context.Background(), app, manifests, makeAppProject())
	require.NoError(t, err)
	require.Len(t, violations, 1)
	assert.True(t, violations[0].Blocking())
}

func TestProjectValidatorInlineArtifactRepositoryAuthorization(t *testing.T) {
	project := makeAppProject()
	source := pipelinesv1alpha1.ApplicationSource{Type: pipelinesv1alpha1.SourceTypeInline, Inline: &pipelinesv1alpha1.InlineSourceSpec{ConfigMapRef: "snapshot", Artifact: &pipelinesv1alpha1.InlineArtifact{Repository: "https://github.com/acme/payments.git"}}}
	require.Empty(t, validateSource(project, source))
	source.Inline.Artifact.Repository = "https://github.com/other/payments.git"
	require.Len(t, validateSource(project, source).Blocking(), 1)
	source.Inline.Artifact.Repository = "https://github.com/acme/payments.git"
	project.Spec.SourceReposDeny = []string{"https://github.com/acme/payments.git"}
	require.Len(t, validateSource(project, source).Blocking(), 1)
}

func TestProjectValidatorProtectsAccess(t *testing.T) {
	object := func(group, kind string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": group + "/v1alpha1", "kind": kind, "metadata": map[string]any{"name": "x"}}}
	}
	for name, tc := range map[string]struct {
		protect, manages bool
		object           *unstructured.Unstructured
		refused          bool
	}{
		"off by default":          {object: object("core.paprika.io", "AppProject")},
		"a project":               {protect: true, object: object("core.paprika.io", "AppProject"), refused: true},
		"a list of projects":      {protect: true, object: object("core.paprika.io", "AppProjectList"), refused: true},
		"a project that may":      {protect: true, manages: true, object: object("core.paprika.io", "AppProject")},
		"something else":          {protect: true, object: object("core.paprika.io", "Repository")},
		"another kind of project": {protect: true, object: object("argoproj.io", "AppProject")},
	} {
		t.Run(name, func(t *testing.T) {
			v := NewProjectValidator(nil, &ClusterServerResolver{}, nil)
			if tc.protect {
				v.ProtectAccess()
			}
			project := &corev1alpha1.AppProject{Spec: corev1alpha1.AppProjectSpec{ManagesAccess: tc.manages}}
			violations, err := v.ValidateBundle(context.Background(), project, pipelinesv1alpha1.ApplicationSource{}, nil, "prod", "", []*unstructured.Unstructured{tc.object})
			require.NoError(t, err)
			require.Equal(t, tc.refused, len(violations) > 0, "%v", violations)
		})
	}
}
