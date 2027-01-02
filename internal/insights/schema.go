package insights

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	insightsschema "github.com/benebsworth/paprika/docs/design/insights"
	"github.com/benebsworth/paprika/internal/insights/guidance"
)

const maxSchemaResponseBytes = 64 << 10

type authoringSchemaResponse struct {
	SchemaVersion int               `json:"schemaVersion"`
	Kind          string            `json:"kind"`
	Schema        json.RawMessage   `json:"schema"`
	Examples      []json.RawMessage `json:"examples"`
	Notes         []string          `json:"notes"`
}

const schemaWidgetExample = `{"id":"request-rate","title":"Request rate","type":"stat","providerId":"metrics-provider-id","query":"sum(rate(http_requests_total{service={{service}}}[5m]))","unit":"req/s","queryRef":{"id":"service-request-rate","bindings":[{"parameter":"service","source":"variable","variable":"service"}]},"options":{"decimals":2,"showSparkline":true,"sparklinePlacement":"side"},"layout":{"x":0,"y":0,"w":4,"h":2}}`

// schemaBoundedStatExample is the bounded-scale stat. Its bar length is the reading (the share of an error budget that remains), so the explicit 0-100 scale and budget thresholds are meaningful. An objective that needs availability, budget and burn from one SLI should use the slo-summary plugin (see slo-burn-rate) instead of hand-built stats. It sits beside the compact stat in both the widget and dashboard examples.
const schemaBoundedStatExample = `{"id":"error-budget-remaining","title":"Error budget remaining","description":"Share of the 30-day downtime allowance for a 99.9% availability objective that is still unused.","type":"stat","providerId":"metrics-provider-id","query":"100 * (1 - (1 - sum(rate(http_requests_total{code!~\"5..\"}[30d])) / sum(rate(http_requests_total[30d]))) / 0.001)","unit":"%","options":{"decimals":1,"showStatBar":true,"min":0,"max":100,"thresholds":[{"value":0,"status":"critical"},{"value":25,"status":"warning"},{"value":50,"status":"ok"}]},"layout":{"x":4,"y":0,"w":4,"h":3}}`
const schemaSavedQueryExample = `{"schemaVersion":1,"id":"service-request-rate","name":"Service request rate","description":"Requests per second for the selected service.","tags":["service","requests"],"metadata":{"signal":"request-rate"},"providerId":"metrics-provider-id","kind":"metrics","query":"sum(rate(http_requests_total{service={{service}}}[5m]))","parameters":[{"name":"service","type":"string","defaultValue":"checkout"}]}`
const schemaDashboardExample = `{"schemaVersion":1,"id":"service-overview","title":"Service overview","timeRange":"1h","refreshInterval":30,"variables":[{"name":"service","label":"Service","defaultValue":"checkout","options":["checkout","payments"]}],"widgets":[` + schemaWidgetExample + `,` + schemaBoundedStatExample + `]}`

// schemaSLOStarterID names the starter served as a dashboard example: the error
// budget and burn-rate room that an agent is most likely to need to rebuild.
const schemaSLOStarterID = "slo-burn-rate"

// schemaRevisionNote tells an agent how dashboard revisions behave before it writes or restores one.
const schemaRevisionNote = "Dashboard revisions: each saved write keeps a revision, and the last 20 per dashboard are retained. list_dashboard_revisions and get_dashboard_revision read them; a revision is a whole saved dashboard. restore_dashboard_revision needs the dashboard's current ETag from get_dashboard in If-Match, saves the stored revision as a new revision, and returns 412 on a stale ETag. Restoring the current content is a no-op. Saved queries are not restored: check driftedSavedQueries in the restore result, which lists saved queries whose ETag differs from the one the revision recorded. create, update and patch_dashboard accept an optional message of at most 200 UTF-16 units, which names the revision."

// schemaStarterNote tells an agent which first-party starters exist and when each
// fits. Starters are fetched through GET /api/starters and GET /api/starters/{id}
// (exposed via MCP as list_starters and get_starter).
const schemaStarterNote = "First-party starter dashboards appear in the Insights template picker and can be read via list_starters and get_starter as reference bundles (saving nothing until you create a dashboard with your own provider IDs and metrics). Starters: service-overview (RED signals for one service: request rate, error ratio with status bands, latency quantiles by role); slo-burn-rate (one slo-summary card for a 99.9% objective over 30 days, with availability, error budget and burn windows, plus 1-hour and 6-hour burn charts with 2x, 14.4x and 6x breach shading; it is also served here as a dashboard example); tracing-alert-correlation (distributed tracing & incident triage combining span error KPIs, distribution-heatmap with Tempo brush, inline trace waterfall with service icons, slo-summary, status-history lanes, and stacked traffic by status); namespace-capacity (CPU, memory, throttling and CPU against requests across one Kubernetes namespace); paprika-control-plane (whether Paprika itself is keeping up); paprika-stream (real-time Paprika Stream engine health: horizon pressure and memory, signal ingest vs admission shedding, Kubernetes/CRD watchers, LRU cache hit ratios, online anomalies, Flight Recorder capsules, Rollout Guardian verdicts and wave breakers). The common-exporter starters name their assumed metrics in their description, and their variables have defaults the user can change on the dashboard."

const schemaRecordWidgetExample = `{"id":"service-records","title":"Service records","type":"plugin","pluginId":"record-table","dataKind":"records","config":{"pageSize":20,"density":"compact","showSearch":false},"providerId":"records-provider-id","query":"SELECT service, requests FROM reporting.service_summary","unit":"","queryRef":{"id":"service-records","bindings":[{"parameter":"service","source":"variable","variable":"service"}]},"layout":{"x":0,"y":2,"w":12,"h":5}}`
const schemaRankedTableExample = `{"id":"ranked-hosts","title":"Hosts needing attention","type":"plugin","pluginId":"record-table","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT host, cpu, health FROM reporting.host_summary\"}","unit":"","config":{"columns":["host","cpu","health"],"density":"compact","showSearch":false,"rank":{"status":"health","value":"cpu","limit":5},"cellStyles":[{"column":"health","display":"status-badge","mappings":[{"value":"Healthy","status":"ok"},{"value":"At risk","status":"critical"}]},{"column":"cpu","display":"bar","min":0,"max":100,"unit":"%"}]},"options":{"thresholds":[{"value":0,"status":"ok"},{"value":80,"status":"critical"}]},"layout":{"x":0,"y":2,"w":6,"h":4}}`
const schemaStyledTableExample = `{"id":"service-capacity","title":"Service capacity","type":"plugin","pluginId":"record-table","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT service, utilization, health FROM reporting.service_summary\"}","unit":"","config":{"columns":["service","utilization","health"],"density":"compact","showSearch":false,"cellStyles":[{"column":"utilization","display":"bar","min":0,"max":100,"unit":"%","barColorMode":"value"},{"column":"health","display":"status-badge","mappings":[{"value":"Healthy","status":"ok"},{"value":"At risk","status":"critical"}]}]},"options":{"thresholds":[{"value":0,"status":"ok","label":"Normal"},{"value":80,"status":"critical","label":"High"}]},"layout":{"x":0,"y":2,"w":6,"h":4}}`
const schemaGroupedTreemapExample = `{"id":"market-composition","title":"Market composition","type":"plugin","pluginId":"record-treemap","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT symbol, sector, market_cap, short_interest FROM reporting.companies\"}","unit":"","config":{"label":"symbol","value":"market_cap","group":"sector","colorField":"short_interest","colorMin":0,"colorMax":20},"options":{"decimals":1,"showTooltip":true},"layout":{"x":6,"y":2,"w":6,"h":4}}`
const schemaRecordQueryExample = `{"schemaVersion":1,"id":"service-records","name":"Service records","providerId":"records-provider-id","kind":"records","query":"{\"sql\":\"SELECT service, requests FROM reporting.service_summary WHERE service=$1\",\"parameters\":[{{service}}]}","parameters":[{"name":"service","type":"string","defaultValue":"checkout"}]}`
const schemaRangeRecordQueryExample = `{"schemaVersion":1,"id":"service-history","name":"Service request history","providerId":"records-provider-id","kind":"records","query":"{\"sql\":\"SELECT observed_at, requests FROM reporting.service_history WHERE service=$1 AND observed_at >= $2 AND observed_at <= $3 ORDER BY observed_at\",\"parameters\":[{{service}},{\"range\":\"start\"},{\"range\":\"end\"}]}","parameters":[{"name":"service","type":"string","defaultValue":"checkout"}]}`
const schemaStackedWidgetExample = `{"id":"namespace-cpu","title":"CPU by namespace","type":"plugin","pluginId":"stacked-timeseries","dataKind":"metrics","providerId":"metrics-provider-id","query":"sum by (namespace) (rate(container_cpu_usage_seconds_total{container!=\"\",container!=\"POD\"}[5m]))","unit":"cores","config":{"display":"area","maxSeries":8,"maxPoints":120,"legendDisplay":"table","legendPosition":"right"},"options":{"decimals":2,"showLegend":true,"showGrid":true,"showTooltip":true},"layout":{"x":0,"y":2,"w":8,"h":4}}`
const schemaGaugeBankExample = `{"id":"node-cpu","title":"CPU by node","type":"plugin","pluginId":"threshold-gauge","dataKind":"metrics","providerId":"metrics-provider-id","query":"100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode=\"idle\"}[5m])))","unit":"%","config":{"display":"radial","seriesMode":"all","columns":3,"maxSeries":6,"showThresholds":false},"options":{"min":0,"max":100,"decimals":1,"showLegend":false,"thresholds":[{"value":0,"status":"ok","label":"Normal"},{"value":70,"status":"warning","label":"Elevated"},{"value":90,"status":"critical","label":"High"}]},"layout":{"x":8,"y":2,"w":4,"h":4}}`
const schemaDistributionExample = `{"id":"request-latency","title":"Request latency distribution","type":"plugin","pluginId":"distribution-heatmap","dataKind":"metrics","providerId":"metrics-provider-id","query":"sum by (le) (rate(http_request_duration_seconds_bucket[5m]))","unit":"s","config":{"bucketLabel":"le","bucketUnit":"s","densityUnit":"observations/s","aggregation":"none","maxBuckets":24,"maxColumns":60},"options":{"decimals":2,"showLegend":true,"showTooltip":true},"layout":{"x":0,"y":6,"w":8,"h":4}}`
const schemaConnectionMapExample = `{"id":"request-locations","title":"Request locations","type":"plugin","pluginId":"connection-map","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT latitude, longitude, location, requests FROM reporting.locations\"}","unit":"requests","config":{"latitude":"latitude","longitude":"longitude","label":"location","value":"requests","maxPoints":120},"options":{"decimals":0,"showTooltip":true},"layout":{"x":8,"y":6,"w":4,"h":4}}`
const schemaPipelineTopologyExample = `{"id":"service-topology","title":"Service call topology","type":"plugin","pluginId":"pipeline-topology","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT source, target, value, status, latency_ms, error_pct, trend FROM reporting.service_topology\"}","unit":"req/s","config":{"source":"source","target":"target","value":"value","status":"status","maxNodes":24,"maxEdges":64},"options":{"pipelineStyle":"flow","decimals":1,"showTooltip":true},"layout":{"x":0,"y":6,"w":6,"h":5}}`
const schemaStatusHistoryExample = `{"id":"service-status-lanes","title":"Service health lanes","type":"plugin","pluginId":"status-history","dataKind":"metrics","providerId":"metrics-provider-id","query":"up{namespace=\"prod\"}","unit":"","config":{"labelField":"service","maxSeries":12,"maxPoints":48,"segmented":true,"showTimeAxis":true},"options":{"thresholds":[{"value":0,"status":"critical","label":"Down"},{"value":1,"status":"ok","label":"Healthy"}]},"layout":{"x":6,"y":6,"w":6,"h":4}}`
const schemaSLOSummaryExample = `{"id":"service-slo","title":"30-day availability objective","type":"plugin","pluginId":"slo-summary","dataKind":"metrics","providerId":"metrics-provider-id","query":"sum(rate(http_requests_total{service=\"checkout\"}[5m]))","unit":"%","config":{"objective":99.9,"period":"30d","total":"http_requests_total{service=\"checkout\"}","bad":"http_requests_total{service=\"checkout\",code=~\"5..\"}","burnAlerts":"multiwindow"},"layout":{"x":8,"y":2,"w":4,"h":4}}`
const schemaScatterQuadrantExample = `{"id":"latency-outliers","title":"Latency vs error outliers","type":"plugin","pluginId":"scatter-quadrant","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT service, p99_ms, error_pct, rps, project FROM reporting.latency_outliers\"}","unit":"","config":{"label":"service","x":"p99_ms","y":"error_pct","size":"rps","group":"project","xSplit":200,"ySplit":2,"quadrantLabels":["Fast + Failing","Critical Outliers","Healthy","Slow + Stable"]},"layout":{"x":0,"y":10,"w":6,"h":4}}`
const schemaLockTreeExample = `{"id":"db-lock-tree","title":"Database lock contention","type":"plugin","pluginId":"lock-tree","dataKind":"records","providerId":"records-provider-id","query":"{\"sql\":\"SELECT id, parent, label, mode, value, detail, table, status FROM reporting.lock_contention\"}","unit":"ms","config":{"id":"id","parent":"parent","label":"label","mode":"mode","value":"value","detail":"detail","table":"table","status":"status","valueLabel":"wait"},"layout":{"x":6,"y":10,"w":6,"h":4}}`

type cachedSchemaBody struct {
	body []byte
	etag string
}

var authoringSchemaCache sync.Map

func loadCachedAuthoringSchema(kind string) (cachedSchemaBody, error) {
	if cached, ok := authoringSchemaCache.Load(kind); ok {
		if entry, valid := cached.(cachedSchemaBody); valid {
			return entry, nil
		}
	}
	schema, err := insightsschema.Document(kind)
	if err != nil {
		return cachedSchemaBody{}, fmt.Errorf("load authoring schema %q: %w", kind, err)
	}
	encoded, err := authoringSchemaBody(kind, schema)
	if err != nil || len(encoded) > maxSchemaResponseBytes {
		return cachedSchemaBody{}, errors.New("authoring schema exceeds its response limit")
	}
	entry := cachedSchemaBody{
		body: encoded,
		etag: etag(encoded),
	}
	authoringSchemaCache.Store(kind, entry)
	return entry, nil
}

func (s *Server) getAuthoringSchema(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	entry, err := loadCachedAuthoringSchema(kind)
	if errors.Is(err, insightsschema.ErrUnknownKind) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authoring schema is unavailable")
		return
	}
	if matchesReadETag(r.Header.Get("If-None-Match"), entry.etag) {
		writeNotModified(w, entry.etag)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", entry.etag)
	w.WriteHeader(http.StatusOK)
	// #nosec G705 -- json.Marshal escapes HTML and the content type is application/json; kind is one of four fixed names.
	if _, err := w.Write(entry.body); err != nil {
		return // A disconnected client cannot receive a replacement response.
	}
}

// pluginBehaviorNotes holds the plugin-specific configuration and semantics notes served under kind=plugin so the
// dashboard, widget and saved_query schema responses stay well within the 64 KiB cap while kind=plugin remains the
// single complete reference for all built-in widget plugins.
var pluginBehaviorNotes = []string{
	"record-table config.showRowNumbers is an optional boolean, default false. It numbers loaded rows in their displayed filtered, sorted and paginated order; the numbers are not source-wide ranks. With rank set, the numbers are ranks among the loaded rows instead, and the header reads Rank.",
	"Built-in records plugins use type=plugin and dataKind=records: record-table config {columns?:string[1..64],pageSize?:5..100,density?:compact|comfortable,showSearch?:boolean,rank?:{status:string,value?:string,order?:descending|ascending,limit?:1..100,rail?:boolean},timeSelection?:{start:string,duration:string,durationUnit:milliseconds|seconds|minutes,paddingSeconds?:0..86400},cellStyles?:[{column:string,display:bar|bar-segments|color-text|color-background|sparkline|status-badge,min?:number,max?:number,unit?:string,segments?:4..60,thresholds?:[{value:number,status?:ok|info|warning|critical|unknown,color?:#RRGGBB,label?:string(0..80)}] (1..12, values strictly ascending)}]}; defaults are 20 rows, comfortable density and search shown. A column's own cellStyles thresholds replace options.thresholds for that column only; they apply to bar, bar-segments, color-text and color-background, and to a sparkline with thresholdColumn, never to status-badge. Compact rows preserve sorting and selection. Time selection requires a timestamp column and positive duration, and changes only the runtime dashboard range on explicit activation. Up to 16 unique result columns may have cell styles; bar and color styles require numbers, while sparkline requires a string. Bar cells require explicit finite min<max; signed scales anchor at zero, filtering never rescales bars, and out-of-scale values retain their exact reading. Without thresholds, color modes use widget.color; backgrounds choose readable text. Nulls remain unknown. Unit may be set for numeric and sparkline styles. A sparkline string contains an ordered JSON array of up to 240 objects {timestamp:ISO-8601,value:number|null}; missing values remain gaps, timestamps must be unique and ordered, and its visible value is the latest observation including null. It uses only the returned row, never another query. Other records plugins: record-list {title:string,body?:string,subtitle?:string,url?:string,status?:string,metric?:string,image?:string,icon?:string,emoji?:string}; record-matrix {x:string,y:string,value:string,min?:number,max?:number}. Config strings name result columns, not expressions.",
	"record-table additionally supports display=status-badge for a string column with optional mappings:[{value:string,status?:ok|info|warning|critical|unknown,color?:#RRGGBB}] (at most 16 unique exact values; each mapping names a status, a colour, or both). A mapping with a status shows a glyph and word chip, and its colour, when set, replaces the glyph mark. A colour-only mapping shows a coloured dot; unmapped and missing values remain neutral. Status badges cannot use units, numeric scales, segments or barColorMode. For bar and bar-segments, optional barColorMode=gradient|value controls whether the track shows threshold bands or uses the observation's threshold color; the default is gradient.",
	"record-table rank {status,value?,order?,limit?,rail?} orders the loaded rows worst first: by status, then by the numeric value column in order (default descending, higher is worse), then by source position. A colour-only band or unmapped value declares no status, and a missing value sorts last. The limit keeps the top rows before paging and the caption line above the table counts what it hid, including critical and warning rows. Ranking runs over the loaded rows only, so a truncated result ranks its loaded part, not the source; order the query for a source-wide top. A header sort overrides the rank until Ranked order is chosen. A ranked table counts its worst declared row toward attention, so adopting rank changes its attention counts, and query_dashboard returns a ranking block over its loaded rows.",
	"A record-table sparkline cellStyle may set thresholdColumn to the name of a numeric result column. The row's value selects a color from the column's own thresholds, or else the widget options.thresholds, for the whole sparkline; it does not color individual historical observations. Missing or non-finite row values and absent thresholds use a neutral color. Omitting thresholdColumn keeps the widget color. The history string itself is unchanged and no additional query runs.",
	"record-treemap config {label:string,value:string,group?:string,colorField?:string,colorMin?:number,colorMax?:number} names returned columns. Positive finite value observations determine tile area; group adds labeled sector or category groups. colorField is an optional numeric column independent of area; set both finite colorMin and colorMax with min<max for a fixed scale, or omit both to use the displayed data range. Missing color observations are shown as unknown, not treated as zero.",
	"Record charts: records-line and records-bar config {x:string,y:string[],group?:string,rightAxis?:string[],annotations?:[{x:string|number,label:string}]}; y contains 1..8 numeric columns and rightAxis is a subset. Metric plugins include pie {donut?:boolean} and status-history {maxSeries?:1..24,maxPoints?:8..120,labelField?:string,showTimeAxis?:boolean,segmented?:boolean}; labelField selects a series label for each lane, showTimeAxis shows the shared range in the dashboard timezone and segmented adds fine boundaries to recorded samples. Selection bindings update dashboard variables from a deliberate click, Enter or Space on a selectable mark (not stat), taking its labels, series name or value; hover and focus do not change filters. Status-history selection needs dataKind=metrics.",
	"Monitor status views use type=plugin and dataKind=metrics. status-grid config {maxSeries?:1..2048} shows each returned series' latest recorded sample, including null as unknown; default maximum is 512. uptime-calendar and uptime-timeline config {maxDays?:7..366,maxSeries?:1..24} group recorded samples by UTC day, defaulting to 90 days and 1 or 8 series respectively. Days containing different threshold states or missing observations are mixed; days without finite observations are unknown. They do not calculate uptime percentages or infer continuous availability. For binary up metrics, default thresholds are critical below 1 and ok from 1; configure options.thresholds for other semantics.",
	"small-multiples uses type=plugin and dataKind=metrics, config {maxSeries?:1..12,columns?:1..6,maxPoints?:8..240}; defaults are 6 series, 3 columns and 120 points. It presents each returned series with a shared time and value domain. Null samples remain gaps, and tooltip selection reports an exact recorded point.",
	"Rich metric plugins (type=plugin, dataKind=metrics): stacked-timeseries config {display?:area|bar} and directional-traffic config {directionLabel?:string,outboundValue?:string} share {maxSeries?:1..12,maxPoints?:12..240,legendDisplay?:compact|table,legendPosition?:bottom|right}, defaulting to 8 series, 120 points and a compact legend below; display defaults to area, directionLabel to direction and outboundValue to outbound. stacked-timeseries input series must be timestamp-aligned additive observations; positive and negative values stack separately, and missing observations leave gaps rather than inventing a complete total. directional-traffic input observations must be nonnegative; series whose direction label equals outboundValue are drawn below zero while inspection retains the original positive value, and the others stay above zero. Label fields use metric label names, not expressions.",
	"Stacked and directional table legends show Current, Mean and Max from all returned valid-timestamp observations before display downsampling. Current is the latest raw observation, including unknown; Mean is the arithmetic mean of finite samples, not a time-weighted average; Max is the maximum finite sample. Statistics never use cumulative stack heights or direction-negated display values. A right legend moves below the plot in widgets narrower than 680px.",
	"distribution-heatmap config {bucketLabel?:string,bucketUnit?:string,densityUnit?:string,group?:{label:string},aggregation?:none|sum,colorScale?:linear|logarithmic,maxBuckets?:1..48,maxColumns?:8..120}; defaults are le, widget unit, observations/s, no group filter, none, linear color, 24 buckets and 60 columns. Logarithmic color spreads positive densities between the smallest and largest values in shown buckets before time sampling, keeping zero separate; it never changes query values. Input must contain cumulative histogram buckets, including numeric bucket boundaries or +Inf. Use query-side rates when densityUnit is per second; this chart only differences adjacent buckets. Multiple histogram groups require exact group labels or explicit sum, and summed groups must have identical boundaries. Group accepts at most 8 exact label matches. Non-monotonic/negative or missing bucket observations remain unknown. Each window's p95 is interpolated in its bucket and needs +Inf; the merged p95 pools bucket counts over complete windows, never averages percentiles, and missing or invalid windows are hatched and left out.",
	"threshold-gauge config {label?:string,display?:linear|segmented|radial,orientation?:horizontal|vertical,segments?:8..60,showThresholds?:boolean,seriesMode?:first|all,columns?:1..12,maxSeries?:1..12,showStatus?:boolean}; defaults are linear, horizontal, 24 segments, threshold labels shown, first series and at most 6 gauges. showStatus defaults to false and, for a horizontal linear or segmented all-series bank, adds the matching threshold label and color beside each reading; a missing observation is Unknown and an unlabeled threshold is Observed. It does not apply to radial, vertical, or single-series gauges. Horizontal bars align label, track and value; vertical bars fill bottom-up. Orientation does not alter radial arcs. All-series banks default to 3 columns for radial, 4 for vertical bars and 1 for horizontal rows; narrow panels wrap. Segmented tracks use a continuous threshold scale when four-pixel cells cannot fit. Use widget options.min/max for the scale, options.thresholds for colored limits, options.decimals for display precision and options.showLegend for shared bank bounds/threshold labels. Each gauge uses its own latest observation, including unknown; hidden series are disclosed. Full labels and exact observations remain accessible when compact labels are ellipsized.",
	"connection-map uses dataKind=records with config {latitude?:string,longitude?:string,label?:string,value?:string,status?:string,showLocations?:boolean,maxPoints?:1..500}; coordinate/label defaults are latitude, longitude, label and maxPoints defaults to 120. Latitude and longitude must be numeric degrees within [-90,90] and [-180,180]; optional value must be numeric. Positions come only from returned coordinates, never inferred from IP addresses. Invalid coordinates and omitted rows are disclosed. Set showLocations=false for a map-only view; exact point inspection remains available and geographic proportions are preserved.",
	"geo-heatmap uses dataKind=records with config {mode?:map|grid,latitude?:string,longitude?:string,label?:string,value?:string,aggregation?:count|sum|mean,radius?:8..36,maxRecords?:1..500,gridColumns?:8..48}. Map mode bins the supplied coordinates; grid mode shows one record per hexagon. Sum and mean require a numeric value field and do not invent missing values. Tooltips report recorded observations; empty locations are unobserved. Selection and tooltip bindings can use only labels shared by all records in a bin and its exact aggregate; no timestamp is fabricated. Use options.tooltipView for a configured detail query or saved-query subwidget.",
	"pipeline-topology uses dataKind=records with config {source?:string,target?:string,value?:string,status?:string,maxNodes?:2..64,maxEdges?:1..200}; defaults are source, target, 32 nodes and 80 edges. Source/target fields name stages; optional value must be numeric. Duplicate source/target pairs aggregate finite values only when every contributing row is finite, otherwise the value is unknown. Cycles remain explicit and limits disclose omitted nodes/edges. Optional record columns latency_ms/p95_ms/duration_ms, error_pct/error_rate/err_pct and trend/sparkline (JSON array of numbers or {timestamp?,value}) enrich node/edge tooltips with KPI strips and mini sparklines.",
	"incident-calendar uses dataKind=records with config {date?:string,value?:string,label?:string,status?:string,aggregation?:count|sum|max,colorMode?:intensity|thresholds,months?:1..6,endDate?:YYYY-MM-DD}; defaults are date, count, intensity colors and 3 months ending at the latest returned date. Dates use UTC and must be valid calendar dates or ISO timestamps; numeric dates are Unix milliseconds. Sum/max require a numeric value field, while count counts observed rows. In thresholds colorMode, options.thresholds color the aggregated daily value; unmapped values remain neutral. Days without observations stay unknown rather than becoming zero. Explicit endDate controls the visible UTC month window.",
	"Analytical record & flow plugins: histogram (records) config {bucket,count,lower?,upper?,baseline?,group?,slaThreshold?,slaLabel?,showQuantiles?,showBaseline?,xLabel?,yLabel?} renders binned distributions with p50/p95/p99 quantile markers and optional baseline/SLA cutoff. box-plot (records) config {category,min,q1,median,q3,max,mean?,outliers?,status?,count?,slaThreshold?,slaLabel?} renders five-number summaries with optional outlier arrays. scatter-quadrant (records) config {label,x,y,size?,color?,group?,xScale?:linear|log,yScale?:linear|log,xLabel?,yLabel?,sizeLabel?,xSplit?,ySplit?,quadrantLabels?:string[4..4]} plots bubble quadrants. lock-tree (records) config {id,parent,label,mode?,value?,detail?,table?,status?,valueLabel?} renders parent-child blocking hierarchies while safely breaking cycles. streamgraph (metrics) config {offset?:silhouette|wiggle|expand,maxSeries?:2..16,labelField?} plots layered time-series flows.",
	"Kubernetes plugins (type=plugin, dataKind=metrics): kubernetes-placement {resource?:cpu|memory,groupBy?:zone|node|namespace|deployment (treemap nesting, default zone),colorBy?:namespace|node|pod|pressure,pressure?:0.5-1,showPods?:bool,maxNodes?:1-64}; kubernetes-resource-bars {groupLabel?:label,labelTheme?:editorial|mono-terminal|badge-pills|high-contrast|accent-ink|compact-muted,maxGroups?:1-16,showLimits?:bool,showValues?:bool,displayMode?:bars|memory-request-ledger,scaleMaxPercent?:100-1000}; kubernetes-throttle-matrix {groupLabel?:label,rows?:6-24,ceiling?:1-100}; kubernetes-resource-trend {showNetwork?,showRequested?,fill?:bool}. Each series needs a signal label with one of cpu-allocatable, memory-allocatable, cpu-request, memory-request, node-ready, cpu-usage, cpu-limit, memory-usage, memory-limit, throttled, periods, network-rx or network-tx; see docs/design/insights/kubernetes-widgets.md.",
}

// authoringSchemaBody is the encoded response for one schema kind, whatever its size. The handler refuses a body over
// maxSchemaResponseBytes, which is also the get_insights_schema read cap in the MCP gateway; a test measures each kind.
func authoringSchemaBody(kind string, schema json.RawMessage) ([]byte, error) {
	response := authoringSchemaResponse{
		SchemaVersion: 1, Kind: kind, Schema: schema,
		Examples: authoringSchemaExamples(kind),
	}
	switch kind {
	case "plugin":
		// The plugin kind is the complete built-in plugin reference: machine-generated config signatures followed by
		// each plugin's behavioral and rendering rules.
		response.Notes = append(pluginSchemaNotes(), pluginBehaviorNotes...)
	case "saved_query":
		response.Notes = []string{
			"Examples are illustrative documents, not live telemetry. Replace metrics-provider-id using list_insights_providers and discover metric and label names before querying.",
			"The service additionally validates semantic rules, references, unique identifiers, typed bindings, query literal boundaries and plugin configuration. JSON Schema alone does not express every runtime check.",
			"Use get_saved_query before editing. Preserve unchanged fields and supply the exact current ETag when updating.",
			"Records examples require a records-capable provider from list_insights_providers. The SQL example needs a PostgreSQL provider with reader access to your reporting view; replace the illustrative table and columns. Bind SQL values with $1 and an unquoted {{service}} in the JSON parameters array, never inside the SQL body.",
			"PostgreSQL does not automatically filter SQL by the selected dashboard range. To use it, include {\"range\":\"start\"} and/or {\"range\":\"end\"} as values in the SQL envelope's parameters array and reference their positional $n placeholders in the SQL. They bind the requested boundaries as UTC timestamps, not interpolated SQL text. SQL comparison operators determine endpoint inclusivity; a missing referenced boundary or reversed range is an error. The service-history saved-query example shows inclusive boundaries with a service parameter.",
		}
	default: // "dashboard", "widget"
		response.Notes = []string{
			"Examples are illustrative documents, not live telemetry. Replace metrics-provider-id using list_insights_providers and discover metric and label names before querying.",
			"The service additionally validates semantic rules, references, unique identifiers, typed bindings, query literal boundaries and plugin configuration. JSON Schema alone does not express every runtime check.",
			"Examples containing queryRef require their corresponding saved_query example first: service-request-rate or service-records. Widget queryRef is authoritative; unavailable references fail without falling back to the required query field. Rich-chart examples without queryRef use explicit illustrative queries; discover the real provider's metrics, labels or records columns before adapting them.",
			"Series colours: options.seriesColorMode?:name|index (default name, also when absent). In name mode a series keeps one colour across widgets and refreshes: its colour comes from its identity, which is its labels without __name__ (or its name when it has no labels), hashed to one of eight palette slots; series in one widget are assigned in identity order and a clash steps to the next free slot. An unlabelled series named Value or Series N, or with no name, draws the first palette slot. In index mode colours follow result position. Precedence: options.seriesColors rules (ordered array of up to 24; each matches an exact metric label/value and sets a six-digit hex color or a role: traffic, success, client-error, server-error, p50, p95, p99, which are palette slots, never status meanings), then well-known labels, then widget.color, then the hashed slot. Well-known labels: status, status_code, http_status, http_status_code or response_code with a status class value 2xx, 4xx or 5xx gives success, client-error or server-error (numeric codes such as 500 take their identity colour, so distinct codes stay distinct); quantile (0.5, 0.95, 0.99 or p50, p95, p99) and percentile (50, 95, 99 or p50, p95, p99) give p50, p95 and p99. Series names are never parsed. In name mode widget.color applies only when the widget draws a single series; in index mode it applies to the first position. Rules and colours apply to chart lines, bars, legends, tooltips and matched prior-period overlays.",
			"Stat and time-series options.staleAfterSeconds?:integer 1..2678400. A single value warns when the primary series' newest valid returned sample is older than that threshold relative to the selected range end. A time series hatches the time after that sample when it is older than the threshold before the range end; without the option it uses two expected sample intervals. No usable observation or a failed query has unknown freshness. Only these two types judge staleAfterSeconds: other metric widgets accept the option but are not judged stale, and query_dashboard reports their sample age without a stale state. The warning and query_dashboard freshness describe returned samples, not underlying scrape or ingestion health.",
			"Dashboard timeZone?:IANA time zone name, spelled exactly as the tz database does (Europe/London, UTC), sets the zone of axes, tooltips, inspectors, comparison windows, status history and range labels; omitted, the viewer's zone is used, and UTC keeps views reproducible. Matching is case-sensitive: offsets such as +05:30, Local, Factory and europe/london are refused. UTC calendar aggregation and raw ISO timestamps are unchanged.",
			"Time-series rendering options: options.gridX?:boolean draws vertical gridlines at the x ticks (default false; showGrid false turns off every gridline). options.timeAxis?:linear|calendar (default linear) places ticks on the dashboard time zone's local days, weeks and months when calendar; each tick is placed at its true time, so a daylight-saving change shows as a jump in the labels. options.axisUnit?:auto|ticks|caption (default auto, which captions units longer than three characters). options.referenceLines?:[{value:number,label?:string(1..80),color?:six-digit hex}] draws up to 8 labelled horizontal rules, and each value joins the y range. options.showZeroLine?:boolean draws a zero rule, which also joins the range. options.plotInsetLeft?:8..240 and options.plotInsetRight?:8..120 set the plot's horizontal insets in pixels, shared by the cursor, no-sample bands and events. Explicit options.min and options.max still win, so a rule or threshold outside them is hidden.",
			"Observation inspector placement: options.tooltipPlacement?:auto|top|right|bottom|left, options.tooltipOffset?:0..40 px, options.tooltipMaxWidth?:220..640 px and options.tooltipMaxHeight?:160..800 px. Unset values keep the renderer's defaults. Out-of-range values are refused, and the viewport still limits the inspector.",
			"Trace widgets: options.traceView?:list|waterfall, options.traceColorMode?:service|status|duration, options.traceIconMode?:auto|icons|favicons|emoji|none, options.traceIcons?:[{match,target?:any|service|operation|host|attribute,attributeKey?,kind:favicon|emoji|icon,value,label?}] (up to 32 rules), and options.traceFaviconTemplate?:string customize trace span icons and waterfall rendering.",
			"Use get_dashboard or get_saved_query before editing. Preserve unchanged fields and supply the exact current ETag when updating.",
			"Records examples require a records-capable provider from list_insights_providers and a dashboard service variable. A variable may declare `source` (labelValues or savedQuery) to load its choices in the console; query_dashboard resolves them for each call too: read a sourced variable's `sourceOptions` for its values, and its `fallbackOptions` only as the fallback. The SQL example needs a PostgreSQL provider with reader access to your reporting view; replace the illustrative table and columns. Bind SQL values with $1 and an unquoted {{service}} in the JSON parameters array, never inside the SQL body.",
			"PostgreSQL does not automatically filter SQL by the selected dashboard range. To use it, include {\"range\":\"start\"} and/or {\"range\":\"end\"} as values in the SQL envelope's parameters array and reference their positional $n placeholders in the SQL. They bind the requested boundaries as UTC timestamps, not interpolated SQL text. SQL comparison operators determine endpoint inclusivity; a missing referenced boundary or reversed range is an error. The service-history saved-query example shows inclusive boundaries with a service parameter.",
			"A timeseries, stacked-timeseries or directional-traffic widget may use annotationSource {queryRef:{id,bindings?},timestampColumn:string,endColumn?:string,labelColumn:string,severityColumn?:string} to overlay up to 20 recorded events from a records saved query. An optional end column renders a shaded interval; null means a point event. Dashboard variable and constant bindings work as for the main query. Timestamps must be explicit ISO datetimes with timezones or Unix milliseconds. The query is independently collected by query_dashboard as annotationSignalId, with annotationColumns identifying source fields; failures are reported separately without hiding the metric signal. Events overlapping the time window are shown.",
		}
		if kind == "dashboard" {
			response.Notes = append(response.Notes, schemaStarterNote, schemaRevisionNote)
		}
		response.Notes = append(response.Notes, "Stat examples (widget and dashboard kinds): request-rate is the compact stat (layout h<=2, title, value, decimals and at most one sparkline, no bar). error-budget-remaining is the bounded-scale stat: showStatBar with explicit min and max, thresholds at the budget bands (critical below 25, warning from 25, ok from 50) and layout h>=3, an authoring rule that the validator does not enforce.", "Thresholds: options.thresholds?:[{value:number,status?:ok|info|warning|critical|unknown,color?:six-digit hex,label?:string(0..80)}] (at most 12, values strictly ascending) name a status, a colour or both. A status is a theme-resolved semantic level: ok for healthy, warning and critical for breaches, info for context, unknown for an indeterminate state, so one document shares its meaning across light, dark and compact themes. A color is an optional hue override. A value uses the highest threshold it reaches, and values below the first threshold use it too.")
		response.Notes = append(response.Notes, guidance.DashboardComposition()...)
		response.Notes = append(response.Notes, guidance.DashboardWorkflow()...)
		response.Notes = append(response.Notes, schemaPluginPointerNote)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return nil, fmt.Errorf("encode %s authoring schema: %w", kind, err)
	}
	return encoded, nil
}

func authoringSchemaExamples(kind string) []json.RawMessage {
	examples := []json.RawMessage{authoringSchemaExample(kind)}
	switch kind {
	case "widget":
		return append(examples, json.RawMessage(schemaBoundedStatExample), json.RawMessage(schemaRecordWidgetExample), json.RawMessage(schemaStackedWidgetExample), json.RawMessage(schemaGaugeBankExample), json.RawMessage(schemaDistributionExample), json.RawMessage(schemaConnectionMapExample), json.RawMessage(schemaStyledTableExample), json.RawMessage(schemaRankedTableExample), json.RawMessage(schemaGroupedTreemapExample))
	case "saved_query":
		return append(examples, json.RawMessage(schemaRecordQueryExample), json.RawMessage(schemaRangeRecordQueryExample))
	case "dashboard":
		if starter := starterDocument(schemaSLOStarterID); starter != nil {
			return append(examples, starter)
		}
		return examples
	case "plugin":
		return append(examples,
			json.RawMessage(schemaRankedTableExample),
			json.RawMessage(schemaPipelineTopologyExample),
			json.RawMessage(schemaDistributionExample),
			json.RawMessage(schemaSLOSummaryExample),
			json.RawMessage(schemaStatusHistoryExample),
			json.RawMessage(schemaStackedWidgetExample),
			json.RawMessage(schemaGaugeBankExample),
			json.RawMessage(schemaScatterQuadrantExample),
			json.RawMessage(schemaLockTreeExample),
			json.RawMessage(schemaGroupedTreemapExample),
			json.RawMessage(schemaConnectionMapExample),
		)
	default:
		return examples
	}
}

func authoringSchemaExample(kind string) json.RawMessage {
	switch kind {
	case "dashboard":
		return json.RawMessage(schemaDashboardExample)
	case "widget":
		return json.RawMessage(schemaWidgetExample)
	case "plugin":
		return json.RawMessage(schemaRecordWidgetExample)
	default:
		return json.RawMessage(schemaSavedQueryExample)
	}
}
