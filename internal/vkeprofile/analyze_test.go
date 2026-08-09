package vkeprofile

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAnalyzeInclusiveWindowReplicaMaxAndRequests(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	samples := analysisSamples(start, 289, "digest-a", 2)
	for index := range samples {
		cpuA, cpuB := int64(index), int64(index+1000)
		memoryA, memoryB := int64(index+10), int64(index+100)
		samples[index].Containers = []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, &cpuA, &memoryB, nil, 1),
			analysisContainer("2", "digest-a", "node-a", true, &cpuB, &memoryA, nil, 3),
			analysisContainer("3", "digest-a", "node-a", false, analysisInt64(9000), analysisInt64(9000), nil, 100),
		}
	}

	got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(24 * time.Hour), Interval: 5 * time.Minute})
	require.NoError(t, err)
	require.Len(t, got.Containers, 1)
	container := got.Containers[0]
	require.Equal(t, 289, container.ExpectedSlots)
	require.Equal(t, 289, container.CPUValidSlots)
	require.Equal(t, 289, container.MemoryValidSlots)
	require.Equal(t, 289, container.CPUUncensoredSlots)
	require.Equal(t, int64(1274), container.P95MilliCPU)
	require.Equal(t, int64(386), container.P99MemoryBytes)
	require.Equal(t, int64(1288), container.PeakMilliCPU)
	require.Equal(t, int64(388), container.PeakMemoryBytes)
	require.Equal(t, int32(0), container.RestartDelta, "replica churn-free constant counters must not count historical restarts")
	require.Equal(t, int64(250), *container.CurrentRequests.MilliCPU)
	require.Equal(t, int64(512), *container.CurrentRequests.MemoryBytes)
	require.Equal(t, int64(768), *container.CurrentLimits.MemoryBytes)
	require.Len(t, got.Capacity.Nodes, 1)
	require.Equal(t, int64(250), got.Capacity.Nodes[0].EffectiveRequestedCPU, "requests are counted once per Pod, not per container")
	require.Equal(t, int64(512), got.Capacity.Nodes[0].EffectiveRequestedMemory)
}

func TestAnalyzeWorkEstimatorCountsEveryDimensionAndHonorsExactBounds(t *testing.T) {
	t.Parallel()
	samples := []Sample{
		{
			Controllers: []ControllerObservation{
				{Containers: make([]DeclaredContainer, 2)},
				{Containers: make([]DeclaredContainer, 1)},
			},
			Containers: make([]ContainerObservation, 4), PodSchedulerRequests: make([]PodSchedulerRequest, 2), Nodes: make([]NodeObservation, 3),
		},
		{
			Controllers:          []ControllerObservation{{Containers: make([]DeclaredContainer, 2)}},
			Containers:           make([]ContainerObservation, 5),
			PodSchedulerRequests: make([]PodSchedulerRequest, 3), Nodes: make([]NodeObservation, 4),
		},
	}
	estimate, err := estimateAnalysisWork(samples)
	require.NoError(t, err)
	require.Equal(t, analysisWorkEstimate{
		samples: 2, controllers: 3, declarations: 5, containerObservations: 9, podSchedulerRequests: 5, nodes: 7,
		declarationControllerScans:  12,
		declarationDeclarationScans: 10,
		declarationContainerScans:   40,
		placementJoins:              23,
		total:                       116,
	}, estimate)

	exact := analysisWorkLimits{
		maxSamples: 2, maxControllers: 3, maxDeclarations: 5, maxContainerObservations: 9,
		maxPodSchedulerRequests: 5, maxNodes: 7, maxWorkUnits: 116,
	}
	require.NoError(t, enforceAnalysisWorkLimits(&estimate, exact))
	for _, test := range []struct {
		name   string
		mutate func(*analysisWorkLimits)
	}{
		{name: "samples", mutate: func(limits *analysisWorkLimits) { limits.maxSamples-- }},
		{name: "controllers", mutate: func(limits *analysisWorkLimits) { limits.maxControllers-- }},
		{name: "declarations", mutate: func(limits *analysisWorkLimits) { limits.maxDeclarations-- }},
		{name: "container observations", mutate: func(limits *analysisWorkLimits) { limits.maxContainerObservations-- }},
		{name: "Pod scheduler requests", mutate: func(limits *analysisWorkLimits) { limits.maxPodSchedulerRequests-- }},
		{name: "nodes", mutate: func(limits *analysisWorkLimits) { limits.maxNodes-- }},
		{name: "aggregate work", mutate: func(limits *analysisWorkLimits) { limits.maxWorkUnits-- }},
	} {
		t.Run(test.name+" one over", func(t *testing.T) {
			limits := exact
			test.mutate(&limits)
			require.ErrorContains(t, enforceAnalysisWorkLimits(&estimate, limits), "analysis work bound")
		})
	}
}

func TestAnalyzeWorkEstimatorChargesBothControllerPassesAndDeclarationLookups(t *testing.T) {
	t.Parallel()
	const declarationsPerSample = 50_000
	samples := []Sample{
		{Controllers: []ControllerObservation{{Containers: make([]DeclaredContainer, declarationsPerSample)}}},
		{Controllers: []ControllerObservation{{Containers: make([]DeclaredContainer, declarationsPerSample)}}},
	}
	estimate, err := estimateAnalysisWork(samples)
	require.NoError(t, err)
	require.Equal(t, uint64(200_000), estimate.declarationControllerScans, "each latest declaration performs backward and forward controller scans")
	require.Equal(t, uint64(5_000_000_000), estimate.declarationDeclarationScans, "each latest declaration may linearly scan every sample declaration")
	require.Equal(t, uint64(5_000_300_004), estimate.total)
	require.ErrorContains(t, enforceAnalysisWorkLimits(&estimate, defaultAnalysisWorkLimits()), "aggregate work")

	exact := analysisWorkLimits{
		maxSamples: 2, maxControllers: 2, maxDeclarations: 100_000,
		maxContainerObservations: 0, maxPodSchedulerRequests: 0, maxNodes: 0,
		maxWorkUnits: estimate.total,
	}
	require.NoError(t, enforceAnalysisWorkLimits(&estimate, exact))
	oneOver := exact
	oneOver.maxWorkUnits--
	require.ErrorContains(t, enforceAnalysisWorkLimits(&estimate, oneOver), "aggregate work")
	_, err = analyzeWithLimits(samples, AnalysisOptions{}, oneOver)
	require.ErrorContains(t, err, "analysis work bound")
	require.NotContains(t, err.Error(), "analysis start", "adversarial zero-observation evidence must fail before structural validation")

	for index := range samples {
		slices.Reverse(samples[index].Controllers[0].Containers)
	}
	reordered, err := estimateAnalysisWork(samples)
	require.NoError(t, err)
	require.Equal(t, estimate, reordered, "work estimate must be declaration-order invariant")
}

func TestAnalyzeWorkPreflightRunsBeforeStructuralValidation(t *testing.T) {
	t.Parallel()
	samples := []Sample{{}, {}}
	limits := analysisWorkLimits{
		maxSamples: 1, maxControllers: 1, maxDeclarations: 1, maxContainerObservations: 1,
		maxPodSchedulerRequests: 1, maxNodes: 1, maxWorkUnits: 10,
	}
	_, err := analyzeWithLimits(samples, AnalysisOptions{}, limits)
	require.ErrorContains(t, err, "analysis work bound")
	require.NotContains(t, err.Error(), "analysis start", "work must be rejected before structural validation or downstream allocation")
}

func TestDefaultAnalyzeWorkLimitsCoverSevenDayOmegaLikeEnvelope(t *testing.T) {
	t.Parallel()
	const fiveMinuteSlotsInSevenDays = 2_017
	samples := make([]Sample, fiveMinuteSlotsInSevenDays)
	for index := range samples {
		samples[index].Controllers = make([]ControllerObservation, 16)
		for controllerIndex := range samples[index].Controllers {
			samples[index].Controllers[controllerIndex].Containers = make([]DeclaredContainer, 2)
		}
		samples[index].Containers = make([]ContainerObservation, 64)
		samples[index].PodSchedulerRequests = make([]PodSchedulerRequest, 32)
		samples[index].Nodes = make([]NodeObservation, 4)
	}
	estimate, err := estimateAnalysisWork(samples)
	require.NoError(t, err)
	require.Equal(t, uint64(16_823_797), estimate.total)
	limits := defaultAnalysisWorkLimits()
	require.Equal(t, uint64(100_000_000), limits.maxWorkUnits)
	require.Equal(t, uint64(2_500), limits.maxSamples)
	require.Equal(t, uint64(100_000), limits.maxControllers)
	require.Equal(t, uint64(200_000), limits.maxDeclarations)
	require.Equal(t, uint64(500_000), limits.maxContainerObservations)
	require.Equal(t, uint64(250_000), limits.maxPodSchedulerRequests)
	require.Equal(t, uint64(25_000), limits.maxNodes)
	require.NoError(t, enforceAnalysisWorkLimits(&estimate, limits))
	require.GreaterOrEqual(t, limits.maxWorkUnits/estimate.total, uint64(5), "default work budget must retain at least 5x margin over a 7-day four-node omega-like envelope")
}

func TestAnalyzeWorkArithmeticRejectsOverflow(t *testing.T) {
	t.Parallel()
	_, err := checkedAnalysisWorkAdd(math.MaxUint64, 1)
	require.ErrorContains(t, err, "overflow")
	_, err = checkedAnalysisWorkMultiply(math.MaxUint64, 2)
	require.ErrorContains(t, err, "overflow")
	value, err := checkedAnalysisWorkAdd(math.MaxUint64-1, 1)
	require.NoError(t, err)
	require.Equal(t, uint64(math.MaxUint64), value)
	value, err = checkedAnalysisWorkMultiply(math.MaxUint64-1, 1)
	require.NoError(t, err)
	require.Equal(t, uint64(math.MaxUint64-1), value)
}

func TestAnalyzeRejectsDuplicateAndOffGridSamples(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	tests := map[string]func([]Sample){
		"duplicate timestamp": func(samples []Sample) { samples[1].ObservedAt = samples[0].ObservedAt },
		"out of order":        func(samples []Sample) { samples[1].ObservedAt = samples[0].ObservedAt.Add(-5 * time.Minute) },
		"off grid":            func(samples []Sample) { samples[1].ObservedAt = samples[1].ObservedAt.Add(time.Second) },
		"duplicate controller": func(samples []Sample) {
			samples[0].Controllers = append(samples[0].Controllers, samples[0].Controllers[0])
		},
		"duplicate container": func(samples []Sample) {
			samples[0].Containers = append(samples[0].Containers, samples[0].Containers[0])
		},
		"duplicate node": func(samples []Sample) { samples[0].Nodes = append(samples[0].Nodes, samples[0].Nodes[0]) },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, 2, "digest-a", 1)
			mutate(samples)
			_, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(5 * time.Minute), Interval: 5 * time.Minute})
			require.Error(t, err)
		})
	}
}

func TestAnalyzeLatestContiguousControllerCohortCoverage(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name             string
		validFrom        int
		wantSlots        int
		wantCoverageWarn bool
	}{
		{name: "260 of 289 stable cohort fails ceiling threshold", validFrom: 29, wantSlots: 260, wantCoverageWarn: true},
		{name: "261 of 289 stable cohort passes ceiling threshold", validFrom: 28, wantSlots: 261},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, 289, "digest-a", 1)
			for index := 0; index < tc.validFrom; index++ {
				samples[index].Containers[0].Usage = Quantity{}
			}
			got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(24 * time.Hour), Interval: 5 * time.Minute})
			require.NoError(t, err)
			require.Equal(t, tc.wantSlots, got.Containers[0].CPUValidSlots)
			require.Equal(t, tc.wantSlots, got.Containers[0].MemoryValidSlots)
			require.Equal(t, 289, got.Containers[0].ExpectedSlots)
			require.Equal(t, start, got.Containers[0].WindowStart)
			require.Equal(t, start.Add(24*time.Hour), got.Containers[0].WindowEnd)
			require.NotContains(t, strings.Join(got.Warnings, "\n"), "cohort does not span")
			if tc.wantCoverageWarn {
				require.Contains(t, strings.Join(got.Warnings, "\n"), "coverage")
			} else {
				require.NotContains(t, strings.Join(got.Warnings, "\n"), "container coverage below 90%")
			}
		})
	}
}

func TestAnalyzeCohortMustSpanRequestedWindow(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	tests := map[string]func() []Sample{
		"late start despite 261 valid slots": func() []Sample {
			return analysisSamples(start.Add(28*5*time.Minute), 261, "digest-a", 1)
		},
		"early end": func() []Sample { return analysisSamples(start, 288, "digest-a", 1) },
		"digest reversion is a fresh segment": func() []Sample {
			samples := analysisSamples(start, 289, "digest-a", 1)
			for index := 10; index < 280; index++ {
				setControllerState(&samples[index], "digest-b", 1)
			}
			return samples
		},
	}
	for name, samples := range tests {
		name, samples := name, samples
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := Analyze(samples(), AnalysisOptions{Start: start, End: start.Add(24 * time.Hour), Interval: 5 * time.Minute})
			require.NoError(t, err)
			require.Len(t, got.Containers, 1)
			require.Contains(t, strings.Join(got.Warnings, "\n"), "cohort does not span analysis window")
			require.False(t, got.Containers[0].WindowStart.Equal(start) && got.Containers[0].WindowEnd.Equal(start.Add(24*time.Hour)))
			if strings.Contains(name, "early end") {
				require.Equal(t, start, got.Containers[0].WindowStart)
				require.True(t, got.Containers[0].WindowEnd.Before(start.Add(24*time.Hour)))
			}
			if strings.Contains(name, "late start") {
				require.Equal(t, 261, got.Containers[0].CPUValidSlots)
				require.NotContains(t, strings.Join(got.Warnings, "\n"), "container coverage below 90%")
			}
		})
	}
}

func TestAnalyzeDesiredChangeStartsCohortAndRestartsDoNot(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	samples := analysisSamples(start, 4, "digest-a", 1)
	setControllerState(&samples[1], "digest-a", 2)
	setControllerState(&samples[2], "digest-a", 1)
	setControllerState(&samples[3], "digest-a", 1)
	for index := range samples {
		samples[index].Containers[0].RestartCount = int32(5 + index)
	}
	samples[3].Containers[0].LastReason = "OOMKilled"

	got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(15 * time.Minute), Interval: 5 * time.Minute})
	require.NoError(t, err)
	require.Equal(t, 2, got.Containers[0].CPUValidSlots, "the desired=1 reversion starts a fresh contiguous cohort")
	require.Equal(t, int32(1), got.Containers[0].RestartDelta)
	require.Equal(t, []string{"OOMKilled"}, got.Containers[0].LastReasons)
}

func TestAnalyzeRestartDeltaSurvivesReplicaChurn(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	samples := analysisSamples(start, 3, "digest-a", 1)
	samples[0].Containers[0].RestartCount = 9
	samples[1].Containers[0].RestartCount = 10
	samples[2].Containers[0] = analysisContainer("2", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0)

	got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(10 * time.Minute), Interval: 5 * time.Minute})
	require.NoError(t, err)
	require.Equal(t, int32(1), got.Containers[0].RestartDelta, "a replacement replica must neither erase nor invent restart deltas")
}

func TestAnalyzeRestartDeltaUsesAdjacentCounterTransitions(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		counts      []int32
		wantDelta   int32
		missingAt   int
		replacement bool
	}{
		{name: "increments around reset", counts: []int32{1, 5, 2, 4}, wantDelta: 6, missingAt: -1},
		{name: "reset does not overcount", counts: []int32{5, 1}, wantDelta: 0, missingAt: -1},
		{name: "gap compares adjacent sightings", counts: []int32{1, 0, 3}, wantDelta: 2, missingAt: 1},
		{name: "replacement gets a fresh baseline", counts: []int32{9, 10, 7, 9}, wantDelta: 3, missingAt: -1, replacement: true},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, len(tc.counts), "digest-a", 1)
			for index, count := range tc.counts {
				if index == tc.missingAt {
					samples[index].Containers = nil
					continue
				}
				if tc.replacement && index >= 2 {
					samples[index].Containers[0].ReplicaKey = analysisReplica("2")
				}
				samples[index].Containers[0].RestartCount = count
			}
			got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(time.Duration(len(samples)-1) * 5 * time.Minute), Interval: 5 * time.Minute})
			require.NoError(t, err)
			require.Equal(t, tc.wantDelta, got.Containers[0].RestartDelta)
		})
	}
	t.Run("aggregate overflow fails closed", func(t *testing.T) {
		t.Parallel()
		samples := analysisSamples(start, 2, "digest-a", 2)
		for index := range samples {
			count := int32(0)
			if index == 1 {
				count = math.MaxInt32
			}
			samples[index].Containers = []ContainerObservation{
				analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, count),
				analysisContainer("2", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, count),
			}
		}
		_, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(5 * time.Minute), Interval: 5 * time.Minute})
		require.ErrorContains(t, err, "restart delta overflows")
	})
}

func TestAnalyzeRejectsInconsistentContainerDeclarations(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	cpuLimit, otherLimit, zero := int64(500), int64(600), int64(0)
	tests := map[string]func(*Sample){
		"controller CPU limit absent from Pod": func(sample *Sample) {
			sample.Controllers[0].Containers[0].Limits.MilliCPU = &cpuLimit
		},
		"different Pod CPU limit": func(sample *Sample) {
			sample.Controllers[0].Containers[0].Limits.MilliCPU = &cpuLimit
			sample.Containers[0].Limits.MilliCPU = &otherLimit
		},
		"requests mismatch":                 func(sample *Sample) { sample.Containers[0].Requests.MilliCPU = analysisInt64(251) },
		"explicit zero differs from absent": func(sample *Sample) { sample.Containers[0].Limits.MilliCPU = &zero },
		"missing declaration":               func(sample *Sample) { sample.Controllers[0].Containers = nil },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, 1, "digest-a", 1)
			mutate(&samples[0])
			_, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
			require.Error(t, err)
		})
	}
	t.Run("matching declaration passes and controller limit censors", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].Controllers[0].Containers[0].Limits.MilliCPU = &cpuLimit
		samples[0].Containers[0].Limits.MilliCPU = &cpuLimit
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Equal(t, 1, got.Containers[0].CPUValidSlots)
		require.Zero(t, got.Containers[0].CPUUncensoredSlots)
	})
	t.Run("inconsistent Pod declarations cannot manufacture 261 uncensored slots", func(t *testing.T) {
		samples := analysisSamples(start, 289, "digest-a", 1)
		for index := 0; index < 28; index++ {
			samples[index].Containers[0].Usage.MilliCPU = nil
		}
		samples[100].Controllers[0].Containers[0].Limits.MilliCPU = &cpuLimit
		_, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(24 * time.Hour), Interval: 5 * time.Minute})
		require.Error(t, err)
	})
}

func TestAnalyzeRollingOverlapKeepsCapacitySeparateFromCurrentRevision(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	oldCPU, oldMemory, newCPU, newMemory := int64(100), int64(1000), int64(20), int64(200)
	oldLimit := int64(700)
	samples := analysisSamples(start, 1, "digest-new", 1)
	old := analysisContainer("a", "digest-old", "node-a", true, &oldCPU, &oldMemory, &oldLimit, 0)
	old.Requests.MilliCPU = analysisInt64(999) // Old revision declarations must not be compared with the new template.
	newRevision := analysisContainer("b", "digest-new", "node-a", true, &newCPU, &newMemory, nil, 0)
	samples[0].Containers = []ContainerObservation{old, newRevision}
	samples[0].PodSchedulerRequests = []PodSchedulerRequest{
		{Namespace: "apps", ReplicaKey: old.ReplicaKey, Workload: old.Workload, Effective: Quantity{MilliCPU: analysisInt64(999), MemoryBytes: analysisInt64(512)}},
		{Namespace: "apps", ReplicaKey: newRevision.ReplicaKey, Workload: newRevision.Workload, Effective: Quantity{MilliCPU: analysisInt64(250), MemoryBytes: analysisInt64(512)}},
	}

	got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
	require.NoError(t, err)
	require.Len(t, got.Containers, 1)
	require.Equal(t, int64(20), got.Containers[0].P95MilliCPU, "old revision usage must not merge into the current cohort")
	require.Equal(t, 1, got.Containers[0].CPUUncensoredSlots, "old revision CPU limits must not censor the current revision")
	require.InDelta(t, 0.06, got.Capacity.Nodes[0].P95CPUToAllocatable, 0.000001, "capacity must retain actual old and new revision usage")
	require.InDelta(t, 0.06, got.Capacity.Pools[0].P95CPUToAllocatable, 0.000001)
	require.Equal(t, int64(1249), got.Capacity.Nodes[0].EffectiveRequestedCPU)

	t.Run("old revision does not complete desired new replicas", func(t *testing.T) {
		incomplete := analysisSamples(start, 1, "digest-new", 2)
		incomplete[0].Containers = []ContainerObservation{old, newRevision}
		incomplete[0].PodSchedulerRequests = samples[0].PodSchedulerRequests
		analysis, analyzeErr := Analyze(incomplete, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, analyzeErr)
		require.Zero(t, analysis.Containers[0].CPUValidSlots)
		require.Zero(t, analysis.Containers[0].MemoryValidSlots)
	})

	t.Run("empty digest fails closed", func(t *testing.T) {
		invalid := analysisSamples(start, 1, "digest-new", 1)
		invalid[0].Containers[0].TemplateDigest = ""
		_, analyzeErr := Analyze(invalid, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.ErrorContains(t, analyzeErr, "template digest")
	})
	t.Run("empty direct controller digest fails closed", func(t *testing.T) {
		invalid := analysisSamples(start, 1, "", 1)
		_, analyzeErr := Analyze(invalid, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.ErrorContains(t, analyzeErr, "template digest")
	})
}

func TestAnalyzeCompleteReplicaEvidenceAndCPUCensoring(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	cpuLimit := int64(500)
	tests := []struct {
		name               string
		controllerReady    int32
		controllerCPULimit *int64
		containers         []ContainerObservation
		wantCPU, wantMem   int
		wantUncensored     int
	}{
		{name: "desired two controller ready one", controllerReady: 1, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0),
			analysisContainer("2", "digest-a", "node-a", false, analysisInt64(20), analysisInt64(200), nil, 0),
		}},
		{name: "ready two but one observation", controllerReady: 2, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0),
		}},
		{name: "one ready replica missing CPU", controllerReady: 2, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0),
			analysisContainer("2", "digest-a", "node-a", true, nil, analysisInt64(200), nil, 0),
		}, wantMem: 1},
		{name: "one ready replica missing memory", controllerReady: 2, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0),
			analysisContainer("2", "digest-a", "node-a", true, analysisInt64(20), nil, nil, 0),
		}, wantCPU: 1, wantUncensored: 1},
		{name: "limited replica missing CPU", controllerReady: 2, controllerCPULimit: &cpuLimit, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), &cpuLimit, 0),
			analysisContainer("2", "digest-a", "node-a", true, nil, analysisInt64(200), &cpuLimit, 0),
		}, wantMem: 1},
		{name: "complete limited slot", controllerReady: 2, controllerCPULimit: &cpuLimit, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), &cpuLimit, 0),
			analysisContainer("2", "digest-a", "node-a", true, analysisInt64(20), analysisInt64(200), &cpuLimit, 0),
		}, wantCPU: 1, wantMem: 1},
		{name: "extra complete Ready replica", controllerReady: 2, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0),
			analysisContainer("2", "digest-a", "node-a", true, analysisInt64(20), analysisInt64(200), nil, 0),
			analysisContainer("3", "digest-a", "node-a", true, analysisInt64(9999), analysisInt64(9999), nil, 0),
		}},
		{name: "extra limited Ready replica with missing CPU", controllerReady: 2, controllerCPULimit: &cpuLimit, containers: []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), &cpuLimit, 0),
			analysisContainer("2", "digest-a", "node-a", true, analysisInt64(20), analysisInt64(200), &cpuLimit, 0),
			analysisContainer("3", "digest-a", "node-a", true, nil, analysisInt64(9999), &cpuLimit, 0),
		}},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, 1, "digest-a", 2)
			samples[0].Controllers[0].Ready = tc.controllerReady
			samples[0].Controllers[0].Containers[0].Limits.MilliCPU = tc.controllerCPULimit
			samples[0].Containers = tc.containers
			got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
			require.NoError(t, err)
			require.Equal(t, tc.wantCPU, got.Containers[0].CPUValidSlots)
			require.Equal(t, tc.wantMem, got.Containers[0].MemoryValidSlots)
			require.Equal(t, tc.wantUncensored, got.Containers[0].CPUUncensoredSlots)
		})
	}
}

func TestPercentileNearestRankBoundaries(t *testing.T) {
	t.Parallel()
	values := make([]int64, 100)
	for index := range values {
		values[index] = int64(index + 1)
	}
	p95, err := nearestRank(values, 95)
	require.NoError(t, err)
	require.Equal(t, int64(95), p95)
	p99, err := nearestRank(values, 99)
	require.NoError(t, err)
	require.Equal(t, int64(99), p99)
	value, err := nearestRank([]int64{9, 1, 5}, 95)
	require.NoError(t, err)
	require.Equal(t, int64(9), value)
}

func TestCoverageCapacityUsesTimestampSumsAndExcludesMissing(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	samples := analysisSamples(start, 3, "digest-a", 2)
	for index := range samples {
		cpu := int64(100 * (index + 1))
		memory := int64(1000 * (index + 1))
		samples[index].Containers = []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, &cpu, &memory, nil, 0),
			analysisContainer("2", "digest-a", "node-a", true, &cpu, &memory, nil, 0),
		}
		samples[index].PodSchedulerRequests = append(samples[index].PodSchedulerRequests, PodSchedulerRequest{
			Namespace: "apps", ReplicaKey: analysisReplica("2"),
			Workload:  WorkloadRef{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api"},
			Effective: Quantity{MilliCPU: analysisInt64(250), MemoryBytes: analysisInt64(512)},
		})
	}
	// One missing required memory metric excludes the entire node/pool timestamp.
	samples[1].Containers[1].Usage.MemoryBytes = nil
	// Current requests are deliberately enormous: actual-use ratios must not change.
	samples[2].PodSchedulerRequests[0].Effective.MilliCPU = analysisInt64(9999)

	got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(10 * time.Minute), Interval: 5 * time.Minute})
	require.NoError(t, err)
	require.Len(t, got.Capacity.Nodes, 1)
	node := got.Capacity.Nodes[0]
	require.Equal(t, 2, node.ValidSlots)
	require.InDelta(t, 0.30, node.P95CPUToAllocatable, 0.000001)
	require.InDelta(t, 0.30, node.P99MemoryToAllocatable, 0.000001)
	require.Equal(t, int64(10249), node.EffectiveRequestedCPU, "capacity requests report the latest scheduler demand once per Pod and do not alter usage ratios")
	require.Len(t, got.Capacity.Pools, 1)
	require.Equal(t, node.P95CPUToAllocatable, got.Capacity.Pools[0].P95CPUToAllocatable)
}

func TestCoverageCapacityIncludesActualNonReadyAndActiveInitUsage(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	t.Run("actual usage ignores readiness and includes active classic init", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].Controllers[0].Containers = append(samples[0].Controllers[0].Containers,
			matchingContainerDeclaration("init", "init"), matchingContainerDeclaration("restartable_init", "restartable_init"))
		samples[0].Containers = []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", false, analysisInt64(100), analysisInt64(1000), nil, 0),
			analysisTypedContainer("1", "init", "digest-a", "node-a", false, analysisInt64(200), analysisInt64(2000)),
			analysisTypedContainer("1", "restartable_init", "digest-a", "node-a", false, analysisInt64(300), analysisInt64(3000)),
			analysisTypedContainer("2", "init", "digest-a", "node-a", false, nil, nil), // completed classic init
		}
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Equal(t, 1, got.Capacity.Nodes[0].ValidSlots)
		require.InDelta(t, 0.3, got.Capacity.Nodes[0].P95CPUToAllocatable, 0.000001)
		require.InDelta(t, 0.3, got.Capacity.Nodes[0].P99MemoryToAllocatable, 0.000001)
	})
	t.Run("missing nonready metric invalidates joint node slot", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].Containers = append(samples[0].Containers,
			analysisContainer("2", "digest-a", "node-a", false, nil, analysisInt64(500), nil, 0))
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Zero(t, got.Capacity.Nodes[0].ValidSlots)
		require.Contains(t, strings.Join(got.Warnings, "\n"), "required container metrics missing")
	})
}

func TestCoverageCapacityRequiresStablePoolAndSafeArithmetic(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	t.Run("missing and conflicting pool mapping warns and omits pool", func(t *testing.T) {
		samples := analysisSamples(start, 2, "digest-a", 1)
		samples[0].Nodes[0].Pool = ""
		samples[1].Nodes[0].Pool = "other"
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(5 * time.Minute), Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Empty(t, got.Capacity.Pools)
		require.Contains(t, strings.Join(got.Warnings, "\n"), "node pool mapping")
	})
	t.Run("one unmapped node blocks every pool", func(t *testing.T) {
		samples := analysisSamples(start, 2, "digest-a", 1)
		for index := range samples {
			samples[index].Nodes = append(samples[index].Nodes, NodeObservation{
				Name: "node-b", Pool: "", Ready: true,
				Allocatable: Quantity{MilliCPU: analysisInt64(2000), MemoryBytes: analysisInt64(20000)},
			})
		}
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(5 * time.Minute), Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Len(t, got.Capacity.Nodes, 2)
		require.Empty(t, got.Capacity.Pools, "partial totals for mapped pools could incorrectly pass a drain gate")
		require.Contains(t, strings.Join(got.Warnings, "\n"), "all pool analysis blocked")
	})
	t.Run("mapping change blocks every pool", func(t *testing.T) {
		samples := analysisSamples(start, 2, "digest-a", 1)
		samples[1].Nodes[0].Pool = "other"
		samples[1].Containers[0].NodePool = "other"
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(5 * time.Minute), Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Empty(t, got.Capacity.Pools)
		require.Contains(t, strings.Join(got.Warnings, "\n"), "all pool analysis blocked")
	})
	t.Run("zero allocatable fails closed", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		zero := int64(0)
		samples[0].Nodes[0].Allocatable.MilliCPU = &zero
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Zero(t, got.Capacity.Nodes[0].ValidSlots)
		require.Contains(t, strings.Join(got.Warnings, "\n"), "allocatable")
	})
	t.Run("usage overflow fails", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 2)
		samples[0].Containers = []ContainerObservation{
			analysisContainer("1", "digest-a", "node-a", true, analysisInt64(math.MaxInt64), analysisInt64(1), nil, 0),
			analysisContainer("2", "digest-a", "node-a", true, analysisInt64(1), analysisInt64(1), nil, 0),
		}
		_, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.ErrorContains(t, err, "overflow")
	})
}

func TestCoverageSchedulerRequestJoinIsFailClosed(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	t.Run("valid unique join counts Pod once", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].Containers = append(samples[0].Containers, matchingSidecar("1", "node-a"))
		samples[0].Controllers[0].Containers = append(samples[0].Controllers[0].Containers, matchingSidecarDeclaration())
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Equal(t, int64(250), got.Capacity.Nodes[0].EffectiveRequestedCPU)
		require.Len(t, got.Capacity.Pools, 1)
		require.NotContains(t, strings.Join(got.Warnings, "\n"), "scheduler request missing")
	})
	for _, tc := range []struct {
		name   string
		mutate func(*Sample)
	}{
		{name: "no container observation", mutate: func(sample *Sample) { sample.Containers = nil }},
		{name: "unplaced observation", mutate: func(sample *Sample) { sample.Containers[0].NodeName = ""; sample.Containers[0].NodePool = "" }},
	} {
		tc := tc
		t.Run(tc.name+" blocks all pools", func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, 1, "digest-a", 1)
			tc.mutate(&samples[0])
			got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
			require.NoError(t, err)
			require.Empty(t, got.Capacity.Pools)
			require.Contains(t, strings.Join(got.Warnings, "\n"), "scheduler request placement missing")
		})
	}
	t.Run("workload mismatch errors", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].PodSchedulerRequests[0].Workload.ControllerName = "other"
		_, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.ErrorContains(t, err, "workload")
	})
	t.Run("multiple nodes errors", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].Containers = append(samples[0].Containers, matchingSidecar("1", "node-b"))
		samples[0].Controllers[0].Containers = append(samples[0].Controllers[0].Containers, matchingSidecarDeclaration())
		_, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.ErrorContains(t, err, "conflicting node placement")
	})
	t.Run("duplicate request identity errors", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].PodSchedulerRequests = append(samples[0].PodSchedulerRequests, samples[0].PodSchedulerRequests[0])
		_, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.ErrorContains(t, err, "duplicate Pod scheduler request")
	})
	t.Run("observed Pod missing reverse request blocks all pools", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-a", 1)
		samples[0].PodSchedulerRequests = nil
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Empty(t, got.Capacity.Pools)
		require.Contains(t, strings.Join(got.Warnings, "\n"), "scheduler request missing for observed Pod")
	})
	t.Run("old and new replicas each require a request", func(t *testing.T) {
		samples := analysisSamples(start, 1, "digest-new", 1)
		old := analysisContainer("a", "digest-old", "node-a", true, analysisInt64(50), analysisInt64(500), nil, 0)
		newRevision := analysisContainer("b", "digest-new", "node-a", true, analysisInt64(10), analysisInt64(100), nil, 0)
		samples[0].Containers = []ContainerObservation{old, newRevision}
		samples[0].PodSchedulerRequests[0].ReplicaKey = newRevision.ReplicaKey
		got, err := Analyze(samples, AnalysisOptions{Start: start, End: start, Interval: 5 * time.Minute})
		require.NoError(t, err)
		require.Empty(t, got.Capacity.Pools)
		require.Contains(t, strings.Join(got.Warnings, "\n"), old.ReplicaKey)
	})
}

func analysisSamples(start time.Time, count int, digest string, desired int32) []Sample {
	result := make([]Sample, count)
	for index := range result {
		observed := start.Add(time.Duration(index) * 5 * time.Minute)
		requestCPU, requestMemory, limitMemory := int64(250), int64(512), int64(768)
		usageCPU, usageMemory := int64(10), int64(100)
		workload := WorkloadRef{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api"}
		result[index] = Sample{
			SchemaVersion: SampleSchemaVersion,
			Header: SampleHeader{
				ClusterUID: "cluster-a", IntervalSeconds: 300, NamespaceScope: []string{"apps"},
				CollectionStartedAt: observed.Add(-time.Second), CollectionEndsAt: observed,
			},
			ObservedAt: observed, CollectionGeneration: "generation", CollectionDurationMillis: 1000,
			Controllers: []ControllerObservation{{
				Workload: workload, TemplateDigest: digest, Desired: desired, Ready: desired,
				Containers: []DeclaredContainer{{
					Name: "app", Type: "regular", Requests: Quantity{MilliCPU: &requestCPU, MemoryBytes: &requestMemory},
					Limits: Quantity{MemoryBytes: &limitMemory},
				}},
			}},
			Containers:           []ContainerObservation{analysisContainer("1", digest, "node-a", true, &usageCPU, &usageMemory, nil, 1)},
			PodSchedulerRequests: []PodSchedulerRequest{{Namespace: "apps", ReplicaKey: analysisReplica("1"), Workload: workload, Effective: Quantity{MilliCPU: &requestCPU, MemoryBytes: &requestMemory}}},
			Nodes:                []NodeObservation{{Name: "node-a", Pool: "core", Ready: true, Allocatable: Quantity{MilliCPU: analysisInt64(2000), MemoryBytes: analysisInt64(20000)}}},
		}
	}
	return result
}

func setControllerState(sample *Sample, digest string, desired int32) {
	sample.Controllers[0].TemplateDigest = digest
	sample.Controllers[0].Desired = desired
	for index := range sample.Containers {
		sample.Containers[index].TemplateDigest = digest
	}
}

func analysisContainer(replica, digest, node string, ready bool, cpu, memory, cpuLimit *int64, restarts int32) ContainerObservation {
	return ContainerObservation{
		Workload:   WorkloadRef{Namespace: "apps", ControllerKind: "Deployment", ControllerName: "api"},
		ReplicaKey: analysisReplica(replica), ContainerName: "app", ContainerType: "regular", TemplateDigest: digest,
		Ready: ready, Usage: Quantity{MilliCPU: cpu, MemoryBytes: memory},
		Requests:     Quantity{MilliCPU: analysisInt64(250), MemoryBytes: analysisInt64(512)},
		Limits:       Quantity{MilliCPU: cpuLimit, MemoryBytes: analysisInt64(768)},
		RestartCount: restarts, NodeName: node, NodePool: "core",
	}
}

func analysisTypedContainer(replica, containerType, digest, node string, ready bool, cpu, memory *int64) ContainerObservation {
	observation := analysisContainer(replica, digest, node, ready, cpu, memory, nil, 0)
	observation.ContainerName = containerType
	observation.ContainerType = containerType
	return observation
}

func matchingSidecar(replica, node string) ContainerObservation {
	observation := analysisContainer(replica, "digest-a", node, true, analysisInt64(5), analysisInt64(50), nil, 0)
	observation.ContainerName = "sidecar"
	return observation
}

func matchingSidecarDeclaration() DeclaredContainer {
	return matchingContainerDeclaration("sidecar", "regular")
}

func matchingContainerDeclaration(name, containerType string) DeclaredContainer {
	return DeclaredContainer{
		Name: name, Type: containerType,
		Requests: Quantity{MilliCPU: analysisInt64(250), MemoryBytes: analysisInt64(512)},
		Limits:   Quantity{MemoryBytes: analysisInt64(768)},
	}
}

func analysisReplica(seed string) string {
	if len(seed) > 64 {
		seed = seed[:64]
	}
	return "sha256:" + strings.Repeat("0", 64-len(seed)) + seed
}

func analysisInt64(value int64) *int64 { return &value }
