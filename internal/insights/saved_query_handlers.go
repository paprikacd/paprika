package insights

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	maxSavedQuerySearchRunes  = 256
	maxSavedQuerySummaryRunes = 256
)

// savedQuerySummaryFields are the document fields every saved-query summary keeps.
var savedQuerySummaryFields = []string{"id", "name", "description", "tags", "providerId", "kind", "etag"}

func (s *Server) listSavedQueries(w http.ResponseWriter, r *http.Request) {
	providerID := r.URL.Query().Get("providerId")
	if providerID != "" && !validID.MatchString(providerID) {
		writeError(w, 400, "invalid provider ID")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > maxSavedQuerySearchRunes {
		writeError(w, 400, "q must be at most 256 characters")
		return
	}
	terms := strings.Fields(strings.ToLower(q))
	summary := r.URL.Query().Get("summary") == "true"
	variant := savedQueryListVariant(providerID, terms, summary)
	// A conditional read asks the store's generation first, so an unchanged list is not listed or encoded again. The
	// ownership generation is added, so a record that is set or released moves the tag too.
	currentTag := collectionTag(s.bootTag, s.savedQueries.Generation()+s.ownership.generation(), variant)
	if matchesReadETag(r.Header.Get("If-None-Match"), currentTag) {
		writeNotModified(w, currentTag)
		return
	}
	if cached, ok := s.collectionCache.get(currentTag); ok {
		writePreEncodedCollection(w, currentTag, cached)
		return
	}
	ownershipGeneration := s.ownership.generation()
	documents, generation := s.savedQueries.listVersioned(providerID)
	documents = filterSavedQueriesByTerms(documents, terms)
	if summary {
		documents = summarizeSavedQueries(documents)
	}
	body := collectionBody("queries", documents, s.ownership.all(ownershipSavedQueries))
	tag := collectionTag(s.bootTag, generation+ownershipGeneration, variant)
	s.writeAndCacheCollection(w, tag, body, func() bool {
		return s.savedQueries.Generation() == generation && s.ownership.generation() == ownershipGeneration
	})
}

func filterSavedQueriesByTerms(documents []json.RawMessage, terms []string) []json.RawMessage {
	if len(terms) == 0 {
		return documents
	}
	matched := documents[:0]
	for _, document := range documents {
		if savedQueryMatches(document, terms) {
			matched = append(matched, document)
		}
	}
	return matched
}

// savedQueryListVariant names one listing of the saved-query collection: the provider filter, the shape and
// the search. The search terms are hashed, so arbitrary text never reaches the ETag header and two different
// searches never share a tag.
func savedQueryListVariant(providerID string, terms []string, summary bool) string {
	shape := "full"
	if summary {
		shape = "summary"
	}
	variant := "queries:" + providerID + ":" + shape
	if len(terms) > 0 {
		digest := sha256.Sum256([]byte(strings.Join(terms, "\x00")))
		variant += ":q" + hex.EncodeToString(digest[:12])
	}
	return variant
}

// savedQueryMatches reports whether every term appears, case-insensitively, in at least one
// searchable field of the saved query. Terms must already be lower-cased.
func savedQueryMatches(document json.RawMessage, terms []string) bool {
	var query SavedQuery
	if json.Unmarshal(document, &query) != nil {
		return false
	}
	fields := []string{query.ID, query.Name, query.Description, query.ProviderID, query.Query}
	fields = append(fields, query.Tags...)
	for key, value := range query.Metadata {
		fields = append(fields, key, value)
	}
	for _, parameter := range query.Parameters {
		fields = append(fields, parameter.Name)
	}
	for i := range fields {
		fields[i] = strings.ToLower(fields[i])
	}
	for _, term := range terms {
		if !anyFieldContains(fields, term) {
			return false
		}
	}
	return true
}

func anyFieldContains(fields []string, term string) bool {
	for _, field := range fields {
		if strings.Contains(field, term) {
			return true
		}
	}
	return false
}

// summarizeSavedQueries keeps the discovery fields and bounds the query text. Parameter names are listed
// so that a caller can search and fill parameters without fetching each document.
func summarizeSavedQueries(documents []json.RawMessage) []json.RawMessage {
	summaries := make([]json.RawMessage, 0, len(documents))
	for _, document := range documents {
		var source map[string]json.RawMessage
		var query SavedQuery
		if json.Unmarshal(document, &source) != nil || json.Unmarshal(document, &query) != nil {
			continue
		}
		summary := make(map[string]json.RawMessage, len(savedQuerySummaryFields)+3)
		for _, field := range savedQuerySummaryFields {
			if value, ok := source[field]; ok {
				summary[field] = value
			}
		}
		summary["query"], _ = json.Marshal(truncateRunes(query.Query, maxSavedQuerySummaryRunes)) //nolint:errcheck // A string always has a valid JSON encoding.
		if utf8.RuneCountInString(query.Query) > maxSavedQuerySummaryRunes {
			summary["queryTruncated"] = json.RawMessage("true")
		}
		if len(query.Parameters) > 0 {
			parameters := make([]map[string]string, 0, len(query.Parameters))
			for _, parameter := range query.Parameters {
				parameters = append(parameters, map[string]string{"name": parameter.Name})
			}
			summary["parameters"], _ = json.Marshal(parameters) //nolint:errcheck // Plain strings always encode.
		}
		if encoded, err := json.Marshal(summary); err == nil {
			summaries = append(summaries, encoded)
		}
	}
	return summaries
}

func (s *Server) getSavedQuery(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	document, tag, err := s.savedQueries.get(id)
	if err != nil {
		savedQueryStoreError(w, err)
		return
	}
	setDocumentETag(w, tag)
	s.setManagedHeadersFor(w, ownershipSavedQueries, id)
	if matchesReadETag(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, 200, document)
}

func (s *Server) putSavedQuery(w http.ResponseWriter, r *http.Request) {
	managed, err := managedRequestFromHeaders(r.Header)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var document json.RawMessage
	if err = decodeBody(w, r, &document, maxSavedQueryBytes); err != nil {
		writeError(w, 400, "invalid saved query document")
		return
	}
	query, err := validateSavedQuery(r.PathValue("id"), document)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	s.writeSavedQuery(r, &query, document, s.isSharedProviderID(query.ProviderID), managed).replay(w)
}

// writeSavedQuery validates and stores a saved query and returns its response
// unwritten. Its locks are released when it returns, before the caller writes.
func (s *Server) writeSavedQuery(r *http.Request, query *SavedQuery, document json.RawMessage, shared bool, managed managedRequest) *bufferedResponse {
	out := &bufferedResponse{}
	// Local provider validation must remain atomic with deletion/type changes.
	// Shared providers live in the gateway, so authorize them before taking
	// the store lock; slow network requests must not block unrelated writes.
	if !shared {
		s.mutations.Lock()
		defer s.mutations.Unlock()
	}
	provider, err := s.resolveProvider(r, query.ProviderID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(out, 400, "saved query provider does not exist")
		} else {
			writeProviderError(out, err)
		}
		return out
	}
	if providerErr := validateSavedQueryProvider(&provider.public, query); providerErr != nil {
		writeError(out, http.StatusBadRequest, providerErr.Error())
		return out
	}

	if shared {
		s.mutations.Lock()
		defer s.mutations.Unlock()
	}
	record, ok := s.guardSavedQueryWrite(out, query, managed, r)
	if !ok {
		return out
	}
	tag, err := s.savedQueries.put(query.ID, document, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	if err != nil {
		savedQueryStoreError(out, err)
		return out
	}
	if !s.commitOwnership(out, ownershipSavedQueries, query.ID, record) {
		return out
	}
	setDocumentETag(out, tag)
	if record != nil {
		setManagedHeaders(out, *record)
	}
	writeJSON(out, 200, document)
	return out
}

// guardSavedQueryWrite runs the ownership decision and the update checks of a save, under the mutation lock. A refusal
// is written to out. The ownership refusal comes first, so the identity and precondition answers never reveal a
// managed saved query to a write that would have been refused anyway.
func (s *Server) guardSavedQueryWrite(out http.ResponseWriter, query *SavedQuery, managed managedRequest, r *http.Request) (*Ownership, bool) {
	_, _, getErr := s.savedQueries.get(query.ID)
	record, ok := s.checkOwnership(out, ownershipSavedQueries, "saved query", query.ID, getErr == nil, managed)
	if !ok {
		return nil, false
	}
	if updateErr := s.validateSavedQueryUpdate(query, r.Header.Get("If-Match"), r.Header.Get("If-None-Match")); updateErr != nil {
		savedQueryStoreError(out, updateErr)
		return nil, false
	}
	return record, true
}

func (s *Server) deleteSavedQuery(w http.ResponseWriter, r *http.Request) {
	managed, err := managedRequestFromHeaders(r.Header)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if r.Header.Get("If-Match") == "" {
		writeError(w, http.StatusPreconditionRequired, "If-Match is required to delete a saved query")
		return
	}
	s.deleteSavedQueryLocked(r.PathValue("id"), r.Header.Get("If-Match"), managed).replay(w)
}

// deleteSavedQueryLocked deletes under the mutation lock and returns the response
// unwritten, so the write happens after the lock is released. The ownership guard
// runs before the preconditions and the in-use check, and a delete clears the record.
func (s *Server) deleteSavedQueryLocked(id, ifMatch string, managed managedRequest) *bufferedResponse {
	out := &bufferedResponse{}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	previous, _, err := s.savedQueries.get(id)
	if err != nil {
		savedQueryStoreError(out, err)
		return out
	}
	if _, ok := s.checkOwnership(out, ownershipSavedQueries, "saved query", id, true, managed); !ok {
		return out
	}
	if err := preconditions(previous, true, ifMatch, ""); err != nil {
		savedQueryStoreError(out, err)
		return out
	}
	if s.store.usesSavedQuery(id) {
		writeError(out, 409, "saved query is in use by a persisted dashboard; remove its widget, event and tooltip references before deleting")
		return out
	}
	if err := s.savedQueries.remove(id, ifMatch); err != nil {
		savedQueryStoreError(out, err)
		return out
	}
	s.forgetOwnership(ownershipSavedQueries, id)
	out.WriteHeader(http.StatusNoContent)
	return out
}

func savedQueryStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, 404, "saved query not found")
	case errors.Is(err, ErrConflict):
		writeError(w, 412, "saved query changed; reload it before saving or deleting")
	case errors.Is(err, ErrCapacity):
		writeError(w, 507, "at most 256 saved queries may be stored")
	case errors.Is(err, errSavedQueryIdentity), errors.Is(err, errSavedQueryCompatibility):
		writeError(w, 409, err.Error())
	default:
		writeError(w, 500, "saved query storage operation failed")
	}
}

func (s *Server) validateSavedQueryUpdate(query *SavedQuery, ifMatch, ifNoneMatch string) error {
	previous, _, err := s.savedQueries.get(query.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := preconditions(previous, true, ifMatch, ifNoneMatch); err != nil {
		return err
	}
	var old SavedQuery
	if json.Unmarshal(previous, &old) != nil {
		return errors.New("invalid stored saved query")
	}
	if old.ProviderID != query.ProviderID || old.Kind != query.Kind {
		return errSavedQueryIdentity
	}
	return s.store.validateSavedQueryReplacement(&old, query)
}

func validateSavedQueryProvider(provider *Provider, query *SavedQuery) error {
	if !provider.supports(query.Kind) {
		return errors.New("saved query provider does not support this query kind")
	}
	return validateSQLTemplate(provider.Type, query.Query)
}
