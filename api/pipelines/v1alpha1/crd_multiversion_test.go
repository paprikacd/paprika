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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// TestMultiVersionCRDContract enforces the v1 GA graduation invariants across
// every generated CRD under config/crd/bases/ and its Helm chart wrapper under
// charts/chart/templates/crd/:
//
//  1. All 16 core CRDs serve v1alpha1 (storage=false), v1beta1 (storage=false),
//     and v1 (storage=true).
//  2. Every graduated CRD keeps structurally identical OpenAPI v3 schemas across
//     v1alpha1, v1beta1, and v1 so Kubernetes conversion.strategy=None stays lossless.
//  3. Every CRD manifest stays well below etcd's 1.5 MiB object limit (< 750 KiB).
//  4. Every base CRD has a matching chart template with crd.enable and keep policy.
func TestMultiVersionCRDContract(t *testing.T) {
	t.Parallel()

	repoRoot := filepath.Join("..", "..", "..")
	basesDir := filepath.Join(repoRoot, "config", "crd", "bases")
	chartCRDDir := filepath.Join(repoRoot, "charts", "chart", "templates", "crd")

	graduatedCRDs := map[string]bool{
		"clusters.clusters.paprika.io":                    true,
		"appprojects.core.paprika.io":                     true,
		"repositories.core.paprika.io":                    true,
		"observabilityproviders.observability.paprika.io": true,
		"analysisruns.pipelines.paprika.io":               true,
		"analysistemplates.pipelines.paprika.io":          true,
		"applications.pipelines.paprika.io":               true,
		"applicationsets.pipelines.paprika.io":            true,
		"artifacts.pipelines.paprika.io":                  true,
		"conftestpolicies.pipelines.paprika.io":           true,
		"notificationconfigs.pipelines.paprika.io":        true,
		"pipelines.pipelines.paprika.io":                  true,
		"releases.pipelines.paprika.io":                   true,
		"stages.pipelines.paprika.io":                     true,
		"templates.pipelines.paprika.io":                  true,
		"rollouts.rollouts.paprika.io":                    true,
	}

	entries, err := os.ReadDir(basesDir)
	require.NoError(t, err)
	require.NotEmpty(t, entries)

	const maxCRDBytes = 750 * 1024
	seenGraduated := make(map[string]bool, len(graduatedCRDs))

	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".yaml" {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(basesDir, entry.Name())) //nolint:gosec // G304: reading static repo CRD manifest in test.
		require.NoError(t, readErr)
		require.LessOrEqualf(t, len(raw), maxCRDBytes,
			"CRD %s is %d bytes (limit %d bytes to stay safely below etcd 1.5 MiB cap; use crd:maxDescLen=0)",
			entry.Name(), len(raw), maxCRDBytes)

		var crd apiextensionsv1.CustomResourceDefinition
		require.NoError(t, yaml.Unmarshal(raw, &crd), "unmarshal CRD %s", entry.Name())

		chartPath := filepath.Join(chartCRDDir, crd.Name+".yaml")
		chartRaw, chartErr := os.ReadFile(chartPath) //nolint:gosec // G304: reading static chart CRD template in test.
		require.NoError(t, chartErr, "missing Helm chart wrapper for %s (run task chart:crds)", crd.Name)
		require.Contains(t, string(chartRaw), "{{- if .Values.crd.enable }}")
		require.Contains(t, string(chartRaw), "\"helm.sh/resource-policy\": keep")

		byVersion := make(map[string]apiextensionsv1.CustomResourceDefinitionVersion, len(crd.Spec.Versions))
		for _, v := range crd.Spec.Versions {
			byVersion[v.Name] = v
		}

		if graduatedCRDs[crd.Name] {
			seenGraduated[crd.Name] = true
			alpha, hasAlpha := byVersion["v1alpha1"]
			beta, hasBeta := byVersion["v1beta1"]
			stable, hasV1 := byVersion["v1"]
			require.True(t, hasAlpha, "graduated CRD %s must continue serving v1alpha1", crd.Name)
			require.True(t, hasBeta, "graduated CRD %s must continue serving v1beta1", crd.Name)
			require.True(t, hasV1, "graduated CRD %s must serve v1", crd.Name)
			require.True(t, alpha.Served, "%s v1alpha1 must be served", crd.Name)
			require.False(t, alpha.Storage, "%s v1alpha1 must not be storage version", crd.Name)
			require.True(t, beta.Served, "%s v1beta1 must be served", crd.Name)
			require.False(t, beta.Storage, "%s v1beta1 must not be storage version", crd.Name)
			require.True(t, stable.Served, "%s v1 must be served", crd.Name)
			require.True(t, stable.Storage, "%s v1 must be storage version", crd.Name)
			require.Equal(t, alpha.Schema, beta.Schema,
				"%s v1alpha1 and v1beta1 OpenAPI schemas diverged; keep them identical for lossless strategy=None conversion",
				crd.Name)
			require.Equal(t, beta.Schema, stable.Schema,
				"%s v1beta1 and v1 OpenAPI schemas diverged; keep them identical for lossless strategy=None conversion",
				crd.Name)
		} else {
			alpha, hasAlpha := byVersion["v1alpha1"]
			require.True(t, hasAlpha, "experimental CRD %s must serve v1alpha1", crd.Name)
			require.True(t, alpha.Served)
			require.True(t, alpha.Storage)
		}
	}

	require.Len(t, seenGraduated, len(graduatedCRDs), "all 16 graduated CRDs must be present in config/crd/bases")
}
