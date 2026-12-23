import { Facts, Section } from "@/components/line/section"
import { Roster, RosterCell, RosterHead, RosterRow } from "@/components/line/roster"
import { StatusPill } from "@/components/ui/status-chip"
import type { WorkloadRun } from "@/gen/paprika/v1/workloads_pb"
import { cn } from "@/lib/utils"
import { lasted, runMark, runTook } from "./life"
import { timestamp } from "./workload-model"

const clock = (stamp: string) => stamp ? new Date(stamp).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "—"

export function RunTable({ runs, total, now, selected, onSelect }: { runs: WorkloadRun[]; total: number; now: number; selected?: string; onSelect: (name: string) => void }) {
  const failed = runs.filter(run => run.phase === "Failed").length
  return <Section title="Runs" meta={runs.length ? `${runs.length < total ? `The newest ${runs.length} of ${total}` : total}${failed ? `, ${failed} failed` : ""}` : undefined}>
    {!runs.length ? <p className="pt-1 text-muted-foreground">Nothing has run here yet.</p> : <div className="max-h-[420px] overflow-auto">
      <Roster label="Runs">
        <thead className="sticky top-0 bg-background"><tr>
          <RosterHead>Run</RosterHead><RosterHead>How it went</RosterHead><RosterHead wide end>Done at</RosterHead><RosterHead end>Took</RosterHead><RosterHead wide end>Try</RosterHead><RosterHead end>Exit</RosterHead>
        </tr></thead>
        <tbody>{runs.map(run => {
          const took = runTook(run, now)
          return <RosterRow key={run.name} data-state={run.name === selected ? "selected" : undefined}>
            <th scope="row" className="h-9 border-b border-rule pr-4 text-left">
              <button type="button" aria-pressed={run.name === selected} onClick={() => onSelect(run.name)}
                className="cursor-pointer text-left font-cond text-count leading-6 font-semibold [overflow-wrap:anywhere] hover:underline pointer-coarse:min-h-11">{run.name}</button>
            </th>
            <RosterCell className="h-9 py-1"><StatusPill {...runMark(run.phase)}/></RosterCell>
            <RosterCell wide end className="h-9 py-1 whitespace-nowrap">{clock(run.finishedAt)}</RosterCell>
            <RosterCell end className="h-9 py-1 whitespace-nowrap">{took === undefined ? "—" : lasted(took)}</RosterCell>
            <RosterCell wide end className="h-9 py-1">{run.attempt || "—"}</RosterCell>
            <RosterCell end className="h-9 py-1">{run.exitCode ?? "—"}</RosterCell>
          </RosterRow>
        })}</tbody>
      </Roster>
    </div>}
  </Section>
}

export function RunDetail({ run, now }: { run: WorkloadRun; now: number }) {
  const took = runTook(run, now)
  const [figure, ...unit] = took === undefined ? [] : lasted(took).split(" ")
  return <Section aria-label="Run details" title={<span className="[overflow-wrap:anywhere]">{run.name}</span>} actions={<StatusPill {...runMark(run.phase)}/>}>
    {figure && <p className="pt-1.5 font-cond text-figure leading-[42px] font-semibold tracking-[-0.6px]">{figure}<small className="ml-1 text-[17px] leading-5 font-medium tracking-normal text-muted-foreground">{unit.join(" ")}{!run.finishedAt && " so far"}</small></p>}
    {(run.outcomeReason || run.outcomeMessage) && <div className={cn("pt-2 [overflow-wrap:anywhere]", run.phase === "Failed" ? "text-status-failed-text" : "text-(--text-secondary)")}>
      {run.outcomeReason && <p className="font-medium">{run.outcomeReason}</p>}
      {run.outcomeMessage && <pre className="font-mono text-note whitespace-pre-wrap">{run.outcomeMessage}</pre>}
    </div>}
    <Facts className="pt-2.5" items={[
      { label: "Asked for", value: timestamp(run.createdAt) },
      { label: "Started", value: run.startedAt ? timestamp(run.startedAt) : "Not yet" },
      { label: "Finished", value: run.finishedAt ? timestamp(run.finishedAt) : "Not yet" },
      ...(run.attempt > 0 ? [{ label: "Try", value: run.attempt }] : []),
      { label: "Exit code", value: run.exitCode ?? "Not reported" },
      { label: "Left behind", value: run.artifactRefs.length ? run.artifactRefs.map(ref => <span key={ref} className="block font-mono text-note [overflow-wrap:anywhere]">{ref}</span>) : "Nothing" },
    ]}/>
  </Section>
}
