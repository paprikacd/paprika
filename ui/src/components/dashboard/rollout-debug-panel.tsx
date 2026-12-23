"use client"

import type { ReactNode } from "react"

import { Facts } from "@/components/line/section"
import type { Rollout } from "@/gen/paprika/v1/api_pb"

type Fact = { label: string; value: ReactNode }

/**
 * What the rollout is actually pointed at: how many pods each side has, which
 * objects the controller steers and the timers it counts down. It is the first
 * thing anyone asks when a rollout is not moving.
 *
 * Every value is a field on `Rollout`. A field the object left empty gets no
 * row, because `0s` and "no delay configured" are different facts.
 */
export function RolloutDebugPanel({ rollout }: { rollout: Rollout }) {
  const desiredReplicas =
    rollout.replicas ||
    Math.max(rollout.stableReadyReplicas, rollout.canaryReadyReplicas)
  const router = rollout.trafficRouter
  const gateway = router?.gatewayApi
  const istio = router?.istio
  const hasRouting = Boolean(
    router?.provider ||
      gateway?.httpRoute ||
      istio?.virtualService ||
      gateway?.stableService ||
      istio?.stableService,
  )

  return (
    <div className="flex flex-col gap-5 pt-2 text-note">
      <Facts
        items={[
          ...text("Phase", rollout.phase),
          ...text(
            "Held",
            rollout.paused ? "Yes, nothing moves until it is resumed" : "",
          ),
          ...text("Aborted", rollout.abort ? "Yes" : ""),
          ...text("Controller says", rollout.message),
          ...text("Way of releasing", rollout.strategyType),
          ...text(
            "Target",
            rollout.targetName
              ? `${rollout.targetKind ? `${rollout.targetKind}/` : ""}${rollout.targetName}`
              : "",
            true,
          ),
          ...(desiredReplicas > 0
            ? [
                {
                  label: "Stable replicas ready",
                  value: (
                    <Ratio
                      ready={rollout.stableReadyReplicas}
                      total={desiredReplicas}
                      name="stable"
                    />
                  ),
                },
                {
                  label: "Canary replicas ready",
                  value: (
                    <Ratio
                      ready={rollout.canaryReadyReplicas}
                      total={desiredReplicas}
                      name="canary"
                    />
                  ),
                },
              ]
            : []),
          ...text("Stable ReplicaSet", rollout.stableRs, true),
          ...text("Canary ReplicaSet", rollout.canaryRs, true),
          ...text("Previous active ReplicaSet", rollout.previousActiveRs, true),
          ...text("Pod hash", rollout.currentPodHash, true),
          ...text("Auto promote after", seconds(rollout.autoPromotionSeconds)),
          ...text("Scale-down delay", seconds(rollout.scaleDownDelaySeconds)),
          ...text(
            "Mirrored traffic",
            rollout.mirrorPercent > 0 ? `${rollout.mirrorPercent}%` : "",
          ),
          ...text(
            "Observed generation",
            rollout.observedGeneration ? rollout.observedGeneration.toString() : "",
          ),
        ]}
      />

      <div>
        <h3 className="mb-1.5 font-cond text-count leading-6 font-semibold">
          Traffic routing
        </h3>
        {hasRouting ? (
          <Facts
            items={[
              ...text("Router", router?.provider),
              ...text("HTTPRoute", gateway?.httpRoute, true),
              ...text("VirtualService", istio?.virtualService, true),
              ...text(
                "Stable service",
                gateway?.stableService || istio?.stableService,
                true,
              ),
              ...text(
                "Canary service",
                gateway?.canaryService || istio?.canaryService,
                true,
              ),
              ...text("Active service", rollout.activeService, true),
              ...text("Preview service", rollout.previewService, true),
            ]}
          />
        ) : (
          <p className="text-muted-foreground">
            This rollout declares no traffic router, so weight is applied by
            replica count alone.
          </p>
        )}
      </div>

      {rollout.abRoutes.length > 0 ? (
        <div>
          <h3 className="mb-1.5 font-cond text-count leading-6 font-semibold">
            A/B routes
          </h3>
          <ul>
            {rollout.abRoutes.map((route, index) => (
              <li key={`${route.name}-${index}`} className="py-0.5 break-words">
                {route.type ? `${route.type} ` : ""}
                <span className="font-mono">
                  {route.name}
                  {route.value ? ` = ${route.value}` : ""}
                </span>
                {route.service ? ` goes to ${route.service}` : ""}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </div>
  )
}

/** One fact, or none when the object did not carry the field. */
function text(label: string, value: string | undefined, mono = false): Fact[] {
  if (!value) return []
  return [
    { label, value: mono ? <span className="font-mono break-all">{value}</span> : value },
  ]
}

function seconds(value: number): string {
  return value ? `${value}s` : ""
}

/**
 * `ready / total` as one accessible phrase. Read as two numbers in separate
 * elements it announces as "4 4", which is not what it says.
 *
 * Not shown when the total is zero. These are bare proto3 int32s with no
 * field presence, so a rollout that never reported replica counts is
 * indistinguishable from one reporting zero — and "0 / 0" reads as a
 * measurement. `0 / 4` is real information and still renders.
 */
function Ratio({
  ready,
  total,
  name,
}: {
  ready: number
  total: number
  name: string
}) {
  return (
    <span className="tabular-nums">
      <span aria-hidden="true">{`${ready} of ${total}`}</span>
      <span className="sr-only">{`${ready} of ${total} ${name} replicas ready`}</span>
    </span>
  )
}
