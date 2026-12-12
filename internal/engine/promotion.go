package engine

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	// PromotionApprovalAnnotation records candidate-specific approval stamped
	// with the reviewed candidate's sourceReleaseUID.
	PromotionApprovalAnnotation = "paprika.io/promote"
	// PromotionRetryAnnotation records candidate-specific verification retry
	// requests formatted as "<sourceReleaseUID>:<canonical-uuid>".
	PromotionRetryAnnotation = "paprika.io/promotion-retry"
	// PromotionRetryLimit caps candidate verification retries at 32 attempts per
	// source release before a fresh upstream release is required.
	PromotionRetryLimit = 32
)

// PromotionVerificationConfigHash computes the deterministic SHA-256 hex digest
// of an Application's desired specification, matching the promotion controller's
// verification invalidation and target-intent binding contract.
func PromotionVerificationConfigHash(spec *pipelinesv1alpha1.ApplicationSpec) (string, error) {
	if spec == nil {
		return "", errors.New("promotion target specification is nil")
	}
	configuration, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("encoding promotion target specification: %w", err)
	}
	sum := sha256.Sum256(configuration)
	return hex.EncodeToString(sum[:]), nil
}

// NewPromotionRetryToken generates a canonical lowercase RFC 4122 UUIDv4 token
// accepted by the promotion retry controller.
func NewPromotionRetryToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate promotion retry token: %w", err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40 // version 4
	raw[8] = (raw[8] & 0x3f) | 0x80 // RFC 4122 variant
	hexStr := hex.EncodeToString(raw[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hexStr[0:8], hexStr[8:12], hexStr[12:16], hexStr[16:20], hexStr[20:32]), nil
}
