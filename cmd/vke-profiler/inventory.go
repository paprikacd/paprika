package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"

	"github.com/benebsworth/paprika/internal/vkeprofile"
)

type inventoryOptions struct {
	kubeconfig    string
	context       string
	output        string
	policy        string
	compareMatrix string
	allowOIDCExec bool
	oidcHelper    string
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
	flags.BoolVar(&options.allowOIDCExec, "allow-oidc-exec", false, "Allow the strictly verified kubelogin OIDC credential helper")
	flags.StringVar(&options.oidcHelper, "oidc-helper", "", "Exact private path to the reviewed kubelogin executable")
	mustMarkFlagRequired(command, "kubeconfig")
	mustMarkFlagRequired(command, "context")
	mustMarkFlagRequired(command, "output")
	return command
}

//nolint:cyclop // Inventory preflight keeps every read, exact-diff, and private-output gate explicit.
func runInventory(command *cobra.Command, deps commandDeps, options *inventoryOptions) (returnErr error) {
	if options.oidcHelper != "" && !options.allowOIDCExec {
		return errors.New("--oidc-helper requires --allow-oidc-exec")
	}
	config, runnerCleanup, err := loadRESTConfigWithRunner(options.kubeconfig, options.context, kubeconfigLoadOptions{
		allowOIDCExec: options.allowOIDCExec,
		oidcHelper:    options.oidcHelper,
		oidcExec:      deps.OIDCExec,
	})
	if err != nil {
		return err
	}
	if runnerCleanup != nil {
		defer func() { returnErr = errors.Join(returnErr, runnerCleanup()) }()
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
		return errors.New("build normalized inventory")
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
	if outputErr := writePrivateOutputAtomically(outputPath, func(writer io.Writer) error {
		return vkeprofile.RenderInventory(writer, inventory)
	}); outputErr != nil {
		return fmt.Errorf("write complete inventory output: %w", outputErr)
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
		return vkeprofile.Policy{}, errors.Join(errors.New("policy validation failed"), closeErr)
	}
	return policy, nil
}

//nolint:cyclop,gocognit,gocyclo // Generated and legacy table parsing keeps every format and identity gate explicit.
func loadMatrixKeys(path string) ([]vkeprofile.PolicyKey, error) {
	file, err := openBoundedInput(path, maxAuxiliaryInputBytes)
	if err != nil {
		return nil, fmt.Errorf("open matrix: %w", err)
	}
	scanner := bufio.NewScanner(io.LimitReader(file, maxAuxiliaryInputBytes+1))
	scanner.Buffer(make([]byte, 4096), 64<<10)
	keys := make([]vkeprofile.PolicyKey, 0)
	seen := make(map[vkeprofile.PolicyKey]struct{})
	format := ""
	inSizingMatrix := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "## ") {
			if inSizingMatrix && line != "## Workload sizing matrix" {
				break
			}
			inSizingMatrix = line == "## Workload sizing matrix"
			continue
		}
		fields, splitErr := splitMatrixRow(line)
		if splitErr != nil {
			return nil, splitErr
		}
		if len(fields) == 0 {
			continue
		}
		if format == "" && inSizingMatrix && isGeneratedMatrixHeader(fields) {
			format = "generated"
			continue
		}
		if format == "" && isLegacyMatrixHeader(fields) {
			format = "legacy"
			continue
		}
		if format == "" || isMatrixSeparator(fields) {
			continue
		}
		var key vkeprofile.PolicyKey
		var parseErr error
		switch format {
		case "generated":
			if len(fields) != 20 {
				return nil, fmt.Errorf("generated matrix row has %d columns, want 20", len(fields))
			}
			if fields[0] == "n/a" && fields[1] == "n/a" && fields[2] == "n/a" {
				continue
			}
			key, parseErr = generatedMatrixKey(fields[0], fields[1], fields[2])
		case "legacy":
			if len(fields) != 5 {
				return nil, fmt.Errorf("legacy matrix row has %d columns, want 5", len(fields))
			}
			key = vkeprofile.PolicyKey{Namespace: fields[0], ControllerKind: fields[1], ControllerName: fields[2], ContainerName: fields[3], ContainerType: fields[4]}
			parseErr = validateMatrixKey(&key)
		}
		if parseErr != nil {
			return nil, parseErr
		}
		if _, duplicate := seen[key]; duplicate {
			return nil, fmt.Errorf("matrix contains duplicate key %s", policyKeyString(&key))
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	readErr := scanner.Err()
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(errors.New("read bounded matrix"), readErr, closeErr)
	}
	if format == "" {
		return nil, errors.New("matrix contains no recognized exact-key table")
	}
	sortPolicyKeys(keys)
	return keys, nil
}

func splitMatrixRow(line string) ([]string, error) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil, nil
	}
	content := line[1 : len(line)-1]
	parts := make([]string, 0, 20)
	var cell strings.Builder
	for index := 0; index < len(content); index++ {
		if content[index] == '\\' {
			if index+1 >= len(content) {
				return nil, errors.New("matrix row has dangling escape")
			}
			cell.WriteByte(content[index])
			index++
			cell.WriteByte(content[index])
			continue
		}
		if content[index] == '|' {
			parts = append(parts, strings.TrimSpace(cell.String()))
			cell.Reset()
			continue
		}
		cell.WriteByte(content[index])
	}
	parts = append(parts, strings.TrimSpace(cell.String()))
	return parts, nil
}

func isGeneratedMatrixHeader(fields []string) bool {
	return len(fields) == 20 && fields[0] == "namespace" && fields[1] == "controller" && fields[2] == "container/type"
}

func isLegacyMatrixHeader(fields []string) bool {
	return len(fields) == 5 && slices.Equal(fields, []string{"namespace", "controller_kind", "controller_name", "container_name", "container_type"})
}

func isMatrixSeparator(fields []string) bool {
	for index := range fields {
		if strings.Trim(fields[index], "-: ") != "" {
			return false
		}
	}
	return len(fields) > 0
}

//nolint:cyclop // Identity unescaping and strict Kind/Name and Name/Type checks are intentionally explicit.
func generatedMatrixKey(namespace, controller, container string) (vkeprofile.PolicyKey, error) {
	namespace, err := unescapeMatrixIdentity(namespace)
	if err != nil {
		return vkeprofile.PolicyKey{}, fmt.Errorf("matrix namespace: %w", err)
	}
	controller, err = unescapeMatrixIdentity(controller)
	if err != nil {
		return vkeprofile.PolicyKey{}, fmt.Errorf("matrix controller: %w", err)
	}
	container, err = unescapeMatrixIdentity(container)
	if err != nil {
		return vkeprofile.PolicyKey{}, fmt.Errorf("matrix container: %w", err)
	}
	kind, controllerName, ok := strings.Cut(controller, "/")
	if !ok || kind == "" || controllerName == "" || strings.Contains(controllerName, "/") {
		return vkeprofile.PolicyKey{}, errors.New("matrix controller identity must be Kind/Name")
	}
	containerName, containerType, ok := strings.Cut(container, "/")
	if !ok || containerName == "" || containerType == "" || strings.Contains(containerType, "/") {
		return vkeprofile.PolicyKey{}, errors.New("matrix container identity must be Name/Type")
	}
	key := vkeprofile.PolicyKey{Namespace: namespace, ControllerKind: kind, ControllerName: controllerName, ContainerName: containerName, ContainerType: containerType}
	return key, validateMatrixKey(&key)
}

func unescapeMatrixIdentity(value string) (string, error) {
	var result strings.Builder
	for index := 0; index < len(value); index++ {
		if value[index] != '\\' {
			result.WriteByte(value[index])
			continue
		}
		if index+1 >= len(value) || strings.ContainsRune("nrtxu", rune(value[index+1])) {
			return "", errors.New("identity contains an unsupported escape")
		}
		index++
		result.WriteByte(value[index])
	}
	return result.String(), nil
}

func validateMatrixKey(key *vkeprofile.PolicyKey) error {
	if len(utilvalidation.IsDNS1123Label(key.Namespace)) != 0 {
		return errors.New("matrix namespace is invalid")
	}
	if len(utilvalidation.IsDNS1123Subdomain(key.ControllerName)) != 0 {
		return errors.New("matrix controller name is invalid")
	}
	if len(utilvalidation.IsDNS1123Label(key.ContainerName)) != 0 {
		return errors.New("matrix container name is invalid")
	}
	if !slices.Contains([]string{"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob", "Pod"}, key.ControllerKind) {
		return errors.New("matrix controller kind is invalid")
	}
	if !slices.Contains([]string{"regular", "init", "restartable_init"}, key.ContainerType) {
		return errors.New("matrix container type is invalid")
	}
	return nil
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
