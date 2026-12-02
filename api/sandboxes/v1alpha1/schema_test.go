package v1alpha1

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	extensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	openapi "k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

const configDir = "../../../config"

func readYAML(t *testing.T, path string, into any) {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(configDir), path)
	require.NoError(t, err)
	require.NoError(t, yaml.UnmarshalStrict(data, into))
}

func readCRD(t *testing.T, plural string) *extensionsv1.CustomResourceDefinition {
	t.Helper()
	var crd extensionsv1.CustomResourceDefinition
	readYAML(t, filepath.Join("crd/bases/sandboxes.paprika.io_"+plural+".yaml"), &crd)
	return &crd
}

// Use Kubernetes' own schema compiler, including its static CEL cost limits.
// Checking a well-formed sample alone cannot detect an un-installable CRD.
func TestGeneratedSandboxSchemas(t *testing.T) {
	for _, tc := range []struct{ plural, sample string }{
		{"sandboxes", "sandbox"}, {"sandboxruns", "sandboxrun"},
	} {
		t.Run(tc.sample, func(t *testing.T) {
			crd := readCRD(t, tc.plural)
			extensionsv1.SetDefaults_CustomResourceDefinition(crd)
			var internal apiextensions.CustomResourceDefinition
			require.NoError(t, extensionsv1.Convert_v1_CustomResourceDefinition_To_apiextensions_CustomResourceDefinition(crd, &internal, nil))
			require.Empty(t, crdvalidation.ValidateCustomResourceDefinition(t.Context(), &internal))

			props := internal.Spec.Validation.OpenAPIV3Schema
			structural, err := schema.NewStructural(props)
			require.NoError(t, err)
			validator, _, err := openapi.NewSchemaValidator(props)
			require.NoError(t, err)
			rules := cel.NewValidator(structural, true, celconfig.PerCallLimit)
			var sample unstructured.Unstructured
			readYAML(t, filepath.Join("samples/sandboxes", tc.sample+".yaml"), &sample)
			defaulting.Default(sample.Object, structural)
			root := field.NewPath("object")
			validate := func(obj *unstructured.Unstructured, old any) field.ErrorList {
				errs := openapi.ValidateCustomResource(root, obj.Object, validator)
				celErrs, _ := rules.Validate(t.Context(), root, structural, obj.Object, old, celconfig.RuntimeCELCostBudget)
				return append(errs, celErrs...)
			}
			require.Empty(t, validate(&sample, nil))
			require.Empty(t, validate(sample.DeepCopy(), sample.Object))
			if tc.sample == "sandbox" {
				t.Run("placement survives all subsequent status updates", func(t *testing.T) {
					placed := sample.DeepCopy()
					target := map[string]any{"adapter": "paprika-agent", "pool": "linux", "configurationDigest": strings.Repeat("0", 64)}
					require.NoError(t, unstructured.SetNestedMap(placed.Object, target, "status", "placement"))
					require.Empty(t, validate(placed, sample.Object))
					require.Empty(t, validate(placed.DeepCopy(), placed.Object))
					require.NotEmpty(t, validate(&sample, placed.Object))
					for field, value := range map[string]string{"pool": "other", "adapter": "another-agent", "configurationDigest": strings.Repeat("1", 64)} {
						changed := placed.DeepCopy()
						require.NoError(t, unstructured.SetNestedField(changed.Object, value, "status", "placement", field))
						require.NotEmpty(t, validate(changed, placed.Object))
					}
				})
				t.Run("provider binding is one way", func(t *testing.T) {
					bound := sample.DeepCopy()
					ref := map[string]any{"adapter": "test", "id": "original"}
					require.NoError(t, unstructured.SetNestedMap(bound.Object, ref, "status", "providerRef"))
					require.Empty(t, validate(bound, sample.Object))
					require.Empty(t, validate(bound.DeepCopy(), bound.Object))
					require.NotEmpty(t, validate(&sample, bound.Object), "cannot clear the entire status")
					replaced := bound.DeepCopy()
					require.NoError(t, unstructured.SetNestedField(replaced.Object, "replacement", "status", "providerRef", "id"))
					require.NotEmpty(t, validate(replaced, bound.Object))
				})
			}
			t.Run("omitted parents receive child defaults", func(t *testing.T) {
				obj := sample.DeepCopy()
				for _, key := range []string{"lifecycle", "network", "execution", "providerSelector", "retryPolicy", "timeoutSeconds"} {
					unstructured.RemoveNestedField(obj.Object, "spec", key)
				}
				defaulting.Default(obj.Object, structural)
				require.Empty(t, validate(obj, nil))
				spec, found, err := unstructured.NestedMap(obj.Object, "spec")
				require.NoError(t, err)
				require.True(t, found)
				if tc.sample == "sandbox" {
					require.Equal(t, map[string]any{"maxLifetimeSeconds": int64(7200)}, spec["lifecycle"])
					require.Equal(t, map[string]any{"egressPolicy": "restricted"}, spec["network"])
					require.Equal(t, map[string]any{"agentMode": "preferred"}, spec["execution"])
				} else {
					require.Equal(t, int64(600), spec["timeoutSeconds"])
					require.Equal(t, map[string]any{"maxAttempts": int64(1)}, spec["retryPolicy"])
				}
			})

			for _, test := range sandboxSchemaCases(tc.sample) {
				t.Run(test.name, func(t *testing.T) {
					obj := sample.DeepCopy()
					require.NoError(t, unstructured.SetNestedField(obj.Object, test.value, test.path...))
					var previous any
					if test.update {
						previous = sample.Object
					}
					errs := validate(obj, previous)
					if test.valid {
						require.Empty(t, errs)
					} else {
						require.NotEmpty(t, errs)
					}
				})
			}
		})
	}
}

type schemaCase struct {
	name   string
	path   []string
	value  any
	update bool
	valid  bool
}

func sandboxSchemaCases(sample string) []schemaCase {
	if sample == "sandboxrun" {
		return []schemaCase{
			{"qualified sandbox reference", []string{"spec", "sandboxRef", "name"}, "other/session", false, false},
			{"empty reference", []string{"spec", "sandboxRef", "name"}, "", false, false},
			{"empty executable", []string{"spec", "command"}, []any{""}, false, false},
			{"empty trailing arg", []string{"spec", "command"}, []any{"echo", ""}, false, true},
			{"relative artifact", []string{"spec", "artifactPaths"}, []any{"output"}, false, false},
			{"retry ceiling", []string{"spec", "retryPolicy", "maxAttempts"}, int64(4), false, false},
			{"zero timeout", []string{"spec", "timeoutSeconds"}, int64(0), false, false},
			{"retarget run", []string{"spec", "sandboxRef", "name"}, "another", true, false},
			{"change argv", []string{"spec", "command"}, []any{"pwd"}, true, false},
		}
	}
	return []schemaCase{
		{"qualified project reference", []string{"spec", "projectRef"}, "other/team", false, false},
		{"zero CPU", []string{"spec", "runtime", "cpu"}, "0m", false, false},
		{"integer CPU", []string{"spec", "runtime", "cpu"}, int64(2), false, true},
		{"invalid exponent", []string{"spec", "runtime", "cpu"}, "1e1.5", false, false},
		{"fractional CPU", []string{"spec", "runtime", "cpu"}, ".5", false, true},
		{"large byte count as text", []string{"spec", "runtime", "memory"}, "4294967296", false, true},
		{"large byte count as integer", []string{"spec", "runtime", "memory"}, int64(4294967296), false, false},
		{"negative memory", []string{"spec", "runtime", "memory"}, "-1Gi", false, false},
		{"unsupported egress", []string{"spec", "network", "egressPolicy"}, "open", false, false},
		{"idle exceeds maximum", []string{"spec", "lifecycle", "idleTTLSeconds"}, int64(8000), false, false},
		{"update lifetime", []string{"spec", "lifecycle", "maxLifetimeSeconds"}, int64(3600), true, true},
		{"move tenant", []string{"spec", "projectRef"}, "other", true, false},
		{"select another provider", []string{"spec", "providerSelector", "matchLabels"}, map[string]any{"provider": "another"}, true, false},
	}
}

// A typed client must be able to update lifecycle or metadata without changing
// the submitted resource quantities or tripping spec immutability.
func TestQuantityWireRoundTrip(t *testing.T) {
	for _, data := range []string{
		`{"image":"busybox","cpu":2,"memory":"256Mi"}`,
		`{"image":"busybox","cpu":"0.50","memory":"4294967296"}`,
	} {
		var request SandboxRuntime
		require.NoError(t, json.Unmarshal([]byte(data), &request))
		result, err := json.Marshal(request)
		require.NoError(t, err)
		require.JSONEq(t, data, string(result))
	}
}
