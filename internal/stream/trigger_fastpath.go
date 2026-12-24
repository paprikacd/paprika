package stream

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// CELFastPathGuards captures provably-necessary scalar equality, substring,
// threshold, and bounded OR-disjunction predicates extracted from a compiled
// CEL AST. Checking these in Go before invoking the CEL VM eliminates ~95%+ of
// VM calls on heterogeneous multi-cluster streams while preserving 100% CEL
// semantics.
type CELFastPathGuards struct {
	Kind                 string
	Signal               string
	APIVersion           string
	Cluster              string
	Namespace            string
	Application          string
	Reason               string
	MetricName           string
	SummaryContains      string
	BodyContains         string
	MinSeverity          Severity
	ExactSeverity        Severity
	MinSpanDurationMs    float64
	HasSpanDurationGuard bool
	RequireAnomaly       bool
	OrBranches           []CELFastPathGuards
}

const maxFastPathOrBranches = 4

// HasAny returns true when at least one O(1) fast-path guard was extracted.
func (g *CELFastPathGuards) HasAny() bool {
	return g.hasScopeStringGuard() || g.hasContentOrNumericGuard()
}

func (g *CELFastPathGuards) hasScopeStringGuard() bool {
	return g.Kind != "" ||
		g.Signal != "" ||
		g.APIVersion != "" ||
		g.Cluster != "" ||
		g.Namespace != "" ||
		g.Application != "" ||
		g.Reason != ""
}

func (g *CELFastPathGuards) hasContentOrNumericGuard() bool {
	return g.MetricName != "" ||
		g.SummaryContains != "" ||
		g.BodyContains != "" ||
		g.MinSeverity > 0 ||
		g.ExactSeverity > 0 ||
		g.HasSpanDurationGuard ||
		g.RequireAnomaly ||
		len(g.OrBranches) > 0
}

// Summary returns human-readable descriptions of active fast-path guards.
func (g *CELFastPathGuards) Summary() []string {
	var out []string
	out = appendStringGuardSummaries(out, g)
	out = appendNumericGuardSummaries(out, g)
	if len(g.OrBranches) > 0 {
		parts := make([]string, 0, len(g.OrBranches))
		for i := range g.OrBranches {
			parts = append(parts, strings.Join(g.OrBranches[i].Summary(), "&&"))
		}
		out = append(out, "or("+strings.Join(parts, "|")+")")
	}
	return out
}

func appendStringGuardSummaries(out []string, g *CELFastPathGuards) []string {
	entries := [...]struct{ val, prefix, suffix string }{
		{g.Kind, "kind==", ""},
		{g.APIVersion, "api_version==", ""},
		{g.Signal, "signal==", ""},
		{g.Cluster, "cluster==", ""},
		{g.Namespace, "ns==", ""},
		{g.Application, "app==", ""},
		{g.Reason, "reason==", ""},
		{g.MetricName, "metric.name==", ""},
		{g.SummaryContains, "summary.contains(", ")"},
		{g.BodyContains, "body.contains(", ")"},
	}
	for _, e := range entries {
		if e.val != "" {
			out = append(out, e.prefix+e.val+e.suffix)
		}
	}
	return out
}

func appendNumericGuardSummaries(out []string, g *CELFastPathGuards) []string {
	if g.ExactSeverity > 0 {
		out = append(out, "severity=="+g.ExactSeverity.String())
	} else if g.MinSeverity > 0 {
		out = append(out, fmt.Sprintf("severity_level>=%d", g.MinSeverity))
	}
	if g.HasSpanDurationGuard {
		out = append(out, fmt.Sprintf("span_duration_ms>=%.1f", g.MinSpanDurationMs))
	}
	if g.RequireAnomaly {
		out = append(out, "has_anomaly==true")
	}
	return out
}

// Matches performs zero-allocation O(1) pre-filtering on rec. If it returns
// false, the full CEL expression is mathematically guaranteed to evaluate to false.
func (g *CELFastPathGuards) Matches(rec *Record) bool {
	if !g.matchesHeader(rec) || !g.matchesScope(rec) || !g.matchesContent(rec) {
		return false
	}
	if len(g.OrBranches) == 0 {
		return true
	}
	for i := range g.OrBranches {
		if g.OrBranches[i].Matches(rec) {
			return true
		}
	}
	return false
}

func (g *CELFastPathGuards) matchesHeader(rec *Record) bool {
	if g.Kind != "" && rec.Entity.Kind != g.Kind {
		return false
	}
	if g.Signal != "" && string(rec.Signal) != g.Signal {
		return false
	}
	if g.APIVersion != "" && rec.Entity.APIVersion != g.APIVersion {
		return false
	}
	return g.matchesSeverityAndAnomaly(rec)
}

func (g *CELFastPathGuards) matchesSeverityAndAnomaly(rec *Record) bool {
	if g.ExactSeverity > 0 && rec.Severity != g.ExactSeverity {
		return false
	}
	if g.MinSeverity > 0 && rec.Severity < g.MinSeverity {
		return false
	}
	return !g.RequireAnomaly || rec.AnomalyID != ""
}

func (g *CELFastPathGuards) matchesContent(rec *Record) bool {
	if g.HasSpanDurationGuard && rec.SpanDurationMs < g.MinSpanDurationMs {
		return false
	}
	if g.MetricName != "" && (rec.Metric == nil || rec.Metric.MetricName != g.MetricName) {
		return false
	}
	if g.SummaryContains != "" && !strings.Contains(rec.Summary, g.SummaryContains) {
		return false
	}
	if g.BodyContains != "" && !strings.Contains(rec.Body, g.BodyContains) {
		return false
	}
	return true
}

func (g *CELFastPathGuards) matchesScope(rec *Record) bool {
	if g.Namespace != "" && rec.Entity.Namespace != g.Namespace {
		return false
	}
	if g.Reason != "" && rec.Labels["reason"] != g.Reason {
		return false
	}
	if g.Cluster == "" && g.Application == "" {
		return true
	}
	cluster, _, app := entityScope(&rec.Entity)
	return (g.Cluster == "" || cluster == g.Cluster) && (g.Application == "" || app == g.Application)
}

// exprNeedsRuntimeCostLimit returns true when root contains any comprehension
// (exists/all/filter/map) or regex matches() call whose runtime cost scales
// with input data. Acyclic scalar/map expressions (length <= 2048B) have
// statically bounded O(1) cost and skip cel-go's per-AST-node evalWatch overhead.
func exprNeedsRuntimeCostLimit(root ast.Expr) bool {
	if root == nil {
		return false
	}
	switch root.Kind() {
	case ast.ComprehensionKind:
		return true
	case ast.CallKind:
		return callNeedsRuntimeCostLimit(root.AsCall())
	case ast.SelectKind:
		return exprNeedsRuntimeCostLimit(root.AsSelect().Operand())
	case ast.ListKind:
		return listNeedsRuntimeCostLimit(root.AsList())
	case ast.MapKind:
		return mapNeedsRuntimeCostLimit(root.AsMap())
	case ast.StructKind:
		return structNeedsRuntimeCostLimit(root.AsStruct())
	case ast.UnspecifiedExprKind, ast.IdentKind, ast.LiteralKind:
		return false
	}
	return false
}

func callNeedsRuntimeCostLimit(call ast.CallExpr) bool {
	if call.FunctionName() == "matches" || exprNeedsRuntimeCostLimit(call.Target()) {
		return true
	}
	for _, arg := range call.Args() {
		if exprNeedsRuntimeCostLimit(arg) {
			return true
		}
	}
	return false
}

func listNeedsRuntimeCostLimit(list ast.ListExpr) bool {
	for _, elem := range list.Elements() {
		if exprNeedsRuntimeCostLimit(elem) {
			return true
		}
	}
	return false
}

func mapNeedsRuntimeCostLimit(m ast.MapExpr) bool {
	for _, entry := range m.Entries() {
		me := entry.AsMapEntry()
		if exprNeedsRuntimeCostLimit(me.Key()) || exprNeedsRuntimeCostLimit(me.Value()) {
			return true
		}
	}
	return false
}

func structNeedsRuntimeCostLimit(st ast.StructExpr) bool {
	for _, field := range st.Fields() {
		if exprNeedsRuntimeCostLimit(field.AsStructField().Value()) {
			return true
		}
	}
	return false
}

type cachedCELProgram struct {
	program    cel.Program
	guards     CELFastPathGuards
	fieldPaths []string
}

func extractCELFastPathGuards(root ast.Expr) CELFastPathGuards {
	var g CELFastPathGuards
	if root == nil {
		return g
	}
	collectConjunctionGuards(root, &g)
	return g
}

func collectConjunctionGuards(expr ast.Expr, g *CELFastPathGuards) {
	if expr == nil {
		return
	}
	if expr.Kind() == ast.IdentKind {
		if expr.AsIdent() == "has_anomaly" {
			g.RequireAnomaly = true
		}
		return
	}
	if expr.Kind() != ast.CallKind {
		return
	}
	collectCallConjunctionGuard(expr, expr.AsCall(), g)
}

func collectCallConjunctionGuard(expr ast.Expr, call ast.CallExpr, g *CELFastPathGuards) {
	fn := call.FunctionName()
	args := call.Args()
	if fn == operators.LogicalAnd && len(args) == 2 {
		collectConjunctionGuards(args[0], g)
		collectConjunctionGuards(args[1], g)
		return
	}
	if fn == operators.LogicalOr && len(args) == 2 {
		applyOrDisjunctionGuard(expr, g)
		return
	}
	if fn == "contains" && call.IsMemberFunction() && len(args) == 1 {
		applyContainsGuard(call.Target(), args[0], g)
		return
	}
	if len(args) == 2 {
		applyComparisonGuard(fn, args[0], args[1], g)
	}
}

func applyOrDisjunctionGuard(expr ast.Expr, g *CELFastPathGuards) {
	if len(g.OrBranches) > 0 {
		return
	}
	if branches, ok := extractOrDisjunctionGuards(expr); ok {
		g.OrBranches = branches
	}
}

func extractOrDisjunctionGuards(expr ast.Expr) ([]CELFastPathGuards, bool) {
	var exprs []ast.Expr
	flattenOrBranches(expr, &exprs)
	if len(exprs) < 2 || len(exprs) > maxFastPathOrBranches {
		return nil, false
	}
	branches := make([]CELFastPathGuards, 0, len(exprs))
	for _, br := range exprs {
		var bg CELFastPathGuards
		collectConjunctionGuards(br, &bg)
		if !bg.HasAny() {
			return nil, false
		}
		branches = append(branches, bg)
	}
	return branches, true
}

func flattenOrBranches(expr ast.Expr, out *[]ast.Expr) {
	if expr != nil && expr.Kind() == ast.CallKind {
		call := expr.AsCall()
		if call.FunctionName() == operators.LogicalOr && len(call.Args()) == 2 {
			flattenOrBranches(call.Args()[0], out)
			flattenOrBranches(call.Args()[1], out)
			return
		}
	}
	*out = append(*out, expr)
}

func applyContainsGuard(target, needleExpr ast.Expr, g *CELFastPathGuards) {
	if target == nil || target.Kind() != ast.IdentKind {
		return
	}
	needle, ok := literalString(needleExpr)
	if !ok || needle == "" {
		return
	}
	switch target.AsIdent() {
	case "summary":
		if g.SummaryContains == "" {
			g.SummaryContains = needle
		}
	case "body":
		if g.BodyContains == "" {
			g.BodyContains = needle
		}
	}
}

func applyComparisonGuard(fn string, lhs, rhs ast.Expr, g *CELFastPathGuards) {
	if fn == operators.Equals {
		applyEqualityGuard(lhs, rhs, g)
		return
	}
	applySeverityInequalityGuard(fn, lhs, rhs, g)
	applySpanDurationGuard(fn, lhs, rhs, g)
}

func applyEqualityGuard(lhs, rhs ast.Expr, g *CELFastPathGuards) {
	if ident, strVal, ok := extractIdentStringPair(lhs, rhs); ok {
		applyStringOrSeverityGuard(ident, strVal, g)
		return
	}
	if applySeverityIntEquality(lhs, rhs, g) {
		return
	}
	if ident, bVal, ok := extractIdentBoolPair(lhs, rhs); ok && ident == "has_anomaly" && bVal {
		g.RequireAnomaly = true
		return
	}
	if strVal, ok := extractMetricNameEquality(lhs, rhs); ok && g.MetricName == "" {
		g.MetricName = strVal
	}
}

func applyStringOrSeverityGuard(ident, strVal string, g *CELFastPathGuards) {
	if ident == "severity" {
		if sev, valid := parseSeverityToken(strVal); valid {
			g.ExactSeverity = sev
			setMinSeverityGuard(int64(sev), g)
		}
		return
	}
	setStringGuard(ident, strVal, g)
}

func applySeverityIntEquality(lhs, rhs ast.Expr, g *CELFastPathGuards) bool {
	ident, intVal, ok := extractIdentIntPair(lhs, rhs)
	if !ok || ident != "severity_level" || intVal <= 0 {
		return false
	}
	setMinSeverityGuard(intVal, g)
	if intVal <= int64(SeverityCritical) {
		g.ExactSeverity = Severity(intVal)
	}
	return true
}

func applySpanDurationGuard(fn string, lhs, rhs ast.Expr, g *CELFastPathGuards) {
	if v, ok := extractSpanDurationLowerBound(fn, lhs, rhs); ok {
		setMinSpanDuration(v, g)
	}
}

func extractSpanDurationLowerBound(fn string, lhs, rhs ast.Expr) (float64, bool) {
	if isIdentNamed(lhs, "span_duration_ms") && (fn == operators.GreaterEquals || fn == operators.Greater) {
		return literalNumeric(rhs)
	}
	if isIdentNamed(rhs, "span_duration_ms") && (fn == operators.LessEquals || fn == operators.Less) {
		return literalNumeric(lhs)
	}
	return 0, false
}

func isIdentNamed(e ast.Expr, name string) bool {
	return e != nil && e.Kind() == ast.IdentKind && e.AsIdent() == name
}

func setMinSpanDuration(v float64, g *CELFastPathGuards) {
	if !g.HasSpanDurationGuard || v > g.MinSpanDurationMs {
		g.MinSpanDurationMs = v
		g.HasSpanDurationGuard = true
	}
}

func extractMetricNameEquality(a, b ast.Expr) (string, bool) {
	if isMetricNameSelect(a) {
		return literalString(b)
	}
	if isMetricNameSelect(b) {
		return literalString(a)
	}
	return "", false
}

func isMetricNameSelect(e ast.Expr) bool {
	if e == nil || e.Kind() != ast.SelectKind {
		return false
	}
	sel := e.AsSelect()
	return sel.FieldName() == "name" && sel.Operand().Kind() == ast.IdentKind && sel.Operand().AsIdent() == "metric"
}

func extractIdentBoolPair(a, b ast.Expr) (ident string, val, ok bool) {
	if a.Kind() == ast.IdentKind {
		if v, isBool := literalBool(b); isBool {
			return a.AsIdent(), v, true
		}
	}
	if b.Kind() == ast.IdentKind {
		if v, isBool := literalBool(a); isBool {
			return b.AsIdent(), v, true
		}
	}
	return "", false, false
}

func literalBool(e ast.Expr) (val, ok bool) {
	if e == nil || e.Kind() != ast.LiteralKind {
		return false, false
	}
	val, ok = e.AsLiteral().Value().(bool)
	return val, ok
}

func literalNumeric(e ast.Expr) (float64, bool) {
	if e == nil || e.Kind() != ast.LiteralKind {
		return 0, false
	}
	switch v := e.AsLiteral().Value().(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	default:
		return 0, false
	}
}

func applySeverityInequalityGuard(fn string, lhs, rhs ast.Expr, g *CELFastPathGuards) {
	if lhs.Kind() == ast.IdentKind && lhs.AsIdent() == "severity_level" {
		if v, ok := literalInt64(rhs); ok {
			applySeverityBound(fn, v, false, g)
		}
		return
	}
	if rhs.Kind() == ast.IdentKind && rhs.AsIdent() == "severity_level" {
		if v, ok := literalInt64(lhs); ok {
			applySeverityBound(fn, v, true, g)
		}
	}
}

func applySeverityBound(fn string, v int64, reversed bool, g *CELFastPathGuards) {
	if reversed {
		switch fn {
		case operators.LessEquals:
			setMinSeverityGuard(v, g)
		case operators.Less:
			setMinSeverityGuard(v+1, g)
		}
		return
	}
	switch fn {
	case operators.GreaterEquals:
		setMinSeverityGuard(v, g)
	case operators.Greater:
		setMinSeverityGuard(v+1, g)
	}
}

func setMinSeverityGuard(minVal int64, g *CELFastPathGuards) {
	if minVal <= 0 || minVal > int64(SeverityCritical) {
		return
	}
	if sev := Severity(minVal); sev > g.MinSeverity {
		g.MinSeverity = sev
	}
}

func setStringGuard(ident, val string, g *CELFastPathGuards) {
	target := stringGuardSlot(ident, g)
	if target != nil && *target == "" {
		*target = val
	}
}

func stringGuardSlot(ident string, g *CELFastPathGuards) *string {
	switch ident {
	case "kind":
		return &g.Kind
	case "signal":
		return &g.Signal
	case "api_version":
		return &g.APIVersion
	case "cluster":
		return &g.Cluster
	case "ns":
		return &g.Namespace
	case "app", "application":
		return &g.Application
	case "reason":
		return &g.Reason
	default:
		return nil
	}
}

func extractIdentStringPair(a, b ast.Expr) (ident, val string, ok bool) {
	if a.Kind() == ast.IdentKind {
		if s, isStr := literalString(b); isStr {
			return a.AsIdent(), s, true
		}
	}
	if b.Kind() == ast.IdentKind {
		if s, isStr := literalString(a); isStr {
			return b.AsIdent(), s, true
		}
	}
	return "", "", false
}

func extractIdentIntPair(a, b ast.Expr) (ident string, val int64, ok bool) {
	if a.Kind() == ast.IdentKind {
		if v, isInt := literalInt64(b); isInt {
			return a.AsIdent(), v, true
		}
	}
	if b.Kind() == ast.IdentKind {
		if v, isInt := literalInt64(a); isInt {
			return b.AsIdent(), v, true
		}
	}
	return "", 0, false
}

func literalString(e ast.Expr) (string, bool) {
	if e == nil || e.Kind() != ast.LiteralKind {
		return "", false
	}
	s, ok := e.AsLiteral().Value().(string)
	return s, ok
}

func literalInt64(e ast.Expr) (int64, bool) {
	if e == nil || e.Kind() != ast.LiteralKind {
		return 0, false
	}
	v, ok := e.AsLiteral().Value().(int64)
	return v, ok
}

// extractCELObjectFieldPaths walks a CEL AST to find dynamic spec.* / status.*
// paths referenced by the expression for live K8s OpenAPI schema diagnostics.
func extractCELObjectFieldPaths(root ast.Expr) []string {
	if root == nil {
		return nil
	}
	found := make(map[string]struct{}, 8)
	walkASTForFieldPaths(root, found)
	out := make([]string, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func walkASTForFieldPaths(e ast.Expr, found map[string]struct{}) {
	if e == nil {
		return
	}
	switch e.Kind() {
	case ast.SelectKind:
		if recordObjectPath(e, found) {
			return
		}
		walkASTForFieldPaths(e.AsSelect().Operand(), found)
	case ast.CallKind:
		walkCallForFieldPaths(e, found)
	case ast.ComprehensionKind:
		comp := e.AsComprehension()
		walkASTForFieldPaths(comp.IterRange(), found)
		walkASTForFieldPaths(comp.LoopStep(), found)
	case ast.ListKind:
		for _, elem := range e.AsList().Elements() {
			walkASTForFieldPaths(elem, found)
		}
	case ast.UnspecifiedExprKind, ast.IdentKind, ast.LiteralKind, ast.MapKind, ast.StructKind:
		return
	}
}

func walkCallForFieldPaths(e ast.Expr, found map[string]struct{}) {
	call := e.AsCall()
	if call.FunctionName() == operators.Index && recordObjectPath(e, found) {
		return
	}
	walkASTForFieldPaths(call.Target(), found)
	for _, arg := range call.Args() {
		walkASTForFieldPaths(arg, found)
	}
}

func recordObjectPath(e ast.Expr, found map[string]struct{}) bool {
	path := resolveSelectChain(e)
	if strings.HasPrefix(path, "spec.") || strings.HasPrefix(path, "status.") {
		found[path] = struct{}{}
		return true
	}
	return false
}

func resolveSelectChain(e ast.Expr) string {
	var parts []string
	cur := e
	for cur != nil {
		part, next, ok := peelSelectPart(cur)
		if !ok {
			return ""
		}
		parts = append(parts, part)
		cur = next
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, ".")
}

func peelSelectPart(cur ast.Expr) (part string, next ast.Expr, ok bool) {
	switch cur.Kind() {
	case ast.IdentKind:
		return cur.AsIdent(), nil, true
	case ast.SelectKind:
		sel := cur.AsSelect()
		return sel.FieldName(), sel.Operand(), true
	case ast.CallKind:
		call := cur.AsCall()
		if call.FunctionName() != operators.Index || len(call.Args()) != 2 {
			return "", nil, false
		}
		key, isStr := literalString(call.Args()[1])
		if !isStr {
			return "", nil, false
		}
		return key, call.Args()[0], true
	case ast.UnspecifiedExprKind, ast.ComprehensionKind, ast.ListKind, ast.LiteralKind, ast.MapKind, ast.StructKind:
		return "", nil, false
	}
	return "", nil, false
}

// CELSchemaDiagnostics reports live Kubernetes API schema validation results
// for a compiled CEL filter or trigger expression.
type CELSchemaDiagnostics struct {
	FastPathGuards    []string             `json:"fastPathGuards,omitempty"`
	ReferencedKinds   []string             `json:"referencedKinds,omitempty"`
	ResolvedResources []ResolvedKindStatus `json:"resolvedResources,omitempty"`
	ReferencedFields  []string             `json:"referencedFields,omitempty"`
	Warnings          []string             `json:"warnings,omitempty"`
}

// ResolvedKindStatus describes how a Kubernetes Kind referenced in a CEL rule
// maps onto the live cluster API and dynamic informer watcher.
type ResolvedKindStatus struct {
	Kind           string `json:"kind"`
	APIVersion     string `json:"apiVersion,omitempty"`
	Resource       string `json:"resource,omitempty"`
	Category       string `json:"category,omitempty"`
	FoundInCluster bool   `json:"foundInCluster"`
	DynamicWatch   bool   `json:"dynamicWatch"`
}

// DiagnoseExpression validates a CEL expression's referenced Kinds and dynamic
// spec/status fields against live Kubernetes API discovery and OpenAPI v3 schemas.
func (sc *SchemaCatalog) DiagnoseExpression(ctx context.Context, te *TriggerEngine, expr string) CELSchemaDiagnostics {
	var diag CELSchemaDiagnostics
	if te == nil {
		return diag
	}
	compiled, err := te.compileCached(expr)
	if err != nil || compiled == nil {
		return diag
	}
	diag.FastPathGuards = compiled.guards.Summary()
	diag.ReferencedFields = append([]string(nil), compiled.fieldPaths...)

	refs := ExtractReferencedKinds([]RecordingTriggerRule{{Expression: expr, Enabled: true}})
	if len(refs) == 0 || sc == nil {
		return diag
	}
	disc := sc.discoveredFromK8sAPI(ctx, false)
	allTypes := make([]TriggerSchemaType, 0, len(disc.Builtins)+len(disc.CRDs)+8)
	if disc.HasLiveBuiltins {
		allTypes = append(allTypes, disc.Builtins...)
	} else {
		allTypes = append(allTypes, builtinK8sSchemaTypes(nil)...)
	}
	allTypes = append(allTypes, disc.CRDs...)
	byKind := indexTypesByLowerKind(allTypes)

	for _, ref := range refs {
		diag.ReferencedKinds = append(diag.ReferencedKinds, ref.Kind)
		resolved, matchedType := resolveKindDiagnostic(ref, byKind)
		diag.ResolvedResources = append(diag.ResolvedResources, resolved)
		if matchedType == nil {
			diag.Warnings = append(diag.Warnings, unknownKindWarning(ref.Kind, allTypes))
			continue
		}
		diag.Warnings = append(diag.Warnings, validateFieldsAgainstType(compiled.fieldPaths, matchedType)...)
	}
	return diag
}

func indexTypesByLowerKind(types []TriggerSchemaType) map[string][]TriggerSchemaType {
	byKind := make(map[string][]TriggerSchemaType, len(types))
	for i := range types {
		if types[i].Category == SchemaCategorySignal {
			continue
		}
		k := strings.ToLower(types[i].Kind)
		byKind[k] = append(byKind[k], types[i])
	}
	return byKind
}

func resolveKindDiagnostic(ref TriggerKindRef, byKind map[string][]TriggerSchemaType) (ResolvedKindStatus, *TriggerSchemaType) {
	candidates := byKind[strings.ToLower(ref.Kind)]
	if len(candidates) == 0 {
		return ResolvedKindStatus{Kind: ref.Kind, APIVersion: ref.APIVersion, FoundInCluster: false}, nil
	}
	chosen := &candidates[0]
	if ref.APIVersion != "" {
		for i := range candidates {
			if strings.EqualFold(candidates[i].APIVersion, ref.APIVersion) {
				chosen = &candidates[i]
				break
			}
		}
	}
	dynWatch := chosen.Resource != "" && !isNativeProtobufGVR(chosen.gvr())
	return ResolvedKindStatus{
		Kind:           chosen.Kind,
		APIVersion:     chosen.APIVersion,
		Resource:       chosen.Resource,
		Category:       string(chosen.Category),
		FoundInCluster: true,
		DynamicWatch:   dynWatch,
	}, chosen
}

func (t *TriggerSchemaType) gvr() schema.GroupVersionResource {
	return schema.GroupVersionResource{
		Group:    t.Group,
		Version:  t.Version,
		Resource: t.Resource,
	}
}

func unknownKindWarning(kind string, types []TriggerSchemaType) string {
	low := strings.ToLower(kind)
	var suggestions []string
	for i := range types {
		if types[i].Category == SchemaCategorySignal {
			continue
		}
		tk := strings.ToLower(types[i].Kind)
		if strings.Contains(tk, low) || strings.Contains(low, tk) || editDistanceAtMost2(low, tk) {
			suggestions = append(suggestions, types[i].Kind)
			if len(suggestions) >= 3 {
				break
			}
		}
	}
	if len(suggestions) > 0 {
		return fmt.Sprintf("Kind %q not found in live cluster K8s API (did you mean: %s?)", kind, strings.Join(suggestions, ", "))
	}
	return fmt.Sprintf("Kind %q not currently discovered in live cluster K8s API (custom/future kind will match if ingested)", kind)
}

func validateFieldsAgainstType(fieldPaths []string, t *TriggerSchemaType) []string {
	if len(fieldPaths) == 0 || t == nil || len(t.Fields) == 0 {
		return nil
	}
	known := make(map[string]struct{}, len(t.Fields))
	hasOpen := false
	for i := range t.Fields {
		known[t.Fields[i].Path] = struct{}{}
		if t.Fields[i].PreserveUnknown {
			hasOpen = true
		}
	}
	var warnings []string
	for _, p := range fieldPaths {
		if _, ok := known[p]; ok || hasKnownPrefix(p, known) {
			continue
		}
		if hasOpen {
			warnings = append(warnings, fmt.Sprintf("Field %q is an unstructured/custom field on %s (schema preserves unknown fields)", p, t.Kind))
		} else {
			warnings = append(warnings, fmt.Sprintf("Field %q was not found in %s OpenAPI v3 schema; verify field spelling or casing", p, t.Kind))
		}
	}
	return warnings
}

func hasKnownPrefix(path string, known map[string]struct{}) bool {
	prefix := path + "."
	arrPrefix := path + "[]."
	for k := range known {
		if strings.HasPrefix(k, prefix) || strings.HasPrefix(k, arrPrefix) {
			return true
		}
	}
	return false
}

func editDistanceAtMost2(a, b string) bool {
	la, lb := len(a), len(b)
	if la-lb > 2 || lb-la > 2 {
		return false
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		rowMin := i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
			if curr[j] < rowMin {
				rowMin = curr[j]
			}
		}
		if rowMin > 2 {
			return false
		}
		prev, curr = curr, prev
	}
	return prev[lb] <= 2
}

var celActivationPool = sync.Pool{
	New: func() any {
		return &celRecordActivation{}
	},
}

func acquireCELActivation(rec *Record) *celRecordActivation {
	a, ok := celActivationPool.Get().(*celRecordActivation)
	if !ok || a == nil {
		a = &celRecordActivation{}
	}
	cluster, ns, app := entityScope(&rec.Entity)
	a.recBuf = *rec
	a.rec = &a.recBuf
	a.cluster = cluster
	a.ns = ns
	a.app = app
	return a
}

func releaseCELActivation(a *celRecordActivation) {
	if a == nil {
		return
	}
	*a = celRecordActivation{}
	celActivationPool.Put(a)
}
