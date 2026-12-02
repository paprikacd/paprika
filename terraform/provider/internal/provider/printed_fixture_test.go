package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The printed fixture is written by the main module's Terraform printer (internal/insights/ascode). Each case holds a
// document (json) and the HCL the printer wrote for it (terraform). Every case must be formatted already, and must apply
// against the in-memory server so that each document the server stores equals its json as a JSON value, and so that a
// second plan is empty.

const (
	printedFixtureRel = "docs/design/insights/conformance/terraform-printed.json"
	printedCorpusEnv  = "PAPRIKA_TERRAFORM_CORPUS"
	printedBatchSize  = 40
	savedQueryStore   = "saved-queries"
)

// printedFallbackHeader matches a dashboard written in the document form: its only attribute is the whole document.
var printedFallbackHeader = regexp.MustCompile(`(?m)^resource "paprika_insights_dashboard" "[a-z0-9_]+" \{\n  document = jsonencode\(`)

// printedResourceHeader matches the header of each resource the printer writes: its type and its name.
var printedResourceHeader = regexp.MustCompile(`(?m)^resource "([a-z_]+)" "([a-z0-9_]+)" \{`)

type printedFixture struct {
	Cases []printedCase `json:"cases"`
}

type printedCase struct {
	Name      string          `json:"name"`
	JSON      json.RawMessage `json:"json"`
	Terraform string          `json:"terraform"`
}

// printedDocument is one document a case holds, with the store the server keeps it in and its id.
type printedDocument struct {
	kind string
	id   string
	raw  json.RawMessage
}

func readPrintedFixture(t *testing.T, path string) printedFixture {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // The test reads the fixture the repository or the environment names.
	if err != nil {
		t.Fatal(err)
	}
	var fixture printedFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatalf("%s holds no cases", path)
	}
	return fixture
}

// printedDocuments lists the documents a case's json holds: one dashboard or saved query, or each member of a bundle.
func printedDocuments(t *testing.T, doc json.RawMessage) []printedDocument {
	t.Helper()
	var bundle struct {
		Kind         string            `json:"kind"`
		Dashboards   []json.RawMessage `json:"dashboards"`
		SavedQueries []json.RawMessage `json:"savedQueries"`
	}
	if err := json.Unmarshal(doc, &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.Kind == bundleKindName {
		out := make([]printedDocument, 0, len(bundle.Dashboards)+len(bundle.SavedQueries))
		for _, d := range bundle.Dashboards {
			out = append(out, printedOf(t, dashboardKind, d))
		}
		for _, q := range bundle.SavedQueries {
			out = append(out, printedOf(t, savedQueryStore, q))
		}
		return out
	}
	var shape struct {
		Widgets json.RawMessage `json:"widgets"`
		Rows    json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(doc, &shape); err != nil {
		t.Fatal(err)
	}
	if shape.Widgets != nil || shape.Rows != nil {
		return []printedDocument{printedOf(t, dashboardKind, doc)}
	}
	return []printedDocument{printedOf(t, savedQueryStore, doc)}
}

// bundleKindName is the kind a bundle names itself with.
const bundleKindName = "PaprikaDashboardLibrary"

func printedOf(t *testing.T, kind string, raw json.RawMessage) printedDocument {
	t.Helper()
	var head struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		t.Fatal(err)
	}
	return printedDocument{kind: kind, id: head.ID, raw: raw}
}

// terraformBinary is the Terraform the acceptance tests use: the one the repository pins, or the one on PATH.
func terraformBinary(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("TF_ACC_TERRAFORM_PATH"); path != "" {
		return path
	}
	path, err := exec.LookPath("terraform")
	if err != nil {
		t.Fatalf("no terraform binary: %v", err)
	}
	return path
}

// terraformFormatDiff runs terraform fmt -check on the text and returns the diff it wants, or "" when the text is
// already formatted.
func terraformFormatDiff(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.tf")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), terraformBinary(t), "fmt", "-check", "-no-color", "-diff", path).CombinedOutput() //nolint:gosec // The test runs the Terraform binary the repository pins.
	if err == nil {
		return ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 3 {
		return string(out)
	}
	t.Fatalf("terraform fmt: %v\n%s", err, out)
	return ""
}

// storedFailures compares each document with the one the server stores, as JSON values. It returns one line for each
// document the server does not hold equal to its json.
func storedFailures(srv *fakeServer, docs []printedDocument) []string {
	var failures []string
	for _, d := range docs {
		stored := srv.document(d.kind, d.id)
		if stored == nil {
			failures = append(failures, fmt.Sprintf("%s %q is not stored", d.kind, d.id))
			continue
		}
		got, _, err := canonicalText(string(stored))
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s %q: the stored document: %v", d.kind, d.id, err))
			continue
		}
		want, _, err := canonicalText(string(d.raw))
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s %q: the fixture document: %v", d.kind, d.id, err))
			continue
		}
		if got != want {
			failures = append(failures, fmt.Sprintf("%s %q: stored\n got: %s\nwant: %s", d.kind, d.id, got, want))
		}
	}
	return failures
}

// TestPrintedFixture applies every printed case against the in-memory server.
func TestPrintedFixture(t *testing.T) {
	requireAcceptance(t)
	fixture := readPrintedFixture(t, repoFile(t, filepath.FromSlash(printedFixtureRel)))
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if diff := terraformFormatDiff(t, c.Terraform); diff != "" {
				t.Fatalf("terraform fmt would change the text:\n%s", diff)
			}
			srv := newFakeServer(t)
			docs := printedDocuments(t, c.JSON)
			config := providerBlock(srv.URL(), ownSource) + c.Terraform
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: config,
						Check: func(*terraform.State) error {
							if failures := storedFailures(srv, docs); len(failures) > 0 {
								return errors.New(strings.Join(failures, "\n"))
							}
							return nil
						},
					},
					{
						// A second plan, with nothing changed, is empty.
						Config: config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
					},
				},
			})
		})
	}
}

// printedBatches groups the cases into configurations. A configuration holds at most printedBatchSize cases, and no
// resource of a type and name that another case of the same configuration already holds.
func printedBatches(cases []printedCase) [][]printedCase {
	var batches [][]printedCase
	current := make([]printedCase, 0, printedBatchSize)
	names := map[string]bool{}
	for _, c := range cases {
		found := printedResourceHeader.FindAllStringSubmatch(c.Terraform, -1)
		clash := len(current) >= printedBatchSize
		for _, m := range found {
			if names[m[1]+" "+m[2]] {
				clash = true
			}
		}
		if clash && len(current) > 0 {
			batches = append(batches, current)
			current = make([]printedCase, 0, printedBatchSize)
			names = map[string]bool{}
		}
		for _, m := range found {
			names[m[1]+" "+m[2]] = true
		}
		current = append(current, c)
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

// TestPrintedCorpus runs the whole printed corpus when PAPRIKA_TERRAFORM_CORPUS names the fixture the corpus test
// writes. Every case is checked with terraform fmt; the cases are applied in batches, each batch one configuration
// against its own in-memory server. A document the server does not store equal to its json is named.
func TestPrintedCorpus(t *testing.T) {
	requireAcceptance(t)
	path := os.Getenv(printedCorpusEnv)
	if path == "" {
		t.Skipf("set %s to the corpus fixture to run every printed document", printedCorpusEnv)
	}
	fixture := readPrintedFixture(t, path)
	documents, fmtClean, applied, fallback := 0, 0, 0, 0
	for _, c := range fixture.Cases {
		docs := printedDocuments(t, c.JSON)
		documents += len(docs)
		if diff := terraformFormatDiff(t, c.Terraform); diff == "" {
			fmtClean++
		} else {
			t.Errorf("%s: terraform fmt would change the text:\n%s", c.Name, diff)
		}
		fallback += len(printedFallbackHeader.FindAllString(c.Terraform, -1))
	}
	for i, batch := range printedBatches(fixture.Cases) {
		t.Run(fmt.Sprintf("batch-%03d", i), func(t *testing.T) {
			srv := newFakeServer(t)
			var body strings.Builder
			var docs []printedDocument
			for _, c := range batch {
				body.WriteString(c.Terraform + "\n")
				docs = append(docs, printedDocuments(t, c.JSON)...)
			}
			var failures []string
			checked := false
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config: providerBlock(srv.URL(), ownSource) + body.String(),
					Check: func(*terraform.State) error {
						failures = storedFailures(srv, docs)
						checked = true
						return nil
					},
				}},
			})
			if checked {
				applied += len(docs) - len(failures)
			}
			for _, f := range failures {
				t.Error(f)
			}
		})
	}
	t.Logf("corpus: %d cases holding %d documents; %d cases fmt-clean; %d applied equal; %d dashboards in the document form",
		len(fixture.Cases), documents, fmtClean, applied, fallback)
}
