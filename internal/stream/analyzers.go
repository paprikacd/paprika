package stream

import (
	"math"
	"strings"
	"time"
)

// SignalMask is a compact bitmask over SignalKind values used for O(1)
// single-instruction dispatch of registered SignalAnalyzers.
type SignalMask uint32

const (
	SignalMaskK8sEvent SignalMask = 1 << iota
	SignalMaskK8sResource
	SignalMaskLog
	SignalMaskMetric
	SignalMaskTrace
	SignalMaskAlert
	SignalMaskRollout
	SignalMaskAnomaly

	// SignalMaskAll matches every stream signal kind.
	SignalMaskAll SignalMask = SignalMaskK8sEvent | SignalMaskK8sResource |
		SignalMaskLog | SignalMaskMetric | SignalMaskTrace |
		SignalMaskAlert | SignalMaskRollout | SignalMaskAnomaly
)

// SignalBit returns the SignalMask bit corresponding to kind, or 0 if unknown.
func SignalBit(kind SignalKind) SignalMask {
	switch kind {
	case SignalK8sEvent:
		return SignalMaskK8sEvent
	case SignalK8sResource:
		return SignalMaskK8sResource
	case SignalLog:
		return SignalMaskLog
	case SignalMetric:
		return SignalMaskMetric
	case SignalTrace:
		return SignalMaskTrace
	case SignalAlert:
		return SignalMaskAlert
	case SignalRollout:
		return SignalMaskRollout
	case SignalAnomaly:
		return SignalMaskAnomaly
	default:
		return 0
	}
}

// RolloutSummary exposes recent deployment context to SignalAnalyzers so custom
// detectors can score causality against active or recent rollouts.
type RolloutSummary struct {
	Summary   string
	Revision  string
	Timestamp time.Time
}

// AnomalySummary exposes lightweight active-incident state on the same entity
// to SignalAnalyzers without locking or cloning full evidence slices.
type AnomalySummary struct {
	ID              string
	Detector        string
	Severity        Severity
	Confidence      float64
	OccurrenceCount uint32
	SignalCount     int
}

// AnalysisContext provides read-only signal and causal context to a
// SignalAnalyzer invocation.
type AnalysisContext struct {
	Record        *Record
	FocusKey      string
	Now           time.Time
	RecentRollout *RolloutSummary
	ActiveAnomaly *AnomalySummary
}

// AnomalyCandidate is an issue or anomaly surfaced by a built-in or custom
// SignalAnalyzer before correlation into an AnomalyEvent.
type AnomalyCandidate struct {
	Detector      string
	Title         string
	Summary       string
	Severity      Severity
	Confidence    float64
	Metadata      map[string]string
	CausalityHint string
}

// SignalAnalyzer is an extensible, pluggable stream intelligence analyzer that
// inspects matching stream records inline and optionally surfaces an
// AnomalyCandidate for multi-signal correlation.
//
// Implementations must be safe for concurrent calls from multiple ingestion
// workers. Register via Detector.RegisterAnalyzer or Engine.RegisterAnalyzer.
type SignalAnalyzer interface {
	// Name returns a unique, stable identifier for the analyzer.
	Name() string
	// Signals returns the bitmask of SignalKinds this analyzer inspects.
	// Records whose SignalBit does not overlap are skipped in O(1).
	Signals() SignalMask
	// Analyze inspects ctx and returns a candidate anomaly or nil.
	Analyze(ctx *AnalysisContext) *AnomalyCandidate
}

// AnalyzerFunc adapts a plain function into a SignalAnalyzer.
type AnalyzerFunc struct {
	AnalyzerName string
	Mask         SignalMask
	Fn           func(ctx *AnalysisContext) *AnomalyCandidate
}

// Name implements SignalAnalyzer.
func (f AnalyzerFunc) Name() string { return f.AnalyzerName }

// Signals implements SignalAnalyzer.
func (f AnalyzerFunc) Signals() SignalMask { return f.Mask }

// Analyze implements SignalAnalyzer.
func (f AnalyzerFunc) Analyze(ctx *AnalysisContext) *AnomalyCandidate {
	if f.Fn == nil {
		return nil
	}
	return f.Fn(ctx)
}

type registeredAnalyzer struct {
	name     string
	mask     SignalMask
	analyzer SignalAnalyzer
}

func candidateFromPublic(analyzerName string, c *AnomalyCandidate) *detectionCandidate {
	if c == nil {
		return nil
	}
	det := strings.TrimSpace(c.Detector)
	if det == "" {
		det = analyzerName
	}
	sev := c.Severity
	if sev == 0 {
		sev = SeverityWarning
	}
	conf := c.Confidence
	if conf <= 0 {
		conf = 0.80
	} else if conf > 0.99 {
		conf = 0.99
	}
	var meta map[string]string
	if len(c.Metadata) > 0 {
		meta = make(map[string]string, len(c.Metadata))
		for k, v := range c.Metadata {
			meta[k] = v
		}
	}
	return &detectionCandidate{
		detector:      det,
		title:         c.Title,
		summary:       c.Summary,
		severity:      sev,
		confidence:    conf,
		metadata:      meta,
		causalityHint: c.CausalityHint,
	}
}

// combineCorroboratedConfidence merges two independent detector confidences
// using noisy-OR probability (1 - (1-a)*(1-b)), bounded to [max(a,b), 0.99].
func combineCorroboratedConfidence(existing, incoming float64) float64 {
	a := clampUnit(existing)
	b := clampUnit(incoming)
	combined := 1.0 - (1.0-a)*(1.0-b)
	combined = max(combined, max(a, b))
	if combined > 0.99 {
		combined = 0.99
	}
	return math.Round(combined*100) / 100
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 0.99 {
		return 0.99
	}
	return v
}

func appendCorroboratedDetector(ev *AnomalyEvent, detector string) {
	if detector == "" || detector == "correlated_incident" {
		return
	}
	if ev.Metadata == nil {
		ev.Metadata = make(map[string]string, 2)
	}
	existing := ev.Metadata["corroborated_detectors"]
	if existing == "" {
		if ev.Detector != "" && ev.Detector != "correlated_incident" && ev.Detector != detector {
			ev.Metadata["corroborated_detectors"] = ev.Detector + "," + detector
		} else {
			ev.Metadata["corroborated_detectors"] = detector
		}
		return
	}
	for part := range strings.SplitSeq(existing, ",") {
		if part == detector {
			return
		}
	}
	ev.Metadata["corroborated_detectors"] = existing + "," + detector
}
