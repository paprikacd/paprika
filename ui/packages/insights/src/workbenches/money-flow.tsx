import type { ReactNode } from "react"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?money-flow"
import styles from "./money-flow.module.css"

export interface MoneyStrand {
  id: string
  name: ReactNode
  note?: ReactNode
  amount: number
  text: string
  /** Paid for and claimed by nobody. */
  unclaimed?: boolean
}

const TRUNK = 180
const SLOT = 52
const WIDTH = 1000

/** Where each strand leaves the trunk and where it ends, every end with room for its name. */
function place(strands: readonly MoneyStrand[], sum: number) {
  const slots = strands.map((strand) => {
    const share = (strand.amount / sum) * TRUNK
    const thick = Math.max(1.5, share)
    return { strand, share, thick, slot: Math.max(SLOT, thick + 14) }
  })
  const slotted = slots.reduce((all, item) => all + item.slot, 0)
  const height = Math.max(TRUNK + 20, slotted)
  let from = (height - TRUNK) / 2
  let down = (height - slotted) / 2
  const placed = []
  for (const item of slots) {
    placed.push({ ...item, from, at: down + item.slot / 2 })
    from += item.share
    down += item.slot
  }
  return { height, placed }
}

/** All the money as one strand that divides by who it is for. Widths are in proportion. */
export function MoneyFlow({ total, strands, label }: { total: string; strands: readonly MoneyStrand[]; label: string }) {
  const sum = strands.reduce((all, strand) => all + strand.amount, 0)
  if (sum <= 0) return null
  const { height, placed } = place(strands, sum)
  const middle = height / 2
  const top = middle - TRUNK / 2
  const bottom = middle + TRUNK / 2

  return (
    <div className={styles.flow}>
      <div className={styles.drawing} style={{ height }}>
        <LineStart top="50%" />
        <svg viewBox={`0 0 ${WIDTH} ${height}`} preserveAspectRatio="none" role="img" aria-label={label}>
          <path
            className={styles.trunk}
            d={`M0 ${middle - 2.5}C70 ${middle - 2.5} 40 ${top} 120 ${top}L500 ${top}L500 ${bottom}L120 ${bottom}C40 ${bottom} 70 ${middle + 2.5} 0 ${middle + 2.5}Z`}
          />
          {placed.map(({ strand, thick, from: y, at }) => (
            <path
              key={strand.id}
              className={strand.unclaimed ? styles.unclaimed : styles.trunk}
              d={`M499 ${y}C720 ${y} 640 ${at - thick / 2} 860 ${at - thick / 2}L1000 ${at - thick / 2}L1000 ${at + thick / 2}L860 ${at + thick / 2}C640 ${at + thick / 2} 720 ${y + thick} 499 ${y + thick}Z`}
            />
          ))}
        </svg>
        <b className={styles.total}>{total}</b>
      </div>
      <ul className={styles.owners} style={{ height }}>
        {placed.map(({ strand, slot }) => (
          <li key={strand.id} style={{ height: slot }}>
            <span>
              <b>{strand.name}</b>
              {strand.note ? <small>{strand.note}</small> : null}
            </span>
            <strong>{strand.text}</strong>
          </li>
        ))}
      </ul>
    </div>
  )
}
