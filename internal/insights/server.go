package insights

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/capacityhint"
	"github.com/benebsworth/paprika/internal/insights/ascode"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
	"github.com/benebsworth/paprika/internal/insights/variablevalue"
	"github.com/benebsworth/paprika/internal/metrics"
)

type Config struct {
	Providers []ProviderConfig `json:"providers"`
	// ObservabilityURL enables the shared, caller-authorized provider catalog.
	ObservabilityURL string `json:"observabilityUrl,omitempty"`
	// Capacity sizes the admission pools. Nil, or a zero field, takes the default.
	Capacity *Capacity `json:"capacity,omitempty"`
	// Token authenticates Paprika's API proxy to this service. Never expose it
	// to browsers. InsecureDev is exclusively for a loopback development server.
	Token       string `json:"-"`
	InsecureDev bool   `json:"-"`
	// EventsWebhookSecret authenticates external HMAC-SHA256 signed event pushes
	// to POST /api/events/ingest (loaded from PAPRIKA_EVENTS_WEBHOOK_SECRET).
	EventsWebhookSecret string `json:"-"`
	// ResultCacheMiB is the byte budget of the shared result cache. Zero disables it;
	// the largest accepted budget is MaxResultCacheMiB. It is int32 so Config stays under
	// the size gocritic reports, and it sits after the bool to share its word.
	ResultCacheMiB int32 `json:"resultCacheMiB,omitempty"`
	// Alerting configures live alert rule evaluation and webhook delivery.
	Alerting *AlertingConfig `json:"alerting,omitempty"`
}

type Server struct {
	capacity     Capacity
	store        *Store
	providers    *providerRegistry
	savedQueries *savedQueryStore
	events       *eventStore
	alertRules   *alertRuleStore
	alertEval    *alertEvaluator
	// ownership holds the record of each dashboard and saved query applied from code. It is written under mutations.
	ownership *ownershipStore
	observe   *observeGateway
	// Serialize persistent mutations across stores so reference checks and the
	// corresponding deletion/type change observe a consistent snapshot; read-only
	// dashboard snapshots take RLock so concurrent queries do not serialize.
	mutations           sync.RWMutex
	tokenHash           [32]byte
	eventsWebhookSecret string
	insecureDev         bool
	queries             chan struct{}
	queryWaiting        chan struct{}
	queryWaitTimeout    time.Duration
	// dashboardParallelism is how many queries one dashboard read runs at once. A read runs its first query on
	// its own slot and takes the others from dashboardExtra, a pool all reads share and only ever try without waiting.
	dashboardParallelism int
	dashboardExtra       *dashboardSlotPool
	// dashboardFault, when set by a test, runs before each dashboard query of the named phase ("main" or
	// "comparison"). It is nil in production.
	dashboardFault func(phase string, query *Query)
	// catalogPhases caps how many shared queries may be resolving the catalog at
	// once. catalogWaiting bounds the queue for those phases; a shared query waits
	// up to catalogWaitTimeout for a phase before it fails with a retry hint.
	catalogPhases      chan struct{}
	catalogWaiting     chan struct{}
	catalogWaitTimeout time.Duration
	// queryBudget bounds one /api/query end to end: every phase (catalog wait,
	// admission wait, listing, data call) is capped by what remains of it.
	queryBudget time.Duration
	// queryHold and catalogHold estimate how long a query holds an execution slot
	// and a catalog phase. They size the Retry-After on refusals from those pools.
	queryHold     capacityhint.Estimator
	catalogHold   capacityhint.Estimator
	queryCount    metric.Int64Counter
	queryDuration metric.Float64Histogram
	// checkSlots caps the dry runs and checked saves in flight. A dry run holds its
	// slot while it decodes its request and builds its report; a checked save holds
	// it through its lock wait, its check and the build of its response, and frees
	// it before the response is written. Each one parses a whole document, so a
	// burst of them is refused rather than allowed to grow the heap of a replica.
	// A request body is read before a check slot is taken, so a slow upload holds
	// none.
	checkSlots chan struct{}
	// dryRunSlots caps the dry runs that execute queries. They hold a check slot
	// only until their report is built, so provider latency never blocks checked
	// saves; this pool bounds the executing dry runs on their own.
	dryRunSlots chan struct{}
	// documentBytes caps the request-body bytes that saves and dry runs have reserved at
	// once, at documentBodyBudget. Each read reserves the bytes it returns, before any
	// check slot is taken, so the reserved bytes of a flood of uploads are at most
	// documentBodyBudget. A dry run keeps its raw bytes through decode after releasing
	// its reservation, and its check slot bounds them. The budget does not bound kernel
	// socket memory (the listener bounds each connection's receive buffer). A stalled
	// upload holds only the bytes it has sent. A request that cannot reserve waits up to
	// documentWaitTimeout, and at most cap(documentWaiting) requests may wait at once.
	documentBytes       *byteBudget
	documentWaiting     chan struct{}
	documentWaitTimeout time.Duration
	// uploadRefusals counts saves and dry runs refused because the body budget was
	// full, by route.
	uploadRefusals metric.Int64Counter
	// capacityRejections counts query requests refused for capacity, by pool:
	// "query" is this service's execution pool, "gateway" is an observability
	// gateway 429, labelled with the limit scope it named, and "provider" is a
	// direct provider's own 429.
	capacityRejections metric.Int64Counter
	// bootTag is random for each process, so a collection tag from before a restart never matches a list served after it.
	bootTag string
	// collectionCache caches encoded dashboard and saved-query list responses keyed by their exact generation-stamped ETag.
	collectionCache collectionBodyCache
	// results is the shared result cache, nil when it is disabled. resultMetrics records its evictions and size.
	results       *resultCache
	resultMetrics *otelResultCacheMetrics
}

// defaultQueryBudget bounds one /api/query end to end.
const defaultQueryBudget = 22 * time.Second

// maxActiveDashboardChecks is the number of dry runs and checked saves that may decode a document at once.
const maxActiveDashboardChecks = 4

// maxActiveDryRunQueries is the number of dry runs with execute that may run their queries at once.
const maxActiveDryRunQueries = 4

func NewServer(config Config, store *Store) (*Server, error) { //nolint:gocritic // hugeParam: value-type Config is the exported constructor API.
	if err := validateServerConfig(&config, store); err != nil {
		return nil, err
	}
	registry, err := openProviderRegistry(store.dir, config.Providers)
	if err != nil {
		return nil, err
	}
	registry.mirror = store.mirror
	capacity := config.Capacity.resolved()
	observe, err := newObserveGateway(config.ObservabilityURL)
	if err != nil {
		return nil, err
	}
	// Idle connections to the gateway serve every query and catalog phase at once.
	if observe != nil {
		observe.idleConnsPerHost(capacity.QueryConcurrency + capacity.CatalogConcurrency)
	}
	if validateErr := validateProviderIDs(registry, observe); validateErr != nil {
		return nil, validateErr
	}
	aux, err := openAuxiliaryStores(store)
	if err != nil {
		return nil, err
	}
	s := &Server{capacity: capacity, store: store, providers: registry, savedQueries: aux.savedQueries, events: aux.events, alertRules: aux.alertRules, alertEval: newAlertEvaluator(config.Alerting), ownership: aux.ownership, observe: observe, tokenHash: sha256.Sum256([]byte(config.Token)), eventsWebhookSecret: strings.TrimSpace(config.EventsWebhookSecret), insecureDev: config.InsecureDev, queries: make(chan struct{}, capacity.QueryConcurrency), queryWaiting: make(chan struct{}, capacity.QueryQueue), queryWaitTimeout: capacity.QueryWait, dashboardParallelism: capacity.DashboardQueryParallelism, dashboardExtra: newDashboardSlotPool(capacity.DashboardQueryParallelism - 1), catalogPhases: make(chan struct{}, capacity.CatalogConcurrency), catalogWaiting: make(chan struct{}, capacity.CatalogQueue), catalogWaitTimeout: capacity.CatalogWait, queryBudget: defaultQueryBudget, checkSlots: make(chan struct{}, maxActiveDashboardChecks), dryRunSlots: make(chan struct{}, maxActiveDryRunQueries), documentBytes: newByteBudget(documentBodyBudget), documentWaiting: make(chan struct{}, 16), documentWaitTimeout: 2 * time.Second}
	s.bootTag = rand.Text()
	if err := s.createInstruments(); err != nil {
		return nil, err
	}
	s.results = newResultCache(int(config.ResultCacheMiB)<<20, s.resultMetrics, time.Now)
	// Only a startup that has succeeded may move documents out of the stores, so the instruments come first.
	if err := commitStartupQuarantine(store, aux.savedQueries); err != nil {
		return nil, err
	}
	// Baselines are seeded before the saved-query store opens, so their pins are recorded here.
	store.backfillBaselinePins(s.savedQueryPins)
	return s, nil
}

type auxiliaryStores struct {
	savedQueries *savedQueryStore
	ownership    *ownershipStore
	events       *eventStore
	alertRules   *alertRuleStore
}

func openAuxiliaryStores(store *Store) (*auxiliaryStores, error) {
	savedQueries, err := openSavedQueryStore(store.dir)
	if err != nil {
		return nil, err
	}
	savedQueries.mirror = store.mirror
	ownership, err := newOwnershipStore(store.dir)
	if err != nil {
		return nil, err
	}
	ownership.mirror = store.mirror
	events, err := openEventStore(store.dir)
	if err != nil {
		return nil, err
	}
	alertRules, err := openAlertRuleStore(store.dir)
	if err != nil {
		return nil, err
	}
	alertRules.mirror = store.mirror
	return &auxiliaryStores{
		savedQueries: savedQueries,
		ownership:    ownership,
		events:       events,
		alertRules:   alertRules,
	}, nil
}

// createInstruments creates the Insights metrics instruments.
func (s *Server) createInstruments() error {
	meter := otel.Meter("paprika")
	var err error
	s.queryCount, err = meter.Int64Counter("paprika_insights_queries", metric.WithDescription("Provider queries by outcome"))
	if err != nil {
		return fmt.Errorf("create query counter: %w", err)
	}
	// The bounds are seconds. Without them OTel's millisecond defaults put every query under 5 s in one bucket.
	s.queryDuration, err = meter.Float64Histogram("paprika_insights_query_duration_seconds", metric.WithUnit("s"), metric.WithDescription("Provider query duration"),
		metric.WithExplicitBucketBoundaries(metrics.SecondsBuckets()...))
	if err != nil {
		return fmt.Errorf("create query duration histogram: %w", err)
	}
	s.capacityRejections, err = meter.Int64Counter("paprika_insights_query_capacity_rejections", metric.WithDescription("Query requests refused for capacity, by pool (query, gateway or provider) and, for the gateway, the limit scope it named (edge, budget, provider, queue, principal, or unknown)"))
	if err != nil {
		return fmt.Errorf("create capacity rejection counter: %w", err)
	}
	s.uploadRefusals, err = newUploadRefusalCounter(meter)
	if err != nil {
		return err
	}
	s.resultMetrics, err = newResultCacheMetrics(meter)
	if err != nil {
		return fmt.Errorf("create result cache metrics: %w", err)
	}
	return registerRevisionFailureCounter(meter, s.store)
}

// commitStartupQuarantine moves the documents the stores could not read into quarantine. The counts are read first
// because each commit drops documents from its pending list as it moves them.
func commitStartupQuarantine(store *Store, savedQueries *savedQueryStore) error {
	dashboardsQuarantined, savedQueriesQuarantined := len(store.quarantine), len(savedQueries.quarantine)
	if err := store.commitQuarantine(); err != nil {
		return err
	}
	if err := savedQueries.commitQuarantine(); err != nil {
		return err
	}
	logQuarantineSummary(store.dir, dashboardsQuarantined, savedQueriesQuarantined)
	return nil
}

// MetricsHandler serves only GET /metrics, for a listener that a scraper may reach
// without reaching the service API. Every other path is 404.
func (s *Server) MetricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(crmetrics.Registry, promhttp.HandlerOpts{}))
	return mux
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(crmetrics.Registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ready"}) })
	api := http.NewServeMux()
	api.HandleFunc("GET /api/providers", s.listProviders)
	api.HandleFunc("GET /api/schemas/{kind}", s.getAuthoringSchema)
	api.HandleFunc("GET /api/observe-connection", s.observeConnection)
	api.HandleFunc("GET /api/provider-configs", s.listProviderConfigs)
	api.HandleFunc("PUT /api/provider-configs/{id}", s.putProviderConfig)
	api.HandleFunc("DELETE /api/provider-configs/{id}", s.deleteProviderConfig)
	api.HandleFunc("POST /api/providers/{id}/test", s.testProvider)
	api.HandleFunc("GET /api/providers/{id}/metadata", s.providerMetadata)
	api.HandleFunc("POST /api/query", s.query)
	api.HandleFunc("POST /api/query-dashboard", s.queryDashboard)
	api.HandleFunc("POST /api/related-logs", s.relatedLogs)
	api.HandleFunc("POST /api/logs/query", s.queryLogs)
	api.HandleFunc("POST /api/profiles/compare", s.compareProfiles)
	api.HandleFunc("POST /api/rule-dryrun", s.evaluateRuleDryRun)
	api.HandleFunc("POST /api/synthetic-journeys/summarize", s.summarizeSyntheticJourneys)
	api.HandleFunc("POST /api/cost-allocation/evaluate", s.evaluateCostAllocation)
	api.HandleFunc("GET /api/saved-queries", s.listSavedQueries)
	api.HandleFunc("GET /api/saved-queries/{id}", s.getSavedQuery)
	api.HandleFunc("PUT /api/saved-queries/{id}", s.putSavedQuery)
	api.HandleFunc("DELETE /api/saved-queries/{id}", s.deleteSavedQuery)
	api.HandleFunc("DELETE /api/saved-queries/{id}/ownership", s.releaseSavedQueryOwnership)
	api.HandleFunc("GET /api/starters", s.listStarters)
	api.HandleFunc("GET /api/starters/{id}", s.getStarter)
	api.HandleFunc("GET /api/dashboards", s.listDashboards)
	api.HandleFunc("GET /api/application-dashboards", s.listApplicationDashboards)
	api.HandleFunc("GET /api/dashboards/{id}", s.getDashboard)
	api.HandleFunc("POST /api/dashboards/validate", s.checkDashboard)
	api.HandleFunc("POST /api/dashboards/convert", s.convertDashboard)
	api.HandleFunc("PUT /api/dashboards/{id}", s.putDashboard)
	api.HandleFunc("DELETE /api/dashboards/{id}", s.deleteDashboard)
	api.HandleFunc("DELETE /api/dashboards/{id}/ownership", s.releaseDashboardOwnership)
	api.HandleFunc("POST /api/dashboards/{id}/variable-options", s.dashboardVariableOptions)
	api.HandleFunc("GET /api/events", s.listEvents)
	api.HandleFunc("PUT /api/events/{id}", s.putEvent)
	api.HandleFunc("DELETE /api/events/{id}", s.deleteEvent)
	api.HandleFunc("GET /api/alert-rules", s.listAlertRules)
	api.HandleFunc("GET /api/alert-rules/instances", s.listAlertInstances)
	api.HandleFunc("POST /api/alert-rules/test", s.testAlertRule)
	api.HandleFunc("PUT /api/alert-rules/{id}", s.putAlertRule)
	api.HandleFunc("DELETE /api/alert-rules/{id}", s.deleteAlertRule)
	api.HandleFunc("POST /api/alert-rules/{id}/evaluate", s.evaluateAlertRule)
	api.HandleFunc("POST /api/alert-rules/{id}/silence", s.silenceAlertRule)
	api.HandleFunc("GET /api/dashboards/{id}/revisions", s.listDashboardRevisions)
	api.HandleFunc("GET /api/dashboards/{id}/revisions/{revision}", s.getDashboardRevision)
	api.HandleFunc("POST /api/dashboards/{id}/revisions/{revision}/restore", s.restoreDashboardRevision)
	// External webhook ingestion verifies its own HMAC-SHA256 shared secret instead of the internal proxy bearer token.
	mux.HandleFunc("POST /api/events/ingest", s.ingestEventsWebhook)
	mux.Handle("/api/", withGzipCompression(s.authenticate(s.scopeObserveCatalog(api))))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.insecureDev {
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Bearer ") {
				writeError(w, 401, "service authentication required")
				return
			}
			hash := sha256.Sum256([]byte(strings.TrimPrefix(header, "Bearer ")))
			if subtle.ConstantTimeCompare(hash[:], s.tokenHash[:]) != 1 {
				writeError(w, 401, "service authentication required")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) query(w http.ResponseWriter, r *http.Request) {
	var q Query
	if err := decodeBody(w, r, &q, 32<<10); err != nil {
		writeError(w, 400, "invalid query request")
		return
	}
	if err := validateQuery(&q); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	// The whole query shares one deadline, so it answers inside the API proxy's
	// header timeout. Each phase below draws on what remains of it.
	ctx, cancel := context.WithTimeout(r.Context(), s.queryBudget)
	defer cancel()
	receipt := newQueryReceipt(&q, wantsQueryReceipt(r))
	ctx = withQueryReceipt(ctx, receipt)
	r = r.WithContext(ctx)
	adm := &admission{s: s}
	var (
		p  *providerClient
		ok bool
	)
	if s.observe != nil && strings.HasPrefix(q.ProviderID, observeProviderPrefix) {
		// The catalog listing runs under a slot that stays held until the cache decides whether this request executes.
		p, adm.held, ok = s.admitAndResolveShared(w, r, &q)
	} else {
		// Local providers come from the registry, so they resolve before any execution slot is taken:
		// they never wait on the shared catalog, and an unknown id is a 404 even while Insights is saturated.
		p, ok = s.resolveLocalQuery(w, r, &q)
	}
	if !ok {
		return
	}
	defer adm.share()
	result, err := s.throughResultCache(ctx, p, &q, wantsResultRefresh(r), adm, func(ctx context.Context) (QueryResult, error) {
		return s.executeProviderQuery(ctx, p, &q)
	})
	if err != nil {
		writeQueryFailure(w, err, receipt.response())
		return
	}
	result.Diagnostics = receipt.response()
	writeJSON(w, 200, result)
}

// resolveLocalQuery resolves a registry provider and checks the query kind. It
// writes the failure and reports false when the request must stop.
func (s *Server) resolveLocalQuery(w http.ResponseWriter, r *http.Request, q *Query) (*providerClient, bool) {
	p, err := s.resolveProvider(r, q.ProviderID)
	if err != nil {
		failQuery(w, r, err)
		return nil, false
	}
	if !p.public.supports(q.Kind) {
		writeError(w, 400, "provider does not support this query kind")
		return nil, false
	}
	receiptFrom(r.Context()).bind(p)
	return p, true
}

// admitQueryRequest takes an Insights execution slot, writing the 429 or the
// admission failure when none is available.
func (s *Server) admitQueryRequest(w http.ResponseWriter, r *http.Request) (func(), bool) {
	release, err := s.acquireQuery(r.Context())
	receiptFrom(r.Context()).mark("admission")
	if err != nil {
		failQuery(w, r, err)
		return nil, false
	}
	return release, true
}

// failQuery answers a failed query phase. The receipt is returned only when the
// caller asked for one and the provider was resolved.
func failQuery(w http.ResponseWriter, r *http.Request, err error) {
	receipt := receiptFrom(r.Context())
	receipt.fail(err)
	writeQueryFailure(w, err, receipt.response())
}

// admitAndResolveShared runs the shared-catalog path in this order: wait for a
// catalog phase (no admission slot is held while waiting), take an admission
// slot, list the catalog, then release the phase before the data call. The
// listing therefore happens only for admitted work, and local queries never
// queue behind shared waiters for their slots.
func (s *Server) admitAndResolveShared(w http.ResponseWriter, r *http.Request, q *Query) (*providerClient, func(), bool) {
	leave, err := s.enterCatalogPhase(r.Context())
	if err != nil {
		s.writeCatalogAdmissionError(w, r, q, err)
		return nil, nil, false
	}
	defer leave()
	release, ok := s.admitQueryRequest(w, r)
	if !ok {
		return nil, nil, false
	}
	p, err := s.resolveSharedProvider(r, q.ProviderID)
	receiptFrom(r.Context()).mark("catalog")
	if err != nil {
		release()
		failQuery(w, r, err)
		return nil, nil, false
	}
	if !p.public.supports(q.Kind) {
		release()
		writeError(w, 400, "provider does not support this query kind")
		return nil, nil, false
	}
	receiptFrom(r.Context()).bind(p)
	return p, release, true
}

var errCatalogBusy = errors.New("shared catalog capacity reached")

// catalogBusyProvider is the provider label of a catalog-busy rejection.
const catalogBusyProvider = "shared-catalog"

// enterCatalogPhase takes a catalog phase, waiting up to catalogWaitTimeout when
// all phases are busy. Only catalogWaiting callers may queue; any beyond that
// fail fast, so a burst of shared work cannot pile up without bound. The catalog
// hold is recorded when the returned release runs, so it covers the whole phase
// (admission and listing), for every request that got one. A refused wait never
// took a phase and records nothing.
func (s *Server) enterCatalogPhase(ctx context.Context) (func(), error) {
	leave, err := s.takeCatalogPhase(ctx)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	return func() {
		s.catalogHold.Observe(time.Since(started))
		leave()
	}, nil
}

// takeCatalogPhase is enterCatalogPhase without the hold measurement.
func (s *Server) takeCatalogPhase(ctx context.Context) (func(), error) {
	leave := func() { <-s.catalogPhases }
	select {
	case s.catalogPhases <- struct{}{}:
		return leave, nil
	default:
	}
	select {
	case s.catalogWaiting <- struct{}{}:
		defer func() { <-s.catalogWaiting }()
	default:
		return nil, errCatalogBusy
	}
	timer := time.NewTimer(s.catalogWaitTimeout)
	defer timer.Stop()
	select {
	case s.catalogPhases <- struct{}{}:
		return leave, nil
	case <-timer.C:
		return nil, errCatalogBusy
	case <-ctx.Done():
		return nil, fmt.Errorf("catalog admission context: %w", ctx.Err())
	}
}

// writeQueryError reports a failed query phase without a receipt.
func writeQueryError(w http.ResponseWriter, err error) {
	writeQueryFailure(w, err, nil)
}

// writeCatalogAdmissionError reports a shared query that could not get a catalog
// phase. Busy is retryable; a canceled caller is answered like other admission
// cancellations. The rejection is counted under the existing query metric.
func (s *Server) writeCatalogAdmissionError(w http.ResponseWriter, r *http.Request, q *Query, err error) {
	if !errors.Is(err, errCatalogBusy) {
		failQuery(w, r, err)
		return
	}
	// The provider label is fixed: the caller's id is not resolved yet, so it could
	// otherwise name an unbounded number of series.
	attributes := metric.WithAttributes(attribute.String("provider", catalogBusyProvider), attribute.String("kind", q.Kind), attribute.String("outcome", "catalog_busy"))
	s.queryCount.Add(r.Context(), 1, attributes)
	w.Header().Set("Retry-After", strconv.Itoa(s.catalogRetryAfter()))
	writeError(w, 429, "too many active shared catalog requests; retry shortly")
}

// resolveSharedProvider bounds the catalog phase by the catalog timeout. The
// scope's session outlives this context, so the cap ends only this listing.
func (s *Server) resolveSharedProvider(r *http.Request, id string) (*providerClient, error) {
	ctx, cancel := context.WithTimeout(r.Context(), s.observe.timeouts.catalog)
	defer cancel()
	return s.resolveProvider(r.WithContext(ctx), id)
}

var errQueryCapacity = errors.New("query execution capacity reached")

// The dashboard reader and ordinary widget queries share execution admission
// and instrumentation. The boolean records whether provider I/O actually began.
// acquireQuery waits briefly for a shared execution slot when Insights is
// saturated. Both waiting and executing work have hard caps. A canceled caller
// releases its queue position without starting a detached provider request.
func (s *Server) acquireQuery(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("query admission context: %w", err)
	}
	select {
	case s.queries <- struct{}{}:
		return s.acquiredQuery(ctx)
	default:
	}
	select {
	case s.queryWaiting <- struct{}{}:
		defer func() { <-s.queryWaiting }()
	default:
		return nil, s.queryCapacityRefusal(ctx)
	}
	timer := time.NewTimer(s.queryWaitTimeout)
	defer timer.Stop()
	select {
	case s.queries <- struct{}{}:
		return s.acquiredQuery(ctx)
	case <-ctx.Done():
		return nil, fmt.Errorf("query admission context: %w", ctx.Err())
	case <-timer.C:
		return nil, s.queryCapacityRefusal(ctx)
	}
}

// acquiredQuery releases a newly acquired slot if its caller was canceled
// concurrently with admission; otherwise ownership passes to the returned cleanup.
func (s *Server) acquiredQuery(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		<-s.queries
		return nil, fmt.Errorf("query admission context: %w", err)
	}
	started := time.Now()
	return func() {
		s.queryHold.Observe(time.Since(started))
		<-s.queries
	}, nil
}

// countProviderRefusal counts a provider query refused for capacity downstream of
// Insights. A gateway 429 is pool "gateway" with the scope it named (unknown when
// none); a direct provider's own 429 is pool "provider". Every label value comes
// from a closed set, never from the caller or the provider.
func (s *Server) countProviderRefusal(ctx context.Context, err error) {
	failure := classifyQueryFailure(err)
	if failure.Code != "rate_limited" {
		return
	}
	var remote *observeError
	if !errors.As(err, &remote) {
		s.capacityRejections.Add(ctx, 1, metric.WithAttributes(attribute.String("pool", "provider")))
		return
	}
	scope := failure.LimitScope
	if scope == "" {
		scope = "unknown"
	}
	s.capacityRejections.Add(ctx, 1, metric.WithAttributes(attribute.String("pool", "gateway"), attribute.String("scope", scope)))
}

// queryCapacityRefusal is the refusal for a query that could not get an execution
// slot. Its Retry-After is the wait the query pool's observed hold time implies.
func (s *Server) queryCapacityRefusal(ctx context.Context) error {
	s.capacityRejections.Add(ctx, 1, metric.WithAttributes(attribute.String("pool", "query")))
	return &capacityRefusal{err: errQueryCapacity, retryAfter: s.queryHold.Seconds(len(s.queryWaiting), cap(s.queries))}
}

// catalogRetryAfter is the Retry-After for a shared query refused by the catalog pool.
func (s *Server) catalogRetryAfter() int {
	return s.catalogHold.Seconds(len(s.catalogWaiting), cap(s.catalogPhases))
}

// capacityRefusal is a capacity refusal that names its own Retry-After.
type capacityRefusal struct {
	err        error
	retryAfter int
}

func (e *capacityRefusal) Error() string { return e.err.Error() }

func (e *capacityRefusal) Unwrap() error { return e.err }

// runProviderQuery answers an already resolved provider's query through the result cache,
// and executes under an execution slot when it must run. Callers that resolve providers
// first (dashboards) keep their existing ordering. The boolean records whether this request
// took an execution slot for its own execution: a cache hit or a join takes none, and neither
// does an admission refusal.
func (s *Server) runProviderQuery(ctx context.Context, p *providerClient, q *Query) (QueryResult, bool, error) {
	receipt := newQueryReceipt(q, false)
	receipt.bind(p)
	ctx = withQueryReceipt(ctx, receipt)
	adm := &admission{s: s}
	result, err := s.throughResultCache(ctx, p, q, false, adm, func(ctx context.Context) (QueryResult, error) {
		return s.executeProviderQuery(ctx, p, q)
	})
	return result, adm.admitted, err
}

// executeProviderQuery runs the query under an admission slot the caller holds.
// Its receipt, when the context carries one, is completed and attached to the result.
func (s *Server) executeProviderQuery(ctx context.Context, p *providerClient, q *Query) (QueryResult, error) {
	started := time.Now()
	measurement := &queryMeasurement{}
	result, err := p.queryMeasured(ctx, q, measurement)
	finished := time.Now()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("query execution context: %w", ctx.Err())
	}
	receipt := receiptFrom(ctx)
	receipt.finishExecution(p, measurement, finished, &result, err)
	result.Diagnostics = receipt.diagnostics()
	outcome := "success"
	if err != nil {
		outcome = "error"
	}
	attributes := metric.WithAttributes(attribute.String("provider", q.ProviderID), attribute.String("kind", q.Kind), attribute.String("outcome", outcome))
	s.queryCount.Add(ctx, 1, attributes)
	s.queryDuration.Record(ctx, time.Since(started).Seconds(), attributes)
	if err != nil {
		s.countProviderRefusal(ctx, err)
	}
	return result, err
}

func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, tag, err := s.store.Get(id)
	if err != nil {
		storeError(w, err)
		return
	}
	if !parseInsightsProjectScope(r).allowsDocument(doc) {
		writeError(w, http.StatusForbidden, "dashboard belongs to a project outside your Insights permissions")
		return
	}
	setDocumentETag(w, tag)
	s.setManagedHeadersFor(w, ownershipDashboards, id)
	if matchesReadETag(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, 200, doc)
}

func (s *Server) putDashboard(w http.ResponseWriter, r *http.Request) {
	meta, err := s.revisionMetaFromHeaders(r.Header)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	managed, err := managedRequestFromHeaders(r.Header)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The body counts against the body budget while it is read and while an admitted
	// save needs the document. An admitted save frees the budget after its lock and check
	// slot are released and before its response is written. A refused save frees it before
	// its refusal is written. A stalled upload holds only the bytes it has sent, and no
	// check slot, because the slot is taken after the body is read.
	body := s.budgetBody(r)
	defer body.release()
	var doc json.RawMessage
	if err := decodeBody(w, r, &doc, maxDocumentBytes); err != nil {
		body.release()
		s.writeBodyError(w, body, uploadRouteSave, "invalid dashboard document")
		return
	}
	checks := wantsChecks(r)
	releaseCheck := func() {}
	if checks {
		releaseSlot, slotOK := s.admitCheck(w, body.release)
		if !slotOK {
			return
		}
		releaseCheck = releaseSlot
	}
	req := saveRequest{ifMatch: r.Header.Get("If-Match"), ifNoneMatch: r.Header.Get("If-None-Match"), meta: meta, managed: managed}
	s.saveDashboard(r, doc, checks, &req, func() {
		body.release()
		releaseCheck()
	}).replay(w)
}

// saveDashboard runs a save and returns its response unwritten. The schema pass
// and lint run under the mutation lock, for two reasons. The stored version must be
// read in the same critical section as the write, so the overlap check and the
// write see the same dashboard. And unchecked saves are not capped by the check
// slots: the lock is what runs their validation one document at a time, which
// bounds their memory. Provider types are the one exception: they are looked up
// before the lock, so a rejected document can still cost those bounded lookups.
// Moving the schema pass out of the lock needs every array a document can make
// large bounded first, so it stays here until then. A save of a valid dashboard
// takes well under a millisecond under the lock.
//
// release frees the check slot and the body budget. It runs after the lock is
// released, and before the caller writes the response.
func (s *Server) saveDashboard(r *http.Request, doc json.RawMessage, checks bool, req *saveRequest, release func()) *bufferedResponse {
	defer release()
	out := &bufferedResponse{}
	id := r.PathValue("id")
	// Provider types are resolved before the lock, because a catalog call can be slow and holding the lock across
	// it would hold every other save and delete. The lookup is bounded by sloProviderLookupTimeout and capped at
	// maxDashboardWidgets slo-summary widgets, whether or not the schema later accepts the document.
	providerTypes := s.providerTypesBounded(r, doc)
	s.mutations.Lock()
	defer s.mutations.Unlock()
	// Schema findings and error-severity lint findings reject the save. Warnings
	// and info are returned in the checks field of a successful save. An overlap
	// the stored version already has is a warning, so it does not reject the save.
	current := s.storedDashboard(id)
	findings, ok := checkSaveScopeAndSchema(out, parseInsightsProjectScope(r), id, doc, current, providerTypes)
	if !ok {
		return out
	}
	record, ok := s.checkOwnership(out, ownershipDashboards, "dashboard", id, current != nil, req.managed)
	if !ok {
		return out
	}
	meta := req.meta
	meta.Source = revisionSourceFor(req.managed, meta.Source)
	meta.SavedQueries = s.savedQueryPins(doc)
	if req.restored != nil {
		meta.RestoredFrom = req.restored.GetNumber()
		meta.DriftedSavedQueries = s.driftedSavedQueries(req.restored.GetSavedQueries())
	}
	tag, head, err := s.store.PutRevision(id, doc, req.ifMatch, req.ifNoneMatch, meta)
	if err != nil {
		storeError(out, err)
		return out
	}
	if !s.commitOwnership(out, ownershipDashboards, id, record) {
		return out
	}
	// A restore of the current document adds no revision, so it names no restored-from revision either.
	restoredFrom := meta.RestoredFrom
	if current != nil && etag(current) == tag {
		restoredFrom = 0
	}
	setDocumentETag(out, tag)
	setRevisionHeaders(out, head, restoredFrom)
	if record != nil {
		setManagedHeaders(out, *record)
	}
	if checks {
		writeSavedDocument(out, 200, doc, findings)
		return out
	}
	writeJSON(out, 200, doc)
	return out
}

// admitCheck takes a dry-run or checked-save slot. When every slot is taken it
// calls beforeRefusal, if set, and then writes the 429 the other Insights endpoints
// use, with a one-second retry hint. A save passes its body's release, so a refused
// save holds no body bytes while its refusal is written.
func (s *Server) admitCheck(w http.ResponseWriter, beforeRefusal func()) (func(), bool) {
	return admitSlot(s.checkSlots, w, "too many active dashboard checks; retry shortly", beforeRefusal)
}

// admitDryRunQuery takes a slot for a dry run's query phase, with the same refusal as admitCheck.
func (s *Server) admitDryRunQuery(w http.ResponseWriter) (func(), bool) {
	return admitSlot(s.dryRunSlots, w, "too many active dashboard dry runs with queries; retry shortly", nil)
}

// admitSlot takes a slot from pool without waiting. A full pool calls beforeRefusal,
// if set, and writes the 429 with a one-second retry hint and the message, and reports
// false.
func admitSlot(pool chan struct{}, w http.ResponseWriter, message string, beforeRefusal func()) (func(), bool) {
	select {
	case pool <- struct{}{}:
		return func() { <-pool }, true
	default:
		if beforeRefusal != nil {
			beforeRefusal()
		}
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, message)
		return nil, false
	}
}

// wantsChecks reports whether a save asks for its warnings in the response. The
// checks field is opt-in: the default success body is the document as it was
// always returned, so a client that stores that body is not handed a member the
// dashboard schema does not know. A client that asks gets the same document with
// checks added after its members.
func wantsChecks(r *http.Request) bool {
	return r.URL.Query().Get("checks") == "true"
}

// writeSavedDocument writes the saved document with a checks field added after
// its members. The document bytes are otherwise written as they always were.
func writeSavedDocument(w http.ResponseWriter, status int, document Dashboard, findings *findingSet) {
	report, err := checkwire.Marshal(findings.report())
	if err != nil {
		writeError(w, 500, "dashboard validation failed")
		return
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, document); err != nil {
		writeError(w, 500, "dashboard validation failed")
		return
	}
	body := compact.Bytes()
	out := make([]byte, 0, len(body)+len(report)+len(`,"checks":`)+1)
	out = append(out, body[:len(body)-1]...)
	out = append(out, `,"checks":`...)
	out = append(out, report...)
	out = append(out, '}')
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(json.RawMessage(out)); err != nil {
		slog.Debug("could not write insights document")
	}
}

// maxCheckRequestBytes allows a document at its size limit, the envelope around it,
// and the worst-case escaped size of the dry run's variables (see checkwire).
// The document itself is still checked against maxDocumentBytes.
const maxCheckRequestBytes = maxDocumentBytes + checkwire.DryRunEnvelopeBytes

// checkRequest is the dry-run body. The document sits under a key so that the
// options join it without a second route. Execute runs the document's queries
// once each, read-only, with the dashboard's default time range, and reports what
// they returned. Variables apply only with execute.
type checkRequest struct {
	Document  json.RawMessage                `json:"document"`
	Execute   bool                           `json:"execute"`
	Variables map[string]variablevalue.Value `json:"variables"`
}

// checkDashboard is the dry run: it reports what a save would reject and never
// writes. It reads the same document a PUT takes, and a read-only caller may use it.
func (s *Server) checkDashboard(w http.ResponseWriter, r *http.Request) {
	request, report, ok := s.decodeCheck(w, r)
	if !ok {
		return
	}
	if !request.Execute {
		writeCheckReport(w, 200, report.report())
		return
	}
	s.executeDryRun(w, r, request, report)
}

// decodeCheck decodes a dry-run request and builds its schema and lint report. The
// raw body is read before a check slot is taken, so a stalled upload holds no slot.
// The envelope is decoded only once a slot is held, so a refused request costs its
// bytes and no more: decoding a variables object allocates several times its size.
// The slot is released before any query runs, so a slow provider never keeps a
// checked save out.
func (s *Server) decodeCheck(w http.ResponseWriter, r *http.Request) (*checkRequest, *findingSet, bool) {
	body := s.budgetBody(r)
	defer body.release()
	raw, err := readBody(w, r, maxCheckRequestBytes)
	body.release()
	if err != nil {
		s.writeBodyError(w, body, uploadRouteDryRun, "invalid dashboard check request")
		return nil, nil, false
	}
	releaseCheck, ok := s.admitCheck(w, nil)
	if !ok {
		return nil, nil, false
	}
	defer releaseCheck()
	var request checkRequest
	if err := decodeJSON(bytes.NewReader(raw), &request); err != nil {
		writeError(w, 400, "invalid dashboard check request")
		return nil, nil, false
	}
	if len(request.Document) == 0 {
		writeError(w, 400, "dashboard document is required")
		return nil, nil, false
	}
	if !request.Execute && len(request.Variables) > 0 {
		writeError(w, 400, "variables apply only when execute is true")
		return nil, nil, false
	}
	return &request, s.checkReport(r, request.Document), true
}

// convertRequest asks for one source, read in one data form, written in another.
type convertRequest struct {
	Source string `json:"source"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// convertResponse is the source in the requested form, with what it held. A source
// of one dashboard and nothing else is written as that dashboard; anything else is
// written as the bundle envelope.
type convertResponse struct {
	Output       string `json:"output"`
	Dashboards   int    `json:"dashboards"`
	SavedQueries int    `json:"savedQueries"`
}

// convertDashboard converts a source between JSON and YAML. It reads the body the
// dry run reads, runs no query and stores nothing.
func (s *Server) convertDashboard(w http.ResponseWriter, r *http.Request) {
	body := s.budgetBody(r)
	defer body.release()
	raw, err := readBody(w, r, maxCheckRequestBytes)
	body.release()
	if err != nil {
		s.writeBodyError(w, body, uploadRouteDryRun, "invalid dashboard convert request")
		return
	}
	releaseCheck, ok := s.admitCheck(w, nil)
	if !ok {
		return
	}
	defer releaseCheck()
	var request convertRequest
	if err = decodeJSON(bytes.NewReader(raw), &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid dashboard convert request")
		return
	}
	from, fromErr := convertForm("from", request.From)
	if fromErr != nil {
		writeError(w, http.StatusBadRequest, fromErr.Error())
		return
	}
	to, toErr := convertTarget(request.To)
	if toErr != nil {
		writeError(w, http.StatusBadRequest, toErr.Error())
		return
	}
	set, err := ascode.ParseSource("source", []byte(request.Source), from)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	output, err := convertOutput(set, to)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "dashboard conversion failed")
		return
	}
	writeJSON(w, http.StatusOK, convertResponse{Output: string(output), Dashboards: len(set.Dashboards), SavedQueries: len(set.SavedQueries)})
}

// convertForm reads a data form name from a convert request. Only json and yaml are accepted.
func convertForm(field, name string) (ascode.Format, error) {
	switch name {
	case "json":
		return ascode.FormatJSON, nil
	case "yaml":
		return ascode.FormatYAML, nil
	}
	return "", fmt.Errorf("unknown %s format %q: use json or yaml", field, name)
}

// convertTarget reads the form a convert writes: a data form, a TypeScript program, or Terraform resources. Neither
// program nor resources are read here.
func convertTarget(name string) (ascode.Format, error) {
	switch name {
	case "json":
		return ascode.FormatJSON, nil
	case "yaml":
		return ascode.FormatYAML, nil
	case "typescript":
		return ascode.FormatTypeScript, nil
	case "terraform":
		return ascode.FormatTerraform, nil
	}
	return "", fmt.Errorf("unknown to format %q: use json, yaml, typescript or terraform", name)
}

// convertOutput writes one dashboard as itself and anything else as the bundle envelope.
func convertOutput(set ascode.Set, to ascode.Format) ([]byte, error) {
	if len(set.Dashboards) == 1 && len(set.SavedQueries) == 0 {
		out, err := ascode.Print(set.Dashboards[0].Document, to)
		if err != nil {
			return nil, fmt.Errorf("print dashboard: %w", err)
		}
		return out, nil
	}
	out, err := ascode.Print(set.Envelope(), to)
	if err != nil {
		return nil, fmt.Errorf("print bundle: %w", err)
	}
	return out, nil
}

// validationErrorBody is the 400 response to a rejected save. Error keeps the
// single message clients have always read: the first finding in validation
// order. The rest is the CheckReport list shape the dry run uses, whose issues
// list document-level findings first.
type validationErrorBody struct {
	Error     string            `json:"error"`
	Issues    []json.RawMessage `json:"issues"`
	Total     uint32            `json:"total"`
	Truncated bool              `json:"truncated"`
	// Severity counts cover every finding, including those past the issue cap.
	ErrorCount   uint32 `json:"errorCount"`
	WarningCount uint32 `json:"warningCount"`
	InfoCount    uint32 `json:"infoCount"`
}

func writeSchemaFindings(w http.ResponseWriter, findings *findingSet) {
	report := findings.report()
	body := validationErrorBody{Error: findings.first.GetMessage(), Issues: make([]json.RawMessage, 0, len(report.GetIssues())), Total: report.GetTotal(), Truncated: report.GetTruncated(), ErrorCount: report.GetErrorCount(), WarningCount: report.GetWarningCount(), InfoCount: report.GetInfoCount()}
	for _, finding := range report.GetIssues() {
		issue, err := checkwire.Marshal(finding)
		if err != nil {
			writeError(w, 500, "dashboard validation failed")
			return
		}
		body.Issues = append(body.Issues, issue)
	}
	writeJSON(w, 400, body)
}

func writeCheckReport(w http.ResponseWriter, status int, report *insightsv1.CheckReport) {
	data, err := checkwire.Marshal(report)
	if err != nil {
		writeError(w, 500, "dashboard validation failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil { //nolint:gosec // A JSON check report served as application/json, never HTML.
		slog.Debug("could not write insights check report")
	}
}

func (s *Server) deleteDashboard(w http.ResponseWriter, r *http.Request) {
	managed, err := managedRequestFromHeaders(r.Header)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.deleteDashboardLocked(r.PathValue("id"), r.Header.Get("If-Match"), managed, parseInsightsProjectScope(r)).replay(w)
}

// deleteDashboardLocked deletes under the mutation lock and returns the response
// unwritten, so the write happens after the lock is released. The ownership guard
// runs first, and a delete that succeeds clears the record.
func (s *Server) deleteDashboardLocked(id, ifMatch string, managed managedRequest, scope insightsProjectScope) *bufferedResponse {
	out := &bufferedResponse{}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	existing := s.storedDashboard(id)
	if existing != nil && !scope.allowsDocument(existing) {
		writeError(out, http.StatusForbidden, "dashboard belongs to a project outside your Insights permissions")
		return out
	}
	if _, ok := s.checkOwnership(out, ownershipDashboards, "dashboard", id, existing != nil, managed); !ok {
		return out
	}
	if err := s.store.Delete(id, ifMatch); err != nil {
		storeError(out, err)
		return out
	}
	s.forgetOwnership(ownershipDashboards, id)
	out.WriteHeader(http.StatusNoContent)
	return out
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	defer closeReadBody(r.Body)
	return decodeJSON(r.Body, v)
}

// readBody reads the request body, up to limit bytes, without decoding it. A handler
// that must not decode until it holds a slot reads the body first with this.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	defer closeReadBody(r.Body)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("read request body: %w", err)
	}
	return raw, nil
}

// decodeJSON decodes exactly one JSON value from in into v, with unknown members
// rejected.
func decodeJSON(in io.Reader, v any) error {
	decoder := json.NewDecoder(in)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		return fmt.Errorf("decode request body: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, 404, err.Error())
	case errors.Is(err, ErrConflict):
		writeError(w, 412, err.Error())
	case errors.Is(err, ErrCapacity):
		writeError(w, 507, err.Error())
	default:
		writeError(w, 500, "dashboard storage operation failed")
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("could not write insights JSON response")
	}
}

func closeReadBody(body io.Closer) {
	if err := body.Close(); err != nil {
		slog.Debug("could not close insights request or response body")
	}
}

func validateProviderIDs(registry *providerRegistry, observe *observeGateway) error {
	if observe == nil {
		return nil
	}
	providers := registry.list()
	for i := range providers {
		if strings.HasPrefix(providers[i].ID, observeProviderPrefix) {
			return errors.New("local provider ids beginning with observe- are reserved for shared observability providers")
		}
	}
	return nil
}

func validateServerConfig(config *Config, store *Store) error {
	if store == nil {
		return errors.New("dashboard store is required")
	}
	if err := config.Capacity.resolved().validate(defaultQueryBudget); err != nil {
		return err
	}
	if !config.InsecureDev && len(config.Token) < 32 {
		return errors.New("PAPRIKA_INSIGHTS_TOKEN must contain at least 32 characters")
	}
	if config.ResultCacheMiB < 0 || int(config.ResultCacheMiB) > MaxResultCacheMiB {
		return fmt.Errorf("result cache budget must be between 0 and %d MiB", MaxResultCacheMiB)
	}
	if len(config.Providers) > 32 {
		return errors.New("at most 32 providers may be configured")
	}
	return nil
}
