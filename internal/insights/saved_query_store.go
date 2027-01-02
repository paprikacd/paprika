package insights

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const maxSavedQueries = 256

var errSavedQueryIdentity = errors.New("saved query provider and kind cannot change; create a new saved query instead")

type savedQueryMeta struct {
	providerID string
	etag       string
	listView   json.RawMessage
}

func buildSavedQueryMeta(document json.RawMessage) savedQueryMeta {
	tag := etag(document)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(document, &fields) //nolint:errcheck // Stored documents passed strict saved query validation before entering the map.
	var provider string
	_ = json.Unmarshal(fields["providerId"], &provider) //nolint:errcheck // Validation requires a string providerId.
	if fields == nil {
		return savedQueryMeta{providerID: provider, etag: tag, listView: bytes.Clone(document)}
	}
	fields["etag"], _ = json.Marshal(tag) //nolint:errcheck // A string always has a valid JSON encoding.
	view, _ := json.Marshal(fields)       //nolint:errcheck // All RawMessages originate from validated JSON or the encoded string above.
	return savedQueryMeta{
		providerID: provider,
		etag:       tag,
		listView:   view,
	}
}

type savedQueryStore struct {
	mu         sync.RWMutex
	dir        string
	documents  map[string]json.RawMessage
	meta       map[string]savedQueryMeta
	maxQueries int
	// quarantine holds the invalid saved queries openSavedQueryStore found. They move only in commitQuarantine.
	quarantine []pendingQuarantine
	// generation counts the puts and removals applied under mu. A collection tag built from it changes with the list.
	generation uint64
	mirror     ObjectMirror
}

func openSavedQueryStore(dataDir string) (*savedQueryStore, error) {
	s := &savedQueryStore{
		dir:        filepath.Join(dataDir, "saved-queries"),
		documents:  map[string]json.RawMessage{},
		meta:       map[string]savedQueryMeta{},
		maxQueries: maxSavedQueries,
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return nil, fmt.Errorf("create saved query store: %w", err)
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("read saved query store: %w", err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(file.Name(), ".json")
		if !validStoreEntry(id, file) {
			return nil, errors.New("invalid file in saved query store")
		}
		document, invalid, err := readStoredSavedQuery(s.dir, file.Name(), id)
		if invalid {
			s.quarantine = append(s.quarantine, pendingQuarantine{root: dataDir, dir: s.dir, kind: quarantineKindSavedQuery, id: id, reason: err})
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(s.documents) >= s.capacityLimit() {
			return nil, ErrCapacity
		}
		s.documents[id] = document
		s.meta[id] = buildSavedQueryMeta(document)
	}
	return s, nil
}

// commitQuarantine moves the invalid saved queries that openSavedQueryStore found into quarantine. NewServer calls it
// after the whole startup has succeeded.
func (s *savedQueryStore) commitQuarantine() error {
	var err error
	s.quarantine, err = commitPendingQuarantine(s.quarantine)
	return err
}

// readStoredSavedQuery reads and validates one saved query file. invalid reports a document to quarantine, which is one
// that fails validation or exceeds its size limit. A read failure is an error, not invalid.
func readStoredSavedQuery(dir, name, id string) (document json.RawMessage, invalid bool, err error) {
	raw, err := readStoreDocument(dir, name, maxSavedQueryBytes)
	if errors.Is(err, errDocumentTooLarge) {
		return nil, true, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("read saved query document: %w", err)
	}
	if _, err := validateSavedQuery(id, raw); err != nil {
		return nil, true, err
	}
	return raw, false, nil
}

func (s *savedQueryStore) list(providerID string) []json.RawMessage {
	queries, _ := s.listVersioned(providerID)
	return queries
}

// listVersioned lists the saved queries of a provider, or all of them when providerID is empty, and the
// generation they were read at.
func (s *savedQueryStore) listVersioned(providerID string) (queries []json.RawMessage, generation uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.documents))
	for id := range s.documents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]json.RawMessage, 0, len(ids))
	for _, id := range ids {
		entry, ok := s.meta[id]
		if !ok {
			entry = buildSavedQueryMeta(s.documents[id])
		}
		if providerID != "" && providerID != entry.providerID {
			continue
		}
		result = append(result, entry.listView)
	}
	return result, s.generation
}

// Generation returns the number of puts and removals the store has applied since it opened.
func (s *savedQueryStore) Generation() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

func (s *savedQueryStore) get(id string) (document json.RawMessage, tag string, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	document, exists := s.documents[id]
	if !exists {
		return nil, "", ErrNotFound
	}
	if entry, ok := s.meta[id]; ok && entry.etag != "" {
		return bytes.Clone(document), entry.etag, nil
	}
	return bytes.Clone(document), etag(document), nil
}

func (s *savedQueryStore) put(id string, document json.RawMessage, ifMatch, ifNoneMatch string) (string, error) {
	query, err := validateSavedQuery(id, document)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, exists := s.documents[id]
	if err := preconditions(previous, exists, ifMatch, ifNoneMatch); err != nil {
		return "", err
	}
	if exists {
		var old SavedQuery
		_ = json.Unmarshal(previous, &old) //nolint:errcheck // Every stored query passed validateSavedQuery.
		if old.ProviderID != query.ProviderID || old.Kind != query.Kind {
			return "", errSavedQueryIdentity
		}
	} else if len(s.documents) >= s.capacityLimit() {
		return "", ErrCapacity
	}
	if err := s.persistDocument(id, document); err != nil {
		return "", err
	}
	cloned := bytes.Clone(document)
	meta := buildSavedQueryMeta(cloned)
	s.documents[id] = cloned
	if s.meta == nil {
		s.meta = map[string]savedQueryMeta{}
	}
	s.meta[id] = meta
	s.generation++
	return meta.etag, nil
}

func (s *savedQueryStore) capacityLimit() int {
	if s.maxQueries > 0 {
		return s.maxQueries
	}
	return maxSavedQueries
}

func (s *savedQueryStore) persistDocument(id string, document []byte) error {
	if s.mirror != nil {
		if err := s.mirror.PutSavedQuery(id, document); err != nil {
			return fmt.Errorf("mirror saved query %s: %w", id, err)
		}
	}
	return persistFile(s.dir, id, document)
}

func (s *savedQueryStore) remove(id, ifMatch string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, exists := s.documents[id]
	if !exists {
		return ErrNotFound
	}
	if err := preconditions(previous, true, ifMatch, ""); err != nil {
		return err
	}
	if err := s.deleteMirrored(id); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil { //nolint:gosec // Only IDs already validated and stored in documents reach deletion.
		return fmt.Errorf("delete saved query: %w", err)
	}
	delete(s.documents, id)
	delete(s.meta, id)
	s.generation++
	return syncDirectory(s.dir)
}

func (s *savedQueryStore) deleteMirrored(id string) error {
	if s.mirror == nil {
		return nil
	}
	if err := s.mirror.DeleteSavedQuery(id); err != nil {
		return fmt.Errorf("delete mirrored saved query %s: %w", id, err)
	}
	return nil
}

func (s *savedQueryStore) usesProvider(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for docID, raw := range s.documents {
		if entry, ok := s.meta[docID]; ok {
			if entry.providerID == id {
				return true
			}
			continue
		}
		var query SavedQuery
		_ = json.Unmarshal(raw, &query) //nolint:errcheck // Every stored query passed validateSavedQuery.
		if query.ProviderID == id {
			return true
		}
	}
	return false
}

func (s *Store) usesSavedQuery(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, raw := range s.documents {
		var dashboard struct {
			Variables []struct {
				Source struct {
					QueryRef struct{ ID string } `json:"queryRef"`
				} `json:"source"`
			}
			AnnotationSource struct {
				QueryRef struct{ ID string } `json:"queryRef"`
			} `json:"annotationSource"`
			Widgets []struct {
				QueryRef         struct{ ID string } `json:"queryRef"`
				AnnotationSource struct {
					QueryRef struct{ ID string } `json:"queryRef"`
				} `json:"annotationSource"`
				Options struct {
					TooltipView struct {
						Source struct {
							Type string
							Ref  struct{ ID string }
						}
					} `json:"tooltipView"`
				}
			}
		}
		_ = json.Unmarshal(raw, &dashboard) //nolint:errcheck // Every stored dashboard passed validateDashboard.
		for _, variable := range dashboard.Variables {
			if variable.Source.QueryRef.ID == id {
				return true
			}
		}
		if dashboard.AnnotationSource.QueryRef.ID == id {
			return true
		}
		for _, widget := range dashboard.Widgets {
			if widget.QueryRef.ID == id || widget.AnnotationSource.QueryRef.ID == id || (widget.Options.TooltipView.Source.Type == "saved" && widget.Options.TooltipView.Source.Ref.ID == id) {
				return true
			}
		}
	}
	return false
}
