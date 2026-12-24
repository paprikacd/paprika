import { returnAddress } from "@/lib/return-address"
import { sessionFetch } from "@/lib/session-request"

/**
 * The agents people have let use Paprika as them.
 *
 * Paprika has two agent endpoints, each with its own server and its own
 * grants, so the list is read from both. The shapes mirror agentListResponse
 * and agentEndedResponse in internal/api/mcp/agents.go.
 */
export const AGENT_SURFACES = [
  { prefix: "/mcp", label: "Fleet" },
  { prefix: "/observe", label: "Observe" },
] as const

export type AgentSurface = (typeof AGENT_SURFACES)[number]

interface AgentAccessBody {
  id: string
  clientName?: string
  clientId: string
  returnsTo?: string
  scopes: string[]
  approvedAt?: string
  lastRenewedAt?: string
  accessUntil?: string
  expiresAt?: string
  owner: { subject: string; email?: string; name?: string }
  yours: boolean
}

interface AgentListBody {
  agents: AgentAccessBody[]
  canManageEveryone: boolean
  accessTokenSeconds: number
  signInMaxAgeSeconds: number
  /** Absent from servers older than this page. */
  scopesSupported?: string[]
}

export interface ConnectedAgent extends AgentAccessBody {
  surface: AgentSurface
}

export interface AgentList {
  agents: ConnectedAgent[]
  canManageEveryone: boolean
  /** Surfaces that answered. None means agents are switched off here. */
  answered: AgentSurface[]
  failed: AgentSurface[]
  /** The fleet's address also covers signals, so one connection does for both. */
  oneAddress: boolean
  accessTokenSeconds: number
  signInMaxAgeSeconds: number
}

async function readSurface(
  surface: AgentSurface,
  everyone: boolean,
  signal?: AbortSignal,
): Promise<AgentListBody | null> {
  const get = (query: string) =>
    sessionFetch(`${surface.prefix}/agents${query}`, { cache: "no-store", signal }, true)

  let response = await get(everyone ? "?everyone=true" : "")
  // Admin on one endpoint does not have to mean admin on the other.
  if (everyone && response.status === 403) response = await get("")
  if (response.status === 404) return null
  if (!response.ok) throw new Error(`${surface.label} answered ${response.status}`)
  // Where an endpoint is off, the console itself answers with its HTML shell.
  if (!response.headers.get("Content-Type")?.includes("json")) return null
  return (await response.json()) as AgentListBody
}

export async function listAgents(everyone: boolean, signal?: AbortSignal): Promise<AgentList> {
  const results = await Promise.allSettled(
    AGENT_SURFACES.map((surface) => readSurface(surface, everyone, signal)),
  )
  signal?.throwIfAborted()

  const list: AgentList = {
    agents: [],
    canManageEveryone: false,
    answered: [],
    failed: [],
    oneAddress: false,
    accessTokenSeconds: 0,
    signInMaxAgeSeconds: 0,
  }
  results.forEach((result, index) => {
    const surface = AGENT_SURFACES[index]
    if (result.status === "rejected") {
      list.failed.push(surface)
      return
    }
    if (result.value === null) return
    list.answered.push(surface)
    if (surface.label === "Fleet") list.oneAddress = result.value.scopesSupported?.includes("paprika:observe") ?? false
    list.canManageEveryone ||= result.value.canManageEveryone
    list.accessTokenSeconds = Math.max(list.accessTokenSeconds, result.value.accessTokenSeconds)
    list.signInMaxAgeSeconds = Math.max(list.signInMaxAgeSeconds, result.value.signInMaxAgeSeconds)
    list.agents.push(...result.value.agents.map((agent) => ({ ...agent, surface })))
  })
  if (list.answered.length === 0 && list.failed.length > 0) {
    throw new Error("No agent endpoint answered")
  }
  list.agents.sort((a, b) => (b.lastRenewedAt ?? "").localeCompare(a.lastRenewedAt ?? ""))
  return list
}

/**
 * Ends one agent's access. Resolves to when what it already holds stops
 * working, or undefined when the access had already gone.
 */
export async function endAgentAccess(agent: ConnectedAgent): Promise<string | undefined> {
  const response = await sessionFetch(
    `${agent.surface.prefix}/agents/${encodeURIComponent(agent.id)}`,
    { method: "DELETE", cache: "no-store" },
  )
  if (response.status === 404) return undefined
  if (!response.ok) throw new Error("Paprika could not end this access. Try again.")
  const body = (await response.json()) as { accessUntil?: string }
  return body.accessUntil
}

export function agentKey(agent: ConnectedAgent): string {
  return `${agent.surface.prefix}/${agent.id}`
}

const SCOPE_LABELS: Record<string, string> = {
  "paprika:read": "See your fleet",
  "paprika:write": "Change your fleet",
  "paprika:observe": "Read your signals",
  "paprika:insights:write": "Make dashboards",
}

export function scopeLabel(scope: string): string {
  return SCOPE_LABELS[scope] ?? scope
}

export function canChangeThings(agent: ConnectedAgent): boolean {
  return agent.scopes.some((scope) => scope.endsWith(":write"))
}

/** What each endpoint can grant, in the order the page draws it. */
export const SURFACE_SCOPES: Record<AgentSurface["label"], readonly string[]> = {
  Fleet: ["paprika:read", "paprika:write"],
  Observe: ["paprika:observe", "paprika:insights:write"],
}

const holdsAny = (agent: ConnectedAgent, scopes: readonly string[]) => scopes.some((scope) => agent.scopes.includes(scope))

/** What an agent can look at: its own endpoint's part, and any other it was let use there. */
export function partsOf(agent: ConnectedAgent): AgentSurface["label"][] {
  const parts = AGENT_SURFACES.map((surface) => surface.label).filter((label) => holdsAny(agent, SURFACE_SCOPES[label]))
  return parts.length ? parts : [agent.surface.label]
}

/** What an agent may do, as a sentence. A list row on a phone has one line for it. */
export function whatItCan(agent: ConnectedAgent, whose = "your"): string {
  const has = (scope: string) => agent.scopes.includes(scope)
  if (has("paprika:read") && has("paprika:observe")) {
    const both = `It can see ${whose} fleet and signals`
    if (has("paprika:write")) return has("paprika:insights:write") ? `It can see and change ${whose} fleet and dashboards.` : `${both} and change the fleet.`
    return has("paprika:insights:write") ? `${both} and make dashboards.` : `${both}, and change nothing.`
  }
  return partsOf(agent).map((part) => whatItCanIn(part, agent, whose)).join(" ")
}

function whatItCanIn(part: AgentSurface["label"], agent: ConnectedAgent, whose: string): string {
  const has = (scope: string) => agent.scopes.includes(scope)
  if (part === "Fleet") {
    const fleet = `${whose} fleet`
    if (has("paprika:read")) {
      return has("paprika:write") ? `It can see and change ${fleet}.` : `It can see ${fleet}, and change nothing.`
    }
    if (has("paprika:write")) return `It can change ${fleet}, but not see it.`
  } else {
    const signals = `${whose} signals`
    if (has("paprika:observe")) {
      return has("paprika:insights:write") ? `It can read ${signals} and make dashboards.` : `It can read ${signals}, and change nothing.`
    }
    if (has("paprika:insights:write")) return `It can make dashboards, but not read ${signals}.`
  }
  return "It has no permission this page knows."
}

/** Where approval sends the browser back to: a site, or the agent's own computer. */
export function returnPlace(returnsTo: string | undefined): string {
  if (!returnsTo) return "Not recorded"
  const back = returnAddress(returnsTo)
  return back.local ? "The computer it runs on" : back.host
}

const DAY = 86_400_000
/** An agent this close to running out is worth a word. */
const SOON_DAYS = 3

/** Whole days until an unused agent runs out, when that is soon. */
export function runsOutSoon(agent: ConnectedAgent, now = Date.now()): number | undefined {
  const at = parse(agent.expiresAt)?.getTime()
  if (at === undefined) return undefined
  const days = Math.max(0, Math.floor((at - now) / DAY))
  return days < SOON_DAYS ? days : undefined
}

export function inDays(days: number): string {
  if (days === 0) return "within a day"
  return days === 1 ? "in a day" : `in ${days} days`
}

const NUMBERS = ["None", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine", "Ten"]
const inWords = (count: number) => NUMBERS[count] ?? String(count)

/** How things stand, for the top of the page. `agents` leaves out what was ended here. */
export function agentsSentence(agents: readonly ConnectedAgent[], everyone: boolean, now = Date.now()): string {
  const as = everyone ? "the person who let them in" : "you"
  const fleet = everyone ? "the fleet" : "your fleet"
  if (agents.length === 0) return `None can use Paprika as ${as} any more.`

  const changers = agents.filter((agent) => agent.scopes.includes("paprika:write")).length
  const ending = agents.map((agent) => runsOutSoon(agent, now)).filter((days) => days !== undefined)
  if (agents.length === 1) {
    const runsOut = ending.length ? `, and runs out ${inDays(ending[0])} unless it is used` : ""
    return `One agent can use Paprika as ${as}. It ${changers ? "can" : "cannot"} change ${fleet}${runsOut}.`
  }
  const change = `${inWords(changers)} of them can change ${fleet}`
  const runsOut =
    ending.length === 0
      ? ""
      : ending.length === 1
        ? `, and one runs out ${inDays(ending[0])} unless it is used`
        : `, and ${inWords(ending.length).toLowerCase()} run out within ${SOON_DAYS} days unless they are used`
  return `${inWords(agents.length)} agents can use Paprika as ${as}. ${change}${runsOut}.`
}

export function ownerLabel(agent: ConnectedAgent): string {
  return agent.owner.email || agent.owner.name || agent.owner.subject
}

export function hoursLabel(seconds: number): string {
  const hours = Math.max(1, Math.round(seconds / 3600))
  return hours === 1 ? "an hour" : `${hours} hours`
}

export function daysLabel(seconds: number): string {
  const days = seconds / 86_400
  if (days < 1) return hoursLabel(seconds)
  const whole = Math.round(days)
  return whole === 1 ? "a day" : `${whole} days`
}

const dayFormat = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric" })
const momentFormat = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
})

export function parse(value: string | undefined): Date | undefined {
  if (!value) return undefined
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? undefined : date
}

export function dayLabel(value: string | undefined): string | undefined {
  const date = parse(value)
  return date && dayFormat.format(date)
}

export function momentLabel(value: string | undefined): string | undefined {
  const date = parse(value)
  return date && momentFormat.format(date)
}
