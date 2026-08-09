package vkeprofile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"
)

const maxPolicyBytes = 4 << 20

var errPolicyTooLarge = errors.New("policy exceeds 4 MiB")

// PolicyKey identifies one declared container in one workload. All fields are
// exact values; policy patterns and wildcards are intentionally unsupported.
//
//nolint:tagliatelle // The reviewed YAML contract intentionally uses snake_case.
type PolicyKey struct {
	Namespace      string `yaml:"namespace"`
	ControllerKind string `yaml:"controller_kind"`
	ControllerName string `yaml:"controller_name"`
	ContainerName  string `yaml:"container_name"`
	ContainerType  string `yaml:"container_type"`
}

// PolicyEntry records the human-reviewed treatment for one exact container.
//
//nolint:tagliatelle // The reviewed YAML contract intentionally uses snake_case.
type PolicyEntry struct {
	Key                        PolicyKey `yaml:"key"`
	ResourceClass              string    `yaml:"resource_class"`
	PlacementClass             string    `yaml:"placement_class"`
	CPULimitPolicy             string    `yaml:"cpu_limit_policy"`
	MemoryLimitPolicy          string    `yaml:"memory_limit_policy"`
	MemoryLimitExceptionBytes  *int64    `yaml:"memory_limit_exception_bytes,omitempty"`
	MemoryLimitExceptionReason string    `yaml:"memory_limit_exception_reason,omitempty"`
	StatefulExceptionReason    string    `yaml:"stateful_exception_reason,omitempty"`
	Risk                       string    `yaml:"risk"`
	RiskRationale              string    `yaml:"risk_rationale"`
	ShortLived                 bool      `yaml:"short_lived"`
	ShortLivedFitConcurrency   *int32    `yaml:"short_lived_fit_concurrency,omitempty"`
	OwnerKind                  string    `yaml:"owner_kind"`
	OwnerRepository            string    `yaml:"owner_repository"`
	OwnerPath                  string    `yaml:"owner_path"`
}

// Policy is the complete, explicit set of reviewed container policies.
type Policy struct {
	Entries []PolicyEntry `yaml:"entries"`
}

// RecommendationInput supplies the measured and proposed memory values needed
// to check whether a policy can safely produce a recommendation.
type RecommendationInput struct {
	ProposedMemoryRequestBytes int64
	CurrentMemoryLimitBytes    *int64
	ObservedPeakMemoryBytes    int64
}

// LoadPolicy decodes one strict YAML document and validates it. YAML aliases,
// anchors, unknown fields, and trailing documents are rejected.
func LoadPolicy(reader io.Reader) (Policy, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxPolicyBytes+1))
	if err != nil {
		return Policy{}, fmt.Errorf("read policy: %w", err)
	}
	if len(data) > maxPolicyBytes {
		return Policy{}, errPolicyTooLarge
	}

	if err := validateYAMLStructure(data); err != nil {
		return Policy{}, err
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var policy Policy
	if err := decoder.Decode(&policy); err != nil {
		return Policy{}, fmt.Errorf("decode policy: %w", err)
	}
	var trailing yaml.Node
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return Policy{}, fmt.Errorf("decode trailing policy document: %w", err)
		}
		return Policy{}, errors.New("policy must contain exactly one YAML document")
	}
	if err := Validate(policy); err != nil {
		return Policy{}, err
	}
	return policy, nil
}

func validateYAMLStructure(data []byte) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return fmt.Errorf("parse policy YAML: %w", err)
	}
	if len(document.Content) == 0 {
		return errors.New("policy YAML document is empty")
	}
	if nodeUsesPolicyComposition(&document) {
		return errors.New("policy YAML anchors, aliases, and merge keys are forbidden")
	}
	var trailing yaml.Node
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("parse trailing policy document: %w", err)
		}
		return errors.New("policy must contain exactly one YAML document")
	}
	return nil
}

func nodeUsesPolicyComposition(node *yaml.Node) bool {
	if node.Anchor != "" || node.Alias != nil || node.Kind == yaml.AliasNode {
		return true
	}
	if mappingUsesMergeKey(node) {
		return true
	}
	for _, child := range node.Content {
		if nodeUsesPolicyComposition(child) {
			return true
		}
	}
	return false
}

func mappingUsesMergeKey(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode {
		return false
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		key := node.Content[index]
		if key.Value == "<<" || key.Tag == "!!merge" || key.Tag == "tag:yaml.org,2002:merge" {
			return true
		}
	}
	return false
}

// Validate checks policy vocabulary, evidence, exact identity, and workload-
// wide invariants. It never infers classifications from workload names.
func Validate(policy Policy) error {
	if len(policy.Entries) == 0 {
		return errors.New("policy must contain at least one entry")
	}

	keys := make(map[PolicyKey]int, len(policy.Entries))
	workloads := make(map[workloadPolicyKey]workloadPolicy, len(policy.Entries))
	for index := range policy.Entries {
		entry := &policy.Entries[index]
		if err := validatePolicyEntry(entry); err != nil {
			return fmt.Errorf("policy entry %d: %w", index, err)
		}
		if previous, exists := keys[entry.Key]; exists {
			return fmt.Errorf("policy entry %d duplicates exact key from entry %d", index, previous)
		}
		keys[entry.Key] = index

		workloadKey := workloadPolicyKey{
			namespace: entry.Key.Namespace,
			kind:      entry.Key.ControllerKind,
			name:      entry.Key.ControllerName,
		}
		current := workloadPolicyFromEntry(entry)
		if previous, exists := workloads[workloadKey]; exists {
			if previous != current {
				return fmt.Errorf("policy entry %d disagrees with other containers in workload %s/%s/%s", index, workloadKey.namespace, workloadKey.kind, workloadKey.name)
			}
		} else {
			workloads[workloadKey] = current
		}
	}
	return nil
}

type workloadPolicyKey struct {
	namespace string
	kind      string
	name      string
}

type workloadPolicy struct {
	placementClass  string
	ownerKind       string
	ownerRepository string
	ownerPath       string
	shortLived      bool
	fitConcurrency  int32
	hasConcurrency  bool
}

func workloadPolicyFromEntry(entry *PolicyEntry) workloadPolicy {
	result := workloadPolicy{
		placementClass: entry.PlacementClass, ownerKind: entry.OwnerKind,
		ownerRepository: entry.OwnerRepository, ownerPath: entry.OwnerPath,
		shortLived: entry.ShortLived,
	}
	if entry.ShortLivedFitConcurrency != nil {
		result.fitConcurrency = *entry.ShortLivedFitConcurrency
		result.hasConcurrency = true
	}
	return result
}

func validatePolicyEntry(entry *PolicyEntry) error {
	if err := validatePolicyKey(&entry.Key); err != nil {
		return err
	}
	if err := validateVocabulary(entry); err != nil {
		return err
	}
	if err := validateMemoryPolicy(entry); err != nil {
		return err
	}
	if err := validateShortLived(entry); err != nil {
		return err
	}
	if err := validateOwnership(entry); err != nil {
		return err
	}
	return validateStateful(entry)
}

func validatePolicyKey(key *PolicyKey) error {
	fields := []struct {
		name  string
		value string
	}{
		{name: "namespace", value: key.Namespace},
		{name: "controller_kind", value: key.ControllerKind},
		{name: "controller_name", value: key.ControllerName},
		{name: "container_name", value: key.ContainerName},
		{name: "container_type", value: key.ContainerType},
	}
	for _, field := range fields {
		if err := validateExactString(field.name, field.value); err != nil {
			return err
		}
		if strings.ContainsAny(field.value, "*?[]{}") {
			return fmt.Errorf("%s contains a forbidden wildcard or pattern", field.name)
		}
	}
	return nil
}

func validateVocabulary(entry *PolicyEntry) error {
	if !oneOf(entry.ResourceClass, "lightweight", "stateless", "control_plane", "stateful_unchanged") {
		return fmt.Errorf("invalid resource_class %q", entry.ResourceClass)
	}
	if !oneOf(entry.PlacementClass, "search_pinned", "selective_shared", "core_only") {
		return fmt.Errorf("invalid placement_class %q", entry.PlacementClass)
	}
	if !oneOf(entry.CPULimitPolicy, "omit_after_reprofile", "bounded", "unchanged") {
		return fmt.Errorf("invalid cpu_limit_policy %q", entry.CPULimitPolicy)
	}
	if !oneOf(entry.MemoryLimitPolicy, "default_150", "unchanged", "exception") {
		return fmt.Errorf("invalid memory_limit_policy %q", entry.MemoryLimitPolicy)
	}
	if !oneOf(entry.Risk, "low", "medium", "high") {
		return fmt.Errorf("invalid risk %q", entry.Risk)
	}
	return validateEvidenceString("risk_rationale", entry.RiskRationale)
}

func validateMemoryPolicy(entry *PolicyEntry) error {
	if entry.MemoryLimitPolicy == "exception" {
		if entry.MemoryLimitExceptionBytes == nil || *entry.MemoryLimitExceptionBytes <= 0 {
			return errors.New("memory_limit_policy exception requires positive memory_limit_exception_bytes")
		}
		return validateEvidenceString("memory_limit_exception_reason", entry.MemoryLimitExceptionReason)
	}
	if entry.MemoryLimitExceptionBytes != nil || entry.MemoryLimitExceptionReason != "" {
		return errors.New("memory limit exception fields are forbidden unless memory_limit_policy is exception")
	}
	return nil
}

func validateShortLived(entry *PolicyEntry) error {
	isJob := entry.Key.ControllerKind == "Job" || entry.Key.ControllerKind == "CronJob"
	if isJob && !entry.ShortLived {
		return errors.New("job and CronJob entries must be short_lived")
	}
	if entry.ShortLived {
		if !isJob {
			return errors.New("short_lived is only valid for Job and CronJob entries")
		}
		if entry.ShortLivedFitConcurrency == nil || *entry.ShortLivedFitConcurrency <= 0 {
			return errors.New("short-lived entry requires positive short_lived_fit_concurrency")
		}
		return nil
	}
	if entry.ShortLivedFitConcurrency != nil {
		return errors.New("long-running entry must not set short_lived_fit_concurrency")
	}
	return nil
}

func validateOwnership(entry *PolicyEntry) error {
	if !oneOf(entry.OwnerKind, "source", "helm_release", "provider_managed") {
		return fmt.Errorf("invalid owner_kind %q", entry.OwnerKind)
	}
	if err := validateExactString("owner_repository", entry.OwnerRepository); err != nil {
		return err
	}
	if err := validateExactString("owner_path", entry.OwnerPath); err != nil {
		return err
	}
	if valueHasURLCredentials(entry.OwnerRepository, true) {
		return errors.New("owner_repository URL must not contain credentials")
	}
	if valueHasURLCredentials(entry.OwnerPath, false) {
		return errors.New("owner_path URL must not contain credentials")
	}
	return nil
}

func valueHasURLCredentials(value string, includeSCPLike bool) bool {
	if authorityHasUserInfo(value, includeSCPLike) {
		return true
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return strings.ContainsAny(value, "?#")
	}
	if parsed.User != nil {
		return true
	}
	if parametersHaveCredentialsOrAreMalformed(parsed.RawQuery) {
		return true
	}
	return parametersHaveCredentialsOrAreMalformed(parsed.EscapedFragment())
}

func parametersHaveCredentialsOrAreMalformed(rawParameters string) bool {
	if rawParameters == "" {
		return false
	}
	parameters, err := url.ParseQuery(rawParameters)
	if err != nil {
		return true
	}
	return hasCredentialParameter(parameters)
}

func authorityHasUserInfo(value string, includeSCPLike bool) bool {
	authority := value
	if schemeIndex := strings.Index(value, "://"); schemeIndex >= 0 {
		authority = value[schemeIndex+3:]
		if end := strings.IndexAny(authority, "/?#"); end >= 0 {
			authority = authority[:end]
		}
		return strings.Contains(authority, "@")
	}
	if includeSCPLike {
		if at := strings.Index(authority, "@"); at > 0 {
			return !strings.ContainsAny(authority[:at], "/?#") && strings.Contains(authority[at+1:], ":")
		}
	}
	return false
}

func hasCredentialParameter(values url.Values) bool {
	for key := range values {
		if isCredentialParameterName(key) {
			return true
		}
	}
	return false
}

func isCredentialParameterName(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.NewReplacer("-", "_", ".", "_", "[", "_", "]", "_").Replace(normalized)
	for strings.Contains(normalized, "__") {
		normalized = strings.ReplaceAll(normalized, "__", "_")
	}
	normalized = strings.Trim(normalized, "_")

	switch normalized {
	case "token", "access_token", "auth_token", "bearer_token", "refresh_token", "id_token",
		"api_key", "apikey", "password", "passwd", "secret", "client_secret", "secret_key",
		"access_key", "private_key", "credential", "credentials", "authorization", "authentication", "auth":
		return true
	}
	for _, suffix := range []string{"_token", "_password", "_passwd", "_secret", "_credential", "_credentials", "_api_key", "_access_key"} {
		if strings.HasSuffix(normalized, suffix) {
			return true
		}
	}
	return false
}

func validateStateful(entry *PolicyEntry) error {
	stateful := entry.ResourceClass == "stateful_unchanged"
	needsException := stateful && (entry.PlacementClass == "selective_shared" || entry.CPULimitPolicy == "omit_after_reprofile")
	if needsException {
		if err := validateEvidenceString("stateful_exception_reason", entry.StatefulExceptionReason); err != nil {
			return err
		}
	} else if entry.StatefulExceptionReason != "" {
		return errors.New("stateful_exception_reason is only valid for an explicit stateful placement or CPU-limit exception")
	}
	if stateful && entry.MemoryLimitPolicy != "unchanged" {
		return errors.New("stateful_unchanged entries must retain the current memory limit")
	}
	return nil
}

func validateExactString(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s must be nonempty", name)
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("%s must not have surrounding whitespace", name)
	}
	return nil
}

func validateEvidenceString(name, value string) error {
	if err := validateExactString(name, value); err != nil {
		return err
	}
	if strings.Trim(value, "*?[]{} ") == "" {
		return fmt.Errorf("%s must contain evidence, not a wildcard", name)
	}
	return nil
}

func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

// Match validates the complete observed-policy matrix and returns policies in
// observation order. Callers provide one key per declared workload container,
// not one per Pod replica; duplicates and duplicate policy keys are invalid.
func Match(policy Policy, observed []PolicyKey) ([]PolicyEntry, error) {
	if err := Validate(policy); err != nil {
		return nil, err
	}
	byKey := make(map[PolicyKey]PolicyEntry, len(policy.Entries))
	for index := range policy.Entries {
		entry := &policy.Entries[index]
		byKey[entry.Key] = clonePolicyEntry(entry)
	}

	matches := make([]PolicyEntry, 0, len(observed))
	matched := make(map[PolicyKey]struct{}, len(policy.Entries))
	for index, key := range observed {
		if _, duplicate := matched[key]; duplicate {
			return nil, fmt.Errorf("observed container %d duplicates an earlier exact key: %+v", index, key)
		}
		entry, exists := byKey[key]
		if !exists {
			return nil, fmt.Errorf("observed container %d has no exact policy match: %+v", index, key)
		}
		matches = append(matches, entry)
		matched[key] = struct{}{}
	}
	for index := range policy.Entries {
		entry := &policy.Entries[index]
		if _, exists := matched[entry.Key]; !exists {
			return nil, fmt.Errorf("policy entry has no observed container and is stale: %+v", entry.Key)
		}
	}
	return matches, nil
}

func clonePolicyEntry(entry *PolicyEntry) PolicyEntry {
	cloned := *entry
	if entry.MemoryLimitExceptionBytes != nil {
		value := *entry.MemoryLimitExceptionBytes
		cloned.MemoryLimitExceptionBytes = &value
	}
	if entry.ShortLivedFitConcurrency != nil {
		value := *entry.ShortLivedFitConcurrency
		cloned.ShortLivedFitConcurrency = &value
	}
	return cloned
}

// ValidateRecommendation checks measurement-dependent policy constraints.
// In particular, unchanged cannot recommend an absent or undersized limit.
func ValidateRecommendation(entry *PolicyEntry, input RecommendationInput) error {
	if entry == nil {
		return errors.New("policy entry is required")
	}
	if err := validatePolicyEntry(entry); err != nil {
		return err
	}
	if input.ProposedMemoryRequestBytes <= 0 {
		return errors.New("proposed memory request must be positive")
	}
	if input.ObservedPeakMemoryBytes < 0 {
		return errors.New("observed peak memory must not be negative")
	}
	if entry.MemoryLimitPolicy != "unchanged" {
		return nil
	}
	if input.CurrentMemoryLimitBytes == nil {
		return errors.New("unchanged memory limit requires a current limit")
	}
	if *input.CurrentMemoryLimitBytes < input.ProposedMemoryRequestBytes {
		return errors.New("unchanged memory limit is below the proposed request")
	}
	if *input.CurrentMemoryLimitBytes < input.ObservedPeakMemoryBytes {
		return errors.New("unchanged memory limit is below the observed peak")
	}
	return nil
}

// ProposedMemoryLimitBytes applies the exact memory policy. default_150 is
// proposed request × 3/2, rounded up only when a half-byte cannot be represented.
func ProposedMemoryLimitBytes(entry *PolicyEntry, input RecommendationInput) (*int64, error) {
	if err := ValidateRecommendation(entry, input); err != nil {
		return nil, err
	}
	switch entry.MemoryLimitPolicy {
	case "default_150":
		if input.ProposedMemoryRequestBytes > maxDefaultMemoryRequestBytes {
			return nil, errors.New("150% proposed memory limit overflows int64")
		}
		limit := (input.ProposedMemoryRequestBytes / 2) * 3
		if input.ProposedMemoryRequestBytes%2 != 0 {
			limit += 2
		}
		return &limit, nil
	case "unchanged":
		limit := *input.CurrentMemoryLimitBytes
		return &limit, nil
	case "exception":
		limit := *entry.MemoryLimitExceptionBytes
		return &limit, nil
	default:
		return nil, fmt.Errorf("unsupported memory_limit_policy %q", entry.MemoryLimitPolicy)
	}
}

const maxDefaultMemoryRequestBytes = (math.MaxInt64 / 3) * 2
