package observabilitygateway

import (
	"encoding/json"

	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

type dashboardTextSample struct {
	Timestamp float64 `json:"timestamp"`
	Value     float64 `json:"value"`
}

type dashboardTextSeries struct {
	Index                 int                  `json:"index"`
	Name                  string               `json:"name"`
	Labels                map[string]string    `json:"labels"`
	Last                  *dashboardTextSample `json:"last"`
	Mean                  *float64             `json:"mean"`
	TailMissing           bool                 `json:"tailMissing"`
	DuplicateObservations int                  `json:"duplicateObservations"`
}

type dashboardTextSignal struct {
	ID                 string                `json:"id"`
	Kind               string                `json:"kind"`
	ProviderID         string                `json:"providerId"`
	StepSeconds        *float64              `json:"stepSeconds"`
	State              string                `json:"state"`
	Error              *dashboardTextError   `json:"error"`
	PrimarySeries      *int                  `json:"primarySeries"`
	Series             []dashboardTextSeries `json:"series"`
	Records            *dashboardTextRecords `json:"records"`
	Truncated          bool                  `json:"truncated"`
	ProviderTruncated  bool                  `json:"providerTruncated"`
	ProviderTruncation string                `json:"providerTruncation"`
	SeriesTruncated    bool                  `json:"seriesTruncated"`
	SeriesReturned     *int                  `json:"seriesReturned"`
	SeriesOmitted      *int                  `json:"seriesOmitted"`
	Traces             *dashboardTextTraces  `json:"traces"`
}

type dashboardTextTraces struct {
	Returned          int            `json:"returned"`
	StatusCounts      map[string]int `json:"statusCounts"`
	ExamplesTruncated bool           `json:"examplesTruncated"`
	MetadataTruncated bool           `json:"metadataTruncated"`
	Examples          []struct {
		TraceID       string   `json:"traceId"`
		Service       string   `json:"service"`
		Operation     string   `json:"operation"`
		Status        string   `json:"status"`
		DurationMs    *float64 `json:"durationMs"`
		StartTime     *float64 `json:"startTime"`
		InvalidFields bool     `json:"invalidFields"`
	} `json:"examples"`
}

type dashboardTextError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type dashboardTextRecords struct {
	Returned          int  `json:"returned"`
	RowsTruncated     bool `json:"rowsTruncated"`
	ColumnsOmitted    int  `json:"columnsOmitted"`
	MetadataTruncated bool `json:"metadataTruncated"`
	Columns           []struct {
		Key  string `json:"key"`
		Unit string `json:"unit"`
	} `json:"columns"`
	Rows [][]json.RawMessage `json:"rows"`
}

type dashboardTextWidget struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Type     string `json:"type"`
	PluginID string `json:"pluginId"`
	Unit     string `json:"unit"`
	// Decimals is the widget's decimal places; nil means Auto (three significant figures for a value with a unit, six otherwise).
	Decimals           *int                `json:"decimals"`
	SignalID           string              `json:"signalId"`
	AnnotationSignalID string              `json:"annotationSignalId"`
	Error              *dashboardTextError `json:"error"`
	AnnotationError    *dashboardTextError `json:"annotationError"`
	Freshness          *struct {
		State            string   `json:"state"`
		ThresholdSeconds *int     `json:"thresholdSeconds"`
		AgeSeconds       *float64 `json:"ageSeconds"`
	} `json:"freshness"`
	Threshold  *dashboardTextThreshold    `json:"threshold"`
	BandSeries *dashboardTextBandSeries   `json:"bandSeries"`
	Ranking    *dashboardTextRanking      `json:"ranking"`
	Comparison *dashboardTextComparison   `json:"comparison"`
	Baseline   *dashboardTextBaseline     `json:"baseline"`
	Sample     *dashboardTextWidgetSample `json:"sample"`
	Attention  string                     `json:"attention"`
	Breaches   *dashboardTextBreaches     `json:"breaches"`
	SLO        *dashboardTextSLO          `json:"slo"`
}

// dashboardTextSLOCounts is how many groups sit in each objective state.
type dashboardTextSLOCounts struct {
	Meeting   int `json:"meeting"`
	AtRisk    int `json:"at_risk"` //nolint:tagliatelle // The state name is at_risk on the wire, as in the insights package.
	Breaching int `json:"breaching"`
	Unknown   int `json:"unknown"`
}

// dashboardTextSLO is an slo-summary widget's objective reading: its state, the counts and the listed groups.
type dashboardTextSLO struct {
	State     string                 `json:"state"`
	Objective float64                `json:"objective"`
	Period    string                 `json:"period"`
	Reasons   []string               `json:"reasons"`
	Counts    dashboardTextSLOCounts `json:"counts"`
	Groups    []struct {
		Labels          map[string]string `json:"labels"`
		State           string            `json:"state"`
		Reasons         []string          `json:"reasons"`
		Availability    *float64          `json:"availability"`
		BudgetRemaining *float64          `json:"budgetRemaining"`
	} `json:"groups"`
	GroupsOmitted int `json:"groupsOmitted"`
}

// dashboardTextRanking is a ranked record-table's ranking, as the text synopsis reads it.
type dashboardTextRanking struct {
	Status    string         `json:"status"`
	Value     string         `json:"value"`
	Evaluated int            `json:"evaluated"`
	Counts    map[string]int `json:"counts"`
	Hidden    *struct {
		Rows     int `json:"rows"`
		Critical int `json:"critical"`
		Warning  int `json:"warning"`
	} `json:"hidden"`
	Rows    [][]any `json:"rows"`
	Partial bool    `json:"partial"`
	Reason  string  `json:"reason"`
}

// dashboardTextComparison is a stat's change against its earlier window, as the text synopsis reads it.
type dashboardTextComparison struct {
	State         string   `json:"state"`
	Window        string   `json:"window"`
	OffsetSeconds float64  `json:"offsetSeconds"`
	Delta         *float64 `json:"delta"`
	Percent       *float64 `json:"percent"`
	ChangeUnit    string   `json:"changeUnit"`
	Direction     string   `json:"direction"`
	Assessment    string   `json:"assessment"`
	Reason        string   `json:"reason"`
}

// dashboardTextWidgetSample is the age of a metric widget's latest sample and the limit in effect.
type dashboardTextWidgetSample struct {
	State             string   `json:"state"`
	Basis             string   `json:"basis"`
	StaleAfterSeconds *float64 `json:"staleAfterSeconds"`
	AgeSeconds        *float64 `json:"ageSeconds"`
}

// dashboardTextBandSeries names the series a multi-series band was evaluated over.
type dashboardTextBandSeries struct {
	Evaluated int    `json:"evaluated"`
	Omitted   int    `json:"omitted"`
	Series    *int   `json:"series"`
	Name      string `json:"name"`
}

// dashboardTextThreshold is a configured visual band in the structured output. A matched band names a status, a colour
// or both, so status and color are each optional. Series is set for a multi-series band.
type dashboardTextThreshold struct {
	State    string   `json:"state"`
	Boundary *float64 `json:"boundary"`
	Status   string   `json:"status"`
	Color    string   `json:"color"`
	Label    string   `json:"label"`
}

type dashboardTextBreaches struct {
	SeriesEvaluated  int    `json:"seriesEvaluated"`
	SeriesOmitted    int    `json:"seriesOmitted"`
	IntervalsOmitted int    `json:"intervalsOmitted"`
	LatestLevel      string `json:"latestLevel"`
	Intervals        []struct {
		Series     int     `json:"series"`
		Name       string  `json:"name"`
		Level      string  `json:"level"`
		Start      float64 `json:"start"`
		End        float64 `json:"end"`
		DurationMs float64 `json:"durationMs"`
	} `json:"intervals"`
	Summary []struct {
		Level      string  `json:"level"`
		Intervals  int     `json:"intervals"`
		Samples    int     `json:"samples"`
		DurationMs float64 `json:"durationMs"`
	} `json:"summary"`
}

type dashboardTextAttention struct {
	Basis    string `json:"basis"`
	Widgets  int    `json:"widgets"`
	Checked  int    `json:"checked"`
	Critical int    `json:"critical"`
	Warning  int    `json:"warning"`
	Failed   int    `json:"failed"`
	Stale    int    `json:"stale"`
}

type dashboardTextSummary struct {
	Attention     *dashboardTextAttention `json:"attention"`
	SchemaVersion int                     `json:"schemaVersion"`
	Dashboard     struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		ETag  string `json:"etag"`
		UIURL string `json:"uiUrl"`
	} `json:"dashboard"`
	ObservedAt  string `json:"observedAt"`
	Annotations *struct {
		SavedQueryID string              `json:"savedQueryId"`
		SignalID     string              `json:"signalId"`
		Error        *dashboardTextError `json:"error"`
		WidgetIDs    []string            `json:"widgetIds"`
	} `json:"annotations"`
	Range struct {
		Start       string  `json:"start"`
		End         string  `json:"end"`
		StepSeconds float64 `json:"stepSeconds"`
	} `json:"range"`
	Variables map[string]variablevalue.Value `json:"variables"`
	// VariableDefinitions is each declared variable's label, default and options, as the structured result has them.
	VariableDefinitions []dashboardTextVariable `json:"variableDefinitions"`
	Warnings            []string                `json:"warnings"`
	State               string                  `json:"state"`
	Omitted             []string                `json:"omitted"`
	Widgets             []dashboardTextWidget   `json:"widgets"`
	Signals             []dashboardTextSignal   `json:"signals"`
}

// dashboardTextVariable is one declared variable as the structured result reports it, read for the synopsis.
type dashboardTextVariable struct {
	Name            string               `json:"name"`
	Label           string               `json:"label"`
	DefaultValue    *variablevalue.Value `json:"defaultValue"`
	Options         []string             `json:"options"`
	Source          string               `json:"source"`
	FallbackOptions []string             `json:"fallbackOptions"`
	OptionsOmitted  int                  `json:"optionsOmitted"`
	DetailOmitted   bool                 `json:"detailOmitted"`
	// SourceOptions is the sourced variable's resolution for this call, when the result reports one.
	SourceOptions *dashboardTextSourceOptions `json:"sourceOptions"`
}

// dashboardTextSourceOptions is a sourced variable's resolution as the structured result reports it.
type dashboardTextSourceOptions struct {
	State         string                  `json:"state"`
	Values        []string                `json:"values"`
	ValuesOmitted int                     `json:"valuesOmitted"`
	CurrentValue  string                  `json:"currentValue"`
	NeedsVariable string                  `json:"needsVariable"`
	Error         *dashboardTextSourceErr `json:"error"`
}

type dashboardTextSourceErr struct {
	Code string `json:"code"`
}
