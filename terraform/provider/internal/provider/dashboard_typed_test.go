package provider

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const typedAddress = "paprika_insights_dashboard.checkout"

// typedExample is the example of the plan, in the typed form. options is a JSON value written with jsonencode().
const typedExample = `
resource "paprika_insights_dashboard" "checkout" {
  dashboard_id     = "checkout-health"
  title            = "Checkout health"
  time_range       = "6h"
  refresh_interval = 30

  widget {
    id       = "requests"
    title    = "Request rate"
    type     = "stat"
    provider = "prom-main"
    query    = "sum(rate(http_requests_total[5m]))"
    unit     = "req/s"
    options  = jsonencode({ decimals = 1, showSparkline = true })
    layout   = { x = 0, y = 0, w = 6, h = 2 }
  }
}
`

// typedExpected is the document the example writes, as the server stores it.
const typedExpected = `{"schemaVersion":1,"id":"checkout-health","title":"Checkout health","timeRange":"6h","refreshInterval":30,"widgets":[{"id":"requests","title":"Request rate","type":"stat","providerId":"prom-main","query":"sum(rate(http_requests_total[5m]))","unit":"req/s","options":{"decimals":1,"showSparkline":true},"layout":{"x":0,"y":0,"w":6,"h":2}}]}`

// typedConfig is the provider block and the given resource text.
func typedConfig(endpoint, resourceText string) string {
	return providerBlock(endpoint, ownSource) + resourceText
}

// storedMatches checks that the stored document equals want as JSON values.
func storedMatches(srv *fakeServer, want string) error {
	stored := srv.document(dashboardKind, "checkout-health")
	if stored == nil {
		return errors.New("the dashboard is not stored")
	}
	got, _, err := canonicalText(string(stored))
	if err != nil {
		return err
	}
	wantCanonical, _, err := canonicalText(want)
	if err != nil {
		return err
	}
	if got != wantCanonical {
		return fmt.Errorf("stored document\n got: %s\nwant: %s", got, wantCanonical)
	}
	return nil
}

func TestTypedDashboardAppliesAndPlansNothingAfter(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	config := typedConfig(srv.URL(), typedExample)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(*terraform.State) error {
					return storedMatches(srv, typedExpected)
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
}

func TestTypedFormattingInsideJSONPlansNothing(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)

	// The same options value, written with other spacing, key order and 30.0.
	reformatted := strings.Replace(typedExample,
		`options  = jsonencode({ decimals = 1, showSparkline = true })`,
		`options  = "{\"showSparkline\": true,   \"decimals\": 1.0}"`, 1)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{Config: typedConfig(srv.URL(), typedExample)},
			{
				Config: typedConfig(srv.URL(), reformatted),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: func(*terraform.State) error {
					if n := len(requestsTo(srv.recorded(), "PUT", "/api/insights/dashboards/checkout-health")); n != 1 {
						return fmt.Errorf("a formatting-only change inside a JSON value wrote to the server: %d PUTs", n)
					}
					return nil
				},
			},
		},
	})
}

func TestTypedDriftShowsAsUpdate(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{Config: typedConfig(srv.URL(), typedExample)},
			{
				PreConfig: func() {
					srv.setDocument(dashboardKind, "checkout-health",
						`{"schemaVersion":1,"id":"checkout-health","title":"Edited in console","widgets":[]}`)
				},
				Config: typedConfig(srv.URL(), typedExample),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(typedAddress, plancheck.ResourceActionUpdate)},
				},
				Check: func(*terraform.State) error {
					return storedMatches(srv, typedExpected)
				},
			},
		},
	})
}

func TestTypedInvalidJSONIsRefusedAtPlan(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	bad := strings.Replace(typedExample, `options  = jsonencode({ decimals = 1, showSparkline = true })`,
		`options  = "{not json"`, 1)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      typedConfig(srv.URL(), bad),
			ExpectError: regexp.MustCompile(`widget "requests": options is not valid JSON`),
		}},
	})
}

func TestTypedExtraClashIsRefusedAtPlan(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	clash := strings.Replace(typedExample, `layout   = { x = 0, y = 0, w = 6, h = 2 }`,
		`layout   = { x = 0, y = 0, w = 6, h = 2 }
    extra    = jsonencode({ unit = "ms" })`, 1)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      typedConfig(srv.URL(), clash),
			ExpectError: regexp.MustCompile(`sets "unit"`),
		}},
	})
}

func TestTypedDocumentWithTypedFormIsRefused(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	both := providerBlock(srv.URL(), ownSource) + `
resource "paprika_insights_dashboard" "checkout" {
  document     = "{\"schemaVersion\":1,\"id\":\"checkout-health\"}"
  dashboard_id = "checkout-health"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      both,
			ExpectError: regexp.MustCompile(`Both document and the typed form are set`),
		}},
	})
}

func TestTypedUnsetFreeFormAttributeWritesNoKey(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	noOptions := strings.Replace(typedExample, `    options  = jsonencode({ decimals = 1, showSparkline = true })
`, "", 1)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config: typedConfig(srv.URL(), noOptions),
			Check: func(*terraform.State) error {
				stored := string(srv.document(dashboardKind, "checkout-health"))
				if strings.Contains(stored, `"options"`) {
					return fmt.Errorf("an unset options attribute wrote a key: %s", stored)
				}
				return nil
			},
		}},
	})
}

func TestTypedExtraSurvivesAndTypedValuesRoundTrip(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	withExtra := strings.Replace(typedExample, `layout   = { x = 0, y = 0, w = 6, h = 2 }`,
		`layout   = { x = 0, y = 0, w = 6, h = 2 }
    extra    = jsonencode({ thresholds = { warn = 5, crit = 10 } })`, 1)
	want := strings.Replace(typedExpected, `"layout":{"x":0,"y":0,"w":6,"h":2}}`,
		`"layout":{"x":0,"y":0,"w":6,"h":2},"thresholds":{"warn":5,"crit":10}}`, 1)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: typedConfig(srv.URL(), withExtra),
				Check: func(*terraform.State) error {
					return storedMatches(srv, want)
				},
			},
			{
				Config: typedConfig(srv.URL(), withExtra),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestTypedImportFillsTheDocument(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	srv.setDocument(dashboardKind, "checkout-health", typedExpected)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				ResourceName:  typedAddress,
				ImportState:   true,
				ImportStateId: "checkout-health",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("want one imported resource, got %d", len(states))
					}
					if !strings.Contains(states[0].Attributes["document"], `"Checkout health"`) {
						return fmt.Errorf("import did not fill document: %s", states[0].Attributes["document"])
					}
					return nil
				},
				Config: typedConfig(srv.URL(), typedExample),
			},
		},
	})
}

// TestTypedEveryAttributeMapsToItsKey applies one resource that sets every typed attribute, and checks the stored
// document holds each value under its key.
func TestTypedEveryAttributeMapsToItsKey(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	config := typedConfig(srv.URL(), `
resource "paprika_insights_dashboard" "checkout" {
  dashboard_id      = "checkout-health"
  title             = "Checkout health"
  description       = "Checkout, end to end"
  folder            = "payments"
  time_range        = "6h"
  time_zone         = "Australia/Sydney"
  refresh_interval  = 30
  custom_time_range = jsonencode({ from = "now-6h" })
  variables         = jsonencode([{ name = "env", default = "prod" }])
  annotation_source = jsonencode({ kind = "deploys" })
  covers            = jsonencode([])
  extra             = jsonencode({ owner = "payments-team" })

  widget {
    id            = "requests"
    title         = "Request rate"
    type          = "table"
    provider      = "prom-main"
    query         = "sum(rate(http_requests_total[5m]))"
    unit          = "req/s"
    description   = "All requests"
    plugin_id     = "plug.stat"
    data_kind     = "metrics"
    query_ref     = jsonencode({ id = "saved-requests" })
    options       = jsonencode({ decimals = 1 })
    config        = jsonencode({ threshold = 5 })
    drilldowns    = jsonencode([])
    selection_bindings = jsonencode([{ from = "env" }])
    layout        = { x = 0, y = 0, w = 6, h = 2 }
  }
}
`)
	want := `{"schemaVersion":1,"id":"checkout-health","title":"Checkout health","description":"Checkout, end to end","folder":"payments","timeRange":"6h","timeZone":"Australia/Sydney","refreshInterval":30,"customTimeRange":{"from":"now-6h"},"variables":[{"name":"env","default":"prod"}],"annotationSource":{"kind":"deploys"},"covers":[],"owner":"payments-team","widgets":[{"id":"requests","title":"Request rate","type":"table","providerId":"prom-main","query":"sum(rate(http_requests_total[5m]))","unit":"req/s","description":"All requests","pluginId":"plug.stat","dataKind":"metrics","queryRef":{"id":"saved-requests"},"options":{"decimals":1},"config":{"threshold":5},"drilldowns":[],"selectionBindings":[{"from":"env"}],"layout":{"x":0,"y":0,"w":6,"h":2}}]}`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config: config,
			Check: func(*terraform.State) error {
				return storedMatches(srv, want)
			},
		}},
	})
}

// TestTypedExtraClashIsCaughtWhileAnotherValueIsUnknown: the clash is refused at plan time even when another value of
// the resource, here the title, is not known until apply.
func TestTypedExtraClashIsCaughtWhileAnotherValueIsUnknown(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	config := typedConfig(srv.URL(), `
resource "terraform_data" "source" {
  input = "Checkout health"
}

resource "paprika_insights_dashboard" "checkout" {
  dashboard_id = "checkout-health"
  title        = terraform_data.source.output

  widget {
    id       = "requests"
    type     = "stat"
    provider = "prom-main"
    query    = "sum(rate(http_requests_total[5m]))"
    layout   = { x = 0, y = 0, w = 6, h = 2 }
    extra    = jsonencode({ description = "x" })
  }
}
`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      config,
			ExpectError: regexp.MustCompile(`sets "description"`),
		}},
	})
}

// TestTypedIDIsPlannedWhileTheRestIsUnknown: id is planned as dashboard_id even when the title waits for apply.
func TestTypedIDIsPlannedWhileTheRestIsUnknown(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	config := typedConfig(srv.URL(), `
resource "terraform_data" "source" {
  input = "Checkout health"
}

resource "paprika_insights_dashboard" "checkout" {
  dashboard_id = "checkout-health"
  title        = terraform_data.source.output
}
`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config: config,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue(typedAddress, tfjsonpath.New("id"), knownvalue.StringExact("checkout-health")),
				},
			},
		}},
	})
}

// TestTypedFormKeepsDocumentNull: the typed form writes no document attribute; document_json is the whole view.
func TestTypedFormKeepsDocumentNull(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config: typedConfig(srv.URL(), typedExample),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(typedAddress, "document"),
				resource.TestCheckResourceAttrSet(typedAddress, "document_json"),
			),
		}},
	})
}

// TestDashboardRefusalSuggestsAdopt: a refusal that asks for adopt also says how to adopt on this resource.
func TestDashboardRefusalSuggestsAdopt(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	srv.setDocument(dashboardKind, "checkout-health", checkoutJSON)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      dashboardConfig(srv.URL(), ownSource, checkoutRenamed, false),
			ExpectError: regexp.MustCompile(`Set adopt`),
		}},
	})
}
