package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
)

// HoldAnnotation carries an operator's hold on a Rollout as a JSON Hold.
// spec.paused belongs to the manifest, so a hold placed there would be undone
// by the next sync.
const HoldAnnotation = "paprika.io/hold"

// Hold is an operator's request that a Rollout stay where it is.
type Hold struct {
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at,omitzero"`
	// ExpiresAt is when the hold lifts by itself. Nil holds until resumed.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// HoldOf returns the hold recorded on a Rollout, expired or not, or nil. A
// value that can't be read still holds: whoever put it there wanted the rollout
// to stop, and moving on would be the one wrong answer.
func HoldOf(ro *rolloutsv1alpha1.Rollout) *Hold {
	if ro == nil {
		return nil
	}
	value, ok := ro.Annotations[HoldAnnotation]
	if !ok {
		return nil
	}
	hold := &Hold{}
	if err := json.Unmarshal([]byte(value), hold); err != nil {
		return &Hold{}
	}
	return hold
}

// SetHold records hold on a Rollout, replacing any earlier one.
func SetHold(ro *rolloutsv1alpha1.Rollout, hold *Hold) error {
	value, err := json.Marshal(hold)
	if err != nil {
		return fmt.Errorf("encode rollout hold: %w", err)
	}
	if ro.Annotations == nil {
		ro.Annotations = map[string]string{}
	}
	ro.Annotations[HoldAnnotation] = string(value)
	return nil
}

// Active reports whether the hold still stands at now.
func (h *Hold) Active(now time.Time) bool {
	return h != nil && (h.ExpiresAt == nil || now.Before(*h.ExpiresAt))
}

// Message says who holds the rollout, why and until when.
func (h *Hold) Message() string {
	message := "Held"
	if h.By != "" {
		message += " by " + h.By
	}
	if h.ExpiresAt != nil {
		message += " until " + h.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if reason := strings.TrimSpace(h.Reason); reason != "" {
		message += ": " + reason
	}
	return message
}
