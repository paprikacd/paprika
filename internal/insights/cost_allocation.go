package insights

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// MaxCostAllocationWindowHours bounds interval-aware cost queries to 7 days.
	MaxCostAllocationWindowHours = 24 * 7
	maxOpenCostResponseBytes     = 4 << 20
)

// CostAllocationBasis distinguishes estimates from provider invoices.
type CostAllocationBasis string

const (
	CostBasisListPriceAllocation CostAllocationBasis = "list_price_allocation"
	CostBasisProviderBilling     CostAllocationBasis = "provider_billing"
	CostBasisSyntheticAllocation CostAllocationBasis = "synthetic_allocation"
)

// CostAllocationCategoryRow represents one reconciled category split across cohorts + unallocated.
type CostAllocationCategoryRow struct {
	Category       string  `json:"category"`
	Control        float64 `json:"control"`
	Canary         float64 `json:"canary"`
	Unallocated    float64 `json:"unallocated"`
	Total          float64 `json:"total"`
	AllocationRule string  `json:"allocationRule,omitempty"`
}

// CostOutcomePopulations supplies compatible business outcome denominators for release unit economics.
type CostOutcomePopulations struct {
	ControlAttempts    *int64 `json:"controlAttempts,omitempty"`
	CanaryAttempts     *int64 `json:"canaryAttempts,omitempty"`
	ControlCompletions *int64 `json:"controlCompletions,omitempty"`
	CanaryCompletions  *int64 `json:"canaryCompletions,omitempty"`
	Retries            int64  `json:"retries"`
	WindowCompatible   bool   `json:"windowCompatible"`
}

// UnitCostComparison holds per-1,000-unit economics (nil when denominator is missing/zero or incompatible).
type UnitCostComparison struct {
	Available       bool     `json:"available"`
	ControlPer1000  *float64 `json:"controlPer1000,omitempty"`
	CanaryPer1000   *float64 `json:"canaryPer1000,omitempty"`
	IncreasePercent *float64 `json:"increasePercent,omitempty"`
	UnavailableNote string   `json:"unavailableNote,omitempty"`
}

// IntervalCostAllocationLedger is an interval-aware cost ledger. It intentionally has NO monthlyAmount
// field so bounded-interval allocations (e.g. 24h) can never be stored as or rescaled to monthly spend.
type IntervalCostAllocationLedger struct {
	Currency                          string                      `json:"currency"`
	IntervalHours                     int                         `json:"intervalHours"`
	Basis                             CostAllocationBasis         `json:"basis"`
	WindowLabel                       string                      `json:"windowLabel,omitempty"`
	Rows                              []CostAllocationCategoryRow `json:"rows"`
	ControlTotal                      float64                     `json:"controlTotal"`
	CanaryTotal                       float64                     `json:"canaryTotal"`
	UnallocatedTotal                  float64                     `json:"unallocatedTotal"`
	GrandTotal                        float64                     `json:"grandTotal"`
	Reconciles                        bool                        `json:"reconciles"`
	UnallocatedIncludedInCohortRatios bool                        `json:"unallocatedIncludedInCohortRatios"`
	Per1000Attempts                   UnitCostComparison          `json:"per1000Attempts"`
	Per1000Completions                UnitCostComparison          `json:"per1000Completions"`
}

func round6(v float64) float64 {
	return math.Round(v*1_000_000) / 1_000_000
}

func round4(v float64) float64 {
	return math.Round(v*10_000) / 10_000
}

func computePer1000(controlCost, canaryCost float64, ctrlDenom, canDenom *int64, windowCompat bool, label string) UnitCostComparison {
	if !windowCompat {
		return UnitCostComparison{
			Available:       false,
			UnavailableNote: fmt.Sprintf("Outcome window incompatible with allocation interval for %s.", label),
		}
	}
	if ctrlDenom == nil || canDenom == nil || *ctrlDenom <= 0 || *canDenom <= 0 {
		return UnitCostComparison{
			Available:       false,
			UnavailableNote: fmt.Sprintf("Missing or zero %s denominator; unit cost is unavailable.", label),
		}
	}
	ctrlPerK := (controlCost / float64(*ctrlDenom)) * 1000.0
	canPerK := (canaryCost / float64(*canDenom)) * 1000.0
	if !isFinite(ctrlPerK) || !isFinite(canPerK) || ctrlPerK <= 0 {
		return UnitCostComparison{
			Available:       false,
			UnavailableNote: fmt.Sprintf("Unable to compute finite %s ratio.", label),
		}
	}
	incPct := ((canPerK - ctrlPerK) / ctrlPerK) * 100.0
	cVal := round6(ctrlPerK)
	kVal := round6(canPerK)
	iVal := round4(incPct)
	return UnitCostComparison{
		Available:       true,
		ControlPer1000:  &cVal,
		CanaryPer1000:   &kVal,
		IncreasePercent: &iVal,
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// BuildIntervalCostAllocationLedger reconciles categories, keeps unallocated spend strictly excluded
// from cohort ratios, and computes denominator-aware unit economics.
func BuildIntervalCostAllocationLedger(
	currency string,
	intervalHours int,
	basis CostAllocationBasis,
	windowLabel string,
	rows []CostAllocationCategoryRow,
	outcomes CostOutcomePopulations,
) (*IntervalCostAllocationLedger, error) {
	if strings.TrimSpace(currency) == "" {
		return nil, errors.New("currency is required")
	}
	if intervalHours <= 0 || intervalHours > MaxCostAllocationWindowHours {
		return nil, fmt.Errorf("intervalHours must be in [1, %d]", MaxCostAllocationWindowHours)
	}
	if basis == "" {
		return nil, errors.New("cost allocation basis is required")
	}

	var ctrlTotal, canTotal, unallocTotal, grandTotal float64
	reconciles := true
	normalized := make([]CostAllocationCategoryRow, 0, len(rows))

	for _, r := range rows {
		if !isFinite(r.Control) || !isFinite(r.Canary) || !isFinite(r.Unallocated) || r.Control < 0 || r.Canary < 0 || r.Unallocated < 0 {
			return nil, fmt.Errorf("invalid cost figures for category %q", r.Category)
		}
		rowSum := round6(r.Control + r.Canary + r.Unallocated)
		if r.Total > 0 && math.Abs(r.Total-rowSum) > 1e-4 {
			reconciles = false
		}
		r.Total = rowSum
		normalized = append(normalized, r)
		ctrlTotal += r.Control
		canTotal += r.Canary
		unallocTotal += r.Unallocated
		grandTotal += rowSum
	}

	ctrlTotal = round6(ctrlTotal)
	canTotal = round6(canTotal)
	unallocTotal = round6(unallocTotal)
	grandTotal = round6(grandTotal)
	if math.Abs((ctrlTotal+canTotal+unallocTotal)-grandTotal) > 1e-4 {
		reconciles = false
	}

	// Unallocated cost is strictly excluded from cohort ratios.
	attempts := computePer1000(ctrlTotal, canTotal, outcomes.ControlAttempts, outcomes.CanaryAttempts, outcomes.WindowCompatible, "attempts")
	completions := computePer1000(ctrlTotal, canTotal, outcomes.ControlCompletions, outcomes.CanaryCompletions, outcomes.WindowCompatible, "completions")

	return &IntervalCostAllocationLedger{
		Currency:                          strings.ToUpper(strings.TrimSpace(currency)),
		IntervalHours:                     intervalHours,
		Basis:                             basis,
		WindowLabel:                       windowLabel,
		Rows:                              normalized,
		ControlTotal:                      ctrlTotal,
		CanaryTotal:                       canTotal,
		UnallocatedTotal:                  unallocTotal,
		GrandTotal:                        grandTotal,
		Reconciles:                        reconciles,
		UnallocatedIncludedInCohortRatios: false,
		Per1000Attempts:                   attempts,
		Per1000Completions:                completions,
	}, nil
}

// OpenCostAllocationRequest configures one bounded authorized OpenCost /allocation/compute query.
type OpenCostAllocationRequest struct {
	Endpoint      string
	Credentials   string
	Currency      string
	IntervalHours int
	ControlKey    string
	CanaryKey     string
	Outcomes      CostOutcomePopulations
	Transport     http.RoundTripper
}

type openCostEnvelope struct {
	Code int `json:"code"`
	Data []map[string]struct {
		CPUCost          float64 `json:"cpuCost"`
		RAMCost          float64 `json:"ramCost"`
		GPUCost          float64 `json:"gpuCost"`
		PVCost           float64 `json:"pvCost"`
		NetworkCost      float64 `json:"networkCost"`
		LoadBalancerCost float64 `json:"loadBalancerCost"`
		SharedCost       float64 `json:"sharedCost"`
		ExternalCost     float64 `json:"externalCost"`
	} `json:"data"`
}

// FetchOpenCostAllocation queries an authorized OpenCost /allocation/compute endpoint over a bounded
// interval, mapping __idle__/__unallocated__/unmatched entries strictly into Unallocated.
func FetchOpenCostAllocation(ctx context.Context, req OpenCostAllocationRequest) (*IntervalCostAllocationLedger, error) {
	if strings.TrimSpace(req.Endpoint) == "" {
		return nil, errors.New("opencost endpoint is required")
	}
	if req.IntervalHours <= 0 || req.IntervalHours > MaxCostAllocationWindowHours {
		return nil, fmt.Errorf("intervalHours must be in [1, %d]", MaxCostAllocationWindowHours)
	}
	u, err := url.Parse(strings.TrimRight(req.Endpoint, "/") + "/allocation/compute")
	if err != nil {
		return nil, fmt.Errorf("invalid opencost endpoint: %w", err)
	}
	q := url.Values{
		"window":      []string{fmt.Sprintf("%dh", req.IntervalHours)},
		"aggregate":   []string{"label:version"},
		"includeIdle": []string{"true"},
	}
	u.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Accept", "application/json")
	if tok := strings.TrimSpace(req.Credentials); tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}

	client := &http.Client{
		Transport: req.Transport,
		Timeout:   15 * time.Second,
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("opencost query failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("opencost backend refused credentials")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("opencost backend returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOpenCostResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxOpenCostResponseBytes {
		return nil, errors.New("opencost response exceeded 4 MiB bound")
	}

	var env openCostEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("malformed opencost payload: %w", err)
	}
	if len(env.Data) == 0 {
		return nil, errors.New("opencost returned no allocation sets")
	}

	compute := CostAllocationCategoryRow{Category: "Compute", AllocationRule: "OpenCost CPU+RAM+GPU allocation"}
	db := CostAllocationCategoryRow{Category: "Database", AllocationRule: "OpenCost persistent volume & external DB allocation"}
	net := CostAllocationCategoryRow{Category: "Network", AllocationRule: "OpenCost network & load-balancer allocation"}
	obs := CostAllocationCategoryRow{Category: "Observability", AllocationRule: "OpenCost shared telemetry & overhead allocation"}

	for _, bucket := range env.Data {
		for name, entry := range bucket {
			cCost := entry.CPUCost + entry.RAMCost + entry.GPUCost
			dCost := entry.PVCost + entry.ExternalCost
			nCost := entry.NetworkCost + entry.LoadBalancerCost
			oCost := entry.SharedCost
			switch name {
			case req.ControlKey:
				compute.Control += cCost
				db.Control += dCost
				net.Control += nCost
				obs.Control += oCost
			case req.CanaryKey:
				compute.Canary += cCost
				db.Canary += dCost
				net.Canary += nCost
				obs.Canary += oCost
			default:
				// __idle__, __unallocated__, and unmatched cohorts stay explicitly Unallocated.
				compute.Unallocated += cCost
				db.Unallocated += dCost
				net.Unallocated += nCost
				obs.Unallocated += oCost
			}
		}
	}

	currency := req.Currency
	if strings.TrimSpace(currency) == "" {
		currency = "USD"
	}

	return BuildIntervalCostAllocationLedger(
		currency,
		req.IntervalHours,
		CostBasisListPriceAllocation,
		fmt.Sprintf("%dh OpenCost window", req.IntervalHours),
		[]CostAllocationCategoryRow{compute, db, net, obs},
		req.Outcomes,
	)
}
