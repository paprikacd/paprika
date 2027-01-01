package workflows

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxActionPatternLen     = 1024
	maxCachedActionPatterns = 512
)

var (
	actionPatternCache      sync.Map // pattern string -> *regexp.Regexp
	actionPatternCacheCount atomic.Int64
)

// compileCachedActionPattern compiles pattern with a length bound (defending
// against regex compilation DoS) and caches compiled regexes in a bounded
// lock-free cache so repeated workflow input validations run allocation-free.
func compileCachedActionPattern(pattern string) (*regexp.Regexp, error) {
	if len(pattern) > maxActionPatternLen {
		return nil, fmt.Errorf("pattern length %d exceeds maximum %d", len(pattern), maxActionPatternLen)
	}
	if cached, ok := actionPatternCache.Load(pattern); ok {
		if re, okRe := cached.(*regexp.Regexp); okRe {
			return re, nil
		}
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("compile action pattern: %w", err)
	}
	if actionPatternCacheCount.Load() < maxCachedActionPatterns {
		if _, loaded := actionPatternCache.LoadOrStore(pattern, re); !loaded {
			actionPatternCacheCount.Add(1)
		}
	}
	return re, nil
}

var (
	pinnedImageDigestPattern = regexp.MustCompile(`@sha256:[a-f0-9]{64}$`)
	actionIDPattern          = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	secretKeyHints           = []string{"token", "password", "passwd", "secret", "apikey", "api_key", "authorization", "private_key", "bearer"}
	secretValuePrefixes      = []string{"Bearer ", "ghp_", "gho_", "sk-", "AKIA", "-----BEGIN "}
)

// DiscoverActionAdapters returns the honest adapter support matrix.
// HTTP and MCP adapters remain unavailable until their capabilities are implemented and verified.
func DiscoverActionAdapters() []AdapterCapability {
	return []AdapterCapability{
		{
			Kind:                    AdapterNative,
			DisplayName:             "Paprika native adapter",
			Status:                  AdapterStatusSupported,
			Summary:                 "Maintained in-tree Kubernetes and Paprika control-plane operations with explicit preconditions and typed receipts.",
			SupportsCancellation:    true,
			SupportsAsyncCompletion: true,
			RequiresPinnedImage:     false,
			RequiresJobTransport:    false,
		},
		{
			Kind:                    AdapterKubernetesJob,
			DisplayName:             "Kubernetes Job adapter",
			Status:                  AdapterStatusSupported,
			Summary:                 "Isolated non-root Kubernetes Job execution requiring a digest-pinned image (@sha256:...) and explicit structured JSON input/output transport.",
			SupportsCancellation:    true,
			SupportsAsyncCompletion: true,
			RequiresPinnedImage:     true,
			RequiresJobTransport:    true,
		},
		{
			Kind:                    AdapterHTTP,
			DisplayName:             "HTTP webhook adapter",
			Status:                  AdapterStatusUnavailable,
			Summary:                 "External HTTP endpoint dispatch.",
			UnavailableReason:       "HTTP adapter is unavailable until bounded egress policy, connection auth, and idempotency reconciliation are implemented and verified.",
			SupportsCancellation:    false,
			SupportsAsyncCompletion: false,
		},
		{
			Kind:                    AdapterMCP,
			DisplayName:             "MCP tool adapter",
			Status:                  AdapterStatusUnavailable,
			Summary:                 "External Model Context Protocol tool invocation.",
			UnavailableReason:       "MCP adapter is unavailable until tool capability negotiation, typed schema pinning, and effect reconciliation are implemented and verified.",
			SupportsCancellation:    false,
			SupportsAsyncCompletion: false,
		},
	}
}

// FindAdapterCapability looks up one adapter's honest capability status.
func FindAdapterCapability(kind AdapterKind) (AdapterCapability, bool) {
	for _, item := range DiscoverActionAdapters() {
		if item.Kind == kind {
			return item, true
		}
	}
	return AdapterCapability{}, false
}

// CanonicalContractDigest returns the deterministic SHA-256 digest of a contract spec.
func CanonicalContractDigest(spec *ActionContractSpec) (string, error) {
	if spec == nil {
		return "", errors.New("action spec is nil")
	}
	encoded, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("marshal action spec for digest: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// HasValidationErrors reports whether any diagnostic has severity "error".
func HasValidationErrors(issues []ValidationIssue) bool {
	for _, issue := range issues {
		if issue.Severity == "error" {
			return true
		}
	}
	return false
}

// ValidateActionSpec validates an action contract during authoring and publication.
func ValidateActionSpec(spec *ActionContractSpec) []ValidationIssue {
	if spec == nil {
		return []ValidationIssue{{Severity: "error", Code: "SPEC_REQUIRED", Message: "action contract specification is required"}}
	}
	issues := make([]ValidationIssue, 0, 8)
	issues = append(issues, validateActionIdentity(spec)...)
	issues = append(issues, validateAdapterAndTransport(spec)...)
	issues = append(issues, validateFieldList("inputs", spec.Inputs, false)...)
	issues = append(issues, validateFieldList("outputs", spec.Outputs, true)...)
	issues = append(issues, validateTargetAndCredentials(spec)...)
	issues = append(issues, validateActionCapabilities(&spec.Capabilities)...)
	return issues
}

func validateActionIdentity(spec *ActionContractSpec) []ValidationIssue {
	var issues []ValidationIssue
	if !actionIDPattern.MatchString(strings.TrimSpace(spec.ActionID)) {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_ACTION_ID",
			Field:    "actionId",
			Message:  "actionId must match ^[a-z0-9][a-z0-9._-]{1,63}$",
		})
	}
	if strings.TrimSpace(spec.Title) == "" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "TITLE_REQUIRED",
			Field:    "title",
			Message:  "action title is required",
		})
	}
	if strings.TrimSpace(spec.ImplementationIdentity) == "" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "IMPLEMENTATION_ID_REQUIRED",
			Field:    "implementationIdentity",
			Message:  "implementationIdentity must pin the exact handler or digest-pinned image",
		})
	}
	if !isValidEffectType(spec.EffectType) {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_EFFECT_TYPE",
			Field:    "effectType",
			Message:  fmt.Sprintf("unsupported effectType %q", spec.EffectType),
		})
	}
	return issues
}

func validateAdapterAndTransport(spec *ActionContractSpec) []ValidationIssue {
	var issues []ValidationIssue
	capInfo, ok := FindAdapterCapability(spec.Executor)
	if !ok {
		return []ValidationIssue{{
			Severity: "error",
			Code:     "UNKNOWN_ADAPTER",
			Field:    "executor",
			Message:  fmt.Sprintf("unknown executor adapter %q", spec.Executor),
		}}
	}
	if capInfo.Status != AdapterStatusSupported {
		return []ValidationIssue{{
			Severity: "error",
			Code:     "ADAPTER_UNAVAILABLE",
			Field:    "executor",
			Message:  capInfo.UnavailableReason,
		}}
	}
	if spec.Executor == AdapterKubernetesJob {
		issues = append(issues, validateJobTransport(spec)...)
	}
	return issues
}

func validateJobTransport(spec *ActionContractSpec) []ValidationIssue {
	var issues []ValidationIssue
	if spec.JobTransport == nil {
		return []ValidationIssue{{
			Severity: "error",
			Code:     "JOB_TRANSPORT_REQUIRED",
			Field:    "jobTransport",
			Message:  "Kubernetes Job actions must declare explicit structured input/output transport and a digest-pinned image",
		}}
	}
	jt := spec.JobTransport
	if !pinnedImageDigestPattern.MatchString(strings.TrimSpace(jt.PinnedImage)) {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "UNPINNED_JOB_IMAGE",
			Field:    "jobTransport.pinnedImage",
			Message:  "isolated Job images must be pinned by immutable @sha256:<64-hex> digest (mutable tags such as :latest are rejected)",
		})
	}
	if jt.InputMode != "configmap_json_file" && jt.InputMode != "env_json" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_JOB_INPUT_MODE",
			Field:    "jobTransport.inputMode",
			Message:  "jobTransport.inputMode must be configmap_json_file or env_json",
		})
	}
	if strings.TrimSpace(jt.InputPath) == "" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "JOB_INPUT_PATH_REQUIRED",
			Field:    "jobTransport.inputPath",
			Message:  "jobTransport.inputPath is required for explicit input transport",
		})
	}
	if jt.OutputMode != "termination_log_json" && jt.OutputMode != "result_file_json" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_JOB_OUTPUT_MODE",
			Field:    "jobTransport.outputMode",
			Message:  "jobTransport.outputMode must be termination_log_json or result_file_json",
		})
	}
	if strings.TrimSpace(jt.OutputPath) == "" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "JOB_OUTPUT_PATH_REQUIRED",
			Field:    "jobTransport.outputPath",
			Message:  "jobTransport.outputPath is required for explicit structured output transport",
		})
	}
	if !jt.SecurityContextEnforced {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "JOB_SECURITY_CONTEXT_REQUIRED",
			Field:    "jobTransport.securityContextEnforced",
			Message:  "isolated Kubernetes Jobs must enforce non-root seccomp security context",
		})
	}
	return issues
}

func validateFieldList(section string, fields []ActionFieldSpec, requireNonEmpty bool) []ValidationIssue {
	var issues []ValidationIssue
	if requireNonEmpty && len(fields) == 0 {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "OUTPUT_CONTRACT_EMPTY",
			Field:    section,
			Message:  "result contract must declare at least one typed output field",
		})
	}
	seen := make(map[string]struct{}, len(fields))
	for i := range fields {
		f := &fields[i]
		path := fmt.Sprintf("%s.%s", section, f.Name)
		if strings.TrimSpace(f.Name) == "" {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "FIELD_NAME_REQUIRED",
				Field:    fmt.Sprintf("%s[%d]", section, i),
				Message:  "field name is required",
			})
			continue
		}
		if _, dup := seen[f.Name]; dup {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "DUPLICATE_FIELD_NAME",
				Field:    path,
				Message:  fmt.Sprintf("duplicate field %q in %s", f.Name, section),
			})
		}
		seen[f.Name] = struct{}{}
		issues = append(issues, validateFieldDefinition(path, f)...)
	}
	return issues
}

func validateFieldDefinition(path string, f *ActionFieldSpec) []ValidationIssue {
	var issues []ValidationIssue
	if !isValidFieldType(f.Type) {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_FIELD_TYPE",
			Field:    path,
			Message:  fmt.Sprintf("unsupported field type %q", f.Type),
		})
		return issues
	}
	if f.Constraints != nil {
		issues = append(issues, validateFieldConstraintDef(path, f)...)
	}
	if strings.TrimSpace(f.DefaultJSON) != "" {
		var val any
		if err := json.Unmarshal([]byte(f.DefaultJSON), &val); err != nil {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "INVALID_DEFAULT_JSON",
				Field:    path,
				Message:  fmt.Sprintf("defaultJson is not valid JSON: %v", err),
			})
		} else {
			issues = append(issues, validateValueAgainstField(path, f, val, true)...)
		}
	}
	return issues
}

func validateFieldConstraintDef(path string, f *ActionFieldSpec) []ValidationIssue {
	var issues []ValidationIssue
	c := f.Constraints
	if c.Min != nil && c.Max != nil && *c.Min > *c.Max {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_RANGE",
			Field:    path,
			Message:  fmt.Sprintf("min (%v) cannot exceed max (%v)", *c.Min, *c.Max),
		})
	}
	if c.MinLength != nil && c.MaxLength != nil && *c.MinLength > *c.MaxLength {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_LENGTH_RANGE",
			Field:    path,
			Message:  fmt.Sprintf("minLength (%d) cannot exceed maxLength (%d)", *c.MinLength, *c.MaxLength),
		})
	}
	if c.Pattern != "" {
		if _, err := compileCachedActionPattern(c.Pattern); err != nil {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "INVALID_PATTERN",
				Field:    path,
				Message:  fmt.Sprintf("invalid regex pattern %q: %v", c.Pattern, err),
			})
		}
	}
	return issues
}

func validateTargetAndCredentials(spec *ActionContractSpec) []ValidationIssue {
	var issues []ValidationIssue
	if len(spec.TargetBinding.PermittedConnections) == 0 {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "PERMITTED_CONNECTIONS_REQUIRED",
			Field:    "targetBinding.permittedConnections",
			Message:  "at least one permitted connection binding must be declared",
		})
	}
	if !isValidTargetConflictMode(spec.TargetBinding.OnTargetConflict) {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_CONFLICT_POLICY",
			Field:    "targetBinding.onTargetConflict",
			Message:  "targetBinding.onTargetConflict must be fail, refresh_and_replan, or require_approval",
		})
	}
	for i, cred := range spec.Credentials {
		prefix := fmt.Sprintf("credentials[%d]", i)
		if strings.TrimSpace(cred.RefName) == "" || strings.TrimSpace(cred.SecretRef) == "" {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "INVALID_CREDENTIAL_REF",
				Field:    prefix,
				Message:  "credential binding requires non-empty refName and secretRef (never raw credential values)",
			})
		}
		if looksLikeRawSecretValue(cred.SecretRef) {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "RAW_SECRET_FORBIDDEN",
				Field:    prefix + ".secretRef",
				Message:  "secretRef must reference a Secret object, not an inline bearer token or raw secret",
			})
		}
		if !cred.RedactedInReceipts {
			issues = append(issues, ValidationIssue{
				Severity: "error",
				Code:     "CREDENTIAL_REDACTION_REQUIRED",
				Field:    prefix + ".redactedInReceipts",
				Message:  "credentials must always remain redacted in saved arguments and receipts",
			})
		}
	}
	return issues
}

func validateActionCapabilities(c *ActionCapabilities) []ValidationIssue {
	issues := validateCapabilityLimits(c)
	issues = append(issues, validateCapabilityModes(c)...)
	return issues
}

func validateCapabilityLimits(c *ActionCapabilities) []ValidationIssue {
	var issues []ValidationIssue
	if c.TimeoutSeconds <= 0 {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_TIMEOUT",
			Field:    "capabilities.timeoutSeconds",
			Message:  "capabilities.timeoutSeconds must be > 0",
		})
	}
	if c.MaxAttempts <= 0 {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "INVALID_MAX_ATTEMPTS",
			Field:    "capabilities.maxAttempts",
			Message:  "capabilities.maxAttempts must be >= 1",
		})
	}
	if strings.TrimSpace(c.OperationKeyTemplate) == "" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "OPERATION_KEY_REQUIRED",
			Field:    "capabilities.operationKeyTemplate",
			Message:  "capabilities.operationKeyTemplate must be declared (e.g. run + step + invocation)",
		})
	}
	if c.Compensation.Supported && strings.TrimSpace(c.Compensation.CompensationActionID) == "" {
		issues = append(issues, ValidationIssue{
			Severity: "error",
			Code:     "COMPENSATION_ACTION_REQUIRED",
			Field:    "capabilities.compensation.compensationActionId",
			Message:  "compensationActionId is required when compensation is marked supported",
		})
	}
	return issues
}

func validateCapabilityModes(c *ActionCapabilities) []ValidationIssue {
	var issues []ValidationIssue
	if !isValidCancellationMode(c.Cancellation) {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "INVALID_CANCELLATION", Field: "capabilities.cancellation", Message: "cancellation capability must be declared"})
	}
	if !isValidAsyncMode(c.AsyncCompletion) {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "INVALID_ASYNC_MODE", Field: "capabilities.asyncCompletion", Message: "asyncCompletion capability must be declared"})
	}
	if !isValidRetryClass(c.RetryClassification) {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "INVALID_RETRY_CLASS", Field: "capabilities.retryClassification", Message: "retryClassification must be declared"})
	}
	if !isValidReconciliationMode(c.Reconciliation) {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "INVALID_RECONCILIATION", Field: "capabilities.reconciliation", Message: "reconciliation capability must be declared"})
	}
	if !isValidVerificationMode(c.Verification) {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "INVALID_VERIFICATION", Field: "capabilities.verification", Message: "verification capability must be declared"})
	}
	return issues
}

func isValidCancellationMode(m CancellationMode) bool {
	return m == CancellationSupported || m == CancellationBestEffort || m == CancellationUnsupported
}

func isValidAsyncMode(m AsyncMode) bool {
	return m == AsyncSynchronous || m == AsyncPollHandle || m == AsyncCallbackResume
}

func isValidRetryClass(m RetryClass) bool {
	return m == RetryNever || m == RetryTransientOnly || m == RetryIdempotentSafe
}

func isValidReconciliationMode(m ReconciliationMode) bool {
	return m == ReconcileNone || m == ReconcileTargetBeforeRetry || m == ReconcileInspectOperationRecv
}

func isValidVerificationMode(m VerificationMode) bool {
	return m == VerificationNone || m == VerificationPostStateCheck || m == VerificationWorkflowVerified
}

// ValidateActionInputs validates runtime or fixture arguments against the pinned input contract.
func ValidateActionInputs(spec *ActionContractSpec, inputs map[string]any) []ValidationIssue {
	if spec == nil {
		return []ValidationIssue{{Severity: "error", Code: "SPEC_REQUIRED", Message: "action spec is required"}}
	}
	var issues []ValidationIssue
	declared := make(map[string]*ActionFieldSpec, len(spec.Inputs))
	for i := range spec.Inputs {
		f := &spec.Inputs[i]
		declared[f.Name] = f
		val, present := inputs[f.Name]
		if !present {
			if f.Required {
				issues = append(issues, ValidationIssue{
					Severity: "error",
					Code:     "MISSING_REQUIRED_INPUT",
					Field:    "inputs." + f.Name,
					Message:  fmt.Sprintf("required input %q is missing", f.Name),
				})
			}
			continue
		}
		issues = append(issues, validateValueAgainstField("inputs."+f.Name, f, val, true)...)
	}
	for k, v := range inputs {
		if _, known := declared[k]; !known {
			if isSecretLikeKey(k) || looksLikeRawSecretValue(fmt.Sprint(v)) {
				issues = append(issues, ValidationIssue{
					Severity: "error",
					Code:     "INLINE_CREDENTIAL_FORBIDDEN",
					Field:    "inputs." + k,
					Message:  fmt.Sprintf("credential-like argument %q must be declared as a separate credential reference, not an action argument", k),
				})
			} else {
				issues = append(issues, ValidationIssue{
					Severity: "error",
					Code:     "UNKNOWN_INPUT_FIELD",
					Field:    "inputs." + k,
					Message:  fmt.Sprintf("input %q is not declared in the pinned input contract", k),
				})
			}
		}
	}
	return issues
}

// ValidateActionOutputs validates produced results against the pinned output contract.
// Invalid outputs MUST block downstream bindings.
func ValidateActionOutputs(spec *ActionContractSpec, outputs map[string]any) []ValidationIssue {
	if spec == nil {
		return []ValidationIssue{{Severity: "error", Code: "SPEC_REQUIRED", Message: "action spec is required"}}
	}
	var issues []ValidationIssue
	for i := range spec.Outputs {
		f := &spec.Outputs[i]
		val, present := outputs[f.Name]
		if !present {
			if f.Required {
				issues = append(issues, ValidationIssue{
					Severity: "error",
					Code:     "MISSING_REQUIRED_OUTPUT",
					Field:    "outputs." + f.Name,
					Message:  fmt.Sprintf("required output %q is missing from action result", f.Name),
				})
			}
			continue
		}
		issues = append(issues, validateValueAgainstField("outputs."+f.Name, f, val, false)...)
	}
	return issues
}

// BindDownstreamOutput resolves a named output field ONLY when the entire output contract is valid.
// Invalid outputs can never produce a successful downstream binding.
func BindDownstreamOutput(spec *ActionContractSpec, outputs map[string]any, fieldName string) DownstreamBindingResult {
	outputIssues := ValidateActionOutputs(spec, outputs)
	if HasValidationErrors(outputIssues) {
		return DownstreamBindingResult{
			FieldName: fieldName,
			Bound:     false,
			BlockedBy: outputIssues,
		}
	}
	var target *ActionFieldSpec
	for i := range spec.Outputs {
		if spec.Outputs[i].Name == fieldName {
			target = &spec.Outputs[i]
			break
		}
	}
	if target == nil {
		return DownstreamBindingResult{
			FieldName: fieldName,
			Bound:     false,
			BlockedBy: []ValidationIssue{{
				Severity: "error",
				Code:     "UNDECLARED_OUTPUT_BINDING",
				Field:    "outputs." + fieldName,
				Message:  fmt.Sprintf("cannot bind unknown output %q", fieldName),
			}},
		}
	}
	raw, exists := outputs[fieldName]
	if !exists {
		return DownstreamBindingResult{
			FieldName: fieldName,
			Bound:     false,
			BlockedBy: []ValidationIssue{{
				Severity: "error",
				Code:     "ABSENT_OUTPUT_VALUE",
				Field:    "outputs." + fieldName,
				Message:  fmt.Sprintf("optional output %q was not emitted", fieldName),
			}},
		}
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return DownstreamBindingResult{
			FieldName: fieldName,
			Bound:     false,
			BlockedBy: []ValidationIssue{{
				Severity: "error",
				Code:     "OUTPUT_ENCODE_FAILED",
				Field:    "outputs." + fieldName,
				Message:  err.Error(),
			}},
		}
	}
	return DownstreamBindingResult{
		FieldName: fieldName,
		Bound:     true,
		ValueJSON: string(encoded),
	}
}

func validateValueAgainstField(path string, f *ActionFieldSpec, val any, rejectInlineSecrets bool) []ValidationIssue {
	if val == nil {
		if f.Nullable {
			return nil
		}
		return []ValidationIssue{{
			Severity: "error",
			Code:     "NULL_NOT_ALLOWED",
			Field:    path,
			Message:  fmt.Sprintf("field %q is non-nullable but received null", f.Name),
		}}
	}
	unwrapped, unitIssues := unwrapAndCheckUnit(path, f, val)
	if len(unitIssues) > 0 {
		return unitIssues
	}
	return checkTypedValue(path, f, unwrapped, rejectInlineSecrets)
}

func unwrapAndCheckUnit(path string, f *ActionFieldSpec, val any) (any, []ValidationIssue) {
	obj, isMap := val.(map[string]any)
	if !isMap {
		return val, nil
	}
	unitVal, hasUnit := obj["unit"]
	innerVal, hasValue := obj["value"]
	if !hasUnit || !hasValue || f.Type == FieldObject || f.Type == FieldResourceRef {
		return val, nil
	}
	unitStr, ok := unitVal.(string)
	if !ok {
		return nil, []ValidationIssue{{
			Severity: "error",
			Code:     "INVALID_UNIT_VALUE",
			Field:    path,
			Message:  "unit annotation must be a string",
		}}
	}
	if f.Unit != "" && !strings.EqualFold(strings.TrimSpace(unitStr), strings.TrimSpace(f.Unit)) {
		return nil, []ValidationIssue{{
			Severity: "error",
			Code:     "UNIT_MISMATCH",
			Field:    path,
			Message:  fmt.Sprintf("field %q expects unit %q but received %q", f.Name, f.Unit, unitStr),
		}}
	}
	return innerVal, nil
}

type fieldValueValidator func(path string, f *ActionFieldSpec, val any, rejectInlineSecrets bool) []ValidationIssue

var fieldValueValidators = map[FieldType]fieldValueValidator{
	FieldString: checkStringValue,
	FieldInteger: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkIntegerValue(path, f, val)
	},
	FieldNumber: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkNumberValue(path, f, val)
	},
	FieldBoolean: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkBooleanValue(path, f.Name, val)
	},
	FieldDuration: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkDurationValue(path, f.Name, val)
	},
	FieldSecretRef: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkSecretRefValue(path, f.Name, val)
	},
	FieldResourceRef: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkResourceRefValue(path, f.Name, val)
	},
	FieldObject: func(path string, f *ActionFieldSpec, val any, _ bool) []ValidationIssue {
		return checkObjectValue(path, f.Name, val)
	},
}

func checkTypedValue(path string, f *ActionFieldSpec, val any, rejectInlineSecrets bool) []ValidationIssue {
	if f.Type == FieldArray {
		return checkArrayValue(path, f, val)
	}
	if fn, ok := fieldValueValidators[f.Type]; ok {
		return fn(path, f, val, rejectInlineSecrets)
	}
	return []ValidationIssue{{Severity: "error", Code: "INVALID_FIELD_TYPE", Field: path, Message: fmt.Sprintf("unsupported type %q", f.Type)}}
}

func checkBooleanValue(path, name string, val any) []ValidationIssue {
	if _, ok := val.(bool); !ok {
		return typeMismatch(path, name, "boolean", val)
	}
	return nil
}

func checkObjectValue(path, name string, val any) []ValidationIssue {
	if _, ok := val.(map[string]any); !ok {
		return typeMismatch(path, name, "object", val)
	}
	return nil
}

func checkStringValue(path string, f *ActionFieldSpec, val any, rejectInlineSecrets bool) []ValidationIssue {
	s, ok := val.(string)
	if !ok {
		return typeMismatch(path, f.Name, "string", val)
	}
	if rejectInlineSecrets && looksLikeRawSecretValue(s) {
		return []ValidationIssue{{
			Severity: "error",
			Code:     "INLINE_CREDENTIAL_FORBIDDEN",
			Field:    path,
			Message:  "raw secret/token value detected in string argument; use a separate credential reference",
		}}
	}
	return checkStringConstraints(path, f, s)
}

func checkStringConstraints(path string, f *ActionFieldSpec, s string) []ValidationIssue {
	if f.Constraints == nil {
		return nil
	}
	c := f.Constraints
	issues := checkStringLengths(path, c, s)
	if len(c.EnumValues) > 0 && !slices.Contains(c.EnumValues, s) {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "ENUM_MISMATCH", Field: path, Message: fmt.Sprintf("value %q is not in permitted set %v", s, c.EnumValues)})
	}
	if issue := checkStringPattern(path, c.Pattern, s); issue != nil {
		issues = append(issues, *issue)
	}
	return issues
}

func checkStringLengths(path string, c *FieldConstraints, s string) []ValidationIssue {
	var issues []ValidationIssue
	if c.MinLength != nil && len(s) < *c.MinLength {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "STRING_TOO_SHORT", Field: path, Message: fmt.Sprintf("length %d is below minimum %d", len(s), *c.MinLength)})
	}
	if c.MaxLength != nil && len(s) > *c.MaxLength {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "STRING_TOO_LONG", Field: path, Message: fmt.Sprintf("length %d exceeds maximum %d", len(s), *c.MaxLength)})
	}
	return issues
}

func checkStringPattern(path, pattern, s string) *ValidationIssue {
	if pattern == "" {
		return nil
	}
	re, err := compileCachedActionPattern(pattern)
	if err != nil || re.MatchString(s) {
		return nil
	}
	return &ValidationIssue{Severity: "error", Code: "PATTERN_MISMATCH", Field: path, Message: fmt.Sprintf("value %q does not match pattern %q", s, pattern)}
}

func checkIntegerValue(path string, f *ActionFieldSpec, val any) []ValidationIssue {
	n, ok := toFloat64(val)
	if !ok || math.Trunc(n) != n {
		return typeMismatch(path, f.Name, "integer", val)
	}
	return checkNumericBounds(path, f, n)
}

func checkNumberValue(path string, f *ActionFieldSpec, val any) []ValidationIssue {
	n, ok := toFloat64(val)
	if !ok {
		return typeMismatch(path, f.Name, "number", val)
	}
	return checkNumericBounds(path, f, n)
}

func checkNumericBounds(path string, f *ActionFieldSpec, n float64) []ValidationIssue {
	if f.Constraints == nil {
		return nil
	}
	var issues []ValidationIssue
	if f.Constraints.Min != nil && n < *f.Constraints.Min {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "BELOW_MINIMUM", Field: path, Message: fmt.Sprintf("value %v is below minimum %v", n, *f.Constraints.Min)})
	}
	if f.Constraints.Max != nil && n > *f.Constraints.Max {
		issues = append(issues, ValidationIssue{Severity: "error", Code: "ABOVE_MAXIMUM", Field: path, Message: fmt.Sprintf("value %v exceeds maximum %v", n, *f.Constraints.Max)})
	}
	return issues
}

func checkResourceRefValue(path, name string, val any) []ValidationIssue {
	switch v := val.(type) {
	case string:
		return checkResourceRefString(path, name, v)
	case map[string]any:
		return checkResourceRefMap(path, v)
	default:
		return typeMismatch(path, name, "resource_ref", val)
	}
}

func checkResourceRefString(path, name, raw string) []ValidationIssue {
	parts := strings.Split(strings.TrimSpace(raw), "/")
	if len(parts) < 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return []ValidationIssue{{Severity: "error", Code: "INVALID_RESOURCE_REF", Field: path, Message: fmt.Sprintf("resource_ref %q must be formatted as namespace/name or namespace/kind/name", name)}}
	}
	return nil
}

func checkResourceRefMap(path string, v map[string]any) []ValidationIssue {
	ns, okNS := v["namespace"].(string)
	resName, okName := v["name"].(string)
	if !okNS || !okName || strings.TrimSpace(ns) == "" || strings.TrimSpace(resName) == "" {
		return []ValidationIssue{{Severity: "error", Code: "INVALID_RESOURCE_REF", Field: path, Message: "resource_ref object requires non-empty namespace and name"}}
	}
	return nil
}

func checkArrayValue(path string, f *ActionFieldSpec, val any) []ValidationIssue {
	items, ok := val.([]any)
	if !ok {
		return typeMismatch(path, f.Name, "array", val)
	}
	var issues []ValidationIssue
	if f.Constraints != nil {
		if f.Constraints.MinLength != nil && len(items) < *f.Constraints.MinLength {
			issues = append(issues, ValidationIssue{Severity: "error", Code: "ARRAY_TOO_SHORT", Field: path, Message: fmt.Sprintf("array length %d is below minimum %d", len(items), *f.Constraints.MinLength)})
		}
		if f.Constraints.MaxLength != nil && len(items) > *f.Constraints.MaxLength {
			issues = append(issues, ValidationIssue{Severity: "error", Code: "ARRAY_TOO_LONG", Field: path, Message: fmt.Sprintf("array length %d exceeds maximum %d", len(items), *f.Constraints.MaxLength)})
		}
		if f.Constraints.ItemType != "" {
			itemSpec := ActionFieldSpec{Name: f.Name + "[]", Type: FieldType(f.Constraints.ItemType)}
			for idx, item := range items {
				issues = append(issues, validateValueAgainstField(fmt.Sprintf("%s[%d]", path, idx), &itemSpec, item, false)...)
			}
		}
	}
	return issues
}

func checkDurationValue(path, name string, val any) []ValidationIssue {
	s, ok := val.(string)
	if !ok {
		return typeMismatch(path, name, "duration", val)
	}
	if _, err := time.ParseDuration(strings.TrimSpace(s)); err != nil {
		return []ValidationIssue{{Severity: "error", Code: "INVALID_DURATION", Field: path, Message: fmt.Sprintf("invalid duration %q: %v", s, err)}}
	}
	return nil
}

func checkSecretRefValue(path, name string, val any) []ValidationIssue {
	s, ok := val.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return typeMismatch(path, name, "secret_ref", val)
	}
	if looksLikeRawSecretValue(s) {
		return []ValidationIssue{{Severity: "error", Code: "RAW_SECRET_FORBIDDEN", Field: path, Message: "secret_ref must name a Secret reference, never a raw token or secret value"}}
	}
	return nil
}

// ResolveAuthorizedConnection resolves a connection at dispatch without exposing credentials.
func ResolveAuthorizedConnection(
	spec *ActionContractSpec,
	connectionID string,
	available map[string]ConnectionDescriptor,
) (ResolvedConnection, error) {
	connID := resolveConnectionID(spec, connectionID)
	refNames := collectCredentialRefNames(spec)
	if connID == "" {
		return ResolvedConnection{RedactedInReceipts: true, Reason: "no connection selected"}, errors.New("connection is required")
	}
	if !slices.Contains(spec.TargetBinding.PermittedConnections, connID) {
		reason := fmt.Sprintf("connection %q is not in permitted connections %v", connID, spec.TargetBinding.PermittedConnections)
		return ResolvedConnection{ConnectionID: connID, RedactedInReceipts: true, Reason: reason}, errors.New(reason)
	}
	if _, err := validateConnectionDescriptor(connID, available, spec.Credentials); err != nil {
		return ResolvedConnection{ConnectionID: connID, CredentialRefNames: refNames, RedactedInReceipts: true, Reason: err.Error()}, err
	}
	return ResolvedConnection{
		ConnectionID:       connID,
		Resolved:           true,
		Authorized:         true,
		CredentialRefNames: refNames,
		RedactedInReceipts: true,
		Reason:             "authorized connection resolved with redacted credential refs",
	}, nil
}

func resolveConnectionID(spec *ActionContractSpec, connectionID string) string {
	if trimmed := strings.TrimSpace(connectionID); trimmed != "" {
		return trimmed
	}
	if spec != nil {
		return strings.TrimSpace(spec.TargetBinding.DefaultConnection)
	}
	return ""
}

func collectCredentialRefNames(spec *ActionContractSpec) []string {
	if spec == nil {
		return nil
	}
	refNames := make([]string, 0, len(spec.Credentials))
	for _, c := range spec.Credentials {
		refNames = append(refNames, c.RefName)
	}
	return refNames
}

func validateConnectionDescriptor(connID string, available map[string]ConnectionDescriptor, creds []CredentialBindingSpec) (ConnectionDescriptor, error) {
	desc, ok := available[connID]
	if !ok || !desc.Available {
		reason := desc.UnavailableReason
		if reason == "" {
			reason = fmt.Sprintf("connection %q is currently unavailable", connID)
		}
		return desc, errors.New(reason)
	}
	if !desc.Authorized {
		return desc, fmt.Errorf("caller is not authorized to dispatch through connection %q", connID)
	}
	if err := checkCredentialPermissions(connID, desc.GrantedPermissions, creds); err != nil {
		return desc, err
	}
	return desc, nil
}

func checkCredentialPermissions(connID string, granted []string, creds []CredentialBindingSpec) error {
	if len(granted) == 0 {
		return nil
	}
	for _, cred := range creds {
		if cred.RequiredPermission != "" && !slices.Contains(granted, cred.RequiredPermission) {
			return fmt.Errorf("connection %q lacks required permission %q for credential ref %q", connID, cred.RequiredPermission, cred.RefName)
		}
	}
	return nil
}

// SanitizeReceipt strips credential-like keys or secret values from saved arguments/receipts
// and records only credential reference metadata.
func SanitizeReceipt(spec *ActionContractSpec, args map[string]any, conn *ResolvedConnection) map[string]any {
	sanitizedArgs := make(map[string]any, len(args))
	secretFields := make(map[string]bool)
	if spec != nil {
		for i := range spec.Inputs {
			if spec.Inputs[i].Type == FieldSecretRef {
				secretFields[spec.Inputs[i].Name] = true
			}
		}
	}
	for k, v := range args {
		if secretFields[k] || isSecretLikeKey(k) || looksLikeRawSecretValue(fmt.Sprint(v)) {
			sanitizedArgs[k] = "[REDACTED_CREDENTIAL_REF]"
			continue
		}
		sanitizedArgs[k] = v
	}
	receipt := map[string]any{
		"arguments":           sanitizedArgs,
		"credentialsRedacted": true,
	}
	if conn != nil {
		receipt["connectionId"] = conn.ConnectionID
		receipt["credentialRefs"] = conn.CredentialRefNames
	}
	return receipt
}

func typeMismatch(path, name, expected string, got any) []ValidationIssue {
	return []ValidationIssue{{
		Severity: "error",
		Code:     "TYPE_MISMATCH",
		Field:    path,
		Message:  fmt.Sprintf("field %q expects %s but received %T", name, expected, got),
	}}
}

func toFloat64(val any) (float64, bool) {
	switch n := val.(type) {
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func isValidEffectType(t EffectType) bool {
	switch t {
	case EffectRead, EffectCompute, EffectPlan, EffectMutateConfig, EffectMutateWorkload, EffectMutateRelease, EffectNotify:
		return true
	default:
		return false
	}
}

func isValidFieldType(t FieldType) bool {
	switch t {
	case FieldString, FieldInteger, FieldNumber, FieldBoolean, FieldResourceRef, FieldObject, FieldArray, FieldDuration, FieldSecretRef:
		return true
	default:
		return false
	}
}

func isValidTargetConflictMode(m TargetConflictMode) bool {
	switch m {
	case TargetConflictFail, TargetConflictRefreshReplan, TargetConflictRequireApproval:
		return true
	default:
		return false
	}
}

func isSecretLikeKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, hint := range secretKeyHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func looksLikeRawSecretValue(val string) bool {
	trimmed := strings.TrimSpace(val)
	for _, prefix := range secretValuePrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}
