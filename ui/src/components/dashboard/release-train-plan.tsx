"use client"

import { useState } from "react"

import type { ReleaseTrainPlanClient } from "@/components/dashboard/release-train/client"
import {
  formatRevision,
  memberKey,
  trainSay,
} from "@/components/dashboard/release-train/model"
import { TrainAbout, type AboutTab } from "@/components/dashboard/release-train/train-about"
import { TrainComposer } from "@/components/dashboard/release-train/train-composer"
import { TrainHolds } from "@/components/dashboard/release-train/train-holds"
import { TrainLine } from "@/components/dashboard/release-train/train-line"
import { TrainLinks } from "@/components/dashboard/release-train/train-links"
import {
  useReleaseTrainPlan,
  type ReleaseTrainPlanData,
} from "@/components/dashboard/release-train/use-release-train-plan"
import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { ActionMenu } from "@/components/ui/action-menu"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import type {
  ReleaseTrainPlanDetail,
  ReleaseTrainPlanSummary,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

export type { ReleaseTrainPlanClient }

/** Up to this many trains stand beside each other; more go into a list. */
const SIDE_BY_SIDE = 3

/**
 * A release train: releases of several applications that are meant to go out
 * together. The line is the train, with a stop for each release. It is a plan,
 * so the page never offers to deploy, approve or roll back all of it.
 */
export function ReleaseTrainPlanWorkbench({
  client,
  initialPlan = null,
}: {
  client?: ReleaseTrainPlanClient
  initialPlan?: ReleaseTrainPlanDetail | null
}) {
  const data = useReleaseTrainPlan(client, initialPlan)
  const [aboutTab, setAboutTab] = useState<AboutTab>("train")
  const { activePlan: plan, composer } = data

  if (data.loading && !plan) {
    return <PageLoading title="Release trains">Reading release plans</PageLoading>
  }

  const newTrain = (
    <ConsoleButton
      tone={composer === "closed" ? "primary" : "secondary"}
      onClick={data.startNew}
    >
      New train
    </ConsoleButton>
  )

  if (!plan) {
    return (
      <>
        <PageHead title="Release trains" line={false} />
        <LineState
          kind={data.error ? "error" : "empty"}
          title={data.error ? "The release trains could not be read" : "No train yet"}
          className="mt-6"
          action={composer === "closed" ? newTrain : undefined}
        >
          {data.error ??
            "Pick the releases that should go out together. Paprika shows what holds them, and moves nothing."}
        </LineState>
        {composer === "closed" ? null : (
          <div className="pt-8">
            <TrainComposer data={data} />
          </div>
        )}
      </>
    )
  }

  const select = (key: string) => {
    data.setSelectedMemberKey(key)
    setAboutTab("member")
  }

  return (
    <>
      <PageHead
        title={plan.name || "A new train"}
        line={false}
        say={trainSay(plan)}
        actions={
          <>
            <PlanPicker plans={data.plans} plan={plan} onPick={data.loadPlanDetail} />
            <ConsoleButton onClick={data.startChange}>Change it</ConsoleButton>
            <TrainMenu plan={plan} data={data} />
            {newTrain}
          </>
        }
      />
      <TrainLine
        plan={plan}
        selectedKey={
          aboutTab === "member" && data.selectedMember
            ? memberKey(data.selectedMember)
            : ""
        }
        onSelect={select}
      />
      <Messages error={data.error} status={data.statusMessage} />
      {composer === "closed" ? null : (
        <div className="pt-7">
          <TrainComposer data={data} />
        </div>
      )}
      <div className="grid min-w-0 gap-x-10 gap-y-8 pt-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,5fr)_minmax(0,4fr)_minmax(0,3.6fr)]">
        <TrainHolds
          plan={plan}
          refreshDisabled={data.saving || composer !== "closed"}
          onRefresh={() => void data.save(plan.revision)}
          onSelect={select}
        />
        <TrainLinks plan={plan} />
        <TrainAbout
          plan={plan}
          member={data.selectedMember ?? plan.members[0]}
          tab={aboutTab}
          onTabChange={setAboutTab}
        />
      </div>
    </>
  )
}

/** Always in the page, so a screen reader is already listening when it fills. */
function Messages({ error, status }: { error: string | null; status: string | null }) {
  return (
    <div className={cn("text-label", (error || status) && "pt-5")}>
      <p role="alert" className="text-status-failed-text">
        {error}
      </p>
      <p role="status">{status}</p>
    </div>
  )
}

function planKey(plan: { namespace: string; name: string }): string {
  return `${plan.namespace}/${plan.name}`
}

function PlanPicker({
  plans,
  plan,
  onPick,
}: {
  plans: readonly ReleaseTrainPlanSummary[]
  plan: ReleaseTrainPlanDetail
  onPick: (namespace: string, name: string, project?: string) => Promise<void>
}) {
  const pick = (key: string) => {
    const chosen = plans.find((candidate) => planKey(candidate) === key)
    if (chosen) void onPick(chosen.namespace, chosen.name, chosen.project)
  }
  // One saved train needs no picker, unless an unsaved draft is on screen.
  if (plans.every((candidate) => planKey(candidate) === planKey(plan))) return null
  if (plans.length <= SIDE_BY_SIDE) {
    return (
      <Seg
        label="Saved release trains"
        value={planKey(plan)}
        onValueChange={pick}
        options={plans.map((candidate) => ({
          value: planKey(candidate),
          label: candidate.name,
          ariaLabel: `${candidate.name}, revision ${formatRevision(candidate.revision)}, ${candidate.project}`,
        }))}
      />
    )
  }
  return (
    <select
      aria-label="Saved release trains"
      className="h-9 max-w-full rounded-[4px] border border-rule-strong bg-card px-2.5 text-label focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:h-11"
      value={planKey(plan)}
      onChange={(event) => pick(event.target.value)}
    >
      {plans.map((candidate) => (
        <option key={planKey(candidate)} value={planKey(candidate)}>
          {`${candidate.name}, rev ${formatRevision(candidate.revision)} (${candidate.project})`}
        </option>
      ))}
    </select>
  )
}

function TrainMenu({
  plan,
  data,
}: {
  plan: ReleaseTrainPlanDetail
  data: ReleaseTrainPlanData
}) {
  return (
    <ActionMenu
      label="More for this train"
      align="end"
      onSelect={(item) => {
        if (item.id === "check") void data.review()
        if (item.id === "export") data.exportPlan()
      }}
      groups={[
        {
          id: "plan",
          items: [
            {
              id: "check",
              label: "Check it again",
              description: "Compares its pins with what runs now. It saves nothing.",
              disabled: data.saving,
            },
            {
              id: "export",
              label: "Download the plan",
              description: `${plan.name}, revision ${formatRevision(plan.revision)}, as JSON.`,
            },
          ],
        },
      ]}
    />
  )
}
