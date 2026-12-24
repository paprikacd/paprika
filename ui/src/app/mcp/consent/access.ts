/**
 * What an agent can be let do, on each surface it can connect to.
 *
 * Every area is one question with the same answers: look, or look and change.
 * Looking is the least there is. Changing is never the answer until a person
 * picks it, whatever the agent asked for.
 */

export type Level = "look" | "change"

export interface Area {
  name: string
  scopes: Record<Level, string>
  say: Record<Level, string>
  /** Changing is offered only to an agent that asks for it by name. */
  changeOnlyWhenAsked?: boolean
}

const FLEET: Area = {
  name: "Your fleet",
  scopes: { look: "paprika:read", change: "paprika:write" },
  say: {
    look: "Applications, clusters, pipelines, rollouts, releases and logs. It can change nothing.",
    change:
      "As you, it can also sync applications, approve or reject deployment gates, roll back releases, restart workloads, and control pipelines and rollouts: promote, abort, cancel, hold, resume, retry or skip steps.",
  },
}

const SIGNALS: Area = {
  name: "Your signals",
  changeOnlyWhenAsked: true,
  scopes: { look: "paprika:observe", change: "paprika:insights:write" },
  say: {
    look: "Metrics, logs, traces and saved dashboards you can already see. It can change nothing.",
    change: "As you, it can also make and change dashboards and saved searches. Never sources or applications.",
  },
}

export interface Surface {
  /** Where its authorize endpoints are. */
  prefix: string
  area: Area
}

const SURFACES: Record<string, Surface> = {
  fleet: { prefix: "/mcp", area: FLEET },
  observe: { prefix: "/observe", area: SIGNALS },
}

/**
 * The surface a consent address names. Anything but a known name is the fleet,
 * so the address can only ever choose between Paprika's own endpoints.
 */
export function surfaceNamed(name: string | null): Surface {
  return name && Object.hasOwn(SURFACES, name) ? SURFACES[name] : SURFACES.fleet
}

/**
 * Whether changing can be picked at all. What the agent asked for is a
 * ceiling; one that asked for nothing in particular has none for the fleet, and
 * stays read-only for signals.
 */
export function canOfferChange(area: Area, requested: readonly string[] | null, supported: readonly string[] | undefined): boolean {
  const scope = area.scopes.change
  return (requested === null ? !area.changeOnlyWhenAsked : requested.includes(scope)) && (supported === undefined || supported.includes(scope))
}

export function scopesFor(area: Area, level: Level): string[] {
  return level === "change" ? [area.scopes.look, area.scopes.change] : [area.scopes.look]
}
