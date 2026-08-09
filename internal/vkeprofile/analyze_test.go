package vkeprofile

import (
	"math"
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
		name, secondDigest string
		changeAt           int
		wantSlots          int
		wantWarning        bool
	}{
		{name: "260 of 289 fails ceiling threshold", secondDigest: "digest-b", changeAt: 29, wantSlots: 260, wantWarning: true},
		{name: "261 of 289 passes ceiling threshold", secondDigest: "digest-b", changeAt: 28, wantSlots: 261},
		{name: "reversion is a new cohort", secondDigest: "digest-a", changeAt: 280, wantSlots: 9, wantWarning: true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			samples := analysisSamples(start, 289, "digest-a", 1)
			if strings.Contains(tc.name, "reversion") {
				for index := 10; index < tc.changeAt; index++ {
					setControllerState(&samples[index], "digest-b", 1)
				}
			} else {
				for index := tc.changeAt; index < len(samples); index++ {
					setControllerState(&samples[index], tc.secondDigest, 2)
				}
			}
			got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(24 * time.Hour), Interval: 5 * time.Minute})
			require.NoError(t, err)
			require.Equal(t, tc.wantSlots, got.Containers[0].CPUValidSlots)
			require.Equal(t, tc.wantSlots, got.Containers[0].MemoryValidSlots)
			require.Equal(t, 289, got.Containers[0].ExpectedSlots)
			if tc.wantWarning {
				require.Contains(t, strings.Join(got.Warnings, "\n"), "coverage")
			} else {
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

func TestAnalyzeMissingReplicaMetricsAndCPUCensoring(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	samples := analysisSamples(start, 3, "digest-a", 2)
	cpuLimit := int64(500)
	samples[0].Containers = []ContainerObservation{
		analysisContainer("1", "digest-a", "node-a", true, analysisInt64(10), analysisInt64(100), &cpuLimit, 0),
		analysisContainer("2", "digest-a", "node-a", true, analysisInt64(20), nil, nil, 0),
	}
	samples[1].Containers = []ContainerObservation{
		analysisContainer("1", "digest-a", "node-a", false, analysisInt64(999), analysisInt64(999), nil, 0),
		analysisContainer("2", "digest-a", "node-a", true, nil, analysisInt64(200), nil, 0),
	}
	samples[2].Containers = []ContainerObservation{
		analysisContainer("1", "digest-a", "node-a", true, analysisInt64(30), analysisInt64(300), nil, 0),
	}

	got, err := Analyze(samples, AnalysisOptions{Start: start, End: start.Add(10 * time.Minute), Interval: 5 * time.Minute})
	require.NoError(t, err)
	container := got.Containers[0]
	require.Equal(t, 2, container.CPUValidSlots)
	require.Equal(t, 3, container.MemoryValidSlots)
	require.Equal(t, 1, container.CPUUncensoredSlots, "a CPU limit on any Ready candidate censors that timestamp")
	require.Equal(t, int64(30), container.PeakMilliCPU)
	require.Equal(t, int64(300), container.PeakMemoryBytes)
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
	require.Equal(t, int64(9999), node.EffectiveRequestedCPU, "capacity requests report the latest scheduler demand once per Pod and do not alter usage ratios")
	require.Len(t, got.Capacity.Pools, 1)
	require.Equal(t, node.P95CPUToAllocatable, got.Capacity.Pools[0].P95CPUToAllocatable)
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
		Ready: ready, Usage: Quantity{MilliCPU: cpu, MemoryBytes: memory}, Limits: Quantity{MilliCPU: cpuLimit},
		RestartCount: restarts, NodeName: node, NodePool: "core",
	}
}

func analysisReplica(seed string) string {
	if len(seed) > 64 {
		seed = seed[:64]
	}
	return "sha256:" + strings.Repeat("0", 64-len(seed)) + seed
}

func analysisInt64(value int64) *int64 { return &value }
