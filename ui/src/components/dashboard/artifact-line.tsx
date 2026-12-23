import type { CSSProperties, ReactNode } from "react"

import { LineEntry, Track } from "@/components/dashboard/application-parts"
import { bindingWords, publicationWords, targetKey } from "@/components/dashboard/artifact-draft"
import { Station, type StationState } from "@/components/line/station"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import {
  ArtifactComponentBindingState,
  ArtifactPublicationState,
  type ArtifactComponentImage,
  type ArtifactTargetManifestSummary,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

const COMPONENT_STATION: Partial<Record<ArtifactComponentBindingState, StationState>> = {
  [ArtifactComponentBindingState.MATCH]: "done",
  [ArtifactComponentBindingState.MISMATCH]: "fail",
  [ArtifactComponentBindingState.MISSING]: "warn",
}

const TARGET_STATION: Partial<Record<ArtifactPublicationState, StationState>> = {
  [ArtifactPublicationState.PUBLISHED]: "done",
  [ArtifactPublicationState.DRIFTED]: "fail",
  [ArtifactPublicationState.UNAVAILABLE]: "warn",
}

/** Where each of n branches runs, spread evenly around the middle. */
export function branchHeights(count: number, height: number, step: number): number[] {
  return Array.from({ length: count }, (_, index) => height / 2 + (index - (count - 1) / 2) * step)
}

const at = (y: number) => ({ "--y": `${y}px` }) as CSSProperties

/** Curves between one point and many, as wide as their column. */
function Fan({ from, to, height, dashed }: { from: number[]; to: number[]; height: number; dashed?: boolean[] }) {
  return (
    <svg aria-hidden="true" width="100%" height={height} viewBox={`0 0 100 ${height}`} preserveAspectRatio="none" className="max-lg:hidden">
      {from.map((y, index) => {
        const path = `M0 ${y}C50 ${y} 50 ${to[index]} 100 ${to[index]}`
        return (
          <g key={`${y}-${to[index]}`} fill="none" vectorEffect="non-scaling-stroke">
            <path d={path} stroke="var(--route-line)" strokeWidth="5" vectorEffect="non-scaling-stroke" />
            {dashed?.[index] ? <path d={path} stroke="var(--background)" strokeWidth="2.2" vectorEffect="non-scaling-stroke" /> : null}
          </g>
        )
      })}
    </svg>
  )
}

/** One commit, the images built from it, the version that names them, and where it goes. */
export function ArtifactLine({
  revision,
  name,
  version,
  components,
  targets,
  selectedTarget,
  onSelectTarget,
  actions,
}: {
  revision: string
  name: string
  version: string
  components: readonly ArtifactComponentImage[]
  targets: readonly ArtifactTargetManifestSummary[]
  selectedTarget: string
  onSelectTarget: (target: ArtifactTargetManifestSummary) => void
  actions: ReactNode
}) {
  const step = components.length > 4 ? 78 : 106
  const targetStep = targets.length > 3 ? 84 : 140
  const height = Math.max(240, components.length * step + 20, targets.length * targetStep + 20)
  const middle = height / 2
  const branches = branchHeights(components.length, height, step)
  const ends = branchHeights(targets.length, height, targetStep)
  /** Branches meet the version side by side, not on one point. */
  const joins = branches.map((_, index) => middle + Math.max(-9, Math.min(9, (index - (components.length - 1) / 2) * 8)))
  const open = targets.map((t) => t.publicationState !== ArtifactPublicationState.PUBLISHED)

  return (
    <section
      aria-label={`How ${name} ${version} is put together`}
      style={{ "--h": `${height}px` } as CSSProperties}
      className="pt-4 lg:-ml-2 lg:grid lg:grid-cols-[minmax(80px,0.9fr)_minmax(40px,0.7fr)_minmax(0,2.4fr)_minmax(50px,0.9fr)_minmax(0,2.6fr)_minmax(50px,0.9fr)_minmax(0,1.8fr)] lg:*:h-(--h)"
    >
      <div className="relative max-lg:pb-4">
        <div className="lg:absolute lg:inset-x-0" style={{ top: middle - 9 }}>
          <LineEntry className="flex h-[18px] items-center">
            <Track className="w-2 max-lg:hidden" />
            <Station state={revision ? "done" : "next"} />
            <Track kind={revision ? "done" : "ahead"} className="flex-1" />
          </LineEntry>
          <p className="pt-1.5 font-mono text-note lg:pl-2" title={revision}>
            {revision ? revision.slice(0, 7) : "No commit"}
          </p>
        </div>
      </div>
      <Fan from={branches.map(() => middle)} to={branches} height={height} />

      {/* The images. */}
      <ul className="relative">
        {components.map((c, index) => {
          const words = bindingWords(c.bindingState)
          return (
            <li
              key={`${index}-${c.name}`}
              data-testid={`artifact-component-${c.name}`}
              style={at(branches[index] - 34)}
              className="lg:absolute lg:inset-x-0 lg:top-(--y) max-lg:border-b max-lg:border-rule max-lg:py-2.5"
              title={c.bindingDetail}
            >
              <span className="flex h-[25px] items-center justify-between gap-3 pr-4">
                <span className="truncate font-cond text-[22px] leading-6 font-semibold">{c.name || "No name yet"}</span>
                <StatusPill tone={words.tone} label={words.label} />
              </span>
              <span aria-hidden="true" className="flex h-[18px] items-center max-lg:hidden">
                <Station state={COMPONENT_STATION[c.bindingState] ?? "next"} />
                <Track className="flex-1" />
              </span>
              <CopyField value={c.image || c.digest} label={`${c.name} image`} className="flex max-w-full justify-between pr-4 lg:mt-1" />
            </li>
          )
        })}
        {components.length === 0 ? (
          <li className="lg:absolute lg:inset-x-0 lg:top-(--y)" style={at(middle - 2.5)}>
            <Track kind="ahead" className="max-lg:hidden" />
            <span className="block pt-3 text-(--text-secondary)">No images yet. Add them in the draft.</span>
          </li>
        ) : null}
      </ul>
      <Fan from={branches} to={joins} height={height} />

      {/* The version they make. */}
      <div className="relative max-lg:py-6">
        <div className="lg:absolute lg:inset-x-0 lg:bottom-(--y)" style={at(height - middle - 12)}>
          <h2
            aria-label={`${name} ${version}`}
            className={cn(
              "truncate font-cond font-semibold tracking-[-1.6px] lg:pl-2",
              version.length > 10
                ? "text-[44px] leading-[52px]"
                : version.length > 7
                  ? "text-[72px] leading-[76px]"
                  : "text-[88px] leading-[88px] 2xl:text-[104px] 2xl:leading-[104px]",
            )}
            title={version}
          >
            {version}
          </h2>
          <i aria-hidden="true" className="block h-6 bg-line" />
        </div>
        <div className="flex flex-wrap gap-2.5 max-lg:pt-3 lg:absolute lg:inset-x-0 lg:top-(--y) lg:pl-2" style={at(middle + 28)}>
          {actions}
        </div>
      </div>
      <Fan from={ends.map(() => middle)} to={ends} height={height} dashed={open} />

      {/* Where it goes. */}
      <ul className="relative">
        {targets.map((t, index) => {
          const words = publicationWords(t.publicationState)
          const on = targetKey(t) === selectedTarget
          return (
            <li key={targetKey(t)} className="lg:absolute lg:inset-x-0 lg:top-(--y)" style={at(ends[index] - 41)}>
              <button
                type="button"
                aria-pressed={on}
                data-testid={`artifact-target-${t.targetName}`}
                onClick={() => onSelectTarget(t)}
                className="block w-full cursor-pointer text-left focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring max-lg:border-b max-lg:border-rule max-lg:py-2.5"
              >
                <span
                  className={cn(
                    "block h-8 truncate font-cond text-[26px] leading-[30px] font-semibold",
                    on && "underline decoration-[3px] underline-offset-4",
                  )}
                >
                  {t.targetName}
                </span>
                <span aria-hidden="true" className="flex h-[18px] items-center max-lg:hidden">
                  <Station state={TARGET_STATION[t.publicationState] ?? "next"} />
                  <Track kind={open[index] ? "ahead" : "done"} className="flex-1" />
                </span>
                <span className="block lg:pt-1.5">
                  <StatusPill tone={words.tone} label={words.label} />
                </span>
              </button>
            </li>
          )
        })}
        {targets.length === 0 ? <li className="pt-2 text-(--text-secondary)">It goes nowhere yet.</li> : null}
      </ul>
    </section>
  )
}
