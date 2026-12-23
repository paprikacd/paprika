import Link from "next/link"

import { attentionReasonOf, identityOf } from "@/components/fleet/fleet-rows"
import { facetWords } from "@/components/fleet/fleet-words"
import { Facts } from "@/components/line/section"
import { consoleButtonClass } from "@/components/ui/console-button"
import { applicationURL } from "@/lib/application-url"
import type { FleetApplicationSummary, FleetCapability } from "@/lib/fleet-client"
import type { NamespacedKey } from "@/lib/fleet-query"

const CAN: Partial<Record<FleetCapability, string>> = {
  application_sync: "sync it",
  release_rollback: "roll it back",
  gate_approve: "approve its gates",
  pipeline_retry: "retry its pipeline",
}

/**
 * One row, opened where it is: why it is as it is, what the index knows about
 * it, and the ways on. Nothing here acts on the application; what may be done
 * to it is confirmed on its own page.
 */
export function ApplicationDetails({
  application,
  identity,
}: {
  application: FleetApplicationSummary
  identity: NamespacedKey
}) {
  const page = applicationURL(identity)
  const differs = application.sync === "out_of_sync"
  const can = application.capabilities.flatMap((capability) => CAN[capability] ?? [])
  const quiet = application.health === "healthy" && !differs && !application.attentionLabel
  const reported = (dimension: "release" | "rollout" | "source_type", value: string) =>
    value === "unspecified" ? "Not reported" : facetWords(dimension, value)

  return (
    <div className="grid gap-x-10 gap-y-5 pt-1 pb-6 md:grid-cols-[minmax(0,5fr)_minmax(0,4fr)_auto]">
      <div className="min-w-0">
        <p className="max-w-[60ch] text-name leading-[22px] break-words first-letter:uppercase">
          {quiet ? "It is where it should be." : attentionReasonOf(application)}
          {application.attentionDetail ? (
            <span className="text-(--text-secondary)">. {application.attentionDetail}</span>
          ) : null}
        </p>
        {can.length > 0 ? (
          <p className="mt-1.5 text-note text-muted-foreground">
            On its page you can {listOf(can)}.
          </p>
        ) : null}
        <Link href={page} className={`${consoleButtonClass("primary")} mt-3.5 h-[30px] px-3 text-note`}>
          Open {identity.name}
        </Link>
      </div>

      <Facts
        className="self-start"
        items={[
          { label: "Namespace", value: identity.namespace },
          { label: "Project", value: identityOf(application.project) || "None" },
          {
            label: "Source",
            value: (
              <>
                {reported("source_type", application.sourceType)}{" "}
                <span className="font-mono text-note break-all">
                  {application.sourceRevision}
                </span>
              </>
            ),
          },
          {
            label: "Compared with Git",
            value: differs
              ? application.driftCount > 0
                ? `${application.driftCount.toLocaleString()} ${application.driftCount === 1 ? "resource differs" : "resources differ"}`
                : "Differs"
              : application.sync === "synced"
                ? "The same"
                : "Not compared",
          },
          { label: "Release", value: reported("release", application.releaseState) },
          { label: "Rollout", value: reported("rollout", application.rolloutState) },
          { label: "Resources", value: application.resourceCount.toLocaleString() },
          ...(application.blockedGateCount > 0
            ? [
                {
                  label: "Approvals waiting",
                  value: application.blockedGateCount.toLocaleString(),
                },
              ]
            : []),
        ]}
      />

      <ul className="flex list-none flex-wrap gap-x-5 md:block">
        {(
          [
            ["Resources", `${page}&tab=resources`],
            ["Releases", `${page}&tab=releases`],
            [
              "What differs from Git",
              `/dashboard/diff/?${new URLSearchParams({ namespace: identity.namespace, name: identity.name }).toString()}`,
            ],
            ["Health", `${page}&tab=health`],
          ] as const
        ).map(([label, href]) => (
          <li key={label} className="leading-[27px] pointer-coarse:leading-[44px]">
            <Link href={href}>{label}</Link>
          </li>
        ))}
      </ul>
    </div>
  )
}

function listOf(words: readonly string[]): string {
  return words.length < 2
    ? words.join("")
    : `${words.slice(0, -1).join(", ")} and ${words.at(-1)}`
}
