package provider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testToken = "test-token-value"

// TestMain points the acceptance tests at the Terraform binary the repository pins, when it is there. It also gives the
// run an empty home directory, so the CLI sign-in of a developer's own machine can never reach a test.
func TestMain(m *testing.M) {
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" {
		bundled := filepath.Join("..", "..", "..", "..", "bin", "ci-tools", "terraform")
		if abs, err := filepath.Abs(bundled); err == nil {
			if _, statErr := os.Stat(abs); statErr == nil {
				_ = os.Setenv("TF_ACC_TERRAFORM_PATH", abs)
			}
		}
	}
	home, err := os.MkdirTemp("", "paprika-provider-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create the test home directory:", err)
		os.Exit(1)
	}
	_ = os.Setenv("HOME", home)
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

var testProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"paprika": func() (tfprotov6.ProviderServer, error) {
		return providerserver.NewProtocol6(New("test")())(), nil
	},
}

func providerBlock(endpoint, source string) string {
	return fmt.Sprintf(`
provider "paprika" {
  endpoint = %q
  token    = %q
  managed_source = %q
}
`, endpoint, testToken, source)
}

// dashboardConfig writes a dashboard resource whose document is the given text.
func dashboardConfig(endpoint, source, document string, adopt bool) string {
	return providerBlock(endpoint, source) + fmt.Sprintf(`
resource "paprika_insights_dashboard" "checkout" {
  document = %q
  adopt    = %t
}
`, document, adopt)
}

const (
	checkoutJSON = `{"schemaVersion":1,"id":"checkout-health","title":"Checkout health","refreshInterval":30,"widgets":[]}`
	// The same document: other key order, whitespace, 30.0 for 30, and YAML.
	checkoutYAML    = "schemaVersion: 1\nid: checkout-health\ntitle: Checkout health\nrefreshInterval: 30.0\nwidgets: []\n"
	checkoutRenamed = `{"schemaVersion":1,"id":"checkout-health","title":"Checkout (renamed)","refreshInterval":30,"widgets":[]}`
	checkoutAddress = "paprika_insights_dashboard.checkout"
	dashboardKind   = "dashboards"
	ownSource       = "github.com/acme/dashboards"
)

// requestsTo returns the recorded requests with the method and path given.
func requestsTo(recs []fakeRecord, method, path string) []fakeRecord {
	var out []fakeRecord
	for _, r := range recs {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

func TestDashboardLifecycle(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	path := "/api/insights/dashboards/checkout-health"
	var firstETag string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if srv.document(dashboardKind, "checkout-health") != nil {
				return errors.New("the dashboard still exists after destroy")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				// Create: If-None-Match: * and the three ownership headers.
				Config: dashboardConfig(srv.URL(), ownSource, checkoutJSON, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(checkoutAddress, "id", "checkout-health"),
					resource.TestCheckResourceAttrSet(checkoutAddress, "etag"),
					resource.TestCheckResourceAttrSet(checkoutAddress, "managed_at"),
					func(*terraform.State) error {
						puts := requestsTo(srv.recorded(), "PUT", path)
						if len(puts) != 1 {
							return fmt.Errorf("want one PUT, got %d", len(puts))
						}
						h := puts[0].Header
						if h.Get("If-None-Match") != "*" || h.Get("Paprika-Managed-By") != "terraform" || h.Get("Paprika-Managed-Source") != ownSource {
							return fmt.Errorf("create headers wrong: %v", h)
						}
						if h.Get("Paprika-Managed-Adopt") != "" || h.Get("Authorization") != "Bearer "+testToken {
							return fmt.Errorf("create headers wrong: %v", h)
						}
						firstETag = fakeETag(srv.document(dashboardKind, "checkout-health"))
						return nil
					},
				),
			},
			{
				// A formatting-only change with equal JSON values plans nothing and writes nothing.
				Config: dashboardConfig(srv.URL(), ownSource, checkoutYAML, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: func(*terraform.State) error {
					if n := len(requestsTo(srv.recorded(), "PUT", path)); n != 1 {
						return fmt.Errorf("a formatting-only change wrote to the server: %d PUTs", n)
					}
					return nil
				},
			},
			{
				// Update: If-Match with the stored ETag.
				Config: dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
				Check: func(*terraform.State) error {
					puts := requestsTo(srv.recorded(), "PUT", path)
					if len(puts) != 2 {
						return fmt.Errorf("want two PUTs, got %d", len(puts))
					}
					if got := puts[1].Header.Get("If-Match"); got == "" || got != firstETag {
						return fmt.Errorf("update If-Match = %q, want %q", got, firstETag)
					}
					return nil
				},
			},
			{
				// Drift: an outside edit shows as an update, not an error.
				PreConfig: func() {
					srv.setDocument(dashboardKind, "checkout-health", `{"schemaVersion":1,"id":"checkout-health","title":"Edited in console","widgets":[]}`)
				},
				Config: dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(checkoutAddress, plancheck.ResourceActionUpdate)},
				},
			},
			{
				// Deleted on the server: the next plan creates it again.
				PreConfig: func() { srv.removeDocument(dashboardKind, "checkout-health") },
				Config:    dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(checkoutAddress, plancheck.ResourceActionCreate)},
				},
			},
			{
				ResourceName:            checkoutAddress,
				ImportState:             true,
				ImportStateId:           "checkout-health",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"document", "adopt"},
				Config:                  dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
			},
		},
	})
	_ = firstETag
}

func requireAcceptance(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("acceptance tests run only with TF_ACC=1")
	}
}

func TestDashboardRefusalsSurfaceTheServerMessage(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	srv.setDocument(dashboardKind, "checkout-health", checkoutJSON)
	srv.setOwner(dashboardKind, "checkout-health", fakeOwnership{Manager: "cli", Source: "other/repo", AppliedAt: "2026-12-01T00:00:00Z"})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		ErrorCheck: func(err error) error {
			if err != nil && strings.Contains(err.Error(), testToken) {
				t.Errorf("the token appears in an error: %v", err)
			}
			return err
		},
		Steps: []resource.TestStep{{
			Config:      dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
			ExpectError: regexp.MustCompile(`managed by cli from other/repo; adopt it to take it over`),
		}},
	})
}

func TestDashboardExistsUnmanagedNeedsAdopt(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	srv.setDocument(dashboardKind, "checkout-health", checkoutJSON)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
				ExpectError: regexp.MustCompile(`exists and is not managed; adopt it to take it over`),
			},
			{
				// adopt = true takes the dashboard over: the write names the adopt header and If-Match.
				Config: dashboardConfig(srv.URL(), ownSource, checkoutRenamed, true),
				Check: func(*terraform.State) error {
					puts := requestsTo(srv.recorded(), "PUT", "/api/insights/dashboards/checkout-health")
					last := puts[len(puts)-1].Header
					if last.Get("Paprika-Managed-Adopt") != "true" || last.Get("If-Match") == "" {
						return fmt.Errorf("adopt write headers wrong: %v", last)
					}
					return nil
				},
			},
		},
	})
}

func TestDashboardTwoResourcesSameIDNamesTheID(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	config := providerBlock(srv.URL(), ownSource) + fmt.Sprintf(`
resource "paprika_insights_dashboard" "first" {
  document = %q
}

resource "paprika_insights_dashboard" "second" {
  document = %q
}
`, checkoutJSON, checkoutRenamed)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      config,
			ExpectError: regexp.MustCompile(`"checkout-health" already exists`),
		}},
	})
}
