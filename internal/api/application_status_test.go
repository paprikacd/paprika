package apiserver

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestConvertApplication_AppliedStateAndLastReleaseError(t *testing.T) {
	t.Parallel()
	app := &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "prod"},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Parameters: map[string]string{"image.digest": "sha256:desired"},
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			Phase:             pipelinesv1alpha1.ApplicationDegraded,
			Synced:            false,
			Revision:          "good111",
			SourceRevision:    "bad222",
			AppliedRevision:   "good111",
			AppliedParameters: map[string]string{"image.digest": "sha256:applied"},
			LastReleaseError:  "render manifests: parse error at _helpers.tpl:174",
		},
	}

	got := convertApplication(app)
	require.Equal(t, "good111", got.AppliedRevision)
	require.Equal(t, "bad222", got.SourceRevision)
	require.Equal(t, map[string]string{"image.digest": "sha256:desired"}, got.Parameters)
	require.Equal(t, map[string]string{"image.digest": "sha256:applied"}, got.AppliedParameters)
	require.Equal(t, "render manifests: parse error at _helpers.tpl:174", got.LastReleaseError)
	require.False(t, got.Synced)
}
