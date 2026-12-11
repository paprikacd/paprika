package insights

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

const maxWorkbenchRequestBytes = 512 << 10

// relatedLogs serves POST /api/related-logs by resolving an authorized Loki
// provider in the caller's observability gateway catalog, executing a bounded
// LogQL query through /observe/api/query (signal="logs"), and returning a
// validated dataframe.Frame via NormalizeLogEntriesToQueryResult.
func (s *Server) relatedLogs(w http.ResponseWriter, r *http.Request) {
	var req RelatedLogQuery
	if err := decodeBody(w, r, &req, maxWorkbenchRequestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid related-log query request")
		return
	}
	limit, logQL, err := prepareRelatedLogQuery(&req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.observe == nil {
		writeError(w, http.StatusServiceUnavailable, "observability gateway is not configured for related logs")
		return
	}
	token, err := delegatedObserveToken(r)
	if err != nil {
		writeProviderError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.queryBudget)
	defer cancel()

	release, err := s.acquireQuery(ctx)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	defer release()

	s.executeRelatedLogs(ctx, w, token, &req, logQL, limit)
}

func prepareRelatedLogQuery(req *RelatedLogQuery) (limit int, logQL string, err error) {
	limit, err = ValidateRelatedLogQuery(req)
	if err != nil {
		return 0, "", err
	}
	logQL, err = BuildRelatedLogQueryString(req)
	if err != nil {
		return 0, "", err
	}
	return limit, logQL, nil
}

func (s *Server) executeRelatedLogs(
	ctx context.Context,
	w http.ResponseWriter,
	token string,
	req *RelatedLogQuery,
	logQL string,
	limit int,
) {
	listing, err := s.observe.providers(ctx, token)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	ref := resolveAuthorizedLogProviderRef(listing, req.ProviderID)
	if ref == "" {
		writeError(w, http.StatusNotFound, "authorized log provider not found")
		return
	}
	raw, err := s.observe.queryLogs(ctx, token, ref, logQL, req.StartMs, req.EndMs, limit+1)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	entries, err := DecodeLokiLogEntries(raw)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream log provider returned an unreadable payload")
		return
	}
	result := NormalizeLogEntriesToQueryResult(entries, req, limit, len(entries) > limit, nil)
	writeJSON(w, http.StatusOK, result)
}

func resolveAuthorizedLogProviderRef(listing sharedListing, requested string) string {
	for _, p := range listing.unsupported {
		if p.Type != connector.ProviderLoki {
			continue
		}
		if p.Name == requested || observeProviderID(p.Name) == requested {
			return p.Name
		}
	}
	for i := range listing.providers {
		p := &listing.providers[i]
		if p.Type != connector.ProviderLoki {
			continue
		}
		if p.ID == requested || p.ProviderRef == requested || p.Name == requested {
			return p.ProviderRef
		}
	}
	return ""
}

type ruleDryRunHTTPRequest struct {
	Spec          RuleDryRunSpec          `json:"spec"`
	CandidateSpec *RuleDryRunSpec         `json:"candidateSpec,omitempty"`
	Observations  []RuleDryRunObservation `json:"observations"`
}

type ruleDryRunHTTPResponse struct {
	Receipt          *RuleDryRunReceipt `json:"receipt"`
	CandidateReceipt *RuleDryRunReceipt `json:"candidateReceipt,omitempty"`
	Diff             *RuleRevisionDiff  `json:"diff,omitempty"`
}

// evaluateRuleDryRun serves POST /api/rule-dryrun (strictly read-only simulation).
func (s *Server) evaluateRuleDryRun(w http.ResponseWriter, r *http.Request) {
	var req ruleDryRunHTTPRequest
	if err := decodeBody(w, r, &req, maxWorkbenchRequestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid historical rule dry-run request")
		return
	}
	receipt, err := EvaluateHistoricalRuleDryRun(&req.Spec, req.Observations)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	resp := ruleDryRunHTTPResponse{Receipt: receipt}
	if req.CandidateSpec != nil {
		cand, candErr := EvaluateHistoricalRuleDryRun(req.CandidateSpec, req.Observations)
		if candErr != nil {
			writeError(w, http.StatusBadRequest, candErr.Error())
			return
		}
		diff, diffErr := CompareRuleDryRunRevisions(receipt, cand)
		if diffErr != nil {
			writeError(w, http.StatusBadRequest, diffErr.Error())
			return
		}
		resp.CandidateReceipt = cand
		resp.Diff = diff
	}
	writeJSON(w, http.StatusOK, resp)
}

type syntheticJourneyHTTPRequest struct {
	Runs             []RecordedJourneyRun     `json:"runs"`
	ScheduleManifest *JourneyScheduleManifest `json:"scheduleManifest,omitempty"`
	LocationOrder    []string                 `json:"locationOrder,omitempty"`
}

type syntheticJourneyHTTPResponse struct {
	Summary       JourneyLedgerSummary `json:"summary"`
	ValidatedRuns []RecordedJourneyRun `json:"validatedRuns"`
}

// summarizeSyntheticJourneys serves POST /api/synthetic-journeys/summarize (read-only).
func (s *Server) summarizeSyntheticJourneys(w http.ResponseWriter, r *http.Request) {
	var req syntheticJourneyHTTPRequest
	if err := decodeBody(w, r, &req, maxWorkbenchRequestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid synthetic journey request")
		return
	}
	validated := make([]RecordedJourneyRun, 0, len(req.Runs))
	for i := range req.Runs {
		run := &req.Runs[i]
		if run.Outcome == JourneyOutcomeMissing {
			continue
		}
		clean, err := ValidateRecordedJourneyRun(run)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		validated = append(validated, *clean)
	}
	summary := SummarizeJourneyRuns(validated, req.ScheduleManifest, req.LocationOrder)
	writeJSON(w, http.StatusOK, syntheticJourneyHTTPResponse{
		Summary:       summary,
		ValidatedRuns: validated,
	})
}

type costAllocationHTTPRequest struct {
	Currency      string                      `json:"currency"`
	IntervalHours int                         `json:"intervalHours"`
	Basis         CostAllocationBasis         `json:"basis"`
	WindowLabel   string                      `json:"windowLabel,omitempty"`
	Rows          []CostAllocationCategoryRow `json:"rows,omitempty"`
	// OpenCostFrame optionally supplies a dataframe.Frame returned from the
	// observability gateway's opencost connector so callers can directly compute
	// reconciled cohort unit economics from live gateway records.
	OpenCostFrame *dataframe.Frame       `json:"openCostFrame,omitempty"`
	Outcomes      CostOutcomePopulations `json:"outcomes"`
}

// DecodeOpenCostFrameRows converts a gateway OpenCost dataframe.Frame into
// reconciled CostAllocationCategoryRows keeping unallocated spend separate.
func DecodeOpenCostFrameRows(frame *dataframe.Frame) (rows []CostAllocationCategoryRow, currency string, intervalHours int, basis CostAllocationBasis, err error) {
	if frame == nil || len(frame.Rows) == 0 {
		return nil, "", 0, "", errors.New("opencost frame must contain at least one row")
	}
	acc := newFrameColumnAccessor(frame.Columns)
	currency = acc.str(frame.Rows[0], "currency")
	intervalHours = int(acc.num(frame.Rows[0], "interval_hours"))
	if b := acc.str(frame.Rows[0], "basis"); b != "" {
		basis = CostAllocationBasis(b)
	}

	byCategory := make(map[string]*CostAllocationCategoryRow)
	order := make([]string, 0)
	for _, row := range frame.Rows {
		cat := strings.TrimSpace(acc.str(row, "category"))
		if cat == "" {
			continue
		}
		entry, ok := byCategory[cat]
		if !ok {
			entry = &CostAllocationCategoryRow{
				Category:       cat,
				AllocationRule: acc.str(row, "allocation_rule"),
			}
			byCategory[cat] = entry
			order = append(order, cat)
		}
		applyCohortCost(entry, acc.str(row, "cohort"), acc.num(row, "amount"))
	}

	sortCostCategoryOrder(order)
	out := make([]CostAllocationCategoryRow, 0, len(order))
	for _, cat := range order {
		out = append(out, *byCategory[cat])
	}
	return out, currency, intervalHours, basis, nil
}

func applyCohortCost(entry *CostAllocationCategoryRow, cohort string, amt float64) {
	switch strings.ToLower(strings.TrimSpace(cohort)) {
	case "control":
		entry.Control += amt
	case "canary":
		entry.Canary += amt
	default:
		entry.Unallocated += amt
	}
}

func sortCostCategoryOrder(order []string) {
	preferred := map[string]int{"Compute": 0, "Database": 1, "Network": 2, "Observability": 3}
	sort.SliceStable(order, func(i, j int) bool {
		pi, oki := preferred[order[i]]
		pj, okj := preferred[order[j]]
		if oki && okj {
			return pi < pj
		}
		if oki != okj {
			return oki
		}
		return order[i] < order[j]
	})
}

// evaluateCostAllocation serves POST /api/cost-allocation/evaluate (read-only).
func (s *Server) evaluateCostAllocation(w http.ResponseWriter, r *http.Request) {
	var req costAllocationHTTPRequest
	if err := decodeBody(w, r, &req, maxWorkbenchRequestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid cost allocation request")
		return
	}
	rows := req.Rows
	currency := req.Currency
	intervalHours := req.IntervalHours
	basis := req.Basis
	if req.OpenCostFrame != nil {
		frameRows, frameCur, frameHours, frameBasis, err := DecodeOpenCostFrameRows(req.OpenCostFrame)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rows = frameRows
		if currency == "" {
			currency = frameCur
		}
		if intervalHours == 0 {
			intervalHours = frameHours
		}
		if basis == "" {
			basis = frameBasis
		}
	}
	ledger, err := BuildIntervalCostAllocationLedger(
		currency,
		intervalHours,
		basis,
		req.WindowLabel,
		rows,
		req.Outcomes,
	)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ledger)
}
