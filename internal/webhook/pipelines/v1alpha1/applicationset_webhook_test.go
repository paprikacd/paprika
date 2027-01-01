package v1alpha1

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestApplicationSetValidatorRejectsUnsafeGitRepoURLs(t *testing.T) {
	t.Parallel()
	validator := &ApplicationSetCustomValidator{}
	ctx := context.Background()

	unsafeURLs := []string{
		"file:///etc/passwd",
		"/var/run/repo",
		"../local-repo",
		"ssh://git@github.com/org/repo.git",
	}

	for _, bad := range unsafeURLs {
		t.Run("top-level/"+bad, func(t *testing.T) {
			appSet := &pipelinesv1alpha1.ApplicationSet{
				ObjectMeta: metav1.ObjectMeta{Name: "bad-set", Namespace: "shop"},
				Spec: pipelinesv1alpha1.ApplicationSetSpec{
					Generators: []pipelinesv1alpha1.ApplicationSetGenerator{{
						GitDirectories: &pipelinesv1alpha1.GitDirectoriesGenerator{RepoURL: bad},
					}},
				},
			}
			_, err := validator.ValidateCreate(ctx, appSet)
			require.Error(t, err)
			_, err = validator.ValidateUpdate(ctx, appSet, appSet)
			require.Error(t, err)
		})

		t.Run("matrix-nested/"+bad, func(t *testing.T) {
			appSet := &pipelinesv1alpha1.ApplicationSet{
				ObjectMeta: metav1.ObjectMeta{Name: "bad-matrix", Namespace: "shop"},
				Spec: pipelinesv1alpha1.ApplicationSetSpec{
					Generators: []pipelinesv1alpha1.ApplicationSetGenerator{{
						Matrix: &pipelinesv1alpha1.MatrixGenerator{
							First: pipelinesv1alpha1.NestedApplicationSetGenerator{
								GitDirectories: &pipelinesv1alpha1.GitDirectoriesGenerator{RepoURL: bad},
							},
							Second: pipelinesv1alpha1.NestedApplicationSetGenerator{
								Clusters: &pipelinesv1alpha1.ClustersGenerator{},
							},
						},
					}},
				},
			}
			_, err := validator.ValidateCreate(ctx, appSet)
			require.Error(t, err)
		})
	}

	validAppSet := &pipelinesv1alpha1.ApplicationSet{
		ObjectMeta: metav1.ObjectMeta{Name: "good-matrix", Namespace: "shop"},
		Spec: pipelinesv1alpha1.ApplicationSetSpec{
			Generators: []pipelinesv1alpha1.ApplicationSetGenerator{
				{
					GitDirectories: &pipelinesv1alpha1.GitDirectoriesGenerator{
						RepoURL: "https://github.com/org/repo.git",
					},
				},
				{
					Matrix: &pipelinesv1alpha1.MatrixGenerator{
						First: pipelinesv1alpha1.NestedApplicationSetGenerator{
							GitDirectories: &pipelinesv1alpha1.GitDirectoriesGenerator{
								RepoURL: "https://github.com/org/repo.git",
							},
						},
						Second: pipelinesv1alpha1.NestedApplicationSetGenerator{
							Clusters: &pipelinesv1alpha1.ClustersGenerator{},
						},
					},
				},
			},
		},
	}
	_, err := validator.ValidateCreate(ctx, validAppSet)
	require.NoError(t, err)
}
