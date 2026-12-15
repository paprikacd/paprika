/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/conversion"

	"github.com/benebsworth/paprika/api/pipelines/v1beta1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
)

type bogusHub struct {
	metav1.TypeMeta
}

func (*bogusHub) Hub() {}

func (in *bogusHub) DeepCopyObject() runtime.Object {
	cp := *in
	return &cp
}

var _ conversion.Hub = (*bogusHub)(nil)

func assertRoundTrip[S conversion.Convertible, H conversion.Hub](
	t *testing.T,
	kind string,
	orig S,
	newHub func() H,
	newSpoke func() S,
) {
	t.Helper()

	hub := newHub()
	require.NoError(t, orig.ConvertTo(hub), "ConvertTo failed for %s", kind)

	back := newSpoke()
	require.NoError(t, back.ConvertFrom(hub), "ConvertFrom failed for %s", kind)
	require.Equal(t, orig, back, "round-trip mismatch for %s", kind)

	require.Error(t, orig.ConvertTo(&bogusHub{}), "ConvertTo must reject bogus hub for %s", kind)
	require.Error(t, back.ConvertFrom(&bogusHub{}), "ConvertFrom must reject bogus hub for %s", kind)
}

func TestPipelinesGroupConversionRoundTrip(t *testing.T) {
	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name:        name,
			Namespace:   "paprika-system",
			Labels:      map[string]string{"app.kubernetes.io/part-of": "paprika"},
			Annotations: map[string]string{"paprika.io/test": "v1beta1"},
			Generation:  3,
		}
	}

	assertRoundTrip(t, "Application",
		&Application{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "Application"},
			ObjectMeta: meta("web-app"),
			Spec: ApplicationSpec{
				Project: "platform",
				Source: ApplicationSource{
					Type:     "git",
					RepoURL:  "https://github.com/paprikacd/demo",
					Revision: "main",
					Path:     "deploy/web",
				},
				Strategy: DeliveryStrategy("Canary"),
				Stages: []ApplicationPromotionStage{
					{
						Name: "prod",
						RolloutStrategy: &rolloutsv1alpha1.RolloutStrategy{
							Type: "Canary",
						},
					},
				},
			},
			Status: ApplicationStatus{
				ObservedGeneration: 3,
				Phase:              "Healthy",
			},
		},
		func() *v1beta1.Application {
			return &v1beta1.Application{Spec: v1beta1.ApplicationSpec{Project: "stale"}}
		},
		func() *Application { return &Application{Spec: ApplicationSpec{Project: "stale"}} },
	)

	assertRoundTrip(t, "ApplicationSet",
		&ApplicationSet{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "ApplicationSet"},
			ObjectMeta: meta("fleet-appset"),
			Spec: ApplicationSetSpec{
				Strategy: &ApplicationSetStrategy{Type: "RollingSync"},
				Template: ApplicationTemplateSpec{
					ApplicationSpec: ApplicationSpec{Project: "platform"},
				},
			},
			Status: ApplicationSetStatus{ObservedGeneration: 3},
		},
		func() *v1beta1.ApplicationSet { return &v1beta1.ApplicationSet{} },
		func() *ApplicationSet { return &ApplicationSet{} },
	)

	assertRoundTrip(t, "Release",
		&Release{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "Release"},
			ObjectMeta: meta("web-release-1"),
			Spec: ReleaseSpec{
				Pipeline:   "build-and-test",
				Target:     "prod",
				Parameters: map[string]string{"image.tag": "v0.8.0"},
				SyncOptions: &SyncOptions{
					Prune: true,
				},
			},
			Status: ReleaseStatus{ObservedGeneration: 3},
		},
		func() *v1beta1.Release { return &v1beta1.Release{} },
		func() *Release { return &Release{} },
	)

	assertRoundTrip(t, "Stage",
		&Stage{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "Stage"},
			ObjectMeta: meta("prod-stage"),
			Spec: StageSpec{
				Name:      "prod",
				Ring:      2,
				Templates: []string{"web-chart"},
				RolloutStrategy: &rolloutsv1alpha1.RolloutStrategy{
					Type: "BlueGreen",
				},
			},
		},
		func() *v1beta1.Stage { return &v1beta1.Stage{} },
		func() *Stage { return &Stage{} },
	)

	assertRoundTrip(t, "Template",
		&Template{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "Template"},
			ObjectMeta: meta("web-chart"),
			Spec: TemplateSpec{
				Type:      "oci",
				RepoRef:   "charts-oci",
				Namespace: "web",
			},
		},
		func() *v1beta1.Template { return &v1beta1.Template{} },
		func() *Template { return &Template{} },
	)

	assertRoundTrip(t, "Pipeline",
		&Pipeline{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "Pipeline"},
			ObjectMeta: meta("build-and-test"),
			Spec: PipelineSpec{
				MaxParallel: 2,
				Steps: []PipelineStep{
					{Name: "unit-tests", Image: "golang:1.25", Script: "go test ./..."},
				},
			},
			Status: PipelineStatus{ObservedGeneration: 3},
		},
		func() *v1beta1.Pipeline { return &v1beta1.Pipeline{} },
		func() *Pipeline { return &Pipeline{} },
	)

	assertRoundTrip(t, "Artifact",
		&Artifact{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "Artifact"},
			ObjectMeta: meta("web-image"),
			Spec: ArtifactSpec{
				Type:          "oci",
				Reference:     "ghcr.io/paprikacd/demo:v0.8.0",
				RepositoryRef: "charts-oci",
			},
			Status: ArtifactStatus{
				ObservedGeneration: 3,
				Verified:           true,
				ResolvedDigest:     "sha256:abcdef",
			},
		},
		func() *v1beta1.Artifact { return &v1beta1.Artifact{} },
		func() *Artifact { return &Artifact{} },
	)

	assertRoundTrip(t, "AnalysisTemplate",
		&AnalysisTemplate{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "AnalysisTemplate"},
			ObjectMeta: meta("error-rate-gate"),
			Spec: AnalysisTemplateSpec{
				Args: []AnalysisTemplateArg{{Name: "service"}},
			},
		},
		func() *v1beta1.AnalysisTemplate { return &v1beta1.AnalysisTemplate{} },
		func() *AnalysisTemplate { return &AnalysisTemplate{} },
	)

	assertRoundTrip(t, "AnalysisRun",
		&AnalysisRun{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "AnalysisRun"},
			ObjectMeta: meta("error-rate-run-1"),
			Spec: AnalysisRunSpec{
				TemplateRef:     "error-rate-gate",
				ApplicationRef:  "web-app",
				Args:            map[string]string{"service": "web"},
				IntervalSeconds: 30,
			},
			Status: AnalysisRunStatus{
				ObservedGeneration: 3,
				CyclesExecuted:     2,
			},
		},
		func() *v1beta1.AnalysisRun { return &v1beta1.AnalysisRun{} },
		func() *AnalysisRun { return &AnalysisRun{} },
	)

	assertRoundTrip(t, "ConftestPolicy",
		&ConftestPolicy{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "ConftestPolicy"},
			ObjectMeta: meta("no-privileged"),
			Spec: ConftestPolicySpec{
				Rego: "package main\ndeny[msg] { false; msg := \"\" }",
			},
			Status: ConftestPolicyStatus{ObservedGeneration: 3},
		},
		func() *v1beta1.ConftestPolicy { return &v1beta1.ConftestPolicy{} },
		func() *ConftestPolicy { return &ConftestPolicy{} },
	)

	assertRoundTrip(t, "NotificationConfig",
		&NotificationConfig{
			TypeMeta:   metav1.TypeMeta{APIVersion: SchemeGroupVersion.String(), Kind: "NotificationConfig"},
			ObjectMeta: meta("ops-alerts"),
			Spec: NotificationConfigSpec{
				Template: "{{ .name }} is {{ .phase }}",
			},
		},
		func() *v1beta1.NotificationConfig { return &v1beta1.NotificationConfig{} },
		func() *NotificationConfig { return &NotificationConfig{} },
	)

	// Verify scheme registration for all 11 pipelines.paprika.io v1beta1 kinds.
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	require.NoError(t, v1beta1.AddToScheme(scheme))
	for _, kind := range []string{
		"Application", "ApplicationSet", "Release", "Stage", "Template",
		"Pipeline", "Artifact", "AnalysisTemplate", "AnalysisRun",
		"ConftestPolicy", "NotificationConfig",
	} {
		require.True(t, scheme.Recognizes(v1beta1.SchemeGroupVersion.WithKind(kind)), "missing v1beta1 kind %s", kind)
	}
}
