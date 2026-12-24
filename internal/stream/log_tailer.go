package stream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	corev1listers "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
)

const (
	defaultTailLines       int64 = 25
	maxLogLineBytes              = 64 << 10
	logTailReconcilePeriod       = 10 * time.Second
	logTailMissBackoff           = 15 * time.Second
)

type clusterLogSource struct {
	client    kubernetes.Interface
	podLister corev1listers.PodLister
	podSynced cache.InformerSynced
}

var (
	reTraceID         = regexp.MustCompile(`(?i)(?:trace[_-]?id|traceID)["=:\s]+([0-9a-f]{16,32})`)
	criticalLogTokens = []string{"fatal", "panic:", "oom", "critical"}
	errorLogTokens    = []string{"level=error", `"error"`, " err=", "error:", " 500 ", " 503 ", "exception", "timeout", "connection refused"}
	warnLogTokens     = []string{"level=warn", `"warn"`, "warn:", "warning", "retry"}
)

type activePodTail struct {
	focusKey  string
	cluster   string
	namespace string
	pod       string
	container string
	cancel    context.CancelFunc
}

var logScannerBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 4096)
		return &buf
	},
}

// PodLogTailer dynamically attaches and detaches Kubernetes Pod log streams
// strictly following the AttentionController's Hot and Pinned focus targets,
// bounded by Config.MaxLogTails so cluster API QPS and memory stay predictable.
// Clients and active tails are stored in `sync.Map` for low-contention lookups.
type PodLogTailer struct {
	engine *Engine

	clients  sync.Map // cluster -> clusterLogSource
	tails    sync.Map // tailKey -> *activePodTail
	misses   sync.Map // focusKey -> time.Time (backoff until)
	reconcMu sync.Mutex
	wg       sync.WaitGroup
}

// NewPodLogTailer creates an activity-driven Pod log tailer bound to engine.
func NewPodLogTailer(engine *Engine) *PodLogTailer {
	return &PodLogTailer{engine: engine}
}

// RegisterCluster registers a Kubernetes clientset for dynamic pod log tailing.
func (t *PodLogTailer) RegisterCluster(cluster string, client kubernetes.Interface) {
	t.RegisterClusterWithLister(cluster, client, nil, nil)
}

// RegisterClusterWithLister registers a Kubernetes clientset alongside an
// informer-backed PodLister so target pod selection reads straight from the
// in-memory informer cache instead of issuing repeated network Pod LIST calls.
func (t *PodLogTailer) RegisterClusterWithLister(cluster string, client kubernetes.Interface, podLister corev1listers.PodLister, podSynced cache.InformerSynced) {
	if client == nil {
		return
	}
	if strings.TrimSpace(cluster) == "" {
		cluster = "in-cluster"
	}
	t.clients.Store(cluster, clusterLogSource{
		client:    client,
		podLister: podLister,
		podSynced: podSynced,
	})
}

// UnregisterCluster detaches all active pod log tails for cluster.
func (t *PodLogTailer) UnregisterCluster(cluster string) {
	t.clients.Delete(cluster)
	t.misses.Clear()
	t.tails.Range(func(k, v any) bool {
		if tail, ok := v.(*activePodTail); ok && tail.cluster == cluster {
			if _, loaded := t.tails.LoadAndDelete(k); loaded {
				tail.cancel()
			}
		}
		return true
	})
}

// ActiveCounts returns active tail counts per focus key and total active tails.
func (t *PodLogTailer) ActiveCounts() (perFocus map[string]int, total int) {
	perFocus = make(map[string]int)
	t.tails.Range(func(_, v any) bool {
		if tail, ok := v.(*activePodTail); ok {
			perFocus[tail.focusKey]++
			total++
		}
		return true
	})
	return perFocus, total
}

// Run reconciles active pod log streams whenever AttentionController tiers
// change or on a periodic sweep until ctx is cancelled.
func (t *PodLogTailer) Run(ctx context.Context) {
	updates, unsub := t.engine.Attention().SubscribeUpdates()
	defer unsub()

	ticker := time.NewTicker(logTailReconcilePeriod)
	defer ticker.Stop()
	defer t.stopAll()

	t.Reconcile(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-updates:
			t.Reconcile(ctx)
		case <-ticker.C:
			t.Reconcile(ctx)
		}
	}
}

// Reconcile aligns currently open pod log tails with the AttentionController's
// bounded LogTailTargets plan.
func (t *PodLogTailer) Reconcile(ctx context.Context) {
	t.reconcMu.Lock()
	defer t.reconcMu.Unlock()

	plan := t.engine.Attention().Plan(t.engine.cfg.Now())
	desiredFocus := make(map[string]FocusTarget, len(plan.LogTailTargets))
	for i := range plan.LogTailTargets {
		desiredFocus[plan.LogTailTargets[i].Key] = plan.LogTailTargets[i]
	}

	currentCount := 0
	t.tails.Range(func(k, v any) bool {
		tail, ok := v.(*activePodTail)
		if !ok {
			return true
		}
		if _, keep := desiredFocus[tail.focusKey]; !keep {
			if _, loaded := t.tails.LoadAndDelete(k); loaded {
				tail.cancel()
			}
			return true
		}
		currentCount++
		return true
	})

	maxTails := t.engine.cfg.MaxLogTails
	for i := range plan.LogTailTargets {
		if currentCount >= maxTails {
			break
		}
		target := &plan.LogTailTargets[i]
		if t.hasTailForFocus(target.Key) {
			continue
		}
		if t.attachBestPodForTarget(ctx, target) {
			currentCount++
		}
	}

	perFocus, total := t.ActiveCounts()
	t.engine.UpdateWatcherStats(func(ws *WatcherStats) {
		ws.ActiveLogTails = total
	})
	t.engine.Attention().SetRuntimeAllocations(perFocus, nil)
}

func (t *PodLogTailer) hasTailForFocus(focusKey string) bool {
	found := false
	t.tails.Range(func(_, v any) bool {
		if tail, ok := v.(*activePodTail); ok && tail.focusKey == focusKey {
			found = true
			return false
		}
		return true
	})
	return found
}

func (t *PodLogTailer) isMissBackedOff(focusKey string, now time.Time) bool {
	untilRaw, backedOff := t.misses.Load(focusKey)
	if !backedOff {
		return false
	}
	if until, okTime := untilRaw.(time.Time); okTime && now.Before(until) {
		return true
	}
	t.misses.Delete(focusKey)
	return false
}

func (t *PodLogTailer) selectTargetPod(ctx context.Context, src *clusterLogSource, target *FocusTarget) *corev1.Pod {
	if src.podLister != nil && (src.podSynced == nil || src.podSynced()) {
		cachedPods, err := src.podLister.Pods(target.Namespace).List(labels.Everything())
		if err != nil {
			return nil
		}
		return selectHottestPodPtrs(cachedPods, target.Application)
	}
	listCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	pods, err := src.client.CoreV1().Pods(target.Namespace).List(listCtx, metav1.ListOptions{Limit: 100})
	if err != nil || len(pods.Items) == 0 {
		return nil
	}
	return selectHottestPod(pods.Items, target.Application)
}

func (t *PodLogTailer) attachBestPodForTarget(ctx context.Context, target *FocusTarget) bool {
	cluster := firstNonEmpty(target.Cluster, "in-cluster")
	rawSrc, ok := t.clients.Load(cluster)
	if !ok || target.Namespace == "" {
		return false
	}
	src, ok := rawSrc.(clusterLogSource)
	if !ok || src.client == nil {
		return false
	}
	now := t.engine.cfg.Now()
	if t.isMissBackedOff(target.Key, now) {
		return false
	}
	pod := t.selectTargetPod(ctx, &src, target)
	if pod == nil {
		t.misses.Store(target.Key, now.Add(logTailMissBackoff))
		return false
	}
	t.misses.Delete(target.Key)
	container := firstContainerName(pod)
	tailKey := fmt.Sprintf("%s/%s/%s", cluster, pod.Namespace, pod.Name)

	tailCtx, tailCancel := context.WithCancel(ctx)
	tail := &activePodTail{
		focusKey:  target.Key,
		cluster:   cluster,
		namespace: pod.Namespace,
		pod:       pod.Name,
		container: container,
		cancel:    tailCancel,
	}
	if _, loaded := t.tails.LoadOrStore(tailKey, tail); loaded {
		tailCancel()
		return false
	}

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.streamPodLogs(tailCtx, src.client, tail, tailKey, target.Application)
	}()
	return true
}

func (t *PodLogTailer) streamPodLogs(ctx context.Context, client kubernetes.Interface, tail *activePodTail, tailKey, app string) {
	defer func() {
		t.tails.CompareAndDelete(tailKey, tail)
		_, total := t.ActiveCounts()
		t.engine.UpdateWatcherStats(func(ws *WatcherStats) {
			ws.ActiveLogTails = total
		})
	}()

	tailLines := defaultTailLines
	opts := &corev1.PodLogOptions{
		Container:  tail.container,
		Follow:     true,
		TailLines:  &tailLines,
		Timestamps: true,
	}
	rc, err := client.CoreV1().Pods(tail.namespace).GetLogs(tail.pod, opts).Stream(ctx)
	if err != nil {
		return
	}
	defer func() {
		if closeErr := rc.Close(); closeErr != nil {
			_ = closeErr
		}
	}()

	bufPtr, ok := logScannerBufPool.Get().(*[]byte)
	if !ok || bufPtr == nil {
		b := make([]byte, 4096)
		bufPtr = &b
	}
	defer logScannerBufPool.Put(bufPtr)

	scanner := bufio.NewScanner(rc)
	scanner.Buffer(*bufPtr, maxLogLineBytes)
	entity := EntityKey{
		Cluster:     tail.cluster,
		Namespace:   tail.namespace,
		Application: firstNonEmpty(app, inferAppFromName("Pod", tail.pod)),
		Kind:        "Pod",
		Name:        tail.pod,
		Pod:         tail.pod,
		Container:   tail.container,
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		rawBytes := bytes.TrimSpace(scanner.Bytes())
		if len(rawBytes) == 0 {
			continue
		}
		rec := parseLogLine(string(rawBytes), &entity, t.engine.cfg.Now())
		t.engine.ingestOwned(&rec)
	}
}

func (t *PodLogTailer) stopAll() {
	t.tails.Range(func(k, v any) bool {
		if tail, ok := v.(*activePodTail); ok {
			if _, loaded := t.tails.LoadAndDelete(k); loaded {
				tail.cancel()
			}
		}
		return true
	})
	t.wg.Wait()
}

func selectHottestPod(pods []corev1.Pod, app string) *corev1.Pod {
	var best *corev1.Pod
	bestScore := -1
	for i := range pods {
		p := &pods[i]
		if !podMatchesApp(p, app) {
			continue
		}
		score := podUrgencyScore(p)
		if best == nil || score > bestScore {
			best = p
			bestScore = score
		}
	}
	return best
}

func selectHottestPodPtrs(pods []*corev1.Pod, app string) *corev1.Pod {
	var best *corev1.Pod
	bestScore := -1
	for _, p := range pods {
		if p == nil || !podMatchesApp(p, app) {
			continue
		}
		score := podUrgencyScore(p)
		if best == nil || score > bestScore {
			best = p
			bestScore = score
		}
	}
	return best
}

func podMatchesApp(p *corev1.Pod, app string) bool {
	if app == "" {
		return true
	}
	inferred := extractAppLabel(p.Labels, "Pod", p.Name)
	return strings.EqualFold(inferred, app) || strings.HasPrefix(p.Name, app)
}

func podUrgencyScore(p *corev1.Pod) int {
	snap := summarizePod(p)
	score := int(snap.restarts) * 10
	if snap.termReason == "OOMKilled" || snap.waitingReason == "CrashLoopBackOff" {
		score += 100
	}
	if !snap.ready {
		score += 40
	}
	if strings.Contains(p.Name, "canary") {
		score += 15
	}
	return score
}

func firstContainerName(p *corev1.Pod) string {
	for i := range p.Status.ContainerStatuses {
		cs := &p.Status.ContainerStatuses[i]
		if !cs.Ready || cs.RestartCount > 0 {
			return cs.Name
		}
	}
	if len(p.Spec.Containers) > 0 {
		return p.Spec.Containers[0].Name
	}
	return ""
}

// parseLogLine parses Kubernetes timestamped plain, logfmt, or JSON log lines
// into a structured Stream Record with detected severity, extracted operational
// metadata, latency, and optional trace ID.
func parseLogLine(raw string, entity *EntityKey, fallbackTime time.Time) Record {
	ts, body := splitLeadingTimestamp(sanitizeUTF8(raw), fallbackTime)
	sev := classifyLogSeverity(body)
	summary := truncateText(body, 180)
	traceID := extractTraceID(body)

	labels := map[string]string{"pod": entity.Pod}
	if entity.Container != "" {
		labels["container"] = entity.Container
	}
	rec := Record{
		Timestamp:    ts,
		Signal:       SignalLog,
		Severity:     sev,
		Entity:       *entity,
		Source:       "k8s/pod-logs",
		WireEncoding: WireTelemetry,
		Summary:      summary,
		Body:         body,
		Labels:       labels,
		TraceID:      traceID,
	}

	if fields, ok := unmarshalJSONLogBody(body); ok {
		applyParsedJSONLog(&rec, fields, body)
	} else {
		enrichRecordMetadata(&rec)
	}
	rec.Fingerprint = "log:" + shortHash(normalizeLogSignature(rec.Summary))
	return rec
}

func unmarshalJSONLogBody(body string) (map[string]any, bool) {
	if !strings.HasPrefix(body, "{") || !strings.HasSuffix(body, "}") {
		return nil, false
	}
	var fields map[string]any
	if json.Unmarshal([]byte(body), &fields) != nil || len(fields) == 0 {
		return nil, false
	}
	return fields, true
}

func applyParsedJSONLog(rec *Record, fields map[string]any, body string) {
	if lvl := firstNonEmpty(stringField(fields, "level"), stringField(fields, "lvl"), stringField(fields, "severity")); lvl != "" {
		rec.Severity = max(rec.Severity, classifyLogSeverity(lvl))
	}
	if jMsg := firstNonEmpty(stringField(fields, "msg"), stringField(fields, "message")); jMsg != "" {
		rec.Summary = truncateText(jMsg, 180)
	}
	if tid := firstNonEmpty(stringField(fields, "trace_id"), stringField(fields, "traceId"), nestedStringField(fields, "otel", "trace_id")); tid != "" && rec.TraceID == "" {
		rec.TraceID = tid
	}
	applyJSONFieldMap(rec, fields, "")
	normalizeSummaryFromJSON(rec, fields)
	extractTextSignalsIntoRecord(rec, strings.TrimSpace(rec.Summary), strings.TrimSpace(body))
	extractImageTagFromLabels(rec)
	rec.metadataEnriched = true
}

func splitLeadingTimestamp(raw string, fallback time.Time) (ts time.Time, body string) {
	if space := strings.IndexByte(raw, ' '); space > 10 && space < 40 {
		if parsed, err := time.Parse(time.RFC3339Nano, raw[:space]); err == nil {
			return parsed.UTC(), strings.TrimSpace(raw[space+1:])
		}
	}
	return fallback, raw
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return v
}

func classifyLogSeverity(text string) Severity {
	trimmed := strings.TrimSpace(text)
	switch {
	case containsAnyFoldASCII(trimmed, criticalLogTokens):
		return SeverityCritical
	case strings.EqualFold(trimmed, "error") || containsAnyFoldASCII(trimmed, errorLogTokens):
		return SeverityError
	case strings.EqualFold(trimmed, "warn") || containsAnyFoldASCII(trimmed, warnLogTokens):
		return SeverityWarning
	default:
		return SeverityInfo
	}
}

func containsAnyFoldASCII(s string, needles []string) bool {
	for _, needle := range needles {
		if containsFoldASCII(s, needle) {
			return true
		}
	}
	return false
}

func extractTraceID(text string) string {
	if !containsFoldASCII(text, "trace") {
		return ""
	}
	if m := reTraceID.FindStringSubmatch(text); len(m) == 2 {
		return m[1]
	}
	return ""
}
