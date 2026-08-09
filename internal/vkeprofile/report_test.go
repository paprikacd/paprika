package vkeprofile

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const reportDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestReportGoldenAndPrivacy(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))

	want, err := os.ReadFile("testdata/report.golden.md")
	require.NoError(t, err)
	require.Equal(t, string(want), output.String())
	require.Equal(t, 1, strings.Count(output.String(), "Raw evidence SHA-256: "))
	for _, forbidden := range []string{
		"raw-pod-uid", "Secret", "VULTR_API_KEY", "/tmp/kubeconfig", "api-token",
		"registry.example/private:latest", "ENV_VALUE", "annotation-value", "payload-body",
		"application log", "sh -c", "--password",
	} {
		require.NotContains(t, output.String(), forbidden)
	}
	require.NotContains(t, output.String(), "\x1b")
	require.NotContains(t, output.String(), "<script>")
}

func TestReportInventoryUnionDeterministicAndPrivate(t *testing.T) {
	t.Parallel()
	sample := reportInventorySample()
	before := sample
	inventory, err := BuildInventory(sample)
	require.NoError(t, err)
	var first, second bytes.Buffer
	require.NoError(t, RenderInventory(&first, inventory))
	require.NoError(t, RenderInventory(&second, inventory))
	require.Equal(t, first.String(), second.String())
	require.Equal(t, before, sample)
	for _, value := range []string{"Deployment", "scaled\\-zero", "CronJob", "nightly", "Job", "one\\-off", "Pod", "standalone", "fallback", "provider\\-managed"} {
		require.Contains(t, first.String(), value)
	}
	require.Contains(t, first.String(), "owner\\_resolution\\_incomplete")
	require.Contains(t, first.String(), "250m / 256Mi")
	require.Contains(t, first.String(), "node\\-a")
	require.NotContains(t, first.String(), "raw-pod-uid")
}

func TestReportRejectsInvalidProvenanceAndCoverage(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	tests := map[string]func(*Provenance){
		"empty cluster UID":        func(value *Provenance) { value.ClusterUID = "" },
		"raw digest uppercase":     func(value *Provenance) { value.RawEvidenceSHA256 = strings.ToUpper(reportDigest) },
		"policy digest short":      func(value *Provenance) { value.PolicySHA256 = "abc" },
		"non UTC start":            func(value *Provenance) { value.Start = value.Start.In(time.FixedZone("UTC-like", 0)) },
		"non UTC end":              func(value *Provenance) { value.End = value.End.In(time.FixedZone("UTC-like", 0)) },
		"nonpositive interval":     func(value *Provenance) { value.Interval = 0 },
		"misaligned inclusive end": func(value *Provenance) { value.End = value.End.Add(time.Second) },
		"wrong expected count":     func(value *Provenance) { value.ExpectedSamples-- },
		"too many samples":         func(value *Provenance) { value.SampleCount = value.ExpectedSamples + 1 },
		"wrong minimum CPU":        func(value *Provenance) { value.MinimumCPUCoverage-- },
		"wrong minimum memory":     func(value *Provenance) { value.MinimumMemoryCoverage-- },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := provenance
			mutate(&changed)
			err := RenderMarkdown(io.Discard, analysis, policy, fit, changed)
			require.Error(t, err)
		})
	}
}

func TestReportRejectsPolicyCoverageAndDuplicates(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	t.Run("stale policy", func(t *testing.T) {
		changed := policy
		changed.Entries = append(changed.Entries, reportPolicy("stale", "main"))
		require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, changed, fit, provenance), "stale")
	})
	t.Run("unmatched analysis", func(t *testing.T) {
		changed := analysis
		changed.Containers = append(changed.Containers, changed.Containers[0])
		changed.Containers[1].Key.ContainerName = "unmatched"
		require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "no exact policy match")
	})
	t.Run("duplicate analysis", func(t *testing.T) {
		changed := analysis
		changed.Containers = append(changed.Containers, changed.Containers[0])
		require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "duplicate")
	})
	t.Run("duplicate fit node", func(t *testing.T) {
		changed := fit
		changed.Scenarios[0].Nodes = append(changed.Scenarios[0].Nodes, changed.Scenarios[0].Nodes[0])
		require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, changed, provenance), "duplicate")
	})
}

func TestReportUnknownFitStatusFailsClosed(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	for _, status := range []string{"", "maybe"} {
		fit.Status = status
		fit.BlockedReasons = []string{"unsafe|reason\n<script>"}
		var output bytes.Buffer
		require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
		require.Contains(t, output.String(), "**Fit status:** blocked")
		require.NotContains(t, output.String(), "**Fit status:** pass")
		require.Contains(t, output.String(), "unsafe\\|reason\\n&lt;script&gt;")
	}
}

func TestReportFitPassRequiresUnblockedScenarios(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	fit.Status = "pass"
	fit.BlockedReasons = nil
	fit.Scenarios[0].BlockedReasons = []string{"scenario unsafe"}
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "**Fit status:** blocked")
	require.NotContains(t, output.String(), "**Fit status:** pass")
}

func TestReportShortLivedAlwaysShowsReviewedConcurrency(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	analysis.Containers[0].Key.ControllerKind = "CronJob"
	analysis.Containers[0].Key.ControllerName = "nightly"
	analysis.Containers[0].DesiredReplicas = 0
	policy.Entries[0].Key = analysis.Containers[0].Key
	policy.Entries[0].ShortLived = true
	policy.Entries[0].ShortLivedFitConcurrency = reportInt32(3)
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "true/3")
	require.Contains(t, output.String(), "short\\_lived\\_workload")
}

func TestReportEscapesInjectedRawHashHeader(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	analysis.Warnings = append(analysis.Warnings, "Raw evidence SHA-256: "+strings.Repeat("a", 64))
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Equal(t, 1, strings.Count(output.String(), "Raw evidence SHA-256: "))
}

func TestReportZeroContainersRendersExplicitCoverage(t *testing.T) {
	t.Parallel()
	_, _, fit, provenance := reportFixture()
	analysis := Analysis{}
	policy := Policy{}
	provenance.MinimumCPUCoverage = 0
	provenance.MinimumMemoryCoverage = 0
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "Minimum per-container coverage: n/a (no containers)")
}

func TestReportWriterErrorsAndShortWrites(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	require.ErrorIs(t, RenderMarkdown(reportErrorWriter{}, analysis, policy, fit, provenance), errReportWriter)
	require.ErrorIs(t, RenderMarkdown(reportShortWriter{}, analysis, policy, fit, provenance), io.ErrShortWrite)
	require.ErrorIs(t, RenderInventory(reportErrorWriter{}, Inventory{}), errReportWriter)
	require.ErrorIs(t, RenderInventory(reportShortWriter{}, Inventory{}), io.ErrShortWrite)
}

func TestReportRejectsInvalidCapacityFitAndInventoryQuantities(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	t.Run("non-finite actual utilization", func(t *testing.T) {
		changed := analysis
		changed.Capacity.Nodes = append([]CapacitySeries(nil), analysis.Capacity.Nodes...)
		changed.Capacity.Nodes[0].P95CPUToAllocatable = math.NaN()
		require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "capacity")
	})
	t.Run("negative fit quantity", func(t *testing.T) {
		changed := fit
		changed.Scenarios = append([]FitScenario(nil), fit.Scenarios...)
		changed.Scenarios[0].Nodes = append([]FitNode(nil), fit.Scenarios[0].Nodes...)
		changed.Scenarios[0].Nodes[0].Requested.MilliCPU = reportInt64(-1)
		require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, changed, provenance), "fit")
	})
	t.Run("negative inventory declaration", func(t *testing.T) {
		inventory := Inventory{Controllers: []InventoryController{{
			Workload:       WorkloadRef{Namespace: "prod", ControllerKind: "Deployment", ControllerName: "api"},
			TemplateDigest: "sha256:" + reportDigest, Source: "direct-controller",
			Containers: []DeclaredContainer{{Name: "main", Type: "regular", Requests: Quantity{MilliCPU: reportInt64(-1)}}},
		}}}
		require.ErrorContains(t, RenderInventory(io.Discard, inventory), "inventory")
	})
}

func TestReportDoesNotMutateInputs(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	analysisBefore, policyBefore, fitBefore := analysis, policy, fit
	require.NoError(t, RenderMarkdown(io.Discard, analysis, policy, fit, provenance))
	require.Equal(t, analysisBefore, analysis)
	require.Equal(t, policyBefore, policy)
	require.Equal(t, fitBefore, fit)
}

var errReportWriter = errors.New("report writer failed")

type reportErrorWriter struct{}

func (reportErrorWriter) Write([]byte) (int, error) { return 0, errReportWriter }

type reportShortWriter struct{}

func (reportShortWriter) Write(value []byte) (int, error) { return len(value) - 1, nil }

func reportFixture() (Analysis, Policy, FitResult, Provenance) {
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	key := PolicyKey{Namespace: "prod", ControllerKind: "Deployment", ControllerName: "api", ContainerName: "main", ContainerType: "regular"}
	cpuRequest, cpuLimit, memoryRequest, memoryLimit := int64(250), int64(500), int64(256<<20), int64(512<<20)
	analysis := Analysis{
		Containers: []ContainerAnalysis{{
			Key: key, TemplateDigest: "sha256:" + reportDigest, DesiredReplicas: 2,
			WindowStart: start, WindowEnd: start.Add(24 * time.Hour), ExpectedSlots: 289,
			CPUValidSlots: 288, MemoryValidSlots: 287, CPUUncensoredSlots: 0,
			CurrentRequests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest},
			CurrentLimits:   Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit},
			P95MilliCPU:     40, P99MemoryBytes: 96 << 20, PeakMilliCPU: 80, PeakMemoryBytes: 110 << 20,
			RestartDelta: 1, LastReasons: []string{"OOMKilled", "hostile|reason"},
		}},
		Capacity: CapacityAnalysis{
			Nodes: []CapacitySeries{{Name: "node|a", Pool: "core\nblue", ExpectedSlots: 289, ValidSlots: 288, P95CPUToAllocatable: .125, P99MemoryToAllocatable: .25, EffectiveRequestedCPU: 750, EffectiveRequestedMemory: 768 << 20}},
			Pools: []CapacitySeries{{Name: "core", Pool: "core", ExpectedSlots: 289, ValidSlots: 288, P95CPUToAllocatable: .2, P99MemoryToAllocatable: .3, EffectiveRequestedCPU: 1500, EffectiveRequestedMemory: 1536 << 20}},
		},
		Controllers: []ControllerObservation{
			{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Deployment", ControllerName: "scaled-zero"}, TemplateDigest: "sha256:" + strings.Repeat("a", 64), Desired: 0, Ready: 0, Containers: []DeclaredContainer{{Name: "worker", Type: "regular", Requests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}, Limits: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}}}},
			{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "CronJob", ControllerName: "nightly"}, TemplateDigest: "sha256:" + strings.Repeat("b", 64), Containers: []DeclaredContainer{{Name: "job", Type: "regular"}}, ShortLived: true},
			{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Job", ControllerName: "one-off"}, TemplateDigest: "sha256:" + strings.Repeat("c", 64), Containers: []DeclaredContainer{{Name: "job", Type: "regular"}}, ShortLived: true},
		},
		Warnings: []string{"owner_resolution_incomplete", "warning|hostile"},
	}
	entry := reportPolicy(key.ControllerName, key.ContainerName)
	entry.Key = key
	entry.RiskRationale = "review <script>\nline|two\x1b[31m *_ [link](bad)"
	policy := Policy{Entries: []PolicyEntry{entry}}
	fit := FitResult{
		Status: "blocked", BlockedReasons: []string{"insufficient capacity|core\nretry"},
		Scenarios: []FitScenario{{
			SurvivingCoreNodes: []string{"node|a", "node-b"}, RemovedCoreNodes: []string{"node-c"},
			Nodes:          []FitNode{{Name: "node|a", Pool: "core", Allocatable: Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)}, Requested: Quantity{MilliCPU: reportInt64(750), MemoryBytes: reportInt64(768 << 20)}, Free: Quantity{MilliCPU: reportInt64(1250), MemoryBytes: reportInt64(3328 << 20)}}},
			Placements:     []FitPlacement{{Workload: WorkloadRef{Namespace: key.Namespace, ControllerKind: key.ControllerKind, ControllerName: key.ControllerName}, Replica: 0, Node: "node|a", Effective: Quantity{MilliCPU: reportInt64(150), MemoryBytes: reportInt64(192 << 20)}}},
			BlockedReasons: []string{"anti-affinity <blocked>"},
		}},
	}
	provenance := Provenance{ClusterUID: "cluster-uid-safe", Interval: 5 * time.Minute, Start: start, End: start.Add(24 * time.Hour), SampleCount: 288, ExpectedSamples: 289, MinimumCPUCoverage: 288, MinimumMemoryCoverage: 287, RawEvidenceSHA256: reportDigest, PolicySHA256: strings.Repeat("f", 64)}
	return analysis, policy, fit, provenance
}

func reportPolicy(controller, container string) PolicyEntry {
	return PolicyEntry{
		Key:           PolicyKey{Namespace: "prod", ControllerKind: "Deployment", ControllerName: controller, ContainerName: container, ContainerType: "regular"},
		ResourceClass: "stateless", PlacementClass: "selective_shared", CPULimitPolicy: "bounded", MemoryLimitPolicy: "default_150",
		Risk: "medium", RiskRationale: "reviewed", OwnerKind: "source", OwnerRepository: "https://github.com/acme/repo", OwnerPath: "deploy/workload.yaml",
	}
}

func reportInventorySample() Sample {
	cpu, memory := int64(250), int64(256<<20)
	q := Quantity{MilliCPU: &cpu, MemoryBytes: &memory}
	controllers := []ControllerObservation{
		{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Deployment", ControllerName: "scaled-zero"}, TemplateDigest: "sha256:" + strings.Repeat("a", 64), Containers: []DeclaredContainer{{Name: "main", Type: "regular", Requests: q}}, Scheduling: SchedulingProjection{ToleratesSearch: true}},
		{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "CronJob", ControllerName: "nightly"}, TemplateDigest: "sha256:" + strings.Repeat("b", 64), Containers: []DeclaredContainer{{Name: "job", Type: "regular"}}, ShortLived: true},
		{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Job", ControllerName: "one-off"}, TemplateDigest: "sha256:" + strings.Repeat("c", 64), Containers: []DeclaredContainer{{Name: "job", Type: "regular"}}, ShortLived: true},
	}
	containers := []ContainerObservation{
		{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Pod", ControllerName: "standalone"}, ReplicaKey: "sha256:" + strings.Repeat("1", 64), ContainerName: "main", ContainerType: "regular", TemplateDigest: "sha256:" + strings.Repeat("d", 64), Requests: q},
		{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "ReplicaSet", ControllerName: "fallback"}, ReplicaKey: "sha256:" + strings.Repeat("2", 64), ContainerName: "main", ContainerType: "regular", TemplateDigest: "sha256:" + strings.Repeat("e", 64), Requests: q},
		{Workload: WorkloadRef{Namespace: "kube-system", ControllerKind: "DaemonSet", ControllerName: "provider-managed"}, ReplicaKey: "sha256:" + strings.Repeat("3", 64), ContainerName: "agent", ContainerType: "regular", TemplateDigest: "sha256:" + strings.Repeat("f", 64), Requests: q},
	}
	return Sample{Controllers: controllers, Containers: containers, PodSchedulerRequests: []PodSchedulerRequest{{Namespace: "prod", ReplicaKey: "sha256:" + strings.Repeat("1", 64), Workload: containers[0].Workload, Effective: q}}, Nodes: []NodeObservation{{Name: "node-a", Pool: "core", Allocatable: Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)}, Ready: true}}, WarningCodes: []string{"owner_resolution_incomplete"}}
}

func reportInt64(value int64) *int64 { return &value }

func reportInt32(value int32) *int32 { return &value }
