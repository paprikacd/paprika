package insights

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxStoredEvents       = 2000
	maxEventIngestBytes   = 32 << 10
	maxEventBatchSize     = 50
	webhookReplayWindow   = 5 * time.Minute
	eventSignatureHeader  = "X-Paprika-Signature-256"
	eventTimestampHeader  = "X-Paprika-Timestamp"
	eventDeliveryIDHeader = "X-Paprika-Delivery"
)

var validEventIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)

// StoredEvent represents an operational event or chart annotation rendered across
// Paprika Insights time-based visualizations.
type StoredEvent struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Description  string   `json:"description,omitempty"`
	Category     string   `json:"category"`
	Severity     string   `json:"severity"`
	Timestamp    string   `json:"timestamp"`
	EndTimestamp string   `json:"endTimestamp,omitempty"`
	Tags         []string `json:"tags"`
	DashboardID  string   `json:"dashboardId,omitempty"`
	Service      string   `json:"service,omitempty"`
	Author       string   `json:"author,omitempty"`
	Source       string   `json:"source"`
	CreatedAt    string   `json:"createdAt"`
}

type eventInput struct {
	ID           string   `json:"id,omitempty"`
	Title        string   `json:"title"`
	Description  string   `json:"description,omitempty"`
	Category     string   `json:"category,omitempty"`
	Severity     string   `json:"severity,omitempty"`
	Timestamp    string   `json:"timestamp,omitempty"`
	EndTimestamp string   `json:"endTimestamp,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	DashboardID  string   `json:"dashboardId,omitempty"`
	Service      string   `json:"service,omitempty"`
	Author       string   `json:"author,omitempty"`
	Source       string   `json:"source,omitempty"`
}

type eventBatchInput struct {
	Events []eventInput `json:"events"`
}

type eventStore struct {
	mu     sync.RWMutex
	dir    string
	path   string
	events map[string]StoredEvent
}

func loadJSONCollection[T any](dataDir, subDir, filename, label string) (dir, path string, items []T, err error) {
	dir = filepath.Join(dataDir, subDir)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", "", nil, fmt.Errorf("create %s: %w", label, err)
	}
	path = filepath.Join(dir, filename)
	raw, readErr := os.ReadFile(path) //nolint:gosec // Path is constructed from trusted operator dataDir + fixed filename.
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return dir, path, nil, nil
		}
		return "", "", nil, fmt.Errorf("read %s: %w", label, readErr)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return dir, path, nil, nil
	}
	if err = json.Unmarshal(raw, &items); err != nil {
		return "", "", nil, fmt.Errorf("parse %s: %w", label, err)
	}
	return dir, path, items, nil
}

func openEventStore(dataDir string) (*eventStore, error) {
	dir, path, list, err := loadJSONCollection[StoredEvent](dataDir, "events", "events.json", "event store")
	if err != nil {
		return nil, err
	}
	s := &eventStore{
		dir:    dir,
		path:   path,
		events: make(map[string]StoredEvent, len(list)),
	}
	for i := range list {
		ev := list[i]
		if validEventIDPattern.MatchString(ev.ID) {
			s.events[ev.ID] = ev
		}
	}
	return s, nil
}

func (s *eventStore) list(dashboardID, category, severity string, fromMs, toMs int64, limit int) []StoredEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]StoredEvent, 0, len(s.events))
	for id := range s.events {
		ev := s.events[id]
		if !matchesEventFilter(&ev, dashboardID, category, severity, fromMs, toMs) {
			continue
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Timestamp == out[j].Timestamp {
			return out[i].ID > out[j].ID
		}
		return out[i].Timestamp > out[j].Timestamp
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func matchesEventFilter(ev *StoredEvent, dashboardID, category, severity string, fromMs, toMs int64) bool {
	if dashboardID != "" && ev.DashboardID != "" && ev.DashboardID != dashboardID {
		return false
	}
	if category != "" && ev.Category != category {
		return false
	}
	if severity != "" && ev.Severity != severity {
		return false
	}
	return eventOverlapsWindow(ev, fromMs, toMs)
}

func eventOverlapsWindow(ev *StoredEvent, fromMs, toMs int64) bool {
	if fromMs <= 0 && toMs <= 0 {
		return true
	}
	ts, err := time.Parse(time.RFC3339Nano, ev.Timestamp)
	if err != nil {
		return false
	}
	startMs := ts.UnixMilli()
	endMs := startMs
	if ev.EndTimestamp != "" {
		if parsedEnd, endErr := time.Parse(time.RFC3339Nano, ev.EndTimestamp); endErr == nil {
			endMs = parsedEnd.UnixMilli()
		}
	}
	if fromMs > 0 && endMs < fromMs {
		return false
	}
	return toMs <= 0 || startMs <= toMs
}

func (s *eventStore) upsert(items []StoredEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range items {
		ev := items[i]
		s.events[ev.ID] = ev
	}
	if len(s.events) > maxStoredEvents {
		all := make([]StoredEvent, 0, len(s.events))
		for id := range s.events {
			all = append(all, s.events[id])
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Timestamp > all[j].Timestamp })
		trimmed := make(map[string]StoredEvent, maxStoredEvents)
		for i := range all[:maxStoredEvents] {
			ev := all[i]
			trimmed[ev.ID] = ev
		}
		s.events = trimmed
	}
	return s.persistLocked()
}

func (s *eventStore) remove(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.events[id]; !ok {
		return false, nil
	}
	delete(s.events, id)
	return true, s.persistLocked()
}

func (s *eventStore) persistLocked() error {
	all := make([]StoredEvent, 0, len(s.events))
	for id := range s.events {
		all = append(all, s.events[id])
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Timestamp == all[j].Timestamp {
			return all[i].ID < all[j].ID
		}
		return all[i].Timestamp > all[j].Timestamp
	})
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("encode events: %w", err)
	}
	return writeAtomicEventFile(s.dir, s.path, data)
}

func writeAtomicEventFile(dir, targetPath string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "events-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp event file: %w", err)
	}
	tmpName := tmp.Name()
	defer removeTempEventFile(tmpName)
	if err = tmp.Chmod(0600); err == nil {
		if _, err = tmp.Write(data); err == nil {
			err = tmp.Sync()
		}
	}
	closeErr := tmp.Close()
	if err != nil {
		return fmt.Errorf("write temp event file: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("close temp event file: %w", closeErr)
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return fmt.Errorf("commit event store: %w", err)
	}
	return nil
}

func removeTempEventFile(path string) {
	// #nosec G703 -- filename created by os.CreateTemp inside operator-configured store dir.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
}

func normalizeEventInput(in *eventInput, fallbackID, defaultSource string, now time.Time) (StoredEvent, error) {
	title, desc, err := normalizeEventCopy(in.Title, in.Description)
	if err != nil {
		return StoredEvent{}, err
	}
	category, err := normalizeEventCategory(in.Category)
	if err != nil {
		return StoredEvent{}, err
	}
	severity, err := normalizeEventSeverity(in.Severity, category)
	if err != nil {
		return StoredEvent{}, err
	}
	source, err := normalizeEventSource(in.Source, defaultSource)
	if err != nil {
		return StoredEvent{}, err
	}
	startTime, endISO, err := normalizeEventTimestamps(in.Timestamp, in.EndTimestamp, now)
	if err != nil {
		return StoredEvent{}, err
	}
	id, err := normalizeEventID(in.ID, fallbackID, now)
	if err != nil {
		return StoredEvent{}, err
	}
	service, dashboardID, author, err := normalizeEventAttribution(in.Service, in.DashboardID, in.Author)
	if err != nil {
		return StoredEvent{}, err
	}
	return StoredEvent{
		ID:           id,
		Title:        title,
		Description:  desc,
		Category:     category,
		Severity:     severity,
		Timestamp:    startTime.Format(time.RFC3339),
		EndTimestamp: endISO,
		Tags:         normalizeEventTags(in.Tags),
		DashboardID:  dashboardID,
		Service:      service,
		Author:       author,
		Source:       source,
		CreatedAt:    now.UTC().Format(time.RFC3339),
	}, nil
}

func normalizeEventCopy(rawTitle, rawDesc string) (title, desc string, err error) {
	title = strings.TrimSpace(rawTitle)
	if title == "" {
		return "", "", errors.New("event title is required")
	}
	if len(title) > 100 {
		return "", "", errors.New("event title must be 100 characters or fewer")
	}
	desc = strings.TrimSpace(rawDesc)
	if len(desc) > 500 {
		return "", "", errors.New("event description must be 500 characters or fewer")
	}
	return title, desc, nil
}

func normalizeEventCategory(rawCategory string) (string, error) {
	category := strings.TrimSpace(strings.ToLower(rawCategory))
	if category == "" {
		return "deployment", nil
	}
	switch category {
	case "deployment", "release", "incident", "alert", "maintenance", "annotation":
		return category, nil
	default:
		return "", fmt.Errorf("unsupported event category %q", rawCategory)
	}
}

func normalizeEventSeverity(rawSeverity, category string) (string, error) {
	severity := strings.TrimSpace(strings.ToLower(rawSeverity))
	if severity == "" {
		switch category {
		case "incident":
			return "critical", nil
		case "alert":
			return "warning", nil
		default:
			return "info", nil
		}
	}
	switch severity {
	case "info", "warning", "critical":
		return severity, nil
	default:
		return "", fmt.Errorf("unsupported event severity %q", rawSeverity)
	}
}

func normalizeEventSource(rawSource, defaultSource string) (string, error) {
	source := strings.TrimSpace(strings.ToLower(rawSource))
	if source == "" {
		source = defaultSource
	}
	switch source {
	case "manual", "alert", "deploy", "system", "webhook":
		return source, nil
	default:
		return "", fmt.Errorf("unsupported event source %q", rawSource)
	}
}

func normalizeEventTimestamps(rawTimestamp, rawEnd string, now time.Time) (time.Time, string, error) {
	startTime := now.UTC()
	if trimmed := strings.TrimSpace(rawTimestamp); trimmed != "" {
		parsed, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			return time.Time{}, "", errors.New("timestamp must be a valid RFC3339 date-time")
		}
		startTime = parsed.UTC()
	}
	var endISO string
	if trimmed := strings.TrimSpace(rawEnd); trimmed != "" {
		parsedEnd, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			return time.Time{}, "", errors.New("endTimestamp must be a valid RFC3339 date-time")
		}
		if parsedEnd.Before(startTime) {
			return time.Time{}, "", errors.New("endTimestamp must not precede timestamp")
		}
		if parsedEnd.After(startTime) {
			endISO = parsedEnd.UTC().Format(time.RFC3339)
		}
	}
	return startTime, endISO, nil
}

func normalizeEventID(rawID, fallbackID string, now time.Time) (string, error) {
	id := strings.TrimSpace(rawID)
	if id == "" {
		id = strings.TrimSpace(fallbackID)
	}
	if id == "" {
		id = fmt.Sprintf("evt-%d-%s", now.UTC().UnixMilli(), strings.ToLower(randHex(4)))
	}
	if !validEventIDPattern.MatchString(id) {
		return "", errors.New("event id must be 1-80 letters, digits, dots, hyphens, or underscores")
	}
	return id, nil
}

func normalizeEventAttribution(rawService, rawDashboardID, rawAuthor string) (service, dashboardID, author string, err error) {
	service = strings.TrimSpace(rawService)
	if len(service) > 80 {
		return "", "", "", errors.New("service must be 80 characters or fewer")
	}
	dashboardID = strings.TrimSpace(rawDashboardID)
	if len(dashboardID) > 80 {
		return "", "", "", errors.New("dashboardId must be 80 characters or fewer")
	}
	author = strings.TrimSpace(rawAuthor)
	if len(author) > 120 {
		return "", "", "", errors.New("author must be 120 characters or fewer")
	}
	return service, dashboardID, author, nil
}

func normalizeEventTags(rawTags []string) []string {
	seenTags := make(map[string]struct{}, len(rawTags))
	tags := make([]string, 0, len(rawTags))
	for _, rawTag := range rawTags {
		tag := strings.ToLower(strings.TrimSpace(rawTag))
		if tag == "" || len(tag) > 40 {
			continue
		}
		if _, dup := seenTags[tag]; dup {
			continue
		}
		seenTags[tag] = struct{}{}
		tags = append(tags, tag)
		if len(tags) >= 12 {
			break
		}
	}
	return tags
}

func randHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// SignEventsWebhookPayload computes the canonical HMAC-SHA256 webhook signature
// (`sha256=<hex>`) over "<timestamp>.<body>" using the shared secret.
func SignEventsWebhookPayload(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// verifyWebhookSignature validates X-Paprika-Timestamp (within ±5 minutes) and
// constant-time HMAC-SHA256 X-Paprika-Signature-256 against the configured shared secret.
func verifyWebhookSignature(secret, tsHeader, sigHeader string, body []byte, now time.Time) error {
	if secret == "" {
		return errors.New("webhook secret not configured")
	}
	tsHeader = strings.TrimSpace(tsHeader)
	if tsHeader == "" {
		return errors.New("missing X-Paprika-Timestamp header")
	}
	unixSec, err := strconv.ParseInt(tsHeader, 10, 64)
	if err != nil {
		return errors.New("invalid X-Paprika-Timestamp header")
	}
	skew := now.UTC().Sub(time.Unix(unixSec, 0).UTC())
	if skew < -webhookReplayWindow || skew > webhookReplayWindow {
		return errors.New("webhook timestamp outside allowed replay window")
	}
	sigHeader = strings.TrimSpace(sigHeader)
	if !strings.HasPrefix(sigHeader, "sha256=") {
		return errors.New("missing or malformed X-Paprika-Signature-256 header")
	}
	providedHex := strings.TrimPrefix(sigHeader, "sha256=")
	providedBytes, err := hex.DecodeString(providedHex)
	if err != nil || len(providedBytes) != sha256.Size {
		return errors.New("malformed X-Paprika-Signature-256 digest")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(tsHeader))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	expected := mac.Sum(nil)
	if !hmac.Equal(providedBytes, expected) {
		return errors.New("invalid webhook signature")
	}
	return nil
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var fromMs, toMs int64
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			fromMs = t.UnixMilli()
		}
	}
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			toMs = t.UnixMilli()
		}
	}
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 1000 {
			limit = parsed
		}
	}
	events := s.events.list(
		strings.TrimSpace(q.Get("dashboardId")),
		strings.TrimSpace(q.Get("category")),
		strings.TrimSpace(q.Get("severity")),
		fromMs,
		toMs,
		limit,
	)
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) putEvent(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validEventIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	var input eventInput
	if err := decodeBody(w, r, &input, maxEventIngestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid event payload")
		return
	}
	input.ID = id
	normalized, err := normalizeEventInput(&input, id, "manual", time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.events.upsert([]StoredEvent{normalized}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store event")
		return
	}
	writeJSON(w, http.StatusOK, normalized)
}

func (s *Server) deleteEvent(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validEventIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	removed, err := s.events.remove(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete event")
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ingestEventsWebhook accepts HMAC-SHA256 signed event pushes from CI/CD pipelines,
// GitHub Actions, Alertmanager, and incident tooling using the shared secret in
// PAPRIKA_EVENTS_WEBHOOK_SECRET.
func (s *Server) ingestEventsWebhook(w http.ResponseWriter, r *http.Request) {
	if s.eventsWebhookSecret == "" && !s.insecureDev {
		writeError(w, http.StatusServiceUnavailable, "events webhook ingestion is not configured")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEventIngestBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "webhook payload exceeds 32 KiB limit")
		return
	}
	if s.eventsWebhookSecret != "" {
		if verifyErr := verifyWebhookSignature(
			s.eventsWebhookSecret,
			r.Header.Get(eventTimestampHeader),
			r.Header.Get(eventSignatureHeader),
			body,
			time.Now(),
		); verifyErr != nil {
			writeError(w, http.StatusUnauthorized, verifyErr.Error())
			return
		}
	}

	inputs, err := decodeWebhookEventInputs(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	stored, err := buildIngestedEvents(inputs, strings.TrimSpace(r.Header.Get(eventDeliveryIDHeader)), time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.events.upsert(stored); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store ingested events")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ingested": len(stored),
		"events":   stored,
	})
}

func decodeWebhookEventInputs(body []byte) ([]eventInput, error) {
	raw := bytes.TrimSpace(body)
	if len(raw) == 0 {
		return nil, errors.New("empty event payload")
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, errors.New("webhook body must be a JSON object")
	}
	if _, isBatch := probe["events"]; isBatch {
		return decodeWebhookEventBatch(raw)
	}
	var single eventInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&single); err != nil {
		return nil, errors.New("invalid event payload")
	}
	return []eventInput{single}, nil
}

func decodeWebhookEventBatch(raw []byte) ([]eventInput, error) {
	var batch eventBatchInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&batch); err != nil {
		return nil, errors.New("invalid event batch payload")
	}
	if len(batch.Events) == 0 {
		return nil, errors.New("events array must contain at least one event")
	}
	if len(batch.Events) > maxEventBatchSize {
		return nil, fmt.Errorf("at most %d events may be pushed per request", maxEventBatchSize)
	}
	return batch.Events, nil
}

func buildIngestedEvents(inputs []eventInput, deliveryID string, now time.Time) ([]StoredEvent, error) {
	validDelivery := deliveryID != "" && validEventIDPattern.MatchString(deliveryID)
	stored := make([]StoredEvent, 0, len(inputs))
	for i := range inputs {
		fallbackID := webhookDeliveryEventID(deliveryID, validDelivery, i, len(inputs))
		ev, err := normalizeEventInput(&inputs[i], fallbackID, "webhook", now)
		if err != nil {
			return nil, fmt.Errorf("event[%d]: %w", i, err)
		}
		stored = append(stored, ev)
	}
	return stored, nil
}

func webhookDeliveryEventID(deliveryID string, valid bool, index, count int) string {
	if !valid {
		return ""
	}
	if count == 1 {
		return deliveryID
	}
	if len(deliveryID) <= 74 {
		return fmt.Sprintf("%s-%d", deliveryID, index)
	}
	return ""
}
