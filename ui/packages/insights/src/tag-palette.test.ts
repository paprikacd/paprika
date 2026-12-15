import { describe, expect, it } from "vitest"
import { getTagTone, getTagToneSpec, normalizeTagName, TAG_PALETTE, TAG_TONE_ORDER } from "./tag-palette"

describe("tag-palette", () => {
  it("normalizes leading hashes, casing, and whitespace", () => {
    expect(normalizeTagName("#SLO")).toBe("slo")
    expect(normalizeTagName("  ##Tier-1 ")).toBe("tier-1")
    expect(getTagTone("#SLO")).toBe(getTagTone("slo"))
    expect(getTagTone("  Postgres ")).toBe(getTagTone("postgres"))
  })

  it("assigns distinct pastel tones to common co-occurring operational tags", () => {
    const sloSet = [getTagTone("slo"), getTagTone("latency"), getTagTone("tier-1")]
    expect(new Set(sloSet).size).toBe(3)

    const dbSet = [getTagTone("postgres"), getTagTone("pool"), getTagTone("saturation")]
    expect(new Set(dbSet).size).toBe(3)

    const incidentSet = [getTagTone("incident"), getTagTone("payments"), getTagTone("postgres")]
    expect(new Set(incidentSet).size).toBe(3)
  })

  it("deterministically distributes arbitrary tags across valid pastel palette specs", () => {
    const sampleTags = [
      "canary-west",
      "grpc-mesh",
      "shard-04",
      "billing-sync",
      "eu-central",
      "webhook-v2",
      "worker-pool",
      "cache-miss",
      "retry-budget",
      "ingress-tls",
      "queue-depth",
      "helm-drift",
    ]
    const tones = sampleTags.map((t) => getTagTone(t))
    for (const tone of tones) {
      expect(TAG_TONE_ORDER).toContain(tone)
      const spec = TAG_PALETTE[tone]
      expect(spec.bg).toMatch(/^#[0-9a-f]{6}$/i)
      expect(spec.fg).toMatch(/^#[0-9a-f]{6}$/i)
      expect(spec.darkBg).toMatch(/^#[0-9a-f]{6}$/i)
      expect(spec.darkFg).toMatch(/^#[0-9a-f]{6}$/i)
    }
    // At least 4 distinct pastel hues across 12 arbitrary tags
    expect(new Set(tones).size).toBeGreaterThanOrEqual(4)
    // Deterministic across repeated calls
    expect(getTagToneSpec("billing-sync")).toEqual(getTagToneSpec("billing-sync"))
  })
})
