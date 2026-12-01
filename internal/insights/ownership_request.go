package insights

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	headerManagedBy     = "Paprika-Managed-By"
	headerManagedSource = "Paprika-Managed-Source"
	headerManagedAdopt  = "Paprika-Managed-Adopt"
	maxManagedSource    = 200
)

// managedRequest is what a save or delete says about who is applying it.
type managedRequest struct {
	Manager, Source string
	Adopt           bool
	Present         bool // Paprika-Managed-By was sent
}

// managedRequestFromHeaders reads the three request headers. Without a manager the source and adopt headers must be
// absent too, because a caller that sends them without a manager has made a mistake.
func managedRequestFromHeaders(h http.Header) (managedRequest, error) {
	managers, sources, adopts := h.Values(headerManagedBy), h.Values(headerManagedSource), h.Values(headerManagedAdopt)
	if len(managers) == 0 {
		if len(sources) > 0 || len(adopts) > 0 {
			return managedRequest{}, fmt.Errorf("%s and %s need %s", headerManagedSource, headerManagedAdopt, headerManagedBy)
		}
		return managedRequest{}, nil
	}
	manager := managers[0]
	switch manager {
	case "terraform", "cli", "mcp":
	default:
		return managedRequest{}, fmt.Errorf("%s must be terraform, cli or mcp", headerManagedBy)
	}
	if len(sources) == 0 {
		return managedRequest{}, fmt.Errorf("%s is required with %s", headerManagedSource, headerManagedBy)
	}
	source := sources[0]
	if err := checkManagedSource(source); err != nil {
		return managedRequest{}, err
	}
	req := managedRequest{Manager: manager, Source: source, Present: true}
	if len(adopts) > 0 {
		if adopts[0] != "true" {
			return managedRequest{}, fmt.Errorf("%s must be true when sent", headerManagedAdopt)
		}
		req.Adopt = true
	}
	return req, nil
}

func checkManagedSource(source string) error {
	if source == "" || len(source) > maxManagedSource {
		return fmt.Errorf("%s must be 1 to %d characters", headerManagedSource, maxManagedSource)
	}
	for i := range len(source) {
		if c := source[i]; c < 0x20 || c > 0x7E {
			return errors.New(headerManagedSource + " must be printable ASCII")
		}
	}
	return nil
}

// decideOwnership decides a save, or a delete (whose caller ignores the record and clears the ownership instead).
// current and managed describe the record before the write, and exists says whether the document exists. A record
// whose document is gone is treated as absent. It returns the record to store, nil to leave the record as it is, or a
// refusal message. A refusal returns a nil record.
func decideOwnership(thing string, current Ownership, managed, exists bool, req managedRequest, now time.Time) (record *Ownership, message string) {
	if !managed || !exists {
		return decideUnmanaged(thing, exists, req, now)
	}
	if !req.Present {
		return nil, fmt.Sprintf("this %s is managed by %s from %s; change it there, or release it first", thing, current.Manager, current.Source)
	}
	sameOwner := req.Manager == current.Manager && req.Source == current.Source
	if !sameOwner && !req.Adopt {
		return nil, fmt.Sprintf("this %s is managed by %s from %s; adopt it to take it over", thing, current.Manager, current.Source)
	}
	stored := newOwnership(req, now)
	return &stored, ""
}

func decideUnmanaged(thing string, exists bool, req managedRequest, now time.Time) (record *Ownership, message string) {
	if !req.Present {
		return nil, ""
	}
	if exists && !req.Adopt {
		return nil, fmt.Sprintf("this %s exists and is not managed; adopt it to take it over", thing)
	}
	stored := newOwnership(req, now)
	return &stored, ""
}

func newOwnership(req managedRequest, now time.Time) Ownership {
	return Ownership{Manager: req.Manager, Source: req.Source, AppliedAt: now.UTC().Format(time.RFC3339)}
}
