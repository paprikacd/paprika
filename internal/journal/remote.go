package journal

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// InternalIngestPrefix is where the API server's internal listener mounts
	// execution journal ingest routes.
	InternalIngestPrefix = "/internal/journal/"

	// InternalIngestEventsPath accepts authenticated POSTs of EventRecord JSON
	// payloads from split-mode controller pods.
	InternalIngestEventsPath = InternalIngestPrefix + "events"

	// InternalIngestTokenHeader is the bearer token header shared by the
	// split-mode controller and API server journal owner.
	InternalIngestTokenHeader = "Authorization"

	maxIngestBodyBytes     = 1 << 20 // 1 MiB
	maxIngestResponseBytes = 2 << 20 // 2 MiB
	defaultIngestTimeout   = 5 * time.Second
)

var defaultRemoteRetryDelays = []time.Duration{
	50 * time.Millisecond,
	150 * time.Millisecond,
}

// internalHandler serves authenticated execution journal ingest routes on the
// API server's cluster-internal listener (never mounted on public Ingress or
// HTTPRoute ports).
type internalHandler struct {
	store *Store
	token string
}

// NewInternalHandler serves authenticated execution journal ingest routes for
// a single-writer Store. An empty token refuses every request fail-closed.
func NewInternalHandler(store *Store, token string) http.Handler {
	h := &internalHandler{
		store: store,
		token: strings.TrimSpace(token),
	}
	mux := http.NewServeMux()
	mux.HandleFunc(InternalIngestEventsPath, h.handleIngestEvent)
	return mux
}

func (h *internalHandler) handleIngestEvent(w http.ResponseWriter, r *http.Request) {
	if !authorizeIngest(w, r, h.token) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.store == nil {
		http.Error(w, "execution journal store is not configured", http.StatusServiceUnavailable)
		return
	}

	rec, status, msg := decodeIngestEvent(w, r)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}

	recorded, err := h.persistRecord(r.Context(), &rec)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	writeIngestJSON(w, http.StatusOK, recorded)
}

func (h *internalHandler) persistRecord(ctx context.Context, rec *EventRecord) (EventRecord, error) {
	if rec.Category == CategoryPipelineRun {
		return h.store.RecordPipelineRun(ctx, rec)
	}
	return h.store.Record(rec)
}

func authorizeIngest(w http.ResponseWriter, r *http.Request, token string) bool {
	if token == "" {
		http.Error(w, "internal journal ingest is not configured", http.StatusServiceUnavailable)
		return false
	}
	raw := r.Header.Get(InternalIngestTokenHeader)
	presented, ok := strings.CutPrefix(raw, "Bearer ")
	if !ok {
		http.Error(w, "internal credential refused", http.StatusUnauthorized)
		return false
	}
	presented = strings.TrimSpace(presented)
	if subtle.ConstantTimeCompare([]byte(presented), []byte(token)) != 1 {
		http.Error(w, "internal credential refused", http.StatusUnauthorized)
		return false
	}
	return true
}

func decodeIngestEvent(w http.ResponseWriter, r *http.Request) (rec EventRecord, status int, msg string) {
	limited := http.MaxBytesReader(w, r.Body, maxIngestBodyBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(&rec); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return EventRecord{}, http.StatusRequestEntityTooLarge, "journal event payload too large"
		}
		return EventRecord{}, http.StatusBadRequest, "invalid journal event payload"
	}
	var trailing struct{}
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return EventRecord{}, http.StatusBadRequest, "unexpected trailing data in journal event payload"
	}
	return rec, 0, ""
}

func writeIngestError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrInvalidRecord) {
		http.Error(w, SanitizeText(err.Error()), http.StatusBadRequest)
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		http.Error(w, "journal ingest canceled", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "failed to persist journal event", http.StatusInternalServerError)
}

func writeIngestJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		return
	}
}

// RemoteRecorderOption configures a RemoteRecorder.
type RemoteRecorderOption func(*RemoteRecorder)

// WithHTTPClient overrides the HTTP client used by RemoteRecorder (for custom
// transports, TLS, or in-memory unit tests).
func WithHTTPClient(client *http.Client) RemoteRecorderOption {
	return func(r *RemoteRecorder) {
		if client != nil {
			r.client = client
		}
	}
}

// WithRetryDelays overrides the inter-attempt retry backoffs used on transient
// transport or 5xx errors.
func WithRetryDelays(delays []time.Duration) RemoteRecorderOption {
	return func(r *RemoteRecorder) {
		r.retryDelays = append([]time.Duration(nil), delays...)
	}
}

// RemoteRecorder forwards execution journal records from a split-mode
// controller-manager pod to the single-writer API server's internal ingest
// listener over authenticated HTTP.
type RemoteRecorder struct {
	endpoint    string
	token       string
	client      *http.Client
	retryDelays []time.Duration
}

// NewRemoteRecorder constructs an authenticated RemoteRecorder pointed at the
// API server's internal listener base URL (for example
// http://paprika-api-server.paprika-system.svc.cluster.local:8082).
func NewRemoteRecorder(baseURL, token string, opts ...RemoteRecorderOption) (*RemoteRecorder, error) {
	endpoint, err := buildIngestEndpoint(baseURL)
	if err != nil {
		return nil, err
	}
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return nil, errors.New("execution journal remote recorder requires a non-empty bearer token")
	}

	rec := &RemoteRecorder{
		endpoint: endpoint,
		token:    trimmedToken,
		client: &http.Client{
			Timeout: defaultIngestTimeout,
			Transport: &http.Transport{
				MaxIdleConns:        16,
				MaxIdleConnsPerHost: 8,
				IdleConnTimeout:     90 * time.Second,
			},
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// Internal bearer credentials must never follow redirects.
				return http.ErrUseLastResponse
			},
		},
		retryDelays: append([]time.Duration(nil), defaultRemoteRetryDelays...),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(rec)
		}
	}
	return rec, nil
}

func buildIngestEndpoint(rawBaseURL string) (string, error) {
	trimmed := strings.TrimSpace(rawBaseURL)
	if trimmed == "" {
		return "", errors.New("execution journal URL is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("parse execution journal URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("execution journal URL must use http or https scheme, got %q", parsed.Scheme)
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return "", errors.New("execution journal URL requires a host")
	}
	if parsed.User != nil {
		return "", errors.New("execution journal URL must not embed userinfo credentials")
	}
	base := strings.TrimSuffix(trimmed, "/")
	if strings.HasSuffix(base, InternalIngestEventsPath) {
		return base, nil
	}
	return base + InternalIngestEventsPath, nil
}

// Record sends one EventRecord to the single-writer execution journal owner.
func (r *RemoteRecorder) Record(ctx context.Context, in *EventRecord) (EventRecord, error) {
	if err := validateBaseRecord(in); err != nil {
		return EventRecord{}, err
	}
	return r.postEvent(ctx, in)
}

// RecordPipelineRun atomically records one CategoryPipelineRun event on the
// single-writer execution journal owner, relying on server-side RunNumber
// assignment and EventID deduplication so retries remain strictly idempotent.
func (r *RemoteRecorder) RecordPipelineRun(ctx context.Context, in *EventRecord) (EventRecord, error) {
	if err := validatePipelineRunRecord(in); err != nil {
		return EventRecord{}, err
	}
	return r.postEvent(ctx, in)
}

func (r *RemoteRecorder) postEvent(ctx context.Context, in *EventRecord) (EventRecord, error) {
	if ctx == nil {
		return EventRecord{}, errors.New("journal ingest requires a non-nil context")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return EventRecord{}, fmt.Errorf("encode journal event: %w", err)
	}

	var lastErr error
	attempts := 1 + len(r.retryDelays)
	for attempt := 0; attempt < attempts; attempt++ {
		recorded, retryable, reqErr := r.doAttempt(ctx, body)
		if reqErr == nil {
			return recorded, nil
		}
		lastErr = reqErr
		if !retryable || attempt == attempts-1 {
			return EventRecord{}, lastErr
		}
		if waitErr := waitRetryDelay(ctx, r.retryDelays[attempt]); waitErr != nil {
			return EventRecord{}, fmt.Errorf("journal ingest retry canceled: %w", waitErr)
		}
	}
	return EventRecord{}, lastErr
}

func (r *RemoteRecorder) doAttempt(ctx context.Context, body []byte) (EventRecord, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(body))
	if err != nil {
		return EventRecord{}, false, fmt.Errorf("build journal ingest request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(InternalIngestTokenHeader, "Bearer "+r.token)

	resp, err := r.client.Do(req)
	if err != nil {
		return EventRecord{}, ctx.Err() == nil, fmt.Errorf("send journal ingest request: %w", err)
	}
	defer closeQuietly(resp.Body)

	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxIngestResponseBytes))
	if err != nil {
		return EventRecord{}, true, fmt.Errorf("read journal ingest response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		retryable := resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout
		snippet := SanitizeText(strings.TrimSpace(string(payload)))
		return EventRecord{}, retryable, fmt.Errorf("journal ingest failed (%s): %s", resp.Status, snippet)
	}

	var recorded EventRecord
	if err := json.Unmarshal(payload, &recorded); err != nil {
		return EventRecord{}, false, fmt.Errorf("decode journal ingest response: %w", err)
	}
	return recorded, false, nil
}

func waitRetryDelay(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("context canceled before retry: %w", err)
		}
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("context canceled during retry backoff: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}
