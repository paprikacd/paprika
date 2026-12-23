"use client"

import { useRef } from "react"

import type {
  WorkflowActionContractSpec,
  WorkflowActionField,
  WorkflowActionFixtureResult,
} from "@/gen/paprika/v1/api_pb"
import { useLineEntry } from "@/components/line/line-link"
import { cn } from "@/lib/utils"

import { plainWords } from "./page-bits"

const ROW = 60
/** From the top of a row to its line, under the field's name. */
const LINE_Y = 34
const PLATE_MIN = 208
const LEFT = 360
const RIGHT = 230

const TYPES: Record<string, string> = {
  string: "text",
  boolean: "yes or no",
  integer: "number",
  resource_ref: "which one",
}

function readValues(json: string | undefined): Record<string, string> {
  if (!json?.trim()) return {}
  try {
    const parsed: unknown = JSON.parse(json)
    if (typeof parsed !== "object" || parsed === null) return {}
    return Object.fromEntries(
      Object.entries(parsed).map(([key, value]) => [
        key,
        typeof value === "string" ? value : JSON.stringify(value),
      ]),
    )
  } catch {
    return {}
  }
}

const STEP_WORDS: Record<string, string> = {
  passed: "fine",
  blocked: "stopped",
  failed: "failed",
  skipped: "not reached",
}

/** What the action is given, what it checks and does, and what it gives back. */
export function ActionDrawing({
  spec,
  result,
}: {
  spec: WorkflowActionContractSpec
  result: WorkflowActionFixtureResult | null
}) {
  const given = readValues(spec.fixtureValuesJson)
  const gave = readValues(result?.syntheticResultJson)
  const steps = result?.steps ?? []
  const plate = Math.max(PLATE_MIN, 76 + steps.length * 25)
  const height = Math.max(plate + 40, Math.max(spec.inputs.length, spec.outputs.length) * ROW + 12)
  const plateTop = (height - plate) / 2

  /** The rows sit around the middle, and meet the plate at ports spread down its side. */
  const lanes = (count: number) => {
    const top = (height - count * ROW) / 2
    return Array.from({ length: count }, (_, index) => ({
      top: top + index * ROW,
      y: top + index * ROW + LINE_Y,
      port: plateTop + (plate * (index + 1)) / (count + 1),
    }))
  }
  const ins = lanes(spec.inputs.length)
  const outs = lanes(spec.outputs.length)
  const entryY = height / 2

  return (
    <div
      role="group"
      aria-label={`What ${spec.title} takes and gives`}
      className="flex flex-col gap-5 md:flex-row md:gap-0 lg:-ml-2"
      style={{ minHeight: height }}
    >
      <Side fields={spec.inputs} values={given} lanes={ins} label="It is given" className="md:flex-[360]">
        <Entry y={entryY} />
        <svg
          aria-hidden="true"
          viewBox={`0 0 ${LEFT} ${height}`}
          preserveAspectRatio="none"
          fill="none"
          className="absolute inset-0 hidden size-full md:block"
        >
          {ins.map(({ y, port }, index) => (
            <Track
              key={spec.inputs[index].name}
              optional={!spec.inputs[index].required}
              d={`M0 ${entryY}H8C48 ${entryY} 40 ${y} 82 ${y}H${LEFT - 70}C${LEFT - 30} ${y} ${LEFT - 40} ${port} ${LEFT} ${port}`}
            />
          ))}
        </svg>
      </Side>

      <div className="flex min-w-0 items-center md:flex-[268]">
        <div
          className="w-full rounded-[4px] bg-inverse px-5 py-5 text-on-inverse"
          style={{ minHeight: plate }}
        >
          <h2 className="font-cond text-stat leading-8 font-semibold break-words">{spec.title}</h2>
          {steps.length > 0 ? (
            <ol className="pt-2">
              {steps.map((step, index) => (
                <li
                  key={`${step.name}-${index}`}
                  title={step.detail}
                  className="flex h-[25px] items-center gap-2.5"
                >
                  <i
                    aria-hidden="true"
                    className={cn(
                      "size-[9px] flex-none rounded-full",
                      step.status === "passed"
                        ? "bg-on-inverse"
                        : step.status === "skipped"
                          ? "border-2 border-on-inverse opacity-60"
                          : "rotate-45 rounded-none bg-live",
                    )}
                  />
                  <span className="min-w-0 truncate">{step.name}</span>
                  <span className="ml-auto flex-none text-note opacity-80">
                    {STEP_WORDS[step.status] ?? plainWords(step.status).toLowerCase()}
                  </span>
                </li>
              ))}
            </ol>
          ) : (
            <p className="pt-2 text-note opacity-80">{spec.effectSummary || spec.description}</p>
          )}
        </div>
      </div>

      <Side
        fields={spec.outputs}
        values={gave}
        lanes={outs}
        label="It gives back"
        out
        className="md:flex-[230]"
      >
        <svg
          aria-hidden="true"
          viewBox={`0 0 ${RIGHT} ${height}`}
          preserveAspectRatio="none"
          fill="none"
          className="absolute inset-0 hidden size-full md:block"
        >
          {outs.map(({ y, port }, index) => (
            <Track
              key={spec.outputs[index].name}
              optional={!spec.outputs[index].required}
              d={`M0 ${port}C40 ${port} 28 ${y} 70 ${y}H${RIGHT}M${RIGHT - 2} ${y - 9}V${y + 9}`}
            />
          ))}
        </svg>
      </Side>
    </div>
  )
}

function Entry({ y }: { y: number }) {
  const ref = useRef<HTMLDivElement>(null)
  useLineEntry(ref)
  return (
    <div
      ref={ref}
      aria-hidden="true"
      data-line-entry
      className="absolute left-0 hidden h-[5px] w-2 bg-line md:block"
      style={{ top: y - 2.5 }}
    />
  )
}

/** Solid when it is needed, hollow when it can be left out. */
function Track({ d, optional }: { d: string; optional: boolean }) {
  return (
    <>
      <path d={d} className="stroke-line" strokeWidth={5} vectorEffect="non-scaling-stroke" />
      {optional ? (
        <path
          d={d}
          className="stroke-background"
          strokeWidth={2.5}
          vectorEffect="non-scaling-stroke"
        />
      ) : null}
    </>
  )
}

function Side({
  fields,
  values,
  lanes,
  label,
  out = false,
  className,
  children,
}: {
  fields: readonly WorkflowActionField[]
  values: Record<string, string>
  lanes: readonly { top: number }[]
  label: string
  out?: boolean
  className?: string
  children: React.ReactNode
}) {
  return (
    <div className={cn("relative min-w-0", className)}>
      {children}
      <h3 className="pb-1 font-sans text-note font-medium text-muted-foreground md:sr-only">
        {label}
      </h3>
      <ul>
        {fields.map((field, index) => (
          <li
            key={field.name}
            title={field.description || field.bindingHint || undefined}
            className={cn(
              "border-b border-rule py-1.5 last:border-b-0 md:absolute md:right-0 md:border-0 md:py-0",
              out ? "md:left-[31%]" : "md:left-[23%]",
            )}
            style={{ top: lanes[index].top }}
          >
            <span className="flex items-baseline gap-2 md:h-[31px]">
              <b className="min-w-0 truncate font-cond text-[18px] leading-[26px] font-semibold">
                {field.name}
              </b>
              <span className="flex-none text-note text-muted-foreground">
                {[
                  field.unit || TYPES[field.type] || field.type,
                  field.required ? "" : "optional",
                  field.nullable ? "may be empty" : "",
                ]
                  .filter(Boolean)
                  .join(", ")}
              </span>
            </span>
            <span
              className={cn(
                "block truncate font-mono text-meta leading-[18px] text-(--text-secondary) md:pt-1",
                out ? "md:pr-3" : "md:pr-16",
              )}
            >
              {values[field.name] ?? (out ? "" : field.bindingHint)}
            </span>
          </li>
        ))}
      </ul>
    </div>
  )
}
