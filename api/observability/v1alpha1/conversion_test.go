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

	v1 "github.com/benebsworth/paprika/api/observability/v1"
	"github.com/benebsworth/paprika/api/observability/v1beta1"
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

func TestObservabilityProviderConversionRoundTrip(t *testing.T) {
	orig := &ObservabilityProvider{
		TypeMeta: metav1.TypeMeta{
			APIVersion: SchemeGroupVersion.String(),
			Kind:       "ObservabilityProvider",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        "prometheus-main",
			Namespace:   "observability",
			Labels:      map[string]string{"env": "prod"},
			Annotations: map[string]string{"paprika.io/owner": "sre"},
			Generation:  4,
		},
		Spec: ObservabilityProviderSpec{
			Type:   "prometheus",
			Config: runtime.RawExtension{Raw: []byte(`{"url":"http://prometheus.monitoring.svc:9090"}`)},
			CredentialsSecretRef: &CredentialsSecretRef{
				Name: "prom-creds",
			},
		},
		Status: ObservabilityProviderStatus{
			State:  "OK",
			Reason: "Backend reachable",
		},
	}

	hub := &v1.ObservabilityProvider{Spec: v1.ObservabilityProviderSpec{Type: "loki"}}
	require.NoError(t, orig.ConvertTo(hub))
	require.Equal(t, v1.SchemeGroupVersion.String(), hub.APIVersion)
	require.Equal(t, "prometheus", hub.Spec.Type)
	require.Equal(t, `{"url":"http://prometheus.monitoring.svc:9090"}`, string(hub.Spec.Config.Raw))
	require.Equal(t, "prom-creds", hub.Spec.CredentialsSecretRef.Name)
	require.Equal(t, "OK", hub.Status.State)

	beta := &v1beta1.ObservabilityProvider{Spec: v1beta1.ObservabilityProviderSpec{Type: "stale"}}
	require.NoError(t, beta.ConvertFrom(hub))
	require.Equal(t, v1beta1.SchemeGroupVersion.String(), beta.APIVersion)

	hubFromBeta := &v1.ObservabilityProvider{}
	require.NoError(t, beta.ConvertTo(hubFromBeta))
	require.Equal(t, hub, hubFromBeta)

	back := &ObservabilityProvider{Spec: ObservabilityProviderSpec{Type: "stale"}}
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
	require.True(t, scheme.Recognizes(v1beta1.SchemeGroupVersion.WithKind("ObservabilityProvider")))
	require.True(t, scheme.Recognizes(v1.SchemeGroupVersion.WithKind("ObservabilityProvider")))
}
