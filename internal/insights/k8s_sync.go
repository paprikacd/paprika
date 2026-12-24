package insights

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"
)

const (
	kubeManagedByLabel = "app.kubernetes.io/managed-by"
	kubeManagedByValue = "paprika-insights"
	kubeStoreLabel     = "paprika.io/insights-store"
	kubeKindLabel      = "paprika.io/insights-kind"
	kubeIDAnnotation   = "paprika.io/insights-id"

	kubeKindDashboard         = "dashboard"
	kubeKindDashboardRevision = "dashboard-revisions"
	kubeKindSavedQueries      = "saved-queries"
	kubeKindOwnership         = "ownership"
	kubeKindProviders         = "providers"
	kubeKindAlertRules        = "alert-rules"

	kubeDashboardKey  = "dashboard.json"
	kubeRevisionsKey  = "revisions.tar.gz"
	kubeAlertRulesKey = "rules.json"

	kubeSavedQueryShards         = 16
	kubeMaxPrefixLen             = 32
	kubeMaxObjectNameLen         = 63
	kubeHashSuffixLen            = 8
	kubeMaxRevisionsArchiveBytes = 768 << 10
	kubeMaxRevisionExtractBytes  = 8 << 20
	kubeOpTimeout                = 10 * time.Second
)

// ObjectMirror mirrors Insights state to durable external objects (such as
// Kubernetes ConfigMaps) and hydrates a local data directory on startup.
type ObjectMirror interface {
	Bootstrap(ctx context.Context, dataDir string) error
	PutDashboard(id string, doc Dashboard) error
	DeleteDashboard(id string) error
	PutRevisions(id, revDir string) error
	DeleteRevisions(id string) error
	PutSavedQuery(id string, doc []byte) error
	DeleteSavedQuery(id string) error
	PutOwnership(kind, id string, doc []byte) error
	DeleteOwnership(kind, id string) error
	PutProvider(id string, doc []byte) error
	DeleteProvider(id string) error
	PutAlertRules(doc []byte) error
}

// KubeMirror persists Insights dashboards, revisions, saved queries, ownership
// records, managed providers, and alert rules as Kubernetes ConfigMaps in a
// single namespace.
type KubeMirror struct {
	client    kubernetes.Interface
	namespace string
	prefix    string
	opContext func() (context.Context, context.CancelFunc)
}

// NewKubeClient builds a Kubernetes clientset from an explicit kubeconfig path
// or, when empty, from in-cluster service-account credentials.
func NewKubeClient(kubeconfig string) (kubernetes.Interface, error) {
	var (
		cfg *rest.Config
		err error
	)
	if kubeconfig != "" {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
	} else {
		cfg, err = rest.InClusterConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("load kubernetes config: %w", err)
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create kubernetes client: %w", err)
	}
	return client, nil
}

// NewKubeMirror creates a Kubernetes ConfigMap-backed ObjectMirror.
func NewKubeMirror(client kubernetes.Interface, namespace, prefix string) (*KubeMirror, error) {
	if client == nil {
		return nil, errors.New("kubernetes client is required")
	}
	if strings.TrimSpace(namespace) == "" {
		return nil, errors.New("kubernetes store namespace is required")
	}
	slug := sanitizeDNSSlug(prefix, kubeMaxPrefixLen)
	if slug == "" {
		slug = "paprika-insights"
	}
	return &KubeMirror{
		client:    client,
		namespace: strings.TrimSpace(namespace),
		prefix:    slug,
		opContext: func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), kubeOpTimeout)
		},
	}, nil
}

type bootstrapState struct {
	dashboards   map[string]bool
	revisions    map[string]bool
	savedQueries map[string]bool
	ownership    map[string]bool
	providers    map[string]bool
	alertRules   bool
}

func newBootstrapState() *bootstrapState {
	return &bootstrapState{
		dashboards:   make(map[string]bool),
		revisions:    make(map[string]bool),
		savedQueries: make(map[string]bool),
		ownership:    make(map[string]bool),
		providers:    make(map[string]bool),
	}
}

// Bootstrap hydrates dataDir from Kubernetes ConfigMaps and seeds any local
// files that do not yet exist in Kubernetes (for seamless PVC-to-ConfigMap migration).
func (m *KubeMirror) Bootstrap(ctx context.Context, dataDir string) error {
	if err := ensureMirrorDirs(dataDir); err != nil {
		return err
	}
	state := newBootstrapState()
	if err := m.hydrateAll(ctx, dataDir, state); err != nil {
		return err
	}
	seeded, err := m.seedMissingLocal(ctx, dataDir, state)
	if err != nil {
		return err
	}
	slog.Info("Paprika Insights Kubernetes ConfigMap store synced",
		"namespace", m.namespace,
		"store", m.prefix,
		"hydratedDashboards", len(state.dashboards),
		"hydratedSavedQueries", len(state.savedQueries),
		"hydratedRevisions", len(state.revisions),
		"hydratedAlertRules", state.alertRules,
		"seededObjects", seeded)
	return nil
}

func ensureMirrorDirs(dataDir string) error {
	dirs := []string{
		dataDir,
		filepath.Join(dataDir, "saved-queries"),
		filepath.Join(dataDir, revisionsDirName),
		filepath.Join(dataDir, "providers"),
		filepath.Join(dataDir, "ownership", ownershipDashboards),
		filepath.Join(dataDir, "ownership", ownershipSavedQueries),
		filepath.Join(dataDir, "alert-rules"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create insights directory: %w", err)
		}
	}
	return nil
}

func (m *KubeMirror) hydrateAll(ctx context.Context, dataDir string, state *bootstrapState) error {
	selector := fmt.Sprintf("%s=%s", kubeStoreLabel, m.prefix)
	continueToken := ""
	for {
		list, err := m.client.CoreV1().ConfigMaps(m.namespace).List(ctx, metav1.ListOptions{
			LabelSelector: selector,
			Continue:      continueToken,
		})
		if err != nil {
			return fmt.Errorf("list insights ConfigMaps: %w", err)
		}
		for i := range list.Items {
			if err := m.hydrateConfigMap(dataDir, &list.Items[i], state); err != nil {
				return err
			}
		}
		if list.Continue == "" {
			return nil
		}
		continueToken = list.Continue
	}
}

func (m *KubeMirror) hydrateConfigMap(dataDir string, cm *corev1.ConfigMap, state *bootstrapState) error {
	switch cm.Labels[kubeKindLabel] {
	case kubeKindDashboard:
		return hydrateDashboardCM(dataDir, cm, state)
	case kubeKindDashboardRevision:
		return hydrateRevisionsCM(dataDir, cm, state)
	case kubeKindSavedQueries:
		return hydrateFlatJSONMap(filepath.Join(dataDir, "saved-queries"), cm.Data, state.savedQueries)
	case kubeKindOwnership:
		return hydrateOwnershipCM(dataDir, cm, state)
	case kubeKindProviders:
		return hydrateFlatJSONMap(filepath.Join(dataDir, "providers"), cm.Data, state.providers)
	case kubeKindAlertRules:
		return hydrateAlertRulesCM(dataDir, cm, state)
	default:
		return nil
	}
}

func hydrateAlertRulesCM(dataDir string, cm *corev1.ConfigMap, state *bootstrapState) error {
	raw, ok := cm.Data[kubeAlertRulesKey]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	var list []AlertRule
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		slog.Warn("skipping corrupt alert rules ConfigMap", "configmap", cm.Name, "error", err)
		return nil
	}
	dir := filepath.Join(dataDir, "alert-rules")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create alert rules directory: %w", err)
	}
	if err := writeAtomicFile(dir, filepath.Join(dir, kubeAlertRulesKey), ".alert-rules-*.tmp", 0o600, []byte(raw), false); err != nil {
		return fmt.Errorf("hydrate alert rules: %w", err)
	}
	state.alertRules = true
	return nil
}

func hydrateDashboardCM(dataDir string, cm *corev1.ConfigMap, state *bootstrapState) error {
	id := cm.Annotations[kubeIDAnnotation]
	if !validID.MatchString(id) {
		slog.Warn("skipping dashboard ConfigMap with invalid id annotation", "configmap", cm.Name)
		return nil
	}
	raw, ok := cm.Data[kubeDashboardKey]
	if !ok {
		return nil
	}
	if err := persistFile(dataDir, id, []byte(raw)); err != nil {
		return fmt.Errorf("hydrate dashboard %s: %w", id, err)
	}
	state.dashboards[id] = true
	return nil
}

func hydrateRevisionsCM(dataDir string, cm *corev1.ConfigMap, state *bootstrapState) error {
	id := cm.Annotations[kubeIDAnnotation]
	if !validID.MatchString(id) {
		return nil
	}
	archive, ok := cm.BinaryData[kubeRevisionsKey]
	if !ok || len(archive) == 0 {
		return nil
	}
	revDir := filepath.Join(dataDir, revisionsDirName, id)
	if err := extractRevisionArchive(revDir, archive); err != nil {
		slog.Warn("skipping corrupt revision archive ConfigMap", "configmap", cm.Name, "dashboard", id, "error", err)
		return nil
	}
	state.revisions[id] = true
	return nil
}

func hydrateFlatJSONMap(targetDir string, entries map[string]string, seen map[string]bool) error {
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		if !strings.HasSuffix(key, ".json") {
			continue
		}
		id := strings.TrimSuffix(key, ".json")
		if !validID.MatchString(id) {
			continue
		}
		if err := persistFile(targetDir, id, []byte(entries[key])); err != nil {
			return fmt.Errorf("hydrate %s: %w", key, err)
		}
		seen[id] = true
	}
	return nil
}

func hydrateOwnershipCM(dataDir string, cm *corev1.ConfigMap, state *bootstrapState) error {
	for _, key := range slices.Sorted(maps.Keys(cm.Data)) {
		if !strings.HasSuffix(key, ".json") {
			continue
		}
		kind, id, ok := splitOwnershipCMKey(key)
		if !ok {
			continue
		}
		dir := filepath.Join(dataDir, "ownership", kind)
		if err := persistFile(dir, id, []byte(cm.Data[key])); err != nil {
			return fmt.Errorf("hydrate ownership %s/%s: %w", kind, id, err)
		}
		state.ownership[kind+"/"+id] = true
	}
	return nil
}

func (m *KubeMirror) seedMissingLocal(ctx context.Context, dataDir string, state *bootstrapState) (int, error) {
	seeded := 0
	n, err := m.seedDashboards(ctx, dataDir, state.dashboards)
	if err != nil {
		return seeded, err
	}
	seeded += n
	n, err = m.seedRevisions(ctx, dataDir, state.revisions)
	if err != nil {
		return seeded, err
	}
	seeded += n
	n, err = m.seedSavedQueries(ctx, dataDir, state.savedQueries)
	if err != nil {
		return seeded, err
	}
	seeded += n
	n, err = m.seedOwnership(ctx, dataDir, state.ownership)
	if err != nil {
		return seeded, err
	}
	seeded += n
	n, err = m.seedProviders(ctx, dataDir, state.providers)
	if err != nil {
		return seeded, err
	}
	seeded += n
	n, err = m.seedAlertRules(ctx, dataDir, state.alertRules)
	return seeded + n, err
}

func (m *KubeMirror) seedDashboards(ctx context.Context, dataDir string, hydrated map[string]bool) (int, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return 0, fmt.Errorf("read local dashboards for seeding: %w", err)
	}
	seeded := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if hydrated[id] || !validStoreEntry(id, entry) {
			continue
		}
		data, err := readStoreDocument(dataDir, entry.Name(), maxDocumentBytes)
		if err != nil {
			continue
		}
		if err := m.putDashboardCtx(ctx, id, data); err != nil {
			return seeded, err
		}
		seeded++
	}
	return seeded, nil
}

func (m *KubeMirror) seedRevisions(ctx context.Context, dataDir string, hydrated map[string]bool) (int, error) {
	revRoot := filepath.Join(dataDir, revisionsDirName)
	entries, err := os.ReadDir(revRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read local revisions for seeding: %w", err)
	}
	seeded := 0
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || hydrated[id] || !validID.MatchString(id) {
			continue
		}
		if err := m.putRevisionsCtx(ctx, id, filepath.Join(revRoot, id)); err != nil {
			slog.Warn("skipping revision seeding for dashboard", "dashboard", id, "error", err)
			continue
		}
		seeded++
	}
	return seeded, nil
}

func (m *KubeMirror) seedSavedQueries(ctx context.Context, dataDir string, hydrated map[string]bool) (int, error) {
	byShard, seeded, err := m.collectLocalSavedQueries(filepath.Join(dataDir, "saved-queries"), hydrated)
	if err != nil {
		return 0, err
	}
	for _, shard := range slices.Sorted(maps.Keys(byShard)) {
		if err := m.upsertMapEntries(ctx, shard, kubeKindSavedQueries, byShard[shard]); err != nil {
			return 0, err
		}
	}
	return seeded, nil
}

func (m *KubeMirror) collectLocalSavedQueries(dir string, hydrated map[string]bool) (byShard map[string]map[string]string, seeded int, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read local saved queries for seeding: %w", err)
	}
	byShard = make(map[string]map[string]string)
	for _, entry := range entries {
		id, data, ok := readLocalSeedFile(dir, entry, hydrated, maxSavedQueryBytes)
		if !ok {
			continue
		}
		shard := m.savedQueryShardName(id)
		if byShard[shard] == nil {
			byShard[shard] = make(map[string]string)
		}
		byShard[shard][id+".json"] = string(data)
		seeded++
	}
	return byShard, seeded, nil
}

func readLocalSeedFile(dir string, entry os.DirEntry, hydrated map[string]bool, limit int64) (id string, data []byte, ok bool) {
	if !strings.HasSuffix(entry.Name(), ".json") {
		return "", nil, false
	}
	id = strings.TrimSuffix(entry.Name(), ".json")
	if hydrated[id] || !validStoreEntry(id, entry) {
		return "", nil, false
	}
	data, err := readStoreDocument(dir, entry.Name(), limit)
	if err != nil {
		return "", nil, false
	}
	return id, data, true
}

func (m *KubeMirror) seedOwnership(ctx context.Context, dataDir string, hydrated map[string]bool) (int, error) {
	batch := make(map[string]string)
	for _, kind := range ownershipKinds() {
		if err := collectLocalOwnershipKind(filepath.Join(dataDir, "ownership", kind), kind, hydrated, batch); err != nil {
			return 0, err
		}
	}
	if len(batch) == 0 {
		return 0, nil
	}
	if err := m.upsertMapEntries(ctx, m.ownershipCMName(), kubeKindOwnership, batch); err != nil {
		return 0, err
	}
	return len(batch), nil
}

func collectLocalOwnershipKind(dir, kind string, hydrated map[string]bool, batch map[string]string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read local ownership for seeding: %w", err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if hydrated[kind+"/"+id] || !validStoreEntry(id, entry) {
			continue
		}
		data, readErr := readStoreDocument(dir, entry.Name(), maxProviderConfigBytes)
		if readErr != nil {
			continue
		}
		batch[ownershipCMKey(kind, id)] = string(data)
	}
	return nil
}

func (m *KubeMirror) seedProviders(ctx context.Context, dataDir string, hydrated map[string]bool) (int, error) {
	dir := filepath.Join(dataDir, "providers")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read local providers for seeding: %w", err)
	}
	batch := make(map[string]string)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if hydrated[id] || !validStoreEntry(id, entry) {
			continue
		}
		data, err := readStoreDocument(dir, entry.Name(), maxProviderConfigBytes)
		if err != nil {
			continue
		}
		batch[id+".json"] = string(data)
	}
	if len(batch) == 0 {
		return 0, nil
	}
	if err := m.upsertMapEntries(ctx, m.providersCMName(), kubeKindProviders, batch); err != nil {
		return 0, err
	}
	return len(batch), nil
}

// PutDashboard creates or updates the dashboard's Kubernetes ConfigMap.
func (m *KubeMirror) PutDashboard(id string, doc Dashboard) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.putDashboardCtx(ctx, id, doc)
}

func (m *KubeMirror) putDashboardCtx(ctx context.Context, id string, doc Dashboard) error {
	name := kubeObjectName(m.prefix, "dash", id)
	labels := m.baseLabels(kubeKindDashboard)
	annotations := map[string]string{kubeIDAnnotation: id}
	data := map[string]string{kubeDashboardKey: string(doc)}
	return m.upsertFullConfigMap(ctx, name, labels, annotations, data, nil)
}

// DeleteDashboard deletes the dashboard's Kubernetes ConfigMap.
func (m *KubeMirror) DeleteDashboard(id string) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.deleteConfigMap(ctx, kubeObjectName(m.prefix, "dash", id))
}

// PutRevisions archives a dashboard's revision directory into a ConfigMap.
func (m *KubeMirror) PutRevisions(id, revDir string) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.putRevisionsCtx(ctx, id, revDir)
}

func (m *KubeMirror) putRevisionsCtx(ctx context.Context, id, revDir string) error {
	archive, err := buildRevisionArchive(revDir)
	if err != nil {
		return err
	}
	if len(archive) == 0 {
		return nil
	}
	if len(archive) > kubeMaxRevisionsArchiveBytes {
		return fmt.Errorf("revision archive for %s exceeds %d bytes", id, kubeMaxRevisionsArchiveBytes)
	}
	name := kubeObjectName(m.prefix, "rev", id)
	labels := m.baseLabels(kubeKindDashboardRevision)
	annotations := map[string]string{kubeIDAnnotation: id}
	binaryData := map[string][]byte{kubeRevisionsKey: archive}
	return m.upsertFullConfigMap(ctx, name, labels, annotations, nil, binaryData)
}

// DeleteRevisions deletes a dashboard's revision archive ConfigMap.
func (m *KubeMirror) DeleteRevisions(id string) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.deleteConfigMap(ctx, kubeObjectName(m.prefix, "rev", id))
}

// PutSavedQuery upserts one saved query into its hash-sharded ConfigMap.
func (m *KubeMirror) PutSavedQuery(id string, doc []byte) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.upsertMapEntries(ctx, m.savedQueryShardName(id), kubeKindSavedQueries, map[string]string{
		id + ".json": string(doc),
	})
}

// DeleteSavedQuery removes one saved query from its hash-sharded ConfigMap.
func (m *KubeMirror) DeleteSavedQuery(id string) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.deleteMapEntry(ctx, m.savedQueryShardName(id), id+".json")
}

// PutOwnership upserts one ownership record into the ownership ConfigMap.
func (m *KubeMirror) PutOwnership(kind, id string, doc []byte) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.upsertMapEntries(ctx, m.ownershipCMName(), kubeKindOwnership, map[string]string{
		ownershipCMKey(kind, id): string(doc),
	})
}

// DeleteOwnership removes one ownership record from the ownership ConfigMap.
func (m *KubeMirror) DeleteOwnership(kind, id string) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.deleteMapEntry(ctx, m.ownershipCMName(), ownershipCMKey(kind, id))
}

func (m *KubeMirror) seedAlertRules(ctx context.Context, dataDir string, hydrated bool) (int, error) {
	if hydrated {
		return 0, nil
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "alert-rules", kubeAlertRulesKey)) //nolint:gosec // Fixed path below the operator-configured store directory.
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read local alert rules for seeding: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return 0, nil
	}
	if err := m.putAlertRulesCtx(ctx, raw); err != nil {
		return 0, err
	}
	return 1, nil
}

// PutProvider upserts one managed provider into the providers ConfigMap.
func (m *KubeMirror) PutProvider(id string, doc []byte) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.upsertMapEntries(ctx, m.providersCMName(), kubeKindProviders, map[string]string{
		id + ".json": string(doc),
	})
}

// DeleteProvider removes one managed provider from the providers ConfigMap.
func (m *KubeMirror) DeleteProvider(id string) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.deleteMapEntry(ctx, m.providersCMName(), id+".json")
}

// PutAlertRules replaces the alert rules document in its ConfigMap so rules
// and their latest evaluation state survive an Insights pod restart.
func (m *KubeMirror) PutAlertRules(doc []byte) error {
	ctx, cancel := m.opContext()
	defer cancel()
	return m.putAlertRulesCtx(ctx, doc)
}

func (m *KubeMirror) putAlertRulesCtx(ctx context.Context, doc []byte) error {
	return m.upsertFullConfigMap(ctx, m.alertRulesCMName(), m.baseLabels(kubeKindAlertRules), nil, map[string]string{
		kubeAlertRulesKey: string(doc),
	}, nil)
}

func (m *KubeMirror) upsertFullConfigMap(
	ctx context.Context,
	name string,
	labels, annotations, data map[string]string,
	binaryData map[string][]byte,
) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, getErr := m.client.CoreV1().ConfigMaps(m.namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			created := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:        name,
					Namespace:   m.namespace,
					Labels:      maps.Clone(labels),
					Annotations: maps.Clone(annotations),
				},
				Data:       maps.Clone(data),
				BinaryData: maps.Clone(binaryData),
			}
			if _, createErr := m.client.CoreV1().ConfigMaps(m.namespace).Create(ctx, created, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("create ConfigMap %s: %w", name, createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("get ConfigMap %s: %w", name, getErr)
		}
		cm.Labels = mergeStringMap(cm.Labels, labels)
		cm.Annotations = mergeStringMap(cm.Annotations, annotations)
		cm.Data = maps.Clone(data)
		cm.BinaryData = maps.Clone(binaryData)
		if _, updateErr := m.client.CoreV1().ConfigMaps(m.namespace).Update(ctx, cm, metav1.UpdateOptions{}); updateErr != nil {
			return fmt.Errorf("update ConfigMap %s: %w", name, updateErr)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("upsert insights ConfigMap %s: %w", name, err)
	}
	return nil
}

func (m *KubeMirror) upsertMapEntries(ctx context.Context, name, kind string, entries map[string]string) error {
	labels := m.baseLabels(kind)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, getErr := m.client.CoreV1().ConfigMaps(m.namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			created := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: m.namespace,
					Labels:    maps.Clone(labels),
				},
				Data: maps.Clone(entries),
			}
			if _, createErr := m.client.CoreV1().ConfigMaps(m.namespace).Create(ctx, created, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("create ConfigMap %s: %w", name, createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("get ConfigMap %s: %w", name, getErr)
		}
		cm.Labels = mergeStringMap(cm.Labels, labels)
		if cm.Data == nil {
			cm.Data = make(map[string]string, len(entries))
		}
		maps.Copy(cm.Data, entries)
		if _, updateErr := m.client.CoreV1().ConfigMaps(m.namespace).Update(ctx, cm, metav1.UpdateOptions{}); updateErr != nil {
			return fmt.Errorf("update ConfigMap %s: %w", name, updateErr)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("update insights ConfigMap %s: %w", name, err)
	}
	return nil
}

func (m *KubeMirror) deleteMapEntry(ctx context.Context, name, key string) error {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, getErr := m.client.CoreV1().ConfigMaps(m.namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("get ConfigMap %s: %w", name, getErr)
		}
		if _, ok := cm.Data[key]; !ok {
			return nil
		}
		delete(cm.Data, key)
		if _, updateErr := m.client.CoreV1().ConfigMaps(m.namespace).Update(ctx, cm, metav1.UpdateOptions{}); updateErr != nil {
			return fmt.Errorf("update ConfigMap %s: %w", name, updateErr)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete key %s from insights ConfigMap %s: %w", key, name, err)
	}
	return nil
}

func (m *KubeMirror) deleteConfigMap(ctx context.Context, name string) error {
	err := m.client.CoreV1().ConfigMaps(m.namespace).Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete insights ConfigMap %s: %w", name, err)
	}
	return nil
}

func (m *KubeMirror) baseLabels(kind string) map[string]string {
	return map[string]string{
		kubeManagedByLabel: kubeManagedByValue,
		kubeStoreLabel:     m.prefix,
		kubeKindLabel:      kind,
	}
}

func (m *KubeMirror) savedQueryShardName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("%s-sq-%x", m.prefix, sum[0]%kubeSavedQueryShards)
}

func (m *KubeMirror) ownershipCMName() string {
	return m.prefix + "-ownership"
}

func (m *KubeMirror) providersCMName() string {
	return m.prefix + "-providers"
}

func (m *KubeMirror) alertRulesCMName() string {
	return m.prefix + "-alert-rules"
}

func ownershipCMKey(kind, id string) string {
	return kind + "." + id + ".json"
}

func splitOwnershipCMKey(key string) (kind, id string, ok bool) {
	trimmed := strings.TrimSuffix(key, ".json")
	kind, id, ok = strings.Cut(trimmed, ".")
	if !ok || checkOwnershipKey(kind, id) != nil {
		return "", "", false
	}
	return kind, id, true
}

func kubeObjectName(prefix, kindShort, id string) string {
	sum := sha256.Sum256([]byte(id))
	hashSuffix := hex.EncodeToString(sum[:])[:kubeHashSuffixLen]
	lead := prefix + "-" + kindShort + "-"
	maxSlug := kubeMaxObjectNameLen - len(lead) - 1 - len(hashSuffix)
	slug := sanitizeDNSSlug(id, maxSlug)
	if slug == "" {
		return lead + hashSuffix
	}
	return lead + slug + "-" + hashSuffix
}

func sanitizeDNSSlug(raw string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxLen))
	prevDash := true
	for i := 0; i < len(raw) && b.Len() < maxLen; i++ {
		if ch, ok := normalizeDNSChar(raw[i]); ok {
			b.WriteByte(ch)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func normalizeDNSChar(c byte) (byte, bool) {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A'), true
	}
	if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
		return c, true
	}
	return 0, false
}

func mergeStringMap(dst, src map[string]string) map[string]string {
	out := maps.Clone(dst)
	if out == nil {
		out = make(map[string]string, len(src))
	}
	maps.Copy(out, src)
	return out
}

func buildRevisionArchive(revDir string) ([]byte, error) {
	entries, err := os.ReadDir(revDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read revision directory: %w", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	count, err := archiveRevisionEntries(tw, revDir, entries)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return nil, fmt.Errorf("finalize revision archive: %w", err)
	}
	if count == 0 {
		return nil, nil
	}
	return buf.Bytes(), nil
}

func archiveRevisionEntries(tw *tar.Writer, revDir string, entries []os.DirEntry) (int, error) {
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !isValidRevisionArchiveFile(name) {
			continue
		}
		data, readErr := readStoreDocument(revDir, name, revisionFileLimit(name))
		if readErr != nil {
			return 0, fmt.Errorf("read revision file %s: %w", name, readErr)
		}
		if err := writeTarFile(tw, name, data); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

func revisionFileLimit(name string) int64 {
	if name == revisionIndexFileName {
		return maxRevisionIndexBytes
	}
	return maxDocumentBytes
}

func writeTarFile(tw *tar.Writer, name string, data []byte) error {
	hdr := &tar.Header{
		Name: name,
		Mode: 0o600,
		Size: int64(len(data)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write revision tar header %s: %w", name, err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("write revision tar entry %s: %w", name, err)
	}
	return nil
}

func extractRevisionArchive(revDir string, archive []byte) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("open revision gzip: %w", err)
	}
	defer func() {
		if closeErr := gz.Close(); closeErr != nil {
			slog.Debug("close revision gzip reader", "error", closeErr)
		}
	}()
	if err := os.MkdirAll(revDir, 0o700); err != nil {
		return fmt.Errorf("create revision directory: %w", err)
	}
	return extractRevisionTarStream(revDir, tar.NewReader(io.LimitReader(gz, kubeMaxRevisionExtractBytes+1)))
}

func extractRevisionTarStream(revDir string, tr *tar.Reader) error {
	var total int64
	for {
		hdr, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			return nil
		}
		if nextErr != nil {
			return fmt.Errorf("read revision tar: %w", nextErr)
		}
		if hdr.Typeflag != tar.TypeReg || !isValidRevisionArchiveFile(hdr.Name) {
			continue
		}
		written, err := extractRevisionTarEntry(revDir, hdr.Name, tr)
		if err != nil {
			return err
		}
		total += written
		if total > kubeMaxRevisionExtractBytes {
			return errors.New("revision archive exceeds extraction limit")
		}
	}
}

func extractRevisionTarEntry(revDir, name string, r io.Reader) (int64, error) {
	limit := revisionFileLimit(name)
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return 0, fmt.Errorf("extract revision file %s: %w", name, err)
	}
	if int64(len(data)) > limit {
		return 0, fmt.Errorf("revision file %s exceeds limit", name)
	}
	stem := strings.TrimSuffix(name, ".json")
	if err := persistFile(revDir, stem, data); err != nil {
		return 0, fmt.Errorf("persist revision file %s: %w", name, err)
	}
	return int64(len(data)), nil
}

func isValidRevisionArchiveFile(name string) bool {
	if name == revisionIndexFileName {
		return true
	}
	if strings.ContainsAny(name, `/\`) || !strings.HasSuffix(name, ".json") {
		return false
	}
	_, err := strconv.ParseUint(strings.TrimSuffix(name, ".json"), 10, 32)
	return err == nil
}
