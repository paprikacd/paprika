package engine

import (
	"testing"

	"github.com/stretchr/testify/require"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestPromotionVerificationConfigHash_DeterministicAndSensitiveToSpecChanges(t *testing.T) {
	t.Parallel()
	specA := &pipelinesv1alpha1.ApplicationSpec{
		Project:    "payments",
		SyncPolicy: "Manual",
		Parameters: map[string]string{"replicas": "2"},
	}
	specB := specA.DeepCopy()
	specB.Parameters["replicas"] = "3"

	hashA1, err := PromotionVerificationConfigHash(specA)
	require.NoError(t, err)
	hashA2, err := PromotionVerificationConfigHash(specA)
	require.NoError(t, err)
	hashB, err := PromotionVerificationConfigHash(specB)
	require.NoError(t, err)

	require.Len(t, hashA1, 64)
	require.Equal(t, hashA1, hashA2)
	require.NotEqual(t, hashA1, hashB)
}

func TestNewPromotionRetryToken_CanonicalLowercaseUUID(t *testing.T) {
	t.Parallel()
	a, err := NewPromotionRetryToken()
	require.NoError(t, err)
	b, err := NewPromotionRetryToken()
	require.NoError(t, err)

	require.Len(t, a, 36)
	require.Equal(t, byte('-'), a[8])
	require.Equal(t, byte('-'), a[13])
	require.Equal(t, byte('-'), a[18])
	require.Equal(t, byte('-'), a[23])
	require.NotEqual(t, a, b)
}
