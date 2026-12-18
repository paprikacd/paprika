package vkeprofile

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"
)

// AnalysisOptions defines an inclusive, cadence-aligned evidence window.
type AnalysisOptions struct {
	Start    time.Time
	End      time.Time
	Interval time.Duration
}

type ContainerAnalysis struct {
	Key                PolicyKey
	TemplateDigest     string
	DesiredReplicas    int32
	WindowStart        time.Time
	WindowEnd          time.Time
	ExpectedSlots      int
	CPUValidSlots      int
	MemoryValidSlots   int
	CPUUncensoredSlots int
	CurrentRequests    Quantity
	CurrentLimits      Quantity
	P95MilliCPU        int64
	P99MemoryBytes     int64
	PeakMilliCPU       int64
	PeakMemoryBytes    int64
	RestartDelta       int32
	LastReasons        []string
}

type CapacitySeries struct {
	Name                     string
	Pool                     string
	ExpectedSlots            int
	ValidSlots               int
	P95CPUToAllocatable      float64
	P99MemoryToAllocatable   float64
	EffectiveRequestedCPU    int64
	EffectiveRequestedMemory int64
}

type CapacityAnalysis struct {
	Nodes []CapacitySeries
	Pools []CapacitySeries
}

type Analysis struct {
	Containers  []ContainerAnalysis
	Capacity    CapacityAnalysis
	Controllers []ControllerObservation
	Warnings    []string
}

type controllerState struct {
	digest  string
	desired int32
}

type observationIdentity struct {
	workload      WorkloadRef
	replica       string
	containerName string
	containerType string
}

type containerSeries struct {
	key         PolicyKey
	declaration DeclaredContainer
	state       controllerState
	workload    WorkloadRef
}

type ratioPoint struct {
	cpu    int64
	memory int64
}

type capacityAccumulator struct {
	cpuRatios    []ratioFraction
	memoryRatios []ratioFraction
	requestedCPU int64
	requestedMem int64
}

type ratioFraction struct {
	numerator   int64
	denominator int64
}

type schedulerPlacementAnalysis struct {
	latest   map[string]string
	warnings []string
	blocked  bool
}

type podPlacementAnalysis struct {
	nodes    map[string]string
	warnings []string
}

type schedulerRequestJoin struct {
	nodeName string
	unplaced bool
}

type analysisWorkEstimate struct {
	samples                     uint64
	controllers                 uint64
	declarations                uint64
	containerObservations       uint64
	podSchedulerRequests        uint64
	nodes                       uint64
	declarationControllerScans  uint64
	declarationDeclarationScans uint64
	declarationContainerScans   uint64
	placementJoins              uint64
	total                       uint64
}

type analysisWorkLimits struct {
	maxSamples               uint64
	maxControllers           uint64
	maxDeclarations          uint64
	maxContainerObservations uint64
	maxPodSchedulerRequests  uint64
	maxNodes                 uint64
	maxWorkUnits             uint64
}

func defaultAnalysisWorkLimits() analysisWorkLimits {
	return analysisWorkLimits{
		maxSamples: 2_500, maxControllers: 100_000, maxDeclarations: 200_000,
		maxContainerObservations: 500_000, maxPodSchedulerRequests: 250_000,
		maxNodes: 25_000, maxWorkUnits: 100_000_000,
	}
}

// Analyze derives immutable, deterministic workload and capacity evidence from
// already-collected samples. It performs no I/O and treats missing observations
// as missing evidence, never as zero usage.
func Analyze(samples []Sample, opts AnalysisOptions) (Analysis, error) {
	return analyzeWithLimits(samples, opts, defaultAnalysisWorkLimits())
}

//nolint:cyclop // Top-level orchestration keeps every fail-closed stage explicit.
func analyzeWithLimits(samples []Sample, opts AnalysisOptions, limits analysisWorkLimits) (Analysis, error) {
	estimate, err := estimateAnalysisWork(samples)
	if err != nil {
		return Analysis{}, err
	}
	if limitsErr := enforceAnalysisWorkLimits(&estimate, limits); limitsErr != nil {
		return Analysis{}, limitsErr
	}
	expectedSlots, err := validateAnalysisInput(samples, opts)
	if err != nil {
		return Analysis{}, err
	}

	warnings := make(map[string]struct{})
	for sampleIndex := range samples {
		for _, warning := range samples[sampleIndex].WarningCodes {
			if warning != "" {
				warnings[warning] = struct{}{}
			}
		}
	}

	latest := &samples[len(samples)-1]
	controllers := cloneControllers(latest.Controllers)
	series, err := currentContainerSeries(latest.Controllers)
	if err != nil {
		return Analysis{}, err
	}
	containers := make([]ContainerAnalysis, 0, len(series))
	for index := range series {
		current := &series[index]
		analysis, analysisWarnings := analyzeContainer(samples, opts, expectedSlots, current)
		if analysisWarnings.err != nil {
			return Analysis{}, analysisWarnings.err
		}
		for _, warning := range analysisWarnings.values {
			warnings[warning] = struct{}{}
		}
		containers = append(containers, analysis)
	}

	capacity, capacityWarnings, err := analyzeCapacity(samples, expectedSlots)
	if err != nil {
		return Analysis{}, err
	}
	for _, warning := range capacityWarnings {
		warnings[warning] = struct{}{}
	}

	result := Analysis{Containers: containers, Capacity: capacity, Controllers: controllers}
	for warning := range warnings {
		result.Warnings = append(result.Warnings, warning)
	}
	sort.Strings(result.Warnings)
	return result, nil
}

//nolint:cyclop,gocognit,gocyclo // The pure estimator accounts for each independent input and cross-product bound explicitly.
func estimateAnalysisWork(samples []Sample) (analysisWorkEstimate, error) {
	estimate := analysisWorkEstimate{samples: uint64(len(samples))}
	var latestDeclarations uint64
	for sampleIndex := range samples {
		sample := &samples[sampleIndex]
		controllers := uint64(len(sample.Controllers))
		containers := uint64(len(sample.Containers))
		requests := uint64(len(sample.PodSchedulerRequests))
		nodes := uint64(len(sample.Nodes))
		declarations := uint64(0)
		for controllerIndex := range sample.Controllers {
			var err error
			declarations, err = checkedAnalysisWorkAdd(declarations, uint64(len(sample.Controllers[controllerIndex].Containers)))
			if err != nil {
				return analysisWorkEstimate{}, err
			}
		}
		if sampleIndex == len(samples)-1 {
			latestDeclarations = declarations
		}
		var err error
		if estimate.controllers, err = checkedAnalysisWorkAdd(estimate.controllers, controllers); err != nil {
			return analysisWorkEstimate{}, err
		}
		if estimate.declarations, err = checkedAnalysisWorkAdd(estimate.declarations, declarations); err != nil {
			return analysisWorkEstimate{}, err
		}
		if estimate.containerObservations, err = checkedAnalysisWorkAdd(estimate.containerObservations, containers); err != nil {
			return analysisWorkEstimate{}, err
		}
		if estimate.podSchedulerRequests, err = checkedAnalysisWorkAdd(estimate.podSchedulerRequests, requests); err != nil {
			return analysisWorkEstimate{}, err
		}
		if estimate.nodes, err = checkedAnalysisWorkAdd(estimate.nodes, nodes); err != nil {
			return analysisWorkEstimate{}, err
		}
		declarationScans, multiplyErr := checkedAnalysisWorkMultiply(declarations, containers)
		if multiplyErr != nil {
			return analysisWorkEstimate{}, multiplyErr
		}
		if estimate.declarationContainerScans, err = checkedAnalysisWorkAdd(estimate.declarationContainerScans, declarationScans); err != nil {
			return analysisWorkEstimate{}, err
		}
		placementJoins, multiplyErr := checkedAnalysisWorkMultiply(requests, containers)
		if multiplyErr != nil {
			return analysisWorkEstimate{}, multiplyErr
		}
		if estimate.placementJoins, err = checkedAnalysisWorkAdd(estimate.placementJoins, placementJoins); err != nil {
			return analysisWorkEstimate{}, err
		}
	}
	var err error
	estimate.declarationControllerScans, err = checkedAnalysisWorkMultiply(latestDeclarations, estimate.controllers)
	if err != nil {
		return analysisWorkEstimate{}, err
	}
	estimate.declarationControllerScans, err = checkedAnalysisWorkMultiply(estimate.declarationControllerScans, 2)
	if err != nil {
		return analysisWorkEstimate{}, err
	}
	estimate.declarationDeclarationScans, err = checkedAnalysisWorkMultiply(latestDeclarations, estimate.declarations)
	if err != nil {
		return analysisWorkEstimate{}, err
	}
	latestContainerScans, err := checkedAnalysisWorkMultiply(latestDeclarations, estimate.containerObservations)
	if err != nil {
		return analysisWorkEstimate{}, err
	}
	estimate.declarationContainerScans, err = checkedAnalysisWorkAdd(estimate.declarationContainerScans, latestContainerScans)
	if err != nil {
		return analysisWorkEstimate{}, err
	}
	for _, units := range []uint64{
		estimate.samples, estimate.controllers, estimate.declarations, estimate.containerObservations,
		estimate.podSchedulerRequests, estimate.nodes, estimate.declarationControllerScans,
		estimate.declarationDeclarationScans, estimate.declarationContainerScans, estimate.placementJoins,
	} {
		estimate.total, err = checkedAnalysisWorkAdd(estimate.total, units)
		if err != nil {
			return analysisWorkEstimate{}, err
		}
	}
	return estimate, nil
}

func enforceAnalysisWorkLimits(estimate *analysisWorkEstimate, limits analysisWorkLimits) error {
	for _, bound := range []struct {
		name       string
		value, max uint64
	}{
		{name: "samples", value: estimate.samples, max: limits.maxSamples},
		{name: "controllers", value: estimate.controllers, max: limits.maxControllers},
		{name: "declarations", value: estimate.declarations, max: limits.maxDeclarations},
		{name: "container observations", value: estimate.containerObservations, max: limits.maxContainerObservations},
		{name: "Pod scheduler requests", value: estimate.podSchedulerRequests, max: limits.maxPodSchedulerRequests},
		{name: "nodes", value: estimate.nodes, max: limits.maxNodes},
		{name: "aggregate work", value: estimate.total, max: limits.maxWorkUnits},
	} {
		if bound.value > bound.max {
			return fmt.Errorf("analysis work bound exceeded for %s", bound.name)
		}
	}
	return nil
}

func checkedAnalysisWorkAdd(left, right uint64) (uint64, error) {
	if right > math.MaxUint64-left {
		return 0, errors.New("analysis work estimate addition overflow")
	}
	return left + right, nil
}

func checkedAnalysisWorkMultiply(left, right uint64) (uint64, error) {
	if left != 0 && right > math.MaxUint64/left {
		return 0, errors.New("analysis work estimate multiplication overflow")
	}
	return left * right, nil
}

//nolint:cyclop,gocognit,gocyclo // Window validation intentionally checks every persisted trust boundary in one pass.
func validateAnalysisInput(samples []Sample, opts AnalysisOptions) (int, error) {
	if err := validateUTCTime("analysis start", opts.Start); err != nil {
		return 0, err
	}
	if err := validateUTCTime("analysis end", opts.End); err != nil {
		return 0, err
	}
	if opts.End.Before(opts.Start) {
		return 0, errors.New("analysis end precedes start")
	}
	if opts.Interval <= 0 {
		return 0, errors.New("analysis interval must be positive")
	}
	if opts.Interval%time.Second != 0 {
		return 0, errors.New("analysis interval must be a whole number of seconds")
	}
	window := opts.End.Sub(opts.Start)
	if window%opts.Interval != 0 {
		return 0, errors.New("analysis window is not aligned to interval")
	}
	slotCount := window/opts.Interval + 1
	if slotCount > time.Duration(math.MaxInt) {
		return 0, errors.New("analysis expected slot count overflows int")
	}
	if len(samples) == 0 {
		return 0, errors.New("analysis requires at least one sample")
	}

	firstHeader := samples[0].Header
	if firstHeader.ClusterUID == "" {
		return 0, errors.New("sample cluster_uid must not be empty")
	}
	if firstHeader.IntervalSeconds <= 0 || firstHeader.IntervalSeconds > math.MaxInt64/int64(time.Second) ||
		time.Duration(firstHeader.IntervalSeconds)*time.Second != opts.Interval {
		return 0, errors.New("sample interval does not match analysis interval")
	}
	if len(firstHeader.NamespaceScope) == 0 {
		return 0, errors.New("sample namespace scope must not be empty")
	}

	var previous time.Time
	for index := range samples {
		sample := &samples[index]
		if err := validateSample(*sample); err != nil {
			return 0, fmt.Errorf("sample %d: %w", index, err)
		}
		if sample.Header.ClusterUID != firstHeader.ClusterUID {
			return 0, fmt.Errorf("sample %d changes cluster_uid", index)
		}
		if sample.Header.IntervalSeconds != firstHeader.IntervalSeconds {
			return 0, fmt.Errorf("sample %d changes interval_seconds", index)
		}
		if !slices.Equal(sample.Header.NamespaceScope, firstHeader.NamespaceScope) {
			return 0, fmt.Errorf("sample %d changes namespace_scope", index)
		}
		if sample.ObservedAt.Before(sample.Header.CollectionStartedAt) || sample.ObservedAt.After(sample.Header.CollectionEndsAt) {
			return 0, fmt.Errorf("sample %d observed_at is outside its collection bounds", index)
		}
		if index > 0 && !sample.ObservedAt.After(previous) {
			return 0, fmt.Errorf("sample %d timestamp is not strictly increasing", index)
		}
		previous = sample.ObservedAt
		if sample.ObservedAt.Before(opts.Start) || sample.ObservedAt.After(opts.End) {
			return 0, fmt.Errorf("sample %d timestamp is outside analysis window", index)
		}
		if sample.ObservedAt.Sub(opts.Start)%opts.Interval != 0 {
			return 0, fmt.Errorf("sample %d timestamp is off the analysis cadence", index)
		}
		if err := validateSampleIdentities(sample, index); err != nil {
			return 0, err
		}
	}
	return int(slotCount), nil
}

func validateSampleIdentities(sample *Sample, sampleIndex int) error {
	if err := validateControllerIdentities(sample.Controllers, sampleIndex); err != nil {
		return err
	}
	if err := validateContainerIdentities(sample.Containers, sampleIndex); err != nil {
		return err
	}
	if err := validateContainerDeclarations(sample, sampleIndex); err != nil {
		return err
	}
	if err := validateNodeIdentities(sample.Nodes, sampleIndex); err != nil {
		return err
	}
	return validatePodRequestIdentities(sample.PodSchedulerRequests, sampleIndex)
}

//nolint:cyclop // Controller identity validation keeps duplicate and quantity failures contextual.
func validateControllerIdentities(observations []ControllerObservation, sampleIndex int) error {
	controllers := make(map[WorkloadRef]struct{}, len(observations))
	for index := range observations {
		controller := &observations[index]
		if err := validateWorkload(controller.Workload); err != nil {
			return fmt.Errorf("sample %d controller %d: %w", sampleIndex, index, err)
		}
		if _, duplicate := controllers[controller.Workload]; duplicate {
			return fmt.Errorf("sample %d has duplicate controller identity %s", sampleIndex, workloadText(controller.Workload))
		}
		controllers[controller.Workload] = struct{}{}
		if strings.TrimSpace(controller.TemplateDigest) == "" {
			return fmt.Errorf("sample %d controller %s has empty template digest", sampleIndex, workloadText(controller.Workload))
		}
		if controller.Desired < 0 || controller.Ready < 0 {
			return fmt.Errorf("sample %d controller %s has negative replica count", sampleIndex, workloadText(controller.Workload))
		}
		declared := make(map[string]struct{}, len(controller.Containers))
		for _, container := range controller.Containers {
			identity := container.Name + "\x00" + container.Type
			if container.Name == "" || container.Type == "" {
				return fmt.Errorf("sample %d controller %s has empty declared container identity", sampleIndex, workloadText(controller.Workload))
			}
			if _, duplicate := declared[identity]; duplicate {
				return fmt.Errorf("sample %d controller %s has duplicate declared container %s/%s", sampleIndex, workloadText(controller.Workload), container.Name, container.Type)
			}
			declared[identity] = struct{}{}
			if err := validateQuantities(container.Requests, "declared requests"); err != nil {
				return fmt.Errorf("sample %d controller %s: %w", sampleIndex, workloadText(controller.Workload), err)
			}
			if err := validateQuantities(container.Limits, "declared limits"); err != nil {
				return fmt.Errorf("sample %d controller %s: %w", sampleIndex, workloadText(controller.Workload), err)
			}
		}
	}
	return nil
}

func validateContainerIdentities(observations []ContainerObservation, sampleIndex int) error {
	containers := make(map[observationIdentity]struct{}, len(observations))
	for index := range observations {
		container := &observations[index]
		identity := observationIdentity{container.Workload, container.ReplicaKey, container.ContainerName, container.ContainerType}
		if _, duplicate := containers[identity]; duplicate {
			return fmt.Errorf("sample %d has duplicate container identity %s/%s", sampleIndex, workloadText(container.Workload), container.ContainerName)
		}
		containers[identity] = struct{}{}
		if err := validateWorkload(container.Workload); err != nil {
			return fmt.Errorf("sample %d container %d: %w", sampleIndex, index, err)
		}
		if container.ContainerName == "" || container.ContainerType == "" {
			return fmt.Errorf("sample %d container %d has empty identity", sampleIndex, index)
		}
		if container.RestartCount < 0 {
			return fmt.Errorf("sample %d container %d has negative restart count", sampleIndex, index)
		}
		if err := validateQuantities(container.Usage, "container usage"); err != nil {
			return fmt.Errorf("sample %d container %d: %w", sampleIndex, index, err)
		}
		if err := validateQuantities(container.Requests, "container requests"); err != nil {
			return fmt.Errorf("sample %d container %d: %w", sampleIndex, index, err)
		}
		if err := validateQuantities(container.Limits, "container limits"); err != nil {
			return fmt.Errorf("sample %d container %d: %w", sampleIndex, index, err)
		}
	}
	return nil
}

func validateContainerDeclarations(sample *Sample, sampleIndex int) error {
	controllers := make(map[WorkloadRef]*ControllerObservation, len(sample.Controllers))
	for index := range sample.Controllers {
		controller := &sample.Controllers[index]
		controllers[controller.Workload] = controller
	}
	for index := range sample.Containers {
		observation := &sample.Containers[index]
		if strings.TrimSpace(observation.TemplateDigest) == "" {
			return fmt.Errorf("sample %d container %d has empty template digest", sampleIndex, index)
		}
		controller, found := controllers[observation.Workload]
		if !found {
			return fmt.Errorf("sample %d container %d has no direct controller observation", sampleIndex, index)
		}
		// A Deployment rollout can retain live Pods from an older template.
		// Their actual usage and placement remain capacity evidence, but their
		// declarations and usage must never enter the current template cohort.
		if observation.TemplateDigest != controller.TemplateDigest {
			continue
		}
		declaration, found := findDeclaration(controller.Containers, observation.ContainerName, observation.ContainerType)
		if !found {
			return fmt.Errorf("sample %d container %d has no matching direct controller declaration", sampleIndex, index)
		}
		if !quantityEqual(observation.Requests, declaration.Requests) {
			return fmt.Errorf("sample %d container %d requests do not match direct controller declaration", sampleIndex, index)
		}
		if !quantityEqual(observation.Limits, declaration.Limits) {
			return fmt.Errorf("sample %d container %d limits do not match direct controller declaration", sampleIndex, index)
		}
	}
	return nil
}

func validateNodeIdentities(observations []NodeObservation, sampleIndex int) error {
	nodes := make(map[string]struct{}, len(observations))
	for index := range observations {
		node := &observations[index]
		if node.Name == "" {
			return fmt.Errorf("sample %d node %d has empty name", sampleIndex, index)
		}
		if _, duplicate := nodes[node.Name]; duplicate {
			return fmt.Errorf("sample %d has duplicate node identity %q", sampleIndex, node.Name)
		}
		nodes[node.Name] = struct{}{}
		if err := validateQuantities(node.Allocatable, "node allocatable"); err != nil {
			return fmt.Errorf("sample %d node %q: %w", sampleIndex, node.Name, err)
		}
	}
	return nil
}

func validatePodRequestIdentities(observations []PodSchedulerRequest, sampleIndex int) error {
	pods := make(map[string]struct{}, len(observations))
	for index := range observations {
		pod := &observations[index]
		if _, duplicate := pods[pod.ReplicaKey]; duplicate {
			return fmt.Errorf("sample %d has duplicate Pod scheduler request for replica %s", sampleIndex, pod.ReplicaKey)
		}
		pods[pod.ReplicaKey] = struct{}{}
		if err := validateWorkload(pod.Workload); err != nil {
			return fmt.Errorf("sample %d Pod scheduler request %d: %w", sampleIndex, index, err)
		}
		if err := validateQuantities(pod.Effective, "effective Pod request"); err != nil {
			return fmt.Errorf("sample %d Pod scheduler request %d: %w", sampleIndex, index, err)
		}
	}
	return nil
}

func validateWorkload(workload WorkloadRef) error {
	if workload.Namespace == "" || workload.ControllerKind == "" || workload.ControllerName == "" {
		return errors.New("workload identity contains an empty field")
	}
	return nil
}

func validateQuantities(quantity Quantity, description string) error {
	if quantity.MilliCPU != nil && *quantity.MilliCPU < 0 {
		return fmt.Errorf("%s has negative CPU", description)
	}
	if quantity.MemoryBytes != nil && *quantity.MemoryBytes < 0 {
		return fmt.Errorf("%s has negative memory", description)
	}
	return nil
}

func currentContainerSeries(controllers []ControllerObservation) ([]containerSeries, error) {
	result := make([]containerSeries, 0)
	for index := range controllers {
		controller := &controllers[index]
		for declarationIndex := range controller.Containers {
			declaration := &controller.Containers[declarationIndex]
			result = append(result, containerSeries{
				key: PolicyKey{
					Namespace: controller.Workload.Namespace, ControllerKind: controller.Workload.ControllerKind,
					ControllerName: controller.Workload.ControllerName, ContainerName: declaration.Name, ContainerType: declaration.Type,
				},
				declaration: cloneDeclaredContainer(*declaration),
				state:       controllerState{digest: controller.TemplateDigest, desired: controller.Desired},
				workload:    controller.Workload,
			})
		}
	}
	sort.Slice(result, func(i, j int) bool { return policyKeyText(result[i].key) < policyKeyText(result[j].key) })
	for index := 1; index < len(result); index++ {
		if result[index].key == result[index-1].key {
			return nil, fmt.Errorf("latest controllers duplicate policy key %s", policyKeyText(result[index].key))
		}
	}
	return result, nil
}

type analysisWarnings struct {
	values []string
	err    error
}

//nolint:cyclop,funlen,gocognit,gocyclo // Cohort selection keeps each evidence and censoring gate visible.
func analyzeContainer(samples []Sample, opts AnalysisOptions, expectedSlots int, current *containerSeries) (ContainerAnalysis, analysisWarnings) {
	result := ContainerAnalysis{
		Key: current.key, TemplateDigest: current.state.digest, DesiredReplicas: current.state.desired,
		ExpectedSlots:   expectedSlots,
		CurrentRequests: cloneQuantity(current.declaration.Requests), CurrentLimits: cloneQuantity(current.declaration.Limits),
	}

	cohortStart := len(samples) - 1
	for cohortStart > 0 {
		controller, found := findController(samples[cohortStart-1].Controllers, current.workload)
		if !found || controller.TemplateDigest != current.state.digest || controller.Desired != current.state.desired {
			break
		}
		cohortStart--
	}
	result.WindowStart = samples[cohortStart].ObservedAt
	result.WindowEnd = samples[len(samples)-1].ObservedAt

	cpuValues := make([]int64, 0, len(samples)-cohortStart)
	memoryValues := make([]int64, 0, len(samples)-cohortStart)
	reasons := make(map[string]struct{})
	restartPrevious := make(map[string]int32)
	var restartDelta int64
	for sampleIndex := cohortStart; sampleIndex < len(samples); sampleIndex++ {
		sample := &samples[sampleIndex]
		controller, found := findController(sample.Controllers, current.workload)
		if !found || controller.TemplateDigest != current.state.digest || controller.Desired != current.state.desired {
			return ContainerAnalysis{}, analysisWarnings{err: fmt.Errorf("container cohort %s is internally inconsistent", policyKeyText(current.key))}
		}
		declaration, found := findDeclaration(controller.Containers, current.key.ContainerName, current.key.ContainerType)
		if !found {
			return ContainerAnalysis{}, analysisWarnings{err: fmt.Errorf("container cohort %s is missing its direct declaration", policyKeyText(current.key))}
		}
		if !quantityEqual(declaration.Requests, current.declaration.Requests) || !quantityEqual(declaration.Limits, current.declaration.Limits) {
			return ContainerAnalysis{}, analysisWarnings{err: fmt.Errorf("container cohort %s changes declarations without a template digest change", policyKeyText(current.key))}
		}

		var cpuMax, memoryMax int64
		readyCandidates, cpuCandidates, memoryCandidates := 0, 0, 0
		cpuCensored := current.declaration.Limits.MilliCPU != nil
		for containerIndex := range sample.Containers {
			container := &sample.Containers[containerIndex]
			if !matchesContainer(container, current) || container.TemplateDigest != current.state.digest {
				continue
			}
			previous, seen := restartPrevious[container.ReplicaKey]
			if seen && container.RestartCount > previous {
				increment := int64(container.RestartCount) - int64(previous)
				var restartErr error
				restartDelta, restartErr = checkedAdd(restartDelta, increment)
				if restartErr != nil || restartDelta > math.MaxInt32 {
					return ContainerAnalysis{}, analysisWarnings{err: fmt.Errorf("container cohort %s: restart delta overflows int32", policyKeyText(current.key))}
				}
			}
			// A decrease is a counter reset. The new value becomes the next
			// baseline and contributes no within-window restart by itself.
			restartPrevious[container.ReplicaKey] = container.RestartCount
			if container.LastReason != "" {
				reasons[boundedContainerReason(container.LastReason)] = struct{}{}
			}
			if !container.Ready {
				continue
			}
			readyCandidates++
			if container.Usage.MilliCPU != nil {
				if cpuCandidates == 0 || *container.Usage.MilliCPU > cpuMax {
					cpuMax = *container.Usage.MilliCPU
				}
				cpuCandidates++
			}
			if container.Usage.MemoryBytes != nil {
				if memoryCandidates == 0 || *container.Usage.MemoryBytes > memoryMax {
					memoryMax = *container.Usage.MemoryBytes
				}
				memoryCandidates++
			}
		}
		replicasComplete := controller.Ready == controller.Desired && readyCandidates == int(controller.Desired)
		cpuValid := replicasComplete && readyCandidates > 0 && cpuCandidates == readyCandidates
		memoryValid := replicasComplete && readyCandidates > 0 && memoryCandidates == readyCandidates
		if cpuValid {
			cpuValues = append(cpuValues, cpuMax)
			if !cpuCensored {
				result.CPUUncensoredSlots++
			}
		}
		if memoryValid {
			memoryValues = append(memoryValues, memoryMax)
		}
	}

	result.CPUValidSlots = len(cpuValues)
	result.MemoryValidSlots = len(memoryValues)
	if len(cpuValues) > 0 {
		percentile, percentileErr := nearestRank(cpuValues, 95)
		if percentileErr != nil {
			return ContainerAnalysis{}, analysisWarnings{err: percentileErr}
		}
		result.P95MilliCPU = percentile
		result.PeakMilliCPU = slices.Max(cpuValues)
	}
	if len(memoryValues) > 0 {
		percentile, percentileErr := nearestRank(memoryValues, 99)
		if percentileErr != nil {
			return ContainerAnalysis{}, analysisWarnings{err: percentileErr}
		}
		result.P99MemoryBytes = percentile
		result.PeakMemoryBytes = slices.Max(memoryValues)
	}
	result.RestartDelta = int32(restartDelta)
	for reason := range reasons {
		result.LastReasons = append(result.LastReasons, reason)
	}
	sort.Strings(result.LastReasons)

	minimumCoverage := coverageCeiling(expectedSlots)
	warnings := make([]string, 0, 4)
	if !result.WindowStart.Equal(opts.Start) || !result.WindowEnd.Equal(opts.End) {
		warnings = append(warnings, fmt.Sprintf("container cohort does not span analysis window: %s %s to %s, requested %s to %s", policyKeyText(current.key), result.WindowStart.Format(time.RFC3339), result.WindowEnd.Format(time.RFC3339), opts.Start.Format(time.RFC3339), opts.End.Format(time.RFC3339)))
	}
	if result.CPUValidSlots < minimumCoverage {
		warnings = append(warnings, fmt.Sprintf("container coverage below 90%%: %s cpu %d/%d", policyKeyText(current.key), result.CPUValidSlots, expectedSlots))
	}
	if result.MemoryValidSlots < minimumCoverage {
		warnings = append(warnings, fmt.Sprintf("container coverage below 90%%: %s memory %d/%d", policyKeyText(current.key), result.MemoryValidSlots, expectedSlots))
	}
	if result.CPUUncensoredSlots < minimumCoverage {
		warnings = append(warnings, fmt.Sprintf("container uncensored CPU coverage below 90%%: %s %d/%d", policyKeyText(current.key), result.CPUUncensoredSlots, expectedSlots))
	}
	return result, analysisWarnings{values: warnings}
}

func coverageCeiling(expected int) int {
	quotient, remainder := expected/10, expected%10
	return quotient*9 + (remainder*9+9)/10
}

func nearestRank(values []int64, percentile int) (int64, error) {
	if len(values) == 0 {
		return 0, errors.New("nearest-rank percentile requires values")
	}
	if percentile <= 0 || percentile > 100 {
		return 0, errors.New("nearest-rank percentile must be in [1,100]")
	}
	ordered := slices.Clone(values)
	slices.Sort(ordered)
	// ceil(percentile*n/100)-1 without floating point or multiplication overflow.
	quotient, remainder := len(ordered)/100, len(ordered)%100
	rank := percentile*quotient + (percentile*remainder+99)/100
	return ordered[rank-1], nil
}

//nolint:cyclop,funlen,gocognit,gocyclo // Node and pool gates intentionally share one timestamp pass to prevent semantic drift.
func analyzeCapacity(samples []Sample, expectedSlots int) (CapacityAnalysis, []string, error) {
	warnings := make(map[string]struct{})
	schedulerPlacement, err := schedulerRequestPlacements(samples)
	if err != nil {
		return CapacityAnalysis{}, nil, err
	}
	for _, warning := range schedulerPlacement.warnings {
		warnings[warning] = struct{}{}
	}
	nodeNames := make(map[string]struct{})
	poolByNode := make(map[string]string)
	blockedNodes := make(map[string]struct{})
	recordPool := func(nodeName, pool string) {
		nodeNames[nodeName] = struct{}{}
		if pool == "" {
			blockedNodes[nodeName] = struct{}{}
			warnings["node pool mapping missing for "+nodeName] = struct{}{}
			return
		}
		if previous, found := poolByNode[nodeName]; found && previous != pool {
			blockedNodes[nodeName] = struct{}{}
			warnings[fmt.Sprintf("node pool mapping conflicts for %s: %s and %s", nodeName, previous, pool)] = struct{}{}
			return
		}
		poolByNode[nodeName] = pool
	}
	for sampleIndex := range samples {
		sample := &samples[sampleIndex]
		for nodeIndex := range sample.Nodes {
			node := &sample.Nodes[nodeIndex]
			recordPool(node.Name, node.Pool)
		}
		for containerIndex := range sample.Containers {
			container := &sample.Containers[containerIndex]
			if container.NodeName == "" {
				continue
			}
			recordPool(container.NodeName, container.NodePool)
		}
	}

	nodes := make([]string, 0, len(nodeNames))
	for name := range nodeNames {
		nodes = append(nodes, name)
	}
	sort.Strings(nodes)
	pools := make(map[string][]string)
	if len(blockedNodes) > 0 {
		warnings["all pool analysis blocked by incomplete or unstable node pool mapping"] = struct{}{}
	}
	if schedulerPlacement.blocked {
		warnings["all pool analysis blocked by incomplete scheduler request placement"] = struct{}{}
	}
	if len(blockedNodes) == 0 && !schedulerPlacement.blocked {
		for _, node := range nodes {
			pool := poolByNode[node]
			pools[pool] = append(pools[pool], node)
		}
	}

	nodeAccumulators := make(map[string]*capacityAccumulator, len(nodes))
	for _, node := range nodes {
		nodeAccumulators[node] = &capacityAccumulator{}
	}
	poolAccumulators := make(map[string]*capacityAccumulator, len(pools))
	for pool := range pools {
		poolAccumulators[pool] = &capacityAccumulator{}
	}

	for sampleIndex := range samples {
		sample := &samples[sampleIndex]
		nodeObservations := make(map[string]NodeObservation, len(sample.Nodes))
		for _, node := range sample.Nodes {
			nodeObservations[node.Name] = node
		}
		usageByNode, usageErr := capacityUsageByNode(sample)
		if usageErr != nil {
			return CapacityAnalysis{}, nil, fmt.Errorf("sample %d: %w", sampleIndex, usageErr)
		}
		for _, nodeName := range nodes {
			observation, found := nodeObservations[nodeName]
			point, valid := capacityPoint(nodeName, observation, found, usageByNode[nodeName], warnings)
			if valid {
				accumulator := nodeAccumulators[nodeName]
				accumulator.cpuRatios = append(accumulator.cpuRatios, ratioFraction{point.cpu, *observation.Allocatable.MilliCPU})
				accumulator.memoryRatios = append(accumulator.memoryRatios, ratioFraction{point.memory, *observation.Allocatable.MemoryBytes})
			}
		}

		for pool, poolNodes := range pools {
			var usageCPU, usageMemory, allocCPU, allocMemory int64
			valid := true
			for _, nodeName := range poolNodes {
				observation, found := nodeObservations[nodeName]
				point, nodeValid := capacityPoint(nodeName, observation, found, usageByNode[nodeName], warnings)
				if !nodeValid {
					valid = false
					break
				}
				if usageCPU, err = checkedAdd(usageCPU, point.cpu); err != nil {
					return CapacityAnalysis{}, nil, fmt.Errorf("sample %d pool %s CPU usage overflow", sampleIndex, pool)
				}
				if usageMemory, err = checkedAdd(usageMemory, point.memory); err != nil {
					return CapacityAnalysis{}, nil, fmt.Errorf("sample %d pool %s memory usage overflow", sampleIndex, pool)
				}
				if allocCPU, err = checkedAdd(allocCPU, *observation.Allocatable.MilliCPU); err != nil {
					return CapacityAnalysis{}, nil, fmt.Errorf("sample %d pool %s CPU allocatable overflow", sampleIndex, pool)
				}
				if allocMemory, err = checkedAdd(allocMemory, *observation.Allocatable.MemoryBytes); err != nil {
					return CapacityAnalysis{}, nil, fmt.Errorf("sample %d pool %s memory allocatable overflow", sampleIndex, pool)
				}
			}
			if valid && allocCPU > 0 && allocMemory > 0 {
				accumulator := poolAccumulators[pool]
				accumulator.cpuRatios = append(accumulator.cpuRatios, ratioFraction{usageCPU, allocCPU})
				accumulator.memoryRatios = append(accumulator.memoryRatios, ratioFraction{usageMemory, allocMemory})
			}
		}
	}

	for _, request := range samples[len(samples)-1].PodSchedulerRequests {
		nodeName := schedulerPlacement.latest[request.ReplicaKey]
		if nodeName == "" {
			continue
		}
		accumulator := nodeAccumulators[nodeName]
		if accumulator == nil {
			continue
		}
		if request.Effective.MilliCPU != nil {
			accumulator.requestedCPU, err = checkedAdd(accumulator.requestedCPU, *request.Effective.MilliCPU)
			if err != nil {
				return CapacityAnalysis{}, nil, fmt.Errorf("node %s effective requested CPU overflow", nodeName)
			}
		}
		if request.Effective.MemoryBytes != nil {
			accumulator.requestedMem, err = checkedAdd(accumulator.requestedMem, *request.Effective.MemoryBytes)
			if err != nil {
				return CapacityAnalysis{}, nil, fmt.Errorf("node %s effective requested memory overflow", nodeName)
			}
		}
		if _, blocked := blockedNodes[nodeName]; blocked {
			continue
		}
		poolAccumulator := poolAccumulators[poolByNode[nodeName]]
		if poolAccumulator == nil {
			continue
		}
		if request.Effective.MilliCPU != nil {
			poolAccumulator.requestedCPU, err = checkedAdd(poolAccumulator.requestedCPU, *request.Effective.MilliCPU)
			if err != nil {
				return CapacityAnalysis{}, nil, fmt.Errorf("pool %s effective requested CPU overflow", poolByNode[nodeName])
			}
		}
		if request.Effective.MemoryBytes != nil {
			poolAccumulator.requestedMem, err = checkedAdd(poolAccumulator.requestedMem, *request.Effective.MemoryBytes)
			if err != nil {
				return CapacityAnalysis{}, nil, fmt.Errorf("pool %s effective requested memory overflow", poolByNode[nodeName])
			}
		}
	}

	result := CapacityAnalysis{}
	for _, node := range nodes {
		accumulator := nodeAccumulators[node]
		series := capacitySeries(node, poolByNode[node], expectedSlots, accumulator)
		if _, blocked := blockedNodes[node]; blocked {
			series.Pool = ""
		}
		result.Nodes = append(result.Nodes, series)
	}
	poolNames := make([]string, 0, len(pools))
	for pool := range pools {
		poolNames = append(poolNames, pool)
	}
	sort.Strings(poolNames)
	for _, pool := range poolNames {
		result.Pools = append(result.Pools, capacitySeries(pool, pool, expectedSlots, poolAccumulators[pool]))
	}

	resultWarnings := make([]string, 0, len(warnings))
	for warning := range warnings {
		resultWarnings = append(resultWarnings, warning)
	}
	sort.Strings(resultWarnings)
	return result, resultWarnings, nil
}

//nolint:cyclop // Actual usage keeps both resource dimensions and init lifecycle gates explicit.
func capacityUsageByNode(sample *Sample) (map[string]ratioPoint, error) {
	usage := make(map[string]ratioPoint)
	invalid := make(map[string]bool)
	for index := range sample.Containers {
		container := &sample.Containers[index]
		if container.NodeName == "" {
			continue
		}
		// The collector emits a classic init observation without usage after
		// that init has completed. It is no longer concurrent with the live Pod
		// workload and must not be counted or treated as missing evidence.
		if container.ContainerType == "init" && container.Usage.MilliCPU == nil && container.Usage.MemoryBytes == nil {
			continue
		}
		if container.Usage.MilliCPU == nil || container.Usage.MemoryBytes == nil {
			invalid[container.NodeName] = true
			continue
		}
		point := usage[container.NodeName]
		var err error
		point.cpu, err = checkedAdd(point.cpu, *container.Usage.MilliCPU)
		if err != nil {
			return nil, fmt.Errorf("node %s CPU usage overflow", container.NodeName)
		}
		point.memory, err = checkedAdd(point.memory, *container.Usage.MemoryBytes)
		if err != nil {
			return nil, fmt.Errorf("node %s memory usage overflow", container.NodeName)
		}
		usage[container.NodeName] = point
	}
	for node := range invalid {
		delete(usage, node)
		usage[node] = ratioPoint{cpu: -1, memory: -1}
	}
	return usage, nil
}

func capacityPoint(nodeName string, node NodeObservation, found bool, usage ratioPoint, warnings map[string]struct{}) (ratioPoint, bool) {
	if !found {
		warnings["node observation missing for "+nodeName] = struct{}{}
		return ratioPoint{}, false
	}
	if !node.Ready {
		warnings["node not Ready for capacity analysis: "+nodeName] = struct{}{}
		return ratioPoint{}, false
	}
	if node.Allocatable.MilliCPU == nil || node.Allocatable.MemoryBytes == nil || *node.Allocatable.MilliCPU <= 0 || *node.Allocatable.MemoryBytes <= 0 {
		warnings["node allocatable missing or zero for "+nodeName] = struct{}{}
		return ratioPoint{}, false
	}
	if usage.cpu < 0 || usage.memory < 0 {
		warnings["required container metrics missing for node "+nodeName] = struct{}{}
		return ratioPoint{}, false
	}
	return usage, true
}

func schedulerRequestPlacements(samples []Sample) (schedulerPlacementAnalysis, error) {
	warningSet := make(map[string]struct{})
	latest := make(map[string]string)
	blocked := false
	for sampleIndex := range samples {
		placement, err := podPlacement(&samples[sampleIndex])
		if err != nil {
			return schedulerPlacementAnalysis{}, fmt.Errorf("sample %d: %w", sampleIndex, err)
		}
		for _, warning := range placement.warnings {
			warningSet[warning] = struct{}{}
			blocked = true
		}
		if sampleIndex == len(samples)-1 {
			latest = placement.nodes
		}
	}
	warnings := make([]string, 0, len(warningSet))
	for warning := range warningSet {
		warnings = append(warnings, warning)
	}
	sort.Strings(warnings)
	return schedulerPlacementAnalysis{latest: latest, warnings: warnings, blocked: blocked}, nil
}

func podPlacement(sample *Sample) (podPlacementAnalysis, error) {
	placement := make(map[string]string, len(sample.PodSchedulerRequests))
	warnings := make([]string, 0)
	requests := make(map[string]WorkloadRef, len(sample.PodSchedulerRequests))
	for requestIndex := range sample.PodSchedulerRequests {
		request := &sample.PodSchedulerRequests[requestIndex]
		requests[request.ReplicaKey] = request.Workload
		join, err := joinSchedulerRequest(request, sample.Containers)
		if err != nil {
			return podPlacementAnalysis{}, err
		}
		if join.unplaced {
			warnings = append(warnings, fmt.Sprintf("scheduler request placement missing: %s %s", workloadText(request.Workload), request.ReplicaKey))
			continue
		}
		placement[request.ReplicaKey] = join.nodeName
	}
	observed := make(map[string]WorkloadRef)
	missingRequests := make(map[string]WorkloadRef)
	for index := range sample.Containers {
		container := &sample.Containers[index]
		if previous, found := observed[container.ReplicaKey]; found && previous != container.Workload {
			return podPlacementAnalysis{}, fmt.Errorf("replica %s has conflicting observed workloads", container.ReplicaKey)
		}
		observed[container.ReplicaKey] = container.Workload
		if _, found := requests[container.ReplicaKey]; !found {
			missingRequests[container.ReplicaKey] = container.Workload
		}
	}
	for replicaKey, workload := range missingRequests {
		warnings = append(warnings, fmt.Sprintf("scheduler request missing for observed Pod: %s %s", workloadText(workload), replicaKey))
	}
	sort.Strings(warnings)
	return podPlacementAnalysis{nodes: placement, warnings: warnings}, nil
}

func joinSchedulerRequest(request *PodSchedulerRequest, containers []ContainerObservation) (schedulerRequestJoin, error) {
	if request.Namespace != request.Workload.Namespace {
		return schedulerRequestJoin{}, fmt.Errorf("scheduler request %s namespace does not match workload", request.ReplicaKey)
	}
	observed, partiallyUnplaced := false, false
	nodeName := ""
	for index := range containers {
		container := &containers[index]
		if container.ReplicaKey != request.ReplicaKey {
			continue
		}
		observed = true
		if container.Workload != request.Workload {
			return schedulerRequestJoin{}, fmt.Errorf("scheduler request %s workload does not match container observation", request.ReplicaKey)
		}
		if container.NodeName == "" {
			partiallyUnplaced = true
			continue
		}
		if nodeName != "" && nodeName != container.NodeName {
			return schedulerRequestJoin{}, fmt.Errorf("replica %s has conflicting node placement", request.ReplicaKey)
		}
		nodeName = container.NodeName
	}
	return schedulerRequestJoin{nodeName: nodeName, unplaced: !observed || partiallyUnplaced || nodeName == ""}, nil
}

func capacitySeries(name, pool string, expectedSlots int, accumulator *capacityAccumulator) CapacitySeries {
	result := CapacitySeries{
		Name: name, Pool: pool, ExpectedSlots: expectedSlots, ValidSlots: len(accumulator.cpuRatios),
		EffectiveRequestedCPU: accumulator.requestedCPU, EffectiveRequestedMemory: accumulator.requestedMem,
	}
	if len(accumulator.cpuRatios) > 0 {
		result.P95CPUToAllocatable = nearestRankRatio(accumulator.cpuRatios, 95)
		result.P99MemoryToAllocatable = nearestRankRatio(accumulator.memoryRatios, 99)
	}
	return result
}

func nearestRankRatio(values []ratioFraction, percentile int) float64 {
	ordered := slices.Clone(values)
	sort.SliceStable(ordered, func(i, j int) bool {
		// big.Int keeps comparison exact even when cross-products exceed int64.
		left := new(big.Int).Mul(big.NewInt(ordered[i].numerator), big.NewInt(ordered[j].denominator))
		right := new(big.Int).Mul(big.NewInt(ordered[j].numerator), big.NewInt(ordered[i].denominator))
		return left.Cmp(right) < 0
	})
	quotient, remainder := len(ordered)/100, len(ordered)%100
	rank := percentile*quotient + (percentile*remainder+99)/100
	selected := ordered[rank-1]
	return float64(selected.numerator) / float64(selected.denominator)
}

func checkedAdd(left, right int64) (int64, error) {
	if right > 0 && left > math.MaxInt64-right {
		return 0, errors.New("integer overflow")
	}
	if right < 0 && left < math.MinInt64-right {
		return 0, errors.New("integer overflow")
	}
	return left + right, nil
}

func findController(controllers []ControllerObservation, workload WorkloadRef) (*ControllerObservation, bool) {
	for index := range controllers {
		if controllers[index].Workload == workload {
			return &controllers[index], true
		}
	}
	return nil, false
}

func findDeclaration(containers []DeclaredContainer, name, containerType string) (*DeclaredContainer, bool) {
	for index := range containers {
		if containers[index].Name == name && containers[index].Type == containerType {
			return &containers[index], true
		}
	}
	return nil, false
}

func matchesContainer(container *ContainerObservation, current *containerSeries) bool {
	return container.Workload == current.workload && container.ContainerName == current.key.ContainerName && container.ContainerType == current.key.ContainerType
}

func cloneControllers(controllers []ControllerObservation) []ControllerObservation {
	result := make([]ControllerObservation, len(controllers))
	for index := range controllers {
		controller := controllers[index]
		controller.Containers = make([]DeclaredContainer, len(controllers[index].Containers))
		for containerIndex := range controllers[index].Containers {
			controller.Containers[containerIndex] = cloneDeclaredContainer(controllers[index].Containers[containerIndex]) // #nosec G602 -- containerIndex ranges over the source slice, and the destination was made with its length.
		}
		sort.Slice(controller.Containers, func(i, j int) bool {
			return controller.Containers[i].Name+"\x00"+controller.Containers[i].Type < controller.Containers[j].Name+"\x00"+controller.Containers[j].Type
		})
		controller.PodLevelRequests = cloneQuantity(controller.PodLevelRequests)
		controller.Overhead = cloneQuantity(controller.Overhead)
		controller.Scheduling.RequiredNodeTerms = cloneNodeTerms(controller.Scheduling.RequiredNodeTerms)
		controller.Scheduling.ReferencedTopologyKeys = slices.Clone(controller.Scheduling.ReferencedTopologyKeys)
		controller.Scheduling.UnsupportedRequired = slices.Clone(controller.Scheduling.UnsupportedRequired)
		controller.Scheduling.SoftConstraintWarnings = slices.Clone(controller.Scheduling.SoftConstraintWarnings)
		sort.Strings(controller.Scheduling.ReferencedTopologyKeys)
		sort.Strings(controller.Scheduling.UnsupportedRequired)
		sort.Strings(controller.Scheduling.SoftConstraintWarnings)
		result[index] = controller
	}
	sort.Slice(result, func(i, j int) bool { return workloadText(result[i].Workload) < workloadText(result[j].Workload) })
	return result
}

func cloneNodeTerms(terms [][]NodeRequirement) [][]NodeRequirement {
	result := make([][]NodeRequirement, len(terms))
	for termIndex := range terms {
		result[termIndex] = make([]NodeRequirement, len(terms[termIndex]))
		for requirementIndex := range terms[termIndex] {
			requirement := terms[termIndex][requirementIndex]
			requirement.Values = slices.Clone(requirement.Values)
			result[termIndex][requirementIndex] = requirement
		}
	}
	return result
}

func cloneDeclaredContainer(container DeclaredContainer) DeclaredContainer {
	container.Requests = cloneQuantity(container.Requests)
	container.Limits = cloneQuantity(container.Limits)
	return container
}

func cloneQuantity(quantity Quantity) Quantity {
	result := Quantity{}
	if quantity.MilliCPU != nil {
		value := *quantity.MilliCPU
		result.MilliCPU = &value
	}
	if quantity.MemoryBytes != nil {
		value := *quantity.MemoryBytes
		result.MemoryBytes = &value
	}
	return result
}

func quantityEqual(left, right Quantity) bool {
	return optionalInt64Equal(left.MilliCPU, right.MilliCPU) && optionalInt64Equal(left.MemoryBytes, right.MemoryBytes)
}

func optionalInt64Equal(left, right *int64) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func workloadText(workload WorkloadRef) string {
	return strings.Join([]string{workload.Namespace, workload.ControllerKind, workload.ControllerName}, "/")
}

//nolint:gocritic // PolicyKey is the exact public identity value, not mutable state.
func policyKeyText(key PolicyKey) string {
	return strings.Join([]string{key.Namespace, key.ControllerKind, key.ControllerName, key.ContainerName, key.ContainerType}, "/")
}
