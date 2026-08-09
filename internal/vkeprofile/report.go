package vkeprofile

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
)

const reportMiB int64 = 1024 * 1024

// Inventory is a privacy-safe, normalized view of the latest controller
// templates, fallback Pod owners, scheduler-effective requests, and nodes.
// It deliberately contains no raw Kubernetes objects.
type Inventory struct {
	Controllers          []InventoryController
	PodSchedulerRequests []PodSchedulerRequest
	Nodes                []NodeObservation
	OwnerWarnings        []string
}

type InventoryController struct {
	Workload         WorkloadRef
	TemplateDigest   string
	Desired          int32
	Ready            int32
	Containers       []DeclaredContainer
	PodLevelRequests Quantity
	Overhead         Quantity
	Scheduling       SchedulingProjection
	ShortLived       bool
	Source           string
	OwnerWarnings    []string
}

// Provenance records the values needed to reproduce and audit one report. Raw
// paths and credentials are intentionally not represented by this type.
type Provenance struct {
	ClusterUID            string
	Interval              time.Duration
	Start                 time.Time
	End                   time.Time
	SampleCount           int
	ExpectedSamples       int
	MinimumCPUCoverage    int
	MinimumMemoryCoverage int
	RawEvidenceSHA256     string
	PolicySHA256          string
}

// FitPlacement, FitNode, FitScenario, and FitResult form the stable output seam
// for the scheduler-fit projection implemented in the next phase.
type FitPlacement struct {
	Workload  WorkloadRef
	Replica   int32
	Node      string
	Effective Quantity
}

type FitNode struct {
	Name        string
	Pool        string
	Allocatable Quantity
	Requested   Quantity
	Free        Quantity
}

type FitScenario struct {
	SurvivingCoreNodes []string
	RemovedCoreNodes   []string
	Nodes              []FitNode
	Placements         []FitPlacement
	BlockedReasons     []string
}

type FitResult struct {
	Status         string
	Scenarios      []FitScenario
	BlockedReasons []string
}

// BuildInventory constructs the sorted union of direct controller templates
// and workload identities observed only through Pods. The input is never
// mutated and raw Pod identities are not retained.
//
//nolint:cyclop,funlen,gocognit,gocritic,gocyclo // The by-value builder keeps its immutable input API and audits the union in one pass.
func BuildInventory(sample Sample) (Inventory, error) {
	controllers := make(map[WorkloadRef]InventoryController, len(sample.Controllers))
	type replicaState struct {
		ready bool
		seen  bool
	}
	synthesizedReplicas := make(map[WorkloadRef]map[string]replicaState)
	for index := range sample.Controllers {
		controller := sample.Controllers[index]
		if err := validateWorkload(controller.Workload); err != nil {
			return Inventory{}, fmt.Errorf("inventory controller %d: %w", index, err)
		}
		if _, duplicate := controllers[controller.Workload]; duplicate {
			return Inventory{}, fmt.Errorf("inventory has duplicate controller %s", workloadText(controller.Workload))
		}
		controllers[controller.Workload] = inventoryControllerFromDirect(&controller)
	}

	for index := range sample.Containers {
		observation := sample.Containers[index]
		if err := validateWorkload(observation.Workload); err != nil {
			return Inventory{}, fmt.Errorf("inventory container %d: %w", index, err)
		}
		if err := validateReplicaKey(observation.ReplicaKey); err != nil {
			return Inventory{}, fmt.Errorf("inventory container %d: %w", index, err)
		}
		if observation.ContainerName == "" || !isReportContainerType(observation.ContainerType) || !isCanonicalEvidenceDigest(observation.TemplateDigest) {
			return Inventory{}, fmt.Errorf("inventory container %d has invalid identity or template digest", index)
		}
		if err := validateQuantities(observation.Requests, "inventory observed requests"); err != nil {
			return Inventory{}, fmt.Errorf("inventory container %d: %w", index, err)
		}
		if err := validateQuantities(observation.Limits, "inventory observed limits"); err != nil {
			return Inventory{}, fmt.Errorf("inventory container %d: %w", index, err)
		}
		if _, direct := controllers[observation.Workload]; direct {
			continue
		}
		controller := controllers[observation.Workload]
		if controller.Source == "" {
			shortLived := observation.Workload.ControllerKind == "Job" || observation.Workload.ControllerKind == "CronJob"
			controller = InventoryController{
				Workload: observation.Workload, TemplateDigest: observation.TemplateDigest,
				Source: "pod-synthesized", ShortLived: shortLived,
			}
		} else if controller.TemplateDigest != observation.TemplateDigest {
			return Inventory{}, fmt.Errorf("inventory synthesized controller %s has mixed template digests", workloadText(observation.Workload))
		}
		replicas := synthesizedReplicas[observation.Workload]
		if replicas == nil {
			replicas = make(map[string]replicaState)
			synthesizedReplicas[observation.Workload] = replicas
		}
		state := replicas[observation.ReplicaKey]
		if !state.seen {
			state = replicaState{ready: observation.Ready, seen: true}
		} else {
			state.ready = state.ready && observation.Ready
		}
		replicas[observation.ReplicaKey] = state
		declaration := DeclaredContainer{Name: observation.ContainerName, Type: observation.ContainerType, Requests: cloneQuantity(observation.Requests), Limits: cloneQuantity(observation.Limits)}
		var err error
		controller.Containers, err = mergeDeclaration(controller.Containers, declaration)
		if err != nil {
			return Inventory{}, fmt.Errorf("inventory synthesized controller %s: %w", workloadText(observation.Workload), err)
		}
		controllers[observation.Workload] = controller
	}
	for workload, replicas := range synthesizedReplicas {
		if len(replicas) > math.MaxInt32 {
			return Inventory{}, fmt.Errorf("inventory synthesized controller %s has too many replicas", workloadText(workload))
		}
		controller := controllers[workload]
		controller.Desired = int32(len(replicas)) //nolint:gosec // The MaxInt32 guard above proves this conversion safe.
		for _, replica := range replicas {
			controller.Ready += boolInt32(replica.ready)
		}
		controllers[workload] = controller
	}

	result := Inventory{
		PodSchedulerRequests: clonePodSchedulerRequests(sample.PodSchedulerRequests),
		Nodes:                cloneNodeObservations(sample.Nodes),
	}
	for _, warning := range sample.WarningCodes {
		if strings.HasPrefix(warning, "owner_") {
			result.OwnerWarnings = append(result.OwnerWarnings, warning)
		}
	}
	result.OwnerWarnings = sortedUniqueReport(result.OwnerWarnings)
	// Map iteration necessarily copies the normalized value before sorting.
	//nolint:gocritic // The value is immediately moved into the result slice.
	for _, controller := range controllers {
		result.Controllers = append(result.Controllers, controller)
	}
	sortInventory(&result)
	if err := validateInventory(&result); err != nil {
		return Inventory{}, err
	}
	return result, nil
}

// RenderInventory writes a deterministic Markdown inventory without exposing
// raw Pod identities or arbitrary Kubernetes metadata.
//
//nolint:gocritic // The required public API accepts an immutable snapshot by value.
func RenderInventory(writer io.Writer, inventory Inventory) error {
	copyOfInventory := cloneInventory(&inventory)
	sortInventory(&copyOfInventory)
	if err := validateInventory(&copyOfInventory); err != nil {
		return err
	}
	var output strings.Builder
	output.WriteString("# VKE workload inventory\n\n")
	output.WriteString("## Controller templates\n\n")
	output.WriteString("| namespace | controller | source | desired/ready | container/type | current request/limit | pod-level request | overhead | template digest | scheduling | short-lived | owner warnings |\n")
	output.WriteString("|---|---|---|---:|---|---|---|---|---|---|---|---|\n")
	if len(copyOfInventory.Controllers) == 0 {
		output.WriteString("| n/a | n/a | n/a | 0/0 | n/a | n/a | n/a | n/a | n/a | n/a | n/a | n/a |\n")
	}
	for controllerIndex := range copyOfInventory.Controllers {
		controller := &copyOfInventory.Controllers[controllerIndex]
		if len(controller.Containers) == 0 {
			writeInventoryControllerRow(&output, controller, nil)
			continue
		}
		for index := range controller.Containers {
			writeInventoryControllerRow(&output, controller, &controller.Containers[index])
		}
	}
	output.WriteString("\n## Pod scheduler-effective requests\n\n")
	output.WriteString("| namespace | controller | effective request |\n|---|---|---|\n")
	if len(copyOfInventory.PodSchedulerRequests) == 0 {
		output.WriteString("| n/a | n/a | n/a |\n")
	}
	for _, request := range copyOfInventory.PodSchedulerRequests {
		writeTableRow(&output, []string{request.Namespace, workloadLabel(request.Workload), formatQuantity(request.Effective)})
	}
	output.WriteString("\n## Node capacities\n\n")
	output.WriteString("| node | pool | ready | allocatable |\n|---|---|---|---|\n")
	if len(copyOfInventory.Nodes) == 0 {
		output.WriteString("| n/a | n/a | false | n/a |\n")
	}
	for _, node := range copyOfInventory.Nodes {
		writeTableRow(&output, []string{node.Name, node.Pool, strconv.FormatBool(node.Ready), formatQuantity(node.Allocatable)})
	}
	output.WriteString("\nOwner-resolution warnings: ")
	output.WriteString(reportList(copyOfInventory.OwnerWarnings))
	output.WriteString("\n")
	return writeComplete(writer, output.String())
}

// RenderMarkdown writes the audited workload recommendation and scheduler-fit
// report. It rejects incomplete policy coverage and malformed provenance.
//
//nolint:gocritic // The required public API accepts immutable report inputs by value.
func RenderMarkdown(writer io.Writer, analysis Analysis, policy Policy, fit FitResult, provenance Provenance) error {
	if err := validateProvenance(&provenance); err != nil {
		return err
	}
	matched, err := matchReportEntries(&analysis, &policy, &provenance)
	if err != nil {
		return err
	}
	if err := validateMatchedCoverage(matched, &provenance); err != nil {
		return err
	}
	if err := validateCapacity(&analysis.Capacity, &provenance); err != nil {
		return err
	}
	fitCopy := cloneFitResult(fit)
	if err := validateAndSortFit(&fitCopy); err != nil {
		return err
	}
	controllers := cloneControllers(analysis.Controllers)
	sort.Slice(controllers, func(left, right int) bool {
		return workloadLess(controllers[left].Workload, controllers[right].Workload)
	})
	capacity := cloneAndSortCapacity(analysis.Capacity)
	warnings := sortedUniqueReport(analysis.Warnings)

	var output strings.Builder
	writeProvenance(&output, len(matched), &provenance)
	writeRecommendationMatrix(&output, matched)
	writeControllerTemplateInventory(&output, controllers)
	writeCapacityTables(&output, capacity)
	writeFitTables(&output, fitCopy)
	output.WriteString("\n## Analysis warnings\n\n")
	output.WriteString(reportList(warnings))
	output.WriteString("\n")
	if strings.Count(output.String(), "Raw evidence SHA-256: ") != 1 {
		return errors.New("report must contain exactly one raw evidence hash line")
	}
	return writeComplete(writer, output.String())
}

type reportMatch struct {
	analysis ContainerAnalysis
	policy   PolicyEntry
	decision Decision
	ready    int32
}

type controllerDeclaration struct {
	controller ControllerObservation
	container  DeclaredContainer
}

// BuildReportDecisions returns the deterministic sizing decisions for the
// complete controller-declaration union used by RenderMarkdown. Missing live
// container evidence is synthesized with the same fail-closed report rules.
//
//nolint:gocritic // The public report API accepts immutable snapshots by value.
func BuildReportDecisions(analysis Analysis, policy Policy, provenance Provenance) ([]Decision, error) {
	if err := validateProvenance(&provenance); err != nil {
		return nil, err
	}
	matched, err := matchReportEntries(&analysis, &policy, &provenance)
	if err != nil {
		return nil, err
	}
	if err := validateMatchedCoverage(matched, &provenance); err != nil {
		return nil, err
	}
	decisions := make([]Decision, len(matched))
	for index := range matched {
		decisions[index] = matched[index].decision
	}
	return decisions, nil
}

//nolint:cyclop // Complete union, policy coverage, synthesis, and recommendation gates remain explicit.
func matchReportEntries(analysis *Analysis, policy *Policy, provenance *Provenance) ([]reportMatch, error) {
	declarations, err := validateReportControllers(analysis.Controllers)
	if err != nil {
		return nil, err
	}
	analyzed, err := validateAnalyzedContainers(analysis.Containers, declarations, provenance)
	if err != nil {
		return nil, err
	}
	keys := make([]PolicyKey, 0, len(declarations))
	for key := range declarations {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left, right int) bool { return policyKeyLess(&keys[left], &keys[right]) })
	if len(keys) == 0 {
		if len(policy.Entries) != 0 {
			return nil, errors.New("policy contains stale entries for an empty controller matrix")
		}
		return nil, nil
	}
	entries, err := Match(*policy, keys)
	if err != nil {
		return nil, fmt.Errorf("match report policy: %w", err)
	}
	result := make([]reportMatch, 0, len(keys))
	for index := range keys {
		key, entry := keys[index], entries[index]
		declaration := declarations[key]
		container, found := analyzed[key]
		if !found {
			container = synthesizeContainerAnalysis(&key, &declaration, provenance)
		}
		if entry.ShortLived != declaration.controller.ShortLived {
			return nil, fmt.Errorf("policy %s short-lived classification disagrees with controller", policyKeyText(key))
		}
		decision := Recommend(container, entry)
		if err := validateDecision(&decision); err != nil {
			return nil, fmt.Errorf("decision %s: %w", policyKeyText(key), err)
		}
		result = append(result, reportMatch{analysis: container, policy: entry, decision: decision, ready: declaration.controller.Ready})
	}
	return result, nil
}

//nolint:cyclop,gocognit // Controller trust validation intentionally keeps every persisted evidence gate explicit.
func validateReportControllers(controllers []ControllerObservation) (map[PolicyKey]controllerDeclaration, error) {
	result := make(map[PolicyKey]controllerDeclaration)
	workloads := make(map[WorkloadRef]struct{}, len(controllers))
	for controllerIndex := range controllers {
		controller := &controllers[controllerIndex]
		if err := validateWorkload(controller.Workload); err != nil {
			return nil, fmt.Errorf("report controller %d: %w", controllerIndex, err)
		}
		if _, duplicate := workloads[controller.Workload]; duplicate {
			return nil, fmt.Errorf("report has duplicate controller workload %s", workloadText(controller.Workload))
		}
		workloads[controller.Workload] = struct{}{}
		if !isCanonicalEvidenceDigest(controller.TemplateDigest) {
			return nil, fmt.Errorf("report controller %s has malformed template digest", workloadText(controller.Workload))
		}
		if controller.Desired < 0 || controller.Ready < 0 || controller.Ready > controller.Desired {
			return nil, fmt.Errorf("report controller %s has invalid desired/ready replicas", workloadText(controller.Workload))
		}
		isShortLivedKind := controller.Workload.ControllerKind == "Job" || controller.Workload.ControllerKind == "CronJob"
		if controller.ShortLived != isShortLivedKind {
			return nil, fmt.Errorf("report controller %s has invalid short-lived classification", workloadText(controller.Workload))
		}
		if len(controller.Containers) == 0 {
			return nil, fmt.Errorf("report controller %s has no declared containers", workloadText(controller.Workload))
		}
		if err := validateSchedulingProjection(controller.Workload, &controller.Scheduling); err != nil {
			return nil, err
		}
		if err := validateQuantities(controller.PodLevelRequests, "report controller pod-level requests"); err != nil {
			return nil, fmt.Errorf("report controller %s: %w", workloadText(controller.Workload), err)
		}
		if err := validateQuantities(controller.Overhead, "report controller overhead"); err != nil {
			return nil, fmt.Errorf("report controller %s: %w", workloadText(controller.Workload), err)
		}
		for containerIndex := range controller.Containers {
			container := controller.Containers[containerIndex]
			if container.Name == "" || !isReportContainerType(container.Type) {
				return nil, fmt.Errorf("report controller %s has invalid declared container %d identity", workloadText(controller.Workload), containerIndex)
			}
			if err := validateQuantities(container.Requests, "report declaration requests"); err != nil {
				return nil, fmt.Errorf("report controller %s container %s: %w", workloadText(controller.Workload), container.Name, err)
			}
			if err := validateQuantities(container.Limits, "report declaration limits"); err != nil {
				return nil, fmt.Errorf("report controller %s container %s: %w", workloadText(controller.Workload), container.Name, err)
			}
			key := policyKeyFor(controller.Workload, container)
			if _, duplicate := result[key]; duplicate {
				return nil, fmt.Errorf("report has duplicate direct controller declaration %s", policyKeyText(key))
			}
			result[key] = controllerDeclaration{controller: cloneControllers([]ControllerObservation{*controller})[0], container: cloneDeclaredContainer(container)}
		}
	}
	return result, nil
}

func validateAnalyzedContainers(containers []ContainerAnalysis, declarations map[PolicyKey]controllerDeclaration, provenance *Provenance) (map[PolicyKey]ContainerAnalysis, error) {
	result := make(map[PolicyKey]ContainerAnalysis, len(containers))
	for index := range containers {
		container := containers[index]
		if _, duplicate := result[container.Key]; duplicate {
			return nil, fmt.Errorf("report has duplicate analyzed container %s", policyKeyText(container.Key))
		}
		declaration, found := declarations[container.Key]
		if !found {
			return nil, fmt.Errorf("analyzed container %s has no exact direct controller declaration", policyKeyText(container.Key))
		}
		if container.TemplateDigest != declaration.controller.TemplateDigest || !isCanonicalEvidenceDigest(container.TemplateDigest) {
			return nil, fmt.Errorf("analyzed container %s template digest disagrees with direct controller declaration", policyKeyText(container.Key))
		}
		if container.DesiredReplicas != declaration.controller.Desired {
			return nil, fmt.Errorf("analyzed container %s desired replicas disagree with direct controller declaration", policyKeyText(container.Key))
		}
		if !quantityEqual(container.CurrentRequests, declaration.container.Requests) || !quantityEqual(container.CurrentLimits, declaration.container.Limits) {
			return nil, fmt.Errorf("analyzed container %s current resources disagree with direct controller declaration", policyKeyText(container.Key))
		}
		if err := validateAnalyzedProvenance(&container, provenance); err != nil {
			return nil, fmt.Errorf("analyzed container %s provenance: %w", policyKeyText(container.Key), err)
		}
		result[container.Key] = container
	}
	return result, nil
}

//nolint:cyclop // Cohort provenance is a trust boundary; every coverage relation fails closed.
func validateAnalyzedProvenance(container *ContainerAnalysis, provenance *Provenance) error {
	if container.WindowStart.Location() != time.UTC || container.WindowEnd.Location() != time.UTC ||
		!container.WindowStart.Equal(provenance.Start) || !container.WindowEnd.Equal(provenance.End) {
		return errors.New("cohort bounds do not exactly match report UTC bounds")
	}
	if container.ExpectedSlots != provenance.ExpectedSamples {
		return errors.New("expected samples do not match report expected samples")
	}
	if container.CPUUncensoredSlots < 0 || container.CPUValidSlots < 0 ||
		container.CPUUncensoredSlots > container.CPUValidSlots ||
		container.CPUValidSlots > provenance.ExpectedSamples ||
		container.MemoryValidSlots < 0 || container.MemoryValidSlots > provenance.ExpectedSamples {
		return errors.New("coverage counts are invalid for report expected samples")
	}
	if container.CPUValidSlots > provenance.SampleCount || container.MemoryValidSlots > provenance.SampleCount {
		return errors.New("coverage counts exceed report observed samples")
	}
	return nil
}

func synthesizeContainerAnalysis(key *PolicyKey, declaration *controllerDeclaration, provenance *Provenance) ContainerAnalysis {
	return ContainerAnalysis{
		Key: *key, TemplateDigest: declaration.controller.TemplateDigest, DesiredReplicas: declaration.controller.Desired,
		WindowStart: provenance.Start, WindowEnd: provenance.End, ExpectedSlots: provenance.ExpectedSamples,
		CurrentRequests: cloneQuantity(declaration.container.Requests), CurrentLimits: cloneQuantity(declaration.container.Limits),
	}
}

func policyKeyFor(workload WorkloadRef, container DeclaredContainer) PolicyKey {
	return PolicyKey{Namespace: workload.Namespace, ControllerKind: workload.ControllerKind, ControllerName: workload.ControllerName, ContainerName: container.Name, ContainerType: container.Type}
}

func isReportContainerType(value string) bool {
	return value == "regular" || value == "init" || value == "restartable_init"
}

func isCanonicalEvidenceDigest(value string) bool {
	return strings.HasPrefix(value, "sha256:") && len(value) == len("sha256:")+64 && isLowerHexDigest(value[len("sha256:"):])
}

func validateSchedulingProjection(workload WorkloadRef, value *SchedulingProjection) error {
	if err := validateUniqueTopologyKeys(workload, value.ReferencedTopologyKeys); err != nil {
		return err
	}
	terms := make(map[string]struct{}, len(value.RequiredNodeTerms))
	for termIndex := range value.RequiredNodeTerms {
		term := value.RequiredNodeTerms[termIndex]
		if len(term) == 0 {
			return fmt.Errorf("report controller %s has empty required node term", workloadText(workload))
		}
		seen := make(map[string]struct{}, len(term))
		identities := make([]string, 0, len(term))
		for requirementIndex := range term {
			requirement := &term[requirementIndex]
			identity := requirement.Key + "\x00" + requirement.Operator + "\x00" + strings.Join(requirement.Values, "\x00")
			if _, duplicate := seen[identity]; duplicate {
				return fmt.Errorf("report controller %s has duplicate required node requirement", workloadText(workload))
			}
			seen[identity] = struct{}{}
			identities = append(identities, identity)
			if err := validateNodeRequirement(requirement); err != nil {
				return fmt.Errorf("report controller %s required node term %d: %w", workloadText(workload), termIndex, err)
			}
		}
		sort.Strings(identities)
		termIdentity := strings.Join(identities, "\x01")
		if _, duplicate := terms[termIdentity]; duplicate {
			return fmt.Errorf("report controller %s has duplicate required node term", workloadText(workload))
		}
		terms[termIdentity] = struct{}{}
	}
	if hasEmptyOrDuplicate(value.UnsupportedRequired) || hasEmptyOrDuplicate(value.SoftConstraintWarnings) {
		return fmt.Errorf("report controller %s has malformed scheduling warnings", workloadText(workload))
	}
	return nil
}

func validateUniqueTopologyKeys(workload WorkloadRef, keys []string) error {
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("report controller %s has duplicate topology reference %q", workloadText(workload), key)
		}
		seen[key] = struct{}{}
	}
	return validateTopologyKeys("report controller "+workloadText(workload), keys)
}

func validateNodeRequirement(value *NodeRequirement) error {
	if problems := utilvalidation.IsQualifiedName(value.Key); len(problems) != 0 {
		return fmt.Errorf("invalid node requirement key %q", value.Key)
	}
	switch value.Operator {
	case "In", "NotIn":
		if len(value.Values) == 0 {
			return errors.New("In/NotIn node requirement has no values")
		}
	case "Exists", "DoesNotExist":
		if len(value.Values) != 0 {
			return errors.New("Exists/DoesNotExist node requirement has values")
		}
	default:
		return fmt.Errorf("unsupported node requirement operator %q", value.Operator)
	}
	if hasEmptyOrDuplicate(value.Values) {
		return errors.New("node requirement has empty or duplicate values")
	}
	for _, candidate := range value.Values {
		if problems := utilvalidation.IsValidLabelValue(candidate); len(problems) != 0 {
			return fmt.Errorf("node requirement has invalid value %q", candidate)
		}
	}
	return nil
}

func hasEmptyOrDuplicate(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			return true
		}
		if _, duplicate := seen[value]; duplicate {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}

func validateDecision(decision *Decision) error {
	if err := validateCPUDecision(&decision.CPU); err != nil {
		return err
	}
	return validateMemoryDecision(&decision.Memory)
}

func validateCPUDecision(decision *CPUDecision) error {
	if decision.Action == ActionBlocked && (decision.ProposedRequestMilliCPU != nil || decision.ProposedLimitMilliCPU != nil) {
		return errors.New("blocked CPU decision contains a numeric proposal")
	}
	if decision.Confidence == ConfidenceNone && decision.Action != ActionBlocked && decision.Action != ActionRemoveCPULimitThenReprofile {
		return errors.New("non-blocked CPU decision has no confidence")
	}
	return nil
}

func validateMemoryDecision(decision *MemoryDecision) error {
	if decision.Action == ActionBlocked && (decision.ProposedRequestBytes != nil || decision.ProposedLimitBytes != nil) {
		return errors.New("blocked memory decision contains a numeric proposal")
	}
	if decision.Confidence == ConfidenceNone && decision.Action != ActionBlocked {
		return errors.New("non-blocked memory decision has no confidence")
	}
	return nil
}

//nolint:cyclop // Provenance is a trust boundary; each independent invariant fails closed.
func validateProvenance(value *Provenance) error {
	if strings.TrimSpace(value.ClusterUID) == "" || strings.ContainsAny(value.ClusterUID, "/\\\n\r\t") {
		return errors.New("report cluster UID is empty or unsafe")
	}
	if !isLowerHexDigest(value.RawEvidenceSHA256) || !isLowerHexDigest(value.PolicySHA256) {
		return errors.New("report evidence digests must be exactly 64 lowercase hexadecimal characters")
	}
	if value.Start.Location() != time.UTC || value.End.Location() != time.UTC {
		return errors.New("report bounds must use UTC")
	}
	if value.Interval <= 0 || value.End.Before(value.Start) || value.End.Sub(value.Start)%value.Interval != 0 {
		return errors.New("report interval and inclusive bounds are invalid")
	}
	expectedDuration := value.End.Sub(value.Start)/value.Interval + 1
	if expectedDuration > time.Duration(math.MaxInt) || value.ExpectedSamples != int(expectedDuration) {
		return errors.New("report expected sample count does not match inclusive bounds")
	}
	if value.SampleCount <= 0 || value.SampleCount > value.ExpectedSamples {
		return errors.New("report sample count is invalid")
	}
	return nil
}

func validateMatchedCoverage(matches []reportMatch, provenance *Provenance) error {
	if len(matches) == 0 {
		if provenance.MinimumCPUCoverage != 0 || provenance.MinimumMemoryCoverage != 0 {
			return errors.New("report minimum per-container coverage must be zero without containers")
		}
		return nil
	}
	containers := make([]ContainerAnalysis, len(matches))
	for index := range matches {
		containers[index] = matches[index].analysis
	}
	minimumCPU, minimumMemory := minimumCoverage(containers)
	if provenance.MinimumCPUCoverage != minimumCPU || provenance.MinimumMemoryCoverage != minimumMemory {
		return errors.New("report minimum per-container coverage does not match complete controller matrix")
	}
	return nil
}

func minimumCoverage(containers []ContainerAnalysis) (minimumCPU, minimumMemory int) {
	if len(containers) == 0 {
		return 0, 0
	}
	minimumCPU, minimumMemory = containers[0].CPUValidSlots, containers[0].MemoryValidSlots
	for index := 1; index < len(containers); index++ {
		minimumCPU = min(minimumCPU, containers[index].CPUValidSlots)
		minimumMemory = min(minimumMemory, containers[index].MemoryValidSlots)
	}
	return minimumCPU, minimumMemory
}

func isLowerHexDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}

func writeProvenance(output *strings.Builder, containerCount int, value *Provenance) {
	output.WriteString("# VKE sizing evidence\n\n")
	output.WriteString("Cluster UID: ")
	output.WriteString(markdownCell(value.ClusterUID))
	output.WriteString("\n\nInterval: ")
	output.WriteString(value.Interval.String())
	output.WriteString("\n\nUTC inclusive bounds: ")
	output.WriteString(value.Start.Format(time.RFC3339))
	output.WriteString(" to ")
	output.WriteString(value.End.Format(time.RFC3339))
	output.WriteString("\n\nSamples: ")
	output.WriteString(strconv.Itoa(value.SampleCount))
	output.WriteString("/")
	output.WriteString(strconv.Itoa(value.ExpectedSamples))
	output.WriteString(" (observed/expected)\n\n")
	if containerCount == 0 {
		output.WriteString("Minimum per-container coverage: n/a (no containers)\n\n")
	} else {
		output.WriteString("Minimum per-container coverage: CPU ")
		output.WriteString(strconv.Itoa(value.MinimumCPUCoverage))
		output.WriteString("/")
		output.WriteString(strconv.Itoa(value.ExpectedSamples))
		output.WriteString("; memory ")
		output.WriteString(strconv.Itoa(value.MinimumMemoryCoverage))
		output.WriteString("/")
		output.WriteString(strconv.Itoa(value.ExpectedSamples))
		output.WriteString("\n\n")
	}
	output.WriteString("Raw evidence SHA-256: ")
	output.WriteString(value.RawEvidenceSHA256)
	output.WriteString("\n\nPolicy SHA-256: ")
	output.WriteString(value.PolicySHA256)
	output.WriteString("\n")
}

func writeRecommendationMatrix(output *strings.Builder, matches []reportMatch) {
	output.WriteString("\n## Workload sizing matrix\n\n")
	columns := []string{"namespace", "controller", "container/type", "replicas", "owner repo/path", "resource class", "placement class", "risk/rationale", "current request/limit", "P95 CPU", "P99 memory", "peak memory", "coverage/window", "template/cohort", "restarts/OOM", "proposed request/limit", "action", "short-lived/fit concurrency", "confidence", "blocked reasons"}
	output.WriteString("| " + strings.Join(columns, " | ") + " |\n")
	separators := make([]string, len(columns))
	for index := range separators {
		separators[index] = "---"
	}
	output.WriteString("|" + strings.Join(separators, "|") + "|\n")
	if len(matches) == 0 {
		row := make([]string, len(columns))
		for index := range row {
			row[index] = "n/a"
		}
		writeTableRow(output, row)
		return
	}
	for index := range matches {
		match := &matches[index]
		analysis, policy, decision := match.analysis, match.policy, match.decision
		writeTableRow(output, []string{
			analysis.Key.Namespace,
			analysis.Key.ControllerKind + "/" + analysis.Key.ControllerName,
			analysis.Key.ContainerName + "/" + analysis.Key.ContainerType,
			fmt.Sprintf("%d/%d", analysis.DesiredReplicas, match.ready),
			policy.OwnerRepository + "/" + policy.OwnerPath,
			policy.ResourceClass,
			policy.PlacementClass,
			policy.Risk + ": " + policy.RiskRationale,
			formatRequestLimit(analysis.CurrentRequests, analysis.CurrentLimits),
			formatObservedCPU(analysis.P95MilliCPU, analysis.CPUValidSlots),
			formatObservedMemory(analysis.P99MemoryBytes, analysis.MemoryValidSlots),
			formatObservedMemory(analysis.PeakMemoryBytes, analysis.MemoryValidSlots),
			fmt.Sprintf("CPU %d/%d, memory %d/%d; %s to %s", analysis.CPUValidSlots, analysis.ExpectedSlots, analysis.MemoryValidSlots, analysis.ExpectedSlots, analysis.WindowStart.Format(time.RFC3339), analysis.WindowEnd.Format(time.RFC3339)),
			analysis.TemplateDigest + "; desired=" + strconv.FormatInt(int64(analysis.DesiredReplicas), 10),
			fmt.Sprintf("restarts=%d; reasons=%s", analysis.RestartDelta, rawReportList(analysis.LastReasons)),
			formatDecisionProposal(&decision),
			"CPU=" + string(decision.CPU.Action) + "; memory=" + string(decision.Memory.Action),
			formatShortLived(&policy),
			"CPU=" + string(decision.CPU.Confidence) + "; memory=" + string(decision.Memory.Confidence),
			rawReportList(append(slices.Clone(decision.CPU.BlockedReasons), decision.Memory.BlockedReasons...)),
		})
	}
}

func writeControllerTemplateInventory(output *strings.Builder, controllers []ControllerObservation) {
	output.WriteString("\n## Controller-template inventory\n\n")
	output.WriteString("Includes scaled-zero Deployments and Job/CronJob templates without Pods.\n\n")
	output.WriteString("| namespace | controller | desired/ready | container/type | current declaration | pod-level request | overhead | template digest | scheduling | short-lived |\n|---|---|---:|---|---|---|---|---|---|---|\n")
	if len(controllers) == 0 {
		output.WriteString("| n/a | n/a | 0/0 | n/a | n/a | n/a | n/a | n/a | n/a | n/a |\n")
	}
	for controllerIndex := range controllers {
		controller := &controllers[controllerIndex]
		containers := slices.Clone(controller.Containers)
		sort.Slice(containers, func(left, right int) bool {
			return containers[left].Name < containers[right].Name || (containers[left].Name == containers[right].Name && containers[left].Type < containers[right].Type)
		})
		if len(containers) == 0 {
			writeControllerReportRow(output, controller, nil)
		}
		for index := range containers {
			writeControllerReportRow(output, controller, &containers[index])
		}
	}
}

func writeCapacityTables(output *strings.Builder, capacity CapacityAnalysis) {
	output.WriteString("\n## Actual utilization and effective requests\n\n")
	output.WriteString("Actual usage is measured utilization; it is not a request or limit. Effective requested fields are shown separately.\n\n")
	writeCapacityTable(output, "Per-node ACTUAL usage", capacity.Nodes)
	writeCapacityTable(output, "Per-pool ACTUAL usage", capacity.Pools)
}

func writeCapacityTable(output *strings.Builder, title string, values []CapacitySeries) {
	output.WriteString("### " + title + "\n\n")
	output.WriteString("| name | pool | ACTUAL CPU P95 | ACTUAL memory P99 | valid/expected | effective requested CPU | effective requested memory |\n|---|---|---:|---:|---:|---:|---:|\n")
	if len(values) == 0 {
		output.WriteString("| n/a | n/a | n/a | n/a | 0/0 | n/a | n/a |\n\n")
		return
	}
	for _, value := range values {
		writeTableRow(output, []string{value.Name, value.Pool, formatPercent(value.P95CPUToAllocatable), formatPercent(value.P99MemoryToAllocatable), fmt.Sprintf("%d/%d", value.ValidSlots, value.ExpectedSlots), formatCPU(value.EffectiveRequestedCPU), formatMemory(value.EffectiveRequestedMemory)})
	}
	output.WriteString("\n")
}

func writeFitTables(output *strings.Builder, fit FitResult) {
	status := renderedFitStatus(fit)
	output.WriteString("## Scheduler fit projection\n\n**Fit status:** ")
	output.WriteString(status)
	output.WriteString("\n\nBlocked reasons: ")
	output.WriteString(reportList(fit.BlockedReasons))
	output.WriteString("\n")
	for index, scenario := range fit.Scenarios {
		output.WriteString("\n### Scenario ")
		output.WriteString(strconv.Itoa(index + 1))
		output.WriteString("\n\n")
		output.WriteString("Surviving core nodes: " + reportList(scenario.SurvivingCoreNodes) + "\n\n")
		output.WriteString("Removed core nodes: " + reportList(scenario.RemovedCoreNodes) + "\n\n")
		output.WriteString("Scenario blocked reasons: " + reportList(scenario.BlockedReasons) + "\n\n")
		output.WriteString("#### Pod scheduler-fit/effective-request table\n\n")
		output.WriteString("| namespace | controller | replica | target node | effective request |\n|---|---|---:|---|---|\n")
		if len(scenario.Placements) == 0 {
			output.WriteString("| n/a | n/a | n/a | n/a | n/a |\n")
		}
		for _, placement := range scenario.Placements {
			writeTableRow(output, []string{placement.Workload.Namespace, workloadLabel(placement.Workload), strconv.FormatInt(int64(placement.Replica), 10), placement.Node, formatQuantity(placement.Effective)})
		}
		output.WriteString("\n#### Fit node accounting\n\n")
		output.WriteString("| node | pool | allocatable | effective requested | free |\n|---|---|---|---|---|\n")
		if len(scenario.Nodes) == 0 {
			output.WriteString("| n/a | n/a | n/a | n/a | n/a |\n")
		}
		for _, node := range scenario.Nodes {
			writeTableRow(output, []string{node.Name, node.Pool, formatQuantity(node.Allocatable), formatQuantity(node.Requested), formatQuantity(node.Free)})
		}
	}
}

func renderedFitStatus(fit FitResult) string {
	if fit.Status == "pass" {
		return "pass"
	}
	return "blocked"
}

//nolint:cyclop,funlen,gocognit,gocyclo // Fit evidence is a trust boundary; all identity, reference, and accounting gates remain explicit.
func validateAndSortFit(fit *FitResult) error {
	if err := sortUniqueFitStrings(&fit.BlockedReasons, "result blocked reason"); err != nil {
		return err
	}
	isPass := fit.Status == "pass"
	if isPass && len(fit.BlockedReasons) != 0 {
		return errors.New("fit pass result contains blocked reasons")
	}
	if isPass && len(fit.Scenarios) == 0 {
		return errors.New("fit pass result has no scenarios")
	}
	hasBlockedReason := len(fit.BlockedReasons) != 0
	scenarioIdentities := make(map[string]struct{}, len(fit.Scenarios))
	for scenarioIndex := range fit.Scenarios {
		scenario := &fit.Scenarios[scenarioIndex]
		if err := sortUniqueFitStrings(&scenario.SurvivingCoreNodes, "surviving core node"); err != nil {
			return fmt.Errorf("fit scenario %d: %w", scenarioIndex, err)
		}
		if err := sortUniqueFitStrings(&scenario.RemovedCoreNodes, "removed core node"); err != nil {
			return fmt.Errorf("fit scenario %d: %w", scenarioIndex, err)
		}
		if err := sortUniqueFitStrings(&scenario.BlockedReasons, "blocked reason"); err != nil {
			return fmt.Errorf("fit scenario %d: %w", scenarioIndex, err)
		}
		if isPass && len(scenario.BlockedReasons) != 0 {
			return fmt.Errorf("fit pass scenario %d contains blocked reasons", scenarioIndex)
		}
		hasBlockedReason = hasBlockedReason || len(scenario.BlockedReasons) != 0
		removed := make(map[string]struct{}, len(scenario.RemovedCoreNodes))
		for _, name := range scenario.RemovedCoreNodes {
			removed[name] = struct{}{}
		}
		for _, name := range scenario.SurvivingCoreNodes {
			if _, overlap := removed[name]; overlap {
				return fmt.Errorf("fit scenario %d node %q is both surviving and removed", scenarioIndex, name)
			}
		}
		identity := strings.Join(scenario.SurvivingCoreNodes, "\x00") + "\x01" + strings.Join(scenario.RemovedCoreNodes, "\x00")
		if _, duplicate := scenarioIdentities[identity]; duplicate {
			return fmt.Errorf("fit result has duplicate scenario %d", scenarioIndex)
		}
		scenarioIdentities[identity] = struct{}{}
		if isPass && len(scenario.Nodes) == 0 {
			return fmt.Errorf("fit pass scenario %d has no nodes", scenarioIndex)
		}
		nodes := make(map[string]*FitNode, len(scenario.Nodes))
		for nodeIndex := range scenario.Nodes {
			node := &scenario.Nodes[nodeIndex]
			if node.Name == "" || node.Pool == "" {
				return fmt.Errorf("fit scenario %d node %d has an empty identity", scenarioIndex, nodeIndex)
			}
			if _, isRemoved := removed[node.Name]; isRemoved {
				return fmt.Errorf("fit scenario %d removed node %q appears in node accounting", scenarioIndex, node.Name)
			}
			if err := validateFitNodeQuantities(node); err != nil {
				return fmt.Errorf("fit scenario %d node %q: %w", scenarioIndex, node.Name, err)
			}
			if _, duplicate := nodes[node.Name]; duplicate {
				return fmt.Errorf("fit scenario %d has duplicate node %q", scenarioIndex, node.Name)
			}
			if err := validateFitNodeAccounting(node); err != nil {
				return fmt.Errorf("fit scenario %d node %q: %w", scenarioIndex, node.Name, err)
			}
			nodes[node.Name] = node
		}
		for _, name := range scenario.SurvivingCoreNodes {
			if _, found := nodes[name]; !found {
				return fmt.Errorf("fit scenario %d surviving node %q is absent from node accounting", scenarioIndex, name)
			}
		}
		type placementIdentity struct {
			workload WorkloadRef
			replica  int32
		}
		placements := make(map[placementIdentity]struct{}, len(scenario.Placements))
		placementSums := make(map[string][2]int64, len(nodes))
		for placementIndex := range scenario.Placements {
			placement := &scenario.Placements[placementIndex]
			if err := validateWorkload(placement.Workload); err != nil {
				return fmt.Errorf("fit scenario %d placement %d: %w", scenarioIndex, placementIndex, err)
			}
			if placement.Replica < 0 || placement.Node == "" {
				return fmt.Errorf("fit scenario %d placement %d has an invalid replica or node", scenarioIndex, placementIndex)
			}
			if err := validateQuantities(placement.Effective, "fit placement effective request"); err != nil {
				return fmt.Errorf("fit scenario %d placement %d: %w", scenarioIndex, placementIndex, err)
			}
			if placement.Effective.MilliCPU == nil || placement.Effective.MemoryBytes == nil {
				return fmt.Errorf("fit scenario %d placement %d has missing effective request dimensions", scenarioIndex, placementIndex)
			}
			if _, targetsRemoved := removed[placement.Node]; targetsRemoved {
				return fmt.Errorf("fit scenario %d placement %d targets removed node %q", scenarioIndex, placementIndex, placement.Node)
			}
			if _, found := nodes[placement.Node]; !found {
				return fmt.Errorf("fit scenario %d placement %d targets unknown node %q", scenarioIndex, placementIndex, placement.Node)
			}
			identity := placementIdentity{workload: placement.Workload, replica: placement.Replica}
			if _, duplicate := placements[identity]; duplicate {
				return fmt.Errorf("fit scenario %d has duplicate placement %s replica %d", scenarioIndex, workloadText(placement.Workload), placement.Replica)
			}
			placements[identity] = struct{}{}
			sum := placementSums[placement.Node]
			var ok bool
			sum[0], ok = checkedAddNonnegative(sum[0], *placement.Effective.MilliCPU)
			if !ok {
				return fmt.Errorf("fit scenario %d placement CPU accounting overflows on node %q", scenarioIndex, placement.Node)
			}
			sum[1], ok = checkedAddNonnegative(sum[1], *placement.Effective.MemoryBytes)
			if !ok {
				return fmt.Errorf("fit scenario %d placement memory accounting overflows on node %q", scenarioIndex, placement.Node)
			}
			placementSums[placement.Node] = sum
		}
		nodeNames := make([]string, 0, len(nodes))
		for name := range nodes {
			nodeNames = append(nodeNames, name)
		}
		sort.Strings(nodeNames)
		for _, name := range nodeNames {
			node := nodes[name]
			sum := placementSums[name]
			if sum[0] != *node.Requested.MilliCPU || sum[1] != *node.Requested.MemoryBytes {
				return fmt.Errorf("fit scenario %d node %q placement totals disagree with requested accounting", scenarioIndex, name)
			}
		}
		sort.Slice(scenario.Nodes, func(left, right int) bool { return scenario.Nodes[left].Name < scenario.Nodes[right].Name })
		sort.Slice(scenario.Placements, func(left, right int) bool {
			if scenario.Placements[left].Workload != scenario.Placements[right].Workload {
				return workloadLess(scenario.Placements[left].Workload, scenario.Placements[right].Workload)
			}
			return scenario.Placements[left].Replica < scenario.Placements[right].Replica
		})
	}
	if !isPass && !hasBlockedReason {
		return errors.New("blocked fit result has no blocked reasons")
	}
	sort.Slice(fit.Scenarios, func(left, right int) bool {
		leftKey := strings.Join(fit.Scenarios[left].RemovedCoreNodes, "\x00") + "\x01" + strings.Join(fit.Scenarios[left].SurvivingCoreNodes, "\x00")
		rightKey := strings.Join(fit.Scenarios[right].RemovedCoreNodes, "\x00") + "\x01" + strings.Join(fit.Scenarios[right].SurvivingCoreNodes, "\x00")
		return leftKey < rightKey
	})
	return nil
}

func sortUniqueFitStrings(values *[]string, kind string) error {
	seen := make(map[string]struct{}, len(*values))
	for _, value := range *values {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("fit has empty %s", kind)
		}
		if _, duplicate := seen[value]; duplicate {
			return fmt.Errorf("fit has duplicate %s %q", kind, value)
		}
		seen[value] = struct{}{}
	}
	sort.Strings(*values)
	return nil
}

//nolint:cyclop // Every required fit quantity dimension is checked explicitly at the trust boundary.
func validateFitNodeQuantities(node *FitNode) error {
	if err := validateQuantities(node.Allocatable, "fit node allocatable"); err != nil {
		return err
	}
	if err := validateQuantities(node.Requested, "fit node requested"); err != nil {
		return err
	}
	if err := validateQuantities(node.Free, "fit node free"); err != nil {
		return err
	}
	if node.Allocatable.MilliCPU == nil || node.Allocatable.MemoryBytes == nil ||
		node.Requested.MilliCPU == nil || node.Requested.MemoryBytes == nil ||
		node.Free.MilliCPU == nil || node.Free.MemoryBytes == nil {
		return errors.New("fit node quantities have missing dimensions")
	}
	if *node.Allocatable.MilliCPU == 0 || *node.Allocatable.MemoryBytes == 0 {
		return errors.New("fit node allocatable quantities must be positive")
	}
	return nil
}

func validateFitNodeAccounting(node *FitNode) error {
	cpu, ok := checkedAddNonnegative(*node.Requested.MilliCPU, *node.Free.MilliCPU)
	if !ok {
		return errors.New("CPU requested plus free overflows")
	}
	memory, ok := checkedAddNonnegative(*node.Requested.MemoryBytes, *node.Free.MemoryBytes)
	if !ok {
		return errors.New("memory requested plus free overflows")
	}
	if cpu != *node.Allocatable.MilliCPU || memory != *node.Allocatable.MemoryBytes {
		return errors.New("requested plus free does not equal allocatable")
	}
	return nil
}

func checkedAddNonnegative(left, right int64) (int64, bool) {
	if left < 0 || right < 0 || left > math.MaxInt64-right {
		return 0, false
	}
	return left + right, true
}

func validateCapacity(capacity *CapacityAnalysis, provenance *Provenance) error {
	if err := validateCapacitySeries("node", capacity.Nodes, provenance); err != nil {
		return err
	}
	return validateCapacitySeries("pool", capacity.Pools, provenance)
}

//nolint:cyclop,gocyclo // Capacity evidence has several independent finite, coverage, and identity invariants.
func validateCapacitySeries(kind string, values []CapacitySeries, provenance *Provenance) error {
	seen := make(map[string]struct{}, len(values))
	seenPools := make(map[string]struct{}, len(values))
	for index := range values {
		value := &values[index]
		if value.Name == "" || value.Pool == "" {
			return fmt.Errorf("capacity %s %d has an empty identity", kind, index)
		}
		if _, duplicate := seen[value.Name]; duplicate {
			return fmt.Errorf("capacity has duplicate %s %q", kind, value.Name)
		}
		seen[value.Name] = struct{}{}
		if kind == "pool" {
			if value.Name != value.Pool {
				return fmt.Errorf("capacity pool %q has inconsistent name and pool identity", value.Name)
			}
			if _, duplicate := seenPools[value.Pool]; duplicate {
				return fmt.Errorf("capacity has duplicate pool %q", value.Pool)
			}
			seenPools[value.Pool] = struct{}{}
		}
		if value.ExpectedSlots != provenance.ExpectedSamples || value.ValidSlots < 0 ||
			value.ValidSlots > value.ExpectedSlots || value.ValidSlots > provenance.SampleCount {
			return fmt.Errorf("capacity %s %q has invalid coverage", kind, value.Name)
		}
		if math.IsNaN(value.P95CPUToAllocatable) || math.IsInf(value.P95CPUToAllocatable, 0) || value.P95CPUToAllocatable < 0 ||
			value.P95CPUToAllocatable > math.MaxFloat64/100 ||
			math.IsNaN(value.P99MemoryToAllocatable) || math.IsInf(value.P99MemoryToAllocatable, 0) || value.P99MemoryToAllocatable < 0 ||
			value.P99MemoryToAllocatable > math.MaxFloat64/100 ||
			value.EffectiveRequestedCPU < 0 || value.EffectiveRequestedMemory < 0 {
			return fmt.Errorf("capacity %s %q has invalid usage or requested evidence", kind, value.Name)
		}
	}
	return nil
}

//nolint:cyclop,funlen,gocognit,gocyclo // Inventory validation checks independent identity and quantity boundaries.
func validateInventory(inventory *Inventory) error {
	seen := make(map[WorkloadRef]struct{}, len(inventory.Controllers))
	allowedNodeTopology := make(map[string]struct{}, len(allowedTopologyKeys))
	for key := range allowedTopologyKeys {
		allowedNodeTopology[key] = struct{}{}
	}
	for controllerIndex := range inventory.Controllers {
		controller := &inventory.Controllers[controllerIndex]
		if err := validateWorkload(controller.Workload); err != nil {
			return err
		}
		if _, duplicate := seen[controller.Workload]; duplicate {
			return fmt.Errorf("inventory has duplicate controller %s", workloadText(controller.Workload))
		}
		seen[controller.Workload] = struct{}{}
		if !isCanonicalEvidenceDigest(controller.TemplateDigest) {
			return fmt.Errorf("inventory controller %s has malformed template digest", workloadText(controller.Workload))
		}
		if controller.Source != "direct-controller" && controller.Source != "pod-synthesized" {
			return fmt.Errorf("inventory controller %s has invalid source %q", workloadText(controller.Workload), controller.Source)
		}
		if controller.Desired < 0 || controller.Ready < 0 || controller.Ready > controller.Desired {
			return fmt.Errorf("inventory controller %s has negative replicas", workloadText(controller.Workload))
		}
		isShortLived := controller.Workload.ControllerKind == "Job" || controller.Workload.ControllerKind == "CronJob"
		if controller.ShortLived != isShortLived {
			return fmt.Errorf("inventory controller %s has invalid short-lived classification", workloadText(controller.Workload))
		}
		if len(controller.Containers) == 0 {
			return fmt.Errorf("inventory controller %s has no declarations", workloadText(controller.Workload))
		}
		if err := validateSchedulingProjection(controller.Workload, &controller.Scheduling); err != nil {
			return fmt.Errorf("inventory: %w", err)
		}
		if err := validateQuantities(controller.PodLevelRequests, "inventory controller pod-level requests"); err != nil {
			return fmt.Errorf("inventory controller %s: %w", workloadText(controller.Workload), err)
		}
		if err := validateQuantities(controller.Overhead, "inventory controller overhead"); err != nil {
			return fmt.Errorf("inventory controller %s: %w", workloadText(controller.Workload), err)
		}
		for _, key := range controller.Scheduling.ReferencedTopologyKeys {
			allowedNodeTopology[key] = struct{}{}
		}
		declarations := make(map[string]struct{}, len(controller.Containers))
		for _, declaration := range controller.Containers {
			if declaration.Name == "" || !isReportContainerType(declaration.Type) {
				return fmt.Errorf("inventory controller %s has an empty declaration identity", workloadText(controller.Workload))
			}
			identity := declaration.Name + "\x00" + declaration.Type
			if _, duplicate := declarations[identity]; duplicate {
				return fmt.Errorf("inventory controller %s has duplicate declaration", workloadText(controller.Workload))
			}
			declarations[identity] = struct{}{}
			if err := validateQuantities(declaration.Requests, "inventory declaration requests"); err != nil {
				return fmt.Errorf("inventory controller %s: %w", workloadText(controller.Workload), err)
			}
			if err := validateQuantities(declaration.Limits, "inventory declaration limits"); err != nil {
				return fmt.Errorf("inventory controller %s: %w", workloadText(controller.Workload), err)
			}
		}
	}
	schedulerRequests := make(map[string]struct{}, len(inventory.PodSchedulerRequests))
	for index := range inventory.PodSchedulerRequests {
		request := &inventory.PodSchedulerRequests[index]
		if err := validateWorkload(request.Workload); err != nil {
			return fmt.Errorf("inventory Pod scheduler request %d: %w", index, err)
		}
		if request.Namespace != request.Workload.Namespace {
			return fmt.Errorf("inventory Pod scheduler request %d changes namespace", index)
		}
		if err := validateReplicaKey(request.ReplicaKey); err != nil {
			return fmt.Errorf("inventory Pod scheduler request %d: %w", index, err)
		}
		if err := validateQuantities(request.Effective, "inventory Pod effective request"); err != nil {
			return fmt.Errorf("inventory Pod scheduler request %d: %w", index, err)
		}
		if _, duplicate := schedulerRequests[request.ReplicaKey]; duplicate {
			return fmt.Errorf("inventory has duplicate Pod scheduler request %d", index)
		}
		schedulerRequests[request.ReplicaKey] = struct{}{}
	}
	nodes := make(map[string]struct{}, len(inventory.Nodes))
	for _, node := range inventory.Nodes {
		if node.Name == "" || node.Pool == "" {
			return errors.New("inventory node name or pool is empty")
		}
		if _, duplicate := nodes[node.Name]; duplicate {
			return fmt.Errorf("inventory has duplicate node %q", node.Name)
		}
		nodes[node.Name] = struct{}{}
		if err := validateQuantities(node.Allocatable, "inventory node allocatable"); err != nil {
			return fmt.Errorf("inventory node %q: %w", node.Name, err)
		}
		if node.Allocatable.MilliCPU == nil || node.Allocatable.MemoryBytes == nil || *node.Allocatable.MilliCPU <= 0 || *node.Allocatable.MemoryBytes <= 0 {
			return fmt.Errorf("inventory node %q has missing or nonpositive allocatable safety fields", node.Name)
		}
		for key, value := range node.Topology {
			if problems := utilvalidation.IsQualifiedName(key); len(problems) != 0 {
				return fmt.Errorf("inventory node %q has invalid topology key %q", node.Name, key)
			}
			if _, allowed := allowedNodeTopology[key]; !allowed {
				return fmt.Errorf("inventory node %q has non-allowlisted topology key %q", node.Name, key)
			}
			if problems := utilvalidation.IsValidLabelValue(value); len(problems) != 0 {
				return fmt.Errorf("inventory node %q has invalid topology value for %q", node.Name, key)
			}
		}
	}
	return nil
}

func sortInventory(inventory *Inventory) {
	sort.Slice(inventory.Controllers, func(left, right int) bool {
		return workloadLess(inventory.Controllers[left].Workload, inventory.Controllers[right].Workload)
	})
	for index := range inventory.Controllers {
		sort.Slice(inventory.Controllers[index].Containers, func(left, right int) bool {
			leftValue, rightValue := inventory.Controllers[index].Containers[left], inventory.Controllers[index].Containers[right]
			return leftValue.Name < rightValue.Name || (leftValue.Name == rightValue.Name && leftValue.Type < rightValue.Type)
		})
		inventory.Controllers[index].OwnerWarnings = sortedUniqueReport(inventory.Controllers[index].OwnerWarnings)
	}
	sort.Slice(inventory.PodSchedulerRequests, func(left, right int) bool {
		leftValue, rightValue := inventory.PodSchedulerRequests[left], inventory.PodSchedulerRequests[right]
		if leftValue.Workload != rightValue.Workload {
			return workloadLess(leftValue.Workload, rightValue.Workload)
		}
		return leftValue.ReplicaKey < rightValue.ReplicaKey
	})
	sort.Slice(inventory.Nodes, func(left, right int) bool { return inventory.Nodes[left].Name < inventory.Nodes[right].Name })
	inventory.OwnerWarnings = sortedUniqueReport(inventory.OwnerWarnings)
}

func inventoryControllerFromDirect(value *ControllerObservation) InventoryController {
	return InventoryController{Workload: value.Workload, TemplateDigest: value.TemplateDigest, Desired: value.Desired, Ready: value.Ready, Containers: cloneDeclaredContainers(value.Containers), PodLevelRequests: cloneQuantity(value.PodLevelRequests), Overhead: cloneQuantity(value.Overhead), Scheduling: cloneScheduling(&value.Scheduling), ShortLived: value.ShortLived, Source: "direct-controller"}
}

func mergeDeclaration(values []DeclaredContainer, candidate DeclaredContainer) ([]DeclaredContainer, error) {
	for _, value := range values {
		if value.Name == candidate.Name && value.Type == candidate.Type {
			if !quantityEqual(value.Requests, candidate.Requests) || !quantityEqual(value.Limits, candidate.Limits) {
				return nil, errors.New("observed declarations disagree")
			}
			return values, nil
		}
	}
	return append(values, candidate), nil
}

func writeInventoryControllerRow(output *strings.Builder, controller *InventoryController, container *DeclaredContainer) {
	identity, declaration := "n/a", "n/a"
	if container != nil {
		identity = container.Name + "/" + container.Type
		declaration = formatRequestLimit(container.Requests, container.Limits)
	}
	writeTableRow(output, []string{controller.Workload.Namespace, workloadLabel(controller.Workload), controller.Source, fmt.Sprintf("%d/%d", controller.Desired, controller.Ready), identity, declaration, formatQuantity(controller.PodLevelRequests), formatQuantity(controller.Overhead), controller.TemplateDigest, schedulingSummary(&controller.Scheduling), strconv.FormatBool(controller.ShortLived), rawReportList(controller.OwnerWarnings)})
}

func writeControllerReportRow(output *strings.Builder, controller *ControllerObservation, container *DeclaredContainer) {
	identity, declaration := "n/a", "n/a"
	if container != nil {
		identity = container.Name + "/" + container.Type
		declaration = formatRequestLimit(container.Requests, container.Limits)
	}
	writeTableRow(output, []string{controller.Workload.Namespace, workloadLabel(controller.Workload), fmt.Sprintf("%d/%d", controller.Desired, controller.Ready), identity, declaration, formatQuantity(controller.PodLevelRequests), formatQuantity(controller.Overhead), controller.TemplateDigest, schedulingSummary(&controller.Scheduling), strconv.FormatBool(controller.ShortLived)})
}

func schedulingSummary(value *SchedulingProjection) string {
	parts := []string{
		"search-toleration=" + strconv.FormatBool(value.ToleratesSearch),
		"distinct-host=" + strconv.FormatBool(value.RequiresDistinctHost),
		"persistent-volume=" + strconv.FormatBool(value.HasPersistentVolume),
	}
	if len(value.ReferencedTopologyKeys) != 0 {
		parts = append(parts, "topology="+strings.Join(value.ReferencedTopologyKeys, ","))
	}
	if len(value.UnsupportedRequired) != 0 {
		parts = append(parts, "unsupported="+strings.Join(value.UnsupportedRequired, ","))
	}
	if len(value.SoftConstraintWarnings) != 0 {
		parts = append(parts, "soft-warnings="+strings.Join(value.SoftConstraintWarnings, ","))
	}
	return strings.Join(parts, "; ")
}

func formatDecisionProposal(value *Decision) string {
	cpu := formatPointerCPU(value.CPU.ProposedRequestMilliCPU) + "/" + formatPointerCPU(value.CPU.ProposedLimitMilliCPU)
	memory := formatPointerMemory(value.Memory.ProposedRequestBytes) + "/" + formatPointerMemory(value.Memory.ProposedLimitBytes)
	return "CPU " + cpu + "; memory " + memory
}

func formatShortLived(value *PolicyEntry) string {
	if !value.ShortLived {
		return "false/n-a"
	}
	if value.ShortLivedFitConcurrency == nil {
		return "true/missing"
	}
	return "true/" + strconv.FormatInt(int64(*value.ShortLivedFitConcurrency), 10)
}

func formatRequestLimit(request, limit Quantity) string {
	return "request " + formatQuantity(request) + "; limit " + formatQuantity(limit)
}

func formatQuantity(value Quantity) string {
	return formatPointerCPU(value.MilliCPU) + " / " + formatPointerMemory(value.MemoryBytes)
}

func formatPointerCPU(value *int64) string {
	if value == nil {
		return "n/a"
	}
	return formatCPU(*value)
}

func formatPointerMemory(value *int64) string {
	if value == nil {
		return "n/a"
	}
	return formatMemory(*value)
}

func formatCPU(value int64) string { return strconv.FormatInt(value, 10) + "m" }

func formatObservedCPU(value int64, validSlots int) string {
	if validSlots == 0 {
		return "n/a"
	}
	return formatCPU(value)
}

func formatMemory(value int64) string {
	if value%reportMiB == 0 {
		return strconv.FormatInt(value/reportMiB, 10) + "Mi"
	}
	return strconv.FormatInt(value, 10) + "B"
}

func formatObservedMemory(value int64, validSlots int) string {
	if validSlots == 0 {
		return "n/a"
	}
	return formatMemory(value)
}

func formatPercent(value float64) string { return strconv.FormatFloat(value*100, 'f', 2, 64) + "%" }

func reportList(values []string) string {
	values = sortedUniqueReport(values)
	if len(values) == 0 {
		return "none"
	}
	escaped := make([]string, len(values))
	for index := range values {
		escaped[index] = markdownCell(values[index])
	}
	return strings.Join(escaped, ", ")
}

func rawReportList(values []string) string {
	values = sortedUniqueReport(values)
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}

func writeTableRow(output *strings.Builder, values []string) {
	output.WriteString("| ")
	for index, value := range values {
		if index != 0 {
			output.WriteString(" | ")
		}
		output.WriteString(markdownCell(value))
	}
	output.WriteString(" |\n")
}

//nolint:cyclop // Escaping is explicit per Markdown, HTML, terminal, and control character class.
func markdownCell(value string) string {
	value = stripTerminalSequences(value)
	var result strings.Builder
	for index := 0; index < len(value); {
		character, size := utf8.DecodeRuneInString(value[index:])
		if character == utf8.RuneError && size == 1 {
			writeByteEscape(&result, value[index])
			index++
			continue
		}
		index += size
		switch character {
		case '\n':
			result.WriteString(`\n`)
		case '\r':
			result.WriteString(`\r`)
		case '\t':
			result.WriteString(`\t`)
		case '\\':
			result.WriteString(`\\`)
		case '|':
			result.WriteString(`\|`)
		case '<':
			result.WriteString("&lt;")
		case '>':
			result.WriteString("&gt;")
		case '&':
			result.WriteString("&amp;")
		case '*', '_', '[', ']', '(', ')', '#', '+', '-', '!', '`', '{', '}':
			result.WriteByte('\\')
			result.WriteRune(character)
		default:
			if unicode.IsControl(character) || unicode.Is(unicode.Cf, character) {
				writeRuneEscape(&result, character)
			} else {
				result.WriteRune(character)
			}
		}
	}
	return result.String()
}

func writeByteEscape(output *strings.Builder, value byte) {
	output.WriteString(`\x`)
	if value < 0x10 {
		output.WriteByte('0')
	}
	output.WriteString(strconv.FormatUint(uint64(value), 16))
}

func writeRuneEscape(output *strings.Builder, value rune) {
	width := 4
	prefix := `\u`
	if value > 0xffff {
		width = 8
		prefix = `\U`
	}
	output.WriteString(prefix)
	hex := strconv.FormatInt(int64(value), 16)
	for padding := len(hex); padding < width; padding++ {
		output.WriteByte('0')
	}
	output.WriteString(hex)
}

//nolint:cyclop // CSI and OSC parsing is intentionally small and explicit.
func stripTerminalSequences(value string) string {
	var output strings.Builder
	for index := 0; index < len(value); {
		if value[index] != 0x1b {
			_, size := utf8.DecodeRuneInString(value[index:])
			output.WriteString(value[index : index+size])
			index += size
			continue
		}
		index++
		if index >= len(value) {
			break
		}
		switch value[index] {
		case '[':
			index++
			for index < len(value) {
				final := value[index]
				index++
				if final >= 0x40 && final <= 0x7e {
					break
				}
			}
		case ']':
			index++
			for index < len(value) {
				if value[index] == 0x07 {
					index++
					break
				}
				if value[index] == 0x1b && index+1 < len(value) && value[index+1] == '\\' {
					index += 2
					break
				}
				index++
			}
		default:
			index++
		}
	}
	return output.String()
}

func writeComplete(writer io.Writer, value string) error {
	written, err := io.WriteString(writer, value)
	if err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if written != len(value) {
		return io.ErrShortWrite
	}
	return nil
}

func sortedUniqueReport(values []string) []string {
	result := slices.Clone(values)
	sort.Strings(result)
	return slices.Compact(result)
}

func policyKeyLess(left, right *PolicyKey) bool {
	leftValues := []string{left.Namespace, left.ControllerKind, left.ControllerName, left.ContainerName, left.ContainerType}
	rightValues := []string{right.Namespace, right.ControllerKind, right.ControllerName, right.ContainerName, right.ContainerType}
	for index := range leftValues {
		if leftValues[index] != rightValues[index] {
			return leftValues[index] < rightValues[index]
		}
	}
	return false
}

func workloadLess(left, right WorkloadRef) bool {
	if left.Namespace != right.Namespace {
		return left.Namespace < right.Namespace
	}
	if left.ControllerKind != right.ControllerKind {
		return left.ControllerKind < right.ControllerKind
	}
	return left.ControllerName < right.ControllerName
}

func workloadLabel(value WorkloadRef) string {
	return value.ControllerKind + "/" + value.ControllerName
}

func boolInt32(value bool) int32 {
	if value {
		return 1
	}
	return 0
}

func cloneDeclaredContainers(values []DeclaredContainer) []DeclaredContainer {
	result := make([]DeclaredContainer, len(values))
	for index := range values {
		result[index] = DeclaredContainer{Name: values[index].Name, Type: values[index].Type, Requests: cloneQuantity(values[index].Requests), Limits: cloneQuantity(values[index].Limits)}
	}
	return result
}

func cloneScheduling(value *SchedulingProjection) SchedulingProjection {
	result := *value
	result.RequiredNodeTerms = make([][]NodeRequirement, len(value.RequiredNodeTerms))
	for term := range value.RequiredNodeTerms {
		result.RequiredNodeTerms[term] = make([]NodeRequirement, len(value.RequiredNodeTerms[term]))
		for requirement := range value.RequiredNodeTerms[term] {
			result.RequiredNodeTerms[term][requirement] = value.RequiredNodeTerms[term][requirement]
			result.RequiredNodeTerms[term][requirement].Values = slices.Clone(value.RequiredNodeTerms[term][requirement].Values)
		}
	}
	result.ReferencedTopologyKeys = slices.Clone(value.ReferencedTopologyKeys)
	result.UnsupportedRequired = slices.Clone(value.UnsupportedRequired)
	result.SoftConstraintWarnings = slices.Clone(value.SoftConstraintWarnings)
	return result
}

func clonePodSchedulerRequests(values []PodSchedulerRequest) []PodSchedulerRequest {
	result := make([]PodSchedulerRequest, len(values))
	for index := range values {
		result[index] = values[index]
		result[index].Effective = cloneQuantity(values[index].Effective)
	}
	return result
}

func cloneNodeObservations(values []NodeObservation) []NodeObservation {
	result := make([]NodeObservation, len(values))
	for index := range values {
		result[index] = values[index]
		result[index].Allocatable = cloneQuantity(values[index].Allocatable)
		result[index].Topology = make(map[string]string, len(values[index].Topology))
		for key, value := range values[index].Topology {
			result[index].Topology[key] = value
		}
	}
	return result
}

func cloneInventory(value *Inventory) Inventory {
	result := Inventory{PodSchedulerRequests: clonePodSchedulerRequests(value.PodSchedulerRequests), Nodes: cloneNodeObservations(value.Nodes), OwnerWarnings: slices.Clone(value.OwnerWarnings)}
	result.Controllers = make([]InventoryController, len(value.Controllers))
	for index := range value.Controllers {
		result.Controllers[index] = value.Controllers[index]
		result.Controllers[index].Containers = cloneDeclaredContainers(value.Controllers[index].Containers)
		result.Controllers[index].Scheduling = cloneScheduling(&value.Controllers[index].Scheduling)
		result.Controllers[index].PodLevelRequests = cloneQuantity(value.Controllers[index].PodLevelRequests)
		result.Controllers[index].Overhead = cloneQuantity(value.Controllers[index].Overhead)
		result.Controllers[index].OwnerWarnings = slices.Clone(value.Controllers[index].OwnerWarnings)
	}
	return result
}

func cloneFitResult(value FitResult) FitResult {
	result := FitResult{Status: value.Status, BlockedReasons: slices.Clone(value.BlockedReasons), Scenarios: make([]FitScenario, len(value.Scenarios))}
	for scenarioIndex := range value.Scenarios {
		source := value.Scenarios[scenarioIndex]
		target := &result.Scenarios[scenarioIndex]
		target.SurvivingCoreNodes = slices.Clone(source.SurvivingCoreNodes)
		target.RemovedCoreNodes = slices.Clone(source.RemovedCoreNodes)
		target.BlockedReasons = slices.Clone(source.BlockedReasons)
		target.Nodes = make([]FitNode, len(source.Nodes))
		for index := range source.Nodes {
			target.Nodes[index] = source.Nodes[index]
			target.Nodes[index].Allocatable = cloneQuantity(source.Nodes[index].Allocatable)
			target.Nodes[index].Requested = cloneQuantity(source.Nodes[index].Requested)
			target.Nodes[index].Free = cloneQuantity(source.Nodes[index].Free)
		}
		target.Placements = make([]FitPlacement, len(source.Placements))
		for index := range source.Placements {
			target.Placements[index] = source.Placements[index]
			target.Placements[index].Effective = cloneQuantity(source.Placements[index].Effective)
		}
	}
	return result
}

func cloneAndSortCapacity(value CapacityAnalysis) CapacityAnalysis {
	result := CapacityAnalysis{Nodes: slices.Clone(value.Nodes), Pools: slices.Clone(value.Pools)}
	sort.Slice(result.Nodes, func(left, right int) bool { return result.Nodes[left].Name < result.Nodes[right].Name })
	sort.Slice(result.Pools, func(left, right int) bool { return result.Pools[left].Name < result.Pools[right].Name })
	return result
}
