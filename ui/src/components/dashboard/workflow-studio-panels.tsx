"use client"

import type {
  ProposeWorkflowDiffResponse,
  TestWorkflowDraftResponse,
  WorkflowDefinitionDetail,
  WorkflowGraphSpecProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { Seg } from "@/components/ui/seg"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import { cn } from "@/lib/utils"

import { FIELD, Id, plainWords, workflowMark } from "./page-bits"
import { ViewTabs } from "./view-tabs"
import { PIECES, PieceIcon, nodeSubtitle, pieceLabel, type PieceKind } from "./workflow-studio-canvas"

export type Answer = "true" | "false" | "unknown"
export type LowerView = "checks" | "test" | "versions"

/** The pieces that can be added, without having to drag any of them. */
export function PiecePalette({ onAdd }: { onAdd: (kind: PieceKind) => void }) {
  return (
    <div
      role="group"
      aria-label="Add a piece"
      className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-rule py-2"
    >
      <span className="mr-2 text-note text-muted-foreground">Add a piece</span>
      {PIECES.map(({ kind, label }) => (
        <button
          key={kind}
          type="button"
          aria-label={`Add ${label.toLowerCase()}`}
          onClick={() => onAdd(kind)}
          className="flex min-h-11 cursor-pointer items-center gap-1.5 rounded-[4px] pr-2.5 text-note font-medium hover:bg-inset"
        >
          <PieceIcon kind={kind} />
          {label}
        </button>
      ))}
    </div>
  )
}

/** The same workflow as a list, in order. */
export function PieceList({
  draft,
  selectedId,
  wrongIds,
  readOnly,
  onSelect,
  onReorder,
  onRemove,
}: {
  draft: WorkflowGraphSpecProto
  selectedId: string | null
  wrongIds: ReadonlySet<string>
  readOnly: boolean
  onSelect: (nodeId: string) => void
  onReorder: (nodeId: string, direction: -1 | 1) => void
  onRemove: (nodeId: string) => void
}) {
  return (
    <ol data-testid="workflow-studio-outline">
      {draft.nodes.map((node, index) => {
        const on = selectedId === node.id
        const ways = node.condition
          ? `yes to ${node.condition.trueTarget || "nothing"}, no to ${node.condition.falseTarget || "nothing"}, can't tell to ${node.condition.unknownTarget || "nothing"}`
          : ""
        return (
          <li
            key={node.id}
            className={cn(
              "flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-rule py-2 last:border-b-0",
              on && "bg-selected",
            )}
          >
            <span className="w-6 flex-none text-right text-note text-muted-foreground tabular-nums">
              {index + 1}
            </span>
            <PieceIcon kind={node.kind} />
            <div className="min-w-0 flex-1 basis-48">
              <button
                type="button"
                aria-pressed={on}
                onClick={() => onSelect(node.id)}
                className="cursor-pointer text-left font-cond text-count leading-6 font-semibold hover:underline"
              >
                {node.title || node.id}
              </button>
              <p className="text-note break-words text-muted-foreground">
                <Id>{node.id}</Id>,{" "}
                {[
                  pieceLabel(node.kind),
                  node.actionRef || node.condition ? nodeSubtitle(node) : "",
                  node.dependsOn.length > 0 ? `after ${node.dependsOn.join(", ")}` : "",
                  ways,
                ]
                  .filter(Boolean)
                  .join(", ")}
              </p>
            </div>
            {wrongIds.has(node.id) ? <StatusPill tone="degraded" label="Needs a fix" /> : null}
            {readOnly ? null : (
              <span className="flex">
                <ConsoleButton
                  tone="quiet"
                  aria-label={`Move ${node.id} up`}
                  disabled={index === 0}
                  onClick={() => onReorder(node.id, -1)}
                >
                  Up
                </ConsoleButton>
                <ConsoleButton
                  tone="quiet"
                  aria-label={`Move ${node.id} down`}
                  disabled={index === draft.nodes.length - 1}
                  onClick={() => onReorder(node.id, 1)}
                >
                  Down
                </ConsoleButton>
                <ConsoleButton
                  tone="quiet"
                  aria-label={`Take out ${node.id}`}
                  onClick={() => onRemove(node.id)}
                >
                  Remove
                </ConsoleButton>
              </span>
            )}
          </li>
        )
      })}
    </ol>
  )
}

/** Ask for a change in words, look at it, then take it or leave it. */
export function ChangeByWords({
  prompt,
  onPrompt,
  busy,
  disabled,
  proposal,
  onPropose,
  onApply,
  onDiscard,
}: {
  prompt: string
  onPrompt: (value: string) => void
  busy: boolean
  disabled: boolean
  proposal: ProposeWorkflowDiffResponse | null
  onPropose: () => void
  onApply: () => void
  onDiscard: () => void
}) {
  return (
    <Section title="Say what to change">
      <div className="flex flex-wrap gap-2.5 pt-1.5">
        <input
          type="text"
          aria-label="Say what to change"
          value={prompt}
          onChange={(event) => onPrompt(event.target.value)}
          placeholder="Ask somebody before it changes anything"
          className={cn(FIELD, "min-w-[200px] flex-1")}
        />
        <ConsoleButton disabled={disabled || !prompt.trim()} onClick={onPropose}>
          {busy ? "Drafting" : "Draft it"}
        </ConsoleButton>
      </div>
      {proposal ? (
        <div data-testid="workflow-ai-proposal" className="pt-3">
          <p>{proposal.summary}</p>
          <ul>
            {proposal.changes.map((change, index) => (
              <li
                key={`${change.targetId}-${index}`}
                className="flex flex-wrap items-baseline gap-x-4 border-b border-rule py-2"
              >
                <span className="mr-auto min-w-0">
                  {change.summary}{" "}
                  <span className="text-note text-muted-foreground">
                    {change.operation} {change.category} <Id>{change.targetId}</Id>
                  </span>
                  {change.detail ? (
                    <span className="block text-note text-muted-foreground">{change.detail}</span>
                  ) : null}
                </span>
                {change.riskLevel ? (
                  <span className="text-note text-muted-foreground">{change.riskLevel} risk</span>
                ) : null}
              </li>
            ))}
          </ul>
          <div className="flex flex-wrap gap-2.5 pt-3">
            <ConsoleButton onClick={onApply}>Take it into the draft</ConsoleButton>
            <ConsoleButton tone="quiet" onClick={onDiscard}>
              Leave it
            </ConsoleButton>
          </div>
          <p className="pt-2 text-note text-muted-foreground">
            {proposal.boundaryNotice} <Id>{proposal.proposalId}</Id>, on draft{" "}
            {proposal.baseDraftRevision}.
          </p>
        </div>
      ) : (
        <p className="pt-2.5 text-note text-muted-foreground">
          You see every change before you take it, and it only ever touches the draft.
        </p>
      )}
    </Section>
  )
}

/** What is wrong with the draft, how it would run, and what is published. */
export function ChecksTestVersions({
  view,
  onView,
  detail,
  testPreview,
  testBranch,
  onTest,
  onSelect,
}: {
  view: LowerView
  onView: (view: LowerView) => void
  detail: WorkflowDefinitionDetail
  testPreview: TestWorkflowDraftResponse | null
  testBranch: Answer
  onTest: (branch: Answer) => void
  onSelect: (nodeId: string) => void
}) {
  const diagnostics = detail.draftValidation?.diagnostics ?? []
  return (
    <section aria-label="Checks, test and versions" className="min-w-0 border-t-2 border-line pt-1">
      <ViewTabs
        label="About this draft"
        tabs={[
          { value: "checks", label: "Checks", count: diagnostics.length },
          { value: "test", label: "Test" },
          { value: "versions", label: "Versions", count: detail.publishedVersions.length },
        ]}
        value={view}
        onValueChange={onView}
        className="gap-5"
      />

      {view === "checks" ? (
        diagnostics.length === 0 ? (
          <p className="pt-2 text-(--text-secondary)">
            Everything fits: names, action versions, the order, what each piece is given, and a way
            out for every answer.
          </p>
        ) : (
          <ul>
            {diagnostics.map((item, index) => (
              <li
                key={`${item.code}-${index}`}
                className="flex items-center gap-2.5 border-b border-rule py-2 last:border-b-0"
              >
                <StatusGlyph tone="degraded" label="Needs a fix" />
                <span className="mr-auto min-w-0">
                  {item.message} <Id className="text-muted-foreground">{item.code}</Id>
                </span>
                {item.nodeId ? (
                  <ConsoleButton onClick={() => onSelect(item.nodeId)}>Show me</ConsoleButton>
                ) : null}
              </li>
            ))}
          </ul>
        )
      ) : null}

      {view === "test" ? (
        <div data-testid="workflow-test-preview" className="pt-2">
          <div className="flex flex-wrap items-center gap-3">
            <span className="text-note text-(--text-secondary)">If the answer is</span>
            <Seg
              label="Answer to try"
              options={[
                { value: "true", label: "Yes" },
                { value: "false", label: "No" },
                { value: "unknown", label: "Can't tell" },
              ]}
              value={testBranch}
              onValueChange={onTest}
            />
          </div>
          {testPreview ? (
            <>
              <p className="pt-2 text-note text-(--text-secondary)">
                {testPreview.safetyNotice}. Draft {testPreview.draftRevision}, and real calls were{" "}
                {testPreview.productionBlocked ? "blocked" : "not blocked"}.
              </p>
              <ul>
                {testPreview.steps.map((step) => (
                  <li
                    key={step.nodeId}
                    className="flex flex-wrap items-baseline gap-x-4 border-b border-rule py-2 last:border-b-0"
                  >
                    <span className="mr-auto min-w-0">
                      <Id className="font-medium">{step.nodeId}</Id>{" "}
                      <span className="text-(--text-secondary)">{step.summary}</span>
                    </span>
                    <StatusPill
                      tone={workflowMark(step.status === "skipped_branch" ? "skipped" : step.status)}
                      label={
                        step.status === "stubbed_ok"
                          ? step.effectStubbed
                            ? "Pretended"
                            : "Fine"
                          : step.status === "skipped_branch"
                            ? "Not on this way"
                            : plainWords(step.status)
                      }
                    />
                  </li>
                ))}
              </ul>
            </>
          ) : (
            <p className="pt-2 text-(--text-secondary)">
              A test walks the draft and pretends every change. Pick an answer to start one.
            </p>
          )}
        </div>
      ) : null}

      {view === "versions" ? (
        detail.publishedVersions.length === 0 ? (
          <p className="pt-2 text-(--text-secondary)">Nothing is published yet.</p>
        ) : (
          <ul>
            {[...detail.publishedVersions].reverse().map((version) => (
              <li
                key={version.version}
                className="flex flex-wrap items-baseline gap-x-4 border-b border-rule py-2 last:border-b-0"
              >
                <b className="font-cond text-count leading-6 font-semibold">
                  Version {version.version}
                </b>
                <span className="mr-auto min-w-0 text-(--text-secondary)">
                  {version.releaseNote}
                </span>
                <Id className="text-muted-foreground">{version.digest.slice(0, 22)}</Id>
              </li>
            ))}
          </ul>
        )
      ) : null}
    </section>
  )
}
