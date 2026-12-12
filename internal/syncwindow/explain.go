package syncwindow

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	// DefaultForecastHorizon is the default bounded horizon used when a caller
	// does not request an explicit forecast duration.
	DefaultForecastHorizon = 24 * time.Hour

	// MaxForecastHorizon bounds forecast generation so pathological cron rules
	// (such as every-minute schedules) remain predictable and cheap to compute.
	MaxForecastHorizon = 7 * 24 * time.Hour

	// MaxForecastTransitions caps the number of transition boundaries evaluated
	// in a single forecast pass.
	MaxForecastTransitions = 2048

	// EligibilityNotice states the scope boundary of sync-window evaluation.
	EligibilityNotice = "Window eligibility reflects configured sync-window rules assuming unchanged configuration. It does not indicate release readiness, reserve an execution slot, establish queue position, or promise execution time."

	// ManualOverrideNotice explains how manual override relates to automatic policy.
	ManualOverrideNotice = "Manual sync overrides sync windows only when triggered through the separately authorized manual sync action; automatic sync and self-heal follow the combined window policy."
)

// DecisionCode classifies the combined sync-window decision without requiring
// callers to parse prose reasons.
type DecisionCode string

const (
	DecisionAllowedManualOverride DecisionCode = "ALLOWED_MANUAL_OVERRIDE"
	DecisionAllowedNoWindows      DecisionCode = "ALLOWED_NO_WINDOWS"
	DecisionAllowedNoStageMatch   DecisionCode = "ALLOWED_NO_STAGE_MATCH"
	DecisionAllowedWithinAllow    DecisionCode = "ALLOWED_WITHIN_ALLOW"
	DecisionAllowedNoActiveBlock  DecisionCode = "ALLOWED_NO_ACTIVE_BLOCK"
	DecisionBlockedActiveBlock    DecisionCode = "BLOCKED_ACTIVE_BLOCK"
	DecisionBlockedOutsideAllow   DecisionCode = "BLOCKED_OUTSIDE_ALLOW"
	DecisionBlockedInvalidConfig  DecisionCode = "BLOCKED_INVALID_CONFIG"
)

// ExplainOptions configures bounded sync-window explanation and forecasting.
type ExplainOptions struct {
	// Stage is the target stage name used to filter window stage scopes.
	Stage string
	// Now is the authoritative evaluation instant. Defaults to time.Now().UTC().
	Now time.Time
	// HorizonStart is the start of the forecast range. Defaults to Now.
	// When earlier than Now, HorizonEnd is still bounded to at most
	// HorizonStart + MaxForecastHorizon and must not precede Now.
	HorizonStart time.Time
	// Horizon is the forecast duration from HorizonStart. Defaults to
	// DefaultForecastHorizon and is capped at MaxForecastHorizon.
	Horizon time.Duration
	// Timezone overrides the display IANA timezone for formatting explanations.
	// When empty, the first applicable window's timezone is used, or UTC.
	Timezone string
	// Manual reflects whether the caller is inspecting a manual override.
	// Forecast intervals always describe automatic sync eligibility.
	Manual bool
}

// TimeSpan represents a half-open interval [Start, End).
type TimeSpan struct {
	Start              time.Time
	End                time.Time
	TruncatedAtHorizon bool
}

// ValidationError records a parse/configuration error on an applicable window.
type ValidationError struct {
	RuleIndex int
	Schedule  string
	Duration  string
	Timezone  string
	Message   string
}

// RuleExplanation describes one configured SyncWindow and its activity within
// the evaluated horizon.
type RuleExplanation struct {
	Index             int
	Kind              paprikav1.SyncWindowKind
	Schedule          string
	Duration          string
	Timezone          string
	EffectiveTimezone string
	Stages            []string
	AppliesToStage    bool
	Valid             bool
	Error             string
	ActiveAtEvaluated bool
	ActiveSpan        *TimeSpan
	NextSpan          *TimeSpan
	Occurrences       []TimeSpan
}

// Decision captures the combined sync-window decision at a specific instant.
type Decision struct {
	Allowed             bool
	Code                DecisionCode
	Reason              string
	NextTransition      *time.Time
	ActiveRuleIndexes   []int
	BlockingRuleIndexes []int
	AllowingRuleIndexes []int
}

// Transition records a rule start or end boundary considered inside the horizon.
type Transition struct {
	At          time.Time
	RuleIndexes []int
	Summary     string
}

// ForecastInterval describes one contiguous span with constant active rules
// and combined automatic-sync eligibility.
type ForecastInterval struct {
	Start               time.Time
	End                 time.Time
	Allowed             bool
	Code                DecisionCode
	Reason              string
	ActiveRuleIndexes   []int
	BlockingRuleIndexes []int
	AllowingRuleIndexes []int
	ContainsEvaluatedAt bool
}

// CombinedBlockSpan merges overlapping or abutting active Block intervals.
type CombinedBlockSpan struct {
	Start       time.Time
	End         time.Time
	RuleIndexes []int
}

// Explanation is the authoritative combined decision and bounded forecast for
// an Application's sync windows.
type Explanation struct {
	EvaluatedAt          time.Time
	HorizonStart         time.Time
	HorizonEnd           time.Time
	Stage                string
	EffectiveTimezone    string
	ManualOverride       bool
	Valid                bool
	ValidationErrors     []ValidationError
	Current              Decision
	Rules                []RuleExplanation
	Transitions          []Transition
	Intervals            []ForecastInterval
	CombinedBlocks       []CombinedBlockSpan
	CurrentEligible      *TimeSpan
	NextEligible         *TimeSpan
	Truncated            bool
	EligibilityNotice    string
	ManualOverrideNotice string
}

type indexedParsedWindow struct {
	index  int
	parsed parsedWindow
}

type boundaryEvent struct {
	at        time.Time
	ruleIndex int
	kind      paprikav1.SyncWindowKind
	schedule  string
	isStart   bool
}

// Explain evaluates the combined sync-window policy at opts.Now and computes
// an authoritative bounded forecast over [HorizonStart, HorizonEnd].
//
// Invalid applicable window configurations fail closed with Valid=false and
// empty forecast slices so callers never see fabricated schedules.
func (e *CronEvaluator) Explain(windows []paprikav1.SyncWindow, opts *ExplainOptions) Explanation {
	if opts == nil {
		opts = &ExplainOptions{}
	}
	now, start, end := normalizeForecastBounds(opts)

	exp := Explanation{
		Stage:                opts.Stage,
		ManualOverride:       opts.Manual,
		Valid:                true,
		EligibilityNotice:    EligibilityNotice,
		ManualOverrideNotice: ManualOverrideNotice,
	}

	displayLoc, displayTZ, tzErr := resolveDisplayTimezone(opts.Timezone, windows, opts.Stage)
	exp.EffectiveTimezone = displayTZ
	if tzErr != nil {
		exp.Valid = false
		exp.ValidationErrors = append(exp.ValidationErrors, ValidationError{
			RuleIndex: -1,
			Timezone:  opts.Timezone,
			Message:   tzErr.Error(),
		})
	}

	exp.EvaluatedAt = now.In(displayLoc)
	exp.HorizonStart = start.In(displayLoc)
	exp.HorizonEnd = end.In(displayLoc)

	rules, applicable, ruleErrs := e.parseAndAnnotateRules(windows, opts.Stage, now, displayLoc)
	exp.Rules = rules
	if len(ruleErrs) > 0 {
		exp.Valid = false
		exp.ValidationErrors = append(exp.ValidationErrors, ruleErrs...)
	}

	if !exp.Valid {
		exp.Current = invalidConfigDecision(exp.ValidationErrors[0].Message, opts.Manual)
		return exp
	}

	rawNextTransition := rawNextTransitionIn(e.IsSyncAllowed(windows, opts.Stage, now, opts.Manual), displayLoc)
	exp.Current = evaluateInstantDecision(applicable, len(windows), opts.Stage, now, opts.Manual, displayLoc, rawNextTransition)

	if len(windows) == 0 || len(applicable) == 0 {
		exp.Intervals = []ForecastInterval{unconstrainedInterval(len(windows), opts.Stage, exp.HorizonStart, exp.HorizonEnd, now)}
		if !now.Before(start) && now.Before(end) {
			exp.CurrentEligible = &TimeSpan{Start: exp.EvaluatedAt, End: exp.HorizonEnd, TruncatedAtHorizon: true}
		}
		return exp
	}

	bounds := collectHorizonBoundaries(applicable, exp.Rules, start, end, displayLoc)
	exp.HorizonEnd = bounds.effectiveEnd.In(displayLoc)
	exp.Transitions = bounds.transitions
	exp.Truncated = bounds.truncated
	exp.Intervals = buildForecastIntervals(applicable, bounds.occByRule, bounds.splitPoints, now, displayLoc)
	exp.CombinedBlocks = mergeCombinedBlocks(exp.Intervals)
	exp.CurrentEligible, exp.NextEligible = findEligibleIntervals(exp.Intervals, exp.EvaluatedAt, exp.HorizonEnd)
	return exp
}

func normalizeForecastBounds(opts *ExplainOptions) (now, start, end time.Time) {
	now = opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	horizon := opts.Horizon
	if horizon <= 0 {
		horizon = DefaultForecastHorizon
	}
	if horizon > MaxForecastHorizon {
		horizon = MaxForecastHorizon
	}

	start = opts.HorizonStart
	if start.IsZero() {
		start = now
	}
	end = start.Add(horizon)
	if end.Before(now) {
		end = now.Add(horizon)
	}
	if end.Sub(start) > MaxForecastHorizon {
		end = start.Add(MaxForecastHorizon)
	}
	return now, start, end
}

func (e *CronEvaluator) parseAndAnnotateRules(
	windows []paprikav1.SyncWindow,
	stage string,
	now time.Time,
	displayLoc *time.Location,
) ([]RuleExplanation, []indexedParsedWindow, []ValidationError) {
	rules := make([]RuleExplanation, len(windows))
	var applicable []indexedParsedWindow
	var validationErrors []ValidationError

	for i := range windows {
		w := &windows[i]
		applies := len(w.Stages) == 0 || slices.Contains(w.Stages, stage)
		effTZ := w.Timezone
		if effTZ == "" {
			effTZ = "UTC"
		}
		rule := RuleExplanation{
			Index:             i,
			Kind:              w.Kind,
			Schedule:          w.Schedule,
			Duration:          w.Duration,
			Timezone:          w.Timezone,
			EffectiveTimezone: effTZ,
			Stages:            slices.Clone(w.Stages),
			AppliesToStage:    applies,
			Valid:             true,
		}

		pw, err := e.parse(w)
		if err != nil {
			rule.Valid = false
			rule.Error = err.Error()
			if applies {
				validationErrors = append(validationErrors, ValidationError{
					RuleIndex: i,
					Schedule:  w.Schedule,
					Duration:  w.Duration,
					Timezone:  w.Timezone,
					Message:   err.Error(),
				})
			}
			rules[i] = rule
			continue
		}

		if applies {
			annotateApplicableRule(&rule, pw, now, displayLoc)
			applicable = append(applicable, indexedParsedWindow{index: i, parsed: pw})
		}
		rules[i] = rule
	}
	return rules, applicable, validationErrors
}

func annotateApplicableRule(rule *RuleExplanation, pw parsedWindow, now time.Time, displayLoc *time.Location) {
	active, spanStart, spanEnd := pw.activeAt(now)
	rule.ActiveAtEvaluated = active
	if active {
		rule.ActiveSpan = &TimeSpan{Start: spanStart.In(displayLoc), End: spanEnd.In(displayLoc)}
		nextStart := pw.nextOccurrenceAfter(spanStart)
		if !nextStart.IsZero() {
			rule.NextSpan = &TimeSpan{Start: nextStart.In(displayLoc), End: nextStart.Add(pw.duration).In(displayLoc)}
		}
		return
	}
	if !spanStart.IsZero() {
		rule.NextSpan = &TimeSpan{Start: spanStart.In(displayLoc), End: spanEnd.In(displayLoc)}
	}
}

func invalidConfigDecision(msg string, manual bool) Decision {
	if manual {
		return Decision{
			Allowed: true,
			Code:    DecisionAllowedManualOverride,
			Reason:  fmt.Sprintf("Manual sync override (note: invalid sync window configuration: %s)", msg),
		}
	}
	return Decision{
		Allowed: false,
		Code:    DecisionBlockedInvalidConfig,
		Reason:  "Blocked by invalid sync window configuration: " + msg,
	}
}

func rawNextTransitionIn(res Result, loc *time.Location) *time.Time {
	if res.NextTransition == nil {
		return nil
	}
	t := res.NextTransition.In(loc)
	return &t
}

func unconstrainedInterval(totalWindows int, stage string, start, end, now time.Time) ForecastInterval {
	code := DecisionAllowedNoWindows
	reason := "Eligible by window rules: no sync windows configured."
	if totalWindows > 0 {
		code = DecisionAllowedNoStageMatch
		reason = "Eligible by window rules: no configured sync windows apply to the unscoped target."
		if stage != "" {
			reason = fmt.Sprintf("Eligible by window rules: no configured sync windows apply to stage %q.", stage)
		}
	}
	return ForecastInterval{
		Start:               start,
		End:                 end,
		Allowed:             true,
		Code:                code,
		Reason:              reason,
		ContainsEvaluatedAt: !now.Before(start) && now.Before(end),
	}
}

type horizonBoundaries struct {
	occByRule    map[int][]TimeSpan
	splitPoints  []time.Time
	transitions  []Transition
	effectiveEnd time.Time
	truncated    bool
}

func collectHorizonBoundaries(
	applicable []indexedParsedWindow,
	rules []RuleExplanation,
	start, end time.Time,
	displayLoc *time.Location,
) horizonBoundaries {
	occByRule, effectiveEnd, truncated := collectRuleOccurrences(applicable, rules, start, end, displayLoc)
	boundaryEvents := buildBoundaryEventMap(applicable, occByRule, start, effectiveEnd, displayLoc)

	keys := sortedEventKeys(boundaryEvents)
	if len(keys) > MaxForecastTransitions {
		keys = keys[:MaxForecastTransitions]
		truncated = true
		capTime := boundaryEvents[keys[len(keys)-1]][0].at
		if capTime.Before(effectiveEnd) {
			effectiveEnd = capTime
		}
	}

	splitPoints, transitions := buildSplitPointsAndTransitions(keys, boundaryEvents, start, effectiveEnd, displayLoc)
	return horizonBoundaries{
		occByRule:    occByRule,
		splitPoints:  splitPoints,
		transitions:  transitions,
		effectiveEnd: effectiveEnd,
		truncated:    truncated,
	}
}

func collectRuleOccurrences(
	applicable []indexedParsedWindow,
	rules []RuleExplanation,
	start, end time.Time,
	displayLoc *time.Location,
) (map[int][]TimeSpan, time.Time, bool) {
	occByRule := make(map[int][]TimeSpan, len(applicable))
	effectiveEnd := end
	truncated := false
	for _, aw := range applicable {
		occs, hitCap := aw.parsed.occurrencesInRange(start, end, MaxForecastTransitions)
		if hitCap {
			truncated = true
			if len(occs) > 0 && occs[len(occs)-1].End.Before(effectiveEnd) {
				effectiveEnd = occs[len(occs)-1].End
			}
		}
		formatted := make([]TimeSpan, len(occs))
		for idx, occ := range occs {
			formatted[idx] = TimeSpan{Start: occ.Start.In(displayLoc), End: occ.End.In(displayLoc)}
		}
		occByRule[aw.index] = formatted
		rules[aw.index].Occurrences = formatted
	}
	return occByRule, effectiveEnd, truncated
}

func buildBoundaryEventMap(
	applicable []indexedParsedWindow,
	occByRule map[int][]TimeSpan,
	start, effectiveEnd time.Time,
	displayLoc *time.Location,
) map[int64][]boundaryEvent {
	boundaryEvents := make(map[int64][]boundaryEvent)
	for _, aw := range applicable {
		for _, occ := range occByRule[aw.index] {
			addBoundaryEvent(boundaryEvents, occ.Start, start, effectiveEnd, displayLoc, aw, true)
			addBoundaryEvent(boundaryEvents, occ.End, start, effectiveEnd, displayLoc, aw, false)
		}
	}
	return boundaryEvents
}

func sortedEventKeys(boundaryEvents map[int64][]boundaryEvent) []int64 {
	keys := make([]int64, 0, len(boundaryEvents))
	for k := range boundaryEvents {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

func buildSplitPointsAndTransitions(
	keys []int64,
	boundaryEvents map[int64][]boundaryEvent,
	start, effectiveEnd time.Time,
	displayLoc *time.Location,
) ([]time.Time, []Transition) {
	splitPoints := make([]time.Time, 0, len(keys)+2)
	splitPoints = append(splitPoints, start.In(displayLoc))
	transitions := make([]Transition, 0, len(keys))
	for _, k := range keys {
		evts := boundaryEvents[k]
		sortBoundaryEvents(evts)
		at := evts[0].at
		if at.After(effectiveEnd) {
			continue
		}
		if at.After(splitPoints[len(splitPoints)-1]) {
			splitPoints = append(splitPoints, at)
		}
		transitions = append(transitions, formatTransition(at, evts))
	}
	if effectiveEnd.After(splitPoints[len(splitPoints)-1]) {
		splitPoints = append(splitPoints, effectiveEnd.In(displayLoc))
	}
	return splitPoints, transitions
}

func addBoundaryEvent(
	events map[int64][]boundaryEvent,
	at, start, end time.Time,
	displayLoc *time.Location,
	aw indexedParsedWindow,
	isStart bool,
) {
	if !at.After(start) || at.After(end) {
		return
	}
	key := at.UTC().UnixNano()
	events[key] = append(events[key], boundaryEvent{
		at:        at.In(displayLoc),
		ruleIndex: aw.index,
		kind:      aw.parsed.kind,
		schedule:  aw.parsed.scheduleExpr,
		isStart:   isStart,
	})
}

func sortBoundaryEvents(evts []boundaryEvent) {
	sort.Slice(evts, func(i, j int) bool {
		if evts[i].ruleIndex != evts[j].ruleIndex {
			return evts[i].ruleIndex < evts[j].ruleIndex
		}
		return evts[i].isStart && !evts[j].isStart
	})
}

func formatTransition(at time.Time, evts []boundaryEvent) Transition {
	ruleIdxSet := make([]int, 0, len(evts))
	parts := make([]string, 0, len(evts))
	for _, ev := range evts {
		if !slices.Contains(ruleIdxSet, ev.ruleIndex) {
			ruleIdxSet = append(ruleIdxSet, ev.ruleIndex)
		}
		verb := "ends"
		if ev.isStart {
			verb = "starts"
		}
		parts = append(parts, fmt.Sprintf("%s rule #%d (%s) %s", strings.ToLower(string(ev.kind)), ev.ruleIndex+1, ev.schedule, verb))
	}
	return Transition{
		At:          at,
		RuleIndexes: ruleIdxSet,
		Summary:     strings.Join(parts, "; "),
	}
}

func buildForecastIntervals(
	applicable []indexedParsedWindow,
	occByRule map[int][]TimeSpan,
	splitPoints []time.Time,
	now time.Time,
	displayLoc *time.Location,
) []ForecastInterval {
	intervals := make([]ForecastInterval, 0, max(0, len(splitPoints)-1))
	for i := 0; i < len(splitPoints)-1; i++ {
		segStart := splitPoints[i]
		segEnd := splitPoints[i+1]
		if !segEnd.After(segStart) {
			continue
		}
		// Since every rule boundary is in splitPoints, active rule membership is
		// constant across [segStart, segEnd); evaluating at segStart is exact.
		dec := evaluateApplicableFromOccurrences(applicable, occByRule, segStart, displayLoc)
		intervals = append(intervals, ForecastInterval{
			Start:               segStart,
			End:                 segEnd,
			Allowed:             dec.Allowed,
			Code:                dec.Code,
			Reason:              dec.Reason,
			ActiveRuleIndexes:   dec.ActiveRuleIndexes,
			BlockingRuleIndexes: dec.BlockingRuleIndexes,
			AllowingRuleIndexes: dec.AllowingRuleIndexes,
			ContainsEvaluatedAt: !now.Before(segStart) && now.Before(segEnd),
		})
	}
	return intervals
}

func resolveDisplayTimezone(requested string, windows []paprikav1.SyncWindow, stage string) (*time.Location, string, error) {
	if requested != "" {
		loc, err := time.LoadLocation(requested)
		if err != nil {
			return time.UTC, "UTC", fmt.Errorf("display timezone %q: %w", requested, err)
		}
		return loc, requested, nil
	}
	for i := range windows {
		w := &windows[i]
		if len(w.Stages) > 0 && !slices.Contains(w.Stages, stage) {
			continue
		}
		if w.Timezone == "" {
			continue
		}
		loc, err := time.LoadLocation(w.Timezone)
		if err == nil {
			return loc, w.Timezone, nil
		}
	}
	return time.UTC, "UTC", nil
}

func (w parsedWindow) nextOccurrenceAfter(t time.Time) time.Time {
	loc := w.effectiveLocation(t)
	cur := t.In(loc)
	next := w.schedule.Next(cur)
	// Guard against any non-advancing schedule around repeated DST wall times.
	if !next.After(cur) {
		next = w.schedule.Next(cur.Add(time.Minute))
	}
	return next
}

func (w parsedWindow) effectiveLocation(fallback time.Time) *time.Location {
	loc := w.location
	if loc == nil {
		loc = time.UTC
	}
	if loc == time.Local {
		loc = fallback.Location()
	}
	return loc
}

// occurrencesInRange returns every half-open occurrence [start, start+duration)
// of w that overlaps [rangeStart, rangeEnd), advancing strictly monotonically
// across DST spring-forward gaps and fall-back repeated wall times.
func (w parsedWindow) occurrencesInRange(rangeStart, rangeEnd time.Time, maxCount int) ([]TimeSpan, bool) {
	loc := w.effectiveLocation(rangeStart)
	// Look back at least 48h + duration to stay safe across 25h DST fall-back
	// days and multi-hour durations.
	lookback := 48*time.Hour + w.duration
	cursor := rangeStart.In(loc).Add(-lookback)

	var out []TimeSpan
	seenStarts := make(map[int64]struct{})
	for {
		candidate := w.schedule.Next(cursor)
		if candidate.IsZero() {
			break
		}
		if !candidate.After(cursor) {
			cursor = cursor.Add(time.Minute)
			continue
		}
		if !candidate.Before(rangeEnd) {
			break
		}
		occEnd := candidate.Add(w.duration)
		if occEnd.After(rangeStart) {
			unixKey := candidate.UTC().UnixNano()
			if _, dup := seenStarts[unixKey]; !dup {
				seenStarts[unixKey] = struct{}{}
				out = append(out, TimeSpan{Start: candidate, End: occEnd})
				if len(out) >= maxCount {
					return out, true
				}
			}
		}
		cursor = candidate
	}
	return out, false
}

func evaluateInstantDecision(
	applicable []indexedParsedWindow,
	totalWindows int,
	stage string,
	now time.Time,
	manual bool,
	displayLoc *time.Location,
	rawNextTransition *time.Time,
) Decision {
	if manual {
		return Decision{
			Allowed:        true,
			Code:           DecisionAllowedManualOverride,
			Reason:         "Manual sync override bypasses sync windows for this explicit request.",
			NextTransition: rawNextTransition,
		}
	}
	if totalWindows == 0 {
		return Decision{
			Allowed: true,
			Code:    DecisionAllowedNoWindows,
			Reason:  "Eligible by window rules: no sync windows configured.",
		}
	}
	if len(applicable) == 0 {
		reason := fmt.Sprintf("Eligible by window rules: no sync windows apply to stage %q.", stage)
		if stage == "" {
			reason = "Eligible by window rules: no sync windows apply."
		}
		return Decision{
			Allowed: true,
			Code:    DecisionAllowedNoStageMatch,
			Reason:  reason,
		}
	}

	var active, blocking, allowing []int
	var blockEnds []time.Time
	hasAllow := false

	for _, aw := range applicable {
		if aw.parsed.kind == paprikav1.SyncWindowAllow {
			hasAllow = true
		}
		isActive, _, end := aw.parsed.activeAt(now)
		if !isActive {
			continue
		}
		active = append(active, aw.index)
		if aw.parsed.kind == paprikav1.SyncWindowBlock {
			blocking = append(blocking, aw.index)
			blockEnds = append(blockEnds, end.In(displayLoc))
		} else {
			allowing = append(allowing, aw.index)
		}
	}

	return buildCombinedDecision(applicable, hasAllow, active, blocking, allowing, blockEnds, rawNextTransition)
}

func evaluateApplicableFromOccurrences(
	applicable []indexedParsedWindow,
	occByRule map[int][]TimeSpan,
	instant time.Time,
	displayLoc *time.Location,
) Decision {
	var active, blocking, allowing []int
	var blockEnds []time.Time
	hasAllow := false

	for _, aw := range applicable {
		if aw.parsed.kind == paprikav1.SyncWindowAllow {
			hasAllow = true
		}
		for _, occ := range occByRule[aw.index] {
			if !instant.Before(occ.Start) && instant.Before(occ.End) {
				active = append(active, aw.index)
				if aw.parsed.kind == paprikav1.SyncWindowBlock {
					blocking = append(blocking, aw.index)
					blockEnds = append(blockEnds, occ.End.In(displayLoc))
				} else {
					allowing = append(allowing, aw.index)
				}
				break
			}
		}
	}

	return buildCombinedDecision(applicable, hasAllow, active, blocking, allowing, blockEnds, nil)
}

func buildCombinedDecision(
	applicable []indexedParsedWindow,
	hasAllow bool,
	active, blocking, allowing []int,
	blockEnds []time.Time,
	rawNextTransition *time.Time,
) Decision {
	byIndex := make(map[int]parsedWindow, len(applicable))
	for _, aw := range applicable {
		byIndex[aw.index] = aw.parsed
	}

	if len(blocking) > 0 {
		parts := make([]string, 0, len(blocking))
		for i, idx := range blocking {
			pw := byIndex[idx]
			part := fmt.Sprintf("block rule #%d (%s)", idx+1, pw.scheduleExpr)
			if i < len(blockEnds) {
				part = fmt.Sprintf("%s until %s", part, blockEnds[i].Format("15:04 MST"))
			}
			parts = append(parts, part)
		}
		reason := "Blocked by " + strings.Join(parts, " and ") + "."
		if len(allowing) > 0 {
			reason += " Block rules take precedence over active allow windows."
		}
		return Decision{
			Allowed:             false,
			Code:                DecisionBlockedActiveBlock,
			Reason:              reason,
			NextTransition:      rawNextTransition,
			ActiveRuleIndexes:   active,
			BlockingRuleIndexes: blocking,
			AllowingRuleIndexes: allowing,
		}
	}

	if len(allowing) > 0 {
		parts := make([]string, 0, len(allowing))
		for _, idx := range allowing {
			parts = append(parts, fmt.Sprintf("allow rule #%d (%s)", idx+1, byIndex[idx].scheduleExpr))
		}
		return Decision{
			Allowed:             true,
			Code:                DecisionAllowedWithinAllow,
			Reason:              "Eligible by window rules: within " + strings.Join(parts, " and ") + " with no active block.",
			NextTransition:      rawNextTransition,
			ActiveRuleIndexes:   active,
			AllowingRuleIndexes: allowing,
		}
	}

	if hasAllow {
		return Decision{
			Allowed:        false,
			Code:           DecisionBlockedOutsideAllow,
			Reason:         "Blocked: outside all configured allow windows.",
			NextTransition: rawNextTransition,
		}
	}

	return Decision{
		Allowed:        true,
		Code:           DecisionAllowedNoActiveBlock,
		Reason:         "Eligible by window rules: no blocking window is active.",
		NextTransition: rawNextTransition,
	}
}

func mergeCombinedBlocks(intervals []ForecastInterval) []CombinedBlockSpan {
	var merged []CombinedBlockSpan
	for i := range intervals {
		iv := &intervals[i]
		if len(iv.BlockingRuleIndexes) == 0 {
			continue
		}
		if len(merged) > 0 && merged[len(merged)-1].End.Equal(iv.Start) {
			last := &merged[len(merged)-1]
			last.End = iv.End
			for _, idx := range iv.BlockingRuleIndexes {
				if !slices.Contains(last.RuleIndexes, idx) {
					last.RuleIndexes = append(last.RuleIndexes, idx)
				}
			}
			sort.Ints(last.RuleIndexes)
			continue
		}
		merged = append(merged, CombinedBlockSpan{
			Start:       iv.Start,
			End:         iv.End,
			RuleIndexes: slices.Clone(iv.BlockingRuleIndexes),
		})
	}
	return merged
}

// findEligibleIntervals merges contiguous Allowed intervals relative to now.
// When now falls inside an Allowed span, currentEligible covers [now, spanEnd]
// and nextEligible is the next eligible span that begins after an intervening
// blocked interval (if any exists in the horizon). When now is Blocked,
// currentEligible is nil and nextEligible is the first contiguous eligible span
// starting after now.
func findEligibleIntervals(intervals []ForecastInterval, now, horizonEnd time.Time) (currentEligible, nextEligible *TimeSpan) {
	var eligibleSpans []TimeSpan
	for i := range intervals {
		iv := &intervals[i]
		if !iv.Allowed {
			continue
		}
		if len(eligibleSpans) > 0 && eligibleSpans[len(eligibleSpans)-1].End.Equal(iv.Start) {
			eligibleSpans[len(eligibleSpans)-1].End = iv.End
			continue
		}
		eligibleSpans = append(eligibleSpans, TimeSpan{Start: iv.Start, End: iv.End})
	}

	for i := range eligibleSpans {
		span := eligibleSpans[i]
		span.TruncatedAtHorizon = span.End.Equal(horizonEnd)
		if !now.Before(span.Start) && now.Before(span.End) {
			cur := TimeSpan{
				Start:              now,
				End:                span.End,
				TruncatedAtHorizon: span.TruncatedAtHorizon,
			}
			currentEligible = &cur
			continue
		}
		if span.Start.After(now) && nextEligible == nil {
			next := span
			nextEligible = &next
		}
	}
	return currentEligible, nextEligible
}
