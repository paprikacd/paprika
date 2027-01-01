package insights

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
)

var errProjectScopeForbidden = errors.New("dashboard belongs to a project outside your Insights permissions")

// headerManagedAt is the response header that carries when a managed thing was last applied.
const headerManagedAt = "Paprika-Managed-At"

// ownershipRefusal is the 409 body of a refusal by the ownership record. managed is omitted when there is no record.
type ownershipRefusal struct {
	Error   string     `json:"error"`
	Managed *Ownership `json:"managed,omitempty"`
}

// writeOwnershipRefusal writes the 409 an ownership refusal answers with.
func writeOwnershipRefusal(w http.ResponseWriter, message string, record Ownership, managed bool) {
	body := ownershipRefusal{Error: message}
	if managed {
		body.Managed = &record
	}
	writeJSON(w, http.StatusConflict, body)
}

// checkOwnership decides a write of one thing. It runs under the mutation lock, before the write. A refusal writes its
// 409 to out and reports false. Otherwise it returns the record to store once the write succeeds, or nil when the write
// leaves the record as it is.
func (s *Server) checkOwnership(out http.ResponseWriter, kind, thing, id string, exists bool, req managedRequest) (*Ownership, bool) {
	current, managed := s.ownership.get(kind, id)
	record, message := decideOwnership(thing, current, managed, exists, req, time.Now())
	if message != "" {
		writeOwnershipRefusal(out, message, current, managed)
		return nil, false
	}
	return record, true
}

// commitOwnership applies the record of a write that has succeeded. A write that produced no record clears a record
// that is left over: one whose document was absent. A failure is written as a 500, because the document has changed
// while the thing is no longer recorded as managed. It reports whether the caller may go on.
func (s *Server) commitOwnership(out http.ResponseWriter, kind, id string, record *Ownership) bool {
	var err error
	if record != nil {
		err = s.ownership.set(kind, id, *record)
	} else {
		err = s.clearOwnershipIfAny(kind, id)
	}
	if err != nil {
		slog.Error("could not store ownership record", "kind", kind, "id", id, "error", err)
		writeError(out, http.StatusInternalServerError, "the document was saved but its ownership record could not be stored")
		return false
	}
	return true
}

// clearOwnershipIfAny removes the record of a thing, when it has one.
func (s *Server) clearOwnershipIfAny(kind, id string) error {
	if _, managed := s.ownership.get(kind, id); !managed {
		return nil
	}
	return s.ownership.clear(kind, id)
}

// forgetOwnership clears the record of a thing that a delete has removed. The thing is already gone, so a failure is
// logged rather than answered: the leftover record is cleared by the next write or delete of its id.
func (s *Server) forgetOwnership(kind, id string) {
	if err := s.clearOwnershipIfAny(kind, id); err != nil {
		slog.Warn("could not clear ownership record after delete", "kind", kind, "id", id, "error", err)
	}
}

// setManagedHeaders names the manager of a managed thing in a response.
func setManagedHeaders(w http.ResponseWriter, record Ownership) {
	w.Header().Set(headerManagedBy, record.Manager)
	w.Header().Set(headerManagedSource, record.Source)
	w.Header().Set(headerManagedAt, record.AppliedAt)
}

// setManagedHeadersFor sets the response headers of a thing that has a record. An unmanaged thing gets none.
func (s *Server) setManagedHeadersFor(w http.ResponseWriter, kind, id string) {
	if record, managed := s.ownership.get(kind, id); managed {
		setManagedHeaders(w, record)
	}
}

// revisionSourceFor names the source a managed write records in history: CLI or Terraform for those managers, and the
// source the request already had otherwise.
func revisionSourceFor(req managedRequest, source insightsv1.RevisionSource) insightsv1.RevisionSource {
	switch req.Manager {
	case "cli":
		return insightsv1.RevisionSource_REVISION_SOURCE_CLI
	case "terraform":
		return insightsv1.RevisionSource_REVISION_SOURCE_TERRAFORM
	default:
		return source
	}
}

// releaseOwnership removes the record of a thing, once lookup finds the thing. A lookup error is answered by fail. It
// runs under the mutation lock and returns the response unwritten.
func (s *Server) releaseOwnership(kind, id string, lookup func() error, fail func(http.ResponseWriter, error)) *bufferedResponse {
	out := &bufferedResponse{}
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if err := lookup(); err != nil {
		fail(out, err)
		return out
	}
	if err := s.ownership.clear(kind, id); err != nil {
		slog.Error("could not clear ownership record", "kind", kind, "id", id, "error", err)
		writeError(out, http.StatusInternalServerError, "ownership record could not be cleared")
		return out
	}
	out.WriteHeader(http.StatusNoContent)
	return out
}

// releaseDashboardOwnership makes a managed dashboard ordinary again. It answers 204 whether or not there was a record.
func (s *Server) releaseDashboardOwnership(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	scope := parseInsightsProjectScope(r)
	s.releaseOwnership(ownershipDashboards, id, func() error {
		doc, _, err := s.store.Get(id)
		if err != nil {
			return err
		}
		if !scope.allowsDocument(doc) {
			return errProjectScopeForbidden
		}
		return nil
	}, dashboardOwnershipStoreError).replay(w)
}

func dashboardOwnershipStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, errProjectScopeForbidden) {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	storeError(w, err)
}

// releaseSavedQueryOwnership makes a managed saved query ordinary again.
func (s *Server) releaseSavedQueryOwnership(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.releaseOwnership(ownershipSavedQueries, id, func() error {
		_, _, err := s.savedQueries.get(id)
		return err
	}, savedQueryStoreError).replay(w)
}

// collectionBody is the response of a collection: its items under key, and the records of the listed items when any
// of them has one.
func collectionBody(key string, documents []json.RawMessage, records map[string]Ownership) map[string]any {
	body := map[string]any{key: documents}
	if managed := managedInList(records, documents); len(managed) > 0 {
		body["managed"] = managed
	}
	return body
}

// managedInList returns the records of the listed documents, by id. A record whose document is not listed is left out,
// so an orphan record never appears.
func managedInList(records map[string]Ownership, documents []json.RawMessage) map[string]Ownership {
	managed := make(map[string]Ownership)
	for _, document := range documents {
		var head struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(document, &head) != nil {
			continue
		}
		if record, ok := records[head.ID]; ok {
			managed[head.ID] = record
		}
	}
	return managed
}
