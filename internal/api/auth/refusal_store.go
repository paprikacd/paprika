package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// refusalsKey is where the ConfigMap holds the list.
	refusalsKey = "refusals.json"
	// maxStoredRefusals leaves room below the 1 MiB a ConfigMap may hold. Only
	// names made to be long, or full of what JSON escapes, come near it.
	maxStoredRefusals = 768 * 1024
)

// RefusalObjects is the part of a Kubernetes client that the store uses. It must
// not read from a cache.
type RefusalObjects interface {
	Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error
	Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error
}

// ConfigMapRefusals keeps the list in a ConfigMap that the chart made. The API
// server and the Observe gateway both add to it, each in its own write.
type ConfigMapRefusals struct {
	objects RefusalObjects
	key     client.ObjectKey
}

var _ RefusalStore = (*ConfigMapRefusals)(nil)

// NewConfigMapRefusals uses the ConfigMap called name. It must exist, but it is
// not read yet: serving doesn't wait for a report.
func NewConfigMapRefusals(objects RefusalObjects, namespace, name string) (*ConfigMapRefusals, error) {
	if objects == nil || namespace == "" || name == "" {
		return nil, errors.New("keeping what roles would refuse needs a client, a namespace and a ConfigMap")
	}
	return &ConfigMapRefusals{objects: objects, key: client.ObjectKey{Namespace: namespace, Name: name}}, nil
}

// Read returns the list.
func (c *ConfigMapRefusals) Read(ctx context.Context) (*RefusalList, error) {
	list, _, err := c.read(ctx)
	return list, err
}

func (c *ConfigMapRefusals) read(ctx context.Context) (*RefusalList, *corev1.ConfigMap, error) {
	var cm corev1.ConfigMap
	if err := c.objects.Get(ctx, c.key, &cm); err != nil {
		return nil, nil, fmt.Errorf("get ConfigMap %s: %w", c.key, err)
	}
	list := &RefusalList{}
	if stored := cm.Data[refusalsKey]; stored != "" {
		if err := json.Unmarshal([]byte(stored), list); err != nil {
			return nil, nil, fmt.Errorf("read ConfigMap %s: %w", c.key, err)
		}
	}
	return list, &cm, nil
}

// Add puts seen into the list. Two processes that write at once both count.
func (c *ConfigMapRefusals) Add(ctx context.Context, seen []WouldBeRefusal, now time.Time) error {
	err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		list, cm, err := c.read(ctx)
		if err != nil {
			return err
		}
		if len(seen) == 0 && !list.Since.IsZero() {
			return nil
		}
		list.add(seen, now)
		stored, err := encodeRefusals(list)
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		cm.Data[refusalsKey] = string(stored)
		return c.objects.Update(ctx, cm)
	})
	if err != nil {
		return fmt.Errorf("update ConfigMap %s: %w", c.key, err)
	}
	return nil
}

// encodeRefusals drops the oldest half of a list that is too large to store.
func encodeRefusals(list *RefusalList) ([]byte, error) {
	for {
		stored, err := json.Marshal(list)
		if err != nil {
			return nil, fmt.Errorf("encode the list: %w", err)
		}
		if len(stored) <= maxStoredRefusals || len(list.Refusals) == 0 {
			return stored, nil
		}
		list.Refusals, list.Full = list.Refusals[:len(list.Refusals)/2], true
	}
}
