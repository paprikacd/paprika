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
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/conversion"

	v1 "github.com/benebsworth/paprika/api/rollouts/v1"
	"github.com/benebsworth/paprika/api/rollouts/v1beta1"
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

func TestRolloutConversionRoundTrip(t *testing.T) {
	replicas := int32(4)
	ts := metav1.NewTime(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC).Local())

	orig := &Rollout{
		TypeMeta: metav1.TypeMeta{
			APIVersion: SchemeGroupVersion.String(),
			Kind:       "Rollout",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        "checkout-rollout",
			Namespace:   "production",
			Labels:      map[string]string{"app": "checkout"},
			Annotations: map[string]string{"paprika.io/managed": "true"},
			Finalizers:  []string{"rollouts.paprika.io/finalizer"},
			Generation:  7,
		},
		Spec: RolloutSpec{
			Target: RolloutTarget{
				Kind: "Deployment",
				Name: "checkout",
			},
			Strategy: RolloutStrategy{
				Type: "BlueGreen",
				BlueGreen: &BlueGreenStrategy{
					ActiveService:  "checkout-active",
					PreviewService: "checkout-preview",
				},
			},
			Replicas: &replicas,
			Paused:   true,
			Cluster: &RolloutClusterRef{
				Name:      "omega-prod",
				Namespace: "paprika-system",
			},
		},
		Status: RolloutStatus{
			ObservedGeneration:   7,
			Phase:                RolloutPhasePaused,
			CurrentStepIndex:     2,
			CurrentStepWeight:    50,
			CurrentStepStartedAt: &ts,
			StableRS:             "checkout-stable-abc",
			CanaryRS:             "checkout-canary-def",
			ActiveService:        "checkout-active",
			PreviewService:       "checkout-preview",
			PromotedAt:           &ts,
		},
	}

	// Tri-version round-trip: v1alpha1 -> v1 (hub) -> v1beta1 -> v1 (hub) -> v1alpha1.
	hub := &v1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Name: "stale-name"},
		Spec:       v1.RolloutSpec{Paused: false},
	}
	require.NoError(t, orig.ConvertTo(hub))
	require.Equal(t, v1.SchemeGroupVersion.String(), hub.APIVersion)
	require.Equal(t, "checkout-rollout", hub.Name)
	require.Equal(t, "checkout-preview", hub.Spec.Strategy.BlueGreen.PreviewService)
	require.Equal(t, int32(50), hub.Status.CurrentStepWeight)

	beta := &v1beta1.Rollout{ObjectMeta: metav1.ObjectMeta{Name: "stale-beta"}}
	require.NoError(t, beta.ConvertFrom(hub))
	require.Equal(t, v1beta1.SchemeGroupVersion.String(), beta.APIVersion)
	require.Equal(t, "checkout-preview", beta.Spec.Strategy.BlueGreen.PreviewService)

	hubFromBeta := &v1.Rollout{}
	require.NoError(t, beta.ConvertTo(hubFromBeta))
	require.Equal(t, hub, hubFromBeta)

	roundTripped := &Rollout{ObjectMeta: metav1.ObjectMeta{Name: "stale-back"}}
	require.NoError(t, roundTripped.ConvertFrom(hubFromBeta))
	require.Equal(t, orig, roundTripped)

	// Empty TypeMeta remains empty across round-trip.
	emptyMeta := orig.DeepCopy()
	emptyMeta.TypeMeta = metav1.TypeMeta{}
	hubEmpty := &v1.Rollout{}
	require.NoError(t, emptyMeta.ConvertTo(hubEmpty))
	require.Empty(t, hubEmpty.APIVersion)
	backEmpty := &Rollout{}
	require.NoError(t, backEmpty.ConvertFrom(hubEmpty))
	require.Equal(t, emptyMeta, backEmpty)

	// Wrong hub types fail closed for both v1alpha1 and v1beta1 spokes.
	require.Error(t, orig.ConvertTo(&bogusHub{}))
	require.Error(t, roundTripped.ConvertFrom(&bogusHub{}))
	require.Error(t, beta.ConvertTo(&bogusHub{}))
	require.Error(t, beta.ConvertFrom(&bogusHub{}))

	// Scheme registers v1alpha1, v1beta1, and v1 cleanly.
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	require.NoError(t, v1beta1.AddToScheme(scheme))
	require.NoError(t, v1.AddToScheme(scheme))
	require.True(t, scheme.Recognizes(v1beta1.SchemeGroupVersion.WithKind("Rollout")))
	require.True(t, scheme.Recognizes(v1.SchemeGroupVersion.WithKind("Rollout")))
}
