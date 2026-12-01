package provider

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// ownershipCase is one way a document stops being managed by this configuration. The plan must then write it again:
// the plan is not empty and shows managed_at as known after apply; an apply without adopt is refused with the server's
// text; an apply with adopt = true takes it back and the plan after it is empty.
type ownershipCase struct {
	address string
	path    string
	config  func(endpoint string, adopt bool) string
	change  func(srv *fakeServer)
	refusal *regexp.Regexp
}

func runOwnershipCase(t *testing.T, c ownershipCase) {
	t.Helper()
	requireAcceptance(t)
	srv := newFakeServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				// The configuration applies the document, so the saved managed time is this configuration's.
				Config: c.config(srv.URL(), false),
			},
			{
				// The document is unchanged, but the release or takeover makes the plan write it again.
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				PreConfig:          func() { c.change(srv) },
				Config:             c.config(srv.URL(), false),
			},
			{
				// Without adopt the server refuses the write, and the refusal names the adopt setting of this resource.
				Config: c.config(srv.URL(), false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(c.address, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(c.address, tfjsonpath.New("managed_at")),
					},
				},
				ExpectError: c.refusal,
			},
			{
				// With adopt the write takes the document back. The plan after the apply is empty.
				Config: c.config(srv.URL(), true),
				Check: func(*terraform.State) error {
					puts := requestsTo(srv.recorded(), "PUT", c.path)
					if len(puts) == 0 {
						return errors.New("no write reached the server")
					}
					last := puts[len(puts)-1].Header
					if last.Get("Paprika-Managed-Adopt") != "true" || last.Get("Paprika-Managed-By") != "terraform" {
						return fmt.Errorf("the adopting write headers are wrong: %v", last)
					}
					return nil
				},
			},
		},
	})
}

// dashboardDocumentConfig is the document form of the dashboard with the given adopt setting.
func dashboardDocumentConfig(endpoint string, adopt bool) string {
	return dashboardConfig(endpoint, ownSource, checkoutJSON, adopt)
}

// typedAdoptConfig is the typed form of the dashboard with the given adopt setting.
func typedAdoptConfig(endpoint string, adopt bool) string {
	return typedConfig(endpoint, strings.Replace(typedExample, "  refresh_interval = 30\n",
		fmt.Sprintf("  refresh_interval = 30\n  adopt            = %t\n", adopt), 1))
}

// savedQueryAdoptConfig is the saved query with the given adopt setting.
func savedQueryAdoptConfig(endpoint string, adopt bool) string {
	return providerBlock(endpoint, ownSource) + fmt.Sprintf(`
resource "paprika_insights_saved_query" "errors" {
  document = %q
  adopt    = %t
}
`, savedQueryJSON, adopt)
}

// TestDashboardReleasedIsPlannedForUpdate: a dashboard whose managed record was dropped, with its document unchanged.
func TestDashboardReleasedIsPlannedForUpdate(t *testing.T) {
	runOwnershipCase(t, ownershipCase{
		address: checkoutAddress,
		path:    "/api/insights/dashboards/checkout-health",
		config:  dashboardDocumentConfig,
		change: func(srv *fakeServer) {
			srv.releaseOwner(dashboardKind, "checkout-health")
		},
		refusal: regexp.MustCompile(`exists and is not managed;\s+adopt\s+it\s+to\s+take\s+it\s+over\.\s+Set\s+adopt\s+=\s+true\s+on\s+this\s+resource\s+to\s+take\s+it\s+over\.`),
	})
}

// TestDashboardTakenOverByCLIIsPlannedForUpdate: another manager takes the dashboard over.
func TestDashboardTakenOverByCLIIsPlannedForUpdate(t *testing.T) {
	runOwnershipCase(t, ownershipCase{
		address: checkoutAddress,
		path:    "/api/insights/dashboards/checkout-health",
		config:  dashboardDocumentConfig,
		change: func(srv *fakeServer) {
			srv.setOwner(dashboardKind, "checkout-health", fakeOwnership{Manager: "cli", Source: "other/repo", AppliedAt: "2026-12-01T00:00:00Z"})
		},
		refusal: regexp.MustCompile(`managed by cli from other/repo;\s+adopt\s+it\s+to\s+take\s+it\s+over\.\s+Set\s+adopt\s+=\s+true\s+on\s+this\s+resource`),
	})
}

// TestDashboardOtherSourceIsPlannedForUpdate: the manager is terraform, but the source is another one.
func TestDashboardOtherSourceIsPlannedForUpdate(t *testing.T) {
	runOwnershipCase(t, ownershipCase{
		address: checkoutAddress,
		path:    "/api/insights/dashboards/checkout-health",
		config:  dashboardDocumentConfig,
		change: func(srv *fakeServer) {
			srv.setOwner(dashboardKind, "checkout-health", fakeOwnership{Manager: "terraform", Source: "github.com/other/dashboards", AppliedAt: "2026-12-01T00:00:00Z"})
		},
		refusal: regexp.MustCompile(`managed by terraform from github\.com/other/dashboards;\s+adopt\s+it\s+to\s+take\s+it\s+over\.\s+Set\s+adopt\s+=\s+true`),
	})
}

// TestTypedDashboardReleasedIsPlannedForUpdate: the released case in the typed form.
func TestTypedDashboardReleasedIsPlannedForUpdate(t *testing.T) {
	runOwnershipCase(t, ownershipCase{
		address: typedAddress,
		path:    "/api/insights/dashboards/checkout-health",
		config:  typedAdoptConfig,
		change: func(srv *fakeServer) {
			srv.releaseOwner(dashboardKind, "checkout-health")
		},
		refusal: regexp.MustCompile(`exists and is not managed;\s+adopt\s+it\s+to\s+take\s+it\s+over\.\s+Set\s+adopt\s+=\s+true\s+on\s+this\s+resource`),
	})
}

// TestSavedQueryReleasedIsPlannedForUpdate: the released case for a saved query.
func TestSavedQueryReleasedIsPlannedForUpdate(t *testing.T) {
	runOwnershipCase(t, ownershipCase{
		address: savedQueryAddr,
		path:    savedPath,
		config:  savedQueryAdoptConfig,
		change: func(srv *fakeServer) {
			srv.releaseOwner(savedKind, "errors-5m")
		},
		refusal: regexp.MustCompile(`exists and is not managed;\s+adopt\s+it\s+to\s+take\s+it\s+over\.\s+Set\s+adopt\s+=\s+true\s+on\s+this\s+resource`),
	})
}

// TestOwnedDashboardPlansNothingAfterApply: a normal apply, then a plan, stays empty; managed_at is this configuration's.
func TestOwnedDashboardPlansNothingAfterApply(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: dashboardDocumentConfig(srv.URL(), false),
				Check:  resource.TestCheckResourceAttrSet(checkoutAddress, "managed_at"),
			},
			{
				Config: dashboardDocumentConfig(srv.URL(), false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
