package insights

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *Server) listProviderConfigs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"providers": s.providers.configs()})
}

func (s *Server) putProviderConfig(w http.ResponseWriter, r *http.Request) {
	if s.isSharedProviderID(r.PathValue("id")) {
		writeError(w, 409, "shared observability providers are managed in Observability")
		return
	}
	var config ProviderConfig
	if decodeBody(w, r, &config, maxProviderConfigBytes) != nil || config.ID != r.PathValue("id") {
		writeError(w, 400, "invalid provider configuration or mismatched id")
		return
	}
	if existing, ok := s.providers.get(config.ID); ok && !existing.public.Managed {
		providerStoreError(w, errProvisioned)
		return
	}
	// Validate before persistence so operator-facing configuration errors are 400.
	entry, err := makeProviderEntry(&config, true)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	entry.client.client.CloseIdleConnections()
	s.putProviderConfigLocked(&config, r.Header.Get("If-Match"), r.Header.Get("If-None-Match")).replay(w)
}

// putProviderConfigLocked stores a provider under the mutation lock and returns the
// response unwritten, so the write happens after the lock is released.
func (s *Server) putProviderConfigLocked(config *ProviderConfig, ifMatch, ifNoneMatch string) *bufferedResponse {
	out := &bufferedResponse{}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if s.providerTypeInUse(config) {
		writeError(out, 409, "provider is used by saved queries; remove those queries before changing its type")
		return out
	}
	view, err := s.providers.put(config, ifMatch, ifNoneMatch)
	s.forgetResults(config.ID)
	if err != nil {
		providerStoreError(out, err)
		return out
	}
	out.Header().Set("ETag", view.ETag)
	writeJSON(out, 200, view)
	return out
}

func (s *Server) deleteProviderConfig(w http.ResponseWriter, r *http.Request) {
	if s.isSharedProviderID(r.PathValue("id")) {
		writeError(w, 409, "shared observability providers are managed in Observability")
		return
	}
	s.deleteProviderConfigLocked(r.PathValue("id"), r.Header.Get("If-Match")).replay(w)
}

// deleteProviderConfigLocked deletes a provider under the mutation lock and returns
// the response unwritten, so the write happens after the lock is released.
func (s *Server) deleteProviderConfigLocked(id, ifMatch string) *bufferedResponse {
	out := &bufferedResponse{}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if s.savedQueries.usesProvider(id) {
		writeError(out, 409, "provider is used by saved queries; remove those queries before deleting it")
		return out
	}
	s.forgetResults(id)
	if err := s.providers.remove(id, ifMatch); err != nil {
		providerStoreError(out, err)
		return out
	}
	out.WriteHeader(http.StatusNoContent)
	return out
}

func providerStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errProvisioned):
		writeError(w, 409, err.Error())
	case errors.Is(err, ErrConflict):
		writeError(w, 412, "provider changed; reload its configuration before saving")
	case errors.Is(err, ErrNotFound):
		writeError(w, 404, "provider not found")
	case errors.Is(err, ErrCapacity):
		writeError(w, 507, "at most 32 providers may be configured")
	default:
		writeError(w, 500, "provider storage operation failed")
	}
}

func (s *Server) providerOperation(w http.ResponseWriter, r *http.Request) (provider *providerClient, release func()) {
	return s.acquireProviderSlot(w, r, s.resolveProvider)
}

func (s *Server) providerMetadataOperation(w http.ResponseWriter, r *http.Request) (provider *providerClient, release func()) {
	return s.acquireProviderSlot(w, r, s.resolveMetadataProvider)
}

func (s *Server) acquireProviderSlot(
	w http.ResponseWriter,
	r *http.Request,
	resolve func(*http.Request, string) (*providerClient, error),
) (provider *providerClient, release func()) {
	p, err := resolve(r, r.PathValue("id"))
	if err != nil {
		writeProviderError(w, err)
		return nil, nil
	}
	select {
	case s.queries <- struct{}{}:
		return p, func() { <-s.queries }
	default:
		w.Header().Set("Retry-After", strconv.Itoa(s.queryHold.Seconds(len(s.queryWaiting), cap(s.queries))))
		writeError(w, 429, "too many active provider requests; retry shortly")
		return nil, nil
	}
}

func (s *Server) testProvider(w http.ResponseWriter, r *http.Request) {
	p, done := s.providerOperation(w, r)
	if p == nil {
		return
	}
	defer done()
	started := time.Now()
	if err := p.testConnection(r.Context()); err != nil {
		if p.remote != nil {
			writeProviderError(w, err)
		} else {
			writeError(w, 502, "provider connection failed; check its URL and credentials")
		}
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "durationMs": time.Since(started).Milliseconds(), "message": "Connected"})
}

func (s *Server) providerMetadata(w http.ResponseWriter, r *http.Request) {
	p, done := s.providerMetadataOperation(w, r)
	if p == nil {
		return
	}
	defer done()
	params := r.URL.Query()
	query, err := metadataQueryOf(params)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	result, err := p.metadata(r.Context(), &query)
	if err != nil {
		var remoteErr *observeError
		if errors.As(err, &remoteErr) {
			writeProviderError(w, err)
		} else if errors.Is(err, errUpstream) {
			writeError(w, 502, "provider metadata is unavailable")
		} else {
			writeError(w, 400, err.Error())
		}
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) isSharedProviderID(id string) bool {
	return s.observe != nil && strings.HasPrefix(id, observeProviderPrefix)
}

func (s *Server) providerTypeInUse(config *ProviderConfig) bool {
	existing, ok := s.providers.get(config.ID)
	return ok && existing.public.Type != config.Type && s.savedQueries.usesProvider(config.ID)
}

// metadataQueryOf reads a metadata lookup from its query string. start and end are Unix seconds and must be given
// together; a selector is a series selector template.
func metadataQueryOf(params url.Values) (metadataQuery, error) {
	query := metadataQuery{Kind: params.Get("kind"), Label: params.Get("label"), Metric: params.Get("metric"), Selector: params.Get("selector")}
	rawStart, rawEnd := params.Get("start"), params.Get("end")
	if (rawStart == "") != (rawEnd == "") {
		return metadataQuery{}, errors.New("metadata start and end must be given together")
	}
	if rawStart == "" {
		return query, nil
	}
	start, startErr := strconv.ParseInt(rawStart, 10, 64)
	end, endErr := strconv.ParseInt(rawEnd, 10, 64)
	if startErr != nil || endErr != nil {
		return metadataQuery{}, errors.New("metadata start and end must be whole seconds")
	}
	query.Start, query.End = start, end
	return query, nil
}
