package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

const (
	cloudGuardianSchema           = "cloudguardian.vke-sizing/v1"
	cloudGuardianMaxDocumentBytes = 32 << 20
	cloudGuardianSamples          = 289
)

type exportOptions struct {
	input, policy, window, output                       string
	connectorAccountKey, clusterID, sourcePool, poolID  string
	planID                                              string
	targetNodeCount, providerMinCount, providerMaxCount int64
	poolAutoScaler                                      bool
}

func newExportCommand() *cobra.Command {
	options := exportOptions{}
	command := &cobra.Command{
		Use:   "export",
		Short: "Export reviewed evidence for Cloud Guardian VKE sizing",
		RunE: func(command *cobra.Command, _ []string) error {
			return runExport(command, &options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.input, "input", "", "Exact private NDJSON input path")
	flags.StringVar(&options.policy, "policy", "", "Exact reviewed policy path")
	flags.StringVar(&options.window, "window", "", "Evidence window (latest-complete-24h)")
	flags.StringVar(&options.connectorAccountKey, "connector-account-key", "", "Exact Cloud Guardian Vultr account key")
	flags.StringVar(&options.clusterID, "cluster-id", "", "Exact Vultr cluster ID")
	flags.StringVar(&options.sourcePool, "source-pool", "", "Exact observed Kubernetes node-pool label")
	flags.StringVar(&options.poolID, "pool-id", "", "Exact Vultr node-pool ID")
	flags.StringVar(&options.planID, "plan-id", "", "Exact observed Vultr plan ID")
	flags.Int64Var(&options.targetNodeCount, "target-node-count", 0, "Reviewed target node count")
	flags.Int64Var(&options.providerMinCount, "provider-min-node-count", 0, "Observed Vultr minimum node count")
	flags.Int64Var(&options.providerMaxCount, "provider-max-node-count", 0, "Observed Vultr maximum node count")
	flags.BoolVar(&options.poolAutoScaler, "pool-auto-scaler", false, "Observed Vultr pool autoscaler state")
	flags.StringVar(&options.output, "output", "", "Exact private Cloud Guardian JSON output path")
	for _, name := range []string{"input", "policy", "window", "connector-account-key", "cluster-id", "source-pool", "pool-id", "plan-id", "target-node-count", "provider-min-node-count", "provider-max-node-count", "output"} {
		mustMarkFlagRequired(command, name)
	}
	return command
}

//nolint:cyclop // The command validates every external identity and bound before reading evidence.
func runExport(command *cobra.Command, options *exportOptions) error {
	if options.window != latestCompleteWindow {
		return errors.New("export window must be latest-complete-24h")
	}
	for label, value := range map[string]string{
		"connector account key": options.connectorAccountKey, "cluster ID": options.clusterID,
		"source pool": options.sourcePool, "pool ID": options.poolID, "plan ID": options.planID,
	} {
		if !validExportIdentity(value) {
			return fmt.Errorf("%s must be an exact non-empty identity", label)
		}
	}
	if options.providerMinCount < 0 || options.providerMaxCount < options.providerMinCount || options.providerMaxCount > 1000 ||
		options.targetNodeCount < options.providerMinCount || options.targetNodeCount > options.providerMaxCount {
		return errors.New("target and provider node bounds are invalid")
	}
	outputPath, err := validateExplicitPath(options.output, false)
	if err != nil {
		return fmt.Errorf("validate export output: %w", err)
	}
	evidence, err := readEvidenceFile(options.input)
	if err != nil {
		return err
	}
	policy, policyDigest, err := loadPolicyAndDigest(options.policy)
	if err != nil {
		return err
	}
	cohort, err := newestEvidenceCohort(evidence.samples)
	if err != nil {
		return err
	}
	document, err := buildCloudGuardianEvidence(cohort, policy, evidence.digest, policyDigest, options)
	if err != nil {
		return err
	}
	data, err := json.Marshal(document)
	if err != nil {
		return errors.New("encode Cloud Guardian evidence")
	}
	if len(data)+1 > cloudGuardianMaxDocumentBytes {
		return errors.New("cloud Guardian evidence exceeds 32 MiB")
	}
	if outputErr := writePrivateOutputAtomically(outputPath, func(writer io.Writer) error {
		_, writeErr := writer.Write(append(data, '\n'))
		if writeErr != nil {
			return fmt.Errorf("write encoded evidence: %w", writeErr)
		}
		return nil
	}); outputErr != nil {
		return fmt.Errorf("write Cloud Guardian evidence: %w", outputErr)
	}
	_, err = fmt.Fprintf(command.OutOrStdout(), "samples=%d workloads=%d nodes=%d output=%s\n", document.SampleCount, len(document.Workloads), len(document.Nodes), outputPath)
	if err != nil {
		return fmt.Errorf("write export summary: %w", err)
	}
	return nil
}

//nolint:tagliatelle // This is the exact external Cloud Guardian snake-case JSON contract.
type cloudGuardianEvidence struct {
	Schema               string                  `json:"schema"`
	ClusterUID           string                  `json:"cluster_uid"`
	ConnectorAccountKey  string                  `json:"connector_account_key"`
	ClusterID            string                  `json:"cluster_id"`
	PoolID               string                  `json:"pool_id"`
	ObservedPlanID       string                  `json:"observed_plan_id"`
	ObservedNodeCount    int64                   `json:"observed_node_count"`
	WindowStart          time.Time               `json:"window_start"`
	WindowEnd            time.Time               `json:"window_end"`
	IntervalSeconds      int64                   `json:"interval_seconds"`
	SampleCount          int                     `json:"sample_count"`
	ExpectedSampleCount  int                     `json:"expected_sample_count"`
	TargetNodeCount      int64                   `json:"target_node_count"`
	PoolAutoScaler       bool                    `json:"pool_auto_scaler"`
	ProviderMinNodeCount int64                   `json:"provider_min_node_count"`
	ProviderMaxNodeCount int64                   `json:"provider_max_node_count"`
	SampleTimestamps     []time.Time             `json:"sample_timestamps"`
	SurvivorNodeKeys     []string                `json:"survivor_node_keys"`
	Workloads            []cloudGuardianWorkload `json:"workloads"`
	Nodes                []cloudGuardianNode     `json:"nodes"`
}

//nolint:tagliatelle // This is the exact external Cloud Guardian snake-case JSON contract.
type cloudGuardianWorkload struct {
	Namespace                  string                  `json:"namespace"`
	ControllerKind             string                  `json:"controller_kind"`
	ControllerName             string                  `json:"controller_name"`
	ContainerName              string                  `json:"container_name"`
	ContainerType              string                  `json:"container_type"`
	PodRequestCPUMillicores    *int64                  `json:"pod_request_cpu_millicores"`
	PodRequestMemoryBytes      *int64                  `json:"pod_request_memory_bytes"`
	PodOverheadCPUMillicores   int64                   `json:"pod_overhead_cpu_millicores"`
	PodOverheadMemoryBytes     int64                   `json:"pod_overhead_memory_bytes"`
	CPUUsageMillicoresBySample []*int64                `json:"cpu_usage_millicores_by_sample"`
	MemoryUsageBytesBySample   []*int64                `json:"memory_usage_bytes_by_sample"`
	RequestCPUMillicores       *int64                  `json:"request_cpu_millicores"`
	RequestMemoryBytes         *int64                  `json:"request_memory_bytes"`
	LimitCPUMillicores         *int64                  `json:"limit_cpu_millicores"`
	LimitMemoryBytes           *int64                  `json:"limit_memory_bytes"`
	DesiredReplicasBySample    []int64                 `json:"desired_replicas_by_sample"`
	ReadyReplicasBySample      []int64                 `json:"ready_replicas_by_sample"`
	TemplateDigestBySample     []string                `json:"template_digest_by_sample"`
	Scheduling                 cloudGuardianScheduling `json:"scheduling"`
}

//nolint:tagliatelle // This is the exact external Cloud Guardian snake-case JSON contract.
type cloudGuardianScheduling struct {
	RequiredNodeTerms              []cloudGuardianNodeSelectorTerm `json:"required_node_terms"`
	RequiredPodAffinity            []any                           `json:"required_pod_affinity"`
	RequiredPodAntiAffinity        []any                           `json:"required_pod_anti_affinity"`
	TopologySpread                 []any                           `json:"topology_spread"`
	PersistentVolumes              []any                           `json:"persistent_volumes"`
	RequiredDevices                []any                           `json:"required_devices"`
	Tolerations                    []any                           `json:"tolerations"`
	UnsupportedRequiredConstraints []any                           `json:"unsupported_required_constraints"`
}

//nolint:tagliatelle // This is the exact external Cloud Guardian snake-case JSON contract.
type cloudGuardianNodeSelectorTerm struct {
	MatchExpressions []cloudGuardianNodeSelectorExpression `json:"match_expressions"`
}

type cloudGuardianNodeSelectorExpression struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values"`
}

//nolint:tagliatelle // This is the exact external Cloud Guardian JSON contract.
type cloudGuardianNode struct {
	NodeKey                  string            `json:"node_key"`
	PoolID                   string            `json:"pool_id"`
	AllocatableCPUMillicores int64             `json:"allocatable_cpu_millicores"`
	AllocatableMemoryBytes   int64             `json:"allocatable_memory_bytes"`
	RequestedCPUMillicores   int64             `json:"requested_cpu_millicores"`
	RequestedMemoryBytes     int64             `json:"requested_memory_bytes"`
	DaemonSetCPUMillicores   int64             `json:"daemonset_cpu_millicores"`
	DaemonSetMemoryBytes     int64             `json:"daemonset_memory_bytes"`
	Labels                   map[string]string `json:"labels"`
	Taints                   []any             `json:"taints"`
}

//nolint:cyclop,funlen,gocyclo // Export is an auditable cross-contract projection and deliberately fails closed.
func buildCloudGuardianEvidence(cohort []vkeprofile.Sample, policy vkeprofile.Policy, rawDigest, policyDigest string, options *exportOptions) (cloudGuardianEvidence, error) {
	if len(cohort) == 0 {
		return cloudGuardianEvidence{}, errors.New("evidence contains no current cohort")
	}
	header := cohort[0].Header
	if header.IntervalSeconds != 300 || header.CollectionEndsAt.Sub(header.CollectionStartedAt) != 24*time.Hour {
		return cloudGuardianEvidence{}, errors.New("newest cohort is not an exact five-minute 24h window")
	}
	_, expected, err := validatePersistedCollection(cohort, &header, 5*time.Minute)
	if err != nil || expected != cloudGuardianSamples || len(cohort) != cloudGuardianSamples {
		return cloudGuardianEvidence{}, errors.New("newest cohort must contain exactly 289 valid samples")
	}
	if policyErr := requireExactPolicy(&policy, &cohort[len(cohort)-1]); policyErr != nil {
		return cloudGuardianEvidence{}, policyErr
	}
	analysis, err := vkeprofile.Analyze(cohort, vkeprofile.AnalysisOptions{Start: header.CollectionStartedAt, End: header.CollectionEndsAt, Interval: 5 * time.Minute})
	if err != nil {
		return cloudGuardianEvidence{}, errors.New("analyze Cloud Guardian cohort")
	}
	inventory, err := vkeprofile.BuildInventory(cohort[len(cohort)-1])
	if err != nil {
		return cloudGuardianEvidence{}, errors.New("build Cloud Guardian fit inventory")
	}
	coverage := minimumCoverage(&analysis, expected)
	decisions, err := vkeprofile.BuildReportDecisions(analysis, policy, vkeprofile.Provenance{
		ClusterUID: header.ClusterUID, Interval: 5 * time.Minute, Start: header.CollectionStartedAt, End: header.CollectionEndsAt,
		SampleCount: len(cohort), ExpectedSamples: expected, MinimumCPUCoverage: coverage.CPUSlots, MinimumMemoryCoverage: coverage.MemorySlots,
		RawEvidenceSHA256: rawDigest, PolicySHA256: policyDigest,
	})
	if err != nil {
		return cloudGuardianEvidence{}, errors.New("build reviewed Cloud Guardian decisions")
	}
	selectedNames, otherPools := []string{}, map[string]struct{}{}
	for _, node := range inventory.Nodes {
		if node.Pool == options.sourcePool {
			selectedNames = append(selectedNames, node.Name)
		} else {
			otherPools[node.Pool] = struct{}{}
		}
	}
	if len(selectedNames) == 0 || len(selectedNames) > 12 || int64(len(selectedNames)) <= options.targetNodeCount {
		return cloudGuardianEvidence{}, errors.New("source pool does not form a bounded scale-down candidate")
	}
	if len(otherPools) > 1 {
		return cloudGuardianEvidence{}, errors.New("evidence has more than one non-target pool")
	}
	searchPool := "__cloudguardian_no_search_pool__"
	for pool := range otherPools {
		searchPool = pool
	}
	sort.Strings(selectedNames)
	fit := vkeprofile.ProjectFit(inventory, decisions, policy, vkeprofile.FitOptions{
		CandidateCoreNodes: selectedNames, SurvivingCoreNodes: int(options.targetNodeCount), CorePool: options.sourcePool, SearchPool: searchPool,
	})
	var chosen *vkeprofile.FitScenario
	for index := range fit.Scenarios {
		if len(fit.Scenarios[index].BlockedReasons) == 0 {
			chosen = &fit.Scenarios[index]
			break
		}
	}
	if chosen == nil {
		return cloudGuardianEvidence{}, errors.New("reviewed workload does not fit an exact survivor set")
	}

	keyByNode := make(map[string]string, len(selectedNames))
	for _, name := range selectedNames {
		keyByNode[name] = opaqueNodeKey(name)
	}
	selectedWorkloads, err := sourcePoolWorkloads(inventory.Controllers, chosen, options.sourcePool)
	if err != nil {
		return cloudGuardianEvidence{}, err
	}
	workloads, err := projectCloudGuardianWorkloads(cohort, selectedWorkloads)
	if err != nil {
		return cloudGuardianEvidence{}, err
	}
	nodes, err := projectCloudGuardianNodes(&cohort[len(cohort)-1], selectedNames, selectedWorkloads, keyByNode, options)
	if err != nil {
		return cloudGuardianEvidence{}, err
	}
	survivors := make([]string, len(chosen.SurvivingCoreNodes))
	for index, name := range chosen.SurvivingCoreNodes {
		key, ok := keyByNode[name]
		if !ok {
			return cloudGuardianEvidence{}, errors.New("fit returned a survivor outside the source pool")
		}
		survivors[index] = key
	}
	sort.Strings(survivors)
	timestamps := make([]time.Time, len(cohort))
	for index := range cohort {
		timestamps[index] = cohort[index].ObservedAt
	}
	return cloudGuardianEvidence{
		Schema: cloudGuardianSchema, ClusterUID: header.ClusterUID, ConnectorAccountKey: options.connectorAccountKey,
		ClusterID: options.clusterID, PoolID: options.poolID, ObservedPlanID: options.planID,
		ObservedNodeCount: int64(len(nodes)), WindowStart: header.CollectionStartedAt, WindowEnd: header.CollectionEndsAt,
		IntervalSeconds: 300, SampleCount: len(cohort), ExpectedSampleCount: expected, TargetNodeCount: options.targetNodeCount,
		PoolAutoScaler: options.poolAutoScaler, ProviderMinNodeCount: options.providerMinCount, ProviderMaxNodeCount: options.providerMaxCount,
		SampleTimestamps: timestamps, SurvivorNodeKeys: survivors, Workloads: workloads, Nodes: nodes,
	}, nil
}

func sourcePoolWorkloads(controllers []vkeprofile.InventoryController, scenario *vkeprofile.FitScenario, sourcePool string) (map[vkeprofile.WorkloadRef]struct{}, error) {
	placements := make(map[vkeprofile.WorkloadRef]map[bool]int)
	for _, placement := range scenario.Placements {
		byPool := placements[placement.Workload]
		if byPool == nil {
			byPool = make(map[bool]int, 2)
			placements[placement.Workload] = byPool
		}
		byPool[nodePoolForScenario(scenario, placement.Node) == sourcePool]++
	}
	selected := make(map[vkeprofile.WorkloadRef]struct{})
	for controllerIndex := range controllers {
		controller := &controllers[controllerIndex]
		if controller.Workload.ControllerKind == "DaemonSet" || controller.Desired == 0 {
			continue
		}
		byPool := placements[controller.Workload]
		if byPool[true] > 0 && byPool[false] > 0 {
			return nil, errors.New("a workload is split across target and non-target pools")
		}
		if byPool[true] == int(controller.Desired) {
			selected[controller.Workload] = struct{}{}
		} else if byPool[false] != int(controller.Desired) {
			return nil, errors.New("fit placement does not match desired replicas")
		}
	}
	return selected, nil
}

func nodePoolForScenario(scenario *vkeprofile.FitScenario, nodeName string) string {
	for _, node := range scenario.Nodes {
		if node.Name == nodeName {
			return node.Pool
		}
	}
	return ""
}

func projectCloudGuardianWorkloads(cohort []vkeprofile.Sample, selected map[vkeprofile.WorkloadRef]struct{}) ([]cloudGuardianWorkload, error) {
	latest := &cohort[len(cohort)-1]
	result := []cloudGuardianWorkload{}
	for controllerIndex := range latest.Controllers {
		controller := &latest.Controllers[controllerIndex]
		if _, ok := selected[controller.Workload]; !ok {
			continue
		}
		scheduling, err := projectCloudGuardianScheduling(&controller.Scheduling)
		if err != nil {
			return nil, err
		}
		for declarationIndex := range controller.Containers {
			declaration := &controller.Containers[declarationIndex]
			containerType := strings.ReplaceAll(declaration.Type, "_", "-")
			workload := cloudGuardianWorkload{
				Namespace: controller.Workload.Namespace, ControllerKind: controller.Workload.ControllerKind,
				ControllerName: controller.Workload.ControllerName, ContainerName: declaration.Name, ContainerType: containerType,
				PodRequestCPUMillicores: cloneInt64(controller.PodLevelRequests.MilliCPU), PodRequestMemoryBytes: cloneInt64(controller.PodLevelRequests.MemoryBytes),
				PodOverheadCPUMillicores: valueOrZero(controller.Overhead.MilliCPU), PodOverheadMemoryBytes: valueOrZero(controller.Overhead.MemoryBytes),
				RequestCPUMillicores: cloneInt64(declaration.Requests.MilliCPU), RequestMemoryBytes: cloneInt64(declaration.Requests.MemoryBytes),
				LimitCPUMillicores: cloneInt64(declaration.Limits.MilliCPU), LimitMemoryBytes: cloneInt64(declaration.Limits.MemoryBytes), Scheduling: scheduling,
			}
			for sampleIndex := range cohort {
				sample := &cohort[sampleIndex]
				observedController, found := findExportController(sample.Controllers, controller.Workload)
				if !found {
					return nil, errors.New("workload disappears within the export cohort")
				}
				cpu, memory := exportUsage(sample, observedController, declaration.Name, declaration.Type)
				workload.CPUUsageMillicoresBySample = append(workload.CPUUsageMillicoresBySample, cpu)
				workload.MemoryUsageBytesBySample = append(workload.MemoryUsageBytesBySample, memory)
				workload.DesiredReplicasBySample = append(workload.DesiredReplicasBySample, int64(observedController.Desired))
				workload.ReadyReplicasBySample = append(workload.ReadyReplicasBySample, int64(observedController.Ready))
				workload.TemplateDigestBySample = append(workload.TemplateDigestBySample, observedController.TemplateDigest)
			}
			result = append(result, workload)
		}
	}
	sort.Slice(result, func(i, j int) bool { return exportWorkloadKey(&result[i]) < exportWorkloadKey(&result[j]) })
	return result, nil
}

func projectCloudGuardianScheduling(value *vkeprofile.SchedulingProjection) (cloudGuardianScheduling, error) {
	if value.RequiresDistinctHost || value.HasPersistentVolume || len(value.UnsupportedRequired) > 0 {
		return cloudGuardianScheduling{}, errors.New("required scheduling constraints are not representable in Cloud Guardian V1")
	}
	result := cloudGuardianScheduling{
		RequiredNodeTerms: []cloudGuardianNodeSelectorTerm{}, RequiredPodAffinity: []any{}, RequiredPodAntiAffinity: []any{},
		TopologySpread: []any{}, PersistentVolumes: []any{}, RequiredDevices: []any{}, Tolerations: []any{}, UnsupportedRequiredConstraints: []any{},
	}
	for _, term := range value.RequiredNodeTerms {
		mapped := cloudGuardianNodeSelectorTerm{MatchExpressions: []cloudGuardianNodeSelectorExpression{}}
		for _, expression := range term {
			if !validExportIdentity(expression.Key) || !containsString([]string{"In", "NotIn", "Exists", "DoesNotExist"}, expression.Operator) {
				return cloudGuardianScheduling{}, errors.New("required node selector is not representable in Cloud Guardian V1")
			}
			values := append([]string(nil), expression.Values...)
			sort.Strings(values)
			mapped.MatchExpressions = append(mapped.MatchExpressions, cloudGuardianNodeSelectorExpression{Key: expression.Key, Operator: expression.Operator, Values: values})
		}
		sort.Slice(mapped.MatchExpressions, func(i, j int) bool {
			return compareExportExpressions(&mapped.MatchExpressions[i], &mapped.MatchExpressions[j]) < 0
		})
		result.RequiredNodeTerms = append(result.RequiredNodeTerms, mapped)
	}
	return result, nil
}

//nolint:cyclop,gocognit,gocyclo // Node/request reconciliation keeps the trust-boundary checks in one auditable projection.
func projectCloudGuardianNodes(latest *vkeprofile.Sample, selectedNames []string, selectedWorkloads map[vkeprofile.WorkloadRef]struct{}, keyByNode map[string]string, options *exportOptions) ([]cloudGuardianNode, error) {
	observations := make(map[string]vkeprofile.NodeObservation, len(latest.Nodes))
	for _, node := range latest.Nodes {
		observations[node.Name] = node
	}
	replicaNodes := make(map[string]string, len(latest.Containers))
	for containerIndex := range latest.Containers {
		container := &latest.Containers[containerIndex]
		if existing := replicaNodes[container.ReplicaKey]; existing != "" && existing != container.NodeName {
			return nil, errors.New("a replica is observed on multiple nodes")
		}
		replicaNodes[container.ReplicaKey] = container.NodeName
	}
	requestedCPU, requestedMemory := map[string]int64{}, map[string]int64{}
	daemonCPU, daemonMemory := map[string]int64{}, map[string]int64{}
	for _, request := range latest.PodSchedulerRequests {
		nodeName := replicaNodes[request.ReplicaKey]
		if _, selected := keyByNode[nodeName]; !selected {
			continue
		}
		if request.Effective.MilliCPU == nil || request.Effective.MemoryBytes == nil || *request.Effective.MilliCPU < 0 || *request.Effective.MemoryBytes < 0 {
			return nil, errors.New("scheduler request is incomplete")
		}
		if request.Workload.ControllerKind != "DaemonSet" {
			if _, included := selectedWorkloads[request.Workload]; !included {
				return nil, errors.New("target-pool scheduler request has no exported workload")
			}
		}
		var ok bool
		requestedCPU[nodeName], ok = addExportQuantity(requestedCPU[nodeName], *request.Effective.MilliCPU)
		if !ok {
			return nil, errors.New("node CPU requests overflow")
		}
		requestedMemory[nodeName], ok = addExportQuantity(requestedMemory[nodeName], *request.Effective.MemoryBytes)
		if !ok {
			return nil, errors.New("node memory requests overflow")
		}
		if request.Workload.ControllerKind == "DaemonSet" {
			daemonCPU[nodeName], _ = addExportQuantity(daemonCPU[nodeName], *request.Effective.MilliCPU)
			daemonMemory[nodeName], _ = addExportQuantity(daemonMemory[nodeName], *request.Effective.MemoryBytes)
		}
	}
	result := make([]cloudGuardianNode, 0, len(selectedNames))
	for _, name := range selectedNames {
		node, ok := observations[name]
		if !ok || node.Allocatable.MilliCPU == nil || node.Allocatable.MemoryBytes == nil || *node.Allocatable.MilliCPU <= 0 || *node.Allocatable.MemoryBytes <= 0 {
			return nil, errors.New("target-pool node has invalid allocatable capacity")
		}
		labels := make(map[string]string, len(node.Topology)+2)
		for key, value := range node.Topology {
			if !validExportIdentity(key) || !validOptionalExportIdentity(value) {
				return nil, errors.New("node topology contains an invalid identity")
			}
			if key != "kubernetes.io/hostname" {
				labels[key] = value
			}
		}
		if len(labels) > 254 {
			return nil, errors.New("node topology exceeds Cloud Guardian bounds")
		}
		labels["kubernetes.io/hostname"] = keyByNode[name]
		labels["cloudguardian.io/pool-role"] = "core"
		result = append(result, cloudGuardianNode{
			NodeKey: keyByNode[name], PoolID: options.poolID, AllocatableCPUMillicores: *node.Allocatable.MilliCPU,
			AllocatableMemoryBytes: *node.Allocatable.MemoryBytes, RequestedCPUMillicores: requestedCPU[name], RequestedMemoryBytes: requestedMemory[name],
			DaemonSetCPUMillicores: daemonCPU[name], DaemonSetMemoryBytes: daemonMemory[name], Labels: labels, Taints: []any{},
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].NodeKey < result[j].NodeKey })
	return result, nil
}

//nolint:cyclop // Independent CPU/memory completeness mirrors the profiler's analysis semantics exactly.
func exportUsage(sample *vkeprofile.Sample, controller *vkeprofile.ControllerObservation, name, containerType string) (cpuResult, memoryResult *int64) {
	ready, cpuCount, memoryCount := 0, 0, 0
	var cpuMax, memoryMax int64
	for observationIndex := range sample.Containers {
		observation := &sample.Containers[observationIndex]
		if observation.Workload != controller.Workload || observation.ContainerName != name || observation.ContainerType != containerType || observation.TemplateDigest != controller.TemplateDigest || !observation.Ready {
			continue
		}
		ready++
		if observation.Usage.MilliCPU != nil {
			if cpuCount == 0 || *observation.Usage.MilliCPU > cpuMax {
				cpuMax = *observation.Usage.MilliCPU
			}
			cpuCount++
		}
		if observation.Usage.MemoryBytes != nil {
			if memoryCount == 0 || *observation.Usage.MemoryBytes > memoryMax {
				memoryMax = *observation.Usage.MemoryBytes
			}
			memoryCount++
		}
	}
	complete := controller.Desired > 0 && controller.Ready == controller.Desired && ready == int(controller.Desired)
	if complete && cpuCount == ready {
		cpuResult = cloneInt64(&cpuMax)
	}
	if complete && memoryCount == ready {
		memoryResult = cloneInt64(&memoryMax)
	}
	return cpuResult, memoryResult
}

func findExportController(values []vkeprofile.ControllerObservation, key vkeprofile.WorkloadRef) (*vkeprofile.ControllerObservation, bool) {
	for index := range values {
		if values[index].Workload == key {
			return &values[index], true
		}
	}
	return nil, false
}

func opaqueNodeKey(name string) string {
	digest := sha256.Sum256([]byte(name))
	return "sha256:" + hex.EncodeToString(digest[:])
}

func exportWorkloadKey(value *cloudGuardianWorkload) string {
	return strings.Join([]string{value.Namespace, value.ControllerKind, value.ControllerName, value.ContainerName, value.ContainerType}, "\x00")
}

func compareExportExpressions(left, right *cloudGuardianNodeSelectorExpression) int {
	if left.Key != right.Key {
		return strings.Compare(left.Key, right.Key)
	}
	if left.Operator != right.Operator {
		return strings.Compare(left.Operator, right.Operator)
	}
	return slices.Compare(left.Values, right.Values)
}

func validExportIdentity(value string) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= 256
}

func validOptionalExportIdentity(value string) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= 256
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copyOfValue := *value
	return &copyOfValue
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func addExportQuantity(left, right int64) (int64, bool) {
	if left < 0 || right < 0 || left > int64(^uint64(0)>>1)-right {
		return 0, false
	}
	return left + right, true
}
