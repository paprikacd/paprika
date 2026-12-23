import type {
  EffectInvocationDetail,
  EvaluateEffectSafetyScenarioResponse,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { Facts } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"

import { questionsOf } from "./effect-model"
import { FIELD, Id, plainWords, whenAt } from "./page-bits"

/** The accidents an effect has to come through without doing something twice. */
export const EFFECT_TESTS = [
  { id: "crash_after_mutation_before_persistence", label: "Paprika stops halfway", hint: "It must look for the receipt before it tries again" },
  { id: "desired_state_without_attribution", label: "It is right, but by whom", hint: "Being as wanted is not proof that this run did it" },
  { id: "stale_review_after_wait", label: "Approved, then it changed", hint: "An old approval must not be used on a changed target" },
  { id: "concurrent_target_change", label: "Somebody else was faster", hint: "A target that moved is caught before anything leaves" },
  { id: "cancel_with_active_external_effect", label: "Cancelled on the way", hint: "What already left is kept apart from what undoes it" },
] as const

const NAME = "min-w-0 font-cond text-count leading-6 font-semibold"

export function EffectQuestions({ effect }: { effect: EffectInvocationDetail }) {
  return (
    <ul>
      {questionsOf(effect).map((question) => (
        <li key={question.ask} className="flex gap-3 border-b border-rule py-2 last:border-b-0">
          <StatusGlyph tone={question.mark} className="mt-2 flex-none" />
          <div className="min-w-0">
            <b className={NAME}>{question.ask}</b>
            <p className="text-note text-(--text-secondary)">{question.answer}</p>
          </div>
        </li>
      ))}
    </ul>
  )
}

const POLICY: Record<string, string> = {
  automatic_bounded: "Goes by itself, within its limits",
  require_approval: "A person has to say yes",
  preflight_required: "It has to be checked first",
}

/** Exactly what it was allowed to change, and at which moment. */
export function EffectBinding({ effect }: { effect: EffectInvocationDetail }) {
  const binding = effect.binding
  const items = [
    ...(binding
      ? [
          {
            label: "Target",
            value: [
              `${binding.targetKind} ${binding.targetName}`,
              binding.targetNamespace ? `in ${binding.targetNamespace}` : "",
              binding.targetCluster ? `on ${binding.targetCluster}` : "",
            ]
              .filter(Boolean)
              .join(" "),
          },
          { label: "Revision", value: binding.resourceRevision ? <Id>{binding.resourceRevision}</Id> : "" },
          { label: "Plan", value: binding.planHash ? <Id>{binding.planHash}</Id> : "" },
          {
            label: "Ran in",
            value: binding.jobExecutionNamespace ? <Id>{binding.jobExecutionNamespace}</Id> : "Paprika itself",
          },
          { label: "Needs", value: POLICY[binding.executionPolicy] ?? plainWords(binding.executionPolicy) },
          {
            label: "To undo",
            value: binding.rollbackBinding ? `Put back ${binding.rollbackBinding.restoreRelease}` : "",
          },
        ]
      : []),
    { label: "Written down", value: effect.intentPersisted ? "Yes, before it left" : "No" },
    { label: "Run", value: effect.runId ? <><Id>{effect.runId}</Id>, {effect.stepName}</> : "" },
    { label: "Last heard", value: whenAt(effect.updatedAtUnixMs) },
    { label: "Id", value: <Id>{effect.invocationId}</Id> },
  ].filter((item) => item.value)
  return <Facts items={items} className="pt-2" />
}

export function EffectDecisions({
  effect,
  notices,
}: {
  effect: EffectInvocationDetail
  notices: readonly string[]
}) {
  return (
    <>
      {effect.reconciliations.length === 0 ? (
        <p className="pt-2 text-(--text-secondary)">Nothing had to be decided.</p>
      ) : (
        <ul>
          {effect.reconciliations.map((decision, index) => (
            <li key={index} className="border-b border-rule py-2.5 last:border-b-0">
              <p>{decision.summary}</p>
              <p className="text-note text-muted-foreground">
                {[
                  whenAt(decision.recordedAtUnixMs),
                  decision.safeToTransportRetry ? "safe to send again" : "not safe to send again",
                ]
                  .filter(Boolean)
                  .join(", ")}
              </p>
            </li>
          ))}
        </ul>
      )}
      <div className="grid gap-1.5 pt-4 text-note text-muted-foreground">
        {notices.map((notice) => (
          <p key={notice}>{notice}</p>
        ))}
      </div>
    </>
  )
}

const NEXT: Record<string, string> = {
  transport_retry: "It may be sent again",
  new_user_execution_required: "It needs a new run",
  blocked: "Do not try again yet",
}

/** Whether another try is safe, why, and the key that keeps it from happening twice. */
export function EffectRetry({ effect }: { effect: EffectInvocationDetail }) {
  const retry = effect.retryClassification
  return (
    <>
      {retry ? (
        <>
          <p className="font-medium">
            {NEXT[retry.nextTriggerKind] ?? plainWords(retry.nextTriggerKind)}
          </p>
          <p className="text-(--text-secondary)">{retry.reason}</p>
        </>
      ) : (
        <p className="text-(--text-secondary)">Paprika has not said whether it may be sent again.</p>
      )}
      <Facts
        className="pt-4 text-note"
        items={[
          { label: "Key", value: <Id>{effect.operationKey}</Id> },
          ...(retry
            ? [
                { label: "Tries left", value: String(retry.remainingAttempts) },
                { label: "Same key", value: retry.reusesOperationKey ? "Yes, so it can't happen twice" : "No" },
              ]
            : []),
        ]}
      />
    </>
  )
}

export interface Found {
  receipt: boolean
  receiptId: string
  asWanted: boolean
  notApplied: boolean
}

/** What a person found out about an effect that never answered. */
export function SettleForm({
  found,
  onChange,
  busy,
  working,
  onSettle,
}: {
  found: Found
  onChange: (next: Found) => void
  busy: boolean
  working: boolean
  onSettle: () => void
}) {
  const boxes = [
    { key: "receipt" as const, label: "A receipt with the same key" },
    { key: "asWanted" as const, label: "The target is as wanted" },
    { key: "notApplied" as const, label: "The other side says nothing was applied" },
  ]
  return (
    <form
      className="grid gap-2"
      onSubmit={(event) => {
        event.preventDefault()
        onSettle()
      }}
    >
      <p className="text-(--text-secondary)">A blind second try could do it twice. What did you find?</p>
      {boxes.map((box) => (
        <label key={box.key} className="flex cursor-pointer items-center gap-2.5 pointer-coarse:min-h-11">
          <input
            type="checkbox"
            checked={found[box.key]}
            onChange={(event) => onChange({ ...found, [box.key]: event.target.checked })}
            className="size-4 accent-line"
          />
          {box.label}
        </label>
      ))}
      <div className="flex flex-wrap gap-2.5 pt-1">
        <input
          type="text"
          aria-label="Receipt id, if there is one"
          placeholder="Receipt id"
          value={found.receiptId}
          onChange={(event) => onChange({ ...found, receiptId: event.target.value })}
          className={`${FIELD} w-auto flex-1 basis-44 font-mono text-note`}
        />
        <ConsoleButton type="submit" tone="primary" disabled={busy}>
          {working ? "Settling it" : "Settle it"}
        </ConsoleButton>
      </div>
      <p className="text-note text-muted-foreground">Tick only what you saw yourself.</p>
    </form>
  )
}

/** Made-up effects that show nothing is ever done twice. */
export function EffectTests({
  results,
  open,
  busy,
  onRun,
}: {
  results: Readonly<Record<string, EvaluateEffectSafetyScenarioResponse>>
  open: string
  busy: string | null
  onRun: (scenario: string) => void
}) {
  return (
    <>
      <p className="pb-1 text-(--text-secondary)">
        Five made-up accidents. No cluster is touched.
      </p>
      <ul>
        {EFFECT_TESTS.map((test) => {
          const result = results[test.id]
          const on = open === test.id
          return (
            <li key={test.id} className="border-b border-rule last:border-b-0">
              <button
                type="button"
                aria-pressed={on}
                disabled={busy !== null}
                onClick={() => onRun(test.id)}
                className="group flex min-h-11 w-full cursor-pointer items-center gap-4 py-2 text-left"
              >
                <b
                  className={`${NAME} mr-auto underline-offset-4 group-hover:underline ${on ? "underline decoration-[3px]" : ""}`}
                >
                  {test.label}
                </b>
                {result ? (
                  <StatusPill
                    tone={result.passedInvariants && result.namespaceIsolated ? "healthy" : "failed"}
                    label={result.passedInvariants && result.namespaceIsolated ? "Held" : "Did not hold"}
                  />
                ) : (
                  <span className="text-note text-muted-foreground">
                    {busy === test.id ? "Trying" : "Try it"}
                  </span>
                )}
              </button>
              {on && result ? (
                <div data-testid="effect-safety-scenario" className="pb-3">
                  <p className="text-(--text-secondary)">{result.summary}</p>
                  <ul className="list-disc pt-1 pl-4 text-note text-(--text-secondary)">
                    {result.assertions.map((line, index) => (
                      <li key={index}>{line}</li>
                    ))}
                    <li>
                      {result.namespaceIsolated
                        ? "The job kept to a namespace of its own"
                        : "The job ran in the namespace it was changing"}
                    </li>
                  </ul>
                  {result.compensation ? (
                    <p className="pt-1 text-note text-(--text-secondary)">
                      What undoes it is an effect of its own: <Id>{result.compensation.invocationId}</Id>,
                      key <Id>{result.compensation.operationKey}</Id>.
                    </p>
                  ) : null}
                </div>
              ) : (
                <p className="-mt-1 pb-2.5 text-note text-muted-foreground">{test.hint}</p>
              )}
            </li>
          )
        })}
      </ul>
    </>
  )
}
