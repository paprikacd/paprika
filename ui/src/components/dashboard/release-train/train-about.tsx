"use client"

import Link from "next/link"
import type { ReactNode } from "react"

import { Facts, Section } from "@/components/line/section"
import { CopyField } from "@/components/ui/copy-field"
import {
  MorphTabList,
  MorphTabPanel,
  type MorphTab,
} from "@/components/ui/morph-tabs"
import { StatusPill } from "@/components/ui/status-chip"
import type {
  ReleaseTrainEvaluatedMember,
  ReleaseTrainPlanDetail,
} from "@/gen/paprika/v1/api_pb"

import {
  edgeSource,
  formatRevision,
  formatUtcTimestamp,
  memberKey,
  readinessLook,
  waveSize,
} from "./model"

export type AboutTab = "train" | "member"

const PANEL_ID = "train-about-panel"
const TAB_PREFIX = "train-about"

type Fact = { label: string; value: ReactNode }

/** Facts about the train, or about the member that was picked on its line. */
export function TrainAbout({
  plan,
  member,
  tab,
  onTabChange,
}: {
  plan: ReleaseTrainPlanDetail
  member: ReleaseTrainEvaluatedMember | undefined
  tab: AboutTab
  onTabChange: (tab: AboutTab) => void
}) {
  const tabs: MorphTab<AboutTab>[] = [
    { id: "train", label: "About this train" },
    ...(member?.pinned
      ? [{ id: "member" as const, label: member.pinned.name }]
      : []),
  ]
  const activeTab = member?.pinned ? tab : "train"
  return (
    <Section aria-label="About">
      <MorphTabList
        tabs={tabs}
        value={activeTab}
        onValueChange={onTabChange}
        label="About"
        idPrefix={TAB_PREFIX}
        panelId={PANEL_ID}
      />
      <MorphTabPanel
        key={activeTab}
        id={PANEL_ID}
        labelledBy={`${TAB_PREFIX}-${activeTab}`}
        direction="right"
        className="pt-2 text-label"
      >
        {activeTab === "member" && member ? (
          <Member plan={plan} member={member} />
        ) : (
          <Train plan={plan} />
        )}
      </MorphTabPanel>
    </Section>
  )
}

function Train({ plan }: { plan: ReleaseTrainPlanDetail }) {
  return (
    <>
      {plan.description ? (
        <p className="pb-3 text-(--text-secondary)">{plan.description}</p>
      ) : null}
      <Facts
        items={[
          ...text("Run by", plan.primaryOwnerLabel),
          ...text("Goes to", plan.targetLabel || plan.namespace),
          ...text("Project", plan.project),
          {
            label: "Revision",
            value:
              plan.revision > 0
                ? `${formatRevision(plan.revision)}, still being planned`
                : "Draft, not saved",
          },
          ...text("State", plan.planStateLabel || "Needs review"),
          ...text("Changed by", plan.updatedBy),
          ...text("Changed", formatUtcTimestamp(plan.updatedAtUnixMs)),
          ...text("Checked", formatUtcTimestamp(plan.observedAtUnixMs)),
        ]}
      />
      {plan.planningOnlyNotice ? (
        <p className="pt-4 text-note text-muted-foreground">{plan.planningOnlyNotice}</p>
      ) : null}
    </>
  )
}

function Member({
  plan,
  member,
}: {
  plan: ReleaseTrainPlanDetail
  member: ReleaseTrainEvaluatedMember
}) {
  const pinned = member.pinned
  if (!pinned) return null
  const wave = member.rollingSync
  const key = memberKey(member)
  const edges = plan.dependencies.filter(
    (edge) =>
      `${edge.fromNamespace}/${edge.fromName}` === key ||
      `${edge.toNamespace}/${edge.toName}` === key,
  )
  return (
    <>
      <StatusPill
        tone={readinessLook(member.readiness).tone}
        label={member.readinessLabel || "Not reported"}
      />
      {member.blockers.length > 0 ? (
        <ul aria-label="What holds it" className="pt-1.5">
          {member.blockers.map((blocker, index) => (
            <li key={index} className="py-0.5">
              <span className="font-medium">{blocker.summary}</span>
              {blocker.detail ? (
                <span className="block text-note text-(--text-secondary)">
                  {blocker.detail}
                </span>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
      {member.drift.length > 0 ? (
        <div className="pt-2">
          <h3 className="font-cond text-count leading-6 font-semibold">
            Changed since it was pinned
          </h3>
          <ul className="text-note">
            {member.drift.map((drift, index) => (
              <li key={index} className="py-0.5 break-words">
                {drift.field}: <s className="font-mono">{drift.pinnedValue || "not set"}</s>{" "}
                is now <span className="font-mono">{drift.liveValue || "not set"}</span>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      <Facts
        className="pt-3"
        items={[
          { label: "Version", value: mono(pinned.version) },
          { label: "Release", value: mono(pinned.releaseName) },
          ...(pinned.releaseUid
            ? [
                {
                  label: "Release UID",
                  value: <CopyField value={pinned.releaseUid} label="Release UID" className="max-w-full" />,
                },
              ]
            : []),
          ...text("Commit", pinned.sourceRevision, true),
          ...text("Image", pinned.imageIdentity, true),
          ...text("Config", pinned.configId, true),
          ...text("Runs on", pinned.targetLabel || pinned.namespace),
          ...text("Its owner", pinned.ownerName || "Itself"),
          ...text("Moved by", pinned.ownerController || "Application"),
          ...(wave
            ? text(
                "Wave",
                `${
                  wave.unmatchedTrailingBatch
                    ? "last, no wave names it"
                    : `${wave.stepIndex} of ${wave.totalSteps}`
                }. ${waveSize(wave.maxUpdate)}`,
              )
            : []),
          ...(edges.length > 0
            ? [
                {
                  label: "Linked",
                  value: edges.map((edge, index) => (
                    <span key={index} className="block">
                      {edge.fromName} to {edge.toName}
                      <span className="text-note text-muted-foreground">
                        {" "}
                        {edgeSource(edge.source)}
                      </span>
                    </span>
                  )),
                },
              ]
            : []),
          ...text("Looked at", formatUtcTimestamp(pinned.observedAtUnixMs)),
        ]}
      />
      {member.links ? (
        <nav
          aria-label={`${pinned.name} pages`}
          className="flex flex-wrap gap-x-5 gap-y-2 pt-4 font-medium [&_a]:text-(--text-link)"
        >
          <Link href={member.links.overviewUrl}>Overview</Link>
          <Link href={member.links.promotionUrl}>Promotion</Link>
          <Link href={member.links.preflightUrl}>Preflight</Link>
          <Link href={member.links.journalUrl}>Journal</Link>
          {member.links.ownerUrl ? (
            <Link href={member.links.ownerUrl}>Its set</Link>
          ) : null}
        </nav>
      ) : null}
    </>
  )
}

function mono(value: string): ReactNode {
  return value ? <span className="font-mono break-all">{value}</span> : "Not pinned"
}

/** One fact, or none when the plan does not carry it. */
function text(label: string, value: string, code = false): Fact[] {
  return value ? [{ label, value: code ? mono(value) : value }] : []
}
