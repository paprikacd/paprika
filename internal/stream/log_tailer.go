package stream

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	defaultTailLines       int64 = 25
	maxLogLineBytes              = 64 << 10
	logTailReconcilePeriod       = 10 * time.Second
)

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

	clients  sync.Map // cluster -> kubernetes.Interface
	tails    sync.Map // tailKey -> *activePodTail
	reconcMu sync.Mutex
	wg       sync.WaitGroup
}

// NewPodLogTailer creates an activity-driven Pod log tailer bound to engine.
func NewPodLogTailer(engine *Engine) *PodLogTailer {
	return &PodLogTailer{engine: engine}
}

// RegisterCluster registers a Kubernetes clientset for dynamic pod log tailing.
func (t *PodLogTailer) RegisterCluster(cluster string, client kubernetes.Interface) {
	if client == nil {
		return
	}
	if strings.TrimSpace(cluster) == "" {
		cluster = "in-cluster"
	}
	t.clients.Store(cluster, client)
}

// UnregisterCluster detaches all active pod log tails for cluster.
func (t *PodLogTailer) UnregisterCluster(cluster string) {
	t.clients.Delete(cluster)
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

func (t *PodLogTailer) attachBestPodForTarget(ctx context.Context, target *FocusTarget) bool {
	cluster := firstNonEmpty(target.Cluster, "in-cluster")
	rawClient, ok := t.clients.Load(cluster)
	if !ok || target.Namespace == "" {
		return false
	}
	client, ok := rawClient.(kubernetes.Interface)
	if !ok || client == nil {
		return false
	}

	listCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	pods, err := client.CoreV1().Pods(target.Namespace).List(listCtx, metav1.ListOptions{Limit: 100})
	if err != nil || len(pods.Items) == 0 {
		return false
	}

	pod := selectHottestPod(pods.Items, target.Application)
	if pod == nil {
		return false
	}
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
		t.streamPodLogs(tailCtx, client, tail, tailKey, target.Application)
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
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		rec := parseLogLine(line, &entity, t.engine.cfg.Now())
		t.engine.Ingest(&rec)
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
	candidates := make([]*corev1.Pod, 0, len(pods))
	for i := range pods {
		p := &pods[i]
		if app != "" {
			inferred := extractAppLabel(p.Labels, "Pod", p.Name)
			if !strings.EqualFold(inferred, app) && !strings.HasPrefix(p.Name, app) {
				continue
			}
		}
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		return podUrgencyScore(candidates[i]) > podUrgencyScore(candidates[j])
	})
	return candidates[0]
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
	if jSev, jMsg, jTrace, ok := parseJSONLogFields(body); ok {
		sev = max(sev, jSev)
		if jMsg != "" {
			summary = truncateText(jMsg, 180)
		}
		if jTrace != "" {
			traceID = jTrace
		}
	}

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
	enrichRecordMetadata(&rec)
	rec.Fingerprint = "log:" + shortHash(normalizeLogSignature(rec.Summary))
	return rec
}

func splitLeadingTimestamp(raw string, fallback time.Time) (ts time.Time, body string) {
	if space := strings.IndexByte(raw, ' '); space > 10 && space < 40 {
		if parsed, err := time.Parse(time.RFC3339Nano, raw[:space]); err == nil {
			return parsed.UTC(), strings.TrimSpace(raw[space+1:])
		}
	}
	return fallback, raw
}

func parseJSONLogFields(body string) (sev Severity, msg, traceID string, ok bool) {
	if !strings.HasPrefix(body, "{") {
		return 0, "", "", false
	}
	var fields map[string]any
	if json.Unmarshal([]byte(body), &fields) != nil {
		return 0, "", "", false
	}
	if lvl, okLvl := fields["level"].(string); okLvl {
		sev = classifyLogSeverity(lvl)
	}
	msg = firstNonEmpty(stringField(fields, "msg"), stringField(fields, "message"))
	traceID = firstNonEmpty(stringField(fields, "trace_id"), stringField(fields, "traceId"))
	return sev, msg, traceID, true
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return v
}

func classifyLogSeverity(text string) Severity {
	lower := strings.ToLower(strings.TrimSpace(text))
	switch {
	case containsAny(lower, criticalLogTokens):
		return SeverityCritical
	case lower == "error" || containsAny(lower, errorLogTokens):
		return SeverityError
	case lower == "warn" || containsAny(lower, warnLogTokens):
		return SeverityWarning
	default:
		return SeverityInfo
	}
}

func extractTraceID(text string) string {
	if m := reTraceID.FindStringSubmatch(text); len(m) == 2 {
		return m[1]
	}
	return ""
}
