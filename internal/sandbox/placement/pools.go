// Package placement maps Sandbox provider selectors to operator-defined Kubernetes compute pools.
package placement

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Pools in a Catalog are considered in declaration order. Only the target fields influence dispatch.
type Catalog struct {
	Pools []Pool `json:"pools" yaml:"pools"`
}

type Pool struct {
	Name   string            `json:"name"             yaml:"name"`
	Labels map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	Target Target            `json:"target"           yaml:"target"`
}

type Target struct {
	NodeSelector     map[string]string `json:"nodeSelector,omitempty"     yaml:"nodeSelector,omitempty"`
	RuntimeClassName string            `json:"runtimeClassName,omitempty" yaml:"runtimeClassName,omitempty"`
}

func (t Target) Digest() string {
	// JSON orders map keys and omits both nil and empty node selectors.
	raw, _ := json.Marshal(t) //nolint:errcheck // Target contains only strings and a string map.
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

const Agent = "paprika-agent"

func Default() Catalog {
	return Catalog{Pools: []Pool{{Name: "default"}}}
}

func Parse(data []byte) (Catalog, error) {
	var config Catalog
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil {
		return Catalog{}, fmt.Errorf("decode compute pools: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Catalog{}, errors.New("compute pools must be a single YAML document")
	}
	if len(config.Pools) == 0 {
		return Catalog{}, errors.New("at least one compute pool is required")
	}
	names := make(map[string]bool)
	for _, pool := range config.Pools {
		if names[pool.Name] || len(validation.IsDNS1123Label(pool.Name)) != 0 {
			return Catalog{}, fmt.Errorf("invalid or duplicate pool name %q", pool.Name)
		}
		names[pool.Name] = true
		if err := pool.validate(); err != nil {
			return Catalog{}, err
		}
	}
	return config, nil
}

func (pool *Pool) validate() error {
	if name := pool.Target.RuntimeClassName; name != "" && len(validation.IsDNS1123Subdomain(name)) != 0 {
		return fmt.Errorf("invalid runtimeClassName in pool %q", pool.Name)
	}
	if _, ok := pool.Labels["pool"]; ok {
		return fmt.Errorf("pool %q: the pool label is assigned from its name", pool.Name)
	}
	for _, set := range []map[string]string{pool.Labels, pool.Target.NodeSelector} {
		for k, v := range set {
			if len(validation.IsQualifiedName(k)) != 0 || len(validation.IsValidLabelValue(v)) != 0 {
				return fmt.Errorf("invalid label %q in pool %q", k, pool.Name)
			}
		}
	}
	return nil
}

func (p Catalog) Select(requirements *metav1.LabelSelector) (*Pool, error) {
	selector := labels.Everything()
	if requirements != nil {
		var err error
		selector, err = metav1.LabelSelectorAsSelector(requirements)
		if err != nil {
			return nil, fmt.Errorf("invalid provider selector: %w", err)
		}
	}
	for i := range p.Pools {
		pool := &p.Pools[i]
		set := labels.Set{"pool": pool.Name, "provider": Agent}
		for k, v := range pool.Labels {
			set[k] = v
		}
		if selector.Matches(set) {
			return pool, nil
		}
	}
	return nil, nil
}

func (p Catalog) Pinned(name, digest string) *Pool {
	for i := range p.Pools {
		pool := &p.Pools[i]
		if pool.Name == name && pool.Target.Digest() == digest {
			return pool
		}
	}
	return nil
}
