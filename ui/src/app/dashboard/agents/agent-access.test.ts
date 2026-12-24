import { describe, expect, it } from "vitest"

import { AGENT_SURFACES, agentsSentence, whatItCan, type ConnectedAgent } from "./agent-access"

const NOW = Date.parse("2026-12-23T12:00:00Z")
const [FLEET, OBSERVE] = AGENT_SURFACES

function agent(scopes: string[], days = 20, surface: ConnectedAgent["surface"] = FLEET): ConnectedAgent {
  return {
    id: "grant",
    clientId: "paprika-9fK2",
    scopes,
    expiresAt: new Date(NOW + days * 86_400_000).toISOString(),
    owner: { subject: "alice" },
    yours: true,
    surface,
  }
}

describe("agentsSentence", () => {
  const reads = ["paprika:read"]
  const writes = ["paprika:read", "paprika:write"]
  it.each<[string, ConnectedAgent[], boolean]>([
    ["None can use Paprika as you any more.", [], false],
    ["One agent can use Paprika as you. It cannot change your fleet.", [agent(reads)], false],
    ["One agent can use Paprika as you. It can change your fleet, and runs out in 2 days unless it is used.", [agent(writes, 2.5)], false],
    ["Two agents can use Paprika as you. None of them can change your fleet.", [agent(reads), agent(["paprika:insights:write"], 20, OBSERVE)], false],
    ["Three agents can use Paprika as you. One of them can change your fleet, and one runs out within a day unless it is used.", [agent(writes), agent(reads, 0.4), agent(reads)], false],
    ["Two agents can use Paprika as the person who let them in. Two of them can change the fleet, and two run out within 3 days unless they are used.", [agent(writes, 1), agent(writes, 2)], true],
  ])("says: %s", (sentence, agents, everyone) => {
    expect(agentsSentence(agents, everyone, NOW)).toBe(sentence)
  })

  it("says nothing of running out when the date was not recorded", () => {
    expect(agentsSentence([{ ...agent(reads), expiresAt: undefined }], false, NOW)).toBe("One agent can use Paprika as you. It cannot change your fleet.")
  })
})

describe("whatItCan", () => {
  it("does not claim reading for an agent that may only write", () => {
    expect(whatItCan(agent(["paprika:write"]))).toBe("It can change your fleet, but not see it.")
    expect(whatItCan(agent(["paprika:insights:write"], 20, OBSERVE))).toBe("It can make dashboards, but not read your signals.")
  })
  it("says both when one connection covers the fleet and signals", () => {
    const both = ["paprika:read", "paprika:observe"]
    expect(whatItCan(agent(both))).toBe("It can see your fleet and signals, and change nothing.")
    expect(whatItCan(agent([...both, "paprika:insights:write"]))).toBe("It can see your fleet and signals, and make dashboards.")
    expect(whatItCan(agent([...both, "paprika:write"]))).toBe("It can see your fleet and signals, and change the fleet.")
    expect(whatItCan(agent([...both, "paprika:write", "paprika:insights:write"]))).toBe("It can see and change your fleet and dashboards.")
    expect(whatItCan(agent(["paprika:observe"]))).toBe("It can read your signals, and change nothing.")
  })
  it("does not guess at permissions it does not know", () => {
    expect(whatItCan(agent(["paprika:future"]))).toBe("It has no permission this page knows.")
  })
})
