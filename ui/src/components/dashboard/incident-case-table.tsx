import type { IncidentCaseSummary } from "@/gen/paprika/intelligence/v1/intelligence_pb"
import { LineRule } from "@/components/line/line-link"
import { ConsoleButton } from "@/components/ui/console-button"
import { cn } from "@/lib/utils"

import { TABLE_CELL, TABLE_HEAD, whenAt } from "./page-bits"

/** Every incident Paprika kept, to open another one. */
export function IncidentCaseTable({
  cases,
  open,
  busy,
  onOpen,
}: {
  cases: readonly IncidentCaseSummary[]
  open: string
  busy: boolean
  onOpen: (item: IncidentCaseSummary) => void
}) {
  return (
    <>
      <LineRule className="mt-2" />
      <div className="relative overflow-x-auto">
        <table className="w-full">
          <thead>
            <tr className="border-b border-rule-strong">
              <th scope="col" className={TABLE_HEAD}>Incident</th>
              <th scope="col" className={cn(TABLE_HEAD, "max-md:hidden")}>Where</th>
              <th scope="col" className={cn(TABLE_HEAD, "max-md:hidden")}>Best reading</th>
              <th scope="col" className={cn(TABLE_HEAD, "max-sm:hidden")}>Last heard</th>
              <th scope="col" className={TABLE_HEAD}><span className="sr-only">Open it</span></th>
            </tr>
          </thead>
          <tbody>
            {cases.map((item) => (
              <tr key={item.caseId} className="border-b border-rule last:border-b-0">
                <th scope="row" className={cn(TABLE_CELL, "text-left font-normal")}>
                  <b className="block font-cond text-count leading-6 font-semibold text-foreground">
                    {item.title || item.caseId}
                  </b>
                  <span className="text-note text-muted-foreground">
                    {item.caseId}, {item.openQuestionsCount} open{" "}
                    {item.openQuestionsCount === 1 ? "question" : "questions"}
                  </span>
                </th>
                <td className={cn(TABLE_CELL, "max-md:hidden")}>{item.scope?.application}</td>
                <td className={cn(TABLE_CELL, "max-md:hidden")}>{item.leadingHypothesisTitle}</td>
                <td className={cn(TABLE_CELL, "whitespace-nowrap max-sm:hidden")}>{whenAt(item.updatedAtUnixMs)}</td>
                <td className={cn(TABLE_CELL, "pr-0 text-right")}>
                  <ConsoleButton
                    aria-label={`Open ${item.caseId}`}
                    disabled={busy || item.caseId === open}
                    onClick={() => onOpen(item)}
                  >
                    {item.caseId === open ? "Open now" : "Open"}
                  </ConsoleButton>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  )
}
