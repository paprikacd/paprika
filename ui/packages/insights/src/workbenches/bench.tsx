import { useRef, type CSSProperties, type ReactNode } from "react"
import { ArrowLeft } from "lucide-react"
import { GammaButton } from "../gamma/button"
import { LineRule, PageHead, useLineEntry } from "../page/page"
import { MadeUp } from "../page/parts"
import "../lazy-style-boundary.css?bench"
import styles from "./bench.module.css"

/** What the workbenches page gives each of its views: the way back, and what to say when the data is made up. */
export interface BenchFrame {
  onBack?: () => void
  /** Set when the view shows an example. `about` says what the numbers stand for. */
  example?: { about: ReactNode; onClose?: () => void }
}

/** The top of one workbench. With `line` off, the view's own drawing takes the console's line. */
export function BenchHead({
  frame = {},
  title,
  say,
  actions,
  line = true,
}: {
  frame?: BenchFrame
  title: ReactNode
  say?: ReactNode
  actions?: ReactNode
  line?: boolean
}) {
  return (
    <>
      <PageHead
        title={title}
        say={say}
        line={false}
        actions={
          frame.onBack || actions ? (
            <>
              {frame.onBack ? (
                <GammaButton variant="quiet" onClick={frame.onBack}>
                  <ArrowLeft size={15} aria-hidden="true" /> Workbenches
                </GammaButton>
              ) : null}
              {actions}
            </>
          ) : undefined
        }
      />
      {frame.example ? <MadeUp onClose={frame.example.onClose}>{frame.example.about}</MadeUp> : null}
      {line ? <LineRule /> : null}
    </>
  )
}

/** Where a drawing's own line begins. It sits at `top` on the left edge of a positioned parent. */
export function LineStart({ top }: { top: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  useLineEntry(ref)
  return <span ref={ref} aria-hidden="true" data-line-entry className={styles.start} style={{ top }} />
}

/** One figure that carries a view, with what it counts beside it. */
export function Figure({
  value,
  size = 88,
  children,
  ...props
}: {
  value: ReactNode
  /** In px on a wide screen; it never takes more than its share of a narrow one. */
  size?: number
  children?: ReactNode
  "data-testid"?: string
}) {
  return (
    <p className={styles.figure} style={{ "--figure": `${size}px` } as CSSProperties} {...props}>
      <b>{value}</b>{" "}
      {children ? <span>{children}</span> : null}
    </p>
  )
}

/** Choices and short facts in one row over a drawing. */
export function Choices({ children }: { children: ReactNode }) {
  return <div className={styles.choices}>{children}</div>
}

/** A heading inside a column. */
export function SubHead({ children }: { children: ReactNode }) {
  return <h3 className={styles.sub}>{children}</h3>
}

export function Note({ children, ...props }: { children: ReactNode; "data-testid"?: string }) {
  return (
    <p className={styles.note} {...props}>
      {children}
    </p>
  )
}

/** Something that keeps the comparison from being read as it stands. */
export function Caution({ stop, children, ...props }: { stop?: boolean; children: ReactNode; "data-testid"?: string }) {
  return (
    <p className={styles.caution} data-stop={stop || undefined} role={stop ? "alert" : "status"} {...props}>
      {children}
    </p>
  )
}
