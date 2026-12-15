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

	v1 "github.com/benebsworth/paprika/api/core/v1"
	"github.com/benebsworth/paprika/api/core/v1beta1"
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

func TestAppProjectConversionRoundTrip(t *testing.T) {
	orig := &AppProject{
		TypeMeta: metav1.TypeMeta{
			APIVersion: SchemeGroupVersion.String(),
			Kind:       "AppProject",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:       "platform",
			Namespace:  "paprika-system",
			Labels:     map[string]string{"tier": "core"},
			Generation: 3,
		},
		Spec: AppProjectSpec{
			Description:     "Core platform services",
			SourceRepos:     []string{"https://github.com/paprikacd/*"},
			SourceReposDeny: []string{"https://untrusted.example.com/*"},
			Repositories:    []string{"charts-oci"},
		},
	}

	hub := &v1.AppProject{ObjectMeta: metav1.ObjectMeta{Name: "stale"}}
	require.NoError(t, orig.ConvertTo(hub))
	require.Equal(t, v1.SchemeGroupVersion.String(), hub.APIVersion)
	require.Equal(t, "Core platform services", hub.Spec.Description)
	require.Equal(t, []string{"charts-oci"}, hub.Spec.Repositories)

	beta := &v1beta1.AppProject{ObjectMeta: metav1.ObjectMeta{Name: "stale-beta"}}
	require.NoError(t, beta.ConvertFrom(hub))
	require.Equal(t, v1beta1.SchemeGroupVersion.String(), beta.APIVersion)

	hubFromBeta := &v1.AppProject{}
	require.NoError(t, beta.ConvertTo(hubFromBeta))
	require.Equal(t, hub, hubFromBeta)

	back := &AppProject{ObjectMeta: metav1.ObjectMeta{Name: "stale"}}
	require.NoError(t, back.ConvertFrom(hubFromBeta))
	require.Equal(t, orig, back)

	require.Error(t, orig.ConvertTo(&bogusHub{}))
	require.Error(t, back.ConvertFrom(&bogusHub{}))
	require.Error(t, beta.ConvertTo(&bogusHub{}))
	require.Error(t, beta.ConvertFrom(&bogusHub{}))
}

func TestRepositoryConversionRoundTrip(t *testing.T) {
	orig := &Repository{
		TypeMeta: metav1.TypeMeta{
			APIVersion: SchemeGroupVersion.String(),
			Kind:       "Repository",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:       "charts-oci",
			Namespace:  "paprika-system",
			Generation: 2,
		},
		Spec: RepositorySpec{
			Type:      "oci",
			URL:       "oci://ghcr.io/paprikacd/charts",
			Insecure:  false,
			EnableLFS: true,
		},
		Status: RepositoryStatus{
			ObservedGeneration: 2,
			ConnectionState: &ConnectionState{
				Status:  "Successful",
				Message: "verified registry handshake",
			},
		},
	}

	hub := &v1.Repository{Spec: v1.RepositorySpec{Insecure: true}}
	require.NoError(t, orig.ConvertTo(hub))
	require.Equal(t, v1.SchemeGroupVersion.String(), hub.APIVersion)
	require.False(t, hub.Spec.Insecure)
	require.Equal(t, "oci://ghcr.io/paprikacd/charts", hub.Spec.URL)

	beta := &v1beta1.Repository{Spec: v1beta1.RepositorySpec{Insecure: true}}
	require.NoError(t, beta.ConvertFrom(hub))
	require.Equal(t, v1beta1.SchemeGroupVersion.String(), beta.APIVersion)

	hubFromBeta := &v1.Repository{}
	require.NoError(t, beta.ConvertTo(hubFromBeta))
	require.Equal(t, hub, hubFromBeta)

	back := &Repository{Spec: RepositorySpec{URL: "stale", Insecure: true}}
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
	require.True(t, scheme.Recognizes(v1beta1.SchemeGroupVersion.WithKind("AppProject")))
	require.True(t, scheme.Recognizes(v1beta1.SchemeGroupVersion.WithKind("Repository")))
	require.True(t, scheme.Recognizes(v1.SchemeGroupVersion.WithKind("AppProject")))
	require.True(t, scheme.Recognizes(v1.SchemeGroupVersion.WithKind("Repository")))
}
