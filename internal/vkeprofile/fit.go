package vkeprofile

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	maxFitCandidateCoreNodes = 12
	maxFitObservedNodes      = 13
	maxFitControllers        = 64
	maxFitDeclaredContainers = 128
	maxFitDecisions          = 128
	maxFitPolicyEntries      = 128
	maxFitScenarios          = 252
	maxFitWorkloadReplicas   = 256
	maxFitTotalPlacements    = 1024
)

// FitOptions bounds the fit projection to the provider-selected core nodes and
// the reviewed core/search pool boundary.
type FitOptions struct {
	CandidateCoreNodes []string
	SurvivingCoreNodes int
	CorePool           string
	SearchPool         string
}

type fitProjection struct {
	controller InventoryController
	placement  string
	effective  Quantity
	replicas   int32
	valid      bool
}

type fitPod struct {
	workload             WorkloadRef
	replica              int32
	effective            Quantity
	placement            string
	scheduling           SchedulingProjection
	requiresDistinctHost bool
}

type fitNodeState struct {
	observation     NodeObservation
	isSearch        bool
	requestedCPU    int64
	requestedMemory int64
}

// ProjectFit performs a deterministic, conservative scheduler preflight over
// every provider-selected core survivor combination. It deliberately supports
// only the scheduling constraints represented by SchedulingProjection.
//
//nolint:gocritic // The public projection API accepts immutable snapshots by value.
func ProjectFit(inventory Inventory, decisions []Decision, policy Policy, opts FitOptions) FitResult {
	if len(opts.CandidateCoreNodes) > maxFitCandidateCoreNodes {
		return FitResult{Status: "blocked", BlockedReasons: []string{"candidate_node_limit:" + strconv.Itoa(len(opts.CandidateCoreNodes))}}
	}
	if len(inventory.Nodes) > maxFitObservedNodes {
		return FitResult{Status: "blocked", BlockedReasons: []string{"observed_node_limit:" + strconv.Itoa(len(inventory.Nodes))}}
	}
	if reason := fitInputCardinalityReason(&inventory, decisions, &policy); reason != "" {
		return FitResult{Status: "blocked", BlockedReasons: []string{reason}}
	}
	nodes, coreNames, globalReasons := prepareFitNodes(inventory.Nodes, opts)
	projections, projectionReasons := prepareFitProjections(inventory.Controllers, decisions, policy)
	globalReasons = append(globalReasons, projectionReasons...)
	globalReasons = fitUniqueSorted(globalReasons)
	boundReasons := validateFitBounds(coreNames, opts.SurvivingCoreNodes, projections)
	if len(boundReasons) != 0 {
		return FitResult{Status: "blocked", BlockedReasons: fitUniqueSorted(append(globalReasons, boundReasons...))}
	}

	combinations := fitCombinations(coreNames, opts.SurvivingCoreNodes)
	if len(combinations) == 0 {
		globalReasons = fitAppendReason(globalReasons, "invalid_fit_options")
	}
	result := FitResult{Status: "pass"}
	for _, survivors := range combinations {
		scenario := projectFitScenario(nodes, coreNames, survivors, projections, globalReasons, opts)
		result.Scenarios = append(result.Scenarios, scenario)
		result.BlockedReasons = append(result.BlockedReasons, scenario.BlockedReasons...)
	}
	result.BlockedReasons = fitUniqueSorted(append(result.BlockedReasons, globalReasons...))
	if len(result.BlockedReasons) != 0 {
		result.Status = "blocked"
	}
	return result
}

// fitInputCardinalityReason runs before any fit indexes or projection slices
// are allocated. Zero-replica workloads remain bounded evidence inputs.
func fitInputCardinalityReason(inventory *Inventory, decisions []Decision, policy *Policy) string {
	if len(inventory.Controllers) > maxFitControllers {
		return "controller_limit:" + strconv.Itoa(len(inventory.Controllers))
	}
	declared := int64(0)
	for index := range inventory.Controllers {
		var ok bool
		declared, ok = checkedAddNonnegative(declared, int64(len(inventory.Controllers[index].Containers)))
		if !ok {
			return "declared_container_count_overflow"
		}
	}
	if declared > maxFitDeclaredContainers {
		return "declared_container_limit:" + strconv.FormatInt(declared, 10)
	}
	if len(decisions) > maxFitDecisions {
		return "decision_limit:" + strconv.Itoa(len(decisions))
	}
	if len(policy.Entries) > maxFitPolicyEntries {
		return "policy_entry_limit:" + strconv.Itoa(len(policy.Entries))
	}
	return ""
}

//nolint:cyclop,gocritic,gocyclo // Node and option validation is a fail-closed trust boundary with independent reasons.
func prepareFitNodes(observations []NodeObservation, opts FitOptions) (map[string]NodeObservation, []string, []string) {
	nodes := make(map[string]NodeObservation, len(observations))
	reasons := []string{}
	searchNodeCount := 0
	for _, node := range observations {
		if node.Name == "" {
			reasons = fitAppendReason(reasons, "invalid_node_identity")
			continue
		}
		if _, duplicate := nodes[node.Name]; duplicate {
			reasons = fitAppendReason(reasons, "duplicate_node:"+node.Name)
			continue
		}
		nodes[node.Name] = node
		if node.Pool == opts.SearchPool {
			searchNodeCount++
		}
		if node.Pool != opts.CorePool && node.Pool != opts.SearchPool {
			reasons = fitAppendReason(reasons, "unknown_node_pool:"+node.Pool)
		}
		if !node.Ready {
			reasons = fitAppendReason(reasons, "node_not_ready:"+node.Name)
		}
		if !fitCompletePositive(node.Allocatable) {
			reasons = fitAppendReason(reasons, "invalid_node_allocatable:"+node.Name)
		}
	}
	if searchNodeCount != 1 {
		reasons = fitAppendReason(reasons, "invalid_search_node_count:"+strconv.Itoa(searchNodeCount))
	}

	coreNames := slices.Clone(opts.CandidateCoreNodes)
	sort.Strings(coreNames)
	if opts.CorePool == "" || opts.SearchPool == "" || opts.CorePool == opts.SearchPool || len(coreNames) == 0 || opts.SurvivingCoreNodes <= 0 || opts.SurvivingCoreNodes > len(coreNames) {
		reasons = fitAppendReason(reasons, "invalid_fit_options")
	}
	for index, name := range coreNames {
		if name == "" || (index > 0 && coreNames[index-1] == name) {
			reasons = fitAppendReason(reasons, "invalid_candidate_core_nodes")
			continue
		}
		node, found := nodes[name]
		if !found {
			reasons = fitAppendReason(reasons, "candidate_core_node_missing:"+name)
		} else if node.Pool != opts.CorePool {
			reasons = fitAppendReason(reasons, "candidate_core_node_wrong_pool:"+name)
		}
	}
	return nodes, coreNames, fitUniqueSorted(reasons)
}

//nolint:cyclop,gocognit,gocritic,gocyclo // By-value iteration preserves immutable inputs while structural and exact-key gates remain together.
func prepareFitProjections(controllers []InventoryController, decisions []Decision, policy Policy) ([]fitProjection, []string) {
	declarations := make(map[PolicyKey]struct{})
	workloads := make(map[WorkloadRef]struct{}, len(controllers))
	reasons := []string{}
	if len(controllers) == 0 {
		return nil, []string{"empty_controller_inventory"}
	}
	for _, controller := range controllers {
		workload := fitWorkloadText(controller.Workload)
		if err := validateWorkload(controller.Workload); err != nil {
			reasons = fitAppendReason(reasons, "invalid_workload_identity")
		}
		if controller.Desired < 0 || controller.Ready < 0 || controller.Ready > controller.Desired {
			reasons = fitAppendReason(reasons, "invalid_controller_counts:"+workload)
		}
		expectedShortLived := controller.Workload.ControllerKind == "Job" || controller.Workload.ControllerKind == "CronJob"
		if controller.ShortLived != expectedShortLived {
			reasons = fitAppendReason(reasons, "invalid_controller_short_lived:"+workload)
		}
		if err := validateSchedulingProjection(controller.Workload, &controller.Scheduling); err != nil {
			reasons = fitAppendReason(reasons, "invalid_scheduling_projection:"+workload)
		}
		if _, duplicate := workloads[controller.Workload]; duplicate {
			reasons = fitAppendReason(reasons, "duplicate_controller_workload:"+workload)
		}
		workloads[controller.Workload] = struct{}{}
		for _, container := range controller.Containers {
			key := policyKeyFor(controller.Workload, container)
			if container.Name == "" || !isReportContainerType(container.Type) {
				reasons = fitAppendReason(reasons, "invalid_declared_container:"+fitPolicyKeyText(key))
			}
			if _, duplicate := declarations[key]; duplicate {
				reasons = fitAppendReason(reasons, "duplicate_declared_key:"+fitPolicyKeyText(key))
			}
			declarations[key] = struct{}{}
		}
	}
	if len(reasons) != 0 {
		return nil, fitUniqueSorted(reasons)
	}

	decisionByKey := make(map[PolicyKey]Decision, len(decisions))
	for _, decision := range decisions {
		if _, duplicate := decisionByKey[decision.Key]; duplicate {
			reasons = fitAppendReason(reasons, "duplicate_decision_key:"+fitPolicyKeyText(decision.Key))
			continue
		}
		decisionByKey[decision.Key] = decision
		if _, declared := declarations[decision.Key]; !declared {
			reasons = fitAppendReason(reasons, "unknown_decision_key:"+fitPolicyKeyText(decision.Key))
		}
	}
	policyByKey := make(map[PolicyKey]PolicyEntry, len(policy.Entries))
	for _, entry := range policy.Entries {
		if _, duplicate := policyByKey[entry.Key]; duplicate {
			reasons = fitAppendReason(reasons, "duplicate_policy_key:"+fitPolicyKeyText(entry.Key))
			continue
		}
		policyByKey[entry.Key] = entry
		if _, declared := declarations[entry.Key]; !declared {
			reasons = fitAppendReason(reasons, "unknown_policy_key:"+fitPolicyKeyText(entry.Key))
		}
	}
	if len(reasons) != 0 {
		return nil, fitUniqueSorted(reasons)
	}

	ordered := slices.Clone(controllers)
	sort.Slice(ordered, func(left, right int) bool { return workloadLess(ordered[left].Workload, ordered[right].Workload) })
	projections := make([]fitProjection, 0, len(ordered))
	for _, controller := range ordered {
		projection, controllerReasons := prepareFitProjection(controller, decisionByKey, policyByKey)
		projections = append(projections, projection)
		reasons = append(reasons, controllerReasons...)
	}
	return projections, fitUniqueSorted(reasons)
}

//nolint:cyclop,funlen,gocognit,gocritic,gocyclo,nestif // Exact identity, short-lived, and resource gates intentionally remain together for fail-closed projection.
func prepareFitProjection(controller InventoryController, decisions map[PolicyKey]Decision, policies map[PolicyKey]PolicyEntry) (fitProjection, []string) {
	projection := fitProjection{controller: controller, replicas: controller.Desired, valid: true}
	reasons := []string{}
	workload := fitWorkloadText(controller.Workload)
	if controller.Desired < 0 {
		reasons = fitAppendReason(reasons, "invalid_replica_count:"+workload)
		projection.valid = false
	}
	if controller.Scheduling.HasPersistentVolume {
		reasons = fitAppendReason(reasons, "persistent_volume_topology:"+workload)
		projection.valid = false
	}
	for _, unsupported := range controller.Scheduling.UnsupportedRequired {
		reasons = fitAppendReason(reasons, "unsupported_required:"+workload+":"+unsupported)
		projection.valid = false
	}

	containers := slices.Clone(controller.Containers)
	sort.SliceStable(containers, func(left, right int) bool {
		if containers[left].Type != containers[right].Type {
			return fitContainerTypeOrder(containers[left].Type) < fitContainerTypeOrder(containers[right].Type)
		}
		return containers[left].Name < containers[right].Name
	})
	shortLived := controller.ShortLived || controller.Workload.ControllerKind == "Job" || controller.Workload.ControllerKind == "CronJob"
	var placement string
	var concurrency *int32
	for index := range containers {
		container := &containers[index]
		key := policyKeyFor(controller.Workload, *container)
		decision, hasDecision := decisions[key]
		if !hasDecision {
			reasons = fitAppendReason(reasons, "missing_decision_key:"+fitPolicyKeyText(key))
			projection.valid = false
		}
		entry, hasPolicy := policies[key]
		if !hasPolicy {
			reasons = fitAppendReason(reasons, "missing_policy_key:"+fitPolicyKeyText(key))
			projection.valid = false
		} else {
			if entry.ShortLived != controller.ShortLived {
				reasons = fitAppendReason(reasons, "short_lived_mismatch:"+fitPolicyKeyText(key))
				projection.valid = false
			}
			if placement == "" {
				placement = entry.PlacementClass
			} else if placement != entry.PlacementClass {
				reasons = fitAppendReason(reasons, "inconsistent_placement_class:"+workload)
				projection.valid = false
			}
			if !shortLived && entry.ShortLivedFitConcurrency != nil {
				reasons = fitAppendReason(reasons, "unexpected_short_lived_fit_concurrency:"+fitPolicyKeyText(key))
				projection.valid = false
			} else if shortLived && entry.ShortLivedFitConcurrency == nil {
				reasons = fitAppendReason(reasons, "missing_short_lived_fit_concurrency:"+workload)
				projection.valid = false
			} else if entry.ShortLivedFitConcurrency != nil {
				if concurrency == nil {
					value := *entry.ShortLivedFitConcurrency
					concurrency = &value
				} else if *concurrency != *entry.ShortLivedFitConcurrency {
					reasons = fitAppendReason(reasons, "inconsistent_short_lived_fit_concurrency:"+workload)
					projection.valid = false
				}
			}
		}

		if shortLived {
			if !fitCompleteNonnegative(container.Requests) {
				reasons = fitAppendReason(reasons, "missing_current_request:"+fitPolicyKeyText(key))
				projection.valid = false
			}
		} else if !hasDecision || decision.CPU.ProposedRequestMilliCPU == nil || decision.Memory.ProposedRequestBytes == nil || *decision.CPU.ProposedRequestMilliCPU < 0 || *decision.Memory.ProposedRequestBytes < 0 {
			reasons = fitAppendReason(reasons, "missing_proposed_request:"+fitPolicyKeyText(key))
			projection.valid = false
		} else {
			container.Requests = Quantity{MilliCPU: fitCloneInt64(decision.CPU.ProposedRequestMilliCPU), MemoryBytes: fitCloneInt64(decision.Memory.ProposedRequestBytes)}
		}
	}
	if !fitPlacementClass(placement) {
		reasons = fitAppendReason(reasons, "unknown_placement_class:"+workload)
		projection.valid = false
	}
	projection.placement = placement
	if shortLived {
		if concurrency == nil || *concurrency <= 0 {
			reasons = fitAppendReason(reasons, "missing_short_lived_fit_concurrency:"+workload)
			projection.valid = false
		} else {
			projection.replicas = *concurrency
		}
	}
	if len(containers) == 0 {
		reasons = fitAppendReason(reasons, "missing_declared_containers:"+workload)
		projection.valid = false
	}
	if projection.valid {
		var effectiveOK bool
		projection.effective, effectiveOK = fitEffectiveRequest(containers, controller.PodLevelRequests, controller.Overhead)
		if !effectiveOK {
			reasons = fitAppendReason(reasons, "invalid_effective_demand:"+workload)
			projection.valid = false
		}
	}
	return projection, fitUniqueSorted(reasons)
}

//nolint:cyclop // Container categories are mirrored explicitly before comparing the Kubernetes helper result.
func fitEffectiveRequest(containers []DeclaredContainer, podLevel, overhead Quantity) (Quantity, bool) {
	expectedCPU, cpuOK := fitEffectiveDimension(containers, podLevel.MilliCPU, overhead.MilliCPU, func(value Quantity) *int64 { return value.MilliCPU })
	expectedMemory, memoryOK := fitEffectiveDimension(containers, podLevel.MemoryBytes, overhead.MemoryBytes, func(value Quantity) *int64 { return value.MemoryBytes })
	if !cpuOK || !memoryOK {
		return Quantity{}, false
	}
	pod := corev1.Pod{}
	for _, declared := range containers {
		container := corev1.Container{Name: declared.Name, Resources: corev1.ResourceRequirements{
			Requests: fitResourceList(declared.Requests),
		}}
		switch declared.Type {
		case "regular":
			pod.Spec.Containers = append(pod.Spec.Containers, container)
		case "restartable_init":
			always := corev1.ContainerRestartPolicyAlways
			container.RestartPolicy = &always
			pod.Spec.InitContainers = append(pod.Spec.InitContainers, container)
		case "init":
			pod.Spec.InitContainers = append(pod.Spec.InitContainers, container)
		}
	}
	if podLevel.MilliCPU != nil || podLevel.MemoryBytes != nil {
		pod.Spec.Resources = &corev1.ResourceRequirements{Requests: fitResourceList(podLevel)}
	}
	pod.Spec.Overhead = fitResourceList(overhead)
	_, effective, _ := ProjectPodResources(pod)
	if !fitCompleteNonnegative(effective) || *effective.MilliCPU != expectedCPU || *effective.MemoryBytes != expectedMemory {
		return Quantity{}, false
	}
	return effective, true
}

//nolint:cyclop // Checked scheduler aggregation keeps all init-container cases auditable in one dimension pass.
func fitEffectiveDimension(containers []DeclaredContainer, podLevel, overhead *int64, dimension func(Quantity) *int64) (int64, bool) {
	if (podLevel != nil && *podLevel < 0) || (overhead != nil && *overhead < 0) {
		return 0, false
	}
	if podLevel != nil {
		return fitAddOverhead(*podLevel, overhead)
	}
	steady, runningSidecars, initMaximum := int64(0), int64(0), int64(0)
	for _, container := range containers {
		request := dimension(container.Requests)
		if request == nil || *request < 0 {
			return 0, false
		}
		var ok bool
		switch container.Type {
		case "regular":
			steady, ok = checkedAddNonnegative(steady, *request)
		case "restartable_init":
			steady, ok = checkedAddNonnegative(steady, *request)
			if ok {
				runningSidecars, ok = checkedAddNonnegative(runningSidecars, *request)
			}
		case "init":
			var stage int64
			stage, ok = checkedAddNonnegative(runningSidecars, *request)
			if stage > initMaximum {
				initMaximum = stage
			}
		default:
			return 0, false
		}
		if !ok {
			return 0, false
		}
	}
	return fitAddOverhead(max(steady, initMaximum), overhead)
}

func fitAddOverhead(base int64, overhead *int64) (int64, bool) {
	if overhead == nil {
		return base, true
	}
	return checkedAddNonnegative(base, *overhead)
}

func fitResourceList(value Quantity) corev1.ResourceList {
	result := corev1.ResourceList{}
	if value.MilliCPU != nil {
		result[corev1.ResourceCPU] = *resource.NewMilliQuantity(*value.MilliCPU, resource.DecimalSI)
	}
	if value.MemoryBytes != nil {
		result[corev1.ResourceMemory] = *resource.NewQuantity(*value.MemoryBytes, resource.BinarySI)
	}
	return result
}

// validateFitBounds keeps the evidence projection lightweight. Limits apply to
// the complete emitted result, not only to one survivor scenario.
//
//nolint:cyclop // Every count and multiplication is checked before scenario or replica allocation.
func validateFitBounds(coreNames []string, surviving int, projections []fitProjection) []string {
	if len(coreNames) > maxFitCandidateCoreNodes {
		return []string{"candidate_node_limit:" + strconv.Itoa(len(coreNames))}
	}
	scenarioCount, ok := fitCombinationCount(len(coreNames), surviving)
	if !ok {
		return []string{"scenario_count_overflow"}
	}
	if scenarioCount > maxFitScenarios {
		return []string{"scenario_limit:" + strconv.FormatInt(scenarioCount, 10)}
	}
	perScenario := int64(0)
	for index := range projections {
		projection := &projections[index]
		replicas := int64(projection.replicas)
		if projection.controller.Workload.ControllerKind == "DaemonSet" {
			replicas = int64(len(coreNames) + 1)
		} else if replicas > maxFitWorkloadReplicas {
			return []string{"workload_replica_limit:" + fitWorkloadText(projection.controller.Workload) + ":" + strconv.FormatInt(replicas, 10)}
		}
		if replicas < 0 {
			continue
		}
		perScenario, ok = checkedAddNonnegative(perScenario, replicas)
		if !ok {
			return []string{"total_placement_count_overflow"}
		}
	}
	if scenarioCount != 0 && perScenario > math.MaxInt64/scenarioCount {
		return []string{"total_placement_count_overflow"}
	}
	total := perScenario * scenarioCount
	if total > maxFitTotalPlacements {
		return []string{"total_placement_limit:" + strconv.FormatInt(total, 10)}
	}
	return nil
}

func fitCombinationCount(total, selected int) (int64, bool) {
	if selected <= 0 || selected > total {
		return 0, true
	}
	selected = min(selected, total-selected)
	result := int64(1)
	for index := 1; index <= selected; index++ {
		factor := int64(total - selected + index)
		if result > math.MaxInt64/factor {
			return 0, false
		}
		result = result * factor / int64(index)
	}
	return result, true
}

//nolint:cyclop,funlen,gocognit,gocritic,gocyclo // Scenario construction keeps reservation, placement, and accounting in one auditable pass.
func projectFitScenario(nodes map[string]NodeObservation, allCore, survivors []string, projections []fitProjection, initialReasons []string, opts FitOptions) FitScenario {
	survivorSet := make(map[string]struct{}, len(survivors))
	for _, name := range survivors {
		survivorSet[name] = struct{}{}
	}
	scenario := FitScenario{SurvivingCoreNodes: slices.Clone(survivors), BlockedReasons: slices.Clone(initialReasons)}
	for _, name := range allCore {
		if _, surviving := survivorSet[name]; !surviving {
			scenario.RemovedCoreNodes = append(scenario.RemovedCoreNodes, name)
		}
	}

	states := make(map[string]*fitNodeState)
	for _, name := range survivors {
		if node, found := nodes[name]; found && fitCompletePositive(node.Allocatable) {
			copyOfNode := node
			states[name] = &fitNodeState{observation: copyOfNode}
		}
	}
	for name, node := range nodes {
		if node.Pool == opts.SearchPool && fitCompletePositive(node.Allocatable) {
			copyOfNode := node
			states[name] = &fitNodeState{observation: copyOfNode, isSearch: true}
		}
	}

	ordinary := []fitPod{}
	for _, projection := range projections {
		if !projection.valid {
			continue
		}
		if projection.controller.Workload.ControllerKind == "DaemonSet" {
			placeFitDaemonSet(&scenario, states, projection)
			continue
		}
		for replica := int32(0); replica < projection.replicas; replica++ {
			ordinary = append(ordinary, fitPod{
				workload: projection.controller.Workload, replica: replica, effective: projection.effective,
				placement: projection.placement, scheduling: projection.controller.Scheduling,
				requiresDistinctHost: projection.controller.Scheduling.RequiresDistinctHost,
			})
		}
	}
	sort.SliceStable(ordinary, func(left, right int) bool {
		leftMemory, rightMemory := *ordinary[left].effective.MemoryBytes, *ordinary[right].effective.MemoryBytes
		if leftMemory != rightMemory {
			return leftMemory > rightMemory
		}
		leftCPU, rightCPU := *ordinary[left].effective.MilliCPU, *ordinary[right].effective.MilliCPU
		if leftCPU != rightCPU {
			return leftCPU > rightCPU
		}
		if ordinary[left].workload != ordinary[right].workload {
			return workloadLess(ordinary[left].workload, ordinary[right].workload)
		}
		return ordinary[left].replica < ordinary[right].replica
	})
	ordinaryOccupied := make(map[string]bool, len(states))
	ordinaryExclusive := make(map[string]bool, len(states))
	for _, pod := range ordinary {
		eligible := fitEligibleNodes(states, pod.placement, pod.scheduling)
		if len(eligible) == 0 {
			scenario.BlockedReasons = fitAppendReason(scenario.BlockedReasons, "unmatched_node_selector:"+fitWorkloadText(pod.workload))
			continue
		}
		placed := false
		for _, name := range eligible {
			if ordinaryExclusive[name] || (pod.requiresDistinctHost && ordinaryOccupied[name]) {
				continue
			}
			state := states[name]
			if !fitHasCapacity(state, pod.effective) {
				continue
			}
			fitReserve(state, pod.effective)
			scenario.Placements = append(scenario.Placements, FitPlacement{Workload: pod.workload, Replica: pod.replica, Node: name, Effective: cloneQuantity(pod.effective)})
			ordinaryOccupied[name] = true
			if pod.requiresDistinctHost {
				ordinaryExclusive[name] = true
			}
			placed = true
			break
		}
		if !placed {
			scenario.BlockedReasons = fitAppendReason(scenario.BlockedReasons, "insufficient_capacity:"+fitWorkloadText(pod.workload))
		}
	}

	names := make([]string, 0, len(states))
	for name := range states {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		state := states[name]
		allocCPU, allocMemory := *state.observation.Allocatable.MilliCPU, *state.observation.Allocatable.MemoryBytes
		scenario.Nodes = append(scenario.Nodes, FitNode{
			Name: state.observation.Name, Pool: state.observation.Pool, Allocatable: cloneQuantity(state.observation.Allocatable),
			Requested: fitQuantity(state.requestedCPU, state.requestedMemory),
			Free:      fitQuantity(allocCPU-state.requestedCPU, allocMemory-state.requestedMemory),
		})
	}
	scenario.BlockedReasons = fitUniqueSorted(scenario.BlockedReasons)
	return scenario
}

//nolint:gocritic // A value copy prevents the reservation pass from mutating the shared projection.
func placeFitDaemonSet(scenario *FitScenario, states map[string]*fitNodeState, projection fitProjection) {
	// DaemonSets are per-node infrastructure reservations, not ordinary
	// workload replicas selected by required Pod anti-affinity.
	eligible := fitEligibleNodes(states, projection.placement, projection.controller.Scheduling)
	if len(eligible) == 0 {
		scenario.BlockedReasons = fitAppendReason(scenario.BlockedReasons, "unmatched_node_selector:"+fitWorkloadText(projection.controller.Workload))
		return
	}
	for replica, name := range eligible {
		state := states[name]
		if !fitHasCapacity(state, projection.effective) {
			scenario.BlockedReasons = fitAppendReason(scenario.BlockedReasons, "insufficient_capacity:"+fitWorkloadText(projection.controller.Workload))
			continue
		}
		fitReserve(state, projection.effective)
		scenario.Placements = append(scenario.Placements, FitPlacement{
			Workload: projection.controller.Workload, Replica: int32(replica), Node: name, Effective: cloneQuantity(projection.effective),
		})
	}
}

//nolint:cyclop,gocritic // The explicit placement-class branches are the search taint safety boundary.
func fitEligibleNodes(states map[string]*fitNodeState, placement string, scheduling SchedulingProjection) []string {
	search := []string{}
	core := []string{}
	for name, state := range states {
		if !fitNodeMatches(state.observation, scheduling.RequiredNodeTerms) {
			continue
		}
		switch placement {
		case "core_only":
			if !state.isSearch {
				core = append(core, name)
			}
		case "search_pinned":
			if scheduling.ToleratesSearch && state.isSearch {
				search = append(search, name)
			}
		case "selective_shared":
			if scheduling.ToleratesSearch && state.isSearch {
				search = append(search, name)
			} else if !state.isSearch {
				core = append(core, name)
			}
		}
	}
	sort.Strings(search)
	sort.Strings(core)
	return append(search, core...)
}

//nolint:cyclop // Supported selector operators are intentionally enumerated and all others fail closed.
func fitNodeMatches(node NodeObservation, terms [][]NodeRequirement) bool {
	if len(terms) == 0 {
		return true
	}
	labels := make(map[string]string, len(node.Topology)+1)
	for key, value := range node.Topology {
		labels[key] = value
	}
	if _, found := labels[hostnameLabel]; !found {
		labels[hostnameLabel] = node.Name
	}
	for _, term := range terms {
		matches := true
		for _, requirement := range term {
			value, exists := labels[requirement.Key]
			switch requirement.Operator {
			case "In":
				matches = exists && slices.Contains(requirement.Values, value)
			case "NotIn":
				matches = !exists || !slices.Contains(requirement.Values, value)
			case "Exists":
				matches = exists
			case "DoesNotExist":
				matches = !exists
			default:
				matches = false
			}
			if !matches {
				break
			}
		}
		if matches {
			return true
		}
	}
	return false
}

func fitHasCapacity(node *fitNodeState, request Quantity) bool {
	return node.requestedCPU <= *node.observation.Allocatable.MilliCPU-*request.MilliCPU &&
		node.requestedMemory <= *node.observation.Allocatable.MemoryBytes-*request.MemoryBytes
}

func fitReserve(node *fitNodeState, request Quantity) {
	node.requestedCPU += *request.MilliCPU
	node.requestedMemory += *request.MemoryBytes
}

func fitCombinations(names []string, count int) [][]string {
	if count <= 0 || count > len(names) {
		return nil
	}
	result := [][]string{}
	current := make([]string, 0, count)
	var visit func(int)
	visit = func(start int) {
		if len(current) == count {
			result = append(result, slices.Clone(current))
			return
		}
		for index := start; index <= len(names)-(count-len(current)); index++ {
			current = append(current, names[index])
			visit(index + 1)
			current = current[:len(current)-1]
		}
	}
	visit(0)
	return result
}

func fitCompletePositive(value Quantity) bool {
	return value.MilliCPU != nil && value.MemoryBytes != nil && *value.MilliCPU > 0 && *value.MemoryBytes > 0
}

func fitCompleteNonnegative(value Quantity) bool {
	return value.MilliCPU != nil && value.MemoryBytes != nil && *value.MilliCPU >= 0 && *value.MemoryBytes >= 0
}

func fitPlacementClass(value string) bool {
	return value == "core_only" || value == "search_pinned" || value == "selective_shared"
}

func fitContainerTypeOrder(value string) int {
	switch value {
	case "regular":
		return 0
	case "restartable_init":
		return 1
	case "init":
		return 2
	default:
		return 3
	}
}

//nolint:gocritic // Keeping the exact key by value makes reason formatting independent of caller mutation.
func fitPolicyKeyText(key PolicyKey) string {
	return strings.Join([]string{key.Namespace, key.ControllerKind, key.ControllerName, key.ContainerName, key.ContainerType}, "/")
}

func fitWorkloadText(workload WorkloadRef) string {
	return strings.Join([]string{workload.Namespace, workload.ControllerKind, workload.ControllerName}, "/")
}

func fitQuantity(cpu, memory int64) Quantity {
	return Quantity{MilliCPU: fitInt64(cpu), MemoryBytes: fitInt64(memory)}
}

func fitInt64(value int64) *int64 { return &value }

func fitCloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copyOfValue := *value
	return &copyOfValue
}

func fitAppendReason(values []string, reason string) []string {
	if reason == "" || slices.Contains(values, reason) {
		return values
	}
	return append(values, reason)
}

func fitUniqueSorted(values []string) []string {
	result := []string{}
	for _, value := range values {
		result = fitAppendReason(result, value)
	}
	sort.Strings(result)
	return result
}
