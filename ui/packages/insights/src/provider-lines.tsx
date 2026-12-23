import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react"
import { Mark } from "./page/controls"
import { useLineEntry } from "./page/page"
import { ProviderBrandLogo } from "./provider-logos"
import "./lazy-style-boundary.css?provider-manager"
import styles from "./provider-manager.module.css"

export interface SourceLine {
  key: string
  name: string
  carries: string
  type: string
  /** What stands under the name: its kind, or what is wrong. */
  word: string
  trouble: boolean
  /** False for one Insights lists but cannot question. Its line stops short. */
  askable: boolean
}

/** More lines than this do not fit side by side; they stay a list. */
const DRAWN = 10
/** Matches the container query that turns the list into the drawing. */
const WIDE = 880
const WIDTH = 1152
/** Where the first column starts, as the grid's first track of 9.375%. */
const LEFT = 108
const LANE = 10
const RADIUS = 20

/** Every source as a line running into Insights; `children` are the chosen one's details. */
export function ProviderLines({
  lines,
  chosenKey,
  onChoose,
  children,
}: {
  lines: readonly SourceLine[]
  chosenKey?: string
  onChoose: (key: string) => void
  children: ReactNode
}) {
  const box = useRef<HTMLDivElement>(null)
  const [wide, setWide] = useState(false)
  useEffect(() => {
    if (!box.current || typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setWide(entry.contentRect.width >= WIDE)
    })
    observer.observe(box.current)
    return () => observer.disconnect()
  }, [])
  const drawn = lines.length <= DRAWN
  const columns = Math.max(6, lines.length)
  return (
    <div ref={box} className={styles.lines} data-drawn={drawn || undefined} style={{ "--columns": columns } as CSSProperties}>
      {drawn ? <Drawing lines={lines} columns={columns} chosenKey={chosenKey} entry={wide} /> : null}
      <ul role="list" aria-label="Sources">
        {lines.map((line, index) => {
          const chosen = line.key === chosenKey
          return (
            <li key={line.key} role="listitem" data-askable={line.askable} data-chosen={chosen || undefined}>
              <button type="button" className={styles.source} aria-pressed={chosen} style={{ "--column": index + 2 } as CSSProperties} onClick={() => onChoose(line.key)}>
                <b title={line.name}>{line.name}</b>
                <span className={styles.carries}>{line.carries}</span>
                <span className={styles.word}>
                  {line.trouble ? <Mark kind="warning">{line.word}</Mark> : <><ProviderBrandLogo type={line.type} size={14} aria-hidden="true" />{line.word}</>}
                </span>
              </button>
              {chosen ? <div className={styles.details}>{children}</div> : null}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function Drawing({ lines, columns, chosenKey, entry }: { lines: readonly SourceLine[]; columns: number; chosenKey?: string; entry: boolean }) {
  const joined = lines.filter((line) => line.askable).length
  const fan = Math.max(0, joined - 1) * LANE
  const middle = 150 + fan / 2
  const height = middle + fan / 2 + 14
  const column = (WIDTH - LEFT) / columns
  const paths = lines.map((line, index) => {
    const x = LEFT + index * column + 9
    if (!line.askable) return { line, d: `M${x} 0V94M${x - 11} 94H${x + 11}` }
    // Those that can be asked come first, so a line's place is its lane.
    const y = middle - fan / 2 + index * LANE
    return { line, d: `M${x} 0V${y - RADIUS}Q${x} ${y} ${x - RADIUS} ${y}H84C48 ${y} 44 ${middle} 8 ${middle}H0` }
  })
  // The chosen line is drawn last, so nothing crosses over it.
  paths.sort((a, b) => Number(a.line.key === chosenKey) - Number(b.line.key === chosenKey))
  return (
    <div aria-hidden="true" className={styles.drawing} style={{ height }}>
      {entry && joined ? <Entry top={middle} /> : null}
      <svg viewBox={`0 0 ${WIDTH} ${height}`} preserveAspectRatio="none">
        {paths.map(({ line, d }) => (
          <path key={line.key} d={d} className={!line.askable ? styles.short : line.key === chosenKey ? styles.picked : styles.joined} />
        ))}
      </svg>
      <span className={styles.into} style={{ top: middle - 66 }}>Into Insights</span>
    </div>
  )
}

/** Only the page-wide drawing takes the console's line; the panel beside a dashboard stands by itself. */
function Entry({ top }: { top: number }) {
  const ref = useRef<HTMLElement>(null)
  useLineEntry(ref)
  return <i ref={ref} data-line-entry className={styles.entry} style={{ top: top - 2.5 }} />
}
