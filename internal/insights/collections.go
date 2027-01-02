package insights

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

const collectionCacheCap = 64

// collectionBodyCache caches encoded JSON collection bodies keyed by their
// generation-stamped collection ETag. Because every write or ownership change
// advances the generation embedded in the ETag, stale entries are never hit
// and bounded eviction keeps memory strictly capped.
type collectionBodyCache struct {
	mu      sync.RWMutex
	entries map[string][]byte
}

func (c *collectionBodyCache) get(tag string) ([]byte, bool) {
	c.mu.RLock()
	body, ok := c.entries[tag]
	c.mu.RUnlock()
	return body, ok
}

func (c *collectionBodyCache) put(tag string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string][]byte, 16)
	}
	if len(c.entries) >= collectionCacheCap {
		clear(c.entries)
	}
	c.entries[tag] = body
}

func (s *Server) listDashboards(w http.ResponseWriter, r *http.Request) {
	summary := r.URL.Query().Get("summary") == "true"
	scope := parseInsightsProjectScope(r)
	projectFilter := strings.TrimSpace(r.URL.Query().Get("project"))
	variant := "dashboards:full"
	if summary {
		variant = "dashboards:summary"
	}
	if !scope.all {
		variant += ":scope=" + scope.key
	}
	if projectFilter != "" {
		variant += ":project=" + projectFilter
	}
	// A conditional read asks the store's generation first, so an unchanged list is not listed or encoded again. The
	// ownership generation is added, so a record that is set or released moves the tag too.
	currentTag := collectionTag(s.bootTag, s.store.Generation()+s.ownership.generation(), variant)
	if matchesReadETag(r.Header.Get("If-None-Match"), currentTag) {
		writeNotModified(w, currentTag)
		return
	}
	if cached, ok := s.collectionCache.get(currentTag); ok {
		writePreEncodedCollection(w, currentTag, cached)
		return
	}
	// The ownership generation is read before the list, so a record that changes during the listing moves the tag past
	// the one this response carries and the next read sends the whole list again.
	ownershipGeneration := s.ownership.generation()
	documents, generation := s.store.ListVersioned()
	documents = filterDashboardsByProject(documents, scope, projectFilter)
	if summary {
		documents = summarizeDocuments(documents, []string{"id", "title", "description", "folder", "project"}, true)
	}
	body := collectionBody("dashboards", documents, s.ownership.all(ownershipDashboards))
	tag := collectionTag(s.bootTag, generation+ownershipGeneration, variant)
	s.writeAndCacheCollection(w, tag, body, func() bool {
		return s.store.Generation() == generation && s.ownership.generation() == ownershipGeneration
	})
}

func (s *Server) writeAndCacheCollection(w http.ResponseWriter, tag string, value any, stillCurrent func() bool) {
	encoded, ok := writeTaggedCollection(w, tag, value)
	if ok && stillCurrent() {
		s.collectionCache.put(tag, encoded)
	}
}

// collectionTag names one state of a collection: the process that serves it, the generation of the store it was
// read at, and the listing variant. A write or a delete moves the generation, and a restart moves the boot, so a
// tag never matches a list it did not describe.
func collectionTag(boot string, generation uint64, variant string) string {
	return fmt.Sprintf(`"c-%s-%d-%s"`, boot, generation, variant)
}

// writeTaggedCollection writes a collection under the tag of the generation it was read at.
func writeTaggedCollection(w http.ResponseWriter, tag string, value any) ([]byte, bool) {
	body, err := json.Marshal(value)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode collection")
		return nil, false
	}
	writePreEncodedCollection(w, tag, body)
	return body, true
}

func writePreEncodedCollection(w http.ResponseWriter, tag string, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", tag)
	// #nosec G705 -- json.Marshal escapes HTML and the content type is application/json.
	_, _ = w.Write(body) //nolint:errcheck // The response has started; a failed connection cannot be recovered.
}

// writeNotModified answers a conditional read whose tag still names the current generation.
func writeNotModified(w http.ResponseWriter, tag string) {
	w.Header().Set("ETag", tag)
	w.WriteHeader(http.StatusNotModified)
}

// Summaries keep MCP discovery bounded; full canonical documents are fetched by ID.
func summarizeDocuments(documents []json.RawMessage, fields []string, widgets bool) []json.RawMessage {
	summaries := make([]json.RawMessage, 0, len(documents))
	for _, document := range documents {
		var source map[string]json.RawMessage
		if json.Unmarshal(document, &source) != nil {
			continue
		} // Store entries have already passed strict document validation.
		summary := make(map[string]json.RawMessage, len(fields)+1)
		for _, field := range fields {
			if value, ok := source[field]; ok {
				summary[field] = value
			}
		}
		if widgets {
			var items []json.RawMessage
			if json.Unmarshal(source["widgets"], &items) == nil {
				summary["widgetCount"], _ = json.Marshal(len(items)) //nolint:errcheck // Integer JSON encoding cannot fail.
			}
		}
		encoded, err := json.Marshal(summary)
		if err == nil {
			summaries = append(summaries, encoded)
		}
	}
	return summaries
}

// ETags let visible dashboards detect external writes without retransmitting
// unchanged collections. Authorization still runs before conditional responses.
func writeCollectionJSON(w http.ResponseWriter, r *http.Request, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encode collection")
		return
	}
	tag := etag(body)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", tag)
	if matchesReadETag(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// #nosec G705 -- json.Marshal escapes HTML and the content type is application/json.
	_, _ = w.Write(body) //nolint:errcheck // The response has started; a failed connection cannot be recovered.
}
