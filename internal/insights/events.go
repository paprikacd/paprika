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

func openEventStore(dataDir string) (*eventStore, error) {
	dir := filepath.Join(dataDir, "events")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create event store: %w", err)
	}
	path := filepath.Join(dir, "events.json")
	s := &eventStore{
		dir:    dir,
		path:   path,
		events: make(map[string]StoredEvent),
	}
	raw, err := os.ReadFile(path) //nolint:gosec // Path is constructed from trusted operator dataDir + fixed filename.
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("read event store: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return s, nil
	}
	var list []StoredEvent
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parse event store: %w", err)
	}
	for _, ev := range list {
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
	for _, ev := range s.events {
		if dashboardID != "" && ev.DashboardID != "" && ev.DashboardID != dashboardID {
			continue
		}
		if category != "" && ev.Category != category {
			continue
		}
		if severity != "" && ev.Severity != severity {
			continue
		}
		if fromMs > 0 || toMs > 0 {
			ts, err := time.Parse(time.RFC3339Nano, ev.Timestamp)
			if err != nil {
				continue
			}
			startMs := ts.UnixMilli()
			endMs := startMs
			if ev.EndTimestamp != "" {
				if parsedEnd, endErr := time.Parse(time.RFC3339Nano, ev.EndTimestamp); endErr == nil {
					endMs = parsedEnd.UnixMilli()
				}
			}
			if fromMs > 0 && endMs < fromMs {
				continue
			}
			if toMs > 0 && startMs > toMs {
				continue
			}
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

func (s *eventStore) upsert(items []StoredEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range items {
		s.events[ev.ID] = ev
	}
	if len(s.events) > maxStoredEvents {
		all := make([]StoredEvent, 0, len(s.events))
		for _, ev := range s.events {
			all = append(all, ev)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Timestamp > all[j].Timestamp })
		trimmed := make(map[string]StoredEvent, maxStoredEvents)
		for _, ev := range all[:maxStoredEvents] {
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
	for _, ev := range s.events {
		all = append(all, ev)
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
	tmp, err := os.CreateTemp(s.dir, "events-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp event file: %w", err)
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("chmod temp event file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write temp event file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp event file: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("commit event store: %w", err)
	}
	return nil
}

func normalizeEventInput(in eventInput, fallbackID, defaultSource string, now time.Time) (StoredEvent, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return StoredEvent{}, errors.New("event title is required")
	}
	if len(title) > 100 {
		return StoredEvent{}, errors.New("event title must be 100 characters or fewer")
	}
	desc := strings.TrimSpace(in.Description)
	if len(desc) > 500 {
		return StoredEvent{}, errors.New("event description must be 500 characters or fewer")
	}
	category := strings.TrimSpace(strings.ToLower(in.Category))
	if category == "" {
		category = "deployment"
	}
	switch category {
	case "deployment", "release", "incident", "alert", "maintenance", "annotation":
	default:
		return StoredEvent{}, fmt.Errorf("unsupported event category %q", in.Category)
	}
	severity := strings.TrimSpace(strings.ToLower(in.Severity))
	if severity == "" {
		if category == "incident" {
			severity = "critical"
		} else if category == "alert" {
			severity = "warning"
		} else {
			severity = "info"
		}
	}
	switch severity {
	case "info", "warning", "critical":
	default:
		return StoredEvent{}, fmt.Errorf("unsupported event severity %q", in.Severity)
	}
	source := strings.TrimSpace(strings.ToLower(in.Source))
	if source == "" {
		source = defaultSource
	}
	switch source {
	case "manual", "alert", "deploy", "system", "webhook":
	default:
		return StoredEvent{}, fmt.Errorf("unsupported event source %q", in.Source)
	}

	var startTime time.Time
	if strings.TrimSpace(in.Timestamp) == "" {
		startTime = now.UTC()
	} else {
		parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.Timestamp))
		if err != nil {
			return StoredEvent{}, errors.New("timestamp must be a valid RFC3339 date-time")
		}
		startTime = parsed.UTC()
	}

	var endISO string
	if strings.TrimSpace(in.EndTimestamp) != "" {
		parsedEnd, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.EndTimestamp))
		if err != nil {
			return StoredEvent{}, errors.New("endTimestamp must be a valid RFC3339 date-time")
		}
		if parsedEnd.Before(startTime) {
			return StoredEvent{}, errors.New("endTimestamp must not precede timestamp")
		}
		if parsedEnd.After(startTime) {
			endISO = parsedEnd.UTC().Format(time.RFC3339)
		}
	}

	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = strings.TrimSpace(fallbackID)
	}
	if id == "" {
		id = fmt.Sprintf("evt-%d-%s", now.UTC().UnixMilli(), strings.ToLower(randHex(4)))
	}
	if !validEventIDPattern.MatchString(id) {
		return StoredEvent{}, errors.New("event id must be 1-80 letters, digits, dots, hyphens, or underscores")
	}

	service := strings.TrimSpace(in.Service)
	if len(service) > 80 {
		return StoredEvent{}, errors.New("service must be 80 characters or fewer")
	}
	dashboardID := strings.TrimSpace(in.DashboardID)
	if len(dashboardID) > 80 {
		return StoredEvent{}, errors.New("dashboardId must be 80 characters or fewer")
	}
	author := strings.TrimSpace(in.Author)
	if len(author) > 120 {
		return StoredEvent{}, errors.New("author must be 120 characters or fewer")
	}

	seenTags := make(map[string]struct{}, len(in.Tags))
	tags := make([]string, 0, len(in.Tags))
	for _, rawTag := range in.Tags {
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

	return StoredEvent{
		ID:           id,
		Title:        title,
		Description:  desc,
		Category:     category,
		Severity:     severity,
		Timestamp:    startTime.Format(time.RFC3339),
		EndTimestamp: endISO,
		Tags:         tags,
		DashboardID:  dashboardID,
		Service:      service,
		Author:       author,
		Source:       source,
		CreatedAt:    now.UTC().Format(time.RFC3339),
	}, nil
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
	normalized, err := normalizeEventInput(input, id, "manual", time.Now())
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

	raw := bytes.TrimSpace(body)
	if len(raw) == 0 {
		writeError(w, http.StatusBadRequest, "empty event payload")
		return
	}

	var inputs []eventInput
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		writeError(w, http.StatusBadRequest, "webhook body must be a JSON object")
		return
	}
	if _, isBatch := probe["events"]; isBatch {
		var batch eventBatchInput
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&batch); err != nil {
			writeError(w, http.StatusBadRequest, "invalid event batch payload")
			return
		}
		if len(batch.Events) == 0 {
			writeError(w, http.StatusBadRequest, "events array must contain at least one event")
			return
		}
		if len(batch.Events) > maxEventBatchSize {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d events may be pushed per request", maxEventBatchSize))
			return
		}
		inputs = batch.Events
	} else {
		var single eventInput
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&single); err != nil {
			writeError(w, http.StatusBadRequest, "invalid event payload")
			return
		}
		inputs = []eventInput{single}
	}

	deliveryID := strings.TrimSpace(r.Header.Get(eventDeliveryIDHeader))
	now := time.Now().UTC()
	stored := make([]StoredEvent, 0, len(inputs))
	for i, item := range inputs {
		fallbackID := ""
		if deliveryID != "" && validEventIDPattern.MatchString(deliveryID) {
			if len(inputs) == 1 {
				fallbackID = deliveryID
			} else if len(deliveryID) <= 74 {
				fallbackID = fmt.Sprintf("%s-%d", deliveryID, i)
			}
		}
		ev, err := normalizeEventInput(item, fallbackID, "webhook", now)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("event[%d]: %s", i, err.Error()))
			return
		}
		stored = append(stored, ev)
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
