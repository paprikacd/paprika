import type { GetAccessReportResponse, WouldBeRefusal } from "@/gen/paprika/v1/api_pb"

import { roleName } from "../access-words"

/** One person, themselves or through agents, doing one thing. */
export interface RefusalGroup {
  key: string
  who: string
  /** What the last agent calls itself, or empty when they did it themselves. */
  agent: string
  what: string
  needs: string
  /** Where it happened, the latest first. */
  places: string[]
  count: number
  last: number
}

/** The narrowest thing the call named, or empty when it named nothing. */
export function placeOf({ application, project, namespace }: WouldBeRefusal): string {
  const inNamespace = namespace ? `${namespace}/` : ""
  if (application) return `${inNamespace}${application}`
  if (project) return `project ${inNamespace}${project}`
  return namespace && `namespace ${namespace}`
}

/** What would have to change for this to be allowed. */
export function neededFor({ agentLimit, role }: WouldBeRefusal, agentRole: string): string {
  if (agentLimit) return agentRole ? `Agents stop at ${roleName(agentRole)}` : "More than an agent may do"
  return roleName(role)
}

/** The report's entries, which are newest first, by who did what. */
export function groupRefusals({ refusals, agentRole }: Pick<GetAccessReportResponse, "refusals" | "agentRole">): RefusalGroup[] {
  const groups = new Map<string, RefusalGroup>()
  for (const refusal of refusals) {
    const key = JSON.stringify([refusal.subject, Boolean(refusal.agent), refusal.permission])
    const last = Number(refusal.lastUnixMs)
    const place = placeOf(refusal)
    const group = groups.get(key)
    if (group) {
      group.count += Number(refusal.count)
      if (place && !group.places.includes(place)) group.places.push(place)
      continue
    }
    groups.set(key, {
      key, last, places: place ? [place] : [], count: Number(refusal.count),
      who: refusal.email || refusal.subject,
      agent: refusal.agent,
      what: refusal.label,
      needs: neededFor(refusal, agentRole),
    })
  }
  return [...groups.values()]
}
