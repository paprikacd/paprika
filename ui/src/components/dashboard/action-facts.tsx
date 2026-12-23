import type {
  WorkflowActionContractSpec,
  WorkflowActionFixtureResult,
  WorkflowActionUsageRef,
  WorkflowActionVersion,
} from "@/gen/paprika/v1/api_pb"
import { Facts } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

import { Code, Id, More, plainWords, whenAt } from "./page-bits"

/** The tries every action has to stand up to. */
export const TRIES = [
  { value: "valid_change", label: "Good values", hint: "Everything fits and the target can be reached" },
  { value: "incompatible_binding", label: "Wrong type", hint: "A value of the wrong kind has to be stopped" },
  { value: "unavailable_connection", label: "No connection", hint: "Without a connection nothing may be sent" },
  { value: "stale_target", label: "Target moved", hint: "Somebody changed the target in the meantime" },
  { value: "lost_response", label: "Lost answer", hint: "It was sent, and no answer came back" },
]

export function tryWords(result: WorkflowActionFixtureResult): { tone: StatusTone; label: string } {
  switch (result.outcome) {
    case "passed":
      return { tone: "healthy", label: "It would work" }
    case "uncertain_reconcile_required":
      return { tone: "degraded", label: "It would look before trying again" }
    case "conflict_stale_target":
      return { tone: "degraded", label: "The target moved" }
    default:
      return { tone: "failed", label: plainWords(result.outcome) }
  }
}

const POLICY: Record<string, string> = {
  refresh_and_replan: "Looks again and makes a new plan",
  fail: "Stops and changes nothing",
  require_approval: "Asks a person",
  reconcile_target_before_retry: "Looks at the target before trying again",
  inspect_operation_receipt: "Looks for the receipt before trying again",
  none: "Nothing to do, it only reads",
}

const policy = (value: string | undefined, missing: string) =>
  value ? (POLICY[value] ?? plainWords(value)) : missing

/** What an action holds itself to, in words. */
export function ActionPromises({ spec }: { spec: WorkflowActionContractSpec }) {
  const can = spec.capabilities
  const binding = spec.targetBinding
  const items = [
    { label: "Does", value: spec.effectSummary || plainWords(spec.effectType) },
    { label: "May touch", value: binding?.permittedTargetKinds.join(", ") },
    { label: "Needs first", value: binding?.preconditionFields.join(", ") || "Nothing" },
    { label: "If it moved", value: policy(binding?.onTargetConflict, "Stops and changes nothing") },
    {
      label: "Stops after",
      value: can?.timeoutSeconds
        ? `${can.timeoutSeconds} s${can.asyncDetail ? `. ${can.asyncDetail}` : ""}`
        : undefined,
    },
    {
      label: "Tries",
      value: can?.maxAttempts
        ? `${can.maxAttempts}${can.retryClassification ? `, ${plainWords(can.retryClassification).toLowerCase()}` : ""}`
        : undefined,
    },
    {
      label: "Never twice",
      value: can?.operationKeyTemplate ? <Id>{can.operationKeyTemplate}</Id> : undefined,
    },
    { label: "Lost answer", value: policy(can?.reconciliation, "") },
    {
      label: "Proof",
      value:
        spec.verificationRules.length > 0
          ? spec.verificationRules.map((rule) => (
              <span key={rule.name} className="block">
                <Id>{rule.observedKey}</Id> {plainWords(rule.operator).toLowerCase()}{" "}
                <Id>{rule.expectedRef}</Id>
              </span>
            ))
          : can?.verification
            ? plainWords(can.verification)
            : undefined,
    },
    {
      label: "If you cancel",
      value: can?.cancellation
        ? can.cancellationDetail || plainWords(can.cancellation)
        : undefined,
    },
    {
      label: "To undo",
      value: can?.compensation?.supported ? (
        <Id>{can.compensation.compensationActionId}</Id>
      ) : (
        "Nothing is offered"
      ),
    },
    {
      label: "Not promised",
      value: can?.recoveryBoundaryNotice || "That the incident is over. The workflow checks that.",
    },
  ].filter((item) => item.value)
  return <Facts items={items} className="pt-1" />
}

/** Where it comes from, what it may read, and how a job hands things over. */
export function ActionSetup({
  spec,
  canonicalJson,
  credentialNotice,
  transportNotice,
}: {
  spec: WorkflowActionContractSpec
  canonicalJson: string
  credentialNotice: string
  transportNotice: string
}) {
  const job = spec.jobTransport
  return (
    <>
      {spec.description ? <p className="pt-1">{spec.description}</p> : null}
      <Facts
        className="pt-3"
        items={[
          { label: "Runs as", value: plainWords(spec.executor) },
          { label: "Code", value: <Id>{spec.implementationIdentity}</Id> },
          {
            label: "Secrets",
            value:
              spec.credentials.length === 0
                ? "None"
                : spec.credentials.map((credential) => (
                    <span key={credential.refName} className="block">
                      {credential.refName}, <Id>{credential.secretRef}</Id>, may{" "}
                      <Id>{credential.requiredPermission}</Id>
                    </span>
                  )),
          },
          ...(job
            ? [
                { label: "Image", value: <Id>{job.pinnedImage}</Id> },
                { label: "Reads from", value: <><Id>{job.inputPath}</Id>, {plainWords(job.inputMode).toLowerCase()}</> },
                { label: "Writes to", value: <><Id>{job.outputPath}</Id>, {plainWords(job.outputMode).toLowerCase()}</> },
              ]
            : []),
        ]}
      />
      <p className="pt-3 text-note text-muted-foreground">
        {credentialNotice} {job ? job.dataTransportNotice || transportNotice : ""}
      </p>
      {canonicalJson ? (
        <More label="Show it as text" className="pt-1">
          <Code>{canonicalJson}</Code>
        </More>
      ) : null}
    </>
  )
}

export function ActionTests({
  results,
  running,
  notice,
  onRun,
  onRunAll,
}: {
  results: Readonly<Record<string, WorkflowActionFixtureResult>>
  running: boolean
  notice: string
  onRun: (scenario: string) => void
  onRunAll: () => void
}) {
  return (
    <>
      <ul>
        {TRIES.map((item) => {
          const result = results[item.value]
          const words = result ? tryWords(result) : null
          return (
            <li
              key={item.value}
              className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-rule py-2.5"
            >
              <span className="mr-auto min-w-0 flex-1 basis-52">
                <b className="block font-cond text-count leading-6 font-semibold">{item.label}</b>
                <span className="block text-note text-muted-foreground">
                  {result?.summary || item.hint}
                </span>
              </span>
              <StatusPill tone={words?.tone ?? "pending"} label={words?.label ?? "Not tried"} />
              <ConsoleButton
                aria-label={`Try ${item.label.toLowerCase()}`}
                disabled={running}
                onClick={() => onRun(item.value)}
              >
                Try
              </ConsoleButton>
            </li>
          )
        })}
      </ul>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-3">
        <ConsoleButton disabled={running} onClick={onRunAll}>
          {running ? "Trying" : "Try all five"}
        </ConsoleButton>
        <span className="min-w-0 flex-1 text-note text-muted-foreground">{notice}</span>
      </div>
    </>
  )
}

export function ActionVersions({
  versions,
  onLook,
}: {
  versions: readonly WorkflowActionVersion[]
  onLook: (version: number) => void
}) {
  if (versions.length === 0) {
    return <p className="pt-1 text-(--text-secondary)">Nothing is published yet.</p>
  }
  return (
    <ul>
      {[...versions].reverse().map((version) => (
        <li
          key={version.version}
          className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-rule py-2.5 last:border-b-0"
        >
          <span className="mr-auto min-w-0">
            <b className="font-cond text-count leading-6 font-semibold">Version {version.version}</b>
            <span className="block text-(--text-secondary)">{version.summary}</span>
            <span className="block text-note text-muted-foreground">
              {[whenAt(version.publishedAtUnixMs), version.publishedBy].filter(Boolean).join(", by ")}{" "}
              <Id>{version.digest.slice(0, 22)}</Id>
            </span>
          </span>
          <ConsoleButton
            aria-label={`Look at version ${version.version}`}
            onClick={() => onLook(version.version)}
          >
            Look
          </ConsoleButton>
        </li>
      ))}
    </ul>
  )
}

export function ActionUsedBy({ usedBy }: { usedBy: readonly WorkflowActionUsageRef[] }) {
  if (usedBy.length === 0) {
    return <p className="pt-1 text-(--text-secondary)">No workflow uses it yet.</p>
  }
  return (
    <ul>
      {usedBy.map((use) => (
        <li
          key={`${use.namespace}/${use.name}/${use.stepName}`}
          className="flex flex-wrap items-baseline gap-x-4 border-b border-rule py-2.5 last:border-b-0"
        >
          <span className="mr-auto min-w-0">
            <b className="font-medium">{use.name}</b>{" "}
            <span className="text-note text-muted-foreground">
              {plainWords(use.kind).toLowerCase()} in {use.namespace}, step {use.stepName}
            </span>
          </span>
          <span className="text-note text-muted-foreground">version {use.pinnedVersion}</span>
        </li>
      ))}
    </ul>
  )
}

/** What the pretend run found, and the answer it would have given. */
export function TryResult({
  result,
  notice,
}: {
  result: WorkflowActionFixtureResult | null
  notice: string
}) {
  if (!result) return <p className="pt-1 text-(--text-secondary)">Nothing was tried yet.</p>
  const preview = result.preview
  const answer = result.syntheticResultJson || result.sanitizedReceiptJson
  const moved = preview?.observedRevision && preview.observedRevision !== preview.expectedRevision
  return (
    <div className="grid gap-3">
      <p className="text-(--text-secondary)">{result.summary}</p>
      {result.validationIssues.length > 0 ? (
        <ul className="text-status-failed-text">
          {result.validationIssues.map((issue, index) => (
            <li key={`${issue.code}-${index}`}>
              {issue.field ? `${issue.field}: ` : ""}
              {issue.message}
            </li>
          ))}
        </ul>
      ) : null}
      {preview ? (
        <div>
          <p className="text-note">
            {preview.targetKind} <Id>{preview.targetRef}</Id>
            {preview.expectedRevision ? (
              <>
                , at <Id>{preview.expectedRevision}</Id>
              </>
            ) : null}
            {moved ? (
              <span className="text-status-degraded-text">
                , but it is now at <Id>{preview.observedRevision}</Id>
              </span>
            ) : null}
          </p>
          {preview.diffLines.length > 0 ? (
            <div className="mt-1.5 bg-inset py-2 font-mono text-meta leading-5">
              {preview.diffLines.map((line, index) => (
                <div
                  key={index}
                  className={cn(
                    "px-3.5 break-words whitespace-pre-wrap",
                    line.startsWith("-")
                      ? "text-diff-del-text line-through"
                      : "bg-diff-add-bg text-diff-add-text",
                  )}
                >
                  {line}
                </div>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}
      {answer ? <Code>{answer}</Code> : <p>It would give nothing back.</p>}
      {result.downstreamBindings.length > 0 ? (
        <p className="text-note text-(--text-secondary)">
          {result.downstreamBindings
            .map((binding) => `${binding.fieldName} ${binding.bound ? "goes on to the next step" : "is held back"}`)
            .join(", ")}
          .
        </p>
      ) : null}
      <p className="text-note text-muted-foreground">
        {notice}
        {result.credentialsRedacted ? " Secrets are left out." : ""}
      </p>
    </div>
  )
}
