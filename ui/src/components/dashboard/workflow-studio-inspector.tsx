"use client"

import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp } from "lucide-react"

import {
  ConditionNodeConfigProto,
  NodeInputBindingProto,
  PinnedActionAllowlistEntry,
  type WorkflowGraphSpecProto,
  type WorkflowNodeSpecProto,
} from "@/gen/paprika/workflows/v1/workflows_pb"
import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"

import { FIELD, Id, Labelled } from "./page-bits"
import { PieceIcon, pieceLabel } from "./workflow-studio-canvas"

const FIELD_TYPES = [
  "string",
  "integer",
  "number",
  "boolean",
  "resource_ref",
  "object",
  "array",
  "duration",
] as const

const WAYS = [
  { field: "trueTarget", label: "If yes, goes to" },
  { field: "falseTarget", label: "If no, goes to" },
  { field: "unknownTarget", label: "If it can't tell, goes to" },
] as const

const MOVES = [
  { label: "Move left", dx: -20, dy: 0, Icon: ArrowLeft },
  { label: "Move up", dx: 0, dy: -20, Icon: ArrowUp },
  { label: "Move down", dx: 0, dy: 20, Icon: ArrowDown },
  { label: "Move right", dx: 20, dy: 0, Icon: ArrowRight },
] as const

/** The piece that is picked: its name, what it asks or runs, and what it comes after. */
export function WorkflowPieceInspector({
  node,
  draft,
  readOnly,
  onEdit,
  onToggleUpstream,
  onNudge,
  onRemove,
}: {
  node: WorkflowNodeSpecProto
  draft: WorkflowGraphSpecProto
  readOnly: boolean
  onEdit: (change: (node: WorkflowNodeSpecProto) => void) => void
  onToggleUpstream: (upstreamId: string) => void
  onNudge: (dx: number, dy: number) => void
  onRemove: () => void
}) {
  const others = draft.nodes.filter((other) => other.id !== node.id)

  const editAction = (change: Partial<PinnedActionAllowlistEntry>) =>
    onEdit((target) => {
      target.actionRef = new PinnedActionAllowlistEntry({ ...target.actionRef, ...change })
    })
  const editChoice = (change: Partial<ConditionNodeConfigProto>) =>
    onEdit((target) => {
      target.condition = new ConditionNodeConfigProto({ ...target.condition, ...change })
    })

  return (
    <div className="grid gap-5">
      <div className="flex items-center gap-2">
        <span className="-ml-2">
          <PieceIcon kind={node.kind} />
        </span>
        <div className="mr-auto min-w-0">
          <h2 className="font-cond text-board leading-7 font-semibold break-words">
            {node.title || node.id}
          </h2>
          <p className="text-note text-muted-foreground">
            {pieceLabel(node.kind)}, number {node.order}, <Id>{node.id}</Id>
          </p>
        </div>
        {readOnly ? null : (
          <ConsoleButton tone="quiet" aria-label={`Remove ${node.id}`} onClick={onRemove}>
            Remove
          </ConsoleButton>
        )}
      </div>

      <Labelled label="Name">
        <input
          type="text"
          disabled={readOnly}
          value={node.title}
          onChange={(event) =>
            onEdit((target) => {
              target.title = event.target.value
            })
          }
          className={FIELD}
        />
      </Labelled>

      {node.kind === "action" || node.kind === "verify" ? (
        <div className="grid grid-cols-[minmax(0,1fr)_88px] gap-3">
          <Labelled label="Runs this action">
            <input
              type="text"
              disabled={readOnly}
              value={node.actionRef?.actionId ?? ""}
              onChange={(event) => editAction({ actionId: event.target.value })}
              className={cn(FIELD, "font-mono text-note")}
            />
          </Labelled>
          <Labelled label="Version">
            <input
              type="number"
              min={1}
              disabled={readOnly}
              value={node.actionRef?.version ?? 1}
              onChange={(event) => editAction({ version: Number(event.target.value) || 0 })}
              className={FIELD}
            />
          </Labelled>
        </div>
      ) : null}

      {node.kind === "condition" ? (
        <>
          <Labelled label="Asks">
            <input
              type="text"
              disabled={readOnly}
              value={node.condition?.expression ?? ""}
              onChange={(event) => editChoice({ expression: event.target.value })}
              className={cn(FIELD, "font-mono text-note")}
            />
          </Labelled>
          <div className="grid gap-3">
            {WAYS.map(({ field, label }) => (
              <Labelled key={field} label={label}>
                <select
                  disabled={readOnly}
                  value={node.condition?.[field] ?? ""}
                  onChange={(event) => editChoice({ [field]: event.target.value })}
                  className={FIELD}
                >
                  <option value="">Not chosen</option>
                  {others.map((other) => (
                    <option key={other.id} value={other.id}>
                      {other.title || other.id}
                    </option>
                  ))}
                </select>
              </Labelled>
            ))}
            <p className="text-note text-muted-foreground">
              Missing proof counts as can&apos;t tell, never as no.
            </p>
          </div>
        </>
      ) : null}

      <div>
        <h3 className="font-sans text-note leading-5 font-medium">Comes after</h3>
        <div className="flex flex-wrap gap-1.5 pt-1.5">
          {others
            .filter((other) => other.kind !== "group")
            .map((other) => (
              <ConsoleButton
                key={other.id}
                disabled={readOnly}
                aria-pressed={node.dependsOn.includes(other.id)}
                onClick={() => onToggleUpstream(other.id)}
                className="h-[30px] max-w-full truncate px-2.5 text-note"
              >
                {other.title || other.id}
              </ConsoleButton>
            ))}
        </div>
      </div>

      <div>
        <h3 className="font-sans text-note leading-5 font-medium">Is given</h3>
        {node.bindings.length === 0 ? (
          <p className="text-note text-muted-foreground">Nothing yet.</p>
        ) : (
          <ul>
            {node.bindings.map((binding, index) => (
              <li
                key={`${binding.inputName}-${index}`}
                className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-rule py-2 last:border-b-0"
              >
                <span className="mr-auto min-w-0">
                  <Id className="block font-medium">{binding.inputName}</Id>
                  <Id className="block text-muted-foreground">
                    {binding.sourceNodeId
                      ? `from ${binding.sourceNodeId}.${binding.sourceOutputName}`
                      : binding.literalJson || "nothing yet"}
                  </Id>
                </span>
                <select
                  aria-label={`Type of ${binding.inputName}`}
                  disabled={readOnly}
                  value={binding.expectedType || "string"}
                  onChange={(event) =>
                    onEdit((target) => {
                      if (target.bindings[index]) {
                        target.bindings[index].expectedType = event.target.value
                      }
                    })
                  }
                  className={cn(FIELD, "w-auto")}
                >
                  {FIELD_TYPES.map((type) => (
                    <option key={type} value={type}>
                      {type}
                    </option>
                  ))}
                </select>
              </li>
            ))}
          </ul>
        )}
        {readOnly ? null : (
          <ConsoleButton
            className="mt-2"
            onClick={() =>
              onEdit((target) => {
                target.bindings.push(
                  new NodeInputBindingProto({
                    inputName: `input_${target.bindings.length + 1}`,
                    expectedType: "string",
                    required: true,
                    sourceNodeId: target.dependsOn[0] ?? "",
                    sourceOutputName: "output",
                    sourceOutputType: "string",
                  }),
                )
              })
            }
          >
            Add one
          </ConsoleButton>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <span className="mr-auto text-note">
          <b className="font-medium">Move it</b>{" "}
          <span className="text-muted-foreground tabular-nums">
            at {node.position?.x ?? 0}, {node.position?.y ?? 0}
          </span>
        </span>
        {readOnly
          ? null
          : MOVES.map(({ label, dx, dy, Icon }) => (
              <ConsoleButton
                key={label}
                aria-label={label}
                onClick={() => onNudge(dx, dy)}
                className="w-9 px-0 pointer-coarse:w-11 pointer-coarse:px-0"
              >
                <Icon aria-hidden className="size-4" />
              </ConsoleButton>
            ))}
      </div>
    </div>
  )
}
