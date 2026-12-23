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

const LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "[::1]"])

/** Where approval sends the browser back to: a site, or the agent's own computer. */
export function returnPlace(returnsTo: string | undefined): string {
  if (!returnsTo) return "Not recorded"
  try {
    const url = new URL(returnsTo)
    if (LOOPBACK_HOSTS.has(url.hostname)) return "The computer it runs on"
    return url.host || returnsTo
  } catch {
    return returnsTo
  }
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

function parse(value: string | undefined): Date | undefined {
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
