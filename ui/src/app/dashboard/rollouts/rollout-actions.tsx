"use client"

import { Code, ConnectError } from "@connectrpc/connect"
import { useCallback, useId, useState } from "react"

import type { Rollout } from "@/gen/paprika/v1/api_pb"
import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"

import { SETTLED_PHASES } from "./bluegreen-model"
import { canPromote, nextStepWeight } from "./rollout-model"
import type { RolloutConsoleClient } from "./rollout-queries"

export interface ActionReport {
  text: string
  kind: "ok" | "unsupported" | "error"
}

export interface RolloutActionRunner {
  pending: string | null
  report: ActionReport | null
  unsupported: Readonly<Record<string, boolean>>
  run: (key: string, label: string, call: () => Promise<unknown>) => Promise<void>
}

/**
 * Runs one control-plane mutation at a time and remembers what came back.
 *
 * `Unimplemented` is handled as its own outcome rather than folded into
 * "failed", because the two mean different things to an operator: one is a
 * request the control plane refused, the other is a capability it does not
 * have. Neither is ever reported as success, and neither leaves the control
 * looking as though it worked.
 */
export function useRolloutAction(
  onCompleted?: () => void | Promise<unknown>,
): RolloutActionRunner {
  const [pending, setPending] = useState<string | null>(null)
  const [report, setReport] = useState<ActionReport | null>(null)
  const [unsupported, setUnsupported] = useState<Record<string, boolean>>({})

  const run = useCallback(
    async (key: string, label: string, call: () => Promise<unknown>) => {
      setPending(key)
      setReport(null)
      try {
        await call()
        setReport({
          text: `${label} accepted by the control plane.`,
          kind: "ok",
        })
        await onCompleted?.()
      } catch (error) {
        const failure = ConnectError.from(error)
        if (failure.code === Code.Unimplemented) {
          setUnsupported((previous) => ({ ...previous, [key]: true }))
          setReport({
            text: `${label} is not available on this control plane yet. No change was made.`,
            kind: "unsupported",
          })
          return
        }
        setReport({
          text: `${label} failed. ${failure.rawMessage || "The control plane rejected the request."}`,
          kind: "error",
        })
      } finally {
        setPending(null)
      }
    },
    [onCompleted],
  )

  return { pending, report, unsupported, run }
}

/** The live region every action reports into. */
export function ActionStatus({
  id,
  report,
  className,
}: {
  id: string
  report: ActionReport | null
  className?: string
}) {
  return (
    <p
      id={id}
      role="status"
      aria-live="polite"
      className={cn(
        "text-reason",
        report?.kind === "error" && "text-status-failed-text",
        report?.kind === "unsupported" && "text-status-degraded-text",
        report?.kind === "ok" && "text-status-healthy-text",
        !report && "sr-only",
        report && className,
      )}
    >
      {report?.text ?? ""}
    </p>
  )
}

/**
 * Promote and abort are implemented. Hold and resume may not be: a control
 * plane without them answers `Unimplemented`. The button still exists, because
 * hiding it would misstate the product, but pressing it says plainly that
 * nothing happened, and from then on it is off.
 *
 * Going back asks once more in place, since it moves everyone's traffic.
 */
export function RolloutActions({
  client,
  rollout,
  onCompleted,
}: {
  client: RolloutConsoleClient
  rollout: Rollout
  onCompleted?: () => void | Promise<unknown>
}) {
  const statusId = useId()
  const { pending, report, unsupported, run } = useRolloutAction(onCompleted)
  const [asking, setAsking] = useState(false)

  const target = { namespace: rollout.namespace, name: rollout.name }
  const settled = SETTLED_PHASES.has(rollout.phase)
  const isBlueGreen = rollout.strategyType === "BlueGreen"
  // Its preview went live, and the version from before is still warm.
  const canSwitchBack = isBlueGreen && Boolean(rollout.previousActiveRs)
  const nextWeight = nextStepWeight(rollout)
  const promoteLabel =
    isBlueGreen && rollout.canaryRs
      ? "Promote preview"
      : nextWeight === undefined
        ? "Promote"
        : `Promote to ${nextWeight}%`
  const abortLabel = canSwitchBack ? "Switch back" : "Roll back"
  const abortQuestion = canSwitchBack
    ? `Switch ${rollout.activeService || "the active service"} back to ${rollout.previousActiveRs}?`
    : "Stop this rollout and send all traffic back to the version from before?"
  const holdKey = rollout.paused ? "resume" : "hold"
  const holdLabel = rollout.paused ? "Resume" : "Hold"
  const holdUnavailable = unsupported[holdKey] === true
  const busy = pending !== null
  const describedBy = report ? statusId : undefined

  return (
    <>
      {asking ? (
        <div
          role="group"
          aria-label={abortLabel}
          className="flex flex-wrap items-center gap-2.5"
        >
          <p className="max-w-[38ch] text-label">{abortQuestion}</p>
          <ConsoleButton onClick={() => setAsking(false)}>Keep going</ConsoleButton>
          <ConsoleButton
            tone="primary"
            autoFocus
            disabled={busy}
            onClick={() => {
              setAsking(false)
              void run("abort", abortLabel, () => client.abortRollout(target))
            }}
          >
            {abortLabel}
          </ConsoleButton>
        </div>
      ) : (
        <>
          {!settled || canSwitchBack ? (
            <ConsoleButton
              tone="destructive"
              disabled={busy}
              aria-describedby={describedBy}
              onClick={() => setAsking(true)}
            >
              {abortLabel}
            </ConsoleButton>
          ) : null}
          {settled ? null : (
            <>
              <ConsoleButton
                disabled={busy || holdUnavailable}
                title={
                  holdUnavailable
                    ? "Not available on this control plane yet."
                    : undefined
                }
                aria-describedby={describedBy}
                onClick={() =>
                  void run(holdKey, holdLabel, () =>
                    rollout.paused
                      ? client.resumeRollout(target)
                      : client.holdRollout(target),
                  )
                }
              >
                {holdLabel}
              </ConsoleButton>
              {canSwitchBack || !canPromote(rollout) ? null : (
                <ConsoleButton
                  tone="primary"
                  disabled={busy}
                  aria-describedby={describedBy}
                  onClick={() =>
                    void run("promote", promoteLabel, () =>
                      client.promoteRollout(target),
                    )
                  }
                >
                  {promoteLabel}
                </ConsoleButton>
              )}
            </>
          )}
        </>
      )}
      <ActionStatus id={statusId} report={report} className="w-full" />
    </>
  )
}
