/**
 * What an agent can be let do, on each surface it can connect to.
 *
 * Every area is one question with the same answers: look, or look and change,
 * and nothing where another area is left. Every area starts on look. Changing
 * is never the answer until a person picks it, whatever the agent asked for.
 */

export type Level = "nothing" | "look" | "change"

export interface Area {
  id: "fleet" | "signals"
  name: string
  scopes: Record<Exclude<Level, "nothing">, string>
  say: Record<Level, string>
  /** Changing is offered only to an agent that asks for it by name. */
  changeOnlyWhenAsked?: boolean
}

export type Levels = Record<Area["id"], Level>

export const START: Levels = { fleet: "look", signals: "look" }

const FLEET: Area = {
  id: "fleet",
  name: "Your fleet",
  scopes: { look: "paprika:read", change: "paprika:write" },
  say: {
    nothing: "It can’t see your applications or clusters.",
    look: "Applications, clusters, pipelines, rollouts, releases and logs. It can change nothing.",
    change:
      "As you, it can also sync applications, approve or reject deployment gates, roll back releases, restart workloads, and control pipelines and rollouts: promote, abort, cancel, hold, resume, retry or skip steps.",
  },
}

const SIGNALS: Area = {
  id: "signals",
  name: "Your signals",
  changeOnlyWhenAsked: true,
  scopes: { look: "paprika:observe", change: "paprika:insights:write" },
  say: {
    nothing: "It can’t see your metrics, logs, traces or dashboards.",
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
 * What this request asks about. The fleet's address also covers signals where
 * the server says so. What the agent asked for is a ceiling here too: one that
 * asked for the fleet alone is only ever offered the fleet.
 */
export function areasAsked(own: Area, requested: readonly string[] | null, supported: readonly string[] | undefined): Area[] {
  const other = own === FLEET ? SIGNALS : FLEET
  const asksFor = (area: Area) => requested === null || requested.includes(area.scopes.look) || requested.includes(area.scopes.change)
  if (!supported?.includes(other.scopes.look) || !asksFor(other)) return [own]
  return asksFor(own) ? [own, other] : [other]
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

export function scopesFor(areas: readonly Area[], levels: Levels): string[] {
  return areas.flatMap((area) => {
    const level = levels[area.id]
    if (level === "nothing") return []
    return level === "change" ? [area.scopes.look, area.scopes.change] : [area.scopes.look]
  })
}
