import type { CSSProperties } from "react"
import type { ProfileCaptureInput, ProfileFrameComparisonRow } from "../profile-comparison"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?call-blocks"
import styles from "./call-blocks.module.css"

export type BlockSide = "difference" | "canary" | "control"

interface Call {
  key: string
  name: string
  depth: number
  control: number
  canary: number
  children: Map<string, Call>
}

interface Block {
  call: Call
  left: number
  width: number
}

const ROW = 54
const MOST_ROWS = 9
/** Blocks thinner than this share of the drawing cannot be read or pressed, so the table carries them. */
const THINNEST = 0.8

function callTree(control: ProfileCaptureInput, canary: ProfileCaptureInput): Call {
  const root: Call = { key: "", name: "", depth: -1, control: 0, canary: 0, children: new Map() }
  for (const [side, capture] of [["control", control], ["canary", canary]] as const) {
    for (const entry of capture.stacks) {
      let at = root
      at[side] += entry.exclusiveSamples
      for (const name of entry.stack) {
        let next = at.children.get(name)
        if (!next) {
          next = { key: `${at.key}/${name}`, name, depth: at.depth + 1, control: 0, canary: 0, children: new Map() }
          at.children.set(name, next)
        }
        next[side] += entry.exclusiveSamples
        at = next
      }
    }
  }
  return root
}

function blocksOf(root: Call, side: BlockSide): Block[] {
  const read = side === "control" ? "control" : "canary"
  const total = Math.max(1, root[read])
  const out: Block[] = []
  const walk = (parent: Call, left: number) => {
    let from = left
    for (const call of [...parent.children.values()].sort((a, b) => b[read] - a[read])) {
      const width = (call[read] / total) * 100
      if (width >= THINNEST && call.depth < MOST_ROWS) {
        out.push({ call, left: from, width })
        walk(call, from)
      }
      from += width
    }
  }
  walk(root, 0)
  return out
}

/** Every call under the one that made it, as wide as the samples it holds. Colour says whether a function's own share grew or shrank. */
export function CallBlocks({
  control,
  canary,
  rows,
  side,
  chosen,
  onChoose,
}: {
  control: ProfileCaptureInput
  canary: ProfileCaptureInput
  rows: readonly ProfileFrameComparisonRow[]
  side: BlockSide
  chosen: string | null
  onChoose: (row: ProfileFrameComparisonRow) => void
}) {
  const blocks = blocksOf(callTree(control, canary), side)
  const depth = Math.max(0, ...blocks.map((block) => block.call.depth))
  const own = new Map(rows.map((row) => [row.frameLabel, row]))
  const most = Math.max(0.1, ...rows.map((row) => Math.abs(row.deltaSharePercentagePoints)))

  return (
    <div className={styles.scroll}>
      <div className={styles.blocks} style={{ height: (depth + 1) * ROW + 8 }} role="group" aria-label="Calls, each under the one that made it">
        <div className={styles.line}>
          <LineStart top="50%" />
        </div>
        {blocks.map(({ call, left, width }) => {
          const row = own.get(call.name)
          const change = side === "difference" && row ? row.deltaSharePercentagePoints : 0
          const words = row ? `own share ${change > 0 ? "+" : ""}${Number(change.toFixed(1))}` : "only calls others"
          return (
            <button
              key={call.key}
              type="button"
              disabled={!row}
              aria-pressed={row ? row.frameKey === chosen : undefined}
              data-kind={Math.abs(change) < 0.15 ? "same" : change > 0 ? "grew" : "shrank"}
              title={`${call.name}, ${call[side === "control" ? "control" : "canary"]} samples`}
              style={{ left: `${left}%`, width: `${width}%`, top: 8 + call.depth * ROW, "--much": `${Math.round(18 + (Math.abs(change) / most) * 62)}%` } as CSSProperties}
              onClick={() => row && onChoose(row)}
            >
              <b>{call.name}</b>
              {side === "difference" ? <span>{words}</span> : <span>{width.toFixed(1)}%</span>}
            </button>
          )
        })}
      </div>
    </div>
  )
}
