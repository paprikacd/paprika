package insights

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// signalsReferencePath is the metric reference that the starters' queries must
// use. internal/metrics checks that reference against the Go definitions.
const signalsReferencePath = "../../.agents/skills/paprika-dashboard-design/references/paprika-signals.md"

var (
	signalMetricName = regexp.MustCompile(`paprika_[a-z0-9_]+`)
	matcherBlock     = regexp.MustCompile(`\{([^{}]*)\}`)
	matcherLabel     = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)\s*(?:=~|!~|!=|=)`)
	byClause         = regexp.MustCompile(`\bby\s*\(([^)]*)\)`)
	backtickLabel    = regexp.MustCompile("`([a-z_]+)`")
)

type signalMetric struct {
	kind   string
	labels []string
}

func readStarters(t *testing.T) []Starter {
	t.Helper()
	starters, err := Starters()
	if err != nil {
		t.Fatalf("Starters() failed: %v", err)
	}
	if len(starters) == 0 {
		t.Fatal("no starter dashboards are embedded")
	}
	return starters
}

// readSignals parses the metric reference table. Only the first five cells of a
// row are read, so a pipe inside a later cell cannot shift the columns that matter.
func readSignals(t *testing.T) map[string]signalMetric {
	t.Helper()
	data, err := os.ReadFile(signalsReferencePath)
	if err != nil {
		t.Fatalf("read metric reference: %v", err)
	}
	// Worker bridge instruments are defined in Python and verified by the OTLP export test.
	workerSignals, err := os.ReadFile("../../docs/guides/provider-worker-observability.md")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, workerSignals...)
	signals := map[string]signalMetric{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 6 {
			continue
		}
		name := strings.Trim(strings.TrimSpace(cells[1]), "`")
		var labels []string
		for _, match := range backtickLabel.FindAllStringSubmatch(cells[4], -1) {
			labels = append(labels, match[1])
		}
		signals[name] = signalMetric{kind: strings.TrimSpace(cells[3]), labels: labels}
	}
	return signals
}

func TestStartersValidateAndLintClean(t *testing.T) {
	for _, starter := range readStarters(t) {
		t.Run(starter.ID, func(t *testing.T) {
			var head struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(starter.Document, &head); err != nil {
				t.Fatalf("starter is not a JSON object: %v", err)
			}
			if head.ID != starter.ID {
				t.Fatalf("document id %q must match its file name %q", head.ID, starter.ID)
			}
			if err := validateDashboard(starter.ID, starter.Document); err != nil {
				t.Fatalf("schema validation failed: %v", err)
			}
			for _, finding := range CheckDocument(starter.Document) {
				t.Errorf("%s %s at %s: %s", finding.GetSeverity(), finding.GetRuleId(), finding.GetPointer(), finding.GetMessage())
			}
		})
	}
}

// TestStarterMetricsMatchTheSignalsReference checks every paprika_* name a starter
// queries against the metric reference: the name exists and is not marked as never
// recorded, counters are read through rate or increase, and each label a query
// names belongs to a metric the query uses. Queries that name no paprika_* metric
// are checked by TestStarterDescriptionsNameTheirMetrics.
func TestStarterMetricsMatchTheSignalsReference(t *testing.T) {
	signals := readSignals(t)
	if len(signals) == 0 {
		t.Fatal("the metric reference has no rows")
	}
	for _, starter := range readStarters(t) {
		var document struct {
			Widgets []struct {
				ID    string `json:"id"`
				Query string `json:"query"`
			} `json:"widgets"`
		}
		if err := json.Unmarshal(starter.Document, &document); err != nil {
			t.Fatalf("%s: %v", starter.ID, err)
		}
		for _, widget := range document.Widgets {
			if widget.Query == "" {
				continue
			}
			names := signalMetricName.FindAllString(widget.Query, -1)
			// A query over common exporter metrics names no paprika_* metric. Those
			// are covered by TestStarterDescriptionsNameTheirMetrics instead.
			if len(names) == 0 {
				continue
			}
			// Prometheus attaches job to the scrape target, independently of instrument labels.
			allowed := []string{"job"}
			for _, name := range names {
				// A histogram's _bucket series is the reference row of its base name.
				signal, ok := signals[strings.TrimSuffix(name, "_bucket")]
				if !ok {
					t.Errorf("%s/%s: %s is not in the metric reference", starter.ID, widget.ID, name)
					continue
				}
				allowed = append(allowed, signal.labels...)
				// Every histogram bucket series carries le, which the reference does not list.
				if signal.kind == "Histogram" {
					allowed = append(allowed, "le")
				}
				if signal.kind == "Counter" && !regexp.MustCompile(`(?:rate|increase)\(\s*`+regexp.QuoteMeta(name)+`[\[{]`).MatchString(widget.Query) {
					t.Errorf("%s/%s: counter %s must be read through rate() or increase()", starter.ID, widget.ID, name)
				}
			}
			for _, block := range matcherBlock.FindAllStringSubmatch(widget.Query, -1) {
				for _, match := range matcherLabel.FindAllStringSubmatch(block[1], -1) {
					checkLabel(t, starter.ID, widget.ID, match[1], allowed)
				}
			}
			for _, clause := range byClause.FindAllStringSubmatch(widget.Query, -1) {
				for _, label := range strings.Split(clause[1], ",") {
					checkLabel(t, starter.ID, widget.ID, strings.TrimSpace(label), allowed)
				}
			}
		}
	}
}

// starterSelector matches a metric name written as a selector or range: name{...}
// or name[...]. A label name, a function name or a number never matches.
var starterSelector = regexp.MustCompile(`([a-zA-Z_:][a-zA-Z0-9_:]*)\s*[{\[]`)

// TestStarterDescriptionsNameTheirMetrics checks that every common-exporter metric a
// starter queries is named in the starter's description, so a viewer can see which
// exporter the dashboard assumes. The paprika_* metrics are exempt because the
// reference test already ties them to the signal definitions.
func TestStarterDescriptionsNameTheirMetrics(t *testing.T) {
	for _, starter := range readStarters(t) {
		var document struct {
			Description string `json:"description"`
			Widgets     []struct {
				ID    string `json:"id"`
				Query string `json:"query"`
			} `json:"widgets"`
		}
		if err := json.Unmarshal(starter.Document, &document); err != nil {
			t.Fatalf("%s: %v", starter.ID, err)
		}
		for _, widget := range document.Widgets {
			for _, match := range starterSelector.FindAllStringSubmatch(widget.Query, -1) {
				name := match[1]
				if strings.HasPrefix(name, "paprika_") {
					continue
				}
				if !strings.Contains(document.Description, name) {
					t.Errorf("%s/%s: the description does not name the assumed metric %s", starter.ID, widget.ID, name)
				}
			}
		}
	}
}

func checkLabel(t *testing.T, starterID, widgetID, label string, allowed []string) {
	t.Helper()
	if label == "" {
		return
	}
	if !slices.Contains(allowed, label) {
		t.Errorf("%s/%s: label %q is not a label of any metric the query uses", starterID, widgetID, label)
	}
}

// TestStarterQueriesInterpolateWithTheirDefaults checks that every widget query of a
// starter resolves with its variables' defaults, the way the query endpoint resolves
// it, so a starter shows data the moment it is imported.
func TestStarterQueriesInterpolateWithTheirDefaults(t *testing.T) {
	for _, starter := range readStarters(t) {
		var document struct {
			Variables []struct {
				Name         string `json:"name"`
				DefaultValue string `json:"defaultValue"`
			} `json:"variables"`
			Widgets []struct {
				ID    string `json:"id"`
				Query string `json:"query"`
			} `json:"widgets"`
		}
		if err := json.Unmarshal(starter.Document, &document); err != nil {
			t.Fatalf("%s: %v", starter.ID, err)
		}
		types := map[string]string{}
		values := map[string]any{}
		for _, variable := range document.Variables {
			types[variable.Name] = "string"
			values[variable.Name] = variable.DefaultValue
		}
		for _, widget := range document.Widgets {
			if widget.Query == "" {
				continue
			}
			if _, err := interpolateDashboardLiterals(widget.Query, types, values); err != nil {
				t.Errorf("%s/%s: the query does not resolve with its defaults: %v", starter.ID, widget.ID, err)
			}
		}
	}
}

// TestStarterCoverageIsLimitedToNamespaceCapacity checks which starters claim applications. Only
// namespace-capacity covers every application, through its namespace variable: its metrics carry the namespace label and
// nothing else. The other starters assume the application name is a service label, which is not general, so they
// declare no covers and do not appear on application pages.
func TestStarterCoverageIsLimitedToNamespaceCapacity(t *testing.T) {
	var covering []string
	for _, starter := range readStarters(t) {
		var head struct {
			Covers json.RawMessage `json:"covers"`
		}
		if err := json.Unmarshal(starter.Document, &head); err != nil {
			t.Fatalf("%s: %v", starter.ID, err)
		}
		if len(head.Covers) == 0 {
			continue
		}
		covering = append(covering, starter.ID)
		if starter.ID != "namespace-capacity" {
			t.Errorf("%s declares covers; only namespace-capacity may, because its labels do not assume an application name", starter.ID)
		}
	}
	if !slices.Equal(covering, []string{"namespace-capacity"}) {
		t.Fatalf("covering starters = %v, want [namespace-capacity]", covering)
	}
}
