/**
 * Realistic sample signals. Every value is a pure function of the series and the absolute time, so a wider range, a
 * zoom, a refresh and the client cache all read the same line. Nothing here is random at run time.
 */

export const SHAPE_PROFILES = ["traffic", "latency", "errors", "saturation", "sawtooth", "walk", "level", "outage", "histogram", "quantile"] as const
export type ShapeProfile = (typeof SHAPE_PROFILES)[number]

export interface FixtureShape {
  /**
   * The kind of signal, with what `base` means for it:
   * - traffic: follows the day and the week; base is the weekday peak.
   * - latency: noisy, with short stalls; base is the typical value.
   * - errors: near base until an incident multiplies it.
   * - saturation: a utilisation that follows the day; base is the typical value.
   * - sawtooth: climbs from base and drops back, like a heap between collections.
   * - walk: wanders slowly around base, like a queue depth.
   * - level: holds base with slight noise.
   * - outage: base while healthy, zero during an incident stronger than `amount`.
   * - histogram: one cumulative bucket of a latency histogram; base is the total rate at the weekday peak.
   * - quantile: one quantile of the same latency; base is the median.
   */
  readonly profile: ShapeProfile
  /** Series that share a scenario share its incidents: the error burst, the latency spike and the outage line up. */
  readonly scenario?: string
  /** Series that share a group share their noise, so the parts of one whole move together. Defaults to the series itself. */
  readonly group?: string
  /** Size of the movement as a fraction of base. Each profile has its own default. */
  readonly amount?: number
  /** Relative change at the height of a major incident: 2.5 reaches three and a half times the level, -0.3 loses 30%. */
  readonly incident?: number
  /** traffic and histogram: the share of the peak that remains in the small hours. Defaults to 0.34; 1 has no daily rhythm. */
  readonly night?: number
  /** Seconds in one sawtooth cycle. */
  readonly period?: number
  /** Round to whole numbers, for counts such as replicas. */
  readonly integer?: boolean
  readonly min?: number
  readonly max?: number
  /** histogram: the bucket's upper bound in the unit of `median`. Omit it for the +Inf bucket. */
  readonly le?: number
  /** histogram: the median latency. A quantile takes its median from base. */
  readonly median?: number
  /** histogram and quantile: the log-normal spread of the latency. */
  readonly spread?: number
  /** quantile: the quantile to follow, between 0 and 1. */
  readonly q?: number
}

export interface ShapeSeeds {
  readonly noise: number
  readonly scenario: number
  /** The standard normal deviate of a quantile series. */
  readonly deviate: number
}

export interface ShapeContext {
  /** Seconds between samples. A wave shorter than two samples is left out, as a coarser query would average it away. */
  readonly step: number
  /** Seconds to add to UTC for the local day the daily rhythm follows. */
  readonly offset: number
}

const DAY = 86400
const INCIDENT_WINDOW = 4 * 3600
const DEFAULT_SPREAD = .5
/** The furthest back one sample of an outage series looks for an outage it stepped over: 400 windows, about 66 days. */
const OUTAGE_LOOK_BACK = 400 * INCIDENT_WINDOW
/** Wave lengths in seconds with their weights: quick movement, then slow wandering. */
const QUICK = [[21600, .4], [5400, .34], [1200, .3], [300, .26], [60, .18]] as const
const SLOW = [[172800, .5], [43200, .34], [10800, .24], [2700, .16], [600, .1], [120, .06]] as const

export function seedOf(text: string): number {
  let hash = 0x811c9dc5
  for (let index = 0; index < text.length; index++) {
    hash ^= text.charCodeAt(index)
    hash = Math.imul(hash, 0x01000193)
  }
  return hash | 0
}

/** A fixed number from 0 up to 1 for one seed and one whole-number position. */
function unit(seed: number, position: number): number {
  let hash = Math.imul(seed ^ Math.imul(position | 0, 0x9e3779b1), 0x85ebca6b)
  hash ^= hash >>> 15
  hash = Math.imul(hash, 0xc2b2ae35)
  hash ^= hash >>> 13
  hash = Math.imul(hash, 0x27d4eb2f)
  hash ^= hash >>> 16
  return (hash >>> 0) / 4294967296
}

const clamp = (value: number, low: number, high: number) => Math.min(high, Math.max(low, value))
const ease = (value: number) => { const c = clamp(value, 0, 1); return c * c * (3 - 2 * c) }

/** Smooth noise from -1 to 1: fixed values at whole positions, eased between them. */
function wave(seed: number, position: number): number {
  const whole = Math.floor(position)
  const from = unit(seed, whole)
  return (from + (unit(seed, whole + 1) - from) * ease(position - whole)) * 2 - 1
}

function wander(seed: number, time: number, step: number, lengths: readonly (readonly [number, number])[]): number {
  let total = 0
  for (let index = 0; index < lengths.length; index++) {
    const [length, weight] = lengths[index]
    const visible = clamp((length / step - 1) / 2, 0, 1)
    if (visible > 0) total += weight * visible * wave(seed + index * 7919, time / length)
  }
  return total
}

/** The local day from 0 in the small hours to 1 in the afternoon, and how much of a weekend it is. */
function rhythm(time: number, offset: number) {
  const local = time + offset
  const hour = (((local % DAY) + DAY) % DAY) / 3600
  const angle = 2 * Math.PI * (hour - 4) / 24
  const day = clamp(.5 - .5 * Math.cos(angle) - .1 * Math.sin(2 * angle), 0, 1)
  // Whole days since the epoch, shifted so 0 is a Sunday. The weekend eases in and out over six hours.
  const weekday = (((local / DAY + 4) % 7) + 7) % 7
  const weekend = weekday >= 6 ? ease((weekday - 6) * 4) : weekday < 1 ? 1 : 1 - ease((weekday - 1) * 4)
  return { day, weekend }
}

export interface SampleIncident {
  /** Seconds since the Unix epoch. */
  readonly start: number
  /** Seconds. */
  readonly duration: number
  /** From 0 to 1. A major incident is 0.65 or more. */
  readonly severity: number
  readonly major: boolean
}

/** The incident of one four-hour window, if it has one. A scenario has about two a day, and a major one about once a week. */
function incidentOf(scenario: number, window: number): SampleIncident | undefined {
  if (unit(scenario, window * 4) > .3) return undefined
  const major = unit(scenario, window * 4 + 1) > .92
  const size = unit(scenario, window * 4 + 2)
  const duration = (major ? 900 : 300) + unit(scenario, window * 4 + 3) * (major ? 1500 : 700)
  return {
    start: window * INCIDENT_WINDOW + unit(scenario ^ 0x5bd1e995, window) * (INCIDENT_WINDOW - duration),
    duration, major, severity: major ? .65 + .35 * size : .12 + .3 * size,
  }
}

/** How strongly an incident is under way, from 0 to 1. It starts fast, holds with a wobble and recovers more slowly. */
export function incidentAt(scenario: number, time: number): number {
  const incident = incidentOf(scenario, Math.floor(time / INCIDENT_WINDOW))
  if (!incident) return 0
  const progress = (time - incident.start) / incident.duration
  if (progress <= 0 || progress >= 1) return 0
  const envelope = progress < .12 ? ease(progress / .12) : progress > .7 ? ease((1 - progress) / .3) : 1
  return incident.severity * envelope * (.9 + .1 * wave(scenario, time / 90))
}

/** Every incident of a scenario that is under way at some moment between two times, oldest first. */
export function incidentsBetween(scenario: number, from: number, to: number): SampleIncident[] {
  const found: SampleIncident[] = []
  for (let window = Math.floor(from / INCIDENT_WINDOW); window <= Math.floor(to / INCIDENT_WINDOW); window++) {
    const incident = incidentOf(scenario, window)
    if (incident && incident.start <= to && incident.start + incident.duration >= from) found.push(incident)
  }
  return found
}

/** The seed of a named scenario, for callers that list its incidents. */
export function scenarioSeed(scenario: string): number {
  return seedOf(`scenario:${scenario}`)
}

function trafficFactor(seeds: ShapeSeeds, time: number, context: ShapeContext, amount: number, incident: number, night = .34): number {
  const { day, weekend } = rhythm(time, context.offset)
  return (night + (1 - night) * day) * (1 - .26 * (1 - night) / .66 * weekend) * Math.max(0, 1 + amount * wander(seeds.noise, time, context.step, QUICK)) * Math.max(0, 1 + incident * incidentAt(seeds.scenario, time))
}

function latencyFactor(seeds: ShapeSeeds, time: number, context: ShapeContext, amount: number, incident: number): number {
  const { day } = rhythm(time, context.offset)
  // A short stall in about one five-minute bucket in fifteen, strongest in its middle. Coarse steps cannot show it.
  const roll = unit(seeds.noise ^ 0x2545f491, Math.floor(time / 300))
  const stall = roll < .07 ? (.3 + 6 * roll) * Math.max(0, 1 - Math.abs((((time % 300) + 300) % 300) / 150 - 1)) * clamp((300 / context.step - 1) / 2, 0, 1) : 0
  return (1 + .22 * (day - .5)) * Math.max(0, 1 + amount * wander(seeds.noise ^ 0x1b873593, time, context.step, QUICK)) * (1 + stall) * Math.max(0, 1 + incident * incidentAt(seeds.scenario, time))
}

/** The standard normal distribution function (Abramowitz and Stegun 7.1.26). */
function normal(deviate: number): number {
  const x = Math.abs(deviate) / Math.SQRT2
  const t = 1 / (1 + .3275911 * x)
  const erf = 1 - (((((1.061405429 * t - 1.453152027) * t) + 1.421413741) * t - .284496736) * t + .254829592) * t * Math.exp(-x * x)
  return deviate >= 0 ? .5 * (1 + erf) : .5 * (1 - erf)
}

function deviateOf(quantile: number): number {
  let low = -6, high = 6
  for (let round = 0; round < 48; round++) {
    const middle = (low + high) / 2
    if (normal(middle) < quantile) low = middle
    else high = middle
  }
  return (low + high) / 2
}

/** Refuses a shape the generator cannot draw. Called once for each sample series when the catalog is read. */
export function validateShape(shape: FixtureShape) {
  const fail = () => new Error("Sample shapes need a known profile and finite, positive settings.")
  if (!shape || typeof shape !== "object" || !SHAPE_PROFILES.includes(shape.profile)) throw fail()
  for (const key of ["amount", "incident", "min", "max"] as const)
    if (shape[key] !== undefined && !Number.isFinite(shape[key])) throw fail()
  if (shape.amount !== undefined && shape.amount < 0) throw fail()
  if (shape.night !== undefined && (!Number.isFinite(shape.night) || shape.night < 0 || shape.night > 1)) throw fail()
  for (const key of ["period", "le", "median", "spread"] as const)
    if (shape[key] !== undefined && (!Number.isFinite(shape[key]) || shape[key] <= 0)) throw fail()
  if (shape.q !== undefined && (!Number.isFinite(shape.q) || shape.q <= 0 || shape.q >= 1)) throw fail()
  if (shape.profile === "quantile" && shape.q === undefined) throw fail()
  if (shape.profile === "histogram" && shape.median === undefined) throw fail()
  for (const key of ["scenario", "group"] as const)
    if (shape[key] !== undefined && (typeof shape[key] !== "string" || !shape[key] || shape[key].length > 120)) throw fail()
  if (shape.min !== undefined && shape.max !== undefined && shape.max < shape.min) throw fail()
}

/** The seeds of one series. `identity` names the series; a shape's group and scenario replace it when they are set. */
export function shapeSeeds(shape: FixtureShape, identity: string): ShapeSeeds {
  const group = shape.group ?? identity
  return {
    noise: seedOf(group),
    scenario: scenarioSeed(shape.scenario ?? group),
    deviate: shape.q === undefined ? 0 : deviateOf(shape.q),
  }
}

/** The value of a shaped series at one moment, in seconds since the Unix epoch. */
export function shapeValue(shape: FixtureShape, base: number, seeds: ShapeSeeds, time: number, context: ShapeContext): number {
  const hit = (fallback: number) => {
    const incident = shape.incident ?? fallback
    return incident === 0 ? 1 : Math.max(0, 1 + incident * incidentAt(seeds.scenario, time))
  }
  let value: number
  switch (shape.profile) {
    case "traffic":
      value = base * trafficFactor(seeds, time, context, shape.amount ?? .1, shape.incident ?? -.3, shape.night)
      break
    case "latency":
      value = base * latencyFactor(seeds, time, context, shape.amount ?? .14, shape.incident ?? 2.5)
      break
    case "errors":
      value = base * Math.max(0, 1 + (shape.amount ?? .5) * wander(seeds.noise, time, context.step, QUICK)) * hit(24)
      break
    case "saturation":
      value = base * (1 + .3 * (rhythm(time, context.offset).day - .5)) * Math.max(0, 1 + (shape.amount ?? .1) * wander(seeds.noise, time, context.step, QUICK)) * hit(.35)
      break
    case "sawtooth": {
      const period = shape.period ?? 2700
      const position = (time + unit(seeds.noise, 1) * period) / period
      const cycle = Math.floor(position)
      // Each cycle climbs a little differently before it drops back. Cycles too short for the step settle at their middle.
      const reach = .7 + .3 * unit(seeds.noise, cycle + 11)
      const visible = clamp((period / context.step - 2) / 4, 0, 1)
      const climb = visible * reach * (position - cycle) + (1 - visible) * .425
      value = base * Math.max(0, 1 + (shape.amount ?? .35) * climb + .012 * wander(seeds.noise, time, context.step, QUICK)) * hit(0)
      break
    }
    case "walk":
      value = base * Math.max(0, 1 + (shape.amount ?? .15) * wander(seeds.noise, time, context.step, SLOW)) * hit(0)
      break
    case "level":
      value = base * Math.max(0, 1 + (shape.amount ?? .02) * wander(seeds.noise, time, context.step, QUICK)) * hit(0)
      break
    case "outage": {
      // A coarse step still reports an outage that fell between two samples, as a minimum over the step would. Only the
      // height of an incident counts, not its onset or its recovery, and the look back is bounded.
      const limit = shape.amount ?? .5
      const from = Math.max(time - context.step, time - OUTAGE_LOOK_BACK)
      const down = incidentAt(seeds.scenario, time) > limit || (context.step > 60 && incidentsBetween(seeds.scenario, from, time).some(incident =>
        incident.severity * .9 > limit && incident.start + .12 * incident.duration <= time && incident.start + .7 * incident.duration >= from))
      value = down ? 0 : base
      break
    }
    case "histogram": {
      const median = shape.median! * latencyFactor(seeds, time, context, shape.amount ?? .14, shape.incident ?? 2.5)
      const share = shape.le === undefined ? 1 : normal(Math.log(shape.le / median) / (shape.spread ?? DEFAULT_SPREAD))
      value = base * trafficFactor(seeds, time, context, .1, -.3, shape.night) * share
      break
    }
    case "quantile":
      // The tail is noisier than the middle: a high quantile rests on few requests.
      value = base * latencyFactor(seeds, time, context, shape.amount ?? .14, shape.incident ?? 2.5) * Math.exp((shape.spread ?? DEFAULT_SPREAD) * seeds.deviate)
        * (1 + .07 * Math.abs(seeds.deviate) * wander(seeds.noise ^ Math.round(seeds.deviate * 1000), time, context.step, QUICK))
      break
  }
  if (shape.min !== undefined) value = Math.max(shape.min, value)
  if (shape.max !== undefined) value = Math.min(shape.max, value)
  return shape.integer ? Math.round(value) : value
}
