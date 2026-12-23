"use client"

import { StatusPill } from "@/components/ui/status-chip"
import type { Rollout } from "@/gen/paprika/v1/api_pb"

import { deriveBlueGreenOverview, type BlueGreenOverview } from "./bluegreen-model"
import { formatDurationMs, type AnalysisRow } from "./rollout-model"
import { SideTrack, Version, type SideState } from "./side-track"

const SIDE: Record<BlueGreenOverview["stage"], SideState> = {
  preview: "live",
  draining: "warm",
  aborted: "idle",
  healthy: "idle",
}

/**
 * Blue-green: everyone is on the live service, and the next version runs
 * beside it until it takes over. After the change-over, the side track is the
 * version from before, kept warm for a while.
 */
export function BlueGreenPreviewBoard({
  rollout,
  analysisRows,
  nowMs,
}: {
  rollout: Rollout
  analysisRows: readonly AnalysisRow[]
  nowMs: number
}) {
  const view = deriveBlueGreenOverview(rollout, analysisRows, nowMs)
  const failed = view.analysisGate.state === "failed"
  const draining = view.stage === "draining"

  return (
    <SideTrack
      state={view.stage === "preview" && failed ? "fail" : SIDE[view.stage]}
      main={
        <Version
          data-testid="bluegreen-active-card"
          name="Everyone"
          facts={[
            <Mono key="svc">{`svc/${view.activeService}`}</Mono>,
            view.activeRs ? (
              <Mono key="rs">{view.activeRs}</Mono>
            ) : (
              "Pod set not reported"
            ),
            `${view.activeReady} of ${view.desiredReplicas} ready`,
          ]}
        />
      }
      side={
        <Version
          data-testid="bluegreen-preview-card"
          name={
            draining
              ? "The version from before, still warm"
              : view.stage === "preview"
                ? "The next version, which nobody sees yet"
                : "Nothing is staged"
          }
          quiet={view.stage !== "preview"}
          facts={
            draining
              ? [
                  <Mono key="rs">{view.previousActiveRs}</Mono>,
                  `${view.previewReady} warm ${view.previewReady === 1 ? "pod" : "pods"}`,
                  `Stands by for svc/${view.activeService}`,
                ]
              : [
                  <Mono key="svc">{`svc/${view.previewService}`}</Mono>,
                  ...(view.stage === "preview"
                    ? [
                        <Mono key="rs">{view.previewRs}</Mono>,
                        `${view.previewReady} of ${view.desiredReplicas} ready`,
                      ]
                    : []),
                ]
          }
        >
          <div className="mt-2 flex flex-wrap items-center gap-x-5 gap-y-1 text-label">
            {view.stage === "preview" ? (
              <StatusPill tone={view.analysisGate.tone} label={view.analysisGate.label} />
            ) : null}
            {timer(view) ? <span>{timer(view)}</span> : null}
          </div>
        </Version>
      }
    >
      {failed ? (
        <p role="alert" className="mt-4 text-label text-status-failed-text">
          <strong className="font-semibold">It can&apos;t go live by itself.</strong>{" "}
          {view.analysisGate.detail ||
            "The checks before it goes live failed. The live service is untouched."}
        </p>
      ) : null}
    </SideTrack>
  )
}

function timer(view: BlueGreenOverview): string {
  if (view.autoPromoteRemainingMs !== null) {
    if (view.analysisGate.state === "failed") return "The timer to go live is stopped"
    return view.autoPromoteRemainingMs === 0
      ? "The wait before it goes live is over"
      : `Goes live by itself in ${formatDurationMs(view.autoPromoteRemainingMs)}`
  }
  if (view.drainRemainingMs !== null) {
    return view.drainRemainingMs === 0
      ? "Its pods are being scaled down"
      : `Switchback window: ${formatDurationMs(view.drainRemainingMs)} left`
  }
  return ""
}

function Mono({ children }: { children: string }) {
  return <span className="font-mono text-note">{children}</span>
}
