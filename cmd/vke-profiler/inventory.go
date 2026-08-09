package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

type inventoryOptions struct {
	kubeconfig    string
	context       string
	output        string
	policy        string
	compareMatrix string
}

func newInventoryCommand(deps commandDeps) *cobra.Command {
	options := inventoryOptions{}
	command := &cobra.Command{
		Use:   "inventory",
		Short: "Capture a read-only workload inventory",
		RunE: func(command *cobra.Command, _ []string) error {
			return runInventory(command, deps, &options)
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.kubeconfig, "kubeconfig", "", "Path to the kubeconfig")
	flags.StringVar(&options.context, "context", "", "Exact kubeconfig context name")
	flags.StringVar(&options.output, "output", "", "Exact private inventory output path")
	flags.StringVar(&options.policy, "policy", "", "Optional reviewed policy path")
	flags.StringVar(&options.compareMatrix, "compare-matrix", "", "Optional committed matrix path")
	mustMarkFlagRequired(command, "kubeconfig")
	mustMarkFlagRequired(command, "context")
	mustMarkFlagRequired(command, "output")
	return command
}

//nolint:cyclop // Inventory preflight keeps every read, exact-diff, and private-output gate explicit.
func runInventory(command *cobra.Command, deps commandDeps, options *inventoryOptions) error {
	config, err := loadRESTConfig(options.kubeconfig, options.context)
	if err != nil {
		return err
	}
	outputPath, err := validateExplicitPath(options.output, false)
	if err != nil {
		return fmt.Errorf("validate output: %w", err)
	}
	collector, err := deps.NewCollector(config)
	if err != nil {
		return publicError(err)
	}
	collector.Header.IntervalSeconds = int64(defaultCollectionInterval.Seconds())
	sample, err := collector.Collect(command.Context(), []string{allNamespacesScope})
	if err != nil {
		return publicError(fmt.Errorf("inventory preflight: %w", err))
	}
	inventory, err := vkeprofile.BuildInventory(sample)
	if err != nil {
		return publicError(errors.New("build normalized inventory"))
	}
	liveKeys := inventoryPolicyKeys(&inventory)
	if options.policy != "" {
		policy, loadErr := loadPolicyFile(options.policy)
		if loadErr != nil {
			return loadErr
		}
		if diffErr := compareExactKeys(liveKeys, policyKeys(policy)); diffErr != nil {
			return fmt.Errorf("policy exact-diff: %w", diffErr)
		}
	}
	if options.compareMatrix != "" {
		matrixKeys, loadErr := loadMatrixKeys(options.compareMatrix)
		if loadErr != nil {
			return loadErr
		}
		if diffErr := compareExactKeys(liveKeys, matrixKeys); diffErr != nil {
			return fmt.Errorf("matrix exact-diff: %w", diffErr)
		}
	}
	file, err := createPrivateOutput(outputPath)
	if err != nil {
		return fmt.Errorf("open inventory output: %w", err)
	}
	renderErr := vkeprofile.RenderInventory(file, inventory)
	closeErr := file.Close()
	if renderErr != nil || closeErr != nil {
		return errors.Join(renderErr, closeErr)
	}
	_, err = fmt.Fprintf(command.OutOrStdout(), "cluster_uid=%s controllers=%d output=%s\n", sample.Header.ClusterUID, len(inventory.Controllers), outputPath)
	if err != nil {
		return fmt.Errorf("write inventory summary: %w", err)
	}
	return nil
}

const defaultCollectionInterval = 5 * time.Minute

func inventoryPolicyKeys(inventory *vkeprofile.Inventory) []vkeprofile.PolicyKey {
	keys := make([]vkeprofile.PolicyKey, 0)
	for controllerIndex := range inventory.Controllers {
		controller := &inventory.Controllers[controllerIndex]
		for _, container := range controller.Containers {
			keys = append(keys, vkeprofile.PolicyKey{
				Namespace: controller.Workload.Namespace, ControllerKind: controller.Workload.ControllerKind,
				ControllerName: controller.Workload.ControllerName, ContainerName: container.Name, ContainerType: container.Type,
			})
		}
	}
	sortPolicyKeys(keys)
	return keys
}

func policyKeys(policy vkeprofile.Policy) []vkeprofile.PolicyKey {
	keys := make([]vkeprofile.PolicyKey, len(policy.Entries))
	for index := range policy.Entries {
		keys[index] = policy.Entries[index].Key
	}
	sortPolicyKeys(keys)
	return keys
}

func loadPolicyFile(path string) (vkeprofile.Policy, error) {
	file, err := openBoundedInput(path, maxAuxiliaryInputBytes)
	if err != nil {
		return vkeprofile.Policy{}, fmt.Errorf("open policy: %w", err)
	}
	policy, loadErr := vkeprofile.LoadPolicy(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	closeErr := file.Close()
	if loadErr != nil || closeErr != nil {
		return vkeprofile.Policy{}, publicError(errors.Join(loadErr, closeErr))
	}
	return policy, nil
}

func loadMatrixKeys(path string) ([]vkeprofile.PolicyKey, error) {
	file, err := openBoundedInput(path, maxAuxiliaryInputBytes)
	if err != nil {
		return nil, fmt.Errorf("open matrix: %w", err)
	}
	scanner := bufio.NewScanner(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	scanner.Buffer(make([]byte, 4096), 64<<10)
	keys := make([]vkeprofile.PolicyKey, 0)
	for scanner.Scan() {
		fields := splitMatrixRow(scanner.Text())
		if len(fields) != 5 || fields[0] == "namespace" || strings.Trim(fields[0], "-") == "" {
			continue
		}
		keys = append(keys, vkeprofile.PolicyKey{Namespace: fields[0], ControllerKind: fields[1], ControllerName: fields[2], ContainerName: fields[3], ContainerType: fields[4]})
	}
	readErr := scanner.Err()
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(errors.New("read bounded matrix"), readErr, closeErr)
	}
	if len(keys) == 0 {
		return nil, errors.New("matrix contains no exact policy keys")
	}
	sortPolicyKeys(keys)
	return keys, nil
}

func splitMatrixRow(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil
	}
	parts := strings.Split(strings.Trim(line, "|"), "|")
	for index := range parts {
		parts[index] = strings.TrimSpace(parts[index])
	}
	return parts
}

func compareExactKeys(live, reviewed []vkeprofile.PolicyKey) error {
	liveSet, reviewedSet := make(map[vkeprofile.PolicyKey]struct{}, len(live)), make(map[vkeprofile.PolicyKey]struct{}, len(reviewed))
	for _, key := range live {
		liveSet[key] = struct{}{}
	}
	for _, key := range reviewed {
		reviewedSet[key] = struct{}{}
	}
	missing, stale := 0, 0
	for key := range liveSet {
		if _, ok := reviewedSet[key]; !ok {
			missing++
		}
	}
	for key := range reviewedSet {
		if _, ok := liveSet[key]; !ok {
			stale++
		}
	}
	if missing != 0 || stale != 0 || len(reviewedSet) != len(reviewed) {
		return fmt.Errorf("missing live key count=%d; stale key count=%d; duplicate count=%d", missing, stale, len(reviewed)-len(reviewedSet))
	}
	return nil
}

func sortPolicyKeys(keys []vkeprofile.PolicyKey) {
	sort.Slice(keys, func(left, right int) bool { return policyKeyString(&keys[left]) < policyKeyString(&keys[right]) })
}

func policyKeyString(key *vkeprofile.PolicyKey) string {
	return strings.Join([]string{key.Namespace, key.ControllerKind, key.ControllerName, key.ContainerName, key.ContainerType}, "\x00")
}
