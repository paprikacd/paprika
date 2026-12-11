package insights

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/pyroscope"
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

// FetchAuthorizedProfile executes a bounded, cancellable live profile query through the Pyroscope
// connector and normalizes it into the exact canonical ProfileCaptureInput structure consumed by
// #223's differential comparison model.
func FetchAuthorizedProfile(
	ctx context.Context,
	conn connector.Connector,
	req LiveProfileQueryRequest,
) (*NormalizedProfileCapture, connector.State, error) {
	if conn == nil {
		return nil, connector.StateNotConfigured, errors.New("profile connector is not configured")
	}
	if req.Role != "control" && req.Role != "canary" {
		return nil, connector.StateError, fmt.Errorf("invalid profile role %q", req.Role)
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
		return nil, state, err
	}
	if res.State != connector.StateOK {
		return nil, res.State, errors.New(res.Reason)
	}

	decoded, err := pyroscope.DecodeRenderResponse(res.Data)
	if err != nil {
		return nil, connector.StateError, err
	}

	sampleWeightMs := 1000.0 / decoded.SampleRate
	durationSec := int(req.End.Sub(req.Start).Seconds())
	if durationSec <= 0 {
		durationSec = 1
	}

	stacks := make([]NormalizedProfileStack, 0, len(decoded.Stacks))
	for _, s := range decoded.Stacks {
		stacks = append(stacks, NormalizedProfileStack{
			Stack:            s.Stack,
			ExclusiveSamples: s.ExclusiveSamples,
			RawAddress:       s.RawAddress,
		})
	}

	sourceLabel := fmt.Sprintf("Pyroscope (%s)", req.ProviderID)
	if req.ProviderID == "" {
		sourceLabel = "Pyroscope (authorized live)"
	}

	return &NormalizedProfileCapture{
		ID:                     req.ID,
		Role:                   req.Role,
		Label:                  req.Label,
		SourceKind:             "live",
		SourceLabel:            sourceLabel,
		ProfileType:            decoded.ProfileType,
		Unit:                   decoded.Units,
		SampleWeightMs:         sampleWeightMs,
		CaptureDurationSeconds: durationSec,
		Requests:               req.Requests,
		BuildID:                decoded.BuildID,
		SymbolStatus:           decoded.SymbolStatus,
		Partial:                decoded.Partial,
		PartialReason:          decoded.PartialNote,
		Stacks:                 stacks,
	}, connector.StateOK, nil
}
