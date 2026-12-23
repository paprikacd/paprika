"use client"

import { useState } from "react"

import { LineEntry, TEXT_LINK, Track, counted, type TrackKind } from "@/components/dashboard/application-parts"
import { resourceKey, resourceWords } from "@/components/dashboard/preflight-plan"
import {
  PreflightCapabilityState,
  PreflightOperationAction,
  PreflightResourceStatus,
  type PreflightHookEntry,
  type PreflightResourceEntry,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

/** Stops in one row before the line folds back. */
const ROW = 6
/** From here on, what stays the same is counted instead of drawn. */
const MANY = 18

type Mark = "new" | "change" | "remove" | "blocked" | "same" | "hook"

export interface PreflightStop {
  key: string
  name: string
  kind: string
  words: string
  tone: "" | "warn" | "fail"
  mark: Mark
  /** The object it stands for. Hooks are shown on the line and read in their own column. */
  resource: string
}

function markOf(r: PreflightResourceEntry): Mark {
  if (r.status === PreflightResourceStatus.BLOCKED) return "blocked"
  switch (r.action) {
    case PreflightOperationAction.CREATE:
      return "new"
    case PreflightOperationAction.PROPOSED_PRUNE:
    case PreflightOperationAction.PRUNE_PROTECTED:
      return "remove"
    case PreflightOperationAction.UNCHANGED:
      return "same"
    case PreflightOperationAction.HOOK:
      return "hook"
    default:
      return "change"
  }
}

/** The plan in the order it would run: hooks before it, the objects, hooks after it. */
export function stopsOf(
  resources: readonly PreflightResourceEntry[],
  hooks: readonly PreflightHookEntry[],
): PreflightStop[] {
  const hookStop = (hook: PreflightHookEntry, words: string): PreflightStop => {
    const cannot =
      hook.capabilityState === PreflightCapabilityState.UNSUPPORTED || hook.capabilityState === PreflightCapabilityState.FAILED
    return {
      key: `hook/${hook.phase}/${hook.kind}/${hook.name}`,
      name: hook.name,
      kind: hook.kind,
      words: cannot ? "Cannot run here" : words,
      tone: cannot ? "fail" : "",
      mark: cannot ? "blocked" : "hook",
      resource: "",
    }
  }
  const before = hooks.filter((hook) => hook.phase.toLowerCase().startsWith("pre"))
  const after = hooks.filter((hook) => !before.includes(hook))
  return [
    ...before.map((hook) => hookStop(hook, "Runs first")),
    ...resources.map((r): PreflightStop => ({
      key: resourceKey(r),
      name: r.name,
      kind: r.kind,
      words: resourceWords(r),
      tone:
        r.status === PreflightResourceStatus.BLOCKED
          ? "fail"
          : r.status === PreflightResourceStatus.REVIEW || r.action === PreflightOperationAction.PROPOSED_PRUNE
            ? "warn"
            : "",
      mark: markOf(r),
      resource: resourceKey(r),
    })),
    ...after.map((hook) => hookStop(hook, hook.phase === "SyncFail" ? "Runs if it fails" : "Runs last")),
  ]
}

/** Every step of the plan on a line nothing has run on yet. It folds back at the end of a row. */
export function PreflightLine({
  resources,
  hooks,
  selected,
  onSelect,
}: {
  resources: readonly PreflightResourceEntry[]
  hooks: readonly PreflightHookEntry[]
  selected: string
  onSelect: (key: string) => void
}) {
  const [all, setAll] = useState(false)
  const every = stopsOf(resources, hooks)
  const same = every.filter((stop) => stop.mark === "same").length
  const hiding = !all && every.length > MANY && same > 0
  const stops = hiding ? every.filter((stop) => stop.mark !== "same" || stop.resource === selected) : every
  const blockedAt = stops.findIndex((stop) => stop.mark === "blocked")
  /** The stretch that arrives at a stop. */
  const arriving = (index: number): TrackKind => (blockedAt !== -1 && index > blockedAt ? "cut" : "ahead")
  const rows = Array.from({ length: Math.ceil(stops.length / ROW) }, (_, row) => stops.slice(row * ROW, row * ROW + ROW))

  if (every.length === 0) {
    return (
      <div className="pt-6 lg:-ml-2">
        <LineEntry className="flex h-6 items-center">
          <Track className="w-24" />
          <i className="h-[26px] w-[5px] bg-line" />
        </LineEntry>
        <p className="pt-4 text-name lg:pl-2">What would be deployed holds no objects.</p>
      </div>
    )
  }

  return (
    <section aria-label="Every step of the plan, in order" className="pt-6">
      {rows.map((row, rowIndex) => {
        const back = rowIndex % 2 === 1
        const folds = rowIndex < rows.length - 1
        return (
          <ol
            key={row[0].key}
            className={cn("relative list-none lg:grid lg:grid-cols-6 lg:pb-[26px]", back && "lg:[direction:rtl]")}
          >
            {row.map((stop, cell) => {
              const index = rowIndex * ROW + cell
              const outward = back ? index : index + 1
              const drawn = back ? true : index < stops.length - 1
              const turns = back ? cell === 0 : cell === ROW - 1 && folds
              return (
                <li key={stop.key} className="relative min-w-0 pb-5 pl-9 lg:pr-3 lg:pb-0 lg:pl-0 lg:[direction:ltr]">
                  {index === 0 ? <LineEntry className="absolute top-0 h-6 w-3 max-lg:left-0 lg:-left-2" /> : null}
                  {index === 0 ? <Track className="absolute top-[9.5px] -left-2 w-3 max-lg:hidden" /> : null}
                  {drawn ? (
                    <Track
                      kind={arriving(outward)}
                      className={cn("absolute top-[9.5px] left-3 max-lg:hidden", turns ? "right-[58px]" : "right-[-12px]")}
                    />
                  ) : null}
                  {index < stops.length - 1 ? (
                    <i
                      aria-hidden="true"
                      className={cn(
                        "absolute top-3 -bottom-3 left-[9.5px] lg:hidden",
                        arriving(index + 1) === "cut" ? "border-l-[5px] border-dotted border-ahead" : "w-[5px] border-x-[1.5px] border-line",
                      )}
                    />
                  ) : null}
                  <Stop stop={stop} selected={stop.resource !== "" && stop.resource === selected} onSelect={onSelect} />
                </li>
              )
            })}
            {folds ? <Bend back={back} cut={arriving((rowIndex + 1) * ROW) === "cut"} /> : null}
          </ol>
        )
      })}
      {hiding || (all && same > 0 && every.length > MANY) ? (
        <button type="button" onClick={() => setAll(!all)} className={cn(TEXT_LINK, "text-note")}>
          {hiding ? `Show the ${counted(same, "object that stays", "objects that stay")} the same` : "Hide what stays the same"}
        </button>
      ) : null}
    </section>
  )
}

/** The half circle that carries the line from one row into the next. */
function Bend({ back, cut }: { back: boolean; cut: boolean }) {
  const side = back ? "-left-[30px] w-[30px] rounded-l-[24px] border-r-0" : "right-0 w-[58px] rounded-r-[31px] border-l-0"
  return (
    <i aria-hidden="true" className={cn("absolute top-[9.5px] -bottom-[14.5px] max-lg:hidden", cut ? "border-[5px] border-dotted border-ahead" : "border-[1.5px] border-line", side)}>
      {cut ? null : (
        <i
          className={cn(
            "absolute inset-y-[2px] border-[1.5px] border-line",
            back ? "right-0 left-[2px] rounded-l-[21px] border-r-0" : "right-[2px] left-0 rounded-r-[28px] border-l-0",
          )}
        />
      )}
    </i>
  )
}

function Stop({ stop, selected, onSelect }: { stop: PreflightStop; selected: boolean; onSelect: (key: string) => void }) {
  const text = (
    <>
      <StopMark mark={stop.mark} />
      <span
        className={cn(
          "block truncate font-cond text-count leading-6 font-semibold lg:mt-2",
          stop.mark === "same" && "text-muted-foreground",
          selected && "underline decoration-2 underline-offset-4",
        )}
        title={stop.name}
      >
        {stop.name}
      </span>
      <span className="block truncate text-note leading-[18px] text-muted-foreground">{stop.kind}</span>
      <span
        className={cn(
          "block text-note leading-[18px]",
          stop.tone === "fail" ? "text-status-failed-text" : stop.tone === "warn" ? "text-status-degraded-text" : "text-(--text-secondary)",
        )}
      >
        {stop.words}
      </span>
    </>
  )
  if (!stop.resource) return <div className="relative z-[1]">{text}</div>
  return (
    <button
      type="button"
      aria-pressed={selected}
      data-testid={`preflight-row-${stop.name}`}
      onClick={() => onSelect(stop.resource)}
      className="relative z-[1] block w-full cursor-pointer text-left focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring"
    >
      {text}
    </button>
  )
}

/** Each kind of step has a mark of its own: a plus, a dot, a minus, a cross, a square for a hook. */
function StopMark({ mark }: { mark: Mark }) {
  const shared = "flex size-6 flex-none items-center justify-center max-lg:absolute max-lg:top-0 max-lg:-left-9"
  if (mark === "same") {
    return (
      <i aria-hidden="true" className={shared}>
        <i className="size-3 rounded-full border-2 border-ahead bg-background" />
      </i>
    )
  }
  if (mark === "hook") {
    return (
      <i aria-hidden="true" className={shared}>
        <i className="size-[19px] rounded-[2px] border-2 border-line bg-background" />
      </i>
    )
  }
  const failed = mark === "blocked"
  return (
    <i aria-hidden="true" className={shared}>
      <svg viewBox="0 0 24 24" className={cn("size-6", failed ? "text-status-failed-text" : "text-foreground")}>
        <circle cx="12" cy="12" r="10" fill="var(--background)" stroke="currentColor" strokeWidth="2.2" />
        {mark === "change" ? <circle cx="12" cy="12" r="3.6" fill="currentColor" /> : null}
        {mark === "new" ? <path d="M12 7v10M7 12h10" stroke="currentColor" strokeWidth="3" /> : null}
        {mark === "remove" ? <path d="M7 12h10" stroke="currentColor" strokeWidth="3" /> : null}
        {failed ? <path d="M8.5 8.5l7 7M15.5 8.5l-7 7" stroke="currentColor" strokeWidth="2.8" /> : null}
      </svg>
    </i>
  )
}
