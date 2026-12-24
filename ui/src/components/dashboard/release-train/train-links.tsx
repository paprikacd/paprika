"use client"

import { useState } from "react"

import { Section } from "@/components/line/section"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
} from "@/components/ui/morph-tabs"
import { StatusPill, type MarkTone } from "@/components/ui/status-chip"
import type {
  ReleaseTrainDependencyEdge,
  ReleaseTrainEvaluatedMember,
  ReleaseTrainPlanDetail,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { edgeMark, edgeSource, memberKey, readinessLook, waveSize } from "./model"

type LinksTab = "links" | "waves"

const PANEL_ID = "train-links-panel"
const TAB_PREFIX = "train-links"

const ARROW: Partial<Record<MarkTone, string>> = {
  failed: "stroke-status-failed-text",
  degraded: "stroke-status-degraded-line",
}

/** Who depends on whom, and the waves the members' owners move them in. */
export function TrainLinks({ plan }: { plan: ReleaseTrainPlanDetail }) {
  const [tab, setTab] = useState<LinksTab>("links")
  const waves = plan.members.filter((member) => member.rollingSync && member.pinned)
  const tabs: MorphTab<LinksTab>[] = [
    { id: "links", label: "Who depends on whom" },
    ...(waves.length > 0 ? [{ id: "waves" as const, label: "Waves" }] : []),
  ]
  const activeTab = waves.length > 0 ? tab : "links"
  return (
    <Section aria-label="Order and links">
      <MorphTabList
        tabs={tabs}
        value={activeTab}
        onValueChange={setTab}
        label="Order and links"
        idPrefix={TAB_PREFIX}
        panelId={PANEL_ID}
      />
      <MorphTabPanel
        key={activeTab}
        id={PANEL_ID}
        labelledBy={`${TAB_PREFIX}-${activeTab}`}
        direction="right"
      >
        {activeTab === "links" ? (
          <Links edges={plan.dependencies} />
        ) : (
          <Waves members={waves} />
        )}
      </MorphTabPanel>
    </Section>
  )
}

function Links({ edges }: { edges: readonly ReleaseTrainDependencyEdge[] }) {
  if (edges.length === 0) {
    return (
      <p className="py-2 text-label text-(--text-secondary)">
        None is known. Nothing was seen in promotions or in an owner&apos;s order, and
        nobody has said that two of them fit.
      </p>
    )
  }
  return (
    <ul>
      {edges.map((edge, index) => {
        const mark = edgeMark(edge)
        return (
          <li key={index} className="border-b border-rule py-2 last:border-b-0">
            <div className="flex min-w-0 items-center gap-3 text-label font-medium">
              <span className="max-w-[38%] truncate" title={edge.fromName}>
                {edge.fromName}
              </span>
              <svg
                viewBox="0 0 44 10"
                width="36"
                height="10"
                fill="none"
                strokeWidth="3"
                role="img"
                aria-label="depends on"
                className={cn("flex-none", (mark && ARROW[mark.tone]) ?? "stroke-ahead")}
              >
                <path d="M0 5H40M35 1l5 4-5 4" />
              </svg>
              <span className="min-w-0 flex-1 truncate" title={edge.toName}>
                {edge.toName}
              </span>
              {mark ? <StatusPill tone={mark.tone} label={mark.label} /> : null}
            </div>
            <p className="text-note leading-[18px] break-words text-muted-foreground">
              {edgeSource(edge.source)}
              {edge.note ? `: ${edge.note}` : ""}
            </p>
          </li>
        )
      })}
    </ul>
  )
}

function Waves({ members }: { members: readonly ReleaseTrainEvaluatedMember[] }) {
  const ordered = [...members].sort(
    (a, b) => (a.rollingSync?.stepIndex ?? 0) - (b.rollingSync?.stepIndex ?? 0),
  )
  const note = ordered[0]?.rollingSync?.ownerNote
  return (
    <>
      {note ? <p className="py-2 text-note text-(--text-secondary)">{note}</p> : null}
      <ul>
        {ordered.map((member) => {
          const wave = member.rollingSync
          if (!wave) return null
          return (
            <li
              key={memberKey(member)}
              className="flex items-start gap-3 border-b border-rule py-2 last:border-b-0"
            >
              <span className="w-8 flex-none font-cond text-board leading-7 font-semibold tabular-nums">
                {wave.stepIndex}
              </span>
              <div className="min-w-0 flex-1">
                <p className="truncate text-label font-medium">{member.pinned?.name}</p>
                <p className="text-note leading-[18px] text-muted-foreground">
                  {wave.unmatchedTrailingBatch
                    ? "Goes last, no wave names it. "
                    : `Wave ${wave.stepIndex} of ${wave.totalSteps}. `}
                  {waveSize(wave.maxUpdate)}.
                  {wave.waitingFor ? (
                    <span className="block text-status-degraded-text">
                      Waits for {wave.waitingFor}
                    </span>
                  ) : null}
                </p>
              </div>
              <StatusPill
                tone={readinessLook(member.readiness).tone}
                label={member.readinessLabel || "Not reported"}
              />
            </li>
          )
        })}
      </ul>
    </>
  )
}
