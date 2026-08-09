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
	"unicode/utf8"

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

func TestReportPodLevelRequestsAndOverheadAreExplicitAndValidated(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixtureWithAnalyzedController()
	zero := int64(0)
	analysis.Controllers[0].PodLevelRequests = Quantity{MilliCPU: &zero, MemoryBytes: &zero}
	analysis.Controllers[0].Overhead = Quantity{}
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "| pod-level request | overhead |")
	require.Contains(t, output.String(), "| 0m / 0Mi | n/a / n/a |")

	t.Run("analysis negative Pod-level CPU", func(t *testing.T) {
		changed := cloneReportAnalysis(analysis)
		changed.Controllers[0].PodLevelRequests.MilliCPU = reportInt64(-1)
		require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "pod-level")
	})
	t.Run("analysis negative overhead memory", func(t *testing.T) {
		changed := cloneReportAnalysis(analysis)
		changed.Controllers[0].Overhead.MemoryBytes = reportInt64(-1)
		require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "overhead")
	})
	t.Run("inventory Build and render preserve zero versus absent", func(t *testing.T) {
		sample := reportInventorySample()
		sample.Controllers[0].PodLevelRequests = Quantity{MilliCPU: &zero, MemoryBytes: &zero}
		sample.Controllers[0].Overhead = Quantity{}
		inventory, err := BuildInventory(sample)
		require.NoError(t, err)
		var rendered bytes.Buffer
		require.NoError(t, RenderInventory(&rendered, inventory))
		require.Contains(t, rendered.String(), "| pod-level request | overhead |")
		require.Contains(t, rendered.String(), "| 0m / 0Mi | n/a / n/a |")
	})
	t.Run("inventory negative overhead fails", func(t *testing.T) {
		sample := reportInventorySample()
		sample.Controllers[0].Overhead.MilliCPU = reportInt64(-1)
		_, err := BuildInventory(sample)
		require.ErrorContains(t, err, "overhead")
	})
	t.Run("direct inventory negative Pod-level memory fails", func(t *testing.T) {
		inventory, err := BuildInventory(reportInventorySample())
		require.NoError(t, err)
		inventory.Controllers[0].PodLevelRequests.MemoryBytes = reportInt64(-1)
		require.ErrorContains(t, RenderInventory(io.Discard, inventory), "pod-level")
	})
}

func TestReportCompleteControllerUnionRequiresPolicyAndSynthesizesMissingEvidence(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	missing := analysis.Controllers[0]
	apiController := analysis.Controllers[len(analysis.Controllers)-1]
	analysis.Controllers = []ControllerObservation{apiController, missing}
	policy.Entries = []PolicyEntry{policy.Entries[0]}
	provenance.MinimumCPUCoverage = 0
	provenance.MinimumMemoryCoverage = 0
	var output bytes.Buffer
	err := RenderMarkdown(&output, analysis, policy, fit, provenance)
	require.ErrorContains(t, err, "no exact policy match")

	for _, container := range missing.Containers {
		policy.Entries = append(policy.Entries, reportPolicyEntry(missing.Workload, container, false, nil))
	}
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "Deployment/scaled\\-zero")
	require.Contains(t, output.String(), "setup/init")
	require.Contains(t, output.String(), "proxy/restartable\\_init")
	require.Contains(t, output.String(), "CPU 0/289, memory 0/289")
	require.Contains(t, output.String(), "| n/a | n/a | n/a | CPU 0/289")
	require.Contains(t, output.String(), "insufficient\\_cpu\\_coverage")
	require.Contains(t, output.String(), "CPU n/a/n/a; memory n/a/n/a")
}

func TestBuildReportDecisionsReturnsExactControllerDeclarationUnion(t *testing.T) {
	t.Parallel()
	analysis, policy, _, provenance := reportFixture()
	decisions, err := BuildReportDecisions(analysis, policy, provenance)
	require.NoError(t, err)
	declared := make(map[PolicyKey]struct{})
	for _, controller := range analysis.Controllers {
		for _, container := range controller.Containers {
			declared[policyKeyFor(controller.Workload, container)] = struct{}{}
		}
	}
	require.Len(t, decisions, len(declared))
	for _, decision := range decisions {
		_, ok := declared[decision.Key]
		require.True(t, ok)
		delete(declared, decision.Key)
	}
	require.Empty(t, declared)

	changed := deepClonePolicyForReportTest(policy)
	changed.Entries = changed.Entries[:1]
	_, err = BuildReportDecisions(analysis, changed, provenance)
	require.ErrorContains(t, err, "exact policy")
}

func TestReportRejectsAnalyzedContainerWithoutExactControllerDeclaration(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixtureWithAnalyzedController()
	analysis.Controllers = nil
	require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, fit, provenance), "direct controller declaration")
}

func TestReportRejectsInvalidControllerTrustEvidence(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixtureWithAnalyzedController()
	tests := map[string]func(*Analysis){
		"duplicate workload":    func(value *Analysis) { value.Controllers = append(value.Controllers, value.Controllers[0]) },
		"invalid workload":      func(value *Analysis) { value.Controllers[0].Workload.Namespace = "" },
		"empty digest":          func(value *Analysis) { value.Controllers[0].TemplateDigest = "" },
		"malformed digest":      func(value *Analysis) { value.Controllers[0].TemplateDigest = reportDigest },
		"negative desired":      func(value *Analysis) { value.Controllers[0].Desired = -1 },
		"ready exceeds desired": func(value *Analysis) { value.Controllers[0].Ready = value.Controllers[0].Desired + 1 },
		"empty declaration":     func(value *Analysis) { value.Controllers[0].Containers[0].Name = "" },
		"duplicate declaration": func(value *Analysis) {
			value.Controllers[0].Containers = append(value.Controllers[0].Containers, value.Controllers[0].Containers[0])
		},
		"invalid container type": func(value *Analysis) { value.Controllers[0].Containers[0].Type = "ephemeral" },
		"negative declaration":   func(value *Analysis) { value.Controllers[0].Containers[0].Requests.MilliCPU = reportInt64(-1) },
		"malformed topology ref": func(value *Analysis) { value.Controllers[0].Scheduling.ReferencedTopologyKeys = []string{"bad key"} },
		"duplicate topology ref": func(value *Analysis) {
			value.Controllers[0].Scheduling.ReferencedTopologyKeys = []string{"kubernetes.io/hostname", "kubernetes.io/hostname"}
		},
		"duplicate required node term": func(value *Analysis) {
			term := []NodeRequirement{{Key: "kubernetes.io/os", Operator: "In", Values: []string{"linux"}}}
			value.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{term, term}
		},
		"malformed required node value": func(value *Analysis) {
			value.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{{{Key: "kubernetes.io/os", Operator: "In", Values: []string{"*"}}}}
		},
		"analyzed digest mismatch":      func(value *Analysis) { value.Containers[0].TemplateDigest = "sha256:" + strings.Repeat("9", 64) },
		"analyzed desired mismatch":     func(value *Analysis) { value.Containers[0].DesiredReplicas++ },
		"analyzed declaration mismatch": func(value *Analysis) { value.Containers[0].CurrentRequests.MilliCPU = reportInt64(999) },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := cloneReportAnalysis(analysis)
			mutate(&changed)
			require.Error(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance))
		})
	}

	t.Run("short-lived mismatch", func(t *testing.T) {
		changedAnalysis := cloneReportAnalysis(analysis)
		changedPolicy := policy
		changedAnalysis.Controllers[0].Workload.ControllerKind = "CronJob"
		changedAnalysis.Containers[0].Key.ControllerKind = "CronJob"
		changedPolicy.Entries = append([]PolicyEntry(nil), policy.Entries...)
		changedPolicy.Entries[0].Key.ControllerKind = "CronJob"
		changedPolicy.Entries[0].ShortLived = true
		changedPolicy.Entries[0].ShortLivedFitConcurrency = reportInt32(2)
		require.ErrorContains(t, RenderMarkdown(io.Discard, changedAnalysis, changedPolicy, fit, provenance), "short-lived")
	})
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

func TestReportInventoryRejectsIncompleteOrDuplicateEvidence(t *testing.T) {
	t.Parallel()
	sample := reportInventorySample()
	t.Run("duplicate scheduler request", func(t *testing.T) {
		changed := sample
		changed.PodSchedulerRequests = append(changed.PodSchedulerRequests, changed.PodSchedulerRequests[0])
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "duplicate")
	})
	t.Run("invalid scheduler hash", func(t *testing.T) {
		changed := sample
		changed.PodSchedulerRequests = append([]PodSchedulerRequest(nil), sample.PodSchedulerRequests...)
		changed.PodSchedulerRequests[0].ReplicaKey = "raw-pod-uid"
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "replica_key")
	})
	t.Run("invalid observed replica hash", func(t *testing.T) {
		changed := sample
		changed.Containers = append([]ContainerObservation(nil), sample.Containers...)
		changed.Containers[0].ReplicaKey = "raw-pod-uid"
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "replica_key")
	})
	t.Run("negative scheduler request", func(t *testing.T) {
		changed := sample
		changed.PodSchedulerRequests = clonePodSchedulerRequests(sample.PodSchedulerRequests)
		changed.PodSchedulerRequests[0].Effective.MilliCPU = reportInt64(-1)
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "effective request")
	})
	t.Run("empty controller digest", func(t *testing.T) {
		changed := sample
		changed.Controllers = append([]ControllerObservation(nil), sample.Controllers...)
		changed.Controllers[0].TemplateDigest = ""
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "template digest")
	})
	t.Run("direct renderer invalid source", func(t *testing.T) {
		inventory, err := BuildInventory(sample)
		require.NoError(t, err)
		inventory.Controllers[0].Source = "guessed"
		require.ErrorContains(t, RenderInventory(io.Discard, inventory), "source")
	})
	t.Run("direct renderer duplicate scheduler request", func(t *testing.T) {
		inventory, err := BuildInventory(sample)
		require.NoError(t, err)
		inventory.PodSchedulerRequests = append(inventory.PodSchedulerRequests, inventory.PodSchedulerRequests[0])
		require.ErrorContains(t, RenderInventory(io.Discard, inventory), "duplicate")
	})
	t.Run("direct renderer empty digest", func(t *testing.T) {
		inventory, err := BuildInventory(sample)
		require.NoError(t, err)
		inventory.Controllers[0].TemplateDigest = ""
		require.ErrorContains(t, RenderInventory(io.Discard, inventory), "template digest")
	})
	t.Run("empty node pool", func(t *testing.T) {
		changed := sample
		changed.Nodes = append([]NodeObservation(nil), sample.Nodes...)
		changed.Nodes[0].Pool = ""
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "node")
	})
	t.Run("invalid node topology", func(t *testing.T) {
		changed := sample
		changed.Nodes = append([]NodeObservation(nil), sample.Nodes...)
		changed.Nodes[0].Topology = map[string]string{"bad key": "value"}
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "topology")
	})
	t.Run("missing node allocatable safety field", func(t *testing.T) {
		changed := sample
		changed.Nodes = cloneNodeObservations(sample.Nodes)
		changed.Nodes[0].Allocatable.MemoryBytes = nil
		_, err := BuildInventory(changed)
		require.ErrorContains(t, err, "allocatable safety fields")
	})
}

func TestReportInventoryReplicaKeyIsGloballyUnique(t *testing.T) {
	t.Parallel()
	sample := reportInventorySample()
	duplicate := sample.PodSchedulerRequests[0]
	duplicate.Namespace = "other"
	duplicate.Workload = WorkloadRef{Namespace: "other", ControllerKind: "Pod", ControllerName: "other"}
	sample.PodSchedulerRequests = append(sample.PodSchedulerRequests, duplicate)
	_, err := BuildInventory(sample)
	require.ErrorContains(t, err, "duplicate")

	sample.PodSchedulerRequests[1].ReplicaKey = "sha256:" + strings.Repeat("9", 64)
	_, err = BuildInventory(sample)
	require.NoError(t, err)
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
		"zero samples":             func(value *Provenance) { value.SampleCount = 0 },
		"wrong minimum CPU":        func(value *Provenance) { value.MinimumCPUCoverage++ },
		"wrong minimum memory":     func(value *Provenance) { value.MinimumMemoryCoverage++ },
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

func TestReportBindsEveryAnalyzedCohortToProvenance(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixtureWithAnalyzedController()
	tests := map[string]func(*ContainerAnalysis){
		"cohort from another day": func(value *ContainerAnalysis) {
			value.WindowStart = value.WindowStart.Add(24 * time.Hour)
			value.WindowEnd = value.WindowEnd.Add(24 * time.Hour)
		},
		"non UTC cohort start": func(value *ContainerAnalysis) {
			value.WindowStart = value.WindowStart.In(time.FixedZone("UTC-like", 0))
		},
		"non UTC cohort end":       func(value *ContainerAnalysis) { value.WindowEnd = value.WindowEnd.In(time.FixedZone("UTC-like", 0)) },
		"wrong expected count":     func(value *ContainerAnalysis) { value.ExpectedSlots-- },
		"negative CPU coverage":    func(value *ContainerAnalysis) { value.CPUValidSlots = -1 },
		"negative memory coverage": func(value *ContainerAnalysis) { value.MemoryValidSlots = -1 },
		"uncensored exceeds CPU":   func(value *ContainerAnalysis) { value.CPUUncensoredSlots = value.CPUValidSlots + 1 },
		"CPU exceeds expected":     func(value *ContainerAnalysis) { value.CPUValidSlots = value.ExpectedSlots + 1 },
		"memory exceeds expected":  func(value *ContainerAnalysis) { value.MemoryValidSlots = value.ExpectedSlots + 1 },
		"CPU exceeds samples":      func(value *ContainerAnalysis) { value.CPUValidSlots = provenance.SampleCount + 1 },
		"memory exceeds samples":   func(value *ContainerAnalysis) { value.MemoryValidSlots = provenance.SampleCount + 1 },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := cloneReportAnalysis(analysis)
			mutate(&changed.Containers[0])
			require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "provenance")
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
		require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "direct controller declaration")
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
	require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, fit, provenance), "pass")
}

func TestReportValidatesCompleteFitEvidence(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	fit.Status = "pass"
	fit.BlockedReasons = nil
	fit.Scenarios[0].BlockedReasons = nil
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "**Fit status:** pass")
	require.NotContains(t, output.String(), "**Fit status:** blocked")

	tests := map[string]func(*FitResult){
		"empty pass":           func(value *FitResult) { value.Scenarios = nil },
		"pass result reason":   func(value *FitResult) { value.BlockedReasons = []string{"blocked"} },
		"pass scenario reason": func(value *FitResult) { value.Scenarios[0].BlockedReasons = []string{"blocked"} },
		"duplicate survivor": func(value *FitResult) {
			value.Scenarios[0].SurvivingCoreNodes = append(value.Scenarios[0].SurvivingCoreNodes, value.Scenarios[0].SurvivingCoreNodes[0])
		},
		"duplicate removed": func(value *FitResult) {
			value.Scenarios[0].RemovedCoreNodes = append(value.Scenarios[0].RemovedCoreNodes, value.Scenarios[0].RemovedCoreNodes[0])
		},
		"survivor removed overlap": func(value *FitResult) {
			value.Scenarios[0].RemovedCoreNodes = append(value.Scenarios[0].RemovedCoreNodes, value.Scenarios[0].SurvivingCoreNodes[0])
		},
		"survivor missing node": func(value *FitResult) { value.Scenarios[0].SurvivingCoreNodes[0] = "missing-node" },
		"empty pass nodes": func(value *FitResult) {
			value.Scenarios[0].Nodes = nil
			value.Scenarios[0].Placements = nil
			value.Scenarios[0].SurvivingCoreNodes = nil
		},
		"placement missing node": func(value *FitResult) { value.Scenarios[0].Placements[0].Node = "missing-node" },
		"duplicate placement": func(value *FitResult) {
			value.Scenarios[0].Placements = append(value.Scenarios[0].Placements, value.Scenarios[0].Placements[0])
		},
		"negative replica":          func(value *FitResult) { value.Scenarios[0].Placements[0].Replica = -1 },
		"missing placement CPU":     func(value *FitResult) { value.Scenarios[0].Placements[0].Effective.MilliCPU = nil },
		"negative placement memory": func(value *FitResult) { value.Scenarios[0].Placements[0].Effective.MemoryBytes = reportInt64(-1) },
		"missing node memory":       func(value *FitResult) { value.Scenarios[0].Nodes[0].Free.MemoryBytes = nil },
		"node accounting mismatch":  func(value *FitResult) { value.Scenarios[0].Nodes[0].Free.MilliCPU = reportInt64(1) },
		"placement accounting mismatch": func(value *FitResult) {
			value.Scenarios[0].Placements[0].Effective.MilliCPU = reportInt64(149)
		},
		"node accounting overflow": func(value *FitResult) {
			value.Scenarios[0].Nodes[0].Allocatable.MilliCPU = reportInt64(math.MaxInt64)
			value.Scenarios[0].Nodes[0].Requested.MilliCPU = reportInt64(math.MaxInt64)
			value.Scenarios[0].Nodes[0].Free.MilliCPU = reportInt64(1)
		},
		"placement accounting overflow": func(value *FitResult) {
			value.Scenarios[0].Nodes[0].Allocatable.MilliCPU = reportInt64(math.MaxInt64)
			value.Scenarios[0].Nodes[0].Requested.MilliCPU = reportInt64(math.MaxInt64)
			value.Scenarios[0].Nodes[0].Free.MilliCPU = reportInt64(0)
			value.Scenarios[0].Placements[0].Effective.MilliCPU = reportInt64(math.MaxInt64)
			second := value.Scenarios[0].Placements[0]
			second.Replica++
			second.Effective = Quantity{MilliCPU: reportInt64(1), MemoryBytes: reportInt64(0)}
			value.Scenarios[0].Placements = append(value.Scenarios[0].Placements, second)
		},
		"duplicate scenario": func(value *FitResult) {
			value.Scenarios = append(value.Scenarios, deepCloneFitForReportTest(*value).Scenarios[0])
		},
		"duplicate result reason": func(value *FitResult) {
			value.Status = "blocked"
			value.BlockedReasons = []string{"same", "same"}
		},
		"duplicate scenario reason": func(value *FitResult) {
			value.Status = "blocked"
			value.BlockedReasons = []string{"blocked"}
			value.Scenarios[0].BlockedReasons = []string{"same", "same"}
		},
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := deepCloneFitForReportTest(fit)
			mutate(&changed)
			require.Error(t, RenderMarkdown(io.Discard, analysis, policy, changed, provenance))
		})
	}
}

func TestReportBlockedFitRequiresReasonsAndAllowsEmptyPartialEvidence(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	fit.Status = "blocked"
	fit.BlockedReasons = nil
	fit.Scenarios = nil
	require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, fit, provenance), "reason")

	fit.BlockedReasons = []string{"projection unavailable"}
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, analysis, policy, fit, provenance))
	require.Contains(t, output.String(), "**Fit status:** blocked")
	require.NotContains(t, output.String(), "**Fit status:** pass")
}

func TestReportFitValidationErrorsAreDeterministic(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	_ = analysis
	_ = policy
	_ = provenance
	fit.Status = "pass"
	fit.BlockedReasons = nil
	fit.Scenarios[0].BlockedReasons = nil
	fit.Scenarios[0].Placements[0].Effective.MilliCPU = reportInt64(149)
	fit.Scenarios[0].Nodes[1].Requested.MilliCPU = reportInt64(1)
	fit.Scenarios[0].Nodes[1].Free.MilliCPU = reportInt64(1999)
	errorsSeen := make(map[string]struct{})
	for range 20 {
		changed := deepCloneFitForReportTest(fit)
		err := validateAndSortFit(&changed)
		require.Error(t, err)
		errorsSeen[err.Error()] = struct{}{}
	}
	require.Len(t, errorsSeen, 1)
}

func TestReportFitRejectsRemovedNodesFromAccountingAndPlacements(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	fit.Status = "pass"
	fit.BlockedReasons = nil
	fit.Scenarios[0].BlockedReasons = nil
	removedNode := FitNode{
		Name: "node-c", Pool: "core",
		Allocatable: Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)},
		Requested:   Quantity{MilliCPU: reportInt64(0), MemoryBytes: reportInt64(0)},
		Free:        Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)},
	}

	t.Run("removed node appears in node accounting", func(t *testing.T) {
		changed := deepCloneFitForReportTest(fit)
		changed.Scenarios[0].Nodes = append(changed.Scenarios[0].Nodes, removedNode)
		require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, changed, provenance), "removed")
	})
	t.Run("removed node hosts placement", func(t *testing.T) {
		changed := deepCloneFitForReportTest(fit)
		changed.Scenarios[0].Nodes[0].Requested = Quantity{MilliCPU: reportInt64(0), MemoryBytes: reportInt64(0)}
		changed.Scenarios[0].Nodes[0].Free = deepCloneQuantityForReportTest(changed.Scenarios[0].Nodes[0].Allocatable)
		removedNode.Requested = deepCloneQuantityForReportTest(changed.Scenarios[0].Placements[0].Effective)
		removedNode.Free = Quantity{MilliCPU: reportInt64(1850), MemoryBytes: reportInt64(3904 << 20)}
		changed.Scenarios[0].Nodes = append(changed.Scenarios[0].Nodes, removedNode)
		changed.Scenarios[0].Placements[0].Node = removedNode.Name
		require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, changed, provenance), "removed")
	})
	t.Run("placement directly targets absent removed node", func(t *testing.T) {
		changed := deepCloneFitForReportTest(fit)
		changed.Scenarios[0].Placements[0].Node = removedNode.Name
		require.ErrorContains(t, RenderMarkdown(io.Discard, analysis, policy, changed, provenance), "removed")
	})
}

func TestReportShortLivedAlwaysShowsReviewedConcurrency(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixtureWithAnalyzedController()
	analysis.Containers[0].Key.ControllerKind = "CronJob"
	analysis.Containers[0].Key.ControllerName = "nightly"
	analysis.Controllers[0].Workload.ControllerKind = "CronJob"
	analysis.Controllers[0].Workload.ControllerName = "nightly"
	analysis.Controllers[0].ShortLived = true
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

func TestReportBindsCapacityToProvenanceAndBoundsPercentFormatting(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	tests := map[string]func(*Analysis){
		"node expected mismatch": func(value *Analysis) {
			value.Capacity.Nodes[0].ExpectedSlots = 1
			value.Capacity.Nodes[0].ValidSlots = 1
		},
		"pool expected mismatch":     func(value *Analysis) { value.Capacity.Pools[0].ExpectedSlots-- },
		"node valid exceeds samples": func(value *Analysis) { value.Capacity.Nodes[0].ValidSlots = provenance.SampleCount + 1 },
		"pool identity inconsistent": func(value *Analysis) { value.Capacity.Pools[0].Pool = "different" },
	}
	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := deepCloneAnalysisForReportTest(analysis)
			mutate(&changed)
			require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "capacity")
		})
	}

	boundary := math.MaxFloat64 / 100
	changed := deepCloneAnalysisForReportTest(analysis)
	changed.Capacity.Nodes[0].P95CPUToAllocatable = boundary
	var output bytes.Buffer
	require.NoError(t, RenderMarkdown(&output, changed, policy, fit, provenance))
	require.NotContains(t, output.String(), "Inf")
	require.NotContains(t, output.String(), "NaN")

	changed.Capacity.Nodes[0].P95CPUToAllocatable = math.Nextafter(boundary, math.Inf(1))
	require.ErrorContains(t, RenderMarkdown(io.Discard, changed, policy, fit, provenance), "capacity")
}

func TestReportDoesNotMutateInputs(t *testing.T) {
	t.Parallel()
	analysis, policy, fit, provenance := reportFixture()
	analysisBefore := deepCloneAnalysisForReportTest(analysis)
	policyBefore := deepClonePolicyForReportTest(policy)
	fitBefore := deepCloneFitForReportTest(fit)
	provenanceBefore := deepCloneProvenanceForReportTest(provenance)
	require.NoError(t, RenderMarkdown(io.Discard, analysis, policy, fit, provenance))
	require.Equal(t, analysisBefore, analysis)
	require.Equal(t, policyBefore, policy)
	require.Equal(t, fitBefore, fit)
	require.Equal(t, provenanceBefore, provenance)

	sample := reportInventorySample()
	sampleBefore := deepCloneSampleForReportTest(sample)
	inventory, err := BuildInventory(sample)
	require.NoError(t, err)
	require.Equal(t, sampleBefore, sample)
	inventoryBefore := deepCloneInventoryForReportTest(inventory)
	require.NoError(t, RenderInventory(io.Discard, inventory))
	require.Equal(t, inventoryBefore, inventory)

	for controllerIndex := range inventory.Controllers {
		if inventory.Controllers[controllerIndex].Containers[0].Requests.MilliCPU != nil {
			*inventory.Controllers[controllerIndex].Containers[0].Requests.MilliCPU = 9999
			break
		}
	}
	*inventory.Nodes[0].Allocatable.MemoryBytes = 1
	inventory.OwnerWarnings[0] = "mutated"
	require.Equal(t, sampleBefore, sample, "BuildInventory output must not alias its input")
}

func TestReportEscapesUnicodeControlsInvalidUTF8AndPreservesUnicode(t *testing.T) {
	t.Parallel()
	input := "café 日本 " + string(rune(0x009b)) + "31m" + string(rune(0x0085)) + string(rune(0x202e)) + string([]byte{0xff})
	got := markdownCell(input)
	require.Contains(t, got, "café 日本")
	require.Contains(t, got, `\u009b`)
	require.Contains(t, got, `\u0085`)
	require.Contains(t, got, `\u202e`)
	require.Contains(t, got, `\xff`)
	require.NotContains(t, got, string(rune(0x009b)))
	require.NotContains(t, got, string(rune(0x0085)))
	require.NotContains(t, got, string(rune(0x202e)))
	require.True(t, utf8.ValidString(got))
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
			{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Deployment", ControllerName: "scaled-zero"}, TemplateDigest: "sha256:" + strings.Repeat("a", 64), Desired: 0, Ready: 0, Containers: []DeclaredContainer{
				{Name: "worker", Type: "regular", Requests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}, Limits: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}},
				{Name: "setup", Type: "init", Requests: Quantity{MilliCPU: reportInt64(25), MemoryBytes: reportInt64(32 << 20)}},
				{Name: "proxy", Type: "restartable_init", Requests: Quantity{MilliCPU: reportInt64(50), MemoryBytes: reportInt64(64 << 20)}},
			}},
			{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "CronJob", ControllerName: "nightly"}, TemplateDigest: "sha256:" + strings.Repeat("b", 64), Containers: []DeclaredContainer{{Name: "job", Type: "regular"}}, ShortLived: true},
			{Workload: WorkloadRef{Namespace: "prod", ControllerKind: "Job", ControllerName: "one-off"}, TemplateDigest: "sha256:" + strings.Repeat("c", 64), Containers: []DeclaredContainer{{Name: "job", Type: "regular"}}, ShortLived: true},
			{Workload: WorkloadRef{Namespace: key.Namespace, ControllerKind: key.ControllerKind, ControllerName: key.ControllerName}, TemplateDigest: "sha256:" + reportDigest, Desired: 2, Ready: 2, Containers: []DeclaredContainer{{Name: key.ContainerName, Type: key.ContainerType, Requests: Quantity{MilliCPU: &cpuRequest, MemoryBytes: &memoryRequest}, Limits: Quantity{MilliCPU: &cpuLimit, MemoryBytes: &memoryLimit}}}, PodLevelRequests: Quantity{MilliCPU: reportInt64(0), MemoryBytes: reportInt64(0)}, Overhead: Quantity{MilliCPU: reportInt64(5), MemoryBytes: reportInt64(8 << 20)}},
		},
		Warnings: []string{"owner_resolution_incomplete", "warning|hostile"},
	}
	entry := reportPolicy(key.ControllerName, key.ContainerName)
	entry.Key = key
	entry.RiskRationale = "review <script>\nline|two\x1b[31m *_ [link](bad)"
	policy := Policy{Entries: []PolicyEntry{entry}}
	for controllerIndex := range analysis.Controllers {
		controller := &analysis.Controllers[controllerIndex]
		if controller.Workload.ControllerName == key.ControllerName {
			continue
		}
		for containerIndex := range controller.Containers {
			concurrency := (*int32)(nil)
			if controller.ShortLived {
				concurrency = reportInt32(int32(containerIndex + 1))
			}
			policy.Entries = append(policy.Entries, reportPolicyEntry(controller.Workload, controller.Containers[containerIndex], controller.ShortLived, concurrency))
		}
	}
	fit := FitResult{
		Status: "blocked", BlockedReasons: []string{"insufficient capacity|core\nretry"},
		Scenarios: []FitScenario{{
			SurvivingCoreNodes: []string{"node|a", "node-b"}, RemovedCoreNodes: []string{"node-c"},
			Nodes: []FitNode{
				{Name: "node|a", Pool: "core", Allocatable: Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)}, Requested: Quantity{MilliCPU: reportInt64(150), MemoryBytes: reportInt64(192 << 20)}, Free: Quantity{MilliCPU: reportInt64(1850), MemoryBytes: reportInt64(3904 << 20)}},
				{Name: "node-b", Pool: "core", Allocatable: Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)}, Requested: Quantity{MilliCPU: reportInt64(0), MemoryBytes: reportInt64(0)}, Free: Quantity{MilliCPU: reportInt64(2000), MemoryBytes: reportInt64(4 << 30)}},
			},
			Placements:     []FitPlacement{{Workload: WorkloadRef{Namespace: key.Namespace, ControllerKind: key.ControllerKind, ControllerName: key.ControllerName}, Replica: 0, Node: "node|a", Effective: Quantity{MilliCPU: reportInt64(150), MemoryBytes: reportInt64(192 << 20)}}},
			BlockedReasons: []string{"anti-affinity <blocked>"},
		}},
	}
	provenance := Provenance{ClusterUID: "cluster-uid-safe", Interval: 5 * time.Minute, Start: start, End: start.Add(24 * time.Hour), SampleCount: 288, ExpectedSamples: 289, MinimumCPUCoverage: 0, MinimumMemoryCoverage: 0, RawEvidenceSHA256: reportDigest, PolicySHA256: strings.Repeat("f", 64)}
	return analysis, policy, fit, provenance
}

func reportPolicy(controller, container string) PolicyEntry {
	return PolicyEntry{
		Key:           PolicyKey{Namespace: "prod", ControllerKind: "Deployment", ControllerName: controller, ContainerName: container, ContainerType: "regular"},
		ResourceClass: "stateless", PlacementClass: "selective_shared", CPULimitPolicy: "bounded", MemoryLimitPolicy: "default_150",
		Risk: "medium", RiskRationale: "reviewed", OwnerKind: "source", OwnerRepository: "https://github.com/acme/repo", OwnerPath: "deploy/workload.yaml",
	}
}

func reportPolicyEntry(workload WorkloadRef, container DeclaredContainer, shortLived bool, concurrency *int32) PolicyEntry {
	entry := reportPolicy(workload.ControllerName, container.Name)
	entry.Key.Namespace = workload.Namespace
	entry.Key.ControllerKind = workload.ControllerKind
	entry.Key.ContainerType = container.Type
	entry.ShortLived = shortLived
	entry.ShortLivedFitConcurrency = concurrency
	return entry
}

func reportFixtureWithAnalyzedController() (Analysis, Policy, FitResult, Provenance) {
	analysis, policy, fit, provenance := reportFixture()
	container := analysis.Containers[0]
	analysis.Controllers = []ControllerObservation{{
		Workload:       WorkloadRef{Namespace: container.Key.Namespace, ControllerKind: container.Key.ControllerKind, ControllerName: container.Key.ControllerName},
		TemplateDigest: container.TemplateDigest,
		Desired:        container.DesiredReplicas,
		Ready:          container.DesiredReplicas,
		Containers:     []DeclaredContainer{{Name: container.Key.ContainerName, Type: container.Key.ContainerType, Requests: cloneQuantity(container.CurrentRequests), Limits: cloneQuantity(container.CurrentLimits)}},
	}}
	policy.Entries = []PolicyEntry{policy.Entries[0]}
	provenance.MinimumCPUCoverage = analysis.Containers[0].CPUValidSlots
	provenance.MinimumMemoryCoverage = analysis.Containers[0].MemoryValidSlots
	return analysis, policy, fit, provenance
}

func cloneReportAnalysis(value Analysis) Analysis {
	result := value
	result.Containers = append([]ContainerAnalysis(nil), value.Containers...)
	for index := range result.Containers {
		result.Containers[index].CurrentRequests = cloneQuantity(value.Containers[index].CurrentRequests)
		result.Containers[index].CurrentLimits = cloneQuantity(value.Containers[index].CurrentLimits)
		result.Containers[index].LastReasons = append([]string(nil), value.Containers[index].LastReasons...)
	}
	result.Controllers = cloneControllers(value.Controllers)
	result.Warnings = append([]string(nil), value.Warnings...)
	return result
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

func deepCloneQuantityForReportTest(value Quantity) Quantity {
	result := Quantity{}
	if value.MilliCPU != nil {
		result.MilliCPU = reportInt64(*value.MilliCPU)
	}
	if value.MemoryBytes != nil {
		result.MemoryBytes = reportInt64(*value.MemoryBytes)
	}
	return result
}

func deepCloneControllersForReportTest(values []ControllerObservation) []ControllerObservation {
	result := make([]ControllerObservation, len(values))
	for index := range values {
		result[index] = values[index]
		result[index].PodLevelRequests = deepCloneQuantityForReportTest(values[index].PodLevelRequests)
		result[index].Overhead = deepCloneQuantityForReportTest(values[index].Overhead)
		result[index].Containers = make([]DeclaredContainer, len(values[index].Containers))
		for containerIndex := range values[index].Containers {
			result[index].Containers[containerIndex] = values[index].Containers[containerIndex]
			result[index].Containers[containerIndex].Requests = deepCloneQuantityForReportTest(values[index].Containers[containerIndex].Requests)
			result[index].Containers[containerIndex].Limits = deepCloneQuantityForReportTest(values[index].Containers[containerIndex].Limits)
		}
		if values[index].Scheduling.RequiredNodeTerms != nil {
			result[index].Scheduling.RequiredNodeTerms = make([][]NodeRequirement, len(values[index].Scheduling.RequiredNodeTerms))
			for termIndex := range values[index].Scheduling.RequiredNodeTerms {
				result[index].Scheduling.RequiredNodeTerms[termIndex] = make([]NodeRequirement, len(values[index].Scheduling.RequiredNodeTerms[termIndex]))
				for requirementIndex := range values[index].Scheduling.RequiredNodeTerms[termIndex] {
					result[index].Scheduling.RequiredNodeTerms[termIndex][requirementIndex] = values[index].Scheduling.RequiredNodeTerms[termIndex][requirementIndex]
					result[index].Scheduling.RequiredNodeTerms[termIndex][requirementIndex].Values = append([]string(nil), values[index].Scheduling.RequiredNodeTerms[termIndex][requirementIndex].Values...)
				}
			}
		}
		result[index].Scheduling.ReferencedTopologyKeys = append([]string(nil), values[index].Scheduling.ReferencedTopologyKeys...)
		result[index].Scheduling.UnsupportedRequired = append([]string(nil), values[index].Scheduling.UnsupportedRequired...)
		result[index].Scheduling.SoftConstraintWarnings = append([]string(nil), values[index].Scheduling.SoftConstraintWarnings...)
	}
	return result
}

func deepCloneAnalysisForReportTest(value Analysis) Analysis {
	result := value
	result.Containers = make([]ContainerAnalysis, len(value.Containers))
	for index := range value.Containers {
		result.Containers[index] = value.Containers[index]
		result.Containers[index].CurrentRequests = deepCloneQuantityForReportTest(value.Containers[index].CurrentRequests)
		result.Containers[index].CurrentLimits = deepCloneQuantityForReportTest(value.Containers[index].CurrentLimits)
		result.Containers[index].LastReasons = append([]string(nil), value.Containers[index].LastReasons...)
	}
	result.Capacity.Nodes = append([]CapacitySeries(nil), value.Capacity.Nodes...)
	result.Capacity.Pools = append([]CapacitySeries(nil), value.Capacity.Pools...)
	result.Controllers = deepCloneControllersForReportTest(value.Controllers)
	result.Warnings = append([]string(nil), value.Warnings...)
	return result
}

func deepClonePolicyForReportTest(value Policy) Policy {
	result := Policy{Entries: append([]PolicyEntry(nil), value.Entries...)}
	for index := range result.Entries {
		if value.Entries[index].MemoryLimitExceptionBytes != nil {
			result.Entries[index].MemoryLimitExceptionBytes = reportInt64(*value.Entries[index].MemoryLimitExceptionBytes)
		}
		if value.Entries[index].ShortLivedFitConcurrency != nil {
			result.Entries[index].ShortLivedFitConcurrency = reportInt32(*value.Entries[index].ShortLivedFitConcurrency)
		}
	}
	return result
}

func deepCloneFitForReportTest(value FitResult) FitResult {
	result := FitResult{Status: value.Status, BlockedReasons: append([]string(nil), value.BlockedReasons...), Scenarios: make([]FitScenario, len(value.Scenarios))}
	for scenarioIndex := range value.Scenarios {
		result.Scenarios[scenarioIndex].SurvivingCoreNodes = append([]string(nil), value.Scenarios[scenarioIndex].SurvivingCoreNodes...)
		result.Scenarios[scenarioIndex].RemovedCoreNodes = append([]string(nil), value.Scenarios[scenarioIndex].RemovedCoreNodes...)
		result.Scenarios[scenarioIndex].BlockedReasons = append([]string(nil), value.Scenarios[scenarioIndex].BlockedReasons...)
		result.Scenarios[scenarioIndex].Nodes = make([]FitNode, len(value.Scenarios[scenarioIndex].Nodes))
		for nodeIndex := range value.Scenarios[scenarioIndex].Nodes {
			result.Scenarios[scenarioIndex].Nodes[nodeIndex] = value.Scenarios[scenarioIndex].Nodes[nodeIndex]
			result.Scenarios[scenarioIndex].Nodes[nodeIndex].Allocatable = deepCloneQuantityForReportTest(value.Scenarios[scenarioIndex].Nodes[nodeIndex].Allocatable)
			result.Scenarios[scenarioIndex].Nodes[nodeIndex].Requested = deepCloneQuantityForReportTest(value.Scenarios[scenarioIndex].Nodes[nodeIndex].Requested)
			result.Scenarios[scenarioIndex].Nodes[nodeIndex].Free = deepCloneQuantityForReportTest(value.Scenarios[scenarioIndex].Nodes[nodeIndex].Free)
		}
		result.Scenarios[scenarioIndex].Placements = make([]FitPlacement, len(value.Scenarios[scenarioIndex].Placements))
		for placementIndex := range value.Scenarios[scenarioIndex].Placements {
			result.Scenarios[scenarioIndex].Placements[placementIndex] = value.Scenarios[scenarioIndex].Placements[placementIndex]
			result.Scenarios[scenarioIndex].Placements[placementIndex].Effective = deepCloneQuantityForReportTest(value.Scenarios[scenarioIndex].Placements[placementIndex].Effective)
		}
	}
	return result
}

func deepCloneInventoryForReportTest(value Inventory) Inventory {
	result := Inventory{OwnerWarnings: append([]string(nil), value.OwnerWarnings...), Controllers: make([]InventoryController, len(value.Controllers))}
	for index := range value.Controllers {
		result.Controllers[index] = value.Controllers[index]
		cloned := deepCloneControllersForReportTest([]ControllerObservation{{
			Workload: value.Controllers[index].Workload, TemplateDigest: value.Controllers[index].TemplateDigest,
			Desired: value.Controllers[index].Desired, Ready: value.Controllers[index].Ready, Containers: value.Controllers[index].Containers,
			PodLevelRequests: value.Controllers[index].PodLevelRequests, Overhead: value.Controllers[index].Overhead,
			Scheduling: value.Controllers[index].Scheduling, ShortLived: value.Controllers[index].ShortLived,
		}})[0]
		result.Controllers[index].Containers = cloned.Containers
		result.Controllers[index].PodLevelRequests = cloned.PodLevelRequests
		result.Controllers[index].Overhead = cloned.Overhead
		result.Controllers[index].Scheduling = cloned.Scheduling
		result.Controllers[index].OwnerWarnings = append([]string(nil), value.Controllers[index].OwnerWarnings...)
	}
	result.PodSchedulerRequests = make([]PodSchedulerRequest, len(value.PodSchedulerRequests))
	for index := range value.PodSchedulerRequests {
		result.PodSchedulerRequests[index] = value.PodSchedulerRequests[index]
		result.PodSchedulerRequests[index].Effective = deepCloneQuantityForReportTest(value.PodSchedulerRequests[index].Effective)
	}
	result.Nodes = make([]NodeObservation, len(value.Nodes))
	for index := range value.Nodes {
		result.Nodes[index] = value.Nodes[index]
		result.Nodes[index].Allocatable = deepCloneQuantityForReportTest(value.Nodes[index].Allocatable)
		if value.Nodes[index].Topology != nil {
			result.Nodes[index].Topology = make(map[string]string, len(value.Nodes[index].Topology))
			for key, item := range value.Nodes[index].Topology {
				result.Nodes[index].Topology[key] = item
			}
		}
	}
	return result
}

func deepCloneProvenanceForReportTest(value Provenance) Provenance { return value }

func deepCloneSampleForReportTest(value Sample) Sample {
	result := value
	result.Header.NamespaceScope = append([]string(nil), value.Header.NamespaceScope...)
	result.Controllers = deepCloneControllersForReportTest(value.Controllers)
	result.Containers = make([]ContainerObservation, len(value.Containers))
	for index := range value.Containers {
		result.Containers[index] = value.Containers[index]
		result.Containers[index].Usage = deepCloneQuantityForReportTest(value.Containers[index].Usage)
		result.Containers[index].Requests = deepCloneQuantityForReportTest(value.Containers[index].Requests)
		result.Containers[index].Limits = deepCloneQuantityForReportTest(value.Containers[index].Limits)
	}
	result.PodSchedulerRequests = make([]PodSchedulerRequest, len(value.PodSchedulerRequests))
	for index := range value.PodSchedulerRequests {
		result.PodSchedulerRequests[index] = value.PodSchedulerRequests[index]
		result.PodSchedulerRequests[index].Effective = deepCloneQuantityForReportTest(value.PodSchedulerRequests[index].Effective)
	}
	result.Nodes = make([]NodeObservation, len(value.Nodes))
	for index := range value.Nodes {
		result.Nodes[index] = value.Nodes[index]
		result.Nodes[index].Allocatable = deepCloneQuantityForReportTest(value.Nodes[index].Allocatable)
		if value.Nodes[index].Topology != nil {
			result.Nodes[index].Topology = make(map[string]string, len(value.Nodes[index].Topology))
			for key, item := range value.Nodes[index].Topology {
				result.Nodes[index].Topology[key] = item
			}
		}
	}
	result.WarningCodes = append([]string(nil), value.WarningCodes...)
	return result
}
