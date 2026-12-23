import Link from "next/link"

import { Roster, RosterCell, RosterHead, RosterName, rosterNameClass, RosterRow, UseBar } from "@/components/line/roster"
import { openerId } from "@/components/line/use-return-focus"
import { StatusPill } from "@/components/ui/status-chip"
import type { Workload } from "@/gen/paprika/v1/workloads_pb"
import { phaseMark, timeLeft, shareOfRequest } from "./life"
import { charge, placement } from "./workload-model"

const where = (item: Workload) => [placement(item), item.region].filter(Boolean).join(", ")

export function WorkloadTable({ items, now, namespace, hrefFor }: { items: Workload[]; now: number; namespace: string; hrefFor: (uid: string) => string }) {
  return <Roster label="Workloads">
    <thead><tr>
      <RosterHead className="md:w-[20%]">Workload</RosterHead><RosterHead wide>Project</RosterHead><RosterHead wide>Where</RosterHead><RosterHead className="max-md:text-right">State</RosterHead>
      <RosterHead wide className="w-[12%]">Processor</RosterHead><RosterHead wide className="w-[12%]">Memory</RosterHead><RosterHead wide end>So far</RosterHead><RosterHead wide end>Lives for</RosterHead>
    </tr></thead>
    <tbody>{items.map(item => {
      const use = shareOfRequest(item)
      const project = namespace === item.namespace ? item.project : `${item.namespace}/${item.project}`
      const left = timeLeft(item, now)
      return <RosterRow key={item.uid}>
        <RosterName note={<>{project}. {where(item)}.{left && ` ${left}.`}</>}>
          <Link id={openerId(item.uid)} href={hrefFor(item.uid)} className={rosterNameClass}>{item.name}</Link>
        </RosterName>
        <RosterCell wide className="[overflow-wrap:anywhere]">{project}</RosterCell>
        <RosterCell wide>{where(item)}</RosterCell>
        <RosterCell className="max-md:text-right"><StatusPill {...phaseMark(item.phase)}/></RosterCell>
        <RosterCell wide><UseBar percent={use.cpu}/></RosterCell>
        <RosterCell wide><UseBar percent={use.memory}/></RosterCell>
        <RosterCell wide end className="whitespace-nowrap">{item.usage?.accruedCharge ? charge(item.usage.accruedCharge) : <span className="text-muted-foreground">Not reported</span>}</RosterCell>
        <RosterCell wide end className="whitespace-nowrap">{left ?? <span className="text-muted-foreground">No end set</span>}</RosterCell>
      </RosterRow>
    })}</tbody>
  </Roster>
}
