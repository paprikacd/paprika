package stream

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/ext"
	"github.com/google/cel-go/interpreter"
)

const (
	maxTriggerExpressionBytes = 2048
	maxRecordingTriggerRules  = 256
	triggerEvalCostLimit      = 100_000
	defaultTriggerRuleCool    = 60 * time.Second
	maxTriggerRuleCool        = 24 * time.Hour
	maxTriggerWindowSec       = 600
	defaultTriggerTestLimit   = 1000
	maxTriggerTestLimit       = 2000
	maxTriggerTestMatches     = 12
	triggerRulesFilename      = "recording-triggers.json"
)

// RecordingTriggerRule defines a user-authored CEL expression that
// automatically starts a Black-Box Flight Recorder capture when incoming
// stream records satisfy its criteria.
type RecordingTriggerRule struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Description   string        `json:"description,omitempty"`
	Expression    string        `json:"expression"`
	Enabled       bool          `json:"enabled"`
	Cluster       string        `json:"cluster,omitempty"`
	Namespace     string        `json:"namespace,omitempty"`
	Application   string        `json:"application,omitempty"`
	Severity      Severity      `json:"severity,omitempty"`
	PreWindow     time.Duration `json:"preWindow,omitempty"`
	PostWindow    time.Duration `json:"postWindow,omitempty"`
	Cooldown      time.Duration `json:"cooldown,omitempty"`
	SealImmediate bool          `json:"sealImmediate,omitempty"`

	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	LastTriggeredAt time.Time `json:"lastTriggeredAt,omitempty"`
	LastCapsuleID   string    `json:"lastCapsuleId,omitempty"`
	HitCount        uint64    `json:"hitCount,omitempty"`
	LastError       string    `json:"lastError,omitempty"`
}

// Clone returns a value copy of the rule safe for concurrent callers.
func (r *RecordingTriggerRule) Clone() RecordingTriggerRule {
	if r == nil {
		return RecordingTriggerRule{}
	}
	return *r
}

// TriggerTestRequest evaluates a candidate CEL expression against recent
// Horizon records without saving the rule or opening a Flight Recorder capture.
type TriggerTestRequest struct {
	Expression  string
	Cluster     string
	Namespace   string
	Application string
	Limit       int
	MaxMatches  int
}

// TriggerTestResult reports CEL compilation diagnostics and live Horizon match
// statistics for dry-run rule validation.
type TriggerTestResult struct {
	Valid              bool
	Error              string
	EvaluatedCount     int
	MatchedCount       int
	EvalDurationMicros int64
	MatchedRecords     []Record
}

type compiledTriggerRule struct {
	rule            RecordingTriggerRule
	program         cel.Program
	guards          CELFastPathGuards
	hitCount        atomic.Uint64
	lastTriggeredMs atomic.Int64
	lastCapsuleID   atomic.Pointer[string]
	lastError       atomic.Pointer[string]
}

func (c *compiledTriggerRule) snapshot() RecordingTriggerRule {
	out := c.rule
	out.HitCount = c.hitCount.Load()
	if ms := c.lastTriggeredMs.Load(); ms > 0 {
		out.LastTriggeredAt = time.UnixMilli(ms).UTC()
	}
	if ptr := c.lastCapsuleID.Load(); ptr != nil {
		out.LastCapsuleID = *ptr
	}
	if ptr := c.lastError.Load(); ptr != nil {
		out.LastError = *ptr
	}
	return out
}

func (c *compiledTriggerRule) matchesScope(rec *Record) bool {
	if c.rule.Cluster != "" && !strings.EqualFold(canonicalCluster(rec.Entity.Cluster), canonicalCluster(c.rule.Cluster)) {
		return false
	}
	if c.rule.Namespace != "" && !strings.EqualFold(rec.Entity.Namespace, c.rule.Namespace) {
		return false
	}
	if c.rule.Application != "" {
		app := rec.Entity.Application
		if app == "" {
			_, _, app = entityScope(&rec.Entity)
		}
		if !strings.EqualFold(app, c.rule.Application) {
			return false
		}
	}
	return true
}

// TriggerEngine compiles, persists, and lock-free evaluates CEL-based Flight
// Recorder triggers on the stream ingest hot path.
type TriggerEngine struct {
	env      *cel.Env
	dir      string
	horizon  *Horizon
	recorder *FlightRecorder
	nowFn    func() time.Time

	mu            sync.Mutex
	rules         map[string]*compiledTriggerRule
	order         []string
	nextSeq       atomic.Uint64
	enabled       atomic.Pointer[[]*compiledTriggerRule]
	onChange      atomic.Pointer[func([]RecordingTriggerRule)]
	cooldown      *ShardedLRU[string, time.Time]
	compiledCache *ShardedLRU[string, *cachedCELProgram]
	dirty         atomic.Bool
}

var (
	sharedTriggerEnvOnce sync.Once
	sharedTriggerEnv     *cel.Env
	sharedTriggerEnvErr  error
)

func triggerCELEnv() (*cel.Env, error) {
	sharedTriggerEnvOnce.Do(func() {
		sharedTriggerEnv, sharedTriggerEnvErr = cel.NewEnv(
			ext.Strings(),
			cel.DefaultUTCTimeZone(true),
			cel.CrossTypeNumericComparisons(true),
			cel.Variable("signal", cel.StringType),
			cel.Variable("severity", cel.StringType),
			cel.Variable("severity_level", cel.IntType),
			cel.Variable("cluster", cel.StringType),
			cel.Variable("ns", cel.StringType),
			cel.Variable("app", cel.StringType),
			cel.Variable("application", cel.StringType),
			cel.Variable("kind", cel.StringType),
			cel.Variable("api_version", cel.StringType),
			cel.Variable("name", cel.StringType),
			cel.Variable("pod", cel.StringType),
			cel.Variable("container", cel.StringType),
			cel.Variable("source", cel.StringType),
			cel.Variable("wire", cel.StringType),
			cel.Variable("summary", cel.StringType),
			cel.Variable("body", cel.StringType),
			cel.Variable("reason", cel.StringType),
			cel.Variable("trace_id", cel.StringType),
			cel.Variable("anomaly_id", cel.StringType),
			cel.Variable("has_anomaly", cel.BoolType),
			cel.Variable("span_duration_ms", cel.DoubleType),
			cel.Variable("coalesced_count", cel.IntType),
			cel.Variable("labels", cel.MapType(cel.StringType, cel.StringType)),
			cel.Variable("annotations", cel.MapType(cel.StringType, cel.StringType)),
			cel.Variable("entity", cel.MapType(cel.StringType, cel.StringType)),
			cel.Variable("metric", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("object", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("metadata", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("spec", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("status", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("record", cel.MapType(cel.StringType, cel.DynType)),
		)
	})
	if sharedTriggerEnvErr != nil {
		return nil, fmt.Errorf("create CEL trigger env: %w", sharedTriggerEnvErr)
	}
	return sharedTriggerEnv, nil
}

// NewTriggerEngine constructs a CEL recording trigger engine optionally backed
// by persistent JSON storage inside dir.
func NewTriggerEngine(dir string, horizon *Horizon, recorder *FlightRecorder, nowFn func() time.Time) *TriggerEngine {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	env, err := triggerCELEnv()
	if err != nil {
		env = nil
	}
	te := &TriggerEngine{
		env:      env,
		dir:      strings.TrimSpace(dir),
		horizon:  horizon,
		recorder: recorder,
		nowFn:    nowFn,
		rules:    make(map[string]*compiledTriggerRule),
		cooldown: NewShardedLRU[string, time.Time](LRUOptions[string, time.Time]{
			Shards:     16,
			MaxEntries: 4096,
			MaxBytes:   2 << 20,
			TTL:        maxTriggerRuleCool,
			Now:        nowFn,
		}),
		compiledCache: NewShardedLRU[string, *cachedCELProgram](LRUOptions[string, *cachedCELProgram]{
			Shards:     8,
			MaxEntries: 256,
			MaxBytes:   8 << 20,
			TTL:        10 * time.Minute,
			Now:        nowFn,
		}),
	}
	empty := make([]*compiledTriggerRule, 0)
	te.enabled.Store(&empty)
	if te.dir != "" {
		te.loadFromDisk()
	}
	return te
}

// ValidateExpression compiles a CEL recording trigger expression and verifies
// that it is syntactically valid, type-checked, and returns a boolean.
func (te *TriggerEngine) ValidateExpression(expr string) (cel.Program, error) {
	compiled, err := te.compileCached(expr)
	if err != nil {
		return nil, err
	}
	return compiled.program, nil
}

func (te *TriggerEngine) compileCached(expr string) (*cachedCELProgram, error) {
	clean, err := sanitizeCELExpression(expr)
	if err != nil {
		return nil, err
	}
	if hit := te.lookupCompiledCache(clean); hit != nil {
		return hit, nil
	}
	env, err := te.resolveCELEnv()
	if err != nil {
		return nil, err
	}
	entry, err := compileCELEntry(env, clean)
	if err != nil {
		return nil, err
	}
	if te != nil && te.compiledCache != nil {
		te.compiledCache.Put(clean, entry, int64(len(clean)+2048))
	}
	return entry, nil
}

func sanitizeCELExpression(expr string) (string, error) {
	clean := strings.TrimSpace(expr)
	if clean == "" {
		return "", errors.New("CEL expression is required")
	}
	if len(clean) > maxTriggerExpressionBytes {
		return "", fmt.Errorf("CEL expression exceeds maximum length of %d characters", maxTriggerExpressionBytes)
	}
	return clean, nil
}

func (te *TriggerEngine) lookupCompiledCache(clean string) *cachedCELProgram {
	if te == nil || te.compiledCache == nil {
		return nil
	}
	hit, ok := te.compiledCache.Get(clean)
	if !ok {
		return nil
	}
	return hit
}

func (te *TriggerEngine) resolveCELEnv() (*cel.Env, error) {
	if te != nil && te.env != nil {
		return te.env, nil
	}
	env, err := triggerCELEnv()
	if err != nil {
		return nil, fmt.Errorf("initialize CEL environment: %w", err)
	}
	return env, nil
}

func compileCELEntry(env *cel.Env, clean string) (*cachedCELProgram, error) {
	astObj, iss := env.Compile(clean)
	if iss != nil && iss.Err() != nil {
		errMsg := iss.Err().Error()
		if strings.Contains(errMsg, "reserved identifier: namespace") {
			return nil, fmt.Errorf("CEL compile error: %w (hint: 'namespace' is a CEL reserved keyword; use 'ns' or 'record.namespace')", iss.Err())
		}
		return nil, fmt.Errorf("CEL compile error: %w", iss.Err())
	}
	if !astObj.OutputType().IsExactType(cel.BoolType) {
		return nil, fmt.Errorf("CEL expression must evaluate to bool, got %s", astObj.OutputType().String())
	}
	nativeExpr := astObj.NativeRep().Expr()
	progOpts := []cel.ProgramOption{cel.EvalOptions(cel.OptOptimize)}
	if exprNeedsRuntimeCostLimit(nativeExpr) {
		progOpts = append(progOpts, cel.CostLimit(triggerEvalCostLimit))
	}
	prg, err := env.Program(astObj, progOpts...)
	if err != nil {
		return nil, fmt.Errorf("build CEL program: %w", err)
	}
	return &cachedCELProgram{
		program:    prg,
		guards:     extractCELFastPathGuards(nativeExpr),
		fieldPaths: extractCELObjectFieldPaths(nativeExpr),
	}, nil
}

// Upsert validates, compiles, stores, and optionally persists a CEL recording
// trigger rule. Empty ID generates a stable deterministic rule ID.
func (te *TriggerEngine) Upsert(in *RecordingTriggerRule) (RecordingTriggerRule, error) {
	if te == nil {
		return RecordingTriggerRule{}, errors.New("trigger engine is not initialized")
	}
	if in == nil {
		return RecordingTriggerRule{}, errors.New("recording trigger rule is required")
	}
	normalized, err := normalizeTriggerRule(in)
	if err != nil {
		return RecordingTriggerRule{}, err
	}
	cached, err := te.compileCached(normalized.Expression)
	if err != nil {
		return RecordingTriggerRule{}, err
	}

	now := te.nowFn()
	te.mu.Lock()
	if normalized.ID == "" {
		seq := te.nextSeq.Add(1)
		normalized.ID = "trig-" + strconv.FormatInt(now.Unix(), 36) + "-" + strconv.FormatUint(seq, 10)
	}
	existing, existed := te.rules[normalized.ID]
	if !existed && len(te.rules) >= maxRecordingTriggerRules {
		te.mu.Unlock()
		return RecordingTriggerRule{}, fmt.Errorf("maximum recording triggers (%d) reached", maxRecordingTriggerRules)
	}

	compiled := &compiledTriggerRule{
		rule:    normalized,
		program: cached.program,
		guards:  cached.guards,
	}
	te.insertCompiledRuleLocked(compiled, existing, existed, now)
	te.rebuildEnabledLocked()
	te.saveToDiskLocked()
	snap := compiled.snapshot()
	all := te.snapshotListLocked()
	te.mu.Unlock()
	te.notifyChange(all)
	return snap, nil
}

func (te *TriggerEngine) insertCompiledRuleLocked(compiled, existing *compiledTriggerRule, existed bool, now time.Time) {
	if existed {
		prev := existing.snapshot()
		compiled.rule.CreatedAt = prev.CreatedAt
		compiled.rule.UpdatedAt = now
		compiled.hitCount.Store(prev.HitCount)
		if !prev.LastTriggeredAt.IsZero() {
			compiled.lastTriggeredMs.Store(prev.LastTriggeredAt.UnixMilli())
		}
		if prev.LastCapsuleID != "" {
			idCopy := prev.LastCapsuleID
			compiled.lastCapsuleID.Store(&idCopy)
		}
	} else {
		if compiled.rule.CreatedAt.IsZero() {
			compiled.rule.CreatedAt = now
		}
		compiled.rule.UpdatedAt = now
		te.order = append(te.order, compiled.rule.ID)
	}
	te.rules[compiled.rule.ID] = compiled
}

// Delete removes a CEL recording trigger rule by ID.
func (te *TriggerEngine) Delete(id string) bool {
	if te == nil {
		return false
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return false
	}
	te.mu.Lock()
	if _, ok := te.rules[cleanID]; !ok {
		te.mu.Unlock()
		return false
	}
	delete(te.rules, cleanID)
	filtered := te.order[:0]
	for _, existingID := range te.order {
		if existingID != cleanID {
			filtered = append(filtered, existingID)
		}
	}
	te.order = filtered
	te.rebuildEnabledLocked()
	te.saveToDiskLocked()
	all := te.snapshotListLocked()
	te.mu.Unlock()
	te.notifyChange(all)
	return true
}

// SetOnChange registers an optional listener invoked whenever rules are added,
// updated, or deleted (used by K8sStreamer to dynamically attach CRD watchers).
func (te *TriggerEngine) SetOnChange(fn func([]RecordingTriggerRule)) {
	if te == nil {
		return
	}
	if fn == nil {
		te.onChange.Store(nil)
		return
	}
	te.onChange.Store(&fn)
}

func (te *TriggerEngine) notifyChange(rules []RecordingTriggerRule) {
	if ptr := te.onChange.Load(); ptr != nil && *ptr != nil {
		(*ptr)(rules)
	}
}

func (te *TriggerEngine) snapshotListLocked() []RecordingTriggerRule {
	out := make([]RecordingTriggerRule, 0, len(te.order))
	for _, id := range te.order {
		if c := te.rules[id]; c != nil {
			out = append(out, c.snapshot())
		}
	}
	return out
}

// TriggerKindRef identifies a Kubernetes Kind (and optional apiVersion)
// referenced inside an enabled CEL recording trigger expression.
type TriggerKindRef struct {
	Kind       string
	APIVersion string
}

var (
	celKindEqPattern       = regexp.MustCompile(`(?i)\bkind\s*==\s*"([A-Za-z][A-Za-z0-9_-]*)"`)
	celAPIVersionEqPattern = regexp.MustCompile(`(?i)\bapi_version\s*==\s*"([A-Za-z0-9_./-]+)"`)
)

// ExtractReferencedKinds parses enabled CEL rules for explicit Kubernetes
// `kind == "..."` references so K8sStreamer can attach dynamic CRD watchers.
// ScopedTriggerKindRef describes a Kubernetes Kind + optional apiVersion +
// optional cluster scope referenced by an enabled CEL recording trigger.
type ScopedTriggerKindRef struct {
	Kind       string
	APIVersion string
	Cluster    string
}

var celClusterEqPattern = regexp.MustCompile(`\bcluster\s*==\s*["']([^"']+)["']`)

// ExtractScopedTriggerKinds extracts distinct (cluster, kind, apiVersion)
// watch scopes from enabled CEL recording triggers so K8sStreamer attaches
// dynamic CRD informers strictly on matching clusters (or fleet-wide when
// cluster is empty).
func ExtractScopedTriggerKinds(rules []RecordingTriggerRule) []ScopedTriggerKindRef {
	seen := make(map[string]struct{})
	var out []ScopedTriggerKindRef
	for i := range rules {
		if !rules[i].Enabled {
			continue
		}
		cluster := strings.TrimSpace(rules[i].Cluster)
		if cluster == "" {
			if m := celClusterEqPattern.FindStringSubmatch(rules[i].Expression); len(m) == 2 {
				cluster = strings.TrimSpace(m[1])
			}
		}
		apiVer := ""
		if m := celAPIVersionEqPattern.FindStringSubmatch(rules[i].Expression); len(m) == 2 {
			apiVer = m[1]
		}
		for _, m := range celKindEqPattern.FindAllStringSubmatch(rules[i].Expression, -1) {
			if len(m) < 2 {
				continue
			}
			kind := m[1]
			key := strings.ToLower(cluster) + "|" + strings.ToLower(kind) + "|" + strings.ToLower(apiVer)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, ScopedTriggerKindRef{
				Kind:       kind,
				APIVersion: apiVer,
				Cluster:    cluster,
			})
		}
	}
	return out
}

// ExtractReferencedKinds extracts distinct Kubernetes Kind/apiVersion pairs
// referenced by enabled CEL triggers.
func ExtractReferencedKinds(rules []RecordingTriggerRule) []TriggerKindRef {
	seen := make(map[string]struct{})
	var out []TriggerKindRef
	for i := range rules {
		if !rules[i].Enabled {
			continue
		}
		apiVer := ""
		if m := celAPIVersionEqPattern.FindStringSubmatch(rules[i].Expression); len(m) == 2 {
			apiVer = m[1]
		}
		for _, m := range celKindEqPattern.FindAllStringSubmatch(rules[i].Expression, -1) {
			if len(m) < 2 {
				continue
			}
			kind := m[1]
			key := strings.ToLower(kind) + "|" + strings.ToLower(apiVer)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, TriggerKindRef{Kind: kind, APIVersion: apiVer})
		}
	}
	return out
}

// Get retrieves a trigger rule snapshot by ID.
func (te *TriggerEngine) Get(id string) (RecordingTriggerRule, bool) {
	if te == nil {
		return RecordingTriggerRule{}, false
	}
	te.mu.Lock()
	c, ok := te.rules[strings.TrimSpace(id)]
	te.mu.Unlock()
	if !ok || c == nil {
		return RecordingTriggerRule{}, false
	}
	return c.snapshot(), true
}

// List returns all configured CEL recording trigger rules ordered by creation.
func (te *TriggerEngine) List() []RecordingTriggerRule {
	if te == nil {
		return nil
	}
	te.mu.Lock()
	out := make([]RecordingTriggerRule, 0, len(te.order))
	for _, id := range te.order {
		if c := te.rules[id]; c != nil {
			out = append(out, c.snapshot())
		}
	}
	te.mu.Unlock()
	return out
}

// Evaluate checks all enabled CEL recording triggers against rec on the hot
// path without taking any mutex. Matching rules outside their per-entity
// cooldown open or extend a Black-Box Flight Recorder capture.
func (te *TriggerEngine) Evaluate(rec *Record) int {
	rules := te.activeRulesForEval(rec)
	if len(rules) == 0 {
		return 0
	}
	var act *celRecordActivation
	fired := 0
	for _, compiled := range rules {
		if !compiled.matchesScope(rec) || !compiled.guards.Matches(rec) {
			continue
		}
		if act == nil {
			act = acquireCELActivation(rec)
		}
		if te.evalAndFireRule(compiled, act, rec) {
			fired++
		}
	}
	releaseCELActivation(act)
	return fired
}

func (te *TriggerEngine) activeRulesForEval(rec *Record) []*compiledTriggerRule {
	if te == nil || rec == nil || te.recorder == nil {
		return nil
	}
	if ptr := te.enabled.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (te *TriggerEngine) evalAndFireRule(compiled *compiledTriggerRule, act *celRecordActivation, rec *Record) bool {
	matched, err := evalTriggerProgram(compiled.program, act)
	if err != nil {
		msg := truncateText(err.Error(), 240)
		compiled.lastError.Store(&msg)
		return false
	}
	if !matched {
		return false
	}
	return te.fireCompiledRule(compiled, rec)
}

func (te *TriggerEngine) fireCompiledRule(compiled *compiledTriggerRule, rec *Record) bool {
	now := te.nowFn()
	if !rec.Timestamp.IsZero() && rec.Timestamp.After(now) {
		now = rec.Timestamp
	}
	focusKey := rec.Entity.FocusKey()
	coolKey := compiled.rule.ID + "|" + focusKey
	cooldown := compiled.rule.Cooldown
	if cooldown <= 0 {
		cooldown = defaultTriggerRuleCool
	}
	if last, ok := te.cooldown.Get(coolKey); ok && now.Sub(last) < cooldown {
		return false
	}

	sev := compiled.rule.Severity
	if sev == 0 {
		sev = rec.Severity
		if sev == 0 {
			sev = SeverityWarning
		}
	}
	title := fmt.Sprintf("CEL trigger %q on %s", compiled.rule.Name, entityDisplayName(&rec.Entity))
	reason := fmt.Sprintf("CEL rule %q matched: %s", compiled.rule.Name, compiled.rule.Expression)
	sum, err := te.recorder.Trigger(&CaptureTriggerRequest{
		TriggerKind:   TriggerCEL,
		TriggerReason: reason,
		TriggerRuleID: compiled.rule.ID,
		Entity:        rec.Entity,
		Severity:      sev,
		Title:         title,
		PreWindow:     compiled.rule.PreWindow,
		PostWindow:    compiled.rule.PostWindow,
		SealImmediate: compiled.rule.SealImmediate,
	})
	if err != nil {
		msg := truncateText(err.Error(), 240)
		compiled.lastError.Store(&msg)
		return false
	}

	te.cooldown.Put(coolKey, now, int64(len(coolKey)+64))
	compiled.hitCount.Add(1)
	compiled.lastTriggeredMs.Store(now.UnixMilli())
	capID := sum.ID
	compiled.lastCapsuleID.Store(&capID)
	emptyErr := ""
	compiled.lastError.Store(&emptyErr)
	te.dirty.Store(true)
	return true
}

// Test compiles req.Expression and dry-run evaluates it zero-copy against
// recent records from Horizon without mutating state or opening captures.
func (te *TriggerEngine) Test(req *TriggerTestRequest) TriggerTestResult {
	if te == nil || req == nil {
		return TriggerTestResult{Valid: false, Error: "trigger test request is required"}
	}
	start := time.Now()
	cached, err := te.compileCached(req.Expression)
	if err != nil {
		return TriggerTestResult{
			Valid:              false,
			Error:              err.Error(),
			EvalDurationMicros: time.Since(start).Microseconds(),
		}
	}
	if te.horizon == nil {
		return TriggerTestResult{
			Valid:              true,
			EvalDurationMicros: time.Since(start).Microseconds(),
		}
	}

	limit := clampTriggerTestLimit(req.Limit)
	maxMatches := clampTriggerMaxMatches(req.MaxMatches)
	filter := buildScopeFilter(req.Cluster, req.Namespace, req.Application)
	res := evalTriggerDryRunZeroCopy(te.horizon, CompileFilter(filter), cached, limit, maxMatches)
	res.EvalDurationMicros = time.Since(start).Microseconds()
	return res
}

func clampTriggerTestLimit(limit int) int {
	if limit <= 0 || limit > maxTriggerTestLimit {
		return defaultTriggerTestLimit
	}
	return limit
}

func clampTriggerMaxMatches(n int) int {
	if n <= 0 {
		return maxTriggerTestMatches
	}
	return min(n, 200)
}

func evalTriggerDryRunZeroCopy(
	h *Horizon,
	q *CompiledQuery,
	cached *cachedCELProgram,
	limit, maxMatches int,
) TriggerTestResult {
	res := TriggerTestResult{
		Valid:          true,
		MatchedRecords: make([]Record, 0, min(limit, maxMatches)),
	}
	act := acquireCELActivation(&Record{})
	defer releaseCELActivation(act)

	h.ScanRecent(q, limit, func(rec *Record) bool {
		res.EvaluatedCount++
		if !cached.guards.Matches(rec) {
			return true
		}
		resetCELActivation(act, rec)
		matched, evalErr := evalTriggerProgram(cached.program, act)
		if evalErr != nil {
			res.Valid = false
			res.Error = evalErr.Error()
			return false
		}
		if matched {
			res.MatchedCount++
			if len(res.MatchedRecords) < maxMatches {
				res.MatchedRecords = append(res.MatchedRecords, rec.Clone())
			}
		}
		return true
	})
	for i, j := 0, len(res.MatchedRecords)-1; i < j; i, j = i+1, j-1 {
		res.MatchedRecords[i], res.MatchedRecords[j] = res.MatchedRecords[j], res.MatchedRecords[i]
	}
	return res
}

func resetCELActivation(a *celRecordActivation, rec *Record) {
	cluster, ns, app := entityScope(&rec.Entity)
	*a = celRecordActivation{
		recBuf:  *rec,
		cluster: cluster,
		ns:      ns,
		app:     app,
	}
	a.rec = &a.recBuf
}

// Flush persists rule hit metadata to disk if any triggers fired since the
// last write. Safe to call on periodic sweeps and clean engine shutdown.
func (te *TriggerEngine) Flush() {
	if te == nil || te.dir == "" || !te.dirty.Swap(false) {
		return
	}
	te.mu.Lock()
	te.saveToDiskLocked()
	te.mu.Unlock()
}

// PurgeExpired removes TTL-expired cooldown entries and flushes dirty stats.
func (te *TriggerEngine) PurgeExpired() int {
	if te == nil {
		return 0
	}
	te.Flush()
	if te.cooldown == nil {
		return 0
	}
	return te.cooldown.PurgeExpired()
}

func (te *TriggerEngine) rebuildEnabledLocked() {
	active := make([]*compiledTriggerRule, 0, len(te.order))
	for _, id := range te.order {
		if c := te.rules[id]; c != nil && c.rule.Enabled {
			active = append(active, c)
		}
	}
	te.enabled.Store(&active)
}

func (te *TriggerEngine) saveToDiskLocked() {
	if te.dir == "" {
		return
	}
	cleanDir := filepath.Clean(te.dir)
	if err := os.MkdirAll(cleanDir, 0o750); err != nil {
		return
	}
	snapshot := make([]RecordingTriggerRule, 0, len(te.order))
	for _, id := range te.order {
		if c := te.rules[id]; c != nil {
			snapshot = append(snapshot, c.snapshot())
		}
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return
	}
	target := filepath.Join(cleanDir, triggerRulesFilename)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, target); err != nil {
		if rmErr := os.Remove(tmp); rmErr != nil {
			return
		}
	}
}

func (te *TriggerEngine) loadFromDisk() {
	cleanDir := filepath.Clean(te.dir)
	target := filepath.Join(cleanDir, triggerRulesFilename)
	data, err := os.ReadFile(target)
	if err != nil {
		return
	}
	var persisted []RecordingTriggerRule
	if err := json.Unmarshal(data, &persisted); err != nil {
		return
	}
	sort.SliceStable(persisted, func(i, j int) bool {
		return persisted[i].CreatedAt.Before(persisted[j].CreatedAt)
	})
	te.mu.Lock()
	defer te.mu.Unlock()
	for i := range persisted {
		rule := persisted[i]
		if len(te.rules) >= maxRecordingTriggerRules {
			break
		}
		cached, compErr := te.compileCached(rule.Expression)
		if compErr != nil {
			continue
		}
		c := &compiledTriggerRule{rule: rule, program: cached.program, guards: cached.guards}
		c.hitCount.Store(rule.HitCount)
		if !rule.LastTriggeredAt.IsZero() {
			c.lastTriggeredMs.Store(rule.LastTriggeredAt.UnixMilli())
		}
		if rule.LastCapsuleID != "" {
			idCopy := rule.LastCapsuleID
			c.lastCapsuleID.Store(&idCopy)
		}
		te.rules[rule.ID] = c
		te.order = append(te.order, rule.ID)
	}
	te.rebuildEnabledLocked()
}

func normalizeTriggerRule(in *RecordingTriggerRule) (RecordingTriggerRule, error) {
	out := in.Clone()
	out.ID = sanitizeRuleID(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Description = strings.TrimSpace(out.Description)
	out.Expression = strings.TrimSpace(out.Expression)
	out.Cluster = strings.TrimSpace(out.Cluster)
	out.Namespace = strings.TrimSpace(out.Namespace)
	out.Application = strings.TrimSpace(out.Application)

	if out.Name == "" {
		return RecordingTriggerRule{}, errors.New("recording trigger name is required")
	}
	if len(out.Name) > 120 {
		out.Name = out.Name[:120]
	}
	if len(out.Description) > 400 {
		out.Description = out.Description[:400]
	}
	if out.PreWindow < 0 {
		out.PreWindow = 0
	}
	if out.PreWindow > maxTriggerWindowSec*time.Second {
		out.PreWindow = maxTriggerWindowSec * time.Second
	}
	if out.PostWindow < 0 {
		out.PostWindow = 0
	}
	if out.PostWindow > maxTriggerWindowSec*time.Second {
		out.PostWindow = maxTriggerWindowSec * time.Second
	}
	if out.Cooldown <= 0 {
		out.Cooldown = defaultTriggerRuleCool
	}
	if out.Cooldown > maxTriggerRuleCool {
		out.Cooldown = maxTriggerRuleCool
	}
	return out, nil
}

func isRuleIDChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_'
}

func sanitizeRuleID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(trimmed), 64))
	for i := range len(trimmed) {
		if isRuleIDChar(trimmed[i]) {
			b.WriteByte(trimmed[i])
			if b.Len() >= 64 {
				break
			}
		}
	}
	return b.String()
}

func buildScopeFilter(cluster, namespace, application string) *Filter {
	f := &Filter{}
	if c := strings.TrimSpace(cluster); c != "" {
		f.Clusters = map[string]bool{c: true}
	}
	if ns := strings.TrimSpace(namespace); ns != "" {
		f.Namespaces = map[string]bool{ns: true}
	}
	if app := strings.TrimSpace(application); app != "" {
		f.Applications = map[string]bool{app: true}
	}
	return f
}

func evalTriggerProgram(prg cel.Program, act interpreter.Activation) (bool, error) {
	out, _, err := prg.Eval(act)
	if err != nil {
		// In a heterogeneous K8s/telemetry stream, a missing dynamic CRD/map key
		// on an unrelated record is simply a non-match rather than a rule error.
		if strings.Contains(err.Error(), "no such key") {
			return false, nil
		}
		return false, fmt.Errorf("evaluate CEL trigger: %w", err)
	}
	matched, ok := out.Value().(bool)
	if !ok {
		return false, fmt.Errorf("unexpected CEL result type %T", out.Value())
	}
	return matched, nil
}

// celRecordActivation adapts a stream.Record directly to cel-go's
// interpreter.Activation interface so common expressions evaluate without
// building full nested maps unless explicitly referenced.
type celRecordActivation struct {
	recBuf      Record
	rec         *Record
	cluster     string
	ns          string
	app         string
	labels      map[string]string
	annotations map[string]string
	entity      map[string]string
	metric      map[string]any
	object      map[string]any
	metadata    map[string]any
	spec        map[string]any
	status      map[string]any
	record      map[string]any
}

var (
	emptyStringMap = map[string]string{}
	emptyAnyMap    = map[string]any{}
)

func (a *celRecordActivation) Parent() interpreter.Activation { return nil }

func (a *celRecordActivation) ResolveName(name string) (any, bool) {
	if val, ok := a.resolveScalar(name); ok {
		return val, true
	}
	if val, ok := a.resolveObjectSection(name); ok {
		return val, true
	}
	switch name {
	case "labels":
		return a.labelsMap(), true
	case "annotations":
		return a.annotationsMap(), true
	case "entity":
		return a.entityMap(), true
	case "metric":
		return a.metricMap(), true
	case "record":
		return a.recordMap(), true
	default:
		return nil, false
	}
}

func (a *celRecordActivation) resolveObjectSection(name string) (any, bool) {
	switch name {
	case "object":
		return a.objectMap(), true
	case "metadata":
		return a.metadataMap(), true
	case "spec":
		return a.specMap(), true
	case "status":
		return a.statusMap(), true
	default:
		return nil, false
	}
}

func (a *celRecordActivation) resolveScalar(name string) (any, bool) {
	if val, ok := a.resolveEntityScalar(name); ok {
		return val, true
	}
	if val, ok := a.resolveSignalMetaScalar(name); ok {
		return val, true
	}
	return a.resolveContentScalar(name)
}

func (a *celRecordActivation) resolveEntityScalar(name string) (any, bool) {
	switch name {
	case "cluster":
		return types.String(a.cluster), true
	case "ns":
		return types.String(a.ns), true
	case "app", "application":
		return types.String(a.app), true
	case "kind":
		return types.String(a.rec.Entity.Kind), true
	case "api_version":
		return types.String(a.rec.Entity.APIVersion), true
	case "name":
		return types.String(a.rec.Entity.Name), true
	case "pod":
		return types.String(a.rec.Entity.Pod), true
	case "container":
		return types.String(a.rec.Entity.Container), true
	default:
		return nil, false
	}
}

func (a *celRecordActivation) resolveSignalMetaScalar(name string) (any, bool) {
	switch name {
	case "signal":
		return types.String(a.rec.Signal), true
	case "severity":
		return types.String(a.rec.Severity.String()), true
	case "severity_level":
		return types.Int(a.rec.Severity), true
	case "source":
		return types.String(a.rec.Source), true
	case "wire":
		return types.String(a.rec.WireEncoding), true
	case "reason":
		return types.String(a.rec.Labels["reason"]), true
	default:
		return nil, false
	}
}

func (a *celRecordActivation) resolveContentScalar(name string) (any, bool) {
	switch name {
	case "summary":
		return types.String(a.rec.Summary), true
	case "body":
		return types.String(a.rec.Body), true
	case "trace_id":
		return types.String(a.rec.TraceID), true
	case "anomaly_id":
		return types.String(a.rec.AnomalyID), true
	case "has_anomaly":
		return types.Bool(a.rec.AnomalyID != ""), true
	case "span_duration_ms":
		return types.Double(a.rec.SpanDurationMs), true
	case "coalesced_count":
		return types.Int(a.rec.CoalescedCount), true
	default:
		return nil, false
	}
}

func (a *celRecordActivation) labelsMap() map[string]string {
	if a.labels != nil {
		return a.labels
	}
	if len(a.rec.Labels) == 0 {
		a.labels = emptyStringMap
		return a.labels
	}
	a.labels = a.rec.Labels
	return a.labels
}

func (a *celRecordActivation) annotationsMap() map[string]string {
	if a.annotations != nil {
		return a.annotations
	}
	metaMap, ok := a.rec.Object["metadata"].(map[string]any)
	if !ok {
		a.annotations = emptyStringMap
		return a.annotations
	}
	switch raw := metaMap["annotations"].(type) {
	case map[string]string:
		if len(raw) > 0 {
			a.annotations = raw
			return a.annotations
		}
	case map[string]any:
		if len(raw) > 0 {
			out := make(map[string]string, len(raw))
			for k, v := range raw {
				if s, okStr := v.(string); okStr {
					out[k] = s
				}
			}
			a.annotations = out
			return a.annotations
		}
	}
	a.annotations = emptyStringMap
	return a.annotations
}

func (a *celRecordActivation) entityMap() map[string]string {
	if a.entity != nil {
		return a.entity
	}
	a.entity = map[string]string{
		"cluster":     a.cluster,
		"namespace":   a.ns,
		"application": a.app,
		"kind":        a.rec.Entity.Kind,
		"name":        a.rec.Entity.Name,
		"pod":         a.rec.Entity.Pod,
		"container":   a.rec.Entity.Container,
		"api_version": a.rec.Entity.APIVersion,
	}
	return a.entity
}

func (a *celRecordActivation) metricMap() map[string]any {
	if a.metric != nil {
		return a.metric
	}
	if a.rec.Metric == nil {
		a.metric = map[string]any{
			"present":  false,
			"name":     "",
			"value":    0.0,
			"baseline": 0.0,
			"z_score":  0.0,
			"unit":     "",
		}
		return a.metric
	}
	a.metric = map[string]any{
		"present":  true,
		"name":     a.rec.Metric.MetricName,
		"value":    a.rec.Metric.Value,
		"baseline": a.rec.Metric.BaselineMean,
		"z_score":  a.rec.Metric.ZScore,
		"unit":     a.rec.Metric.Unit,
	}
	return a.metric
}

func (a *celRecordActivation) objectMap() map[string]any {
	if a.object != nil {
		return a.object
	}
	if len(a.rec.Object) > 0 {
		a.object = a.rec.Object
		return a.object
	}
	a.object = map[string]any{
		"apiVersion": a.rec.Entity.APIVersion,
		"kind":       a.rec.Entity.Kind,
		"metadata":   a.metadataMap(),
		"spec":       emptyAnyMap,
		"status":     emptyAnyMap,
	}
	return a.object
}

func (a *celRecordActivation) metadataMap() map[string]any {
	if a.metadata != nil {
		return a.metadata
	}
	if sub, ok := a.rec.Object["metadata"].(map[string]any); ok && len(sub) > 0 {
		a.metadata = sub
		return a.metadata
	}
	a.metadata = map[string]any{
		"name":            a.rec.Entity.Name,
		"namespace":       a.ns,
		"resourceVersion": a.rec.ResourceVersion,
		"labels":          a.labelsMap(),
	}
	return a.metadata
}

func (a *celRecordActivation) specMap() map[string]any {
	if a.spec != nil {
		return a.spec
	}
	if sub, ok := a.rec.Object["spec"].(map[string]any); ok {
		a.spec = sub
		return a.spec
	}
	a.spec = emptyAnyMap
	return a.spec
}

func (a *celRecordActivation) statusMap() map[string]any {
	if a.status != nil {
		return a.status
	}
	if sub, ok := a.rec.Object["status"].(map[string]any); ok {
		a.status = sub
		return a.status
	}
	a.status = emptyAnyMap
	return a.status
}

func (a *celRecordActivation) recordMap() map[string]any {
	if a.record != nil {
		return a.record
	}
	a.record = map[string]any{
		"signal":           string(a.rec.Signal),
		"severity":         a.rec.Severity.String(),
		"severity_level":   int64(a.rec.Severity),
		"cluster":          a.cluster,
		"namespace":        a.ns,
		"ns":               a.ns,
		"app":              a.app,
		"application":      a.app,
		"kind":             a.rec.Entity.Kind,
		"api_version":      a.rec.Entity.APIVersion,
		"name":             a.rec.Entity.Name,
		"pod":              a.rec.Entity.Pod,
		"container":        a.rec.Entity.Container,
		"source":           a.rec.Source,
		"wire":             string(a.rec.WireEncoding),
		"summary":          a.rec.Summary,
		"body":             a.rec.Body,
		"reason":           a.rec.Labels["reason"],
		"trace_id":         a.rec.TraceID,
		"anomaly_id":       a.rec.AnomalyID,
		"has_anomaly":      a.rec.AnomalyID != "",
		"span_duration_ms": a.rec.SpanDurationMs,
		"coalesced_count":  int64(a.rec.CoalescedCount),
		"labels":           a.labelsMap(),
		"annotations":      a.annotationsMap(),
		"entity":           a.entityMap(),
		"metric":           a.metricMap(),
		"object":           a.objectMap(),
		"metadata":         a.metadataMap(),
		"spec":             a.specMap(),
		"status":           a.statusMap(),
	}
	return a.record
}
