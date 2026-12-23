import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, describe, expect, it, vi } from "vitest"

const mockClient = vi.hoisted(() => ({
  getArtifactComposer: vi.fn(),
  reviewArtifactPublication: vi.fn(),
  publishVersionedArtifact: vi.fn(),
}))

vi.mock("@/lib/use-application-data", () => ({
  applicationClient: mockClient,
}))

import {
  ArtifactComponentBindingState,
  ArtifactPublicationState,
  DataState,
} from "@/gen/paprika/v1/api_pb"
import { artifactSay } from "./artifact-draft"
import { branchHeights } from "./artifact-line"
import { ArtifactReleaseComposer } from "./artifact-release-composer"

function renderComposer() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <ArtifactReleaseComposer namespace="pipeline-prod" name="checkout" />
    </QueryClientProvider>
  )
}

const SAMPLE_COMPOSER = {
  state: DataState.OK,
  unavailableReason: "",
  application: { namespace: "pipeline-prod", name: "checkout" },
  artifact: {
    repository: "https://github.com/example/checkout",
    revision: "f7b4d6a0123456789abcdef0123456789abcdef0",
    version: "v2.8.1",
    components: [
      {
        name: "checkout-api",
        image:
          "ghcr.io/example/checkout-api@sha256:8ac40000000000000000000000000000000000000000000000000000000091bf",
        digest: "sha256:8ac40000000000000000000000000000000000000000000000000000000091bf",
        bindingState: ArtifactComponentBindingState.MATCH,
        bindingDetail: "Matches",
      },
      {
        name: "checkout-worker",
        image:
          "ghcr.io/example/checkout-worker@sha256:0ed200000000000000000000000000000000000000000000000000000000b462",
        digest: "sha256:0ed200000000000000000000000000000000000000000000000000000000b462",
        bindingState: ArtifactComponentBindingState.MATCH,
        bindingDetail: "Matches",
      },
    ],
  },
  targets: [
    {
      targetName: "staging",
      applicationNamespace: "pipeline-stg",
      applicationName: "checkout",
      applicationUid: "uid-stg-1",
      resourceVersion: "11",
      generation: BigInt(1),
      targetNamespace: "staging",
      configId: "cfg-041",
      configHash: "414141",
      configMapName: "mf-stg",
      manifestHash: "aaaa1111",
      snapshotImmutable: true,
      publicationState: ArtifactPublicationState.NOT_PUBLISHED,
      bindingState: ArtifactComponentBindingState.MATCH,
      componentBindings: [],
      validationIssues: [],
      currentManifestYaml: "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: checkout-api\n",
      upstreamNamespace: "",
      upstreamName: "",
      description: "Staging manifest for checkout v2.8.1.",
    },
    {
      targetName: "production",
      applicationNamespace: "pipeline-prod",
      applicationName: "checkout",
      applicationUid: "uid-prod-1",
      resourceVersion: "19",
      generation: BigInt(2),
      targetNamespace: "production",
      configId: "cfg-042",
      configHash: "424242",
      configMapName: "mf-prod",
      manifestHash: "bbbb2222",
      snapshotImmutable: true,
      publicationState: ArtifactPublicationState.NOT_PUBLISHED,
      bindingState: ArtifactComponentBindingState.MATCH,
      componentBindings: [
        {
          name: "checkout-api",
          image:
            "ghcr.io/example/checkout-api@sha256:8ac40000000000000000000000000000000000000000000000000000000091bf",
          digest: "sha256:8ac40000000000000000000000000000000000000000000000000000000091bf",
          bindingState: ArtifactComponentBindingState.MATCH,
          bindingDetail: "Matches",
        },
        {
          name: "checkout-worker",
          image:
            "ghcr.io/example/checkout-worker@sha256:0ed200000000000000000000000000000000000000000000000000000000b462",
          digest: "sha256:0ed200000000000000000000000000000000000000000000000000000000b462",
          bindingState: ArtifactComponentBindingState.MATCH,
          bindingDetail: "Matches",
        },
      ],
      validationIssues: [],
      currentManifestYaml: "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: checkout-api\n",
      upstreamNamespace: "pipeline-stg",
      upstreamName: "checkout",
      description: "Production manifest for checkout v2.8.1.",
    },
  ],
  observedAtUnixMs: BigInt(Date.UTC(2026, 10, 14, 12, 0, 0)),
  bindingNotice:
    "Bindings match describes component digest correspondence only, not universal policy or deployment readiness.",
  publicationNotice:
    "Publishing records an immutable ConfigMap snapshot and binds Application spec.source.inline only; publishing alone does not request deployment.",
}

describe("ArtifactReleaseComposer", () => {
  beforeEach(() => {
    mockClient.getArtifactComposer.mockReset()
    mockClient.reviewArtifactPublication.mockReset()
    mockClient.publishVersionedArtifact.mockReset()
    mockClient.getArtifactComposer.mockResolvedValue(SAMPLE_COMPOSER)
  })

  it("keeps shared identity separate from target manifests and runs bound review -> publish", async () => {
    mockClient.reviewArtifactPublication.mockResolvedValue({
      readyToPublish: true,
      idempotentNoop: false,
      reviewToken: "pub-token-abc123",
      applicationNamespace: "pipeline-prod",
      applicationName: "checkout",
      expectedApplicationUid: "uid-prod-1",
      expectedResourceVersion: "19",
      expectedCurrentManifestHash: "bbbb2222",
      expectedCurrentConfigMap: "mf-prod",
      configMapName: "checkout-artifact-112233",
      configMapExists: false,
      configMapImmutable: true,
      manifestHash: "112233445566",
      configId: "cfg-042",
      configHash: "424242",
      componentBindings: SAMPLE_COMPOSER.targets[1].componentBindings,
      validationIssues: [],
      unifiedDiff: "--- mf-prod\n+++ checkout-artifact-112233\n+replicas: 4",
      observedAtUnixMs: BigInt(Date.UTC(2026, 10, 14, 12, 1, 0)),
      bindingNotice: SAMPLE_COMPOSER.bindingNotice,
      publicationNotice: SAMPLE_COMPOSER.publicationNotice,
    })
    mockClient.publishVersionedArtifact.mockResolvedValue({
      published: true,
      idempotentReplay: false,
      configMapCreated: true,
      configMapName: "checkout-artifact-112233",
      manifestHash: "112233445566",
      applicationNamespace: "pipeline-prod",
      applicationName: "checkout",
      applicationUid: "uid-prod-1",
      newResourceVersion: "20",
      newGeneration: BigInt(3),
      publicationState: ArtifactPublicationState.PUBLISHED,
      publishedAtUnixMs: BigInt(Date.UTC(2026, 10, 14, 12, 2, 0)),
      publicationNotice: SAMPLE_COMPOSER.publicationNotice,
      cleanupStatus: "",
    })

    renderComposer()

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "checkout v2.8.1" })).toBeInTheDocument()
    })

    expect(screen.getByTestId("artifact-publication-status-badge")).toHaveTextContent(
      "Not published"
    )
    expect(screen.getByTestId("artifact-target-inspector")).toHaveTextContent("cfg-042")

    // Switch target to Staging without losing shared artifact identity header.
    const user = userEvent.setup()
    await user.click(screen.getByTestId("artifact-target-staging"))
    expect(screen.getByTestId("artifact-target-inspector")).toHaveTextContent("cfg-041")
    expect(screen.getByRole("heading", { name: "checkout v2.8.1" })).toBeInTheDocument()

    // Switch back to Production, review publication, then confirm bound publish.
    await user.click(screen.getByTestId("artifact-target-production"))
    await user.click(screen.getByRole("button", { name: "Review it" }))

    await waitFor(() => {
      expect(screen.getByTestId("artifact-publication-review-rail")).toHaveTextContent(
        "Ready to publish"
      )
    })
    expect(screen.getByRole("heading", { name: "What it changes" }).closest("section")).toHaveTextContent("+replicas: 4")
    expect(mockClient.publishVersionedArtifact).not.toHaveBeenCalled()

    await user.click(screen.getByRole("button", { name: "Publish this copy" }))
    await waitFor(() => {
      expect(mockClient.publishVersionedArtifact).toHaveBeenCalledWith(
        expect.objectContaining({
          reviewToken: "pub-token-abc123",
          expectedApplicationUid: "uid-prod-1",
          expectedResourceVersion: "19",
        })
      )
    })
    expect(screen.getByTestId("artifact-publish-receipt")).toHaveTextContent(
      "One copy is kept that nobody can change."
    )
  })

  it("blocks publication and retains draft when a component digest mismatches", async () => {
    mockClient.reviewArtifactPublication.mockResolvedValue({
      readyToPublish: false,
      idempotentNoop: false,
      reviewToken: "pub-token-blocked",
      applicationNamespace: "pipeline-prod",
      applicationName: "checkout",
      expectedApplicationUid: "uid-prod-1",
      expectedResourceVersion: "19",
      expectedCurrentManifestHash: "",
      expectedCurrentConfigMap: "",
      configMapName: "checkout-artifact-bad",
      configMapExists: false,
      configMapImmutable: true,
      manifestHash: "deadbeef",
      configId: "cfg-042",
      configHash: "424242",
      componentBindings: [
        {
          name: "checkout-api",
          image: "ghcr.io/example/checkout-api@sha256:9999",
          digest: "sha256:9999",
          bindingState: ArtifactComponentBindingState.MISMATCH,
          bindingDetail: "Digest mismatch in Deployment/checkout-api",
        },
      ],
      validationIssues: [
        {
          code: "COMPONENT_MISMATCH",
          field: "artifact.images.checkout-api",
          message: "Container checkout-api uses a different digest than declared.",
          blocking: true,
        },
      ],
      unifiedDiff: "",
      observedAtUnixMs: BigInt(Date.UTC(2026, 10, 14, 12, 1, 0)),
      bindingNotice: SAMPLE_COMPOSER.bindingNotice,
      publicationNotice: SAMPLE_COMPOSER.publicationNotice,
    })

    renderComposer()
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "checkout v2.8.1" })).toBeInTheDocument()
    })

    const user = userEvent.setup()
    await user.click(screen.getByRole("button", { name: /edit draft/i }))
    const versionInput = screen.getByPlaceholderText("v2.8.1")
    await user.clear(versionInput)
    await user.type(versionInput, "v2.8.2-rc1")

    await user.click(screen.getByRole("button", { name: "Review it" }))
    await waitFor(() => {
      expect(screen.getByTestId("artifact-publication-review-rail")).toHaveTextContent(
        "COMPONENT_MISMATCH"
      )
    })

    expect(
      screen.getByRole("button", { name: "Publish this copy" })
    ).toBeDisabled()
    // Draft edit is preserved after failed validation!
    expect(versionInput).toHaveValue("v2.8.2-rc1")
  })

  it("says what it is made of and where it still has to go", () => {
    const data = SAMPLE_COMPOSER as unknown as Parameters<typeof artifactSay>[0]
    const at = (...states: ArtifactPublicationState[]) =>
      ({ ...data, targets: data.targets.map((target, index) => ({ ...target, publicationState: states[index] })) }) as typeof data
    const { PUBLISHED, DRIFTED, NOT_PUBLISHED, UNAVAILABLE } = ArtifactPublicationState
    expect(artifactSay(data, "v2.8.1")).toBe("2 images make v2.8.1, for 2 targets. staging and production are not published yet.")
    expect(artifactSay(at(PUBLISHED, NOT_PUBLISHED), "v2.8.1")).toContain("production is not published yet.")
    expect(artifactSay(at(PUBLISHED, DRIFTED), "v2.8.1")).toContain("production changed since it was published.")
    expect(artifactSay(at(PUBLISHED, PUBLISHED), "v2.8.1")).toContain("All are published.")
    // One that cannot be read is not called published.
    expect(artifactSay(at(PUBLISHED, UNAVAILABLE), "v2.8.1")).toBe("2 images make v2.8.1, for 2 targets.")
  })

  it("spreads branches evenly around the middle", () => {
    expect(branchHeights(3, 300, 100)).toEqual([50, 150, 250])
    expect(branchHeights(1, 300, 100)).toEqual([150])
  })
})
