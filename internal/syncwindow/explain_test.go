package syncwindow

import (
	"strings"
	"testing"
	"time"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestExplain_OverlappingBlocksFixture(t *testing.T) {
	t.Parallel()

	melb, err := time.LoadLocation("Australia/Melbourne")
	if err != nil {
		t.Fatalf("load Australia/Melbourne: %v", err)
	}

	// Synthetic review fixture from issue #243 / F26:
	// Wednesday 11 Nov 2026, Australia/Melbourne (AEDT = UTC+11).
	// Now = 14:25 AEDT (03:25 UTC).
	// Allow 14:00-16:00, Maintenance block 14:15-14:45, Settlement block 14:40-15:15.
	// Combined block = 14:15-15:15. Next eligible = 15:15-16:00 AEDT (04:15-05:00 UTC).
	now := time.Date(2026, 11, 11, 14, 25, 0, 0, melb)
	horizonStart := time.Date(2026, 11, 11, 14, 0, 0, 0, melb)
	windows := []paprikav1.SyncWindow{
		{Kind: paprikav1.SyncWindowAllow, Schedule: "0 14 * * *", Duration: "2h", Timezone: "Australia/Melbourne"},
		{Kind: paprikav1.SyncWindowBlock, Schedule: "15 14 * * *", Duration: "30m", Timezone: "Australia/Melbourne"},
		{Kind: paprikav1.SyncWindowBlock, Schedule: "40 14 * * *", Duration: "35m", Timezone: "Australia/Melbourne"},
	}

	exp := NewEvaluator().Explain(windows, &ExplainOptions{
		Stage:        "production",
		Now:          now,
		HorizonStart: horizonStart,
		Horizon:      2 * time.Hour,
	})

	assertFixtureCurrent(t, &exp, melb)
	assertFixtureNextAndBlocks(t, &exp, melb)
	assertFixtureIntervals(t, &exp)
}

func assertFixtureCurrent(t *testing.T, exp *Explanation, melb *time.Location) {
	t.Helper()

	if !exp.Valid {
		t.Fatalf("expected valid explanation, got errors: %+v", exp.ValidationErrors)
	}
	if exp.EffectiveTimezone != "Australia/Melbourne" {
		t.Fatalf("effective timezone = %q, want Australia/Melbourne", exp.EffectiveTimezone)
	}
	if exp.Current.Allowed || exp.Current.Code != DecisionBlockedActiveBlock {
		t.Fatalf("current = %+v, want blocked by active block", exp.Current)
	}
	wantTransition := time.Date(2026, 11, 11, 14, 45, 0, 0, melb)
	if exp.Current.NextTransition == nil || !exp.Current.NextTransition.Equal(wantTransition) {
		t.Fatalf("current NextTransition = %v, want %v", exp.Current.NextTransition, wantTransition)
	}
	if exp.CurrentEligible != nil {
		t.Fatalf("expected nil CurrentEligible while blocked, got %+v", exp.CurrentEligible)
	}
}

func assertFixtureNextAndBlocks(t *testing.T, exp *Explanation, melb *time.Location) {
	t.Helper()

	wantStart := time.Date(2026, 11, 11, 15, 15, 0, 0, melb)
	wantEnd := time.Date(2026, 11, 11, 16, 0, 0, 0, melb)
	if exp.NextEligible == nil || !exp.NextEligible.Start.Equal(wantStart) || !exp.NextEligible.End.Equal(wantEnd) {
		t.Fatalf("NextEligible = %+v, want 15:15..16:00 AEDT", exp.NextEligible)
	}
	if exp.NextEligible.Start.UTC().Format("15:04") != "04:15" || exp.NextEligible.End.UTC().Format("15:04") != "05:00" {
		t.Fatalf("NextEligible UTC = %s..%s, want 04:15..05:00",
			exp.NextEligible.Start.UTC().Format("15:04"), exp.NextEligible.End.UTC().Format("15:04"))
	}

	if len(exp.CombinedBlocks) != 1 {
		t.Fatalf("combined blocks = %+v, want 1 merged block span", exp.CombinedBlocks)
	}
	cb := exp.CombinedBlocks[0]
	if cb.Start.Format("15:04") != "14:15" || cb.End.Format("15:04") != "15:15" {
		t.Fatalf("combined block = %s..%s, want 14:15..15:15 AEDT", cb.Start.Format("15:04"), cb.End.Format("15:04"))
	}
	if len(cb.RuleIndexes) != 2 || cb.RuleIndexes[0] != 1 || cb.RuleIndexes[1] != 2 {
		t.Fatalf("combined block rules = %v, want [1 2]", cb.RuleIndexes)
	}
	if len(exp.Transitions) == 0 || !strings.Contains(exp.EligibilityNotice, "does not indicate release readiness") {
		t.Fatalf("missing transitions (%d) or eligibility notice (%q)", len(exp.Transitions), exp.EligibilityNotice)
	}
}

func assertFixtureIntervals(t *testing.T, exp *Explanation) {
	t.Helper()

	wantIntervals := []struct {
		start, end string
		allowed    bool
		blocking   int
	}{
		{"14:00", "14:15", true, 0},
		{"14:15", "14:40", false, 1},
		{"14:40", "14:45", false, 2},
		{"14:45", "15:15", false, 1},
		{"15:15", "16:00", true, 0},
	}
	if len(exp.Intervals) != len(wantIntervals) {
		t.Fatalf("intervals count = %d, want %d (%+v)", len(exp.Intervals), len(wantIntervals), exp.Intervals)
	}
	for i, w := range wantIntervals {
		got := &exp.Intervals[i]
		if got.Start.Format("15:04") != w.start || got.End.Format("15:04") != w.end {
			t.Errorf("interval[%d] = %s..%s, want %s..%s", i, got.Start.Format("15:04"), got.End.Format("15:04"), w.start, w.end)
		}
		if got.Allowed != w.allowed || len(got.BlockingRuleIndexes) != w.blocking || got.Reason == "" {
			t.Errorf("interval[%d] = allowed:%v blocking:%v reason:%q, want allowed:%v blockingCount:%d",
				i, got.Allowed, got.BlockingRuleIndexes, got.Reason, w.allowed, w.blocking)
		}
	}
	if !exp.Intervals[1].ContainsEvaluatedAt {
		t.Fatalf("expected 14:15-14:40 interval to mark ContainsEvaluatedAt for now=14:25")
	}
}

func TestExplain_InvalidConfigFailsClosedWithoutFabricatedForecast(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		windows []paprikav1.SyncWindow
		opts    ExplainOptions
		wantErr string
	}{
		{
			name: "invalid cron",
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowAllow, Schedule: "bad-cron", Duration: "1h"},
			},
			opts:    ExplainOptions{Now: now},
			wantErr: "schedule",
		},
		{
			name: "invalid timezone",
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowAllow, Schedule: "0 9 * * *", Duration: "1h", Timezone: "Mars/Olympus"},
			},
			opts:    ExplainOptions{Now: now},
			wantErr: "timezone",
		},
		{
			name: "invalid duration",
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowBlock, Schedule: "0 9 * * *", Duration: "forever"},
			},
			opts:    ExplainOptions{Now: now},
			wantErr: "duration",
		},
		{
			name: "non-positive duration",
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowBlock, Schedule: "0 9 * * *", Duration: "0s"},
			},
			opts:    ExplainOptions{Now: now},
			wantErr: "positive",
		},
		{
			name: "invalid requested display timezone",
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowAllow, Schedule: "0 9 * * *", Duration: "1h"},
			},
			opts:    ExplainOptions{Now: now, Timezone: "Not/ATimezone"},
			wantErr: "display timezone",
		},
	}

	e := NewEvaluator()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := tc.opts
			exp := e.Explain(tc.windows, &opts)
			if exp.Valid {
				t.Fatalf("expected Valid=false")
			}
			if exp.Current.Allowed || exp.Current.Code != DecisionBlockedInvalidConfig {
				t.Fatalf("current = %+v, want blocked invalid config", exp.Current)
			}
			if len(exp.ValidationErrors) == 0 || !strings.Contains(strings.ToLower(exp.ValidationErrors[0].Message), tc.wantErr) {
				t.Fatalf("validation errors = %+v, want message containing %q", exp.ValidationErrors, tc.wantErr)
			}
			if len(exp.Intervals) != 0 || len(exp.Transitions) != 0 || exp.NextEligible != nil || exp.CurrentEligible != nil {
				t.Fatalf("invalid config must not fabricate forecast: intervals=%d transitions=%d next=%v cur=%v",
					len(exp.Intervals), len(exp.Transitions), exp.NextEligible, exp.CurrentEligible)
			}
		})
	}
}

func TestExplain_StageScopeAndUnmatchedInvalidWindow(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	windows := []paprikav1.SyncWindow{
		{Kind: paprikav1.SyncWindowBlock, Schedule: "not-a-cron", Duration: "1h", Stages: []string{"prod"}},
	}

	e := NewEvaluator()
	exp := e.Explain(windows, &ExplainOptions{Stage: "staging", Now: now, Horizon: 4 * time.Hour})
	if !exp.Valid {
		t.Fatalf("unmatched stage rule should not invalidate staging forecast: %+v", exp.ValidationErrors)
	}
	if !exp.Current.Allowed || exp.Current.Code != DecisionAllowedNoStageMatch {
		t.Fatalf("current = %+v, want allowed no stage match", exp.Current)
	}
	if len(exp.Rules) != 1 || exp.Rules[0].AppliesToStage || exp.Rules[0].Valid {
		t.Fatalf("rule metadata should record applies=false, valid=false: %+v", exp.Rules)
	}
	if len(exp.Intervals) != 1 || !exp.Intervals[0].Allowed {
		t.Fatalf("expected single eligible interval across horizon, got %+v", exp.Intervals)
	}
}

func TestExplain_InactiveAllowAndManualOverrideSemantics(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	windows := []paprikav1.SyncWindow{
		{Kind: paprikav1.SyncWindowAllow, Schedule: "0 14 * * *", Duration: "2h"},
	}

	e := NewEvaluator()
	autoExp := e.Explain(windows, &ExplainOptions{Now: now, Horizon: 12 * time.Hour})
	if autoExp.Current.Allowed || autoExp.Current.Code != DecisionBlockedOutsideAllow {
		t.Fatalf("auto current = %+v, want blocked outside allow", autoExp.Current)
	}
	wantStart := time.Date(2026, 11, 11, 14, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 11, 11, 16, 0, 0, 0, time.UTC)
	if autoExp.NextEligible == nil || !autoExp.NextEligible.Start.Equal(wantStart) || !autoExp.NextEligible.End.Equal(wantEnd) {
		t.Fatalf("NextEligible = %+v, want 14:00..16:00 UTC", autoExp.NextEligible)
	}

	// Manual override allows the immediate request while forecast intervals
	// continue to reflect automatic policy honestly.
	manualExp := e.Explain(windows, &ExplainOptions{Now: now, Horizon: 12 * time.Hour, Manual: true})
	if !manualExp.Current.Allowed || manualExp.Current.Code != DecisionAllowedManualOverride {
		t.Fatalf("manual current = %+v, want manual override", manualExp.Current)
	}
	if len(manualExp.Intervals) < 2 || manualExp.Intervals[0].Allowed {
		t.Fatalf("manual inspection must keep automatic forecast intervals truthful: %+v", manualExp.Intervals)
	}
}

func TestExplain_DSTSpringForwardAndFallBackParity(t *testing.T) {
	t.Parallel()

	melb, err := time.LoadLocation("Australia/Melbourne")
	if err != nil {
		t.Fatalf("load Australia/Melbourne: %v", err)
	}

	cases := []struct {
		name    string
		start   time.Time
		horizon time.Duration
		windows []paprikav1.SyncWindow
	}{
		{
			name:    "spring-forward gap with non-existent 02:30 schedule and crossing allow window",
			start:   time.Date(2026, 10, 4, 0, 0, 0, 0, melb),
			horizon: 8 * time.Hour,
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowAllow, Schedule: "0 1 * * *", Duration: "4h", Timezone: "Australia/Melbourne"},
				{Kind: paprikav1.SyncWindowBlock, Schedule: "30 2 * * *", Duration: "30m", Timezone: "Australia/Melbourne"},
			},
		},
		{
			name:    "fall-back repeated hour across 02:00-03:00",
			start:   time.Date(2026, 4, 5, 0, 0, 0, 0, melb),
			horizon: 8 * time.Hour,
			windows: []paprikav1.SyncWindow{
				{Kind: paprikav1.SyncWindowAllow, Schedule: "0 1 * * *", Duration: "4h", Timezone: "Australia/Melbourne"},
				{Kind: paprikav1.SyncWindowBlock, Schedule: "30 2 * * *", Duration: "30m", Timezone: "Australia/Melbourne"},
			},
		},
	}

	e := NewEvaluator()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			exp := e.Explain(tc.windows, &ExplainOptions{
				Now:          tc.start,
				HorizonStart: tc.start,
				Horizon:      tc.horizon,
			})
			if !exp.Valid {
				t.Fatalf("expected valid DST forecast, got %+v", exp.ValidationErrors)
			}
			assertContiguousPartition(t, &exp)
			assertEvaluatorParity(t, e, tc.windows, &exp, 15*time.Minute)
		})
	}
}

func assertContiguousPartition(t *testing.T, exp *Explanation) {
	t.Helper()

	if len(exp.Intervals) == 0 {
		t.Fatalf("expected non-empty intervals")
	}
	prev := exp.HorizonStart
	for i := range exp.Intervals {
		iv := &exp.Intervals[i]
		if !iv.Start.Equal(prev) {
			t.Fatalf("interval[%d] gap/overlap: start=%s, prev end=%s", i, iv.Start.Format(time.RFC3339), prev.Format(time.RFC3339))
		}
		if !iv.End.After(iv.Start) {
			t.Fatalf("interval[%d] non-positive duration: %s..%s", i, iv.Start.Format(time.RFC3339), iv.End.Format(time.RFC3339))
		}
		prev = iv.End
	}
	if !prev.Equal(exp.HorizonEnd) {
		t.Fatalf("partition ended at %s, want %s", prev.Format(time.RFC3339), exp.HorizonEnd.Format(time.RFC3339))
	}
}

func assertEvaluatorParity(t *testing.T, e *CronEvaluator, windows []paprikav1.SyncWindow, exp *Explanation, step time.Duration) {
	t.Helper()

	for probe := exp.HorizonStart; probe.Before(exp.HorizonEnd); probe = probe.Add(step) {
		want := e.IsSyncAllowed(windows, exp.Stage, probe, false)
		matched := false
		for i := range exp.Intervals {
			iv := &exp.Intervals[i]
			if !probe.Before(iv.Start) && probe.Before(iv.End) {
				matched = true
				if iv.Allowed != want.Allowed {
					t.Errorf("parity mismatch at %s (%s): Explain allowed=%v (%s), IsSyncAllowed allowed=%v (%s)",
						probe.Format(time.RFC3339), probe.UTC().Format(time.RFC3339), iv.Allowed, iv.Reason, want.Allowed, want.Reason)
				}
				break
			}
		}
		if !matched {
			t.Fatalf("probe %s did not land in any forecast interval", probe.Format(time.RFC3339))
		}
	}
}

func TestExplain_BoundedHorizonAndTransitionCap(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	windows := []paprikav1.SyncWindow{
		{Kind: paprikav1.SyncWindowBlock, Schedule: "* * * * *", Duration: "30s"},
	}
	e := NewEvaluator()
	exp := e.Explain(windows, &ExplainOptions{
		Now:     now,
		Horizon: 30 * 24 * time.Hour, // exceeds MaxForecastHorizon
	})
	if !exp.Valid {
		t.Fatalf("expected valid explanation, got %+v", exp.ValidationErrors)
	}
	if !exp.Truncated {
		t.Fatalf("expected every-minute schedule over 7d to set Truncated=true")
	}
	if len(exp.Transitions) > MaxForecastTransitions {
		t.Fatalf("transitions = %d, exceeds MaxForecastTransitions %d", len(exp.Transitions), MaxForecastTransitions)
	}
	// Truncation must clamp HorizonEnd to the covered range rather than
	// fabricating an uncovered tail interval.
	assertContiguousPartition(t, &exp)
	if exp.HorizonEnd.Sub(exp.HorizonStart) >= MaxForecastHorizon {
		t.Fatalf("truncated horizon should end at covered cap, got %s", exp.HorizonEnd.Sub(exp.HorizonStart))
	}
	last := exp.Intervals[len(exp.Intervals)-1]
	wantLast := e.IsSyncAllowed(windows, "", last.Start, false)
	if last.Allowed != wantLast.Allowed {
		t.Fatalf("final truncated interval allowed=%v, want %v", last.Allowed, wantLast.Allowed)
	}
}
