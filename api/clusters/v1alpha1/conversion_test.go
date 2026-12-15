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

	v1 "github.com/benebsworth/paprika/api/clusters/v1"
	"github.com/benebsworth/paprika/api/clusters/v1beta1"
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

func TestClusterConversionRoundTrip(t *testing.T) {
	orig := &Cluster{
		TypeMeta: metav1.TypeMeta{
			APIVersion: SchemeGroupVersion.String(),
			Kind:       "Cluster",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:       "omega-prod",
			Namespace:  "paprika-e2e",
			Labels:     map[string]string{"region": "syd"},
			Generation: 5,
		},
		Spec: ClusterSpec{
			DisplayName:       "Omega Production",
			Mode:              ClusterModeDirect,
			Server:            "https://omega.example.com:6443",
			Labels:            map[string]string{"tier": "prod"},
			ConnectionTimeout: "30s",
			ManagementPolicies: []ManagementPolicy{
				ManagementPolicyObserve,
				ManagementPolicyApply,
				ManagementPolicyPrune,
			},
		},
		Status: ClusterStatus{
			ObservedGeneration: 5,
			Phase:              ClusterPhaseHealthy,
			Version:            "v1.32.2",
		},
	}

	hub := &v1.Cluster{Spec: v1.ClusterSpec{DisplayName: "stale"}}
	require.NoError(t, orig.ConvertTo(hub))
	require.Equal(t, v1.SchemeGroupVersion.String(), hub.APIVersion)
	require.Equal(t, "Omega Production", hub.Spec.DisplayName)
	require.Equal(t, v1.ClusterPhaseHealthy, hub.Status.Phase)
	require.Equal(t, "v1.32.2", hub.Status.Version)

	beta := &v1beta1.Cluster{Spec: v1beta1.ClusterSpec{DisplayName: "stale-beta"}}
	require.NoError(t, beta.ConvertFrom(hub))
	require.Equal(t, v1beta1.SchemeGroupVersion.String(), beta.APIVersion)

	hubFromBeta := &v1.Cluster{}
	require.NoError(t, beta.ConvertTo(hubFromBeta))
	require.Equal(t, hub, hubFromBeta)

	back := &Cluster{Spec: ClusterSpec{DisplayName: "stale"}}
	require.NoError(t, back.ConvertFrom(hubFromBeta))
	require.Equal(t, orig, back)

	require.Error(t, orig.ConvertTo(&bogusHub{}))
	require.Error(t, back.ConvertFrom(&bogusHub{}))
	require.Error(t, beta.ConvertTo(&bogusHub{}))
	require.Error(t, beta.ConvertFrom(&bogusHub{}))

	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	require.NoError(t, v1beta1.AddToScheme(scheme))
	require.NoError(t, v1.AddToScheme(scheme))
	require.True(t, scheme.Recognizes(v1beta1.SchemeGroupVersion.WithKind("Cluster")))
	require.True(t, scheme.Recognizes(v1.SchemeGroupVersion.WithKind("Cluster")))
}
