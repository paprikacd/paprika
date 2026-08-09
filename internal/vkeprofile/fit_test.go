package vkeprofile

import (
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFitEnumeratesSurvivorsReservesDaemonSetsAndHonorsPlacementClasses(t *testing.T) {
	t.Parallel()
	inventory := fitInventory(
		fitController("DaemonSet", "core-agent", 7, "core_only", false, fitContainer("agent", "regular", 100, 100)),
		fitController("DaemonSet", "shared-agent", 7, "selective_shared", true, fitContainer("agent", "regular", 50, 50)),
		fitController("Deployment", "search", 1, "search_pinned", true, fitContainer("app", "regular", 250, 250)),
		fitController("Deployment", "shared", 2, "selective_shared", true, fitContainer("app", "regular", 200, 200)),
		fitController("Deployment", "core", 1, "core_only", false, fitContainer("app", "regular", 100, 100)),
	)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "pass", got.Status)
	validated := cloneFitResult(got)
	require.NoError(t, validateAndSortFit(&validated), "passing fit output must satisfy the strict report seam")
	require.Empty(t, got.BlockedReasons)
	require.Len(t, got.Scenarios, 3)
	require.Equal(t, [][]string{{"core-a", "core-b"}, {"core-a", "core-c"}, {"core-b", "core-c"}}, fitSurvivors(got))
	observedAllocatable := map[string]Quantity{}
	for _, node := range inventory.Nodes {
		observedAllocatable[node.Name] = node.Allocatable
	}
	for _, scenario := range got.Scenarios {
		require.Empty(t, scenario.BlockedReasons)
		require.Len(t, scenario.Nodes, 3, "two surviving core nodes plus search")
		require.NotContains(t, fitNodeNames(scenario), scenario.RemovedCoreNodes[0])

		coreAgent := fitPlacementsFor(scenario, "core-agent")
		require.Len(t, coreAgent, 2)
		require.ElementsMatch(t, scenario.SurvivingCoreNodes, fitPlacementNodes(coreAgent))
		sharedAgent := fitPlacementsFor(scenario, "shared-agent")
		require.Len(t, sharedAgent, 3)
		require.ElementsMatch(t, append(slices.Clone(scenario.SurvivingCoreNodes), "search-a"), fitPlacementNodes(sharedAgent))

		search := fitPlacementsFor(scenario, "search")
		require.Equal(t, []string{"search-a"}, fitPlacementNodes(search), "search-pinned must not spill to core")
		core := fitPlacementsFor(scenario, "core")
		require.NotContains(t, fitPlacementNodes(core), "search-a", "core-only must not use search")
		shared := fitPlacementsFor(scenario, "shared")
		require.Equal(t, "search-a", shared[0].Node, "selective-shared prefers search")
		require.NotEqual(t, "search-a", shared[1].Node, "selective-shared can spill to core")

		for _, node := range scenario.Nodes {
			require.Equal(t, observedAllocatable[node.Name], node.Allocatable, "fit must retain each node's sampled allocatable capacity")
			require.NotNil(t, node.Requested.MilliCPU)
			require.NotNil(t, node.Requested.MemoryBytes)
			require.Equal(t, *node.Allocatable.MilliCPU-*node.Requested.MilliCPU, *node.Free.MilliCPU)
			require.Equal(t, *node.Allocatable.MemoryBytes-*node.Requested.MemoryBytes, *node.Free.MemoryBytes)
		}
	}
}

func TestFitReprojectsProposedContainerRequestsThroughPodSemantics(t *testing.T) {
	t.Parallel()
	controller := fitController("Deployment", "effective-init", 1, "core_only", false,
		fitContainer("app", "regular", 10, 10),
		fitContainer("a-sidecar", "restartable_init", 20, 200),
		fitContainer("z-migrate", "init", 400, 20),
	)
	controller.Overhead = fitQ(25, 25)
	podLevel := fitController("Deployment", "effective-pod-level", 1, "core_only", false, fitContainer("app", "regular", 10, 10))
	podLevel.PodLevelRequests = fitQ(500, 250)
	podLevel.Overhead = fitQ(25, 25)
	inventory := fitInventory(controller, podLevel)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	fitSetDecision(decisions, controller.Workload, "app", "regular", 100, 100)
	fitSetDecision(decisions, controller.Workload, "a-sidecar", "restartable_init", 50, 300)
	fitSetDecision(decisions, controller.Workload, "z-migrate", "init", 600, 50)
	fitSetDecision(decisions, podLevel.Workload, "app", "regular", 100, 100)

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "pass", got.Status)
	for _, scenario := range got.Scenarios {
		placements := fitPlacementsFor(scenario, "effective-init")
		require.Len(t, placements, 1)
		require.Equal(t, fitQ(675, 425), placements[0].Effective,
			"regular + restartable init, classic init maximum, and overhead must be recomputed")
		podLevelPlacements := fitPlacementsFor(scenario, "effective-pod-level")
		require.Len(t, podLevelPlacements, 1)
		require.Equal(t, fitQ(525, 275), podLevelPlacements[0].Effective,
			"pod-level resources and overhead must be recomputed by ProjectPodResources")
	}
}

func TestFitRequiredHostnameAntiAffinityUsesDistinctNodes(t *testing.T) {
	t.Parallel()
	controller := fitController("Deployment", "spread", 2, "core_only", false, fitContainer("app", "regular", 100, 100))
	controller.Scheduling.RequiresDistinctHost = true
	inventory := fitInventory(controller)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "pass", got.Status)
	for _, scenario := range got.Scenarios {
		placements := fitPlacementsFor(scenario, "spread")
		require.Len(t, placements, 2)
		require.NotEqual(t, placements[0].Node, placements[1].Node)
	}
}

func TestFitPinnedCoreHostnameBlocksWhenAnySurvivorSetExcludesIt(t *testing.T) {
	t.Parallel()
	controller := fitController("Deployment", "pinned", 1, "core_only", false, fitContainer("app", "regular", 100, 100))
	controller.Scheduling.RequiredNodeTerms = [][]NodeRequirement{{{Key: "kubernetes.io/hostname", Operator: "In", Values: []string{"core-a"}}}}
	inventory := fitInventory(controller)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "blocked", got.Status)
	require.Contains(t, got.BlockedReasons, "unmatched_node_selector:apps/Deployment/pinned")
	blocked := 0
	for _, scenario := range got.Scenarios {
		if slices.Contains(scenario.RemovedCoreNodes, "core-a") {
			blocked++
			require.Contains(t, scenario.BlockedReasons, "unmatched_node_selector:apps/Deployment/pinned")
		} else {
			require.Empty(t, scenario.BlockedReasons)
		}
	}
	require.Equal(t, 1, blocked)
}

func TestFitFirstFitDecreasingIsMemoryThenCPUAndDeterministic(t *testing.T) {
	t.Parallel()
	largeMemory := fitController("Deployment", "large-memory", 1, "core_only", false, fitContainer("app", "regular", 100, 500))
	highCPU := fitController("Deployment", "high-cpu", 1, "core_only", false, fitContainer("app", "regular", 800, 400))
	lowCPU := fitController("Deployment", "low-cpu", 1, "core_only", false, fitContainer("app", "regular", 700, 400))
	inventory := fitInventory(largeMemory, highCPU, lowCPU)
	inventory.Nodes = []NodeObservation{
		fitNode("core-b", "core", 1000, 1000), fitNode("core-a", "core", 1000, 1000), fitNode("search-a", "search", 1000, 1000),
	}
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	opts := FitOptions{CandidateCoreNodes: []string{"core-b", "core-a"}, SurvivingCoreNodes: 2, CorePool: "core", SearchPool: "search"}

	first := ProjectFit(inventory, decisions, policy, opts)
	slices.Reverse(inventory.Controllers)
	slices.Reverse(inventory.Nodes)
	slices.Reverse(policy.Entries)
	slices.Reverse(decisions)
	second := ProjectFit(inventory, decisions, policy, opts)

	require.Equal(t, first, second)
	require.Equal(t, "pass", first.Status)
	scenario := first.Scenarios[0]
	require.Equal(t, "core-a", fitPlacementsFor(scenario, "large-memory")[0].Node)
	require.Equal(t, "core-a", fitPlacementsFor(scenario, "high-cpu")[0].Node)
	require.Equal(t, "core-b", fitPlacementsFor(scenario, "low-cpu")[0].Node)
}

func TestFitPlacementBoundariesDoNotManufactureCapacity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		placement string
		search    bool
		mutate    func(*Inventory)
	}{
		{name: "search pinned cannot spill to core", placement: "search_pinned", search: true, mutate: func(inventory *Inventory) {
			inventory.Nodes[3] = fitNode("search-a", "search", 50, 50)
		}},
		{name: "core only cannot use search", placement: "core_only", mutate: func(inventory *Inventory) {
			for index := 0; index < 3; index++ {
				inventory.Nodes[index] = fitNode(inventory.Nodes[index].Name, "core", 50, 50)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			controller := fitController("Deployment", "bounded", 1, tt.placement, tt.search, fitContainer("app", "regular", 100, 100))
			inventory := fitInventory(controller)
			tt.mutate(&inventory)
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			policy.Entries[0].PlacementClass = tt.placement

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, "insufficient_capacity:apps/Deployment/bounded")
		})
	}
}

func TestFitBlocksUnsupportedOrUnsafeInputs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*Inventory, *[]Decision, *Policy, *FitOptions)
		want   string
	}{
		{name: "insufficient CPU", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			for index := range inventory.Nodes {
				*inventory.Nodes[index].Allocatable.MilliCPU = 50
			}
		}, want: "insufficient_capacity:apps/Deployment/app"},
		{name: "insufficient memory", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			for index := range inventory.Nodes {
				*inventory.Nodes[index].Allocatable.MemoryBytes = 50
			}
		}, want: "insufficient_capacity:apps/Deployment/app"},
		{name: "missing proposed CPU", mutate: func(_ *Inventory, decisions *[]Decision, _ *Policy, _ *FitOptions) {
			(*decisions)[0].CPU.ProposedRequestMilliCPU = nil
		}, want: "missing_proposed_request:apps/Deployment/app/app/regular"},
		{name: "unknown pool", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			inventory.Nodes = append(inventory.Nodes, fitNode("other-a", "gpu", 1000, 1000))
		}, want: "unknown_node_pool:gpu"},
		{name: "PVC topology", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			inventory.Controllers[0].Scheduling.HasPersistentVolume = true
		}, want: "persistent_volume_topology:apps/Deployment/app"},
		{name: "unsupported required node affinity", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			inventory.Controllers[0].Scheduling.UnsupportedRequired = []string{"invalid_node_selector_operator"}
		}, want: "unsupported_required:apps/Deployment/app:invalid_node_selector_operator"},
		{name: "unsupported required pod affinity", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			inventory.Controllers[0].Scheduling.UnsupportedRequired = []string{"required_pod_affinity"}
		}, want: "unsupported_required:apps/Deployment/app:required_pod_affinity"},
		{name: "unsupported topology spread", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			inventory.Controllers[0].Scheduling.UnsupportedRequired = []string{"topology_spread_do_not_schedule"}
		}, want: "unsupported_required:apps/Deployment/app:topology_spread_do_not_schedule"},
		{name: "unmatched selector", mutate: func(inventory *Inventory, _ *[]Decision, _ *Policy, _ *FitOptions) {
			inventory.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{{{Key: "topology.kubernetes.io/zone", Operator: "In", Values: []string{"moon-1"}}}}
		}, want: "unmatched_node_selector:apps/Deployment/app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := fitInventory(fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100)))
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			opts := fitOptions()
			tt.mutate(&inventory, &decisions, &policy, &opts)

			got := ProjectFit(inventory, decisions, policy, opts)

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitShortLivedUsesCurrentDemandAndReviewedConcurrency(t *testing.T) {
	t.Parallel()
	job := fitController("Job", "worker", 0, "core_only", false, fitContainer("job", "regular", 100, 200))
	job.ShortLived = true
	inventory := fitInventory(job)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	concurrency := int32(3)
	policy.Entries[0].ShortLived = true
	policy.Entries[0].ShortLivedFitConcurrency = &concurrency
	decisions[0].CPU.ProposedRequestMilliCPU = nil
	decisions[0].Memory.ProposedRequestBytes = nil

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "pass", got.Status)
	for _, scenario := range got.Scenarios {
		placements := fitPlacementsFor(scenario, "worker")
		require.Len(t, placements, 3, "desired zero must not erase reviewed fit concurrency")
		for _, placement := range placements {
			require.Equal(t, fitQ(100, 200), placement.Effective)
		}
	}
}

func TestFitShortLivedMissingCurrentRequestsOrConcurrencyBlocks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*Inventory, *Policy)
		want   string
	}{
		{name: "missing current request", mutate: func(inventory *Inventory, _ *Policy) {
			inventory.Controllers[0].Containers[0].Requests.MilliCPU = nil
		}, want: "missing_current_request:apps/Job/worker/job/regular"},
		{name: "missing concurrency", mutate: func(_ *Inventory, policy *Policy) {
			policy.Entries[0].ShortLivedFitConcurrency = nil
		}, want: "missing_short_lived_fit_concurrency:apps/Job/worker"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			job := fitController("Job", "worker", 0, "core_only", false, fitContainer("job", "regular", 100, 200))
			job.ShortLived = true
			inventory := fitInventory(job)
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			concurrency := int32(2)
			policy.Entries[0].ShortLived = true
			policy.Entries[0].ShortLivedFitConcurrency = &concurrency
			tt.mutate(&inventory, &policy)

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitDecisionKeysJoinExactlyToDeclarations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*[]Decision)
		want   string
	}{
		{name: "missing", mutate: func(decisions *[]Decision) { *decisions = nil }, want: "missing_decision_key:apps/Deployment/app/app/regular"},
		{name: "duplicate", mutate: func(decisions *[]Decision) { *decisions = append(*decisions, (*decisions)[0]) }, want: "duplicate_decision_key:apps/Deployment/app/app/regular"},
		{name: "unknown", mutate: func(decisions *[]Decision) {
			unknown := (*decisions)[0]
			unknown.Key.ContainerName = "ghost"
			*decisions = append(*decisions, unknown)
		}, want: "unknown_decision_key:apps/Deployment/app/ghost/regular"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := fitInventory(fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100)))
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			tt.mutate(&decisions)

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitRejectsDuplicateDeclaredContainerKeyBeforeDecisionJoin(t *testing.T) {
	t.Parallel()
	controller := fitController("Deployment", "app", 1, "core_only", false,
		fitContainer("app", "regular", 100, 100),
		fitContainer("app", "regular", 200, 200),
	)
	inventory := fitInventory(controller)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	policy.Entries = policy.Entries[:1]
	decisions = decisions[:1]

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "blocked", got.Status)
	require.Contains(t, got.BlockedReasons, "duplicate_declared_key:apps/Deployment/app/app/regular")
}

func TestFitRequiresMatchingShortLivedConcurrencyOnEveryContainer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		kind   string
		mutate func([]PolicyEntry)
		want   string
	}{
		{
			name: "Job sibling omits concurrency", kind: "Job",
			mutate: func(entries []PolicyEntry) {
				concurrency := int32(2)
				entries[0].ShortLivedFitConcurrency = &concurrency
				entries[1].ShortLivedFitConcurrency = nil
			},
			want: "missing_short_lived_fit_concurrency:apps/Job/worker",
		},
		{
			name: "CronJob siblings disagree", kind: "CronJob",
			mutate: func(entries []PolicyEntry) {
				left, right := int32(2), int32(3)
				entries[0].ShortLivedFitConcurrency = &left
				entries[1].ShortLivedFitConcurrency = &right
			},
			want: "inconsistent_short_lived_fit_concurrency:apps/CronJob/worker",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			controller := fitController(tt.kind, "worker", 0, "core_only", false,
				fitContainer("main", "regular", 100, 200),
				fitContainer("sidecar", "regular", 50, 50),
			)
			controller.ShortLived = true
			inventory := fitInventory(controller)
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			for index := range policy.Entries {
				policy.Entries[index].ShortLived = true
			}
			tt.mutate(policy.Entries)

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitRejectsDuplicateControllerWorkloadIdentity(t *testing.T) {
	t.Parallel()
	left := fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100))
	right := fitController("Deployment", "app", 1, "core_only", false, fitContainer("sidecar", "regular", 50, 50))
	inventory := fitInventory(left, right)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "blocked", got.Status)
	require.Contains(t, got.BlockedReasons, "duplicate_controller_workload:apps/Deployment/app")
	validated := cloneFitResult(got)
	require.NoError(t, validateAndSortFit(&validated), "structural rejection must not emit duplicate placements")
}

func TestFitRequiresExactlyOneObservedSearchNode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*Inventory)
		want   string
	}{
		{
			name: "zero search nodes",
			mutate: func(inventory *Inventory) {
				inventory.Nodes = inventory.Nodes[:3]
			},
			want: "invalid_search_node_count:0",
		},
		{
			name: "multiple search nodes",
			mutate: func(inventory *Inventory) {
				inventory.Nodes = append(inventory.Nodes, fitNode("search-b", "search", 500, 500))
			},
			want: "invalid_search_node_count:2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := fitInventory(fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100)))
			tt.mutate(&inventory)
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitRejectsInvalidOrOverflowingEffectiveDemand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		controller func() InventoryController
		mutate     func(*Inventory, []Decision)
		want       string
	}{
		{
			name: "negative pod-level request cannot be offset by overhead",
			controller: func() InventoryController {
				controller := fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100))
				controller.PodLevelRequests = fitQ(-100, 100)
				controller.Overhead = fitQ(200, 0)
				return controller
			},
			want: "invalid_effective_demand:apps/Deployment/app",
		},
		{
			name: "negative overhead cannot offset positive requests",
			controller: func() InventoryController {
				controller := fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 200, 100))
				controller.Overhead = fitQ(-100, 0)
				return controller
			},
			want: "invalid_effective_demand:apps/Deployment/app",
		},
		{
			name: "unknown container type is not omitted",
			controller: func() InventoryController {
				return fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "mystery", 100, 100))
			},
			want: "invalid_declared_container:apps/Deployment/app/app/mystery",
		},
		{
			name: "CPU aggregation overflow",
			controller: func() InventoryController {
				return fitController("Deployment", "app", 1, "core_only", false,
					fitContainer("a", "regular", 1, 1), fitContainer("b", "regular", 1, 1))
			},
			mutate: func(_ *Inventory, decisions []Decision) {
				*decisions[0].CPU.ProposedRequestMilliCPU = math.MaxInt64
				*decisions[1].CPU.ProposedRequestMilliCPU = math.MaxInt64
			},
			want: "invalid_effective_demand:apps/Deployment/app",
		},
		{
			name: "memory aggregation overflow",
			controller: func() InventoryController {
				return fitController("Deployment", "app", 1, "core_only", false,
					fitContainer("a", "regular", 1, 1), fitContainer("b", "regular", 1, 1))
			},
			mutate: func(_ *Inventory, decisions []Decision) {
				*decisions[0].Memory.ProposedRequestBytes = math.MaxInt64
				*decisions[1].Memory.ProposedRequestBytes = math.MaxInt64
			},
			want: "invalid_effective_demand:apps/Deployment/app",
		},
		{
			name: "pod-level plus overhead conversion overflow",
			controller: func() InventoryController {
				controller := fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 1, 1))
				controller.PodLevelRequests = fitQ(math.MaxInt64, math.MaxInt64)
				controller.Overhead = fitQ(1, 1)
				return controller
			},
			want: "invalid_effective_demand:apps/Deployment/app",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := fitInventory(tt.controller())
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			if tt.mutate != nil {
				tt.mutate(&inventory, decisions)
			}

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitCandidateAndScenarioBounds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		candidates int
		survivors  int
		wantStatus string
		wantReason string
		wantCount  int
	}{
		{name: "candidate exact bound", candidates: 12, survivors: 1, wantStatus: "pass", wantCount: 12},
		{name: "candidate one over", candidates: 13, survivors: 1, wantStatus: "blocked", wantReason: "candidate_node_limit:13"},
		{name: "scenario exact bound", candidates: 10, survivors: 5, wantStatus: "pass", wantCount: 252},
		{name: "scenario one over", candidates: 11, survivors: 5, wantStatus: "blocked", wantReason: "scenario_limit:462"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			controller := fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 1, 1))
			inventory, opts := fitBoundInventory(tt.candidates, tt.survivors, controller)
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

			got := ProjectFit(inventory, decisions, policy, opts)

			require.Equal(t, tt.wantStatus, got.Status)
			if tt.wantReason != "" {
				require.Contains(t, got.BlockedReasons, tt.wantReason)
				require.Empty(t, got.Scenarios, "bounds must block before survivor allocation")
			} else {
				require.Len(t, got.Scenarios, tt.wantCount)
				validated := cloneFitResult(got)
				require.NoError(t, validateAndSortFit(&validated))
			}
		})
	}
}

func TestFitObservedNodeBound(t *testing.T) {
	t.Parallel()
	controller := fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 1, 1))
	inventory, opts := fitBoundInventory(12, 1, controller)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	exact := ProjectFit(inventory, decisions, policy, opts)
	require.Equal(t, "pass", exact.Status)

	inventory.Nodes = append(inventory.Nodes, fitNode("rogue-a", "gpu", 1000, 1000))
	oneOver := ProjectFit(inventory, decisions, policy, opts)
	require.Equal(t, "blocked", oneOver.Status)
	require.Contains(t, oneOver.BlockedReasons, "observed_node_limit:14")
	require.Empty(t, oneOver.Scenarios, "node bounds must block before node indexing")
}

func TestFitInputCardinalityBoundsWithZeroReplicas(t *testing.T) {
	t.Parallel()
	t.Run("controller exact bound", func(t *testing.T) {
		t.Parallel()
		fitAssertCardinalityPass(t, fitZeroReplicaControllers(64))
	})
	t.Run("controller one over", func(t *testing.T) {
		t.Parallel()
		inventory, opts := fitBoundInventory(1, 1, fitZeroReplicaControllers(65)...)
		policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
		got := ProjectFit(inventory, decisions, policy, opts)
		require.Equal(t, "blocked", got.Status)
		require.Equal(t, []string{"controller_limit:65"}, got.BlockedReasons)
		require.Empty(t, got.Scenarios)
	})
	t.Run("declared containers and joins exact bound", func(t *testing.T) {
		t.Parallel()
		fitAssertCardinalityPass(t, []InventoryController{fitZeroReplicaControllerWithContainers(128)})
	})
	t.Run("declared containers one over", func(t *testing.T) {
		t.Parallel()
		inventory, opts := fitBoundInventory(1, 1, fitZeroReplicaControllerWithContainers(129))
		policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
		got := ProjectFit(inventory, decisions, policy, opts)
		require.Equal(t, "blocked", got.Status)
		require.Equal(t, []string{"declared_container_limit:129"}, got.BlockedReasons)
		require.Empty(t, got.Scenarios)
	})
	t.Run("decisions one over", func(t *testing.T) {
		t.Parallel()
		inventory, opts := fitBoundInventory(1, 1, fitZeroReplicaControllerWithContainers(128))
		policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
		stale := decisions[0]
		stale.Key.ContainerName = "stale"
		decisions = append(decisions, stale)
		got := ProjectFit(inventory, decisions, policy, opts)
		require.Equal(t, "blocked", got.Status)
		require.Equal(t, []string{"decision_limit:129"}, got.BlockedReasons)
		require.Empty(t, got.Scenarios)
	})
	t.Run("policy entries one over", func(t *testing.T) {
		t.Parallel()
		inventory, opts := fitBoundInventory(1, 1, fitZeroReplicaControllerWithContainers(128))
		policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
		stale := policy.Entries[0]
		stale.Key.ContainerName = "stale"
		policy.Entries = append(policy.Entries, stale)
		got := ProjectFit(inventory, decisions, policy, opts)
		require.Equal(t, "blocked", got.Status)
		require.Equal(t, []string{"policy_entry_limit:129"}, got.BlockedReasons)
		require.Empty(t, got.Scenarios)
	})
}

func TestFitRejectsStrayShortLivedConcurrencyOnLongRunningPolicy(t *testing.T) {
	t.Parallel()
	inventory := fitInventory(fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100)))
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	concurrency := int32(1)
	policy.Entries[0].ShortLivedFitConcurrency = &concurrency

	got := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, "blocked", got.Status)
	require.Contains(t, got.BlockedReasons, "unexpected_short_lived_fit_concurrency:apps/Deployment/app/app/regular")
}

func TestFitReplicaConcurrencyAndTotalPlacementBounds(t *testing.T) {
	t.Parallel()
	t.Run("replica exact bound", func(t *testing.T) {
		t.Parallel()
		fitAssertBoundedReplicas(t, "Deployment", 256, "pass", "")
	})
	t.Run("replica one over", func(t *testing.T) {
		t.Parallel()
		fitAssertBoundedReplicas(t, "Deployment", 257, "blocked", "workload_replica_limit:apps/Deployment/worker:257")
	})
	t.Run("concurrency exact bound", func(t *testing.T) {
		t.Parallel()
		fitAssertBoundedReplicas(t, "Job", 256, "pass", "")
	})
	t.Run("concurrency one over", func(t *testing.T) {
		t.Parallel()
		fitAssertBoundedReplicas(t, "CronJob", 257, "blocked", "workload_replica_limit:apps/CronJob/worker:257")
	})
	t.Run("total placements exact bound", func(t *testing.T) {
		t.Parallel()
		controllers := fitBoundControllers(4, 256)
		inventory, opts := fitBoundInventory(1, 1, controllers...)
		policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
		got := ProjectFit(inventory, decisions, policy, opts)
		require.Equal(t, "pass", got.Status)
		require.Len(t, got.Scenarios[0].Placements, 1024)
	})
	t.Run("total placements one over", func(t *testing.T) {
		t.Parallel()
		controllers := append(fitBoundControllers(4, 256), fitController("Deployment", "extra", 1, "core_only", false, fitContainer("app", "regular", 1, 1)))
		inventory, opts := fitBoundInventory(1, 1, controllers...)
		policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
		got := ProjectFit(inventory, decisions, policy, opts)
		require.Equal(t, "blocked", got.Status)
		require.Contains(t, got.BlockedReasons, "total_placement_limit:1025")
		require.Empty(t, got.Scenarios)
	})
}

func TestFitRejectsStaleAmbiguousOrMismatchedPolicyJoin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*Inventory, *[]Decision, *Policy)
		want   string
	}{
		{
			name: "unknown stale policy", mutate: func(_ *Inventory, _ *[]Decision, policy *Policy) {
				stale := policy.Entries[0]
				stale.Key.ContainerName = "stale"
				policy.Entries = append(policy.Entries, stale)
			}, want: "unknown_policy_key:apps/Deployment/app/stale/regular",
		},
		{
			name: "duplicate policy", mutate: func(_ *Inventory, _ *[]Decision, policy *Policy) {
				policy.Entries = append(policy.Entries, policy.Entries[0])
			}, want: "duplicate_policy_key:apps/Deployment/app/app/regular",
		},
		{
			name: "duplicate decision", mutate: func(_ *Inventory, decisions *[]Decision, _ *Policy) {
				*decisions = append(*decisions, (*decisions)[0])
			}, want: "duplicate_decision_key:apps/Deployment/app/app/regular",
		},
		{
			name: "policy short-lived mismatch", mutate: func(_ *Inventory, _ *[]Decision, policy *Policy) {
				policy.Entries[0].ShortLived = true
				concurrency := int32(1)
				policy.Entries[0].ShortLivedFitConcurrency = &concurrency
			}, want: "short_lived_mismatch:apps/Deployment/app/app/regular",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := fitInventory(fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100)))
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
			tt.mutate(&inventory, &decisions, &policy)

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
			for _, scenario := range got.Scenarios {
				require.Empty(t, scenario.Placements, "ambiguous joins must stop before projection")
			}
		})
	}
}

func TestFitAmbiguousJoinIsInputOrderInvariant(t *testing.T) {
	t.Parallel()
	inventory := fitInventory(fitController("Deployment", "app", 1, "selective_shared", true, fitContainer("app", "regular", 100, 100)))
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	duplicate := policy.Entries[0]
	duplicate.PlacementClass = "core_only"
	policy.Entries = append(policy.Entries, duplicate)

	first := ProjectFit(inventory, decisions, policy, fitOptions())
	slices.Reverse(policy.Entries)
	slices.Reverse(decisions)
	slices.Reverse(inventory.Nodes)
	second := ProjectFit(inventory, decisions, policy, fitOptions())

	require.Equal(t, first, second)
}

func TestFitValidatesControllerAndSelectorTrustBoundary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*Inventory)
		want   string
	}{
		{name: "invalid workload identity", mutate: func(inventory *Inventory) { inventory.Controllers[0].Workload.Namespace = "" }, want: "invalid_workload_identity"},
		{name: "empty declaration name", mutate: func(inventory *Inventory) { inventory.Controllers[0].Containers[0].Name = "" }, want: "invalid_declared_container:apps/Deployment/app//regular"},
		{name: "negative desired", mutate: func(inventory *Inventory) { inventory.Controllers[0].Desired = -1 }, want: "invalid_controller_counts:apps/Deployment/app"},
		{name: "negative ready", mutate: func(inventory *Inventory) { inventory.Controllers[0].Ready = -1 }, want: "invalid_controller_counts:apps/Deployment/app"},
		{name: "ready exceeds desired", mutate: func(inventory *Inventory) { inventory.Controllers[0].Ready = 2 }, want: "invalid_controller_counts:apps/Deployment/app"},
		{name: "empty selector term", mutate: func(inventory *Inventory) {
			inventory.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{{}}
		}, want: "invalid_scheduling_projection:apps/Deployment/app"},
		{name: "unsupported selector operator", mutate: func(inventory *Inventory) {
			inventory.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{{{Key: "disk", Operator: "Gt", Values: []string{"1"}}}}
		}, want: "invalid_scheduling_projection:apps/Deployment/app"},
		{name: "selector missing values", mutate: func(inventory *Inventory) {
			inventory.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{{{Key: "disk", Operator: "In"}}}
		}, want: "invalid_scheduling_projection:apps/Deployment/app"},
		{name: "selector invalid value", mutate: func(inventory *Inventory) {
			inventory.Controllers[0].Scheduling.RequiredNodeTerms = [][]NodeRequirement{{{Key: "disk", Operator: "In", Values: []string{"bad/value"}}}}
		}, want: "invalid_scheduling_projection:apps/Deployment/app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inventory := fitInventory(fitController("Deployment", "app", 1, "core_only", false, fitContainer("app", "regular", 100, 100)))
			tt.mutate(&inventory)
			policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

			got := ProjectFit(inventory, decisions, policy, fitOptions())

			require.Equal(t, "blocked", got.Status)
			require.Contains(t, got.BlockedReasons, tt.want)
		})
	}
}

func TestFitRejectsEmptyControllerInventory(t *testing.T) {
	t.Parallel()
	got := ProjectFit(fitInventory(), nil, Policy{}, fitOptions())
	require.Equal(t, "blocked", got.Status)
	require.Contains(t, got.BlockedReasons, "empty_controller_inventory")
}

func TestFitRequiredHostnameAntiAffinityConservativelySeparatesOtherWorkloads(t *testing.T) {
	t.Parallel()
	distinct := fitController("Deployment", "distinct", 1, "core_only", false, fitContainer("app", "regular", 200, 200))
	distinct.Scheduling.RequiresDistinctHost = true
	ordinary := fitController("Deployment", "ordinary", 1, "core_only", false, fitContainer("app", "regular", 100, 100))
	inventory, opts := fitBoundInventory(1, 1, distinct, ordinary)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

	got := ProjectFit(inventory, decisions, policy, opts)

	require.Equal(t, "blocked", got.Status)
	require.Len(t, got.Scenarios, 1)
	require.Len(t, got.Scenarios[0].Placements, 1, "ambiguous anti-affinity must never manufacture ordinary-pod colocation")
}

func TestFitRequiredHostnameAntiAffinityAllowsDaemonSetInfrastructureReservation(t *testing.T) {
	t.Parallel()
	daemon := fitController("DaemonSet", "agent", 1, "core_only", false, fitContainer("agent", "regular", 100, 100))
	distinct := fitController("Deployment", "distinct", 1, "core_only", false, fitContainer("app", "regular", 200, 200))
	distinct.Scheduling.RequiresDistinctHost = true
	inventory, opts := fitBoundInventory(1, 1, daemon, distinct)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)

	got := ProjectFit(inventory, decisions, policy, opts)

	require.Equal(t, "pass", got.Status)
	require.Len(t, got.Scenarios[0].Placements, 2, "DaemonSet reservation is infrastructure, not an ordinary anti-affinity match")
	validated := cloneFitResult(got)
	require.NoError(t, validateAndSortFit(&validated))
}

func TestFitDoesNotMutateInputs(t *testing.T) {
	t.Parallel()
	inventory := fitInventory(fitController("Deployment", "app", 2, "selective_shared", true, fitContainer("app", "regular", 100, 100)))
	inventory.PodSchedulerRequests = []PodSchedulerRequest{}
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	opts := fitOptions()
	wantInventory := deepCloneInventoryForReportTest(inventory)
	wantPolicy := deepClonePolicyForReportTest(policy)
	wantDecisions := fitCloneDecisions(decisions)
	wantOpts := FitOptions{CandidateCoreNodes: slices.Clone(opts.CandidateCoreNodes), SurvivingCoreNodes: opts.SurvivingCoreNodes, CorePool: opts.CorePool, SearchPool: opts.SearchPool}

	_ = ProjectFit(inventory, decisions, policy, opts)

	require.Equal(t, wantInventory, inventory)
	require.Equal(t, wantPolicy, policy)
	require.Equal(t, wantDecisions, decisions)
	require.Equal(t, wantOpts, opts)
}

func fitBoundInventory(candidateCount, surviving int, controllers ...InventoryController) (Inventory, FitOptions) {
	inventory := Inventory{Controllers: controllers}
	opts := FitOptions{SurvivingCoreNodes: surviving, CorePool: "core", SearchPool: "search"}
	for index := 0; index < candidateCount; index++ {
		name := "core-" + strconv.Itoa(index)
		inventory.Nodes = append(inventory.Nodes, fitNode(name, "core", 1_000_000, 1_000_000))
		opts.CandidateCoreNodes = append(opts.CandidateCoreNodes, name)
	}
	inventory.Nodes = append(inventory.Nodes, fitNode("search-a", "search", 1_000_000, 1_000_000))
	return inventory, opts
}

func fitAssertBoundedReplicas(t *testing.T, kind string, replicas int32, wantStatus, wantReason string) {
	t.Helper()
	controller := fitController(kind, "worker", replicas, "core_only", false, fitContainer("app", "regular", 1, 1))
	if kind == "Job" || kind == "CronJob" {
		controller.ShortLived = true
		controller.Desired = 0
	}
	inventory, opts := fitBoundInventory(1, 1, controller)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	if controller.ShortLived {
		policy.Entries[0].ShortLived = true
		policy.Entries[0].ShortLivedFitConcurrency = &replicas
	}
	got := ProjectFit(inventory, decisions, policy, opts)
	require.Equal(t, wantStatus, got.Status)
	if wantReason != "" {
		require.Contains(t, got.BlockedReasons, wantReason)
		require.Empty(t, got.Scenarios)
	} else {
		require.Len(t, got.Scenarios, 1)
		require.Len(t, got.Scenarios[0].Placements, int(replicas))
	}
}

func fitBoundControllers(count int, replicas int32) []InventoryController {
	result := make([]InventoryController, 0, count)
	for index := 0; index < count; index++ {
		result = append(result, fitController("Deployment", "worker-"+strconv.Itoa(index), replicas, "core_only", false, fitContainer("app", "regular", 1, 1)))
	}
	return result
}

func fitZeroReplicaControllers(count int) []InventoryController {
	result := make([]InventoryController, 0, count)
	for index := 0; index < count; index++ {
		result = append(result, fitController("Deployment", "zero-"+strconv.Itoa(index), 0, "core_only", false, fitContainer("app", "regular", 1, 1)))
	}
	return result
}

func fitZeroReplicaControllerWithContainers(count int) InventoryController {
	containers := make([]DeclaredContainer, 0, count)
	for index := 0; index < count; index++ {
		containers = append(containers, fitContainer("container-"+strconv.Itoa(index), "regular", 1, 1))
	}
	return fitController("Deployment", "zero", 0, "core_only", false, containers...)
}

func fitAssertCardinalityPass(t *testing.T, controllers []InventoryController) {
	t.Helper()
	inventory, opts := fitBoundInventory(1, 1, controllers...)
	policy, decisions := fitPolicyAndDecisions(inventory.Controllers)
	got := ProjectFit(inventory, decisions, policy, opts)
	require.Equal(t, "pass", got.Status)
	require.Len(t, got.Scenarios, 1)
	require.Empty(t, got.Scenarios[0].Placements)
	validated := cloneFitResult(got)
	require.NoError(t, validateAndSortFit(&validated))
}

func fitCloneDecisions(values []Decision) []Decision {
	result := slices.Clone(values)
	for index := range result {
		result[index].CPU.CurrentRequestMilliCPU = fitCloneTestInt64(result[index].CPU.CurrentRequestMilliCPU)
		result[index].CPU.CurrentLimitMilliCPU = fitCloneTestInt64(result[index].CPU.CurrentLimitMilliCPU)
		result[index].CPU.ObservedP95MilliCPU = fitCloneTestInt64(result[index].CPU.ObservedP95MilliCPU)
		result[index].CPU.ObservedPeakMilliCPU = fitCloneTestInt64(result[index].CPU.ObservedPeakMilliCPU)
		result[index].CPU.ProposedRequestMilliCPU = fitCloneTestInt64(result[index].CPU.ProposedRequestMilliCPU)
		result[index].CPU.ProposedLimitMilliCPU = fitCloneTestInt64(result[index].CPU.ProposedLimitMilliCPU)
		result[index].Memory.CurrentRequestBytes = fitCloneTestInt64(result[index].Memory.CurrentRequestBytes)
		result[index].Memory.CurrentLimitBytes = fitCloneTestInt64(result[index].Memory.CurrentLimitBytes)
		result[index].Memory.ObservedP99Bytes = fitCloneTestInt64(result[index].Memory.ObservedP99Bytes)
		result[index].Memory.ObservedPeakBytes = fitCloneTestInt64(result[index].Memory.ObservedPeakBytes)
		result[index].Memory.ProposedRequestBytes = fitCloneTestInt64(result[index].Memory.ProposedRequestBytes)
		result[index].Memory.ProposedLimitBytes = fitCloneTestInt64(result[index].Memory.ProposedLimitBytes)
	}
	return result
}

func fitCloneTestInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copyOfValue := *value
	return &copyOfValue
}

func fitInventory(controllers ...InventoryController) Inventory {
	return Inventory{
		Controllers: controllers,
		Nodes: []NodeObservation{
			fitNode("core-a", "core", 1800, 3500),
			fitNode("core-b", "core", 1750, 3400),
			fitNode("core-c", "core", 1700, 3300),
			fitNode("search-a", "search", 500, 500),
		},
	}
}

func fitController(kind, name string, desired int32, _ string, toleratesSearch bool, containers ...DeclaredContainer) InventoryController {
	return InventoryController{
		Workload: WorkloadRef{Namespace: "apps", ControllerKind: kind, ControllerName: name},
		Desired:  desired, Containers: containers, Scheduling: SchedulingProjection{ToleratesSearch: toleratesSearch},
	}
}

func fitContainer(name, containerType string, cpu, memory int64) DeclaredContainer {
	return DeclaredContainer{Name: name, Type: containerType, Requests: fitQ(cpu, memory)}
}

func fitNode(name, pool string, cpu, memory int64) NodeObservation {
	return NodeObservation{
		Name: name, Pool: pool, Allocatable: fitQ(cpu, memory), Ready: true,
		Topology: map[string]string{
			"kubernetes.io/hostname": name, "topology.kubernetes.io/zone": "zone-a",
			"node.kubernetes.io/instance-type": "vc2-2c-4gb",
		},
	}
}

func fitOptions() FitOptions {
	return FitOptions{
		CandidateCoreNodes: []string{"core-c", "core-a", "core-b"}, SurvivingCoreNodes: 2,
		CorePool: "core", SearchPool: "search",
	}
}

func fitPolicyAndDecisions(controllers []InventoryController) (Policy, []Decision) {
	policy := Policy{}
	decisions := []Decision{}
	for _, controller := range controllers {
		placement := "core_only"
		if controller.Scheduling.ToleratesSearch {
			placement = "selective_shared"
		}
		if controller.Workload.ControllerName == "search" {
			placement = "search_pinned"
		}
		for _, container := range controller.Containers {
			key := PolicyKey{
				Namespace: controller.Workload.Namespace, ControllerKind: controller.Workload.ControllerKind,
				ControllerName: controller.Workload.ControllerName, ContainerName: container.Name, ContainerType: container.Type,
			}
			policy.Entries = append(policy.Entries, PolicyEntry{Key: key, PlacementClass: placement})
			decisions = append(decisions, Decision{
				Key:    key,
				CPU:    CPUDecision{ProposedRequestMilliCPU: fitI64(*container.Requests.MilliCPU)},
				Memory: MemoryDecision{ProposedRequestBytes: fitI64(*container.Requests.MemoryBytes)},
			})
		}
	}
	return policy, decisions
}

func fitSetDecision(decisions []Decision, workload WorkloadRef, name, containerType string, cpu, memory int64) {
	for index := range decisions {
		key := decisions[index].Key
		if key.Namespace == workload.Namespace && key.ControllerKind == workload.ControllerKind && key.ControllerName == workload.ControllerName && key.ContainerName == name && key.ContainerType == containerType {
			decisions[index].CPU.ProposedRequestMilliCPU = fitI64(cpu)
			decisions[index].Memory.ProposedRequestBytes = fitI64(memory)
			return
		}
	}
}

func fitQ(cpu, memory int64) Quantity {
	return Quantity{MilliCPU: fitI64(cpu), MemoryBytes: fitI64(memory)}
}

func fitI64(value int64) *int64 { return &value }

func fitSurvivors(result FitResult) [][]string {
	values := make([][]string, len(result.Scenarios))
	for index := range result.Scenarios {
		values[index] = result.Scenarios[index].SurvivingCoreNodes
	}
	return values
}

func fitNodeNames(scenario FitScenario) []string {
	result := make([]string, len(scenario.Nodes))
	for index := range scenario.Nodes {
		result[index] = scenario.Nodes[index].Name
	}
	return result
}

func fitPlacementsFor(scenario FitScenario, controllerName string) []FitPlacement {
	result := []FitPlacement{}
	for _, placement := range scenario.Placements {
		if placement.Workload.ControllerName == controllerName {
			result = append(result, placement)
		}
	}
	return result
}

func fitPlacementNodes(placements []FitPlacement) []string {
	result := make([]string, len(placements))
	for index := range placements {
		result[index] = placements[index].Node
	}
	return result
}
