package cicontract

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"sigs.k8s.io/yaml"
)

// publishedSampleRoots is where people copy Paprika manifests from. docs/superpowers holds design history.
var publishedSampleRoots = []string{
	"README.md", "config/samples", "demo", "docs/api.md", "docs/cli.md", "docs/features.md",
	"docs/getting-started.md", "docs/guides", "landing/content", "plugins",
}

var (
	yamlFence     = regexp.MustCompile("(?ms)^[ \t]*```ya?ml[^\n]*\n(.*?)^[ \t]*```")
	yamlDocuments = regexp.MustCompile(`(?m)^---[ \t]*$`)
)

type servedSchema struct {
	structural *structuralschema.Structural
	validator  validation.SchemaValidator
}

// A cluster rejects a manifest that lacks a required field, and silently drops a field it does not know. Either
// way a reader who copies the sample gets something other than what the page describes. Every complete Paprika
// manifest we publish must pass its CRD and carry no unknown field.
func TestPublishedSamplesApply(t *testing.T) {
	root := repositoryRoot(t)
	schemas := servedSchemas(t, root)

	checked := 0
	for _, file := range publishedSampleFiles(t, root) {
		content := readRepoFile(t, root, file)
		blocks := []string{content}
		if strings.HasSuffix(file, ".md") {
			blocks = blocks[:0]
			for _, match := range yamlFence.FindAllStringSubmatch(content, -1) {
				blocks = append(blocks, match[1])
			}
		} else if strings.Contains(content, "{{") {
			continue // a Helm template, rendered and checked elsewhere
		}
		for _, block := range blocks {
			for _, document := range yamlDocuments.Split(block, -1) {
				if checkPublishedSample(t, schemas, file, document) {
					checked++
				}
			}
		}
	}
	if checked < 40 {
		t.Fatalf("checked only %d manifests; this test no longer finds the published samples", checked)
	}
}

func checkPublishedSample(t *testing.T, schemas map[string]servedSchema, file, document string) bool {
	t.Helper()
	if !strings.Contains(document, "apiVersion:") || !strings.Contains(document, "paprika.io/") {
		return false
	}
	var object map[string]any
	if err := yaml.Unmarshal([]byte(document), &object); err != nil {
		t.Errorf("%s has a manifest that is not valid YAML: %v", file, err)
		return false
	}
	apiVersion, _ := object["apiVersion"].(string)
	kind, _ := object["kind"].(string)
	if kind == "" || !strings.Contains(apiVersion, "paprika.io/") {
		return false
	}
	schema, served := schemas[apiVersion+"/"+kind]
	if !served {
		t.Errorf("%s uses %s %s, which no CRD serves", file, apiVersion, kind)
		return true
	}
	for _, problem := range validation.ValidateCustomResource(nil, object, schema.validator) {
		t.Errorf("%s: a cluster rejects the %s sample: %v", file, kind, problem)
	}
	options := structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true}
	if unknown := pruning.PruneWithOptions(object, schema.structural, true, options); len(unknown) > 0 {
		t.Errorf("%s: the %s sample sets fields its CRD does not have, so a cluster drops them: %s", file, kind, strings.Join(unknown, ", "))
	}
	return true
}

func servedSchemas(t *testing.T, root string) map[string]servedSchema {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "config", "crd", "bases", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("find CRDs: %d files, %v", len(files), err)
	}
	schemas := map[string]servedSchema{}
	for _, file := range files {
		var crd apiextensionsv1.CustomResourceDefinition
		if err := yaml.Unmarshal([]byte(readRepoFile(t, filepath.Dir(file), filepath.Base(file))), &crd); err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for i := range crd.Spec.Versions {
			version := &crd.Spec.Versions[i]
			if !version.Served || version.Schema == nil {
				continue
			}
			var props apiextensions.JSONSchemaProps
			if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(version.Schema.OpenAPIV3Schema, &props, nil); err != nil {
				t.Fatalf("convert the schema of %s: %v", file, err)
			}
			structural, err := structuralschema.NewStructural(&props)
			if err != nil {
				t.Fatalf("read the schema of %s: %v", file, err)
			}
			validator, _, err := validation.NewSchemaValidator(&props)
			if err != nil {
				t.Fatalf("build a validator for %s: %v", file, err)
			}
			schemas[crd.Spec.Group+"/"+version.Name+"/"+crd.Spec.Names.Kind] = servedSchema{structural: structural, validator: validator}
		}
	}
	return schemas
}

func publishedSampleFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	for _, base := range publishedSampleRoots {
		err := filepath.WalkDir(filepath.Join(root, base), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			switch filepath.Ext(path) {
			case ".md", ".yaml", ".yml":
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}
	return files
}
