package workflows

import (
	"encoding/json"
	"fmt"
	"strings"
)

// RunActionFixtureTest executes a deterministic, strictly stubbed fixture scenario against an
// action contract. It NEVER invokes live clusters, Jobs, HTTP endpoints, or production effects.
func RunActionFixtureTest(spec *ActionContractSpec, req *ActionFixtureRequest) ActionFixtureResult {
	scenario := ScenarioValidChange
	if req != nil && req.Scenario != "" {
		scenario = req.Scenario
	}
	result := ActionFixtureResult{
		Scenario:               scenario,
		Stubbed:                true,
		ProductionCallBlocked:  true,
		SafetyNotice:           ActionProductionSafetyNotice,
		CredentialsRedacted:    true,
		RecoveryBoundaryNotice: ActionRecoveryBoundaryNotice,
	}
	if !preflightFixtureContract(spec, &result) {
		return result
	}

	inputs := resolveFixtureInputs(spec, req)
	if scenario == ScenarioIncompatibleBinding {
		runIncompatibleBindingScenario(spec, inputs, &result)
		return result
	}
	if !validateFixtureInputs(spec, inputs, &result) {
		return result
	}

	resolvedConn, ok := resolveFixtureConnection(spec, req, scenario, &result)
	if !ok {
		return result
	}

	switch scenario {
	case ScenarioStaleTarget:
		runStaleTargetScenario(spec, inputs, &resolvedConn, &result)
	case ScenarioLostResponse:
		runLostResponseScenario(spec, inputs, &resolvedConn, &result)
	case ScenarioValidChange, ScenarioIncompatibleBinding, ScenarioUnavailableConnection:
		runValidChangeScenario(spec, inputs, &resolvedConn, req, &result)
	}
	return result
}

func preflightFixtureContract(spec *ActionContractSpec, result *ActionFixtureResult) bool {
	if spec == nil {
		result.Outcome = FixtureRejectedContract
		result.Summary = "Action contract specification is required."
		result.ValidationIssues = []ValidationIssue{{Severity: "error", Code: "SPEC_REQUIRED", Message: "action spec is required"}}
		return false
	}
	adapterCap, ok := FindAdapterCapability(spec.Executor)
	if !ok || adapterCap.Status != AdapterStatusSupported {
		reason := fmt.Sprintf("adapter %q is unavailable", spec.Executor)
		if ok && adapterCap.UnavailableReason != "" {
			reason = adapterCap.UnavailableReason
		}
		result.Outcome = FixtureAdapterUnavailable
		result.Summary = reason
		result.Steps = []ActionFixtureStep{{Name: "Check adapter capability", Status: "blocked", Detail: reason}}
		result.ValidationIssues = []ValidationIssue{{Severity: "error", Code: "ADAPTER_UNAVAILABLE", Field: "executor", Message: reason}}
		return false
	}
	specIssues := ValidateActionSpec(spec)
	if HasValidationErrors(specIssues) {
		result.Outcome = FixtureRejectedContract
		result.Summary = "Action contract itself has validation errors; fix the contract before running fixture preview."
		result.Steps = []ActionFixtureStep{{Name: "Validate contract schema", Status: "failed", Detail: fmt.Sprintf("%d contract validation error(s)", len(specIssues))}}
		result.ValidationIssues = specIssues
		return false
	}
	return true
}

func validateFixtureInputs(spec *ActionContractSpec, inputs map[string]any, result *ActionFixtureResult) bool {
	inputIssues := ValidateActionInputs(spec, inputs)
	if HasValidationErrors(inputIssues) {
		result.Outcome = FixtureRejectedContract
		result.Summary = "Input arguments failed contract validation; stubbed execution blocked."
		result.Steps = append(result.Steps, ActionFixtureStep{Name: "Validate inputs", Status: "failed", Detail: inputIssues[0].Message})
		result.ValidationIssues = inputIssues
		return false
	}
	result.Steps = append(result.Steps, ActionFixtureStep{
		Name:   "Validate inputs",
		Status: "passed",
		Detail: fmt.Sprintf("%d typed input(s) passed required, nullability, constraint, and unit checks.", len(spec.Inputs)),
	})
	return true
}

func resolveFixtureConnection(spec *ActionContractSpec, req *ActionFixtureRequest, scenario FixtureScenario, result *ActionFixtureResult) (ResolvedConnection, bool) {
	connID, connections := buildFixtureConnections(spec, req, scenario)
	resolvedConn, connErr := ResolveAuthorizedConnection(spec, connID, connections)
	result.ResolvedConnection = &resolvedConn
	if connErr != nil {
		result.Outcome = FixtureConnectionUnavailable
		result.Summary = "Connection resolution blocked dispatch: " + connErr.Error()
		result.Steps = append(result.Steps, ActionFixtureStep{Name: "Resolve authorized connection", Status: "blocked", Detail: connErr.Error()})
		result.ValidationIssues = []ValidationIssue{{Severity: "error", Code: "CONNECTION_UNAVAILABLE", Field: "connection", Message: connErr.Error()}}
		return resolvedConn, false
	}
	result.Steps = append(result.Steps, ActionFixtureStep{
		Name:   "Resolve authorized connection",
		Status: "passed",
		Detail: fmt.Sprintf("Authorized %q with %d redacted credential ref(s) (stubbed).", resolvedConn.ConnectionID, len(resolvedConn.CredentialRefNames)),
	})
	return resolvedConn, true
}

func runIncompatibleBindingScenario(spec *ActionContractSpec, inputs map[string]any, result *ActionFixtureResult) {
	badInputs := make(map[string]any, len(inputs)+1)
	for k, v := range inputs {
		badInputs[k] = v
	}
	badInputs["desiredPool"] = map[string]any{"value": 50, "unit": "milliseconds"}
	if len(spec.Inputs) > 0 {
		first := &spec.Inputs[0]
		if first.Type == FieldResourceRef {
			badInputs[first.Name] = "not-a-namespaced-ref"
		} else {
			badInputs[first.Name] = nil
		}
	}
	inputIssues := ValidateActionInputs(spec, badInputs)

	invalidOutputs := map[string]any{}
	if len(spec.Outputs) > 0 {
		invalidOutputs[spec.Outputs[0].Name] = nil
	}
	bindings := make([]DownstreamBindingResult, 0, len(spec.Outputs))
	for i := range spec.Outputs {
		bindings = append(bindings, BindDownstreamOutput(spec, invalidOutputs, spec.Outputs[i].Name))
	}

	result.Outcome = FixtureRejectedContract
	result.Valid = false
	result.Summary = "Incompatible input types/units rejected before dispatch and invalid outputs blocked from downstream bindings."
	result.ValidationIssues = inputIssues
	result.DownstreamBindings = bindings
	result.Steps = []ActionFixtureStep{
		{Name: "Validate inputs", Status: "failed", Detail: fmt.Sprintf("%d incompatible input binding error(s) caught before dispatch.", len(inputIssues))},
		{Name: "Guard downstream bindings", Status: "blocked", Detail: "Invalid output payload rejected; zero downstream bindings produced."},
	}
}

func runStaleTargetScenario(spec *ActionContractSpec, inputs map[string]any, conn *ResolvedConnection, result *ActionFixtureResult) {
	expectedRev := stringField(inputs, "expectedRevision", "v2.8.1")
	observedRev := expectedRev + "-drifted"
	conflictAction := formatConflictAction(spec.TargetBinding.OnTargetConflict)

	result.Outcome = FixtureConflictStaleTarget
	result.Valid = false
	result.Summary = fmt.Sprintf("Target precondition mismatch (expected %s, observed %s) — applying %s policy with zero mutation.", expectedRev, observedRev, conflictAction)
	result.Preview = buildOperationPreview(spec, inputs, expectedRev, observedRev, conflictAction, "")
	result.SanitizedReceiptJSON = mustMarshalPretty(SanitizeReceipt(spec, inputs, conn))
	result.ValidationIssues = []ValidationIssue{{
		Severity: "error",
		Code:     "STALE_TARGET_PRECONDITION",
		Field:    "expectedRevision",
		Message:  fmt.Sprintf("target moved from %s to %s; action conflict policy is %s", expectedRev, observedRev, conflictAction),
	}}
	result.Steps = append(result.Steps,
		ActionFixtureStep{Name: "Check target preconditions", Status: "failed", Detail: fmt.Sprintf("Expected %s but stub target reports %s.", expectedRev, observedRev)},
		ActionFixtureStep{Name: "Apply target conflict policy", Status: "blocked", Detail: fmt.Sprintf("On target conflict -> %s (mutation aborted).", conflictAction)},
	)
}

func runLostResponseScenario(spec *ActionContractSpec, inputs map[string]any, conn *ResolvedConnection, result *ActionFixtureResult) {
	opKey := formatFixtureOperationKey(spec)
	reconcileStep := formatReconcileAction(spec.Capabilities.Reconciliation)
	expectedRev := stringField(inputs, "expectedRevision", "v2.8.1")

	result.Outcome = FixtureUncertainReconcileNeeded
	result.Valid = false
	result.Summary = fmt.Sprintf("Simulated lost transport response after dispatch — %s using operation key %s before any retry.", reconcileStep, opKey)
	result.Preview = buildOperationPreview(spec, inputs, expectedRev, "unknown (response lost)", "", reconcileStep)
	result.SanitizedReceiptJSON = mustMarshalPretty(SanitizeReceipt(spec, inputs, conn))
	result.Steps = append(result.Steps,
		ActionFixtureStep{Name: "Dispatch stubbed operation", Status: "failed", Detail: "Simulated transport EOF/timeout after request left control plane."},
		ActionFixtureStep{Name: "Reconciliation policy", Status: "blocked", Detail: fmt.Sprintf("Lost response -> %s (operation key: %s). Blind retry blocked.", reconcileStep, opKey)},
	)
}

func runValidChangeScenario(spec *ActionContractSpec, inputs map[string]any, conn *ResolvedConnection, req *ActionFixtureRequest, result *ActionFixtureResult) {
	expectedRev := stringField(inputs, "expectedRevision", "v2.8.1")
	syntheticOutputs := buildSyntheticOutputs(spec, inputs, req)
	outputIssues := ValidateActionOutputs(spec, syntheticOutputs)

	bindings := make([]DownstreamBindingResult, 0, len(spec.Outputs))
	for i := range spec.Outputs {
		bindings = append(bindings, BindDownstreamOutput(spec, syntheticOutputs, spec.Outputs[i].Name))
	}

	result.Preview = buildOperationPreview(spec, inputs, expectedRev, expectedRev, "", "")
	result.SyntheticResultJSON = mustMarshalPretty(syntheticOutputs)
	result.SanitizedReceiptJSON = mustMarshalPretty(SanitizeReceipt(spec, inputs, conn))
	result.DownstreamBindings = bindings

	if HasValidationErrors(outputIssues) {
		result.Outcome = FixtureRejectedContract
		result.Valid = false
		result.Summary = "Action output failed result contract validation; downstream bindings blocked."
		result.ValidationIssues = outputIssues
		result.Steps = append(result.Steps,
			ActionFixtureStep{Name: "Preview operation", Status: "passed", Detail: "Stubbed operation preview prepared with zero live calls."},
			ActionFixtureStep{Name: "Verify result contract", Status: "failed", Detail: outputIssues[0].Message},
		)
		return
	}

	result.Outcome = FixturePassed
	result.Valid = true
	result.Summary = "Preview valid — inputs, authorized connection, stubbed operation, result contract, and downstream bindings verified without production calls."
	result.Steps = append(result.Steps,
		ActionFixtureStep{Name: "Preview operation", Status: "passed", Detail: fmt.Sprintf("Stubbed %s preview prepared (%s).", spec.Executor, spec.EffectSummary)},
		ActionFixtureStep{Name: "Verify contract", Status: "passed", Detail: fmt.Sprintf("%d output field(s) validated and bound; credentials redacted from receipt.", len(bindings))},
	)
}

func resolveFixtureInputs(spec *ActionContractSpec, req *ActionFixtureRequest) map[string]any {
	inputs := make(map[string]any)
	if strings.TrimSpace(spec.FixtureValuesJSON) != "" {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(spec.FixtureValuesJSON), &parsed); err == nil {
			inputs = parsed
		}
	}
	fillMissingFixtureInputs(spec, inputs)
	if req != nil {
		for k, v := range req.Inputs {
			inputs[k] = v
		}
	}
	return inputs
}

func fillMissingFixtureInputs(spec *ActionContractSpec, inputs map[string]any) {
	for i := range spec.Inputs {
		f := &spec.Inputs[i]
		if _, exists := inputs[f.Name]; exists {
			continue
		}
		if strings.TrimSpace(f.DefaultJSON) != "" {
			var v any
			if err := json.Unmarshal([]byte(f.DefaultJSON), &v); err == nil {
				inputs[f.Name] = v
				continue
			}
		}
		if f.Required {
			inputs[f.Name] = syntheticInputForField(f)
		}
	}
}

var syntheticInputGenerators = map[FieldType]func(*ActionFieldSpec) any{
	FieldInteger:     func(f *ActionFieldSpec) any { return syntheticIntInput(f) },
	FieldNumber:      func(f *ActionFieldSpec) any { return syntheticNumberInput(f) },
	FieldBoolean:     func(*ActionFieldSpec) any { return true },
	FieldDuration:    func(*ActionFieldSpec) any { return "5m" },
	FieldString:      func(f *ActionFieldSpec) any { return syntheticStringInput(f) },
	FieldResourceRef: func(*ActionFieldSpec) any { return "commerce/checkout-api-canary" },
	FieldObject:      func(*ActionFieldSpec) any { return map[string]any{"key": "value"} },
	FieldArray:       func(*ActionFieldSpec) any { return []any{"item-1"} },
	FieldSecretRef:   func(*ActionFieldSpec) any { return "paprika-system/sample-secret-ref" },
}

func syntheticInputForField(f *ActionFieldSpec) any {
	if gen, ok := syntheticInputGenerators[f.Type]; ok {
		return gen(f)
	}
	return "fixture-value"
}

func syntheticIntInput(f *ActionFieldSpec) int {
	if f.Constraints != nil && f.Constraints.Min != nil {
		return int(*f.Constraints.Min)
	}
	return 10
}

func syntheticNumberInput(f *ActionFieldSpec) float64 {
	if f.Constraints != nil && f.Constraints.Min != nil {
		return *f.Constraints.Min
	}
	return 95.0
}

func syntheticStringInput(f *ActionFieldSpec) string {
	if f.Constraints != nil && len(f.Constraints.EnumValues) > 0 {
		return f.Constraints.EnumValues[0]
	}
	return "fixture-value"
}

func buildFixtureConnections(spec *ActionContractSpec, req *ActionFixtureRequest, scenario FixtureScenario) (connID string, connections map[string]ConnectionDescriptor) {
	connID = selectFixtureConnectionID(spec, req)
	if req != nil && len(req.Connections) > 0 {
		connections = make(map[string]ConnectionDescriptor, len(req.Connections))
		for k, v := range req.Connections {
			connections[k] = v
		}
		return connID, connections
	}
	perms := collectRequiredPermissions(spec.Credentials)
	connections = make(map[string]ConnectionDescriptor, len(spec.TargetBinding.PermittedConnections))
	for _, permitted := range spec.TargetBinding.PermittedConnections {
		connections[permitted] = ConnectionDescriptor{
			ID:                 permitted,
			Available:          scenario != ScenarioUnavailableConnection,
			Authorized:         true,
			UnavailableReason:  "fixture simulated connection unreachable (TLS handshake timeout)",
			GrantedPermissions: perms,
		}
	}
	return connID, connections
}

func selectFixtureConnectionID(spec *ActionContractSpec, req *ActionFixtureRequest) string {
	if req != nil && strings.TrimSpace(req.ConnectionID) != "" {
		return strings.TrimSpace(req.ConnectionID)
	}
	if spec.TargetBinding.DefaultConnection != "" {
		return spec.TargetBinding.DefaultConnection
	}
	if len(spec.TargetBinding.PermittedConnections) > 0 {
		return spec.TargetBinding.PermittedConnections[0]
	}
	return ""
}

func collectRequiredPermissions(creds []CredentialBindingSpec) []string {
	perms := make([]string, 0, len(creds))
	for _, c := range creds {
		if c.RequiredPermission != "" {
			perms = append(perms, c.RequiredPermission)
		}
	}
	return perms
}

func buildSyntheticOutputs(spec *ActionContractSpec, inputs map[string]any, req *ActionFixtureRequest) map[string]any {
	if req != nil && len(req.SimulatedOutputs) > 0 {
		return req.SimulatedOutputs
	}
	out := make(map[string]any, len(spec.Outputs))
	targetRef := stringField(inputs, "resourceRef", "commerce/checkout-api-canary")
	desiredPool := inputs["desiredPool"]
	if desiredPool == nil {
		desiredPool = 50
	}
	for i := range spec.Outputs {
		f := &spec.Outputs[i]
		out[f.Name] = syntheticOutputValue(spec, f, targetRef, desiredPool)
	}
	return out
}

func syntheticOutputValue(spec *ActionContractSpec, f *ActionFieldSpec, targetRef string, desiredPool any) any {
	switch f.Name {
	case "operationReceipt":
		return map[string]any{
			"type":         spec.ActionID,
			"target":       targetRef,
			"operationKey": formatFixtureOperationKey(spec),
			"stubbed":      true,
		}
	case "observedResourceVersion":
		return "fixture-rv-43"
	case "verificationRefs":
		return []any{map[string]any{"name": "db_pool_max", "observed": desiredPool, "desired": desiredPool}}
	case "healthy", "compliant":
		return true
	case "observedReadyPercent":
		return 100.0
	case "findingCount":
		return 0
	case "auditDigest":
		return "sha256:fixture00000000000000000000000000000000000000000000000000000000"
	default:
		return syntheticInputForField(f)
	}
}

func buildOperationPreview(spec *ActionContractSpec, inputs map[string]any, expectedRev, observedRev, conflictAction, reconcileStep string) *OperationPreview {
	targetKind := "Resource"
	if len(spec.TargetBinding.PermittedTargetKinds) > 0 {
		targetKind = spec.TargetBinding.PermittedTargetKinds[0]
	}
	preview := &OperationPreview{
		TargetKind:         targetKind,
		TargetRef:          stringField(inputs, "resourceRef", "commerce/checkout-api-canary"),
		ExpectedRevision:   expectedRev,
		ObservedRevision:   observedRev,
		OperationKey:       formatFixtureOperationKey(spec),
		ConflictAction:     conflictAction,
		ReconciliationStep: reconcileStep,
	}
	if expPool, okExp := inputs["expectedPool"]; okExp {
		if desPool, okDes := inputs["desiredPool"]; okDes {
			preview.DiffLines = []string{
				fmt.Sprintf("- DB_POOL_MAX = %v", expPool),
				fmt.Sprintf("+ DB_POOL_MAX = %v", desPool),
			}
		}
	}
	if spec.JobTransport != nil {
		preview.TransportSummary = fmt.Sprintf(
			"Image %s · Input %s (%s) -> Output %s (%s)",
			spec.JobTransport.PinnedImage,
			spec.JobTransport.InputMode,
			spec.JobTransport.InputPath,
			spec.JobTransport.OutputMode,
			spec.JobTransport.OutputPath,
		)
	}
	return preview
}

func formatFixtureOperationKey(spec *ActionContractSpec) string {
	return fmt.Sprintf("fixture-run/%s/inv-1 (%s)", spec.ActionID, spec.Capabilities.OperationKeyTemplate)
}

func formatConflictAction(mode TargetConflictMode) string {
	switch mode {
	case TargetConflictRefreshReplan:
		return "Refresh and replan"
	case TargetConflictRequireApproval:
		return "Require operator approval"
	case TargetConflictFail:
		return "Fail without applying"
	default:
		return "Fail without applying"
	}
}

func formatReconcileAction(mode ReconciliationMode) string {
	switch mode {
	case ReconcileTargetBeforeRetry:
		return "Reconcile target before retry"
	case ReconcileInspectOperationRecv:
		return "Inspect operation receipt before retry"
	case ReconcileNone:
		return "No reconciliation required"
	default:
		return "No reconciliation required"
	}
}

func stringField(m map[string]any, key, fallback string) string {
	if m == nil {
		return fallback
	}
	if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

func mustMarshalPretty(v any) string {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(raw)
}
