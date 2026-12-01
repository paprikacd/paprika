package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake server implements the dashboard and saved-query routes of the Insights API with the rules the real
// server applies: a strict ETag of the stored bytes, If-Match and If-None-Match preconditions, the ownership
// decision table of internal/insights/ownership_request.go, and the same error messages. It is a test double, so
// it does not validate documents.

const (
	fakeHeaderManagedBy     = "Paprika-Managed-By"
	fakeHeaderManagedSource = "Paprika-Managed-Source"
	fakeHeaderManagedAdopt  = "Paprika-Managed-Adopt"
	fakeHeaderManagedAt     = "Paprika-Managed-At"
	fakeMaxManagedSource    = 200
)

// fakeOwnership is the record the server keeps beside a managed thing.
type fakeOwnership struct {
	Manager   string `json:"manager"`
	Source    string `json:"source"`
	AppliedAt string `json:"appliedAt"`
}

// fakeRecord is one request the fake server received.
type fakeRecord struct {
	Method string
	Path   string
	Header http.Header
}

// fakeStore holds the documents of one collection.
type fakeStore struct {
	thing          string // "dashboard" or "saved query", for the ownership messages
	notFound       string
	conflict       string
	requireIfMatch bool // a delete needs If-Match (428 without it)
	docs           map[string][]byte
	owners         map[string]fakeOwnership
}

type fakeServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	stores   map[string]*fakeStore
	requests []fakeRecord
}

// newFakeServer starts the fake server and closes it when the test ends.
func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{
		stores: map[string]*fakeStore{
			"dashboards": {
				thing:    "dashboard",
				notFound: "dashboard not found",
				conflict: "dashboard changed since it was loaded; reload before saving",
				docs:     map[string][]byte{},
				owners:   map[string]fakeOwnership{},
			},
			"saved-queries": {
				thing:          "saved query",
				notFound:       "saved query not found",
				conflict:       "saved query changed; reload it before saving or deleting",
				requireIfMatch: true,
				docs:           map[string][]byte{},
				owners:         map[string]fakeOwnership{},
			},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/insights/{kind}/{id}", f.route(f.get))
	mux.HandleFunc("PUT /api/insights/{kind}/{id}", f.route(f.put))
	mux.HandleFunc("DELETE /api/insights/{kind}/{id}", f.route(f.delete))
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// URL is the endpoint the provider is configured with.
func (f *fakeServer) URL() string { return f.srv.URL }

// recorded returns a copy of every request received, in order.
func (f *fakeServer) recorded() []fakeRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRecord(nil), f.requests...)
}

// setDocument stores a document directly, as an outside edit would.
func (f *fakeServer) setDocument(kind, id, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stores[kind].docs[id] = []byte(strings.TrimSpace(body))
}

// removeDocument deletes a document directly, as an outside delete would.
func (f *fakeServer) removeDocument(kind, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.stores[kind].docs, id)
	delete(f.stores[kind].owners, id)
}

// releaseOwner drops the ownership record directly, as a release outside Terraform would. The document stays.
func (f *fakeServer) releaseOwner(kind, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.stores[kind].owners, id)
}

// setOwner records an ownership record directly.
func (f *fakeServer) setOwner(kind, id string, owner fakeOwnership) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stores[kind].owners[id] = owner
}

// document returns the stored bytes of a document, or nil.
func (f *fakeServer) document(kind, id string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stores[kind].docs[id]
}

// route records the request, then dispatches it to the store its path names.
func (f *fakeServer) route(handle func(http.ResponseWriter, *http.Request, *fakeStore, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, fakeRecord{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone()})
		f.mu.Unlock()
		st, ok := f.stores[r.PathValue("kind")]
		if !ok {
			fakeError(w, http.StatusNotFound, "no such route")
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		handle(w, r, st, r.PathValue("id"))
	}
}

func (f *fakeServer) get(w http.ResponseWriter, _ *http.Request, st *fakeStore, id string) {
	body, ok := st.docs[id]
	if !ok {
		fakeError(w, http.StatusNotFound, st.notFound)
		return
	}
	w.Header().Set("ETag", fakeETag(body))
	if owner, owned := st.owners[id]; owned {
		setFakeManagedHeaders(w, owner)
	}
	fakeJSON(w, http.StatusOK, json.RawMessage(body))
}

func (f *fakeServer) put(w http.ResponseWriter, r *http.Request, st *fakeStore, id string) {
	managed, err := fakeManagedRequest(r.Header)
	if err != nil {
		fakeError(w, http.StatusBadRequest, err.Error())
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil || !json.Valid(raw) {
		fakeError(w, http.StatusBadRequest, "invalid dashboard document")
		return
	}
	raw = bytes.TrimSpace(raw)
	current, exists := st.docs[id]
	owner, owned := st.owners[id]
	record, message := fakeDecideOwnership(st.thing, owner, owned, exists, managed, time.Now())
	if message != "" {
		fakeOwnershipRefusal(w, message, owner, owned)
		return
	}
	if fakePreconditions(current, exists, r.Header.Get("If-Match"), r.Header.Get("If-None-Match")) != nil {
		fakeError(w, http.StatusPreconditionFailed, st.conflict)
		return
	}
	st.docs[id] = raw
	if record != nil {
		st.owners[id] = *record
		setFakeManagedHeaders(w, *record)
	} else {
		delete(st.owners, id)
	}
	w.Header().Set("ETag", fakeETag(raw))
	fakeJSON(w, http.StatusOK, json.RawMessage(raw))
}

func (f *fakeServer) delete(w http.ResponseWriter, r *http.Request, st *fakeStore, id string) {
	managed, err := fakeManagedRequest(r.Header)
	if err != nil {
		fakeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if st.requireIfMatch && r.Header.Get("If-Match") == "" {
		fakeError(w, http.StatusPreconditionRequired, "If-Match is required to delete a saved query")
		return
	}
	current, exists := st.docs[id]
	if st.requireIfMatch && !exists {
		fakeError(w, http.StatusNotFound, st.notFound)
		return
	}
	owner, owned := st.owners[id]
	if _, message := fakeDecideOwnership(st.thing, owner, owned, exists, managed, time.Now()); message != "" {
		fakeOwnershipRefusal(w, message, owner, owned)
		return
	}
	if !exists {
		fakeError(w, http.StatusNotFound, st.notFound)
		return
	}
	if fakePreconditions(current, true, r.Header.Get("If-Match"), "") != nil {
		fakeError(w, http.StatusPreconditionFailed, st.conflict)
		return
	}
	delete(st.docs, id)
	delete(st.owners, id)
	w.WriteHeader(http.StatusNoContent)
}

// fakePreconditions is the store's rule: a write names the stored version it replaces, with the strict ETag.
func fakePreconditions(previous []byte, exists bool, ifMatch, ifNoneMatch string) error {
	if ifMatch != "" && (!exists || (ifMatch != "*" && ifMatch != fakeETag(previous))) {
		return errors.New("conflict")
	}
	if ifNoneMatch != "" && exists && (ifNoneMatch == "*" || ifNoneMatch == fakeETag(previous)) {
		return errors.New("conflict")
	}
	return nil
}

func fakeETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func fakeError(w http.ResponseWriter, status int, message string) {
	fakeJSON(w, status, map[string]string{"error": message})
}

func fakeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fakeOwnershipRefusal is the 409 the server answers an ownership refusal with.
func fakeOwnershipRefusal(w http.ResponseWriter, message string, owner fakeOwnership, owned bool) {
	body := map[string]any{"error": message}
	if owned {
		body["managed"] = owner
	}
	fakeJSON(w, http.StatusConflict, body)
}

func setFakeManagedHeaders(w http.ResponseWriter, owner fakeOwnership) {
	w.Header().Set(fakeHeaderManagedBy, owner.Manager)
	w.Header().Set(fakeHeaderManagedSource, owner.Source)
	w.Header().Set(fakeHeaderManagedAt, owner.AppliedAt)
}

type fakeManagedReq struct {
	Manager, Source string
	Adopt           bool
	Present         bool
}

// fakeManagedRequest reads the three ownership headers as the server does.
func fakeManagedRequest(h http.Header) (fakeManagedReq, error) {
	managers, sources, adopts := h.Values(fakeHeaderManagedBy), h.Values(fakeHeaderManagedSource), h.Values(fakeHeaderManagedAdopt)
	if len(managers) == 0 {
		if len(sources) > 0 || len(adopts) > 0 {
			return fakeManagedReq{}, fmt.Errorf("%s and %s need %s", fakeHeaderManagedSource, fakeHeaderManagedAdopt, fakeHeaderManagedBy)
		}
		return fakeManagedReq{}, nil
	}
	switch managers[0] {
	case "terraform", "cli", "mcp":
	default:
		return fakeManagedReq{}, fmt.Errorf("%s must be terraform, cli or mcp", fakeHeaderManagedBy)
	}
	if len(sources) == 0 {
		return fakeManagedReq{}, fmt.Errorf("%s is required with %s", fakeHeaderManagedSource, fakeHeaderManagedBy)
	}
	source := sources[0]
	if source == "" || len(source) > fakeMaxManagedSource {
		return fakeManagedReq{}, fmt.Errorf("%s must be 1 to %d characters", fakeHeaderManagedSource, fakeMaxManagedSource)
	}
	for i := range len(source) {
		if c := source[i]; c < 0x20 || c > 0x7E {
			return fakeManagedReq{}, fmt.Errorf("%s must be printable ASCII", fakeHeaderManagedSource)
		}
	}
	req := fakeManagedReq{Manager: managers[0], Source: source, Present: true}
	if len(adopts) > 0 {
		if adopts[0] != "true" {
			return fakeManagedReq{}, fmt.Errorf("%s must be true when sent", fakeHeaderManagedAdopt)
		}
		req.Adopt = true
	}
	return req, nil
}

// fakeDecideOwnership is the decision table of internal/insights/ownership_request.go, with its messages.
func fakeDecideOwnership(thing string, current fakeOwnership, managed, exists bool, req fakeManagedReq, now time.Time) (*fakeOwnership, string) {
	if !managed || !exists {
		if !req.Present {
			return nil, ""
		}
		if exists && !req.Adopt {
			return nil, fmt.Sprintf("this %s exists and is not managed; adopt it to take it over", thing)
		}
		stored := fakeNewOwnership(req, now)
		return &stored, ""
	}
	if !req.Present {
		return nil, fmt.Sprintf("this %s is managed by %s from %s; change it there, or release it first", thing, current.Manager, current.Source)
	}
	sameOwner := req.Manager == current.Manager && req.Source == current.Source
	if !sameOwner && !req.Adopt {
		return nil, fmt.Sprintf("this %s is managed by %s from %s; adopt it to take it over", thing, current.Manager, current.Source)
	}
	stored := fakeNewOwnership(req, now)
	return &stored, ""
}

func fakeNewOwnership(req fakeManagedReq, now time.Time) fakeOwnership {
	return fakeOwnership{Manager: req.Manager, Source: req.Source, AppliedAt: now.UTC().Format(time.RFC3339)}
}
