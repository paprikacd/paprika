import { X } from "lucide-react"

import { SMALL_BUTTON } from "@/components/dashboard/application-parts"
import type { SharedDraft, TargetDraft } from "@/components/dashboard/artifact-draft"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import type { ArtifactTargetManifestSummary } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

const FIELD =
  "h-9 w-full min-w-0 rounded-[4px] border border-input bg-card px-2.5 font-mono text-note text-foreground pointer-coarse:h-11"

/** Everything the artifact names, before it is checked. It survives a failed check. */
export function ArtifactDraftEditor({
  shared,
  onSharedChange,
  target,
  targetDraft,
  onTargetChange,
}: {
  shared: SharedDraft
  onSharedChange: (update: (prev: SharedDraft) => SharedDraft) => void
  target: ArtifactTargetManifestSummary | null
  targetDraft: TargetDraft
  onTargetChange: (patch: Partial<TargetDraft>) => void
}) {
  return (
    <Section
      title="The draft"
      meta="Only here until you publish it"
      data-testid="artifact-draft-editor"
      className="mt-8"
    >
      <div className="grid gap-x-10 gap-y-6 pt-2 lg:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-4">
          <div className="grid gap-4 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
            <Field label="Repository">
              <input
                type="text"
                value={shared.repository}
                onChange={(e) => onSharedChange((prev) => ({ ...prev, repository: e.target.value }))}
                placeholder="https://github.com/example/checkout"
                className={FIELD}
              />
            </Field>
            <Field label="Version">
              <input
                type="text"
                value={shared.version}
                onChange={(e) => onSharedChange((prev) => ({ ...prev, version: e.target.value }))}
                placeholder="v2.8.1"
                className={FIELD}
              />
            </Field>
          </div>
          <Field label="Commit, all 40 characters">
            <input
              type="text"
              value={shared.revision}
              onChange={(e) => onSharedChange((prev) => ({ ...prev, revision: e.target.value }))}
              placeholder="f7b4d6a0123456789abcdef0123456789abcdef0"
              className={FIELD}
            />
          </Field>
          <div>
            <h3 className="font-cond text-count leading-6 font-semibold">Images, pinned to a digest</h3>
            <ul>
              {shared.components.map((comp) => (
                <li key={comp.id} className="flex flex-wrap items-center gap-2 py-1.5 sm:flex-nowrap">
                  <input
                    type="text"
                    value={comp.name}
                    aria-label="Component name"
                    onChange={(e) =>
                      onSharedChange((prev) => ({
                        ...prev,
                        components: prev.components.map((c) => (c.id === comp.id ? { ...c, name: e.target.value } : c)),
                      }))
                    }
                    placeholder="checkout-api"
                    className={cn(FIELD, "sm:w-40 sm:flex-none")}
                  />
                  <input
                    type="text"
                    value={comp.image}
                    aria-label="Component image digest"
                    onChange={(e) =>
                      onSharedChange((prev) => ({
                        ...prev,
                        components: prev.components.map((c) => (c.id === comp.id ? { ...c, image: e.target.value } : c)),
                      }))
                    }
                    placeholder="ghcr.io/example/checkout-api@sha256:..."
                    className={cn(FIELD, "flex-1")}
                  />
                  <ConsoleButton
                    tone="quiet"
                    aria-label={`Remove ${comp.name || "component"}`}
                    onClick={() =>
                      onSharedChange((prev) => ({ ...prev, components: prev.components.filter((c) => c.id !== comp.id) }))
                    }
                    className="w-9 flex-none px-0 pointer-coarse:w-11 pointer-coarse:px-0"
                  >
                    <X aria-hidden="true" strokeWidth={1.75} className="size-4" />
                  </ConsoleButton>
                </li>
              ))}
            </ul>
            <ConsoleButton
              className={cn(SMALL_BUTTON, "mt-2")}
              onClick={() =>
                onSharedChange((prev) => ({
                  ...prev,
                  components: [...prev.components, { id: `new-${prev.components.length}`, name: "", image: "" }],
                }))
              }
            >
              Add an image
            </ConsoleButton>
          </div>
        </div>

        {target ? (
          <div className="flex min-w-0 flex-col gap-4">
            <Field label={`What to call the kept copy for ${target.targetName} (optional, else named after its hash)`}>
              <input
                type="text"
                value={targetDraft.configMapName}
                onChange={(e) => onTargetChange({ configMapName: e.target.value })}
                placeholder={`${target.applicationName}-artifact-...`}
                className={FIELD}
              />
            </Field>
            <Field label={`Manifests for ${target.targetName}, in the namespace ${target.targetNamespace}`}>
              <textarea
                rows={10}
                value={targetDraft.manifestsYaml}
                onChange={(e) => onTargetChange({ manifestsYaml: e.target.value })}
                placeholder="Paste the rendered YAML"
                className={cn(FIELD, "h-auto py-2 leading-5 pointer-coarse:h-auto")}
              />
            </Field>
          </div>
        ) : null}
      </div>
    </Section>
  )
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="block min-w-0 text-note text-(--text-secondary)">
      <span className="mb-1 block">{label}</span>
      {children}
    </label>
  )
}
