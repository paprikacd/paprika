package insights

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Ownership is the record that marks a dashboard or saved query as managed from code. It lives beside the document,
// never inside it, so an exported document imported elsewhere does not arrive claiming to be managed.
type Ownership struct {
	Manager   string `json:"manager"`
	Source    string `json:"source"`
	AppliedAt string `json:"appliedAt"` // RFC 3339, UTC
}

const ownershipDashboards, ownershipSavedQueries = "dashboards", "saved-queries"

// ownershipStore holds the ownership records in memory and on disk under <dataDir>/ownership/<kind>/<id>.json.
type ownershipStore struct {
	mu      sync.Mutex
	dir     string
	records map[string]map[string]Ownership
	version uint64
	mirror  ObjectMirror
}

func ownershipKinds() []string {
	return []string{ownershipDashboards, ownershipSavedQueries}
}

func newOwnershipStore(dataDir string) (*ownershipStore, error) {
	o := &ownershipStore{
		dir:     filepath.Join(dataDir, "ownership"),
		records: make(map[string]map[string]Ownership),
	}
	for _, kind := range ownershipKinds() {
		dir := filepath.Join(o.dir, kind)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, fmt.Errorf("create ownership store: %w", err)
		}
		o.records[kind] = make(map[string]Ownership)
		if err := o.load(kind, dir); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// load reads every record of one kind. A file with a bad stem or bad JSON is logged and left in place.
func (o *ownershipStore) load(kind, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read ownership store: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || !entry.Type().IsRegular() {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		path := filepath.Join(dir, name)
		if !validID.MatchString(id) {
			slog.Warn("skipping ownership record with an invalid id", "path", path)
			continue
		}
		data, err := os.ReadFile(path) //nolint:gosec // Only validated entries beneath the configured ownership directory are read.
		if err != nil {
			return fmt.Errorf("read ownership record: %w", err)
		}
		var record Ownership
		if err := json.Unmarshal(data, &record); err != nil {
			slog.Warn("skipping ownership record that does not decode", "path", path, "error", err)
			continue
		}
		o.records[kind][id] = record
	}
	return nil
}

func (o *ownershipStore) get(kind, id string) (Ownership, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	record, ok := o.records[kind][id]
	return record, ok
}

func (o *ownershipStore) set(kind, id string, record Ownership) error {
	if err := checkOwnershipKey(kind, id); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode ownership record: %w", err)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.persistRecord(kind, id, data); err != nil {
		return err
	}
	o.records[kind][id] = record
	o.version++
	return nil
}

func (o *ownershipStore) persistRecord(kind, id string, data []byte) error {
	if o.mirror != nil {
		if err := o.mirror.PutOwnership(kind, id, data); err != nil {
			return fmt.Errorf("mirror ownership %s/%s: %w", kind, id, err)
		}
	}
	return persistFile(filepath.Join(o.dir, kind), id, data)
}

// clear removes the record and its file. A missing record is not an error.
func (o *ownershipStore) clear(kind, id string) error {
	if err := checkOwnershipKey(kind, id); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.deleteMirrored(kind, id); err != nil {
		return err
	}
	path := filepath.Join(o.dir, kind, id+".json")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) { //nolint:gosec // The kind and id were checked by checkOwnershipKey above.
		return fmt.Errorf("remove ownership record: %w", err)
	}
	if err := syncDirectory(filepath.Join(o.dir, kind)); err != nil {
		return err
	}
	delete(o.records[kind], id)
	o.version++
	return nil
}

func (o *ownershipStore) deleteMirrored(kind, id string) error {
	if o.mirror == nil {
		return nil
	}
	if err := o.mirror.DeleteOwnership(kind, id); err != nil {
		return fmt.Errorf("delete mirrored ownership %s/%s: %w", kind, id, err)
	}
	return nil
}

// all returns a copy of the records of one kind.
func (o *ownershipStore) all(kind string) map[string]Ownership {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make(map[string]Ownership, len(o.records[kind]))
	for id, record := range o.records[kind] {
		out[id] = record
	}
	return out
}

// generation moves on every set and clear, so a collection tag built from it changes with the records.
func (o *ownershipStore) generation() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.version
}

func checkOwnershipKey(kind, id string) error {
	if kind != ownershipDashboards && kind != ownershipSavedQueries {
		return fmt.Errorf("unknown ownership kind %q", kind)
	}
	if !validID.MatchString(id) {
		return fmt.Errorf("invalid ownership id %q", id)
	}
	return nil
}
