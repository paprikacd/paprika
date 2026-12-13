package workflows

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var workflowNodeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

var validWorkflowNodeKinds = map[WorkflowNodeKind]bool{
	NodeTrigger:   true,
	NodeAction:    true,
	NodeAgent:     true,
	NodeCondition: true,
	NodeWait:      true,
	NodeFanIn:     true,
	NodeVerify:    true,
	NodeGroup:     true,
}

// ValidateWorkflowGraph validates node identity, pinned action versions, dependencies,
// cycles, typed bindings, three-valued branch coverage, and required fan-in evidence.
func ValidateWorkflowGraph(spec *WorkflowGraphSpec, lookup PublishedActionLookup) WorkflowValidationResult {
	var diags []ValidationDiagnostic
	if spec == nil {
		return WorkflowValidationResult{
			Valid: false,
			Diagnostics: []ValidationDiagnostic{{
				Code: "empty_graph", Severity: "error", Message: "workflow graph spec is required",
			}},
		}
	}
	if strings.TrimSpace(spec.Title) == "" {
		diags = append(diags, ValidationDiagnostic{
			Code: "missing_title", Severity: "error", Field: "title",
			Message: "workflow title is required before publication",
		})
	}
	if len(spec.Nodes) == 0 {
		diags = append(diags, ValidationDiagnostic{
			Code: "empty_nodes", Severity: "error", Field: "nodes",
			Message: "workflow must contain at least one node",
		})
		return buildValidationResult(diags)
	}

	nodesByID, idDiags := indexAndValidateNodeIDs(spec.Nodes)
	diags = append(diags, idDiags...)

	for i := range spec.Nodes {
		node := &spec.Nodes[i]
		diags = append(diags, validateNodeDependencies(node, nodesByID)...)
		diags = append(diags, validateNodeActionRef(node, lookup)...)
		diags = append(diags, validateNodeAgentConfig(node)...)
		diags = append(diags, validateNodeBindings(node, nodesByID, lookup)...)
		diags = append(diags, validateNodeCondition(node, nodesByID)...)
		diags = append(diags, validateNodeFanIn(node, nodesByID)...)
	}

	diags = append(diags, detectWorkflowCycles(spec.Nodes, nodesByID)...)
	return buildValidationResult(diags)
}

func buildValidationResult(diags []ValidationDiagnostic) WorkflowValidationResult {
	valid := true
	for _, d := range diags {
		if d.Severity == "error" {
			valid = false
			break
		}
	}
	return WorkflowValidationResult{Valid: valid, Diagnostics: diags}
}

func indexAndValidateNodeIDs(nodes []WorkflowNodeSpec) (map[string]*WorkflowNodeSpec, []ValidationDiagnostic) {
	byID := make(map[string]*WorkflowNodeSpec, len(nodes))
	var diags []ValidationDiagnostic
	for i := range nodes {
		n := &nodes[i]
		id := strings.TrimSpace(n.ID)
		if id == "" {
			diags = append(diags, ValidationDiagnostic{
				Code: "missing_node_id", Severity: "error", Field: fmt.Sprintf("nodes[%d].id", i),
				Message: "node identity is required",
			})
			continue
		}
		if !workflowNodeIDPattern.MatchString(id) {
			diags = append(diags, ValidationDiagnostic{
				Code: "invalid_node_id", Severity: "error", NodeID: id, Field: "id",
				Message: fmt.Sprintf("node id %q must use lowercase letters, digits, hyphens, or underscores", id),
			})
		}
		if _, dup := byID[id]; dup {
			diags = append(diags, ValidationDiagnostic{
				Code: "duplicate_node_id", Severity: "error", NodeID: id, Field: "id",
				Message: fmt.Sprintf("duplicate node identity %q", id),
			})
			continue
		}
		if !validWorkflowNodeKinds[n.Kind] {
			diags = append(diags, ValidationDiagnostic{
				Code: "invalid_node_kind", Severity: "error", NodeID: id, Field: "kind",
				Message: fmt.Sprintf("unsupported node kind %q", n.Kind),
			})
		}
		byID[id] = n
	}
	return byID, diags
}

func validateNodeDependencies(node *WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec) []ValidationDiagnostic {
	var diags []ValidationDiagnostic
	checkDeps := func(deps []string, field string) {
		seen := make(map[string]bool, len(deps))
		for _, dep := range deps {
			dep = strings.TrimSpace(dep)
			if dep == node.ID {
				diags = append(diags, ValidationDiagnostic{
					Code: "self_dependency", Severity: "error", NodeID: node.ID, Field: field,
					Message: fmt.Sprintf("node %q cannot depend on itself", node.ID),
				})
				continue
			}
			if _, ok := nodesByID[dep]; !ok {
				diags = append(diags, ValidationDiagnostic{
					Code: "unknown_dependency", Severity: "error", NodeID: node.ID, Field: field,
					Message: fmt.Sprintf("node %q references unknown upstream node %q", node.ID, dep),
				})
			}
			if seen[dep] {
				diags = append(diags, ValidationDiagnostic{
					Code: "duplicate_dependency", Severity: "warning", NodeID: node.ID, Field: field,
					Message: fmt.Sprintf("node %q lists duplicate dependency %q", node.ID, dep),
				})
			}
			seen[dep] = true
		}
	}
	checkDeps(node.DependsOn, "dependsOn")
	checkDeps(node.OptionalDepends, "optionalDepends")
	if node.GroupID != "" {
		if grp, ok := nodesByID[node.GroupID]; !ok || grp.Kind != NodeGroup {
			diags = append(diags, ValidationDiagnostic{
				Code: "unknown_group", Severity: "error", NodeID: node.ID, Field: "groupId",
				Message: fmt.Sprintf("node %q references unknown group %q", node.ID, node.GroupID),
			})
		}
	}
	return diags
}

func validateNodeActionRef(node *WorkflowNodeSpec, lookup PublishedActionLookup) []ValidationDiagnostic {
	if node.Kind != NodeAction && node.Kind != NodeVerify {
		return nil
	}
	if !hasValidPinnedActionRef(node.ActionRef) {
		return []ValidationDiagnostic{{
			Code: "unpinned_action_version", Severity: "error", NodeID: node.ID, Field: "actionRef",
			Message: fmt.Sprintf("node %q must pin a published action_id and version > 0", node.ID),
		}}
	}
	if lookup == nil {
		return nil
	}
	return validatePublishedActionCatalogRef(node.ID, node.ActionRef, lookup)
}

func hasValidPinnedActionRef(ref *PinnedActionRef) bool {
	return ref != nil && strings.TrimSpace(ref.ActionID) != "" && ref.Version > 0
}

func validatePublishedActionCatalogRef(nodeID string, ref *PinnedActionRef, lookup PublishedActionLookup) []ValidationDiagnostic {
	ver, ok := lookup(ref.ActionID, ref.Version)
	if !ok {
		return []ValidationDiagnostic{{
			Code: "unknown_action_version", Severity: "error", NodeID: nodeID, Field: "actionRef",
			Message: fmt.Sprintf("pinned action %s@v%d is not published in the action catalog", ref.ActionID, ref.Version),
		}}
	}
	if ref.Digest != "" && ver.Digest != "" && ref.Digest != ver.Digest {
		return []ValidationDiagnostic{{
			Code: "action_digest_mismatch", Severity: "error", NodeID: nodeID, Field: "actionRef.digest",
			Message: fmt.Sprintf("pinned action %s@v%d digest %q does not match published digest %q", ref.ActionID, ref.Version, ref.Digest, ver.Digest),
		}}
	}
	return nil
}

func validateNodeAgentConfig(node *WorkflowNodeSpec) []ValidationDiagnostic {
	if node.Kind != NodeAgent {
		return nil
	}
	if node.AgentConfig == nil || strings.TrimSpace(node.AgentConfig.Goal) == "" {
		return []ValidationDiagnostic{{
			Code: "missing_agent_goal", Severity: "error", NodeID: node.ID, Field: "agentConfig.goal",
			Message: fmt.Sprintf("agent node %q must declare an explicit goal", node.ID),
		}}
	}
	if node.AgentConfig.MaxToolCalls <= 0 || node.AgentConfig.MaxIterations <= 0 {
		return []ValidationDiagnostic{{
			Code: "unbounded_agent_task", Severity: "error", NodeID: node.ID, Field: "agentConfig",
			Message: fmt.Sprintf("agent node %q must bound maxToolCalls and maxIterations > 0", node.ID),
		}}
	}
	return nil
}

func validateNodeBindings(node *WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec, lookup PublishedActionLookup) []ValidationDiagnostic {
	var diags []ValidationDiagnostic
	boundInputs := make(map[string]NodeInputBinding, len(node.Bindings))
	for i := range node.Bindings {
		b := &node.Bindings[i]
		name := strings.TrimSpace(b.InputName)
		if name == "" {
			diags = append(diags, ValidationDiagnostic{
				Code: "empty_binding_input", Severity: "error", NodeID: node.ID, Field: "bindings",
				Message: "binding inputName is required",
			})
			continue
		}
		boundInputs[name] = *b
		diags = append(diags, validateSingleBinding(node, b, nodesByID, lookup)...)
	}

	if (node.Kind == NodeAction || node.Kind == NodeVerify) && node.ActionRef != nil && lookup != nil {
		if ver, ok := lookup(node.ActionRef.ActionID, node.ActionRef.Version); ok {
			diags = append(diags, validateActionContractBindings(node, ver, boundInputs)...)
		}
	}
	return diags
}

func validateSingleBinding(
	node *WorkflowNodeSpec,
	b *NodeInputBinding,
	nodesByID map[string]*WorkflowNodeSpec,
	lookup PublishedActionLookup,
) []ValidationDiagnostic {
	hasSource := strings.TrimSpace(b.SourceNodeID) != ""
	hasLiteral := strings.TrimSpace(b.LiteralJSON) != ""
	if !hasSource && !hasLiteral {
		if b.Required {
			return []ValidationDiagnostic{{
				Code: "unbound_required_input", Severity: "error", NodeID: node.ID, Field: "bindings." + b.InputName,
				Message: fmt.Sprintf("required input %q on %q has neither an upstream binding nor a literal value", b.InputName, node.ID),
			}}
		}
		return nil
	}
	var diags []ValidationDiagnostic
	if hasLiteral && !json.Valid([]byte(b.LiteralJSON)) {
		diags = append(diags, ValidationDiagnostic{
			Code: "invalid_literal_json", Severity: "error", NodeID: node.ID, Field: "bindings." + b.InputName,
			Message: fmt.Sprintf("literal value for %q on %q is not valid JSON", b.InputName, node.ID),
		})
	}
	if hasSource {
		diags = append(diags, validateSourceBindingType(node, b, nodesByID, lookup)...)
	}
	return diags
}

func validateSourceBindingType(
	node *WorkflowNodeSpec,
	b *NodeInputBinding,
	nodesByID map[string]*WorkflowNodeSpec,
	lookup PublishedActionLookup,
) []ValidationDiagnostic {
	srcNode, ok := nodesByID[b.SourceNodeID]
	if !ok {
		return []ValidationDiagnostic{{
			Code: "unknown_binding_source", Severity: "error", NodeID: node.ID, Field: "bindings." + b.InputName,
			Message: fmt.Sprintf("input %q references unknown source node %q", b.InputName, b.SourceNodeID),
		}}
	}
	sourceType := resolveUpstreamOutputType(srcNode, b.SourceOutputName, b.SourceOutputType, lookup)
	if sourceType != "" && b.ExpectedType != "" && !fieldTypesCompatible(sourceType, b.ExpectedType) {
		return []ValidationDiagnostic{{
			Code: "incompatible_binding_type", Severity: "error", NodeID: node.ID, Field: "bindings." + b.InputName,
			Message: fmt.Sprintf("input %q expects %s but %s.%s produces %s", b.InputName, b.ExpectedType, b.SourceNodeID, b.SourceOutputName, sourceType),
		}}
	}
	return nil
}

func resolveUpstreamOutputType(srcNode *WorkflowNodeSpec, outputName string, declared FieldType, lookup PublishedActionLookup) FieldType {
	for i := range srcNode.DeclaredOutputs {
		out := &srcNode.DeclaredOutputs[i]
		if out.Name == outputName && out.Type != "" {
			return out.Type
		}
	}
	if srcNode.ActionRef != nil && lookup != nil {
		if ver, ok := lookup(srcNode.ActionRef.ActionID, srcNode.ActionRef.Version); ok {
			for i := range ver.Spec.Outputs {
				out := &ver.Spec.Outputs[i]
				if out.Name == outputName {
					return out.Type
				}
			}
		}
	}
	return declared
}

func fieldTypesCompatible(src, dst FieldType) bool {
	if src == dst {
		return true
	}
	// An integer value widens cleanly to number.
	return src == FieldInteger && dst == FieldNumber
}

func validateActionContractBindings(
	node *WorkflowNodeSpec,
	ver *ActionVersion,
	boundInputs map[string]NodeInputBinding,
) []ValidationDiagnostic {
	var diags []ValidationDiagnostic
	for i := range ver.Spec.Inputs {
		field := &ver.Spec.Inputs[i]
		b, exists := boundInputs[field.Name]
		if !exists {
			if field.Required && strings.TrimSpace(field.DefaultJSON) == "" {
				diags = append(diags, ValidationDiagnostic{
					Code: "missing_action_input", Severity: "error", NodeID: node.ID, Field: "bindings." + field.Name,
					Message: fmt.Sprintf("action %s@v%d requires input %q (%s)", ver.Spec.ActionID, ver.Version, field.Name, field.Type),
				})
			}
			continue
		}
		if b.ExpectedType != "" && !fieldTypesCompatible(b.ExpectedType, field.Type) {
			diags = append(diags, ValidationDiagnostic{
				Code: "action_input_type_mismatch", Severity: "error", NodeID: node.ID, Field: "bindings." + field.Name,
				Message: fmt.Sprintf("binding %q declares %s but action %s@v%d expects %s", field.Name, b.ExpectedType, ver.Spec.ActionID, ver.Version, field.Type),
			})
		}
	}
	return diags
}

func validateNodeCondition(node *WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec) []ValidationDiagnostic {
	if node.Kind != NodeCondition {
		return nil
	}
	if node.Condition == nil {
		return []ValidationDiagnostic{{
			Code: "missing_condition_config", Severity: "error", NodeID: node.ID, Field: "condition",
			Message: fmt.Sprintf("condition node %q must define expression and true/false/unknown paths", node.ID),
		}}
	}
	c := node.Condition
	var diags []ValidationDiagnostic
	if strings.TrimSpace(c.Expression) == "" {
		diags = append(diags, ValidationDiagnostic{
			Code: "missing_condition_expression", Severity: "error", NodeID: node.ID, Field: "condition.expression",
			Message: fmt.Sprintf("condition node %q requires an evaluation expression", node.ID),
		})
	}
	diags = append(diags, validateConditionBranchTarget(node.ID, c.TrueTarget, "true", "missing_true_branch", nodesByID)...)
	diags = append(diags, validateConditionBranchTarget(node.ID, c.FalseTarget, "false", "missing_false_branch", nodesByID)...)
	diags = append(diags, validateConditionBranchTarget(node.ID, c.UnknownTarget, "unknown", "missing_unknown_branch", nodesByID)...)
	diags = append(diags, validateConditionBranchSeparation(node.ID, c)...)
	return diags
}

func validateConditionBranchTarget(nodeID, target, branch, missingCode string, nodesByID map[string]*WorkflowNodeSpec) []ValidationDiagnostic {
	t := strings.TrimSpace(target)
	if t == "" {
		return []ValidationDiagnostic{{
			Code: missingCode, Severity: "error", NodeID: nodeID, Field: "condition." + branch + "Target",
			Message: fmt.Sprintf("condition node %q must define an explicit %s branch target", nodeID, branch),
		}}
	}
	if _, ok := nodesByID[t]; !ok {
		return []ValidationDiagnostic{{
			Code: "unknown_branch_target", Severity: "error", NodeID: nodeID, Field: "condition." + branch + "Target",
			Message: fmt.Sprintf("condition %s branch target %q does not exist", branch, t),
		}}
	}
	return nil
}

func validateConditionBranchSeparation(nodeID string, c *ConditionNodeConfig) []ValidationDiagnostic {
	var diags []ValidationDiagnostic
	if c.TrueTarget != "" && c.TrueTarget == c.FalseTarget {
		diags = append(diags, ValidationDiagnostic{
			Code: "collapsed_true_false_branch", Severity: "error", NodeID: nodeID, Field: "condition",
			Message: fmt.Sprintf("condition node %q routes both true and false to %q", nodeID, c.TrueTarget),
		})
	}
	if c.UnknownTarget != "" && c.FalseTarget != "" && c.UnknownTarget == c.FalseTarget && strings.TrimSpace(c.UnknownLabel) == "" {
		diags = append(diags, ValidationDiagnostic{
			Code: "collapsed_unknown_into_false", Severity: "error", NodeID: nodeID, Field: "condition.unknownTarget",
			Message: fmt.Sprintf("condition node %q collapses unknown into false target %q; assign a distinct unknown path or explicit unknownLabel", nodeID, c.UnknownTarget),
		})
	}
	return diags
}

func validateNodeFanIn(node *WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec) []ValidationDiagnostic {
	if node.Kind != NodeFanIn {
		return nil
	}
	if node.FanIn == nil || len(node.FanIn.RequiredUpstream) == 0 {
		return []ValidationDiagnostic{{
			Code: "missing_fanin_required_evidence", Severity: "error", NodeID: node.ID, Field: "fanIn.requiredUpstream",
			Message: fmt.Sprintf("fan-in node %q must specify at least one required upstream evidence source", node.ID),
		}}
	}
	diags, reqSet := validateFanInRequired(node, nodesByID)
	diags = append(diags, validateFanInOptional(node, nodesByID, reqSet)...)
	if node.FanIn.MinRequiredEvidence <= 0 || int(node.FanIn.MinRequiredEvidence) > len(node.FanIn.RequiredUpstream) {
		diags = append(diags, ValidationDiagnostic{
			Code: "invalid_fanin_quorum", Severity: "error", NodeID: node.ID, Field: "fanIn.minRequiredEvidence",
			Message: fmt.Sprintf("fan-in minRequiredEvidence (%d) must be between 1 and %d", node.FanIn.MinRequiredEvidence, len(node.FanIn.RequiredUpstream)),
		})
	}
	return diags
}

func validateFanInRequired(node *WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec) (diags []ValidationDiagnostic, reqSet map[string]bool) {
	reqSet = make(map[string]bool, len(node.FanIn.RequiredUpstream))
	for _, up := range node.FanIn.RequiredUpstream {
		if _, ok := nodesByID[up]; !ok {
			diags = append(diags, ValidationDiagnostic{
				Code: "unknown_fanin_required", Severity: "error", NodeID: node.ID, Field: "fanIn.requiredUpstream",
				Message: fmt.Sprintf("fan-in required upstream %q does not exist", up),
			})
		}
		reqSet[up] = true
	}
	return diags, reqSet
}

func validateFanInOptional(node *WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec, reqSet map[string]bool) []ValidationDiagnostic {
	var diags []ValidationDiagnostic
	for _, opt := range node.FanIn.OptionalUpstream {
		if _, ok := nodesByID[opt]; !ok {
			diags = append(diags, ValidationDiagnostic{
				Code: "unknown_fanin_optional", Severity: "error", NodeID: node.ID, Field: "fanIn.optionalUpstream",
				Message: fmt.Sprintf("fan-in optional upstream %q does not exist", opt),
			})
		}
		if reqSet[opt] {
			diags = append(diags, ValidationDiagnostic{
				Code: "conflicting_fanin_upstream", Severity: "error", NodeID: node.ID, Field: "fanIn.optionalUpstream",
				Message: fmt.Sprintf("fan-in upstream %q cannot be both required and optional", opt),
			})
		}
	}
	return diags
}

func detectWorkflowCycles(nodes []WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec) []ValidationDiagnostic {
	adj := buildWorkflowExecutionEdges(nodes, nodesByID)
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := make(map[string]int, len(nodes))
	var stack []string
	var diags []ValidationDiagnostic
	reported := make(map[string]bool)

	var dfs func(id string)
	dfs = func(id string) {
		state[id] = visiting
		stack = append(stack, id)
		for _, next := range adj[id] {
			switch state[next] {
			case visiting:
				idx := slices.Index(stack, next)
				cyclePath := strings.Join(append(slices.Clone(stack[idx:]), next), " -> ")
				if !reported[cyclePath] {
					reported[cyclePath] = true
					diags = append(diags, ValidationDiagnostic{
						Code: "workflow_cycle", Severity: "error", NodeID: id,
						Message: "execution cycle detected: " + cyclePath,
					})
				}
			case unvisited:
				dfs(next)
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = done
	}

	for i := range nodes {
		if nodes[i].ID != "" && state[nodes[i].ID] == unvisited {
			dfs(nodes[i].ID)
		}
	}
	return diags
}

func buildWorkflowExecutionEdges(nodes []WorkflowNodeSpec, nodesByID map[string]*WorkflowNodeSpec) map[string][]string {
	adj := make(map[string][]string, len(nodes))
	addEdge := func(from, to string) {
		if _, ok := nodesByID[from]; !ok {
			return
		}
		if _, ok := nodesByID[to]; !ok {
			return
		}
		if !slices.Contains(adj[from], to) {
			adj[from] = append(adj[from], to)
		}
	}
	for i := range nodes {
		appendNodeExecutionEdges(&nodes[i], addEdge)
	}
	return adj
}

func appendNodeExecutionEdges(n *WorkflowNodeSpec, addEdge func(from, to string)) {
	for _, dep := range n.DependsOn {
		addEdge(dep, n.ID)
	}
	for _, dep := range n.OptionalDepends {
		addEdge(dep, n.ID)
	}
	if n.FanIn != nil {
		for _, dep := range n.FanIn.RequiredUpstream {
			addEdge(dep, n.ID)
		}
		for _, dep := range n.FanIn.OptionalUpstream {
			addEdge(dep, n.ID)
		}
	}
	if n.Condition != nil {
		addEdge(n.ID, n.Condition.TrueTarget)
		addEdge(n.ID, n.Condition.FalseTarget)
		addEdge(n.ID, n.Condition.UnknownTarget)
	}
}
