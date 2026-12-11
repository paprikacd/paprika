package insights

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

// NormalizedProfileStack matches the TypeScript ProfileStackEntry schema in profile-comparison.ts.
type NormalizedProfileStack struct {
	Stack            []string `json:"stack"`
	ExclusiveSamples int64    `json:"exclusiveSamples"`
	RawAddress       string   `json:"rawAddress,omitempty"`
}

// NormalizedProfileCapture matches the TypeScript ProfileCaptureInput schema in profile-comparison.ts.
type NormalizedProfileCapture struct {
	ID                     string                   `json:"id"`
	Role                   string                   `json:"role"`
	Label                  string                   `json:"label"`
	SourceKind             string                   `json:"sourceKind"`
	SourceLabel            string                   `json:"sourceLabel"`
	ProfileType            string                   `json:"profileType"`
	Unit                   string                   `json:"unit"`
	SampleWeightMs         float64                  `json:"sampleWeightMs"`
	CaptureDurationSeconds int                      `json:"captureDurationSeconds"`
	Requests               *int64                   `json:"requests,omitempty"`
	BuildID                string                   `json:"buildId,omitempty"`
	SymbolStatus           string                   `json:"symbolStatus"`
	Partial                bool                     `json:"partial,omitempty"`
	PartialReason          string                   `json:"partialReason,omitempty"`
	Stacks                 []NormalizedProfileStack `json:"stacks"`
}

// LiveProfileQueryRequest specifies one bounded authorized profile fetch for comparison.
type LiveProfileQueryRequest struct {
	ID          string
	Role        string // "control" or "canary"
	Label       string
	ProviderID  string
	Config      json.RawMessage
	Credentials []byte
	Query       string
	Start       time.Time
	End         time.Time
	MaxNodes    int
	Requests    *int64
}

type frameColumnAccessor struct {
	idx map[string]int
}

func newFrameColumnAccessor(cols []dataframe.Column) frameColumnAccessor {
	idx := make(map[string]int, len(cols))
	for i, c := range cols {
		idx[c.Key] = i
	}
	return frameColumnAccessor{idx: idx}
}

func (a frameColumnAccessor) str(row []any, key string) string {
	i, ok := a.idx[key]
	if !ok || i >= len(row) || row[i] == nil {
		return ""
	}
	if s, isStr := row[i].(string); isStr {
		return s
	}
	return ""
}

func (a frameColumnAccessor) num(row []any, key string) float64 {
	i, ok := a.idx[key]
	if !ok || i >= len(row) || row[i] == nil {
		return 0
	}
	switch v := row[i].(type) {
	case float64:
		return v
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case int64:
		return float64(v)
	}
	return 0
}

func (a frameColumnAccessor) flag(row []any, key string) bool {
	i, ok := a.idx[key]
	if !ok || i >= len(row) || row[i] == nil {
		return false
	}
	if b, isBool := row[i].(bool); isBool {
		return b
	}
	return false
}

type profileFrameMeta struct {
	profileType  string
	unit         string
	sampleRate   float64
	buildID      string
	symbolStatus string
	durationSec  int
}

func readProfileFrameMeta(acc frameColumnAccessor, rows [][]any, fallbackDurationSec int) profileFrameMeta {
	meta := profileFrameMeta{
		profileType:  "cpu",
		unit:         "samples",
		sampleRate:   100.0,
		symbolStatus: "symbolized",
		durationSec:  max(fallbackDurationSec, 1),
	}
	if len(rows) == 0 {
		return meta
	}
	first := rows[0]
	if pt := acc.str(first, "profile_type"); pt != "" {
		meta.profileType = pt
	}
	if u := acc.str(first, "unit"); u != "" {
		meta.unit = u
	}
	if sr := acc.num(first, "sample_rate_hz"); sr > 0 {
		meta.sampleRate = sr
	}
	meta.buildID = acc.str(first, "build_id")
	if ss := acc.str(first, "symbol_status"); ss != "" {
		meta.symbolStatus = ss
	}
	if d := int(acc.num(first, "duration_seconds")); d > 0 {
		meta.durationSec = d
	}
	return meta
}

// DecodeProfileFrame converts a gateway Pyroscope dataframe.Frame (returned on SignalRecords)
// into the canonical NormalizedProfileCapture shared by live and imported comparisons.
func DecodeProfileFrame(
	frame *dataframe.Frame,
	id, role, label, providerID string,
	fallbackDurationSec int,
	requests *int64,
) (*NormalizedProfileCapture, error) {
	if frame == nil {
		return nil, errors.New("profile record frame is required")
	}
	if role != "control" && role != "canary" {
		return nil, fmt.Errorf("invalid profile role %q", role)
	}
	acc := newFrameColumnAccessor(frame.Columns)
	meta := readProfileFrameMeta(acc, frame.Rows, fallbackDurationSec)
	partial := frame.Truncated

	stacks := make([]NormalizedProfileStack, 0, len(frame.Rows))
	for _, row := range frame.Rows {
		if acc.flag(row, "partial") {
			partial = true
		}
		callPath := acc.str(row, "call_path")
		if callPath == "" {
			callPath = acc.str(row, "frame")
		}
		if callPath == "" {
			continue
		}
		stacks = append(stacks, NormalizedProfileStack{
			Stack:            strings.Split(callPath, ";"),
			ExclusiveSamples: int64(acc.num(row, "exclusive_samples")),
			RawAddress:       acc.str(row, "raw_address"),
		})
	}

	sourceLabel := fmt.Sprintf("Pyroscope (%s)", providerID)
	if providerID == "" {
		sourceLabel = "Pyroscope (authorized live)"
	}
	partialReason := ""
	if partial {
		partialReason = "Pyroscope response was truncated to the bounded node/row limit."
	}

	return &NormalizedProfileCapture{
		ID:                     id,
		Role:                   role,
		Label:                  label,
		SourceKind:             "live",
		SourceLabel:            sourceLabel,
		ProfileType:            meta.profileType,
		Unit:                   meta.unit,
		SampleWeightMs:         1000.0 / meta.sampleRate,
		CaptureDurationSeconds: meta.durationSec,
		Requests:               requests,
		BuildID:                meta.buildID,
		SymbolStatus:           meta.symbolStatus,
		Partial:                partial,
		PartialReason:          partialReason,
		Stacks:                 stacks,
	}, nil
}

func validateProfileFetchInputs(conn connector.Connector, req *LiveProfileQueryRequest) (connector.State, error) {
	if conn == nil {
		return connector.StateNotConfigured, errors.New("profile connector is not configured")
	}
	if req == nil || (req.Role != "control" && req.Role != "canary") {
		return connector.StateError, errors.New("valid control or canary profile request is required")
	}
	return connector.StateOK, nil
}

// FetchAuthorizedProfile executes a bounded, cancellable live profile query through the Pyroscope
// connector and normalizes its dataframe.Frame into the exact canonical ProfileCaptureInput
// structure consumed by #223's differential comparison model.
func FetchAuthorizedProfile(
	ctx context.Context,
	conn connector.Connector,
	req *LiveProfileQueryRequest,
) (*NormalizedProfileCapture, connector.State, error) {
	if state, err := validateProfileFetchInputs(conn, req); err != nil {
		return nil, state, err
	}
	res, err := conn.Query(ctx, connector.QueryRequest{
		Signal:      connector.SignalRecords,
		Config:      req.Config,
		Credentials: req.Credentials,
		Query:       req.Query,
		Range:       connector.TimeRange{Start: req.Start, End: req.End},
		Limit:       req.MaxNodes,
	})
	if err != nil {
		state := connector.StateError
		if res != nil && res.State != "" {
			state = res.State
		}
		return nil, state, fmt.Errorf("query profile connector: %w", err)
	}
	if res.State != connector.StateOK {
		return nil, res.State, errors.New(res.Reason)
	}

	frame, err := dataframe.Decode(res.Data)
	if err != nil {
		return nil, connector.StateError, fmt.Errorf("decode profile frame: %w", err)
	}
	durationSec := int(req.End.Sub(req.Start).Seconds())
	capture, err := DecodeProfileFrame(frame, req.ID, req.Role, req.Label, req.ProviderID, durationSec, req.Requests)
	if err != nil {
		return nil, connector.StateError, err
	}
	return capture, connector.StateOK, nil
}
