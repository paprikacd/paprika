import {
  ArtifactComponentBindingState,
  ArtifactPublicationState,
  type ArtifactTargetManifestSummary,
  type GetArtifactComposerResponse,
} from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { counted } from "@/components/dashboard/application-parts"

export interface DraftComponent {
  id: string
  name: string
  image: string
}

export interface TargetDraft {
  configMapName: string
  manifestsYaml: string
}

export interface SharedDraft {
  repository: string
  revision: string
  version: string
  components: DraftComponent[]
}

export function targetKey(t: ArtifactTargetManifestSummary): string {
  return `${t.applicationNamespace}/${t.applicationName}`
}

export function shortRepoLabel(repo?: string): string {
  if (!repo) return "not named"
  return repo.replace(/^https?:\/\/[^/]+\//, "").replace(/\.git$/, "")
}

export function extractDigestFromImage(image: string): string {
  const idx = image.indexOf("@sha256:")
  return idx >= 0 ? image.slice(idx + 1) : ""
}

/** Whether what a target runs is the image the artifact names. */
export function bindingWords(state: ArtifactComponentBindingState): { tone: StatusTone; label: string } {
  switch (state) {
    case ArtifactComponentBindingState.MATCH:
      return { tone: "healthy", label: "Matches" }
    case ArtifactComponentBindingState.MISMATCH:
      return { tone: "failed", label: "Does not match" }
    case ArtifactComponentBindingState.MISSING:
      return { tone: "degraded", label: "Missing" }
    default:
      return { tone: "unknown", label: "Not checked" }
  }
}

export function publicationWords(state: ArtifactPublicationState): { tone: StatusTone; label: string } {
  switch (state) {
    case ArtifactPublicationState.PUBLISHED:
      return { tone: "healthy", label: "Published" }
    case ArtifactPublicationState.DRIFTED:
      return { tone: "failed", label: "Changed since" }
    case ArtifactPublicationState.UNAVAILABLE:
      return { tone: "degraded", label: "Not known" }
    default:
      return { tone: "pending", label: "Not published" }
  }
}

export function buildSharedDraftFromServer(data: GetArtifactComposerResponse | undefined): SharedDraft {
  const art = data?.artifact
  return {
    repository: art?.repository ?? "",
    revision: art?.revision ?? "",
    version: art?.version ?? "",
    components: (art?.components ?? []).map((c, idx) => ({
      id: `srv-${idx}-${c.name}`,
      name: c.name,
      image: c.image,
    })),
  }
}

const list = (names: readonly string[]) =>
  names.length < 2 ? (names[0] ?? "") : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`

/** What the artifact is made of and where it still has to go. */
export function artifactSay(data: GetArtifactComposerResponse, version: string): string {
  const images = data.artifact?.components.length ?? 0
  const targets = data.targets
  const made = images ? `${counted(images, "image")} make${images === 1 ? "s" : ""} ${version || "the draft"}` : `${version || "The draft"} names no images yet`
  const where = targets.length ? `, for ${counted(targets.length, "target")}.` : ", and it has no target yet."
  const changed = targets.filter((t) => t.publicationState === ArtifactPublicationState.DRIFTED).map((t) => t.targetName)
  const waiting = targets
    .filter(
      (t) =>
        t.publicationState === ArtifactPublicationState.NOT_PUBLISHED || t.publicationState === ArtifactPublicationState.UNSPECIFIED,
    )
    .map((t) => t.targetName)
  if (changed.length) return `${made}${where} ${list(changed)} changed since it was published.`
  if (waiting.length) return `${made}${where} ${list(waiting)} ${waiting.length === 1 ? "is" : "are"} not published yet.`
  const known = targets.length > 0 && targets.every((t) => t.publicationState === ArtifactPublicationState.PUBLISHED)
  return known ? `${made}${where} ${targets.length === 1 ? "It is" : "All are"} published.` : `${made}${where}`
}
