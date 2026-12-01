package provider

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	savedQueryJSON = `{"schemaVersion":1,"id":"errors-5m","providerId":"prom-main","kind":"metrics","query":"sum(rate(errors_total[5m]))"}`
	savedQueryYAML = "schemaVersion: 1\nid: errors-5m\nproviderId: prom-main\nkind: metrics\nquery: sum(rate(errors_total[5m]))\n"
	savedQueryNew  = `{"schemaVersion":1,"id":"errors-5m","providerId":"prom-main","kind":"metrics","query":"sum(rate(errors_total[1m]))"}`
	savedQueryAddr = "paprika_insights_saved_query.errors"
	savedPath      = "/api/insights/saved-queries/errors-5m"
	savedKind      = "saved-queries"
)

func savedQueryConfig(endpoint, document string) string {
	return providerBlock(endpoint, ownSource) + fmt.Sprintf(`
resource "paprika_insights_saved_query" "errors" {
  document = %q
}
`, document)
}

func TestSavedQueryLifecycle(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if srv.document(savedKind, "errors-5m") != nil {
				return errors.New("the saved query still exists after destroy")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: savedQueryConfig(srv.URL(), savedQueryJSON),
				Check: func(*terraform.State) error {
					puts := requestsTo(srv.recorded(), "PUT", savedPath)
					if len(puts) != 1 || puts[0].Header.Get("If-None-Match") != "*" {
						return fmt.Errorf("create did not send If-None-Match: *: %v", puts)
					}
					if puts[0].Header.Get("Paprika-Managed-By") != "terraform" {
						return errors.New("create did not name terraform as manager")
					}
					return nil
				},
			},
			{
				// The YAML form of the same query plans nothing.
				Config: savedQueryConfig(srv.URL(), savedQueryYAML),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: savedQueryConfig(srv.URL(), savedQueryNew),
				Check: func(*terraform.State) error {
					puts := requestsTo(srv.recorded(), "PUT", savedPath)
					if len(puts) != 2 || puts[1].Header.Get("If-Match") == "" {
						return errors.New("update did not name the stored ETag")
					}
					return nil
				},
			},
			{
				ResourceName:            savedQueryAddr,
				ImportState:             true,
				ImportStateId:           "errors-5m",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"document"},
				Config:                  savedQueryConfig(srv.URL(), savedQueryNew),
			},
		},
	})
	if n := len(requestsTo(srv.recorded(), "DELETE", savedPath)); n != 1 {
		t.Fatalf("want one DELETE at the end, got %d", n)
	}
}

func TestSavedQueryDriftShowsAsUpdate(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{Config: savedQueryConfig(srv.URL(), savedQueryJSON)},
			{
				PreConfig: func() {
					srv.setDocument(savedKind, "errors-5m", `{"schemaVersion":1,"id":"errors-5m","providerId":"prom-main","kind":"metrics","query":"up"}`)
				},
				Config: savedQueryConfig(srv.URL(), savedQueryJSON),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(savedQueryAddr, plancheck.ResourceActionUpdate)},
				},
			},
		},
	})
}
