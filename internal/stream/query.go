package stream

import (
	"maps"
	"strings"
	"sync"
	"time"
)

var haystackBuilderPool = sync.Pool{
	New: func() any {
		b := &strings.Builder{}
		b.Grow(256)
		return b
	},
}

// CompiledQuery is an immutable, pre-parsed predicate compiled from a Filter
// plus its structured Query Horizon DSL expression (e.g.
// `cluster:prod-eu namespace:commerce severity>=warning kind:Pod reason:OOMKilled -ns:kube-system`).
type CompiledQuery struct {
	Clusters           map[string]bool
	ExcludeClusters    map[string]bool
	Namespaces         map[string]bool
	ExcludeNamespaces  map[string]bool
	Applications       map[string]bool
	ExcludeApps        map[string]bool
	Kinds              map[string]bool
	ExcludeKinds       map[string]bool
	APIVersions        map[string]bool
	ExcludeAPIVersions map[string]bool
	APIGroups          map[string]bool
	ExcludeAPIGroups   map[string]bool
	Reasons            map[string]bool
	ExcludeReasons     map[string]bool
	Signals            map[string]bool
	ExcludeSignals     map[string]bool
	WireEncodings      map[string]bool
	ExcludeWires       map[string]bool
	LabelSelector      map[string]string
	Sources            []string
	Pods               []string
	TraceIDs           []string
	Terms              []string
	ExcludeTerms       []string
	MinSeverity        Severity
	MaxSeverity        Severity
	ExcludeSeverities  map[Severity]bool
	Window             time.Duration

	// Single-value lowercased fast paths eliminate Go map hashing on the
	// ~95% of subscriptions/queries that narrow to one cluster/ns/signal/kind.
	onlyCluster    string
	onlyNamespace  string
	onlyKind       string
	onlyAPIVersion string
	onlyAPIGroup   string
	onlySignal     string
	onlyReason     string
	onlyWire       string
}

// CompileFilter compiles f (including structured query tokens inside f.Search)
// into a fast reusable CompiledQuery. A nil Filter compiles to a match-all query.
func CompileFilter(f *Filter) *CompiledQuery {
	q := &CompiledQuery{}
	if f == nil {
		return q
	}
	q.Clusters = copyLowerSet(f.Clusters)
	q.Namespaces = copyLowerSet(f.Namespaces)
	q.ExcludeNamespaces = copyLowerSet(f.ExcludeNamespaces)
	q.Applications = copyLowerSet(f.Applications)
	q.Kinds = copyLowerSet(f.Kinds)
	q.APIVersions = copyLowerSet(f.APIVersions)
	q.APIGroups = copyLowerSet(f.APIGroups)
	q.Reasons = copyLowerSet(f.Reasons)
	q.Signals = copySignalSet(f.Signals)
	q.WireEncodings = copyWireSet(f.WireEncodings)
	if len(f.LabelSelector) > 0 {
		q.LabelSelector = make(map[string]string, len(f.LabelSelector))
		for k, v := range f.LabelSelector {
			ck := strings.ToLower(strings.TrimSpace(k))
			if ck != "" {
				q.LabelSelector[ck] = strings.ToLower(strings.TrimSpace(v))
			}
		}
	}
	q.MinSeverity = f.MinSeverity
	q.Window = f.Window

	if strings.TrimSpace(f.Search) != "" {
		q.parseSearchDSL(f.Search)
	}
	q.finalizeFastPaths()
	return q
}

func (q *CompiledQuery) finalizeFastPaths() {
	q.onlyCluster = singleSetKey(q.Clusters)
	q.onlyNamespace = singleSetKey(q.Namespaces)
	q.onlyKind = singleSetKey(q.Kinds)
	q.onlyAPIVersion = singleSetKey(q.APIVersions)
	q.onlyAPIGroup = singleSetKey(q.APIGroups)
	q.onlySignal = singleSetKey(q.Signals)
	q.onlyReason = singleSetKey(q.Reasons)
	q.onlyWire = singleSetKey(q.WireEncodings)
}

func singleSetKey(m map[string]bool) string {
	if len(m) != 1 {
		return ""
	}
	for k := range m {
		return k
	}
	return ""
}

// IsUnscoped reports whether the query imposes no cluster/namespace/app/kind/reason
// narrowing criteria.
func (q *CompiledQuery) IsUnscoped() bool {
	if q == nil {
		return true
	}
	return !q.hasEntityScope() && !q.hasDetailScope()
}

func (q *CompiledQuery) hasEntityScope() bool {
	return len(q.Clusters) > 0 || len(q.Namespaces) > 0 || len(q.Applications) > 0 ||
		len(q.Kinds) > 0 || len(q.APIVersions) > 0 || len(q.APIGroups) > 0
}

func (q *CompiledQuery) hasDetailScope() bool {
	return len(q.Reasons) > 0 || len(q.LabelSelector) > 0 ||
		len(q.Pods) > 0 || len(q.TraceIDs) > 0 || len(q.Terms) > 0
}

// MatchesRecord reports whether rec satisfies all compiled query predicates.
func (q *CompiledQuery) MatchesRecord(rec *Record, now time.Time) bool {
	if q == nil || rec == nil {
		return true
	}
	if !q.matchesSeverity(rec.Severity) || !q.matchesWindow(rec.Timestamp, now) {
		return false
	}
	if !q.matchesSignal(string(rec.Signal)) || !q.matchesWire(string(rec.WireEncoding)) {
		return false
	}
	if !q.matchesEntity(&rec.Entity) || !q.matchesRecordDetails(rec) {
		return false
	}
	return q.matchesTerms(&rec.Entity, rec.Labels, rec.Summary, rec.Body, rec.Source, rec.TraceID)
}

// MatchesAnomaly reports whether ev satisfies entity, severity, signal, and search criteria.
func (q *CompiledQuery) MatchesAnomaly(ev *AnomalyEvent) bool {
	if q == nil || ev == nil {
		return true
	}
	if !q.matchesSeverity(ev.Severity) || !q.matchesEntity(&ev.Entity) {
		return false
	}
	if !q.matchesAnomalySignals(ev) || !q.matchesAnomalyReason(ev) {
		return false
	}
	if len(q.LabelSelector) > 0 && !matchesLabels(q.LabelSelector, ev.Metadata) {
		return false
	}
	return q.matchesTerms(&ev.Entity, ev.Metadata, ev.Title, ev.Summary, ev.Detector, ev.CausalityHint)
}

// MatchesFocusTarget reports whether target falls inside the query's cluster,
// namespace, and application scope.
func (q *CompiledQuery) MatchesFocusTarget(t *FocusTarget) bool {
	if q == nil || t == nil {
		return true
	}
	entity := EntityKey{Cluster: t.Cluster, Namespace: t.Namespace, Application: t.Application}
	if !q.matchesClusterAndNS(&entity) {
		return false
	}
	return q.matchesApplication(&entity)
}

// MatchesK8sIngress reports whether a Kubernetes event with the given metadata
// would satisfy this subscription's entity/kind/reason/severity/signal predicates.
func (q *CompiledQuery) MatchesK8sIngress(cluster, ns, app, kind, reason string, sev Severity) bool {
	if q == nil {
		return true
	}
	if !q.matchesSeverity(sev) || !q.matchesSignal(string(SignalK8sEvent)) {
		return false
	}
	entity := EntityKey{Cluster: cluster, Namespace: ns, Application: app, Kind: kind}
	if !q.matchesEntity(&entity) {
		return false
	}
	return q.matchesReason(reason)
}

func (q *CompiledQuery) matchesSeverity(sev Severity) bool {
	if q.MinSeverity > 0 && sev < q.MinSeverity {
		return false
	}
	if q.MaxSeverity > 0 && sev > q.MaxSeverity {
		return false
	}
	return !q.ExcludeSeverities[sev]
}

func (q *CompiledQuery) matchesWindow(ts, now time.Time) bool {
	return q.Window <= 0 || now.IsZero() || ts.IsZero() || now.Sub(ts) <= q.Window
}

func (q *CompiledQuery) matchesSignal(sig string) bool {
	if q.onlySignal != "" && len(q.ExcludeSignals) == 0 {
		return asciiEqualFoldLower(sig, q.onlySignal)
	}
	if len(q.Signals) == 0 && len(q.ExcludeSignals) == 0 {
		return true
	}
	if len(q.Signals) > 0 && !inLowerSet(q.Signals, sig) {
		return false
	}
	return !inLowerSet(q.ExcludeSignals, sig)
}

func (q *CompiledQuery) matchesWire(wire string) bool {
	if len(q.WireEncodings) == 0 && len(q.ExcludeWires) == 0 {
		return true
	}
	if q.onlyWire != "" && len(q.ExcludeWires) == 0 && asciiEqualFoldLower(wire, q.onlyWire) {
		return true
	}
	low := normalizeWireToken(wire)
	if len(q.WireEncodings) > 0 && !q.WireEncodings[low] {
		return false
	}
	return !q.ExcludeWires[low]
}

func (q *CompiledQuery) matchesEntity(entity *EntityKey) bool {
	if !q.matchesClusterAndNS(entity) || !q.matchesApplication(entity) {
		return false
	}
	if !q.matchesKind(entity.Kind) || !q.matchesAPIVersion(entity.APIVersion) || !q.matchesAPIGroup(entity.APIVersion) {
		return false
	}
	return matchesAnyPrefixOrSubstr(q.Pods, entity.Pod, entity.Name)
}

func (q *CompiledQuery) matchesAPIVersion(raw string) bool {
	if q.onlyAPIVersion != "" && len(q.ExcludeAPIVersions) == 0 {
		return asciiEqualFoldLower(trimSpaceFast(raw), q.onlyAPIVersion)
	}
	if len(q.APIVersions) == 0 && len(q.ExcludeAPIVersions) == 0 {
		return true
	}
	av := trimSpaceFast(raw)
	if len(q.APIVersions) > 0 && !inLowerSet(q.APIVersions, av) {
		return false
	}
	return av == "" || !inLowerSet(q.ExcludeAPIVersions, av)
}

func (q *CompiledQuery) matchesAPIGroup(rawAPIVersion string) bool {
	if len(q.APIGroups) == 0 && len(q.ExcludeAPIGroups) == 0 {
		return true
	}
	grp := extractAPIGroup(rawAPIVersion)
	if q.onlyAPIGroup != "" && len(q.ExcludeAPIGroups) == 0 {
		return asciiEqualFoldLower(grp, q.onlyAPIGroup)
	}
	if len(q.APIGroups) > 0 && !inLowerSet(q.APIGroups, grp) {
		return false
	}
	return grp == "" || !inLowerSet(q.ExcludeAPIGroups, grp)
}

func extractAPIGroup(apiVersion string) string {
	av := trimSpaceFast(apiVersion)
	if av == "" {
		return ""
	}
	if grp, _, hasSlash := strings.Cut(av, "/"); hasSlash {
		return grp
	}
	return "core"
}

func (q *CompiledQuery) matchesKind(raw string) bool {
	if q.onlyKind != "" && len(q.ExcludeKinds) == 0 {
		return asciiEqualFoldLower(trimSpaceFast(raw), q.onlyKind)
	}
	if len(q.Kinds) == 0 && len(q.ExcludeKinds) == 0 {
		return true
	}
	kind := trimSpaceFast(raw)
	if len(q.Kinds) > 0 && !inLowerSet(q.Kinds, kind) {
		return false
	}
	return kind == "" || !inLowerSet(q.ExcludeKinds, kind)
}

func (q *CompiledQuery) matchesClusterAndNS(entity *EntityKey) bool {
	return q.matchesCluster(entity.Cluster) && q.matchesNamespace(entity.Namespace)
}

func (q *CompiledQuery) matchesCluster(raw string) bool {
	if len(q.Clusters) == 0 && len(q.ExcludeClusters) == 0 {
		return true
	}
	cluster := trimSpaceFast(raw)
	if cluster == "" {
		cluster = "in-cluster"
	}
	if q.onlyCluster != "" && len(q.ExcludeClusters) == 0 {
		return asciiEqualFoldLower(cluster, q.onlyCluster)
	}
	if len(q.Clusters) > 0 && !inLowerSet(q.Clusters, cluster) {
		return false
	}
	return !inLowerSet(q.ExcludeClusters, cluster)
}

func (q *CompiledQuery) matchesNamespace(raw string) bool {
	if len(q.Namespaces) == 0 && len(q.ExcludeNamespaces) == 0 {
		return true
	}
	ns := trimSpaceFast(raw)
	if q.onlyNamespace != "" && len(q.ExcludeNamespaces) == 0 {
		return asciiEqualFoldLower(ns, q.onlyNamespace)
	}
	if len(q.Namespaces) > 0 && !inLowerSet(q.Namespaces, ns) {
		return false
	}
	return ns == "" || !inLowerSet(q.ExcludeNamespaces, ns)
}

func (q *CompiledQuery) matchesApplication(entity *EntityKey) bool {
	if len(q.Applications) == 0 && len(q.ExcludeApps) == 0 {
		return true
	}
	app := resolvedAppTrimmed(entity)
	name := trimSpaceFast(entity.Name)
	if len(q.Applications) > 0 && !inLowerSet(q.Applications, app) && !inLowerSet(q.Applications, name) {
		return false
	}
	return (app == "" || !inLowerSet(q.ExcludeApps, app)) && (name == "" || !inLowerSet(q.ExcludeApps, name))
}

func resolvedAppTrimmed(entity *EntityKey) string {
	app := trimSpaceFast(entity.Application)
	if app == "" && entity.Kind != "" && entity.Name != "" {
		return inferAppFromName(entity.Kind, entity.Name)
	}
	return app
}

func (q *CompiledQuery) matchesRecordDetails(rec *Record) bool {
	if len(q.Reasons) > 0 || len(q.ExcludeReasons) > 0 {
		if !q.matchesReason(rec.Labels["reason"]) {
			return false
		}
	}
	if len(q.LabelSelector) > 0 && !matchesLabels(q.LabelSelector, rec.Labels) {
		return false
	}
	if !matchesAnyPrefixOrSubstr(q.Sources, rec.Source) {
		return false
	}
	return matchesAnyPrefixOrSubstr(q.TraceIDs, rec.TraceID)
}

func (q *CompiledQuery) matchesReason(reason string) bool {
	if len(q.Reasons) == 0 && len(q.ExcludeReasons) == 0 {
		return true
	}
	trimmed := trimSpaceFast(reason)
	if q.onlyReason != "" && len(q.ExcludeReasons) == 0 {
		return asciiEqualFoldLower(trimmed, q.onlyReason)
	}
	if len(q.Reasons) > 0 && !inLowerSet(q.Reasons, trimmed) {
		return false
	}
	return trimmed == "" || !inLowerSet(q.ExcludeReasons, trimmed)
}

func (q *CompiledQuery) matchesAnomalySignals(ev *AnomalyEvent) bool {
	if len(q.Signals) == 0 {
		return true
	}
	if q.Signals[string(SignalAnomaly)] {
		return true
	}
	for _, s := range ev.AffectedSignals {
		if q.Signals[string(s)] {
			return true
		}
	}
	return false
}

func (q *CompiledQuery) matchesAnomalyReason(ev *AnomalyEvent) bool {
	if len(q.Reasons) == 0 && len(q.ExcludeReasons) == 0 {
		return true
	}
	reason := ""
	if ev.Metadata != nil {
		reason = ev.Metadata["reason"]
	}
	if reason == "" {
		reason = ev.Detector
	}
	return q.matchesReason(reason)
}

func (q *CompiledQuery) matchesTerms(entity *EntityKey, labels map[string]string, texts ...string) bool {
	if len(q.Terms) == 0 && len(q.ExcludeTerms) == 0 {
		return true
	}
	b, ok := haystackBuilderPool.Get().(*strings.Builder)
	if !ok || b == nil {
		b = &strings.Builder{}
	}
	b.Reset()
	writeSearchHaystack(b, entity, labels, texts...)
	matched := matchesHaystackTerms(b.String(), q.Terms, q.ExcludeTerms)
	if b.Cap() <= 16<<10 {
		b.Reset()
		haystackBuilderPool.Put(b)
	}
	return matched
}

func matchesHaystackTerms(haystack string, include, exclude []string) bool {
	for _, term := range include {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	for _, excl := range exclude {
		if strings.Contains(haystack, excl) {
			return false
		}
	}
	return true
}

func writeSearchHaystack(b *strings.Builder, entity *EntityKey, labels map[string]string, texts ...string) {
	for _, s := range texts {
		if s != "" {
			writeLowerASCII(b, s)
			b.WriteByte(' ')
		}
	}
	if entity != nil {
		for _, part := range [8]string{
			entity.Cluster, entity.Namespace, entity.Application,
			entity.Kind, entity.APIVersion, entity.Name, entity.Pod, entity.Container,
		} {
			if part != "" {
				writeLowerASCII(b, part)
				b.WriteByte(' ')
			}
		}
	}
	for k, v := range labels {
		writeLowerASCII(b, k)
		b.WriteByte('=')
		writeLowerASCII(b, v)
		b.WriteByte(' ')
	}
}

func writeLowerASCII(b *strings.Builder, s string) {
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			b.WriteString(strings.ToLower(s[i:]))
			return
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
}

// asciiEqualFoldLower compares s against an already-lowercased target without
// allocating or invoking map hashing (falling back to strings.EqualFold for non-ASCII).
func asciiEqualFoldLower(s, lowerTarget string) bool {
	if len(s) != len(lowerTarget) {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			return strings.EqualFold(s, lowerTarget)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerTarget[i] {
			return false
		}
	}
	return true
}

// inLowerSet reports whether trimmed, lowercased raw is present in set without
// heap allocations for ASCII values up to 64 bytes (relying on the Go
// compiler's stack-allocated m[string(buf[:n])] map-lookup optimization).
func inLowerSet(set map[string]bool, raw string) bool {
	if len(set) == 0 {
		return false
	}
	s := trimSpaceFast(raw)
	if s == "" {
		return set[""]
	}
	if len(s) <= 64 {
		var buf [64]byte
		hasUpper := false
		for i := range len(s) {
			c := s[i]
			if c >= 0x80 {
				return set[strings.ToLower(s)]
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
				hasUpper = true
			}
			buf[i] = c
		}
		if !hasUpper {
			return set[s]
		}
		return set[string(buf[:len(s)])]
	}
	return set[strings.ToLower(s)]
}

func (q *CompiledQuery) parseSearchDSL(input string) {
	for _, raw := range tokenizeQuery(input) {
		q.applyQueryToken(raw)
	}
}

func (q *CompiledQuery) applyQueryToken(raw string) {
	neg := strings.HasPrefix(raw, "-") && len(raw) > 1
	tok := raw
	if neg {
		tok = raw[1:]
	}
	if q.applyComparisonToken(tok) {
		return
	}
	if key, val, ok := strings.Cut(tok, ":"); ok && key != "" && val != "" {
		if q.applyKeyValueToken(strings.ToLower(key), val, neg) {
			return
		}
	}
	low := strings.ToLower(strings.Trim(tok, `"`))
	if low == "" {
		return
	}
	if neg {
		q.ExcludeTerms = append(q.ExcludeTerms, low)
	} else {
		q.Terms = append(q.Terms, low)
	}
}

func (q *CompiledQuery) applyComparisonToken(tok string) bool {
	low := strings.ToLower(tok)
	switch {
	case strings.HasPrefix(low, "severity>="):
		return q.setMinSeverityToken(low[len("severity>="):])
	case strings.HasPrefix(low, "sev>="):
		return q.setMinSeverityToken(low[len("sev>="):])
	case strings.HasPrefix(low, "severity>"):
		if sev, ok := parseSeverityToken(low[len("severity>"):]); ok && sev < SeverityCritical {
			q.MinSeverity = max(q.MinSeverity, sev+1)
			return true
		}
	case strings.HasPrefix(low, "severity<="):
		if sev, ok := parseSeverityToken(low[len("severity<="):]); ok {
			q.MaxSeverity = sev
			return true
		}
	}
	return false
}

func (q *CompiledQuery) setMinSeverityToken(raw string) bool {
	sev, ok := parseSeverityToken(raw)
	if !ok {
		return false
	}
	if sev > q.MinSeverity {
		q.MinSeverity = sev
	}
	return true
}

func (q *CompiledQuery) applyKeyValueToken(key, rawVal string, neg bool) bool {
	vals := splitCSVLower(rawVal)
	if len(vals) == 0 {
		return false
	}
	if q.applyEntityKeyToken(key, vals, neg) {
		return true
	}
	return q.applyMetaKeyToken(key, vals, rawVal, neg)
}

func (q *CompiledQuery) applyEntityKeyToken(key string, vals []string, neg bool) bool {
	if q.applyCRDOrKindKeyToken(key, vals, neg) {
		return true
	}
	switch key {
	case "cluster":
		q.Clusters, q.ExcludeClusters = addPosOrNegSet(q.Clusters, q.ExcludeClusters, vals, neg)
	case "namespace", "ns":
		q.Namespaces, q.ExcludeNamespaces = addPosOrNegSet(q.Namespaces, q.ExcludeNamespaces, vals, neg)
	case "app", "application":
		q.Applications, q.ExcludeApps = addPosOrNegSet(q.Applications, q.ExcludeApps, vals, neg)
	case "reason":
		q.Reasons, q.ExcludeReasons = addPosOrNegSet(q.Reasons, q.ExcludeReasons, vals, neg)
	case "pod":
		if !neg {
			q.Pods = append(q.Pods, vals...)
		}
	default:
		return false
	}
	return true
}

func (q *CompiledQuery) applyCRDOrKindKeyToken(key string, vals []string, neg bool) bool {
	switch key {
	case "kind":
		q.Kinds, q.ExcludeKinds = addPosOrNegSet(q.Kinds, q.ExcludeKinds, vals, neg)
	case "api_version", "apiversion":
		q.APIVersions, q.ExcludeAPIVersions = addPosOrNegSet(q.APIVersions, q.ExcludeAPIVersions, vals, neg)
	case "group", "api_group", "apigroup":
		q.APIGroups, q.ExcludeAPIGroups = addPosOrNegSet(q.APIGroups, q.ExcludeAPIGroups, vals, neg)
	case "crd":
		q.applyCRDValues(vals, neg)
	default:
		return false
	}
	return true
}

func (q *CompiledQuery) applyCRDValues(vals []string, neg bool) {
	for _, v := range vals {
		q.applySingleCRDToken(v, neg)
	}
}

func (q *CompiledQuery) applySingleCRDToken(v string, neg bool) {
	switch {
	case strings.Contains(v, "@"):
		kindPart, apiPart, _ := strings.Cut(v, "@")
		q.Kinds, q.ExcludeKinds = addOptionalPosOrNegSet(q.Kinds, q.ExcludeKinds, kindPart, neg)
		q.applyAPIPartToken(apiPart, neg)
	case strings.Contains(v, "/"):
		q.applySlashedCRDToken(v, neg)
	case strings.Contains(v, "."):
		q.APIGroups, q.ExcludeAPIGroups = addPosOrNegSet(q.APIGroups, q.ExcludeAPIGroups, []string{v}, neg)
	default:
		q.Kinds, q.ExcludeKinds = addPosOrNegSet(q.Kinds, q.ExcludeKinds, []string{v}, neg)
	}
}

func (q *CompiledQuery) applyAPIPartToken(apiPart string, neg bool) {
	if apiPart == "" {
		return
	}
	if strings.Contains(apiPart, "/") {
		q.APIVersions, q.ExcludeAPIVersions = addPosOrNegSet(q.APIVersions, q.ExcludeAPIVersions, []string{apiPart}, neg)
		return
	}
	q.APIGroups, q.ExcludeAPIGroups = addPosOrNegSet(q.APIGroups, q.ExcludeAPIGroups, []string{apiPart}, neg)
}

func (q *CompiledQuery) applySlashedCRDToken(v string, neg bool) {
	if strings.Count(v, "/") >= 2 {
		lastSlash := strings.LastIndexByte(v, '/')
		q.APIVersions, q.ExcludeAPIVersions = addOptionalPosOrNegSet(q.APIVersions, q.ExcludeAPIVersions, v[:lastSlash], neg)
		q.Kinds, q.ExcludeKinds = addOptionalPosOrNegSet(q.Kinds, q.ExcludeKinds, v[lastSlash+1:], neg)
		return
	}
	q.APIVersions, q.ExcludeAPIVersions = addPosOrNegSet(q.APIVersions, q.ExcludeAPIVersions, []string{v}, neg)
}

func addOptionalPosOrNegSet(pos, excl map[string]bool, val string, neg bool) (nextPos, nextExcl map[string]bool) {
	if val == "" {
		return pos, excl
	}
	return addPosOrNegSet(pos, excl, []string{val}, neg)
}

func (q *CompiledQuery) applyMetaKeyToken(key string, vals []string, rawVal string, neg bool) bool {
	switch key {
	case "signal", "type":
		q.applySignalValues(vals, neg)
	case "wire":
		q.applyWireValues(vals, neg)
	case "severity", "sev":
		return q.applySeverityValues(vals, neg)
	case "source":
		if !neg {
			q.Sources = append(q.Sources, vals...)
		}
	case "trace", "trace_id":
		if !neg {
			q.TraceIDs = append(q.TraceIDs, vals...)
		}
	case "label", "labels":
		return q.applyLabelToken(rawVal, neg)
	default:
		return false
	}
	return true
}

func (q *CompiledQuery) applySignalValues(vals []string, neg bool) {
	expanded := make([]string, 0, len(vals))
	for _, v := range vals {
		expanded = append(expanded, expandSignalAlias(v)...)
	}
	q.Signals, q.ExcludeSignals = addPosOrNegSet(q.Signals, q.ExcludeSignals, expanded, neg)
}

func (q *CompiledQuery) applyWireValues(vals []string, neg bool) {
	normalized := make([]string, 0, len(vals))
	for _, v := range vals {
		normalized = append(normalized, normalizeWireToken(v))
	}
	q.WireEncodings, q.ExcludeWires = addPosOrNegSet(q.WireEncodings, q.ExcludeWires, normalized, neg)
}

func (q *CompiledQuery) applySeverityValues(vals []string, neg bool) bool {
	matched := false
	for _, v := range vals {
		sev, ok := parseSeverityToken(v)
		if !ok {
			continue
		}
		matched = true
		if neg {
			if q.ExcludeSeverities == nil {
				q.ExcludeSeverities = make(map[Severity]bool)
			}
			q.ExcludeSeverities[sev] = true
		} else if sev > q.MinSeverity {
			q.MinSeverity = sev
		}
	}
	return matched
}

func (q *CompiledQuery) applyLabelToken(rawVal string, neg bool) bool {
	if neg {
		return false
	}
	k, v, ok := strings.Cut(rawVal, "=")
	k = strings.ToLower(strings.TrimSpace(k))
	if !ok || k == "" {
		return false
	}
	if q.LabelSelector == nil {
		q.LabelSelector = make(map[string]string)
	}
	q.LabelSelector[k] = strings.ToLower(strings.TrimSpace(strings.Trim(v, `"`)))
	return true
}

func tokenizeQuery(input string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := range len(input) {
		ch := input[i]
		switch {
		case ch == '"':
			inQuote = !inQuote
		case (ch == ' ' || ch == '\t' || ch == '\n') && !inQuote:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func addPosOrNegSet(pos, neg map[string]bool, vals []string, isNeg bool) (outPos, outNeg map[string]bool) {
	if isNeg {
		if neg == nil {
			neg = make(map[string]bool, len(vals))
		}
		for _, v := range vals {
			neg[v] = true
		}
		return pos, neg
	}
	if pos == nil {
		pos = make(map[string]bool, len(vals))
	}
	for _, v := range vals {
		pos[v] = true
	}
	return pos, neg
}

func splitCSVLower(raw string) []string {
	parts := strings.Split(strings.Trim(raw, `"`), ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if clean := strings.ToLower(strings.TrimSpace(p)); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func copyLowerSet(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]bool, len(src))
	for k, ok := range src {
		if !ok {
			continue
		}
		if clean := strings.ToLower(strings.TrimSpace(k)); clean != "" {
			out[clean] = true
		}
	}
	return out
}

func copySignalSet(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]bool, len(src))
	for k, ok := range src {
		if !ok {
			continue
		}
		for _, expanded := range expandSignalAlias(strings.ToLower(strings.TrimSpace(k))) {
			out[expanded] = true
		}
	}
	return out
}

func copyWireSet(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]bool, len(src))
	for k, ok := range src {
		if !ok {
			continue
		}
		if norm := normalizeWireToken(k); norm != "" {
			out[norm] = true
		}
	}
	return out
}

var signalAliasMap = map[string][]string{
	"k8s":          {string(SignalK8sEvent), string(SignalK8sResource)},
	"k8s_event":    {string(SignalK8sEvent)},
	"event":        {string(SignalK8sEvent)},
	"events":       {string(SignalK8sEvent)},
	"k8s_resource": {string(SignalK8sResource)},
	"resource":     {string(SignalK8sResource)},
	"resources":    {string(SignalK8sResource)},
	"log":          {string(SignalLog)},
	"logs":         {string(SignalLog)},
	"metric":       {string(SignalMetric)},
	"metrics":      {string(SignalMetric)},
	"trace":        {string(SignalTrace)},
	"traces":       {string(SignalTrace)},
	"alert":        {string(SignalAlert)},
	"alerts":       {string(SignalAlert)},
	"rollout":      {string(SignalRollout)},
	"rollouts":     {string(SignalRollout)},
	"anomaly":      {string(SignalAnomaly)},
	"anomalies":    {string(SignalAnomaly)},
}

func expandSignalAlias(raw string) []string {
	if mapped, ok := signalAliasMap[raw]; ok {
		return mapped
	}
	if raw == "" {
		return nil
	}
	return []string{raw}
}

func normalizeWireToken(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "proto", "protobuf", "k8s_protobuf":
		return string(WireK8sProtobuf)
	case "crd-meta", "crd_meta", "crd_metadata_protobuf":
		return string(WireCRDMetadataProto)
	case "crd-full", "crd_full", "crd_full_json":
		return string(WireCRDFullJSON)
	case "tel", "telemetry":
		return string(WireTelemetry)
	case "derived":
		return string(WireDerived)
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func parseSeverityToken(raw string) (Severity, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "info":
		return SeverityInfo, true
	case "warn", "warning":
		return SeverityWarning, true
	case "err", "error":
		return SeverityError, true
	case "crit", "critical":
		return SeverityCritical, true
	default:
		return 0, false
	}
}

func matchesLabels(selector, actual map[string]string) bool {
	if len(selector) == 0 {
		return true
	}
	if len(actual) == 0 {
		return false
	}
	for wantK, wantV := range selector {
		got, found := lookupLabelFold(actual, wantK)
		if !found {
			return false
		}
		if wantV != "" && wantV != "*" && !strings.EqualFold(got, wantV) {
			return false
		}
	}
	return true
}

func lookupLabelFold(actual map[string]string, lowerKey string) (string, bool) {
	if v, ok := actual[lowerKey]; ok {
		return v, true
	}
	for k, v := range actual {
		if strings.EqualFold(k, lowerKey) {
			return v, true
		}
	}
	return "", false
}

func matchesAnyPrefixOrSubstr(needles []string, candidates ...string) bool {
	if len(needles) == 0 {
		return true
	}
	for _, needle := range needles {
		for _, cand := range candidates {
			if cand != "" && containsFoldASCII(cand, needle) {
				return true
			}
		}
	}
	return false
}

// containsFoldASCII reports whether haystack contains lowerNeedle (already
// lowercased) case-insensitively without allocating a lowercased copy for ASCII.
func containsFoldASCII(haystack, lowerNeedle string) bool {
	nl := len(lowerNeedle)
	if nl == 0 {
		return true
	}
	if len(haystack) < nl {
		return false
	}
	first := lowerNeedle[0]
	maxStart := len(haystack) - nl
	for i := 0; i <= maxStart; i++ {
		c := haystack[i]
		if c >= 0x80 {
			return strings.Contains(strings.ToLower(haystack), lowerNeedle)
		}
		if asciiLowerByte(c) != first {
			continue
		}
		matched, asciiOnly := matchFoldSuffixASCII(haystack[i:], lowerNeedle)
		if !asciiOnly {
			return strings.Contains(strings.ToLower(haystack), lowerNeedle)
		}
		if matched {
			return true
		}
	}
	return false
}

func asciiLowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func matchFoldSuffixASCII(s, lowerNeedle string) (matched, asciiOnly bool) {
	for j := 1; j < len(lowerNeedle); j++ {
		hc := s[j]
		if hc >= 0x80 {
			return false, false
		}
		if asciiLowerByte(hc) != lowerNeedle[j] {
			return false, true
		}
	}
	return true, true
}

// cloneFilterMap returns a shallow copy of a bool set.
func cloneFilterMap(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	return maps.Clone(in)
}
