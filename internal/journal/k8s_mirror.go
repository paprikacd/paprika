package journal

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	kubeManagedByLabel = "app.kubernetes.io/managed-by"
	kubeManagedByValue = "paprika"
	kubeComponentLabel = "app.kubernetes.io/component"
	kubeComponentValue = "execution-journal"
	kubeJournalLabel   = "paprika.io/execution-journal"
	kubeJournalValue   = "true"

	kubeEventsGzipKey = "events.jsonl.gz"
	kubeGapsGzipKey   = "gaps.jsonl.gz"
	kubeMetaKey       = "meta.json"

	kubeMaxPayloadBytes      = 768 << 10 // 768 KiB cap safely beneath etcd's 1 MiB object limit
	kubeMaxUncompressedBytes = 16 << 20  // 16 MiB bound against gzip expansion bombs
	kubeOpTimeout            = 10 * time.Second
)

// KubeConfigMapMirror mirrors an execution journal's local directory into a
// gzip-compressed Kubernetes ConfigMap in a single namespace so single-writer
// journal durability survives pod restarts and node rescheduling without a PVC.
type KubeConfigMapMirror struct {
	client    kubernetes.Interface
	namespace string
	name      string
	timeout   time.Duration
}

// NewKubeConfigMapMirror constructs a Kubernetes ConfigMap-backed journal mirror.
func NewKubeConfigMapMirror(client kubernetes.Interface, namespace, name string) (*KubeConfigMapMirror, error) {
	if client == nil {
		return nil, errors.New("kubernetes client is required for execution journal ConfigMap store")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return nil, errors.New("namespace is required for execution journal ConfigMap store")
	}
	cmName := strings.TrimSpace(name)
	if cmName == "" {
		return nil, errors.New("configmap name is required for execution journal ConfigMap store")
	}
	return &KubeConfigMapMirror{
		client:    client,
		namespace: ns,
		name:      cmName,
		timeout:   kubeOpTimeout,
	}, nil
}

// Bootstrap hydrates dir from the Kubernetes ConfigMap if it exists, or seeds
// the ConfigMap when local journal files already exist (for PVC-to-ConfigMap
// migration). A fresh cluster with neither local files nor a ConfigMap starts
// empty cleanly.
func (m *KubeConfigMapMirror) Bootstrap(ctx context.Context, dir string) error {
	opCtx, cancel := m.opContext(ctx)
	defer cancel()

	cm, err := m.client.CoreV1().ConfigMaps(m.namespace).Get(opCtx, m.name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			if hasLocalJournalFiles(dir) {
				return m.syncWithContext(ctx, dir)
			}
			return nil
		}
		return fmt.Errorf("get execution journal ConfigMap %s/%s: %w", m.namespace, m.name, err)
	}
	return hydrateFromConfigMap(cm, dir)
}

// Sync atomically writes the gzip-compressed journal snapshot from dir into
// the target Kubernetes ConfigMap using conflict-safe optimistic updates.
func (m *KubeConfigMapMirror) Sync(dir string) error {
	return m.syncWithContext(context.Background(), dir)
}

func (m *KubeConfigMapMirror) syncWithContext(ctx context.Context, dir string) error {
	binaryData, textData, err := buildConfigMapPayload(dir)
	if err != nil {
		return err
	}

	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		opCtx, cancel := m.opContext(ctx)
		defer cancel()

		cms := m.client.CoreV1().ConfigMaps(m.namespace)
		existing, getErr := cms.Get(opCtx, m.name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			created := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      m.name,
					Namespace: m.namespace,
					Labels:    journalConfigMapLabels(nil),
				},
				Data:       textData,
				BinaryData: binaryData,
			}
			_, createErr := cms.Create(opCtx, created, metav1.CreateOptions{})
			if apierrors.IsAlreadyExists(createErr) {
				return apierrors.NewConflict(corev1.Resource("configmaps"), m.name, createErr)
			}
			if createErr != nil {
				return fmt.Errorf("create execution journal ConfigMap %s/%s: %w", m.namespace, m.name, createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("get execution journal ConfigMap %s/%s: %w", m.namespace, m.name, getErr)
		}

		updated := existing.DeepCopy()
		updated.Labels = journalConfigMapLabels(updated.Labels)
		updated.Data = textData
		updated.BinaryData = binaryData
		if _, updateErr := cms.Update(opCtx, updated, metav1.UpdateOptions{}); updateErr != nil {
			return fmt.Errorf("update execution journal ConfigMap %s/%s: %w", m.namespace, m.name, updateErr)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("sync execution journal ConfigMap %s/%s: %w", m.namespace, m.name, err)
	}
	return nil
}

func (m *KubeConfigMapMirror) opContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, m.timeout)
}

func journalConfigMapLabels(existing map[string]string) map[string]string {
	out := make(map[string]string, len(existing)+3)
	for k, v := range existing {
		out[k] = v
	}
	out[kubeManagedByLabel] = kubeManagedByValue
	out[kubeComponentLabel] = kubeComponentValue
	out[kubeJournalLabel] = kubeJournalValue
	return out
}

func hasLocalJournalFiles(dir string) bool {
	for _, name := range []string{eventsFileName, gapsFileName, metaFileName} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

func hydrateFromConfigMap(cm *corev1.ConfigMap, dir string) error {
	if cm == nil {
		return nil
	}
	if err := restoreGzipKey(cm.BinaryData[kubeEventsGzipKey], filepath.Join(dir, eventsFileName)); err != nil {
		return fmt.Errorf("restore %s: %w", eventsFileName, err)
	}
	if err := restoreGzipKey(cm.BinaryData[kubeGapsGzipKey], filepath.Join(dir, gapsFileName)); err != nil {
		return fmt.Errorf("restore %s: %w", gapsFileName, err)
	}
	if metaRaw := strings.TrimSpace(cm.Data[kubeMetaKey]); metaRaw != "" {
		if err := atomicWriteFile(filepath.Join(dir, metaFileName), []byte(metaRaw)); err != nil {
			return fmt.Errorf("restore %s: %w", metaFileName, err)
		}
	}
	return nil
}

func restoreGzipKey(compressed []byte, targetPath string) error {
	if len(compressed) == 0 {
		return nil
	}
	raw, err := gunzipBounded(compressed, kubeMaxUncompressedBytes)
	if err != nil {
		return err
	}
	return atomicWriteFile(targetPath, raw)
}

func buildConfigMapPayload(dir string) (binaryData map[string][]byte, textData map[string]string, err error) {
	binaryData = make(map[string][]byte, 2)
	textData = make(map[string]string, 1)
	totalBytes := 0

	if eventsRaw, readErr := readOptionalFile(filepath.Join(dir, eventsFileName)); readErr != nil {
		return nil, nil, readErr
	} else if len(eventsRaw) > 0 {
		gz, gzErr := gzipBytes(eventsRaw)
		if gzErr != nil {
			return nil, nil, fmt.Errorf("compress %s: %w", eventsFileName, gzErr)
		}
		binaryData[kubeEventsGzipKey] = gz
		totalBytes += len(gz)
	}

	if gapsRaw, readErr := readOptionalFile(filepath.Join(dir, gapsFileName)); readErr != nil {
		return nil, nil, readErr
	} else if len(gapsRaw) > 0 {
		gz, gzErr := gzipBytes(gapsRaw)
		if gzErr != nil {
			return nil, nil, fmt.Errorf("compress %s: %w", gapsFileName, gzErr)
		}
		binaryData[kubeGapsGzipKey] = gz
		totalBytes += len(gz)
	}

	if metaRaw, readErr := readOptionalFile(filepath.Join(dir, metaFileName)); readErr != nil {
		return nil, nil, readErr
	} else if len(metaRaw) > 0 {
		textData[kubeMetaKey] = string(metaRaw)
		totalBytes += len(metaRaw)
	}

	if totalBytes > kubeMaxPayloadBytes {
		return nil, nil, fmt.Errorf("execution journal snapshot size %d exceeds ConfigMap limit %d bytes", totalBytes, kubeMaxPayloadBytes)
	}
	return binaryData, textData, nil
}

func readOptionalFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return raw, nil
}

func gzipBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		closeQuietly(zw)
		return nil, fmt.Errorf("gzip write: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("gzip close: %w", err)
	}
	return buf.Bytes(), nil
}

func gunzipBounded(compressed []byte, maxBytes int64) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("gzip open: %w", err)
	}
	defer closeQuietly(zr)

	limited := io.LimitReader(zr, maxBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("gzip read: %w", err)
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("decompressed execution journal payload exceeds %d byte safety limit", maxBytes)
	}
	return raw, nil
}
