package insights

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const maxDocumentBytes = 256 << 10
const maxDashboards = 100
const maxStoreBytes = 32 << 20

var (
	ErrNotFound = errors.New("dashboard not found")
	ErrConflict = errors.New("dashboard changed since it was loaded; reload before saving")
	ErrCapacity = errors.New("dashboard storage capacity reached")
)

type Store struct {
	mu        sync.RWMutex
	dir       string
	documents map[string]Dashboard
	// etags caches the SHA-256 ETag of each stored document so Get avoids re-hashing up to 256 KiB per read.
	etags map[string]string
	// quarantine holds the invalid documents OpenStore found. They move only in commitQuarantine.
	quarantine []pendingQuarantine
	// generation counts the writes and deletes applied under mu. A collection tag built from it changes with the list.
	generation uint64
	// revisions holds the in-memory history index of each dashboard; see revision_store.go.
	revisions map[string]*revisionHistory
	// revisionBytes is the blob bytes of every retained revision. revisionBudget and revisionLimit bound it.
	revisionBytes  int64
	revisionBudget int64
	revisionLimit  int
	// pendingRevisions holds the corrupt revision indexes OpenStore found. They move only in commitQuarantine.
	pendingRevisions []pendingRevisionQuarantine
	// revisionWriteFailures counts history writes that failed while the save itself succeeded.
	revisionWriteFailures atomic.Int64
	// now is the clock for revision timestamps. Nil means time.Now.
	now func() time.Time
	// mirror synchronously mirrors mutations to an external durable store (such as Kubernetes ConfigMaps).
	mirror ObjectMirror
}

// OpenStoreWithMirror hydrates dir from mirror (and seeds any unmirrored local
// files), opens the store, and attaches mirror for synchronous write-through.
func OpenStoreWithMirror(ctx context.Context, dir string, mirror ObjectMirror) (*Store, error) {
	if mirror != nil {
		if err := mirror.Bootstrap(ctx, dir); err != nil {
			return nil, fmt.Errorf("bootstrap insights mirror: %w", err)
		}
	}
	store, err := OpenStore(dir)
	if err != nil {
		return nil, err
	}
	store.mirror = mirror
	return store, nil
}

// OpenStore uses a single-writer, atomic-file store suitable for a single
// service replica with a persistent volume. Multiple replicas require a shared
// transactional store and are intentionally unsupported.
func OpenStore(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("dashboard data directory is required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create dashboard store: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read dashboard store: %w", err)
	}
	s := &Store{
		dir:            dir,
		documents:      make(map[string]Dashboard),
		etags:          make(map[string]string),
		revisions:      make(map[string]*revisionHistory),
		revisionBudget: maxRevisionStoreBytes,
		revisionLimit:  maxRevisionsPerDashboard,
	}
	if err := s.loadEntries(dir, entries); err != nil {
		return nil, err
	}
	s.reconcileRevisions()
	return s, nil
}

func (s *Store) loadEntries(dir string, entries []os.DirEntry) error {
	totalBytes := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !validStoreEntry(id, entry) {
			return errors.New("invalid file in dashboard store")
		}
		data, staleZone, invalid, err := readStoredDashboard(dir, entry.Name(), id)
		if invalid {
			// An invalid document, such as one a newer build wrote, is set aside once the startup succeeds.
			s.quarantine = append(s.quarantine, pendingQuarantine{root: dir, dir: dir, kind: quarantineKindDashboard, id: id, reason: err})
			continue
		}
		if err != nil {
			return err
		}
		if staleZone {
			slog.Warn("saved dashboard time zone is not on the canonical list; viewers render it in their own zone", "dashboard", id)
		}
		totalBytes += len(data)
		if dashboardStoreFull(len(s.documents), totalBytes) {
			return ErrCapacity
		}
		s.documents[id] = data
		s.etags[id] = etag(data)
	}
	return nil
}

// readStoredDashboard reads and validates one dashboard file. invalid reports a document to quarantine, which is one
// that fails validation or exceeds its size limit; err then gives the reason. A read failure is an error, not invalid.
func readStoredDashboard(dir, name, id string) (data []byte, staleZone, invalid bool, err error) {
	data, err = readStoreDocument(dir, name, maxDocumentBytes)
	if errors.Is(err, errDocumentTooLarge) {
		return nil, false, true, err
	}
	if err != nil {
		return nil, false, false, fmt.Errorf("read dashboard document: %w", err)
	}
	staleZone, err = checkStoredDashboard(id, data)
	if err != nil {
		return nil, false, true, err
	}
	return data, staleZone, false, nil
}

// commitQuarantine moves the invalid documents that OpenStore found into quarantine. NewServer calls it after the whole
// startup has succeeded, so a store that fails to open leaves every file where it was.
func (s *Store) commitQuarantine() error {
	var err error
	s.quarantine, err = commitPendingQuarantine(s.quarantine)
	if err != nil {
		return err
	}
	s.commitRevisionQuarantine()
	return nil
}

func (s *Store) List() []Dashboard {
	documents, _ := s.ListVersioned()
	return documents
}

// ListVersioned lists the dashboards and the generation they were read at. The generation
// moves on every write and delete, so a collection tag built from it changes with the list.
func (s *Store) ListVersioned() (list []Dashboard, generation uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.documents))
	for id := range s.documents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	documents := make([]Dashboard, 0, len(ids))
	for _, id := range ids {
		documents = append(documents, bytes.Clone(s.documents[id]))
	}
	return documents, s.generation
}

// Generation returns the number of writes and deletes the store has applied since it opened.
func (s *Store) Generation() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

func (s *Store) Get(id string) (document Dashboard, version string, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.documents[id]
	if !ok {
		return nil, "", ErrNotFound
	}
	tag := s.etags[id]
	if tag == "" {
		tag = etag(doc)
	}
	return bytes.Clone(doc), tag, nil
}

// Put checks HTTP preconditions while holding the same lock used by persistence.
// If-Match is optional for clients that intentionally choose last-write-wins.
func (s *Store) Put(id string, document Dashboard, ifMatch, ifNoneMatch string) (string, error) {
	tag, _, err := s.PutRevision(id, document, ifMatch, ifNoneMatch, RevisionMeta{})
	return tag, err
}

func (s *Store) Delete(id, ifMatch string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, exists := s.documents[id]
	if !exists {
		return ErrNotFound
	}
	if err := preconditions(previous, exists, ifMatch, ""); err != nil {
		return err
	}
	if err := s.mirrorDeleteDashboard(id); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.dir, id+".json")); err != nil { //nolint:gosec // The ID must already exist in the map populated only by strict ID validation.
		return fmt.Errorf("delete dashboard: %w", err)
	}
	delete(s.documents, id)
	delete(s.etags, id)
	s.generation++
	s.removeRevisionHistoryLocked(id)
	s.mirrorDeleteRevisions(id)
	return syncDirectory(s.dir)
}

func (s *Store) persist(id string, document Dashboard) error {
	if err := s.mirrorPutDashboard(id, document); err != nil {
		return err
	}
	return persistFile(s.dir, id, document)
}

func (s *Store) mirrorPutDashboard(id string, document Dashboard) error {
	if s.mirror == nil {
		return nil
	}
	if err := s.mirror.PutDashboard(id, document); err != nil {
		return fmt.Errorf("mirror dashboard %s: %w", id, err)
	}
	return nil
}

func (s *Store) mirrorDeleteDashboard(id string) error {
	if s.mirror == nil {
		return nil
	}
	if err := s.mirror.DeleteDashboard(id); err != nil {
		return fmt.Errorf("delete mirrored dashboard %s: %w", id, err)
	}
	return nil
}

func (s *Store) mirrorPutRevisions(id string) error {
	if s.mirror == nil {
		return nil
	}
	if err := s.mirror.PutRevisions(id, s.revisionDir(id)); err != nil {
		return fmt.Errorf("mirror dashboard revisions %s: %w", id, err)
	}
	return nil
}

func (s *Store) mirrorDeleteRevisions(id string) {
	if s.mirror == nil {
		return
	}
	if err := s.mirror.DeleteRevisions(id); err != nil {
		slog.Warn("could not delete mirrored dashboard revisions", "dashboard", id, "error", err)
	}
}

// persistFsync controls whether atomic store writes flush file and directory
// buffers to disk via fsync. Production always keeps this true; unit tests
// disable it in TestMain (unless PAPRIKA_TEST_FSYNC=1) while keeping a
// dedicated TestPersistFile_DurabilityFsync test that verifies real fsync.
var persistFsync atomic.Bool

func init() {
	persistFsync.Store(true)
}

func persistFile(dir, id string, document []byte) error {
	return writeAtomicFile(dir, filepath.Join(dir, id+".json"), ".document-*", 0, document, true)
}

func writeAtomicFile(dir, targetPath, tempPattern string, mode os.FileMode, data []byte, syncDir bool) error {
	f, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := f.Name()
	defer cleanupTempFile(tmpName)
	if err := writeAndCloseTemp(f, mode, data); err != nil {
		return err
	}
	if err := os.Rename(tmpName, targetPath); err != nil { //nolint:gosec // Callers validate IDs before persistence; dir is operator-configured.
		return fmt.Errorf("replace store file: %w", err)
	}
	if syncDir {
		return syncDirectory(dir)
	}
	return nil
}

func writeAndCloseTemp(f *os.File, mode os.FileMode, data []byte) error {
	var err error
	if mode != 0 {
		err = f.Chmod(mode)
	}
	if err == nil {
		if _, err = f.Write(data); err == nil && persistFsync.Load() {
			err = f.Sync()
		}
	}
	closeErr := f.Close()
	if err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("close temp file: %w", closeErr)
	}
	return nil
}

func cleanupTempFile(path string) {
	// #nosec G703 -- filename created by os.CreateTemp inside operator-configured store dir.
	if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		slog.Debug("could not remove temporary insights file")
	}
}

func syncDirectory(dir string) error {
	if !persistFsync.Load() {
		return nil
	}
	f, err := os.Open(dir) //nolint:gosec // The directory is the operator-configured persistent store, never a request path.
	if err != nil {
		return fmt.Errorf("open store directory: %w", err)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return fmt.Errorf("sync store directory: %w", err)
	}
	return nil
}

func etag(document Dashboard) string {
	sum := sha256.Sum256(document)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func preconditions(previous Dashboard, exists bool, ifMatch, ifNoneMatch string) error {
	if ifMatch != "" && (!exists || (ifMatch != "*" && ifMatch != etag(previous))) {
		return ErrConflict
	}
	if ifNoneMatch != "" && exists && (ifNoneMatch == "*" || ifNoneMatch == etag(previous)) {
		return ErrConflict
	}
	return nil
}

// validateDashboard reports the first schema finding for a document, or nil.
// Callers that need every finding use schemaFindings.
func validateDashboard(id string, document Dashboard) error {
	if findings := schemaFindings(id, document); len(findings) > 0 {
		return errors.New(findings[0].GetMessage())
	}
	return nil
}

// checkStoredDashboard validates a document the store loads from disk. Its timeZone is exempt, so a stale, unknown or
// malformed zone never stops the store from opening: the document is validated without the field and is kept exactly
// as stored, and viewers render it in their own zone. The result reports a zone the canonical list lacks, so the caller
// can name the document in a warning. Writes still pass through validateDashboard, which refuses such a zone.
func checkStoredDashboard(id string, document Dashboard) (staleZone bool, err error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(document, &fields) != nil || fields == nil {
		return false, validateDashboard(id, document)
	}
	zone, hasZone := fields["timeZone"]
	if !hasZone {
		return false, validateDashboard(id, document)
	}
	delete(fields, "timeZone")
	unzoned, err := json.Marshal(fields)
	if err != nil {
		return false, fmt.Errorf("encode dashboard without its time zone: %w", err)
	}
	if err := validateDashboard(id, unzoned); err != nil {
		return false, err
	}
	return !canonicalZone(zone), nil
}

var validWidgetColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Match the frontend's strict-object contract, including required zero-valued
// properties and absent-vs-null semantics. Documents accepted through another
// API client must remain readable by the dashboard builder.
func requireObjectShape(data json.RawMessage, required, optional []string) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || object == nil {
		return nil, errors.New("dashboard fields must be JSON objects")
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, key := range required {
		allowed[key] = true
		if _, ok := object[key]; !ok {
			return nil, fmt.Errorf("required dashboard field %q is missing", key)
		}
	}
	for _, key := range optional {
		allowed[key] = true
	}
	// Sorted keys make the first reported field the same on every call.
	for _, key := range slices.Sorted(maps.Keys(object)) {
		value := object[key]
		if !allowed[key] {
			return nil, errAt(keyPointer(key), fmt.Sprintf("unknown dashboard field %q", key))
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, errAt(keyPointer(key), fmt.Sprintf("dashboard field %q must not be null", key))
		}
	}
	return object, nil
}

// JavaScript string length counts UTF-16 code units, including surrogate pairs. Only the bounds the Zod schema
// refines on value.length use it: variable values, saved-query tags, metadata and image URLs, label-binding keys.
func stringUnits(value string) int { return len(utf16.Encode([]rune(value))) }

// textLength is the length a plain Zod .max(N) and a JSON Schema maxLength measure: Unicode code points, so an
// emoji counts once. Every other bounded document string uses it, so the server accepts what the editor and the
// published schema accept (see conformance/contract-differential.json).
func textLength(value string) int { return utf8.RuneCountInString(value) }

func trimJS(value string) string {
	return strings.Trim(value, "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}

func readStoreDocument(dir, name string, limit int64) ([]byte, error) {
	// Each caller validates the filename as a regular <validID>.json entry.
	f, err := os.Open(filepath.Join(dir, name)) //nolint:gosec // Only validated store entries beneath the configured directory are read.
	if err != nil {
		return nil, fmt.Errorf("open document: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, fmt.Errorf("read document: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, errDocumentTooLarge
	}
	return data, nil
}

func validateDashboardWidgetShape(raw json.RawMessage) error {
	widget, err := requireObjectShape(raw, widgetRequiredFields, widgetOptionalFields)
	if err != nil {
		return err
	}
	if err := validateWidgetExtensions(widget); err != nil {
		return err
	}
	if _, err := requireObjectShape(widget["layout"], layoutFields, nil); err != nil {
		return in("layout", err)
	}
	if color, exists := widget["color"]; exists {
		var value string
		if json.Unmarshal(color, &value) != nil || !validWidgetColor.MatchString(value) {
			return fieldErr("color", "widget color must be a six-digit hex color")
		}
	}
	return nil
}

type dashboardDocument struct {
	SchemaVersion   int               `json:"schemaVersion"`
	ID              string            `json:"id"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	TimeRange       string            `json:"timeRange"`
	RefreshInterval int               `json:"refreshInterval"`
	Widgets         []dashboardWidget `json:"widgets"`
}

type dashboardWidget struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	ProviderID  string `json:"providerId"`
	Query       string `json:"query"`
	Unit        string `json:"unit"`
	Description string `json:"description"`
	Color       string `json:"color"`
	Layout      struct {
		X int `json:"x"`
		Y int `json:"y"`
		W int `json:"w"`
		H int `json:"h"`
	} `json:"layout"`
}

func validateDashboardWidget(w *dashboardWidget, seen map[string]bool) error {
	if !validID.MatchString(w.ID) || seen[w.ID] {
		return fieldErr("id", "widget ids must be valid and unique")
	}
	seen[w.ID] = true
	if err := validateWidgetText(w); err != nil {
		return err
	}
	switch w.Type {
	case "timeseries", "bar", "stat", "table", "traces", "heatmap", "plugin":
	default:
		return fieldErr("type", "unsupported widget type")
	}
	return validateWidgetLayout(w)
}

// validateWidgetText checks each text member on its own, so the pointer names
// the member that is out of bounds.
func validateWidgetText(w *dashboardWidget) error {
	if trimJS(w.Title) == "" || textLength(trimJS(w.Title)) > 120 {
		return fieldErr("title", "widget title or metadata is invalid")
	}
	if textLength(w.Description) > 500 {
		return fieldErr("description", "widget title or metadata is invalid")
	}
	if textLength(w.Unit) > 24 {
		return fieldErr("unit", "widget title or metadata is invalid")
	}
	if !validID.MatchString(w.ProviderID) {
		return fieldErr("providerId", "widget provider and query are required")
	}
	if trimJS(w.Query) == "" || textLength(trimJS(w.Query)) > 8192 {
		return fieldErr("query", "widget provider and query are required")
	}
	return nil
}

// validateWidgetLayout checks x, y, w and h in that order and reports the first
// one outside the grid. An x and w that overflow the 12-column grid name w,
// the extent that runs past the edge.
func validateWidgetLayout(w *dashboardWidget) error {
	minHeight := 2
	if w.Type == "stat" {
		minHeight = 1
	}
	const message = "widget layout is outside the dashboard grid"
	switch {
	case w.Layout.X < 0:
		return errAt("/layout/x", message)
	case w.Layout.Y < 0 || w.Layout.Y > 1000:
		return errAt("/layout/y", message)
	case w.Layout.W < 1 || w.Layout.W > 12 || w.Layout.X+w.Layout.W > 12:
		return errAt("/layout/w", message)
	case w.Layout.H < minHeight || w.Layout.H > 12:
		return errAt("/layout/h", message)
	}
	return nil
}

func validateDashboardIdentity(d *dashboardDocument, id string) error {
	const identityMessage = "dashboard schemaVersion must be 1 and id must match the path"
	if d.SchemaVersion != 1 {
		return errAt("/schemaVersion", identityMessage)
	}
	if d.ID != id {
		return errAt("/id", identityMessage)
	}
	if trimJS(d.Title) == "" || textLength(trimJS(d.Title)) > 120 {
		return errAt("/title", "dashboard title or description is invalid")
	}
	if textLength(d.Description) > 500 {
		return errAt("/description", "dashboard title or description is invalid")
	}
	switch d.TimeRange {
	case "15m", "30m", "1h", "6h", "24h", "7d", "30d":
	default:
		return errAt("/timeRange", "unsupported dashboard time range")
	}
	switch d.RefreshInterval {
	case 0, 15, 30, 60:
	default:
		return errAt("/refreshInterval", "unsupported refresh interval")
	}
	return nil
}

func validStoreEntry(id string, entry os.DirEntry) bool {
	return validID.MatchString(id) && entry.Type().IsRegular()
}

func dashboardStoreFull(count, bytes int) bool {
	return count >= maxDashboards || bytes > maxStoreBytes
}
