// Package pyroscope implements a bounded, authorized connector.Connector for
// Grafana Pyroscope's HTTP render API (/pyroscope/render), decoding validated
// Flamebearer v1 and Querier FlameGraph JSON responses into canonical profile
// payloads without assuming unsettled OTel Profiles Alpha wire formats.
package pyroscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/httphelp"
)

const (
	// ProviderName identifies this authorized live profile source.
	ProviderName = "pyroscope"

	pathRender       = "/pyroscope/render"
	defaultMaxNodes  = 1024
	minMaxNodes      = 64
	maxAllowedNodes  = 4096
	maxQueryWindow   = 24 * time.Hour
	maxResponseBytes = 4 << 20 // 4 MiB hard bound against unbounded profile fetches
)

// Pyroscope is a stateless authorized profile connector.
type Pyroscope struct {
	// Transport optionally overrides the HTTP RoundTripper (used in unit tests).
	Transport http.RoundTripper
}

// New returns a Pyroscope connector.
func New() connector.Connector { return Pyroscope{} }

// Descriptor advertises this connector's capabilities.
func (Pyroscope) Descriptor() connector.Descriptor {
	return connector.Descriptor{
		Name:        ProviderName,
		Signals:     []connector.Signal{connector.SignalRecords},
		NeedsEgress: true,
	}
}

// ValidateConfig checks endpoint/header config using the shared httphelp schema.
func (Pyroscope) ValidateConfig(config json.RawMessage) error {
	if err := httphelp.ValidateConfig(config); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	return nil
}

// Query runs a bounded, authorized Pyroscope profile render fetch.
//
//nolint:gocritic // QueryRequest travels by value by design.
func (p Pyroscope) Query(ctx context.Context, req connector.QueryRequest) (*connector.QueryResult, error) {
	if req.Signal != connector.SignalRecords {
		return unsupported("pyroscope connector supplies bounded profile records only")
	}
	cfg, err := httphelp.ParseConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("pyroscope: %w", err)
	}

	query := strings.TrimSpace(req.Query)
	if query == "" {
		return unsupported("a Pyroscope profile selector query is required")
	}
	if req.Range.Start.IsZero() || req.Range.End.IsZero() || !req.Range.End.After(req.Range.Start) {
		return unsupported("a valid non-empty time range is required for profile queries")
	}
	if req.Range.End.Sub(req.Range.Start) > maxQueryWindow {
		return unsupported("profile query window exceeds the 24h maximum bound")
	}

	maxNodes := clampMaxNodes(req.Limit)
	params := url.Values{
		"query":     []string{query},
		"from":      []string{strconv.FormatInt(req.Range.Start.Unix(), 10)},
		"until":     []string{strconv.FormatInt(req.Range.End.Unix(), 10)},
		"format":    []string{"json"},
		"max-nodes": []string{strconv.Itoa(maxNodes)},
	}

	raw, state, reason := p.fetchBounded(ctx, cfg, params, req.Credentials)
	if state != connector.StateOK {
		return &connector.QueryResult{State: state, Reason: reason}, nil
	}

	// Validate the wire payload before handing it to callers.
	if _, err := DecodeRenderResponse(raw); err != nil {
		return &connector.QueryResult{
			State:  connector.StateError,
			Reason: fmt.Sprintf("invalid Pyroscope profile payload: %s", err.Error()),
		}, nil
	}

	return &connector.QueryResult{
		State: connector.StateOK,
		Data:  raw,
	}, nil
}

func clampMaxNodes(requested int) int {
	if requested <= 0 {
		return defaultMaxNodes
	}
	if requested < minMaxNodes {
		return minMaxNodes
	}
	if requested > maxAllowedNodes {
		return maxAllowedNodes
	}
	return requested
}

func (p Pyroscope) fetchBounded(
	ctx context.Context,
	cfg httphelp.Config,
	params url.Values,
	creds []byte,
) (json.RawMessage, connector.State, string) {
	base, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/") + pathRender)
	if err != nil {
		return nil, connector.StateError, "invalid Pyroscope endpoint configuration"
	}
	base.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, connector.StateError, "unable to build Pyroscope request"
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	if token := strings.TrimSpace(string(creds)); token != "" {
		if strings.HasPrefix(strings.ToLower(token), "bearer ") || strings.HasPrefix(strings.ToLower(token), "basic ") {
			httpReq.Header.Set("Authorization", token)
		} else {
			httpReq.Header.Set("Authorization", "Bearer "+token)
		}
	}

	client := &http.Client{
		Transport: p.Transport,
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, connector.StateError, "profile query cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, connector.StateError, "profile query timed out"
		}
		return nil, connector.StateError, "profile backend request failed"
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, connector.StateForbidden, "profile backend refused credentials"
	case resp.StatusCode == http.StatusNotFound:
		return nil, connector.StateNotAvailable, "requested profile was not found"
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, connector.StateError, fmt.Sprintf("profile backend returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, connector.StateError, "failed reading profile response body"
	}
	if len(body) > maxResponseBytes {
		return nil, connector.StateError, "profile response exceeded 4 MiB bound"
	}
	return json.RawMessage(body), connector.StateOK, ""
}

func unsupported(reason string) (*connector.QueryResult, error) {
	return &connector.QueryResult{
		State:  connector.StateNotAvailable,
		Reason: reason,
	}, fmt.Errorf("%w: %s", connector.ErrUnsupported, reason)
}

// DecodedStack is one validated exclusive leaf stack decoded from a Pyroscope wire response.
type DecodedStack struct {
	Stack            []string `json:"stack"`
	ExclusiveSamples int64    `json:"exclusiveSamples"`
	RawAddress       string   `json:"rawAddress,omitempty"`
}

// DecodedProfile is the validated wire-level profile extracted from Flamebearer v1 JSON.
type DecodedProfile struct {
	AppName      string         `json:"appName"`
	SpyName      string         `json:"spyName"`
	ProfileType  string         `json:"profileType"`
	Units        string         `json:"units"`
	SampleRate   float64        `json:"sampleRate"`
	TotalTicks   int64          `json:"totalTicks"`
	Partial      bool           `json:"partial"`
	PartialNote  string         `json:"partialNote,omitempty"`
	BuildID      string         `json:"buildId,omitempty"`
	SymbolStatus string         `json:"symbolStatus"`
	Stacks       []DecodedStack `json:"stacks"`
}

type flamebearerEnvelope struct {
	Version     int `json:"version"`
	Flamebearer struct {
		Names    []string  `json:"names"`
		Levels   [][]int64 `json:"levels"`
		NumTicks int64     `json:"numTicks"`
	} `json:"flamebearer"`
	Metadata struct {
		Format     string  `json:"format"`
		AppName    string  `json:"appName"`
		Name       string  `json:"name"`
		SpyName    string  `json:"spyName"`
		Units      string  `json:"units"`
		SampleRate float64 `json:"sampleRate"`
		BuildID    string  `json:"buildId"`
		Truncated  bool    `json:"truncated"`
	} `json:"metadata"`
}

type flamebearerFrameNode struct {
	start  int64
	total  int64
	self   int64
	label  string
	parent *flamebearerFrameNode
}

// DecodeRenderResponse validates and decodes a Pyroscope Flamebearer v1 single profile.
func DecodeRenderResponse(raw []byte) (*DecodedProfile, error) {
	var env flamebearerEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("malformed JSON: %w", err)
	}
	if env.Version != 0 && env.Version != 1 {
		return nil, fmt.Errorf("unsupported flamebearer version %d", env.Version)
	}
	if env.Metadata.Format != "" && env.Metadata.Format != "single" {
		return nil, fmt.Errorf("only single flamebearer profiles are supported (got %q)", env.Metadata.Format)
	}
	if len(env.Flamebearer.Names) == 0 && env.Flamebearer.NumTicks > 0 {
		return nil, errors.New("non-zero profile missing symbol table")
	}
	if len(env.Flamebearer.Names) > 20000 {
		return nil, errors.New("profile exceeds 20,000 symbol bound")
	}
	if len(env.Flamebearer.Levels) > 129 {
		return nil, errors.New("profile exceeds 128 stack depth bound")
	}

	perDepth := make([][]*flamebearerFrameNode, len(env.Flamebearer.Levels))
	var stacks []DecodedStack
	var sumExclusive int64
	rawAddrCount := 0
	symbolizedCount := 0

	for depth, level := range env.Flamebearer.Levels {
		if len(level)%4 != 0 {
			return nil, fmt.Errorf("level %d must have 4 integers per frame", depth)
		}
		var prevEnd int64
		row := make([]*flamebearerFrameNode, 0, len(level)/4)
		for i := 0; i < len(level); i += 4 {
			delta := level[i]
			total := level[i+1]
			self := level[i+2]
			nameIdx := level[i+3]
			if total < 0 || self < 0 || self > total {
				return nil, fmt.Errorf("invalid frame accounting at depth %d", depth)
			}
			if nameIdx < 0 || int(nameIdx) >= len(env.Flamebearer.Names) {
				return nil, fmt.Errorf("symbol index %d out of range", nameIdx)
			}
			start := prevEnd + delta
			prevEnd = start + total
			var parent *flamebearerFrameNode
			if depth > 0 {
				for _, cand := range perDepth[depth-1] {
					if start >= cand.start && start+total <= cand.start+cand.total {
						parent = cand
						break
					}
				}
				if parent == nil {
					return nil, fmt.Errorf("frame %q at depth %d has no containing parent", env.Flamebearer.Names[nameIdx], depth)
				}
			}
			node := &flamebearerFrameNode{
				start:  start,
				total:  total,
				self:   self,
				label:  env.Flamebearer.Names[nameIdx],
				parent: parent,
			}
			row = append(row, node)

			if self > 0 {
				path := buildStackPath(node)
				rawAddr := ""
				if strings.HasPrefix(node.label, "0x") {
					rawAddr = node.label
					rawAddrCount++
				} else {
					symbolizedCount++
				}
				stacks = append(stacks, DecodedStack{
					Stack:            path,
					ExclusiveSamples: self,
					RawAddress:       rawAddr,
				})
				sumExclusive += self
			}
		}
		perDepth[depth] = row
	}

	if env.Flamebearer.NumTicks > 0 && sumExclusive != env.Flamebearer.NumTicks {
		return nil, fmt.Errorf("exclusive sample total (%d) does not reconcile with numTicks (%d)", sumExclusive, env.Flamebearer.NumTicks)
	}

	profileType, unit := classifyPyroscopeUnit(env.Metadata.Units)
	sampleRate := env.Metadata.SampleRate
	if sampleRate <= 0 {
		sampleRate = 100
	}
	appName := env.Metadata.AppName
	if appName == "" {
		appName = env.Metadata.Name
	}

	symbolStatus := "symbolized"
	if rawAddrCount > 0 && symbolizedCount > 0 {
		symbolStatus = "partial_symbols"
	} else if rawAddrCount > 0 {
		symbolStatus = "raw_addresses"
	}

	partial := env.Metadata.Truncated
	partialNote := ""
	if partial {
		partialNote = "Pyroscope truncated nodes to max-nodes limit."
	}

	return &DecodedProfile{
		AppName:      appName,
		SpyName:      env.Metadata.SpyName,
		ProfileType:  profileType,
		Units:        unit,
		SampleRate:   sampleRate,
		TotalTicks:   env.Flamebearer.NumTicks,
		Partial:      partial,
		PartialNote:  partialNote,
		BuildID:      env.Metadata.BuildID,
		SymbolStatus: symbolStatus,
		Stacks:       stacks,
	}, nil
}

func buildStackPath(leaf *flamebearerFrameNode) []string {
	var rev []string
	for cur := leaf; cur != nil; cur = cur.parent {
		rev = append(rev, cur.label)
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	// Strip synthetic flamebearer "total" wrapper if present so call path starts at root frame.
	if len(rev) > 1 && rev[0] == "total" {
		return rev[1:]
	}
	return rev
}

func classifyPyroscopeUnit(rawUnit string) (profileType, canonicalUnit string) {
	switch strings.ToLower(strings.TrimSpace(rawUnit)) {
	case "", "samples", "cpu", "nanoseconds", "milliseconds":
		return "cpu", "samples"
	case "bytes":
		return "alloc_space", "bytes"
	case "objects":
		return "alloc_objects", "objects"
	case "goroutines":
		return "goroutines", "samples"
	default:
		return "cpu", strings.ToLower(strings.TrimSpace(rawUnit))
	}
}
