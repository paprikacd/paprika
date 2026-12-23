"use client"

import { StationLine } from "@/components/dashboard/station-line"
import type { ReleaseTrainPlanDetail } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { isReady, memberKey, readinessLook } from "./model"

/**
 * The train: each member is a stop, in the plan's own order, and the line runs
 * on hollow to where they are going. It stays hollow even when all are ready,
 * because a plan moves nothing.
 */
export function TrainLine({
  plan,
  selectedKey,
  onSelect,
}: {
  plan: ReleaseTrainPlanDetail
  selectedKey: string
  onSelect: (key: string) => void
}) {
  const members = plan.members.filter((member) => member.pinned)
  const ready = members.filter(isReady).length
  return (
    <StationLine
      label="Releases on this train"
      className="mt-8"
      stops={[
        ...members.map((member, index) => {
          const look = readinessLook(member.readiness)
          const key = memberKey(member)
          return {
            key,
            name: member.pinned?.name ?? "",
            state: look.station,
            track: index === members.length - 1 ? ("ahead" as const) : ("done" as const),
            selected: key === selectedKey,
            onSelect: () => onSelect(key),
            lines: (
              <>
                <span className="block font-medium">
                  {member.pinned?.version || member.pinned?.releaseName || "No version pinned"}
                </span>
                <span
                  className={cn(
                    "block font-medium",
                    look.tone === "live" && "text-live-text",
                    look.tone === "failed" && "text-status-failed-text",
                    look.tone === "degraded" && "text-status-degraded-text",
                    (look.tone === "healthy" || look.tone === "unknown") &&
                      "text-muted-foreground",
                  )}
                >
                  {member.readinessLabel || "Not reported"}
                </span>
                {member.stale ? (
                  <span className="block font-medium text-status-degraded-text">
                    Not what was pinned
                  </span>
                ) : null}
              </>
            ),
          }
        }),
        {
          key: "target",
          name: plan.targetLabel || plan.namespace,
          state: "next" as const,
          end: true,
          lines: (
            <span className="font-medium">
              {ready === members.length
                ? "All are ready to go"
                : `${ready} of ${members.length} ready`}
            </span>
          ),
        },
      ]}
    />
  )
}
