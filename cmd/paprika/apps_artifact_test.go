/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

type fakeArtifactClient struct {
	v1connect.PaprikaServiceClient
	composerResp  *paprikav1.GetArtifactComposerResponse
	reviewResp    *paprikav1.ReviewArtifactPublicationResponse
	publishResp   *paprikav1.PublishVersionedArtifactResponse
	publishCalled bool
	lastPublish   *paprikav1.PublishVersionedArtifactRequest
}

func (f *fakeArtifactClient) GetArtifactComposer(
	_ context.Context,
	_ *connect.Request[paprikav1.GetArtifactComposerRequest],
) (*connect.Response[paprikav1.GetArtifactComposerResponse], error) {
	return connect.NewResponse(f.composerResp), nil
}

func (f *fakeArtifactClient) ReviewArtifactPublication(
	_ context.Context,
	_ *connect.Request[paprikav1.ReviewArtifactPublicationRequest],
) (*connect.Response[paprikav1.ReviewArtifactPublicationResponse], error) {
	return connect.NewResponse(f.reviewResp), nil
}

func (f *fakeArtifactClient) PublishVersionedArtifact(
	_ context.Context,
	req *connect.Request[paprikav1.PublishVersionedArtifactRequest],
) (*connect.Response[paprikav1.PublishVersionedArtifactResponse], error) {
	f.publishCalled = true
	f.lastPublish = req.Msg
	return connect.NewResponse(f.publishResp), nil
}

func TestAppsArtifactCmd_InspectPreviewAndBoundPublish(t *testing.T) {
	t.Parallel()

	manifestPath := filepath.Join(t.TempDir(), "prod.yaml")
	require.NoError(t, os.WriteFile(manifestPath, []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cfg\n"), 0o600))

	fc := &fakeArtifactClient{
		composerResp: &paprikav1.GetArtifactComposerResponse{
			State:       paprikav1.DataState_DATA_STATE_OK,
			Application: &paprikav1.FleetObjectKey{Namespace: "pipeline-prod", Name: "checkout"},
			Artifact: &paprikav1.VersionedArtifactIdentity{
				Repository: "https://github.com/example/checkout",
				Revision:   "f7b4d6a0123456789abcdef0123456789abcdef0",
				Version:    "v2.8.1",
				Components: []*paprikav1.ArtifactComponentImage{
					{Name: "checkout-api", Digest: "sha256:8ac491bf", BindingState: paprikav1.ArtifactComponentBindingState_ARTIFACT_COMPONENT_BINDING_STATE_MATCH},
				},
			},
			Targets: []*paprikav1.ArtifactTargetManifestSummary{
				{
					TargetName:           "production",
					ApplicationNamespace: "pipeline-prod",
					ApplicationName:      "checkout",
					ConfigId:             "cfg-042",
					PublicationState:     paprikav1.ArtifactPublicationState_ARTIFACT_PUBLICATION_STATE_NOT_PUBLISHED,
				},
			},
			BindingNotice:     "Bindings match describes component correspondence only.",
			PublicationNotice: "Publishing alone does not request deployment.",
		},
		reviewResp: &paprikav1.ReviewArtifactPublicationResponse{
			ReadyToPublish:          true,
			ReviewToken:             "pub-token-1234",
			ApplicationNamespace:    "pipeline-prod",
			ApplicationName:         "checkout",
			ExpectedApplicationUid:  "uid-prod-1",
			ExpectedResourceVersion: "19",
			ConfigMapName:           "checkout-artifact-aabbcc",
			ManifestHash:            "aabbccddeeff00112233",
			ConfigId:                "cfg-042",
			BindingNotice:           "Bindings match describes component correspondence only.",
			PublicationNotice:       "Publishing alone does not request deployment.",
		},
		publishResp: &paprikav1.PublishVersionedArtifactResponse{
			Published:            true,
			ConfigMapCreated:     true,
			ConfigMapName:        "checkout-artifact-aabbcc",
			ManifestHash:         "aabbccddeeff00112233",
			ApplicationNamespace: "pipeline-prod",
			ApplicationName:      "checkout",
			PublicationNotice:    "Publishing alone does not request deployment.",
		},
	}

	output := outputTable
	cmd := artifactAppCmd(
		t.Context(),
		func() (v1connect.PaprikaServiceClient, error) { return fc, nil },
		func() string { return "pipeline-prod" },
		&output,
	)

	// Inspect subcommand.
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"inspect", "checkout"})
	require.NoError(t, cmd.Execute())
	require.Contains(t, buf.String(), "v2.8.1")
	require.Contains(t, buf.String(), "Not published")

	// Publish without --yes only previews (never calls PublishVersionedArtifact).
	buf.Reset()
	cmd.SetArgs([]string{
		"publish", "checkout",
		"--repo", "https://github.com/example/checkout",
		"--revision", "f7b4d6a0123456789abcdef0123456789abcdef0",
		"--version", "v2.8.1",
		"--image", "checkout-api=ghcr.io/example/checkout-api@sha256:8ac40000000000000000000000000000000000000000000000000000000091bf",
		"--manifests", manifestPath,
	})
	require.NoError(t, cmd.Execute())
	require.False(t, fc.publishCalled)
	require.Contains(t, buf.String(), "READY TO PUBLISH")
	require.Contains(t, buf.String(), "pub-token-1234")

	// Publish with --yes sends the bound token, UID, and resourceVersion.
	buf.Reset()
	cmd.SetArgs([]string{
		"publish", "checkout",
		"--repo", "https://github.com/example/checkout",
		"--revision", "f7b4d6a0123456789abcdef0123456789abcdef0",
		"--version", "v2.8.1",
		"--image", "checkout-api=ghcr.io/example/checkout-api@sha256:8ac40000000000000000000000000000000000000000000000000000000091bf",
		"--manifests", manifestPath,
		"--idempotency-key", "idem-1",
		"--yes",
	})
	require.NoError(t, cmd.Execute())
	require.True(t, fc.publishCalled)
	require.Equal(t, "pub-token-1234", fc.lastPublish.ReviewToken)
	require.Equal(t, "uid-prod-1", fc.lastPublish.ExpectedApplicationUid)
	require.Equal(t, "19", fc.lastPublish.ExpectedResourceVersion)
	require.Equal(t, "idem-1", fc.lastPublish.IdempotencyKey)
	require.Contains(t, buf.String(), "Published immutable snapshot checkout-artifact-aabbcc")
}
