package workflows

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscoverActionAdaptersIsHonest(t *testing.T) {
	adapters := DiscoverActionAdapters()
	require.Len(t, adapters, 4)

	byKind := make(map[AdapterKind]AdapterCapability, len(adapters))
	for _, a := range adapters {
		byKind[a.Kind] = a
	}

	assert.Equal(t, AdapterStatusSupported, byKind[AdapterNative].Status)
	assert.Equal(t, AdapterStatusSupported, byKind[AdapterKubernetesJob].Status)
	assert.True(t, byKind[AdapterKubernetesJob].RequiresPinnedImage)
	assert.True(t, byKind[AdapterKubernetesJob].RequiresJobTransport)

	assert.Equal(t, AdapterStatusUnavailable, byKind[AdapterHTTP].Status)
	assert.NotEmpty(t, byKind[AdapterHTTP].UnavailableReason)
	assert.Equal(t, AdapterStatusUnavailable, byKind[AdapterMCP].Status)
	assert.NotEmpty(t, byKind[AdapterMCP].UnavailableReason)
}

func TestBuiltinActionsAreValidAndImmutable(t *testing.T) {
	actions := BuiltinActions("commerce", "payments")
	require.Len(t, actions, 3)

	for _, rec := range actions {
		require.NotEmpty(t, rec.PublishedVersions)
		latest := rec.LatestPublishedVersion()
		require.NotNil(t, latest)
		assert.True(t, latest.Immutable)
		assert.True(t, strings.HasPrefix(latest.Digest, "sha256:"))
		issues := ValidateActionSpec(&latest.Spec)
		assert.False(t, HasValidationErrors(issues), "builtin %s should have zero validation errors: %+v", rec.ActionID, issues)
	}
}

func TestDraftEditsAndImmutableVersionPublication(t *testing.T) {
	actions := BuiltinActions("commerce", "payments")
	patchAction := actions[0]
	require.Equal(t, "kubernetes.patch-env", patchAction.ActionID)
	require.Len(t, patchAction.PublishedVersions, 2)
	v2DigestBefore := patchAction.PublishedVersions[1].Digest
	v2TimeoutBefore := patchAction.PublishedVersions[1].Spec.Capabilities.TimeoutSeconds

	// Editing creates Draft v3 based on v2 without modifying published v2.
	edited := patchAction.PublishedVersions[1].Spec
	edited.Capabilities.TimeoutSeconds = 90
	edited.Title = "Restore connection pool (v3)"

	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	drafted, err := SaveActionDraft(&patchAction, "commerce", "payments", &edited, "alice", patchAction.Revision, now)
	require.NoError(t, err)
	require.NotNil(t, drafted.Draft)
	assert.Equal(t, int32(3), drafted.Draft.DraftVersion)
	assert.Equal(t, int32(2), drafted.Draft.BasedOnVersion)
	assert.True(t, drafted.Draft.ValidForPublish)
	assert.Equal(t, v2DigestBefore, drafted.PublishedVersions[1].Digest)
	assert.Equal(t, v2TimeoutBefore, drafted.PublishedVersions[1].Spec.Capabilities.TimeoutSeconds)

	// Optimistic revision guard catches stale edits.
	_, err = SaveActionDraft(drafted, "commerce", "payments", &edited, "bob", "stale-rev", now.Add(time.Minute))
	require.ErrorIs(t, err, ErrRevisionConflict)

	// Publishing mints immutable v3 with new digest and leaves v1/v2 untouched.
	published, ver, issues, err := PublishActionDraft(drafted, "alice", drafted.Revision, "Raise timeout to 90s", now.Add(2*time.Minute))
	require.NoError(t, err)
	assert.False(t, HasValidationErrors(issues))
	require.NotNil(t, ver)
	assert.Equal(t, int32(3), ver.Version)
	assert.True(t, ver.Immutable)
	assert.NotEqual(t, v2DigestBefore, ver.Digest)
	assert.Nil(t, published.Draft)
	require.Len(t, published.PublishedVersions, 3)
	assert.Equal(t, v2DigestBefore, published.PublishedVersions[1].Digest)
}

func TestValidateJobTransportAndUnavailableAdapters(t *testing.T) {
	actions := BuiltinActions("commerce", "payments")
	jobSpec := actions[2].PublishedVersions[0].Spec

	// Unpinned image tag must fail validation.
	unpinned := jobSpec
	jt := *jobSpec.JobTransport
	jt.PinnedImage = "ghcr.io/paprikacd/action-config-audit:latest"
	unpinned.JobTransport = &jt
	issues := ValidateActionSpec(&unpinned)
	require.True(t, HasValidationErrors(issues))
	assert.Equal(t, "UNPINNED_JOB_IMAGE", issues[0].Code)

	// HTTP and MCP adapters must be blocked during authoring and fixture testing.
	for _, unsupported := range []AdapterKind{AdapterHTTP, AdapterMCP} {
		bad := jobSpec
		bad.Executor = unsupported
		adapterIssues := ValidateActionSpec(&bad)
		require.True(t, HasValidationErrors(adapterIssues))
		assert.Equal(t, "ADAPTER_UNAVAILABLE", adapterIssues[0].Code)

		fixtureRes := RunActionFixtureTest(&bad, &ActionFixtureRequest{Scenario: ScenarioValidChange})
		assert.Equal(t, FixtureAdapterUnavailable, fixtureRes.Outcome)
		assert.True(t, fixtureRes.ProductionCallBlocked)
	}
}

func TestInputUnitNullabilityAndInvalidOutputBlocksDownstreamBindings(t *testing.T) {
	spec := BuiltinActions("commerce", "payments")[0].PublishedVersions[1].Spec

	// Mismatched unit, float for integer, null on non-nullable, inline bearer token.
	badInputs := map[string]any{
		"resourceRef":      nil,
		"expectedRevision": "Bearer ghp_secret123456",
		"expectedPool":     5.5,
		"desiredPool":      map[string]any{"value": 50, "unit": "ms"},
		"api_token":        "super-secret",
	}
	issues := ValidateActionInputs(&spec, badInputs)
	codes := make(map[string]bool)
	for _, i := range issues {
		codes[i.Code] = true
	}
	assert.True(t, codes["NULL_NOT_ALLOWED"])
	assert.True(t, codes["INLINE_CREDENTIAL_FORBIDDEN"])
	assert.True(t, codes["TYPE_MISMATCH"])
	assert.True(t, codes["UNIT_MISMATCH"])

	// Invalid output (missing required verificationRefs) MUST NOT produce successful downstream bindings.
	invalidOutputs := map[string]any{
		"operationReceipt":        map[string]any{"type": "kubernetes.patch-env"},
		"observedResourceVersion": "rv-99",
		// verificationRefs intentionally omitted
	}
	binding := BindDownstreamOutput(&spec, invalidOutputs, "observedResourceVersion")
	assert.False(t, binding.Bound)
	assert.Empty(t, binding.ValueJSON)
	require.NotEmpty(t, binding.BlockedBy)
	assert.Equal(t, "MISSING_REQUIRED_OUTPUT", binding.BlockedBy[0].Code)
}

func TestFixtureRunnerCoversAllFiveScenariosAndStubsProduction(t *testing.T) {
	spec := BuiltinActions("commerce", "payments")[0].PublishedVersions[1].Spec

	t.Run("valid_change", func(t *testing.T) {
		res := RunActionFixtureTest(&spec, &ActionFixtureRequest{Scenario: ScenarioValidChange})
		assert.Equal(t, FixturePassed, res.Outcome)
		assert.True(t, res.Valid)
		assert.True(t, res.Stubbed)
		assert.True(t, res.ProductionCallBlocked)
		assert.True(t, res.CredentialsRedacted)
		require.NotEmpty(t, res.DownstreamBindings)
		for _, b := range res.DownstreamBindings {
			assert.True(t, b.Bound, "valid output %s should bind downstream", b.FieldName)
		}
		var receipt map[string]any
		require.NoError(t, json.Unmarshal([]byte(res.SanitizedReceiptJSON), &receipt))
		assert.Equal(t, true, receipt["credentialsRedacted"])
	})

	t.Run("incompatible_binding", func(t *testing.T) {
		res := RunActionFixtureTest(&spec, &ActionFixtureRequest{Scenario: ScenarioIncompatibleBinding})
		assert.Equal(t, FixtureRejectedContract, res.Outcome)
		assert.False(t, res.Valid)
		assert.True(t, res.ProductionCallBlocked)
		for _, b := range res.DownstreamBindings {
			assert.False(t, b.Bound, "invalid output must never bind downstream")
		}
	})

	t.Run("unavailable_connection", func(t *testing.T) {
		res := RunActionFixtureTest(&spec, &ActionFixtureRequest{Scenario: ScenarioUnavailableConnection})
		assert.Equal(t, FixtureConnectionUnavailable, res.Outcome)
		assert.False(t, res.Valid)
		assert.True(t, res.ProductionCallBlocked)
		require.NotNil(t, res.ResolvedConnection)
		assert.False(t, res.ResolvedConnection.Resolved)
	})

	t.Run("stale_target", func(t *testing.T) {
		res := RunActionFixtureTest(&spec, &ActionFixtureRequest{Scenario: ScenarioStaleTarget})
		assert.Equal(t, FixtureConflictStaleTarget, res.Outcome)
		assert.False(t, res.Valid)
		assert.True(t, res.ProductionCallBlocked)
		require.NotNil(t, res.Preview)
		assert.Equal(t, "Refresh and replan", res.Preview.ConflictAction)
	})

	t.Run("lost_response", func(t *testing.T) {
		res := RunActionFixtureTest(&spec, &ActionFixtureRequest{Scenario: ScenarioLostResponse})
		assert.Equal(t, FixtureUncertainReconcileNeeded, res.Outcome)
		assert.False(t, res.Valid)
		assert.True(t, res.ProductionCallBlocked)
		require.NotNil(t, res.Preview)
		assert.Equal(t, "Reconcile target before retry", res.Preview.ReconciliationStep)
	})
}

func TestSanitizeReceiptRedactsCredentialsSeparately(t *testing.T) {
	spec := BuiltinActions("commerce", "payments")[0].PublishedVersions[1].Spec
	conn := &ResolvedConnection{
		ConnectionID:       "production/omega",
		Resolved:           true,
		Authorized:         true,
		CredentialRefNames: []string{"cluster-patch-sa"},
		RedactedInReceipts: true,
	}
	receipt := SanitizeReceipt(&spec, map[string]any{
		"resourceRef": "commerce/checkout-api-canary",
		"api_token":   "Bearer secret-value",
	}, conn)
	args, ok := receipt["arguments"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "commerce/checkout-api-canary", args["resourceRef"])
	assert.Equal(t, "[REDACTED_CREDENTIAL_REF]", args["api_token"])
	assert.Equal(t, []string{"cluster-patch-sa"}, receipt["credentialRefs"])
}
