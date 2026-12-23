import type { ReactNode } from "react"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?questions"
import styles from "./questions.module.css"

export type BenchId = "why" | "together"
export type ViewId = "service" | "depends" | "coverage" | "labels" | "profiles" | "releases" | "costs" | "journey"

interface Question {
  ask: string
  opens: BenchId | ViewId
  links: { view: ViewId; label: string }[]
}

export const QUESTIONS: Question[] = [
  {
    ask: "Why did it break?",
    opens: "why",
    links: [
      { view: "service", label: "Look into a service" },
      { view: "depends", label: "Compare what it depends on" },
    ],
  },
  {
    ask: "What do two signals say together?",
    opens: "together",
    links: [
      { view: "coverage", label: "Check what is covered" },
      { view: "labels", label: "Compare label counts" },
    ],
  },
  {
    ask: "Where does processor time go?",
    opens: "profiles",
    links: [
      { view: "profiles", label: "Compare profiles" },
      { view: "releases", label: "Compare two releases" },
    ],
  },
  { ask: "What does it cost?", opens: "costs", links: [{ view: "costs", label: "Who pays for what" }] },
  { ask: "Can a person get through?", opens: "journey", links: [{ view: "journey", label: "Walk a journey" }] },
]

const LINE =
  "M0 100L52 100C72 100 78 96 84 62C88 32 90 26 92 26C94 26 97 32 101 62C106 96 112 100 128 100L236 100C262 100 276 44 304 44C336 44 340 134 370 134C398 134 402 100 432 100L484 100L484 80L508 80L508 52L530 52L530 24L556 24L556 52L588 52L588 38L602 38L602 80L624 80L624 66L640 66L640 100L708 100L708 90L738 90L738 78L766 78L766 62L796 62L796 44L824 44L824 24L860 24L860 100L1144 100"

/** The five questions, each drawn by the line as the kind of answer it gets. */
export function Questions({
  open,
  notes,
  unread,
  onOpen,
}: {
  open: BenchId
  notes: readonly ReactNode[]
  /** Views that nothing feeds yet, so they can only show an example. */
  unread: ReadonlySet<ViewId>
  onOpen: (target: BenchId | ViewId) => void
}) {
  return (
    <>
      <div className={styles.drawing} aria-hidden="true">
        <LineStart top="71.4%" />
        <svg viewBox="0 0 1144 140" preserveAspectRatio="none">
          <path className={styles.low} d="M486 82H640V98H486Z" />
          <path className={styles.mid} d="M510 54H600V80H510Z" />
          <path className={styles.high} d="M533 27H553V52H533Z" />
          <path className={styles.second} vectorEffect="non-scaling-stroke" d="M236 134C300 134 290 130 316 92C338 54 350 50 370 50C396 50 402 70 424 76" />
          <path className={styles.line} vectorEffect="non-scaling-stroke" d={LINE} />
        </svg>
        {[952, 1020, 1088].map((x, index) => (
          <i key={x} data-last={index === 2 || undefined} style={{ left: `${(x / 1144) * 100}%` }} />
        ))}
      </div>
      <div className={styles.questions}>
        {QUESTIONS.map((question, index) => (
          <div key={question.ask} data-open={question.opens === open || undefined}>
            <h2>
              <button type="button" aria-pressed={question.opens === "why" || question.opens === "together" ? question.opens === open : undefined} onClick={() => onOpen(question.opens)}>
                {question.ask}
              </button>
            </h2>
            <p>{notes[index]}</p>
            <ul>
              {question.links.map((link) => (
                <li key={link.view}>
                  <button type="button" onClick={() => onOpen(link.view)}>
                    {link.label}
                  </button>
                  {unread.has(link.view) ? (
                    <i title="Shown only as an example">
                      <span>, shown only as an example</span>
                    </i>
                  ) : null}
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
      {unread.size > 0 ? (
        <p className={styles.key}>
          <i aria-hidden="true" /> Shown only as an example. No source feeds it yet.
        </p>
      ) : null}
    </>
  )
}
