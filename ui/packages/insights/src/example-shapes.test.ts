import { describe, expect, it } from "vitest"
import { createExampleCatalogQuery, type FixtureDefinition } from "./example-catalog-query"
import { episodeAt, incidentAt, incidentsBetween, releasesBetween, scenarioSeed, seedOf, shapeSeeds, shapeValue, siteSeed, surgesBetween, validateShape, type FixtureShape } from "./example-shapes"
import { compileSloQuery } from "./slo"
import { sloSpendQuery } from "./slo-history"

// Tuesday 1 December 2026, 06:00 UTC. Tests read the day in UTC unless they say otherwise.
const end = Date.UTC(2026, 11, 1, 6) / 1000
const context = { step: 60, offset: 0 }
const at = (shape: FixtureShape, base: number, time: number, identity = "series", step = 60) =>
  shapeValue(shape, base, shapeSeeds(shape, identity), time, { ...context, step })
const hourOf = (day: number, hour: number) => Date.UTC(2026, 11, day, hour) / 1000

/** The moment in the thirty days before `end` when a scenario's incident is strongest. */
function worstMoment(scenario: string) {
  const seed = shapeSeeds({ profile: "errors", scenario }, "x").scenario
  let best = { time: 0, level: 0 }
  for (let time = end - 30 * 86400; time <= end; time += 30) {
    const level = incidentAt(seed, time)
    if (level > best.level) best = { time, level }
  }
  return best
}

describe("sample shapes", () => {
  it("draws a line of its own for each series, and keeps the slow movement at a coarser step", () => {
    // That one moment reads the same whatever range asked for it is checked through the engine, further down.
    const shape: FixtureShape = { profile: "traffic" }
    expect(at(shape, 900, end - 1800, "other")).not.toBe(at(shape, 900, end - 1800))
    // A coarser step drops the waves it cannot show and keeps the slower movement.
    expect(Math.abs(at(shape, 900, end - 1800, "series", 600) / at(shape, 900, end - 1800) - 1)).toBeLessThan(.12)
  })

  it("follows the local day and the week", () => {
    // Without `night` and `phase` a series picks its own night level and shifts its day by a few minutes.
    const shape: FixtureShape = { profile: "traffic", amount: 0, jitter: 0, incident: 0, night: .34, phase: 0 }
    const afternoon = at(shape, 1000, hourOf(1, 15)), night = at(shape, 1000, hourOf(1, 4))
    expect(afternoon).toBeGreaterThan(900)
    expect(night).toBeCloseTo(340)
    // Saturday 5 December carries about a quarter less than Tuesday at the same hour.
    expect(at(shape, 1000, hourOf(5, 15)) / afternoon).toBeCloseTo(.74)
    // Nine hours east, the same afternoon peak falls nine hours earlier in UTC.
    const east = shapeValue(shape, 1000, shapeSeeds(shape, "series"), hourOf(1, 6), { step: 60, offset: 9 * 3600 })
    expect(east).toBeCloseTo(afternoon)
  })

  it("lines up an incident across the series that share a scenario", () => {
    const { time, level } = worstMoment("checkout")
    expect(level).toBeGreaterThan(.6)
    const calm = time - 2 * 3600
    const scenario = "checkout"
    expect(at({ profile: "outage", scenario }, 1, time)).toBe(0)
    expect(at({ profile: "errors", scenario, amount: 0 }, .1, time)).toBeGreaterThan(1.5)
    expect(at({ profile: "latency", scenario, amount: 0 }, 100, time) / at({ profile: "latency", scenario, amount: 0, incident: 0 }, 100, time)).toBeGreaterThan(2.4)
    expect(at({ profile: "traffic", scenario, amount: 0 }, 1000, time) / at({ profile: "traffic", scenario, amount: 0, incident: 0 }, 1000, time)).toBeLessThan(.85)
    // Another scenario is unaffected, and two hours earlier nothing is wrong.
    expect(at({ profile: "outage", scenario: "search" }, 1, time)).toBe(1)
    expect(incidentAt(seedOf("scenario:checkout"), calm)).toBeLessThan(level)
  })

  it("keeps one latency histogram consistent with its quantiles", () => {
    const { time } = worstMoment("payments")
    for (const moment of [end - 300, time]) {
      const bounds = [.025, .05, .1, .25, .5, 1, 2.5, undefined]
      const buckets = bounds.map(le => at({ profile: "histogram", le, median: .12, group: "latency", scenario: "payments" }, 800, moment))
      for (let index = 1; index < buckets.length; index++) expect(buckets[index]).toBeGreaterThanOrEqual(buckets[index - 1])
      const quantile = (q: number) => at({ profile: "quantile", q, group: "latency", scenario: "payments", amount: .14 }, .12, moment)
      expect(quantile(.5)).toBeLessThan(quantile(.95))
      expect(quantile(.95)).toBeLessThan(quantile(.99))
      // Half of the requests finish under the median, give or take the tail noise of the quantile line.
      const underMedian = at({ profile: "histogram", le: quantile(.5), median: .12, group: "latency", scenario: "payments" }, 800, moment)
      expect(underMedian / buckets.at(-1)!).toBeCloseTo(.5, 1)
    }
  })

  it("rounds counts and keeps a value inside its bounds", () => {
    const replicas: FixtureShape = { profile: "walk", amount: .4, integer: true, min: 2 }
    const bounded: FixtureShape = { profile: "saturation", amount: .5, max: 100 }
    for (let time = end - 86400; time <= end; time += 600) {
      const count = at(replicas, 6, time)
      expect(Number.isInteger(count)).toBe(true)
      expect(count).toBeGreaterThanOrEqual(2)
      expect(at(bounded, 92, time)).toBeLessThanOrEqual(100)
    }
  })

  it("climbs and drops back as a sawtooth, and settles when cycles are too short to draw", () => {
    const shape: FixtureShape = { profile: "sawtooth", period: 1800, amount: .5 }
    const values = Array.from({ length: 181 }, (_, index) => at(shape, 400, end - 10800 + index * 60))
    const drops = values.filter((value, index) => index > 0 && value < values[index - 1] - 40).length
    expect(drops).toBeGreaterThanOrEqual(5)
    expect(Math.min(...values)).toBeGreaterThan(390)
    expect(Math.max(...values)).toBeLessThan(610)
    const coarse = Array.from({ length: 50 }, (_, index) => at(shape, 400, end - 50 * 7200 + index * 7200, "series", 7200))
    expect(Math.max(...coarse) - Math.min(...coarse)).toBeLessThan(12)
  })

  it("never draws a negative value, however large a fixture sets the movement", () => {
    for (const profile of ["traffic", "latency", "saturation", "sawtooth", "walk", "level", "errors"] as const)
      for (let time = end - 6 * 3600; time <= end; time += 300)
        expect(at({ profile, amount: 4 }, 10, time), profile).toBeGreaterThanOrEqual(0)
    expect(() => validateShape({ profile: "sawtooth", amount: -10 })).toThrow("Sample shapes need a known profile")
  })

  it("reports an outage at a coarse step only when its height falls inside the step", () => {
    const { time } = worstMoment("checkout")
    const outage: FixtureShape = { profile: "outage", scenario: "checkout" }
    // An hour-long step that ends after the incident still holds it; one that ends a day later does not.
    expect(at(outage, 1, time + 1800, "series", 3600)).toBe(0)
    expect(at(outage, 1, time + 86400, "series", 3600)).toBe(1)
    // The same moment reads the same at a fine and at a coarse step when the incident is at its height.
    expect(at(outage, 1, time, "series", 15)).toBe(0)
    expect(at(outage, 1, time, "series", 600)).toBe(0)
  })

  it("lifts every series of a site in a rush, and lets the replicas and the queue answer it", () => {
    const rushes = surgesBetween(siteSeed("shop"), hourOf(1, 0), hourOf(2, 0), 0)
    // A lunchtime and an evening rush every day; on one weekday of each week the evening one is a larger sale.
    expect(rushes).toHaveLength(2)
    expect(rushes[0].name).toBe("Lunchtime rush")
    const week = surgesBetween(siteSeed("shop"), hourOf(7, 0), hourOf(14, 0), 0)
    expect(week.filter(item => item.name === "Weekly sale")).toHaveLength(1)
    expect(week.filter(item => item.name === "Evening rush")).toHaveLength(6)
    const rush = rushes[1], middle = rush.start + rush.duration / 2, before = rush.start - 3600
    const quiet = { amount: 0, jitter: 0, incident: 0, release: 0 }
    const traffic: FixtureShape = { profile: "traffic", site: "shop", ...quiet }
    expect(at(traffic, 1000, middle) / at({ ...traffic, site: undefined }, 1000, middle)).toBeGreaterThan(1.3)
    expect(at({ ...traffic, surge: 0 }, 1000, middle)).toBeCloseTo(at({ ...traffic, site: undefined }, 1000, middle))
    // Another site's rush falls at another minute, so the two do not move together.
    expect(surgesBetween(siteSeed("other"), hourOf(1, 0), hourOf(2, 0), 0)[1].start).not.toBe(rush.start)
    expect(at({ profile: "saturation", site: "shop", max: 100, ...quiet }, 60, middle)).toBeGreaterThan(at({ profile: "saturation", max: 100, ...quiet }, 60, middle) * 1.1)
    expect(at({ profile: "errors", site: "shop", ...quiet }, 1, middle)).toBeGreaterThan(1.3)
    // The autoscaler arrives a few minutes late, in whole replicas; the queue builds through the rush and drains after.
    const replicas: FixtureShape = { profile: "replicas", site: "shop", ...quiet }
    expect(Number.isInteger(at(replicas, 12, middle))).toBe(true)
    expect(at(replicas, 12, middle + 300)).toBeGreaterThan(at(replicas, 12, before))
    const queue: FixtureShape = { profile: "queue", site: "shop", ...quiet, batch: 0 }
    expect(at(queue, 20, rush.start + rush.duration)).toBeGreaterThan(2 * at(queue, 20, before))
    expect(at(queue, 20, rush.start + rush.duration + 4 * 3600)).toBeLessThan(at(queue, 20, rush.start + rush.duration) / 2)
  })

  it("moves latency at a release, and raises errors on a bad one until it is rolled back", () => {
    const seed = scenarioSeed("checkout")
    const releases = releasesBetween(seed, end - 30 * 86400, end, 0)
    // Two on a weekday and now and then a fix at the weekend: about forty-five a month, and about one in five is bad.
    expect(releases.length).toBeGreaterThan(38)
    expect(releases.length).toBeLessThan(54)
    const weekend = releases.filter(release => [0, 6].includes(new Date(release.start * 1000).getUTCDay()))
    expect(weekend.length).toBeLessThan(6)
    expect(releases.filter(release => release.bad).length).toBeLessThan(releases.length / 2)
    const bad = releases.find(release => release.bad)!
    expect(bad).toBeDefined()
    const during = bad.start + bad.badFor / 2, after = bad.start + bad.badFor + 1800
    const errors: FixtureShape = { profile: "errors", scenario: "checkout", amount: 0, jitter: 0, incident: 0 }
    expect(at(errors, 1, during) / at({ ...errors, release: 0 }, 1, during)).toBeGreaterThan(5)
    expect(at(errors, 1, after) / at({ ...errors, release: 0 }, 1, after)).toBeLessThan(1.5)
    // A rollout splits the traffic between the two versions without losing any.
    const good = releases.find(release => !release.bad)!, split = good.start + good.rollout / 2
    const traffic: FixtureShape = { profile: "traffic", scenario: "checkout", group: "requests", amount: 0, jitter: 0, incident: 0 }
    const stable = at({ ...traffic, rollout: "stable" }, 1000, split), canary = at({ ...traffic, rollout: "canary" }, 1000, split)
    expect(canary).toBeGreaterThan(0)
    expect(stable + canary).toBeCloseTo(at(traffic, 1000, split))
    expect(at({ ...traffic, rollout: "canary" }, 1000, good.start - 3600)).toBe(0)
  })

  it("holds a long incident for hours, and lets a state outlast the incident that caused it", () => {
    const seed = scenarioSeed("checkout")
    const month = incidentsBetween(seed, end - 30 * 86400, end)
    const long = month.filter(incident => incident.long), major = month.filter(incident => incident.major && !incident.long)
    // About three long incidents a month, each of two to eight hours; short ones are far more common.
    expect(long.length).toBeGreaterThan(0)
    expect(long.length).toBeLessThan(9)
    for (const incident of long) { expect(incident.duration).toBeGreaterThanOrEqual(2 * 3600); expect(incident.duration).toBeLessThanOrEqual(8 * 3600) }
    expect(month.length).toBeGreaterThan(8 * long.length)
    const episode = long[0], middle = episode.start + episode.duration / 2
    expect(episodeAt(seed, middle)).toBeGreaterThan(.5)
    expect(episodeAt(seed, episode.start - 60)).toBe(0)
    // It strains a series less sharply than a short incident does, for much longer.
    const errors: FixtureShape = { profile: "errors", scenario: "checkout", amount: 0, jitter: 0, release: 0 }
    const lifted = at(errors, 1, middle) / at({ ...errors, incident: 0 }, 1, middle)
    expect(lifted).toBeGreaterThan(3)
    expect(lifted).toBeLessThan(12)
    // An availability line that only a long incident takes down, at a fine and at a coarse step.
    const up: FixtureShape = { profile: "outage", scenario: "checkout", amount: .8 }
    expect(at(up, 1, middle)).toBe(0)
    expect(at(up, 1, middle, "series", 7200)).toBe(0)
    const short = major[0]
    expect(short).toBeDefined()
    expect(at(up, 1, short.start + short.duration / 2)).toBe(1)
    expect(at({ profile: "outage", scenario: "checkout" }, 1, short.start + short.duration / 2)).toBe(0)
    // A state: breaching during the long incident, at risk for the hours it is held afterwards, then healthy again.
    const state: FixtureShape = { profile: "outage", scenario: "checkout", amount: .8, dip: .5, hold: 8 }
    expect(at(state, 2, middle)).toBe(0)
    const calm = (from: number) => incidentsBetween(seed, from - 9 * 3600, from).every(incident => !incident.major)
    const over = episode.start + episode.duration
    expect(at(state, 2, over + 2 * 3600)).toBe(1)
    const later = [12, 16, 20, 30, 40].map(hours => over + hours * 3600).find(calm)!
    expect(at(state, 2, later)).toBe(2)
    expect(at({ ...state, hold: undefined }, 2, over + 2 * 3600)).toBe(2)
  })

  it("draws one hump a day and a price that drifts over days", () => {
    const solar: FixtureShape = { profile: "bell", center: 12.5, width: 3, amount: 0, jitter: 0 }
    expect(at(solar, 1000, hourOf(1, 12) + 1800)).toBeCloseTo(1000, 0)
    expect(at(solar, 1000, hourOf(1, 9) + 1800)).toBeCloseTo(1000 / Math.E, 0)
    expect(at(solar, 1000, hourOf(1, 0) + 1800)).toBeLessThan(1)
    const price: FixtureShape = { profile: "price", amount: .1, jitter: 0 }
    const days = Array.from({ length: 30 }, (_, index) => at(price, 100, end - index * 86400, "series", 7200))
    expect(Math.min(...days)).toBeGreaterThan(70)
    expect(Math.max(...days)).toBeLessThan(140)
    expect(Math.max(...days) - Math.min(...days)).toBeGreaterThan(3)
    // A hump centred on midnight is whole on both sides of it.
    const night: FixtureShape = { profile: "bell", center: 0, width: 2, amount: 0, jitter: 0 }
    expect(at(night, 1000, hourOf(1, 23))).toBeCloseTo(at(night, 1000, hourOf(2, 1)), 0)
    expect(at(night, 1000, hourOf(1, 23))).toBeGreaterThan(700)
    // The largest movement a fixture may ask for still draws a finite price.
    expect(Number.isFinite(at({ profile: "price", amount: 100 }, 100, end))).toBe(true)
    // One step to the next moves far less than one day to the next.
    expect(Math.abs(at(price, 100, end, "series", 7200) / at(price, 100, end - 7200, "series", 7200) - 1)).toBeLessThan(.03)
  })

  it("refuses a shape it cannot draw", () => {
    for (const shape of [
      { profile: "sine" }, { profile: "quantile" }, { profile: "quantile", q: 1 }, { profile: "histogram" },
      { profile: "histogram", median: .1, le: 0 }, { profile: "walk", amount: Number.NaN }, { profile: "sawtooth", period: 0 },
      { profile: "level", min: 5, max: 1 }, { profile: "traffic", scenario: "" }, { profile: "traffic", site: "" }, { profile: "traffic", jitter: -1 },
      { profile: "outage", hold: -1 }, { profile: "level", dip: 2 }, { profile: "traffic", rollout: "blue" }, { profile: "bell", width: 0 },
      // Settings that pass for numbers and then overflow, freeze the page or draw half a hump.
      { profile: "price", amount: 2000 }, { profile: "queue", period: 2e10 }, { profile: "bell", center: 30 }, { profile: "errors", incident: 1e6 },
    ]) expect(() => validateShape(shape as FixtureShape)).toThrow("Sample shapes need a known profile")
    expect(() => validateShape({ profile: "histogram", median: .1 })).not.toThrow()
  })
})

describe("shaped series in the sample catalog", () => {
  const fixtures: readonly FixtureDefinition[] = [{ id: "shaped", metric: "paprika_example_shaped", series: [
    { name: "Requests", labels: { service: "checkout" }, base: 900, shape: { profile: "traffic", scenario: "checkout" } },
    { name: "Gapped", labels: { service: "search" }, base: 5, gaps: [{ from: 1, to: 1 }], shape: { profile: "level" } },
  ] }]
  const engine = createExampleCatalogQuery(fixtures, { utcOffsetMinutes: 0 })
  const signal = new AbortController().signal
  const query = (expression: string, start: number, step = 60) =>
    engine.query({ providerId: "example-prometheus", kind: "metrics", query: expression, start, end, step }, signal)

  it("answers a narrower range with the same points the wider range drew", async () => {
    const wide = (await query('paprika_example_shaped{service="checkout"}', end - 7200)).series![0].points
    const narrow = (await query('paprika_example_shaped{service="checkout"}', end - 3600)).series![0].points
    expect(wide).toHaveLength(121)
    expect(narrow).toEqual(wide.slice(60))
    expect(new Set(wide.map(point => point.value)).size).toBeGreaterThan(100)
  })

  it("applies the selector's factor and keeps declared gaps", async () => {
    const plain = (await query('paprika_example_shaped{service="checkout"}', end - 3600)).series![0].points
    const doubled = (await query('paprika_example_shaped{service="checkout"} * 2', end - 3600)).series![0].points
    expect(doubled.map(point => point.value)).toEqual(plain.map(point => point.value! * 2))
    expect((await query('paprika_example_shaped{service="search"}', end - 3600)).series![0].points.at(-1)!.value).toBeNull()
  })

  it("follows the day in the time zone it is given", async () => {
    const shape: FixtureShape = { profile: "traffic", amount: 0, incident: 0 }
    const zone = (utcOffsetMinutes: number) => createExampleCatalogQuery([{ id: "zone", metric: "paprika_example_zone", series: [{ name: "Requests", labels: {}, base: 1000, shape }] }], { utcOffsetMinutes })
      .query({ providerId: "example-prometheus", kind: "metrics", query: "paprika_example_zone", start: end, end, step: 60 }, signal)
    // 06:00 UTC is early morning in UTC and mid afternoon nine hours east.
    expect((await zone(540)).series![0].points[0].value!).toBeGreaterThan((await zone(0)).series![0].points[0].value! * 1.8)
  })

  it("refuses a shaped series that also declares the stretched wave", () => {
    expect(() => createExampleCatalogQuery([{ id: "mixed", metric: "paprika_example_mixed", series: [{ name: "Mixed", labels: {}, base: 5, variation: 1, shape: { profile: "level" } }] }]))
      .toThrow("takes its movement from the shape")
    expect(() => createExampleCatalogQuery([{ id: "unknown", metric: "paprika_example_unknown", series: [{ name: "Unknown", labels: {}, base: 5, shape: { profile: "sine" } as unknown as FixtureShape }] }]))
      .toThrow("Sample shapes need a known profile")
  })
})

describe("incident records and objectives in the sample catalog", () => {
  const services = ["checkout", "search"]
  const fixtures: readonly FixtureDefinition[] = [
    { id: "requests", metric: "paprika_example_requests", series: services.map((service, index) => ({ name: service, labels: { service }, base: 900 - index * 300, shape: { profile: "traffic", scenario: service } })) },
    { id: "failures", metric: "paprika_example_failures", series: services.map(service => ({ name: service, labels: { service }, base: .4, shape: { profile: "errors", scenario: service } })) },
    { id: "up", metric: "paprika_example_up", series: services.map(service => ({ name: service, labels: { service }, base: 1, shape: { profile: "outage", scenario: service } })) },
    { id: "incidents", metric: "paprika_example_incidents", incidents: { sources: services.map(service => ({ scenario: service, service })) } },
    { id: "history", metric: "paprika_example_history", incidents: { sources: [{ scenario: "checkout", service: "checkout" }], days: 30 } },
    { id: "major", metric: "paprika_example_major", incidents: { sources: [{ scenario: "checkout", service: "checkout" }], days: 30, major: true } },
    { id: "events", metric: "paprika_example_events", incidents: { sources: services.map(service => ({ scenario: service, service })), releases: true, site: "shop" } },
  ]
  const engine = createExampleCatalogQuery(fixtures, { utcOffsetMinutes: 0 })
  const signal = new AbortController().signal
  const day = { start: end - 7 * 86400, end, step: 600 }
  const records = (query: object, range = day) => engine.query({ providerId: "example-records", kind: "records", query: JSON.stringify(query), ...range }, signal)

  it("lists the incidents the series react to, newest first, and filters them by service", async () => {
    const frame = (await records({ fixture: "paprika_example_incidents" })).records!
    expect(frame.columns.map(column => column.key)).toEqual(["started", "ended", "service", "title", "severity", "duration", "state", "kind", "detail", "when"])
    expect(new Set(frame.rows.map(row => row[7]))).toEqual(new Set(["incident"]))
    const expected = services.flatMap(service => incidentsBetween(scenarioSeed(service), day.start, day.end)).length
    expect(expected).toBeGreaterThan(2)
    expect(frame.rows).toHaveLength(expected)
    const starts = frame.rows.map(row => Date.parse(row[0] as string))
    expect([...starts].sort((a, b) => b - a)).toEqual(starts)
    const checkout = (await records({ fixture: "paprika_example_incidents", filters: { service: "checkout" } })).records!
    expect(checkout.rows.length).toBeGreaterThan(0)
    expect(new Set(checkout.rows.map(row => row[2]))).toEqual(new Set(["checkout"]))
    // A critical record is an outage on the availability line at its middle.
    const critical = checkout.rows.find(row => row[4] === "critical") ?? (await records({ fixture: "paprika_example_history" })).records!.rows.find(row => row[4] === "critical")!
    const middle = (Date.parse(critical[0] as string) + Date.parse(critical[1] as string)) / 2000
    const up = await engine.query({ providerId: "example-prometheus", kind: "metrics", query: 'paprika_example_up{service="checkout"}', start: middle, end: middle, step: 60 }, signal)
    expect(up.series![0].points[0].value).toBe(0)
    // The short local start reads on the engine's clock, which is UTC here.
    const started = new Date(critical[0] as string)
    const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
    expect(critical[9]).toBe(`${started.getUTCDate()} ${months[started.getUTCMonth()]} ${String(started.getUTCHours()).padStart(2, "0")}:${String(started.getUTCMinutes()).padStart(2, "0")}`)
  })

  it("lists only the major and the long incidents of a month when asked", async () => {
    const all = (await records({ fixture: "paprika_example_history" })).records!.rows
    const major = (await records({ fixture: "paprika_example_major" })).records!.rows
    expect(major.length).toBeGreaterThan(2)
    expect(major.length).toBeLessThan(all.length / 4)
    expect(new Set(major.map(row => row[4]))).toEqual(new Set(["critical"]))
    // A long incident lasts hours and says what happened.
    const long = major.filter(row => (row[5] as number) >= 120)
    expect(long.length).toBeGreaterThan(0)
    for (const row of long) expect(String(row[8]).length).toBeGreaterThan(40)
  })

  it("filters before it limits the rows, so one service keeps the whole of a long range", async () => {
    // A hundred and fifty days of every kind for two services is more than a thousand rows; one service's rushes are far fewer.
    const season = { start: end - 150 * 86400, end, step: 3600 }
    const all = (await records({ fixture: "paprika_example_events" }, season)).records!
    expect(all.rows).toHaveLength(1000)
    expect(all.truncated).toBe(true)
    const rushes = (await records({ fixture: "paprika_example_events", filters: { service: "search", kind: "surge" } }, season)).records!
    expect(rushes.truncated).toBeUndefined()
    expect(rushes.rows).toHaveLength(2 * 150)
    // The oldest row is from the start of the range, not from where the unfiltered list was cut.
    expect(Date.parse(rushes.rows.at(-1)![0] as string)).toBeLessThan((season.start + 86400) * 1000)
    expect(Date.parse(all.rows.at(-1)![0] as string)).toBeGreaterThan((season.start + 20 * 86400) * 1000)
    await expect(records({ fixture: "paprika_example_events", filters: { colour: "red" } }, season)).rejects.toThrow("filter column is unknown")
  })

  it("lists releases and a site's rushes beside the incidents, each under its kind", async () => {
    const frame = (await records({ fixture: "paprika_example_events" })).records!
    const kinds = (kind: string) => frame.rows.filter(row => row[7] === kind)
    expect(kinds("incident").length).toBeGreaterThan(2)
    // Two rushes a day for each listed service, so a query for one service still finds them.
    expect(kinds("surge").length).toBeGreaterThanOrEqual(2 * 7 * services.length)
    expect(kinds("surge").every(row => row[4] === "info")).toBe(true)
    expect(kinds("release").length).toBeGreaterThan(8)
    expect(kinds("release").some(row => String(row[3]).endsWith("rolled back") && row[4] === "warning")).toBe(true)
    const rushes = (await records({ fixture: "paprika_example_events", filters: { service: "search", kind: "surge" } })).records!
    expect(rushes.rows.length).toBeGreaterThanOrEqual(14)
    expect(new Set(rushes.rows.map(row => `${row[2]} ${row[7]}`))).toEqual(new Set(["search surge"]))
  })

  it("keeps a fixed history however short the range is, and refuses parameters", async () => {
    const hour = { start: end - 3600, end, step: 60 }
    const history = (await records({ fixture: "paprika_example_history" }, hour)).records!
    expect(history.rows.length).toBeGreaterThan(25)
    expect(Date.parse(history.rows.at(-1)![0] as string)).toBeLessThan((end - 25 * 86400) * 1000)
    await expect(records({ fixture: "paprika_example_history", parameters: { quantity: 1 } })).rejects.toThrow("take no parameters")
  })

  it("answers an objective widget's compiled query with one reading per window and part", async () => {
    const config = { objective: 99.9, period: "30d" as const, total: 'paprika_example_requests{service="checkout"}', bad: 'paprika_example_failures{service="checkout"}' }
    const result = await engine.query({ providerId: "example-prometheus", kind: "metrics", query: compileSloQuery(config), ...day }, signal)
    const reading = (part: string, window: string) => result.series!.find(series => series.labels.slo_part === part && series.labels.slo_window === window)!.points.at(-1)!
    expect(result.series).toHaveLength(16)
    expect(reading("total", "30d").timestamp).toBe(end * 1000)
    // Thirty days of requests at a few hundred a second, and a small share of them failed.
    expect(reading("total", "30d").value!).toBeGreaterThan(5e8)
    expect(reading("total", "1h").value!).toBeLessThan(reading("total", "6h").value!)
    const ratio = reading("bad", "30d").value! / reading("total", "30d").value!
    expect(ratio).toBeGreaterThan(.0003)
    expect(ratio).toBeLessThan(.02)
  })

  it("answers an objective's page with one reading for each day of the period", async () => {
    const config = { objective: 99.9, period: "30d" as const, total: 'paprika_example_requests{service="checkout"}', bad: 'paprika_example_failures{service="checkout"}' }
    const ask = sloSpendQuery(config, end)
    const result = await engine.query({ providerId: "example-prometheus", kind: "metrics", ...ask }, signal)
    expect(result.series).toHaveLength(2)
    for (const series of result.series!) {
      expect(series.points.map(point => point.timestamp)).toEqual(Array.from({ length: 30 }, (_, index) => (end - (29 - index) * 86400) * 1000))
      expect(series.points.every(point => point.value! > 0)).toBe(true)
    }
  })

  it("refuses an expression that only resembles an objective query", async () => {
    const good = compileSloQuery({ objective: 99.9, period: "30d", total: 'paprika_example_requests{service="checkout"}', bad: 'paprika_example_failures{service="checkout"}' })
    const ask = (query: string) => engine.query({ providerId: "example-prometheus", kind: "metrics", query, ...day }, signal)
    await expect(ask(good)).resolves.toBeDefined()
    for (const query of [
      `${good} * 100`,
      good.replace("[5m]", "[1h]"),
      good.replace("sum(increase", "max(increase"),
      good.replace(" or ", " and "),
      good.replace('"slo_window", "5m"', `"slo_window", "${"9".repeat(400)}m"`),
      good.replace('"slo_window", "30d"', '"slo_window", "400d"').replaceAll("[30d]", "[400d]"),
      `sum(up) or ${good}`.replace(/^sum\(up\) or /, "label_replace(label_replace(sum(up), \"slo_part\", \"total\", \"\", \"\"), \"slo_window\", \"5m\", \"\", \"\") or "),
      'label_replace(label_replace(up, "a", "b", "", ""), "c", "d", "", "")',
    ]) await expect(ask(query), query.slice(0, 80)).rejects.toThrow("This sample supports")
  })

  it("reads a label as the series' own, and groups a series without the label under none", async () => {
    const ask = (query: string) => engine.query({ providerId: "example-prometheus", kind: "metrics", query, ...day }, signal)
    // "constructor" is a label no series has, not a property every object has.
    expect((await ask('paprika_example_requests{constructor=~".+"}')).series).toEqual([])
    for (const groupBy of ["region", "constructor"]) {
      const grouped = await ask(compileSloQuery({ objective: 99.5, period: "7d", total: "paprika_example_requests", bad: "paprika_example_failures", burnAlerts: "none", groupBy }))
      expect(grouped.series!.map(series => series.labels)).toEqual([{ slo_part: "total", slo_window: "7d" }, { slo_part: "bad", slo_window: "7d" }])
      expect(typeof grouped.series![0].points[0].value).toBe("number")
    }
  })

  it("groups an objective by a label and derives bad requests from good ones", async () => {
    const grouped = await engine.query({ providerId: "example-prometheus", kind: "metrics", query: compileSloQuery({ objective: 99.5, period: "7d", total: "paprika_example_requests", bad: "paprika_example_failures", burnAlerts: "none", groupBy: "service" }), ...day }, signal)
    expect(grouped.series!.map(series => `${series.labels.service} ${series.labels.slo_part}`).sort()).toEqual(["checkout bad", "checkout total", "search bad", "search total"])
    const derived = await engine.query({ providerId: "example-prometheus", kind: "metrics", query: compileSloQuery({ objective: 99.5, period: "7d", total: "paprika_example_requests", good: "paprika_example_requests", burnAlerts: "none" }), ...day }, signal)
    expect(derived.series!.find(series => series.labels.slo_part === "bad")!.points[0].value).toBe(0)
    await expect(engine.query({ providerId: "example-prometheus", kind: "metrics", query: compileSloQuery({ objective: 99.5, period: "7d", total: "http_requests_total", bad: "http_errors_total" }), ...day }, signal)).rejects.toThrow("This sample supports")
  })
})
