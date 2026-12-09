/**
 * Sample signals with the shape of real telemetry. Every value is a pure function of the series, the absolute time and
 * the step, so a wider range, a zoom, a refresh and the client cache all read the same line. Nothing is random at run time.
 *
 * Three kinds of events move the series, so a chart has something to show whichever window it opens on:
 * - incidents of a scenario (a service): random, about two a day, a major one every few days;
 * - releases of a scenario: on weekdays, mid-morning and mid-afternoon. One in five goes wrong and is rolled back;
 * - surges and the nightly batch of a site: a lunchtime and an evening rush each day, and a batch window after 02:00.
 */

export const SHAPE_PROFILES = ["traffic", "latency", "errors", "saturation", "sawtooth", "walk", "level", "outage", "histogram", "quantile", "queue", "replicas", "bell", "price", "spikes", "linear", "exponential", "step", "oscillating", "bimodal"] as const
export type ShapeProfile = (typeof SHAPE_PROFILES)[number]

export interface FixtureShape {
  /**
   * The kind of signal, with what `base` means for it:
   * - traffic: follows the day and the week; base is the weekday peak.
   * - latency: noisy, with short stalls; base is the typical value.
   * - errors: near base until an incident, a bad release or an overload multiplies it. With `night` it follows the day too.
   * - saturation: a utilisation that follows the day; base is the typical value.
   * - sawtooth: climbs from base and drops back, like a heap between collections. A release restarts it.
   * - walk: wanders slowly around base.
   * - level: holds base with slight noise. `dip` lets a release or a surge dent it, as a cold cache would.
   * - outage: base while healthy, zero during an incident stronger than `amount`, and half of base during one stronger
   *   than `dip`. Strengths: a minor incident reaches 0.1 to 0.38, a major one 0.58 to 0.77 and a long one 0.9.
   * - histogram: one cumulative bucket of a latency histogram; base is the total rate at the weekday peak.
   * - quantile: one quantile of the same latency; base is the median.
   * - queue: a backlog that builds during a surge, the batch or an incident and drains afterwards; base is the idle depth.
   * - replicas: a whole number that follows the load a few minutes late; base is the count at the weekday peak.
   * - bell: one hump a day around `center`, like solar output or a lunch rush; base is its height.
   * - price: a value that drifts over days and weeks, like a market price; base is where it starts from.
   */
  readonly profile: ShapeProfile
  /** Series that share a scenario share its incidents and releases: the error burst, the latency shift and the outage line up. */
  readonly scenario?: string
  /** Series that share a site share its surges and its nightly batch. Without a site a series has neither. */
  readonly site?: string
  /** Series that share a group share their noise, so the parts of one whole move together. Defaults to the series itself. */
  readonly group?: string
  /** Size of the slow movement as a fraction of base. Each profile has its own default. */
  readonly amount?: number
  /** Size of the sample-to-sample jitter as a fraction of the value. Each profile has its own default; 0 draws a smooth line. */
  readonly jitter?: number
  /** Relative change at the height of a major incident: 2.5 reaches three and a half times the level, -0.3 loses 30%. */
  readonly incident?: number
  /** How strongly a surge of the site moves the series. 1 is the profile's own response and 0 ignores surges. */
  readonly surge?: number
  /** How strongly a release of the scenario moves the series. 1 is the profile's own response and 0 ignores releases. */
  readonly release?: number
  /** How strongly the nightly batch moves a saturation, queue or traffic series. Defaults to 0, and to 1 for a queue. */
  readonly batch?: number
  /** traffic, replicas and histogram: the share of the peak that remains in the small hours. 1 has no daily rhythm. */
  readonly night?: number
  /** Hours the daily rhythm is moved later, for a region in another time zone. Defaults to a small shift of the series' own. */
  readonly phase?: number
  /** traffic: the share a rollout gives this version while a release is under way. */
  readonly rollout?: "stable" | "canary"
  /** level: the fraction lost right after a release and at the height of a surge. outage: the incident strength that halves it. */
  readonly dip?: number
  /** outage: hours the halved level outlasts the incident that caused it, 48 at most. */
  readonly hold?: number
  /** bell: the local hour of the hump's top, and its width in hours. */
  readonly center?: number
  readonly width?: number
  /** Seconds in one sawtooth cycle, or the time a queue takes to drain to about a third. */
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
  /** Undefined for a series with no site: it has no surges and no batch. */
  readonly site: number | undefined
  /** The standard normal deviate of a quantile series. */
  readonly deviate: number
}

export interface ShapeContext {
  /** Seconds between samples. A wave shorter than two samples is left out, as a coarser query would average it away. */
  readonly step: number
  /** Seconds to add to UTC for the local day the daily rhythm and the day's events follow. */
  readonly offset: number
}

const MINUTE = 60
const HOUR = 3600
const DAY = 86400
const INCIDENT_WINDOW = 4 * HOUR
const DEFAULT_SPREAD = .5
const MAX_MOVEMENT = 100
/** The furthest back one sample of an outage series looks for an outage it stepped over: 400 windows, about 66 days. */
const OUTAGE_LOOK_BACK = 400 * INCIDENT_WINDOW
/** Wave lengths in seconds with their weights: quick movement, slow wandering, and the drift of a price. */
const QUICK = [[21600, .4], [5400, .34], [1200, .3], [300, .26], [60, .18]] as const
const SLOW = [[172800, .5], [43200, .34], [10800, .24], [2700, .16], [600, .1], [120, .06]] as const
const DRIFT = [[30 * DAY, 1], [9 * DAY, .6], [3 * DAY, .36], [DAY, .2], [6 * HOUR, .1], [HOUR, .05]] as const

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

/**
 * Jitter from -1 to 1 that differs at every sample, as a measured rate does however it is averaged. Below twenty
 * seconds it changes smoothly, so a very fine step draws a restless line and not a solid band.
 */
function grain(seed: number, time: number, step: number): number {
  return wave(seed ^ 0x165667b1, time / Math.max(step, 20))
}

/** The local day from 0 in the small hours to 1 in the afternoon, and how much of a weekend it is. */
function rhythm(time: number, offset: number) {
  const local = time + offset
  const hour = (((local % DAY) + DAY) % DAY) / HOUR
  const angle = 2 * Math.PI * (hour - 4) / 24
  const day = clamp(.5 - .5 * Math.cos(angle) - .1 * Math.sin(2 * angle), 0, 1)
  // Whole days since the epoch, shifted so 0 is a Sunday. The weekend eases in and out over six hours.
  const weekday = (((local / DAY + 4) % 7) + 7) % 7
  const weekend = weekday >= 6 ? ease((weekday - 6) * 4) : weekday < 1 ? 1 : 1 - ease((weekday - 1) * 4)
  return { day, weekend, hour }
}

const localDay = (time: number, offset: number) => Math.floor((time + offset) / DAY)
/** 0 is Sunday. */
const weekdayOf = (day: number) => (((day + 4) % 7) + 7) % 7

// --- Incidents: random, by scenario ---------------------------------------------------------------------------------

export interface SampleIncident {
  /** Seconds since the Unix epoch. */
  readonly start: number
  /** Seconds. */
  readonly duration: number
  /** From 0 to 1: a minor incident is below 0.45, a major one is 0.65 to 0.85, and a long one is 1. */
  readonly severity: number
  readonly major: boolean
  /** A long incident lasts hours and strains its service less sharply than a short one. */
  readonly long: boolean
}

/** The short incident of one four-hour window, if it has one. A scenario has about two a day, and a major one a week. */
function incidentOf(scenario: number, window: number): SampleIncident | undefined {
  if (unit(scenario, window * 4) > .3) return undefined
  const major = unit(scenario, window * 4 + 1) > .92
  const size = unit(scenario, window * 4 + 2)
  const duration = (major ? 900 : 300) + unit(scenario, window * 4 + 3) * (major ? 1500 : 700)
  return {
    start: window * INCIDENT_WINDOW + unit(scenario ^ 0x5bd1e995, window) * (INCIDENT_WINDOW - duration),
    duration, major, long: false, severity: major ? .65 + .2 * size : .12 + .3 * size,
  }
}

/** The long incident that starts on one UTC day, if any. A scenario has about three a month, of two to eight hours. */
function episodeOf(scenario: number, day: number): SampleIncident | undefined {
  const seed = scenario ^ 0x7f4a7c15
  if (unit(seed, day * 3) > .09) return undefined
  return { start: day * DAY + unit(seed, day * 3 + 1) * DAY, duration: (2 + 6 * unit(seed, day * 3 + 2)) * HOUR, major: true, long: true, severity: 1 }
}

/** How strongly a long incident is under way, from 0 to 1. It sets in within minutes, wavers for hours and eases off. */
export function episodeAt(scenario: number, time: number): number {
  const day = Math.floor(time / DAY)
  let level = 0
  // A long incident is shorter than a day, so only yesterday's and today's can be under way.
  for (const candidate of [day - 1, day]) {
    const episode = episodeOf(scenario, candidate)
    if (!episode) continue
    const progress = (time - episode.start) / episode.duration
    if (progress <= 0 || progress >= 1) continue
    const envelope = progress < .04 ? ease(progress / .04) : progress > .8 ? ease((1 - progress) / .2) : 1
    level = Math.max(level, envelope * (.8 + .2 * wave(scenario ^ 0x7f4a7c15, time / 1300)))
  }
  return level
}

/** How much of a long incident's strength a series feels, against a short incident's. */
const EPISODE_STRAIN = .35

/** How strongly an incident is under way, from 0 to 1. It starts fast, holds with a wobble and recovers more slowly. */
export function incidentAt(scenario: number, time: number): number {
  const incident = incidentOf(scenario, Math.floor(time / INCIDENT_WINDOW))
  if (!incident) return 0
  const progress = (time - incident.start) / incident.duration
  if (progress <= 0 || progress >= 1) return 0
  const envelope = progress < .12 ? ease(progress / .12) : progress > .7 ? ease((1 - progress) / .3) : 1
  return incident.severity * envelope * (.9 + .1 * wave(scenario, time / 90))
}

/** How hard a scenario's incidents press on its series at one moment, from 0 to 1: the short one or the long one. */
function strainAt(scenario: number, time: number): number {
  return Math.max(incidentAt(scenario, time), EPISODE_STRAIN * episodeAt(scenario, time))
}

/** Every incident of a scenario, short or long, that is under way at some moment between two times, oldest first. */
export function incidentsBetween(scenario: number, from: number, to: number): SampleIncident[] {
  const found: SampleIncident[] = []
  const keep = (incident: SampleIncident | undefined) => { if (incident && incident.start <= to && incident.start + incident.duration >= from) found.push(incident) }
  for (let window = Math.floor(from / INCIDENT_WINDOW); window <= Math.floor(to / INCIDENT_WINDOW); window++) keep(incidentOf(scenario, window))
  for (let day = Math.floor(from / DAY) - 1; day <= Math.floor(to / DAY); day++) keep(episodeOf(scenario, day))
  return found.sort((a, b) => a.start - b.start)
}

/** The seed of a named scenario, for callers that list its incidents and releases. */
export function scenarioSeed(scenario: string): number {
  return seedOf(`scenario:${scenario}`)
}

/** The seed of a named site, for callers that list its surges. */
export function siteSeed(site: string): number {
  return seedOf(`site:${site}`)
}

// --- Surges and the nightly batch: by the clock, by site ----------------------------------------------------------------

export interface SampleStretch {
  readonly name: string
  /** Seconds since the Unix epoch. */
  readonly start: number
  /** Seconds. */
  readonly duration: number
  /** How far above the usual level the stretch reaches, as a multiple of it. */
  readonly size: number
}

/** The two rushes of one local day. One weekday in each week has a much larger evening. */
function surgesOf(site: number, day: number, offset: number): SampleStretch[] {
  const midnight = day * DAY - offset
  const big = weekdayOf(day) === 1 + Math.floor(unit(site ^ 0x51ed270b, Math.floor((day + 4) / 7)) * 5)
  return [
    { name: "Lunchtime rush", start: midnight + 12 * HOUR + unit(site, day * 8 + 1) * 40 * MINUTE, duration: 1500 + unit(site, day * 8 + 2) * 1200, size: .3 + unit(site, day * 8 + 3) * .45 },
    { name: big ? "Weekly sale" : "Evening rush", start: midnight + 19.5 * HOUR + unit(site, day * 8 + 4) * 80 * MINUTE, duration: 1800 + unit(site, day * 8 + 5) * 2400, size: (.5 + unit(site, day * 8 + 6) * .7) * (big ? 1.6 : 1) },
  ]
}

function batchOf(site: number, day: number, offset: number): SampleStretch {
  return { name: "Nightly batch", start: day * DAY - offset + 2 * HOUR + unit(site, day * 8 + 7) * 25 * MINUTE, duration: 1500 + unit(site, day * 8) * 1500, size: .6 + .4 * unit(site ^ 0x7f4a7c15, day) }
}

/** How far into a stretch a moment is: it rises fast, holds, and falls away after its end. */
function stretchLevel(stretch: SampleStretch, time: number, rise: number, decay: number): number {
  const since = time - stretch.start
  if (since <= 0) return 0
  if (since < stretch.duration) return stretch.size * ease(since / rise)
  const after = since - stretch.duration
  return after > 6 * decay ? 0 : stretch.size * Math.exp(-after / decay)
}

function surgeAt(site: number | undefined, time: number, offset: number): number {
  if (site === undefined) return 0
  let level = 0
  for (const surge of surgesOf(site, localDay(time, offset), offset)) level += stretchLevel(surge, time, 240, 600)
  return level
}

function batchAt(site: number | undefined, time: number, offset: number): number {
  return site === undefined ? 0 : stretchLevel(batchOf(site, localDay(time, offset), offset), time, 180, 300)
}

/** Every surge of a site that is under way at some moment between two times, oldest first. At most 400 days are read. */
export function surgesBetween(site: number, from: number, to: number, offset: number): SampleStretch[] {
  const found: SampleStretch[] = []
  for (let day = Math.max(localDay(from, offset) - 1, localDay(to, offset) - 400); day <= localDay(to, offset); day++)
    for (const surge of surgesOf(site, day, offset)) if (surge.start <= to && surge.start + surge.duration >= from) found.push(surge)
  return found
}

// --- Releases: by the clock, by scenario ------------------------------------------------------------------------------

export interface SampleRelease {
  /** A short number that names the release. */
  readonly id: number
  /** Seconds since the Unix epoch. */
  readonly start: number
  /** Seconds the rollout takes when nothing goes wrong. */
  readonly rollout: number
  /** A bad release raises errors and latency until it is rolled back. */
  readonly bad: boolean
  /** Seconds until a bad release is rolled back. */
  readonly badFor: number
  /** The latency a good release settles at, as a multiple of the series' base. */
  readonly level: number
}

/** The releases of one local day: two on a weekday, and now and then a fix at the weekend. */
function releasesOf(scenario: number, day: number, offset: number): SampleRelease[] {
  const midnight = day * DAY - offset
  const make = (index: number, start: number): SampleRelease => ({
    id: 100 + ((((day * 2 + index + (scenario & 0xff)) % 900) + 900) % 900), start, rollout: 18 * MINUTE,
    bad: unit(scenario ^ 0x3c6ef372, day * 4 + index) < .2,
    badFor: 360 + unit(scenario ^ 0x3c6ef372, day * 4 + index + 2) * 420,
    level: .84 + .36 * unit(scenario ^ 0x2545f491, day * 4 + index),
  })
  const weekday = weekdayOf(day)
  if (weekday === 0 || weekday === 6) return unit(scenario ^ 0x7f4a7c15, day) < .25 ? [make(0, midnight + 11 * HOUR + unit(scenario, day * 4) * 3 * HOUR)] : []
  return [make(0, midnight + 10 * HOUR + unit(scenario, day * 4) * 75 * MINUTE), make(1, midnight + 15 * HOUR + unit(scenario, day * 4 + 1) * 90 * MINUTE)]
}

/** Every release of a scenario that started between two times, oldest first. At most 400 days are read. */
export function releasesBetween(scenario: number, from: number, to: number, offset: number): SampleRelease[] {
  const found: SampleRelease[] = []
  for (let day = Math.max(localDay(from, offset), localDay(to, offset) - 400); day <= localDay(to, offset); day++)
    for (const release of releasesOf(scenario, day, offset)) if (release.start >= from && release.start <= to) found.push(release)
  return found
}

/** What the latest release means at one moment. Every field is 0 or neutral when no release is near. */
interface ReleaseState {
  /** The latency level the last good release settled at. */
  readonly level: number
  /** From 0 to 1 while a bad release is live. */
  readonly bad: number
  /** From 1 right after a restart down to 0: a cold cache, an empty heap. */
  readonly cold: number
  /** 1 for the first moments of any release, falling to 0 within ninety seconds. */
  readonly blip: number
  /** The share of traffic on the new version while the rollout is under way. */
  readonly canary: number
  /** Seconds since the processes last restarted. */
  readonly sinceRestart: number
}

function releaseAt(scenario: number, time: number, offset: number): ReleaseState {
  let latest: SampleRelease | undefined
  let level: number | undefined
  // The latest release, and the last good one before it for the level. A week back always finds one.
  for (let day = localDay(time, offset), back = 0; back < 8 && level === undefined; day--, back++) {
    const releases = releasesOf(scenario, day, offset)
    for (let index = releases.length - 1; index >= 0 && level === undefined; index--) {
      const release = releases[index]
      if (release.start > time) continue
      latest ??= release
      if (!release.bad) level = release.level
    }
  }
  if (!latest) return { level: level ?? 1, bad: 0, cold: 0, blip: 0, canary: 0, sinceRestart: Infinity }
  const since = time - latest.start
  const rolledBack = latest.bad && since >= latest.badFor
  const sinceRestart = rolledBack ? since - latest.badFor : since
  return {
    level: level ?? 1,
    bad: latest.bad && !rolledBack ? ease(since / 60) * ease((latest.badFor - since) / 45) : 0,
    cold: Math.exp(-sinceRestart / 480),
    blip: since < 90 ? 1 - since / 90 : 0,
    canary: rolledBack ? 0 : since < 240 ? .05 : latest.bad || since < 540 ? .25 : since < 840 ? .5 : since < latest.rollout ? 1 : 0,
    sinceRestart,
  }
}

// --- Shapes -----------------------------------------------------------------------------------------------------------

interface Parts {
  readonly shape: FixtureShape
  readonly seeds: ShapeSeeds
  readonly time: number
  readonly context: ShapeContext
}

/** How strongly the series answers surges: none without a site. */
const surgeOf = ({ shape, seeds, time, context }: Parts) => (shape.surge ?? 1) === 0 ? 0 : (shape.surge ?? 1) * surgeAt(seeds.site, time, context.offset)
/** The series' own shift of the day, in seconds: a few minutes either way unless the fixture names one. */
const phaseOf = ({ shape, seeds }: Parts) => (shape.phase ?? (unit(seeds.noise, 3) - .5) * 1.4) * HOUR

/** The day and the week of one moment as a share of the weekday peak. */
function dayLoad(parts: Parts, time = parts.time): number {
  const { shape, seeds, context } = parts
  const night = shape.night ?? .28 + .14 * unit(seeds.noise, 5)
  const { day, weekend } = rhythm(time - phaseOf(parts), context.offset)
  return (night + (1 - night) * day) * (1 - .26 * (1 - night) / .66 * weekend)
}

/** The load of one moment as a share of the weekday peak, surges included, before noise and incidents. */
function loadAt(parts: Parts, time = parts.time): number {
  const { shape, seeds, context } = parts
  const surge = (shape.surge ?? 1) === 0 ? 0 : (shape.surge ?? 1) * surgeAt(seeds.site, time, context.offset)
  return dayLoad(parts, time) * (1 + surge)
}

function trafficFactor(parts: Parts, amount: number, incident: number): number {
  const { shape, seeds, time, context } = parts
  const noise = Math.max(0, 1 + amount * wander(seeds.noise, time, context.step, QUICK) + (shape.jitter ?? .035) * grain(seeds.noise, time, context.step))
  const batch = shape.batch ? 1 + shape.batch * batchAt(seeds.site, time, context.offset) : 1
  return loadAt(parts) * noise * batch * Math.max(0, 1 + incident * strainAt(seeds.scenario, time))
}

/** A short spike in about one five-minute bucket in `share`, strongest in its middle. Coarse steps cannot show it. */
function spike(seed: number, time: number, step: number, share: number, low: number, gain: number): number {
  const roll = unit(seed, Math.floor(time / 300))
  if (roll >= share) return 0
  return (low + gain * roll) * Math.max(0, 1 - Math.abs((((time % 300) + 300) % 300) / 150 - 1)) * clamp((300 / step - 1) / 2, 0, 1)
}

function latencyFactor(parts: Parts, amount: number, incident: number): number {
  const { shape, seeds, time, context } = parts
  const { day } = rhythm(time - phaseOf(parts), context.offset)
  const release = (shape.release ?? 1) === 0 ? undefined : releaseAt(seeds.scenario, time, context.offset)
  const scale = shape.release ?? 1
  // A release moves the level; a bad one more than doubles it until it is rolled back; an overloaded service slows down.
  const released = release ? (1 + scale * (release.level - 1)) * (1 + 1.4 * scale * release.bad) : 1
  const noise = Math.max(0, 1 + amount * wander(seeds.noise ^ 0x1b873593, time, context.step, QUICK) + (shape.jitter ?? .05) * grain(seeds.noise ^ 0x1b873593, time, context.step))
  return (1 + .22 * (day - .5)) * noise * (1 + spike(seeds.noise ^ 0x2545f491, time, context.step, .07, .3, 6)) * released
    * (1 + .32 * Math.min(3, surgeOf(parts))) * Math.max(0, 1 + incident * strainAt(seeds.scenario, time))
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
  for (const key of ["amount", "jitter", "incident", "surge", "release", "batch", "min", "max", "phase", "center", "hold"] as const)
    if (shape[key] !== undefined && !Number.isFinite(shape[key])) throw fail()
  for (const key of ["amount", "jitter", "surge", "release", "batch", "hold"] as const)
    if (shape[key] !== undefined && shape[key] < 0) throw fail()
  // A movement this large is a mistake, and a price would overflow on it.
  for (const key of ["amount", "jitter", "surge", "release", "batch", "incident"] as const)
    if (shape[key] !== undefined && Math.abs(shape[key]) > MAX_MOVEMENT) throw fail()
  if (shape.period !== undefined && shape.period > 30 * DAY) throw fail()
  if (shape.center !== undefined && (shape.center < 0 || shape.center > 24)) throw fail()
  if (shape.width !== undefined && shape.width > 24) throw fail()
  for (const key of ["night", "dip"] as const)
    if (shape[key] !== undefined && (!Number.isFinite(shape[key]) || shape[key] < 0 || shape[key] > 1)) throw fail()
  for (const key of ["period", "le", "median", "spread", "width"] as const)
    if (shape[key] !== undefined && (!Number.isFinite(shape[key]) || shape[key] <= 0)) throw fail()
  if (shape.q !== undefined && (!Number.isFinite(shape.q) || shape.q <= 0 || shape.q >= 1)) throw fail()
  if (shape.profile === "quantile" && shape.q === undefined) throw fail()
  if (shape.profile === "histogram" && shape.median === undefined) throw fail()
  if (shape.rollout !== undefined && shape.rollout !== "stable" && shape.rollout !== "canary") throw fail()
  for (const key of ["scenario", "group", "site"] as const)
    if (shape[key] !== undefined && (typeof shape[key] !== "string" || !shape[key] || shape[key].length > 120)) throw fail()
  if (shape.min !== undefined && shape.max !== undefined && shape.max < shape.min) throw fail()
}

/** The seeds of one series. `identity` names the series; a shape's group and scenario replace it when they are set. */
export function shapeSeeds(shape: FixtureShape, identity: string): ShapeSeeds {
  const group = shape.group ?? identity
  return {
    noise: seedOf(group),
    scenario: scenarioSeed(shape.scenario ?? group),
    site: shape.site === undefined ? undefined : siteSeed(shape.site),
    deviate: shape.q === undefined ? 0 : deviateOf(shape.q),
  }
}

/** The value of a shaped series at one moment, in seconds since the Unix epoch. */
export function shapeValue(shape: FixtureShape, base: number, seeds: ShapeSeeds, time: number, context: ShapeContext): number {
  const parts: Parts = { shape, seeds, time, context }
  const hit = (fallback: number) => {
    const incident = shape.incident ?? fallback
    return incident === 0 ? 1 : Math.max(0, 1 + incident * strainAt(seeds.scenario, time))
  }
  const noisy = (amount: number, jitter: number, lengths: readonly (readonly [number, number])[] = QUICK) =>
    Math.max(0, 1 + amount * wander(seeds.noise, time, context.step, lengths) + (shape.jitter ?? jitter) * grain(seeds.noise, time, context.step))
  const released = () => (shape.release ?? 1) === 0 ? undefined : releaseAt(seeds.scenario, time, context.offset)
  let value: number
  switch (shape.profile) {
    case "traffic": {
      // During a rollout the new version takes its share in steps, and the stable version keeps the rest.
      const canary = shape.rollout ? releaseAt(seeds.scenario, time, context.offset).canary : 0
      value = base * trafficFactor(parts, shape.amount ?? .1, shape.incident ?? -.3) * (shape.rollout === "canary" ? canary : 1 - canary)
      break
    }
    case "latency":
      value = base * latencyFactor(parts, shape.amount ?? .14, shape.incident ?? 2.5)
      break
    case "errors": {
      const release = released()
      const scale = shape.release ?? 1
      // Errors blip as a release starts, pile up while a bad one is live, and rise when the service is overloaded.
      // A count of failures, which sets `night`, also follows the day; a ratio does not.
      value = base * (shape.night === undefined ? 1 : dayLoad(parts)) * noisy(shape.amount ?? .5, .18) * hit(24) * (1 + 1.6 * surgeOf(parts)) * (release ? (1 + 5 * scale * release.blip) * (1 + 17 * scale * release.bad) : 1)
      break
    }
    case "saturation": {
      const batch = shape.batch ? shape.batch * batchAt(seeds.site, time, context.offset) : 0
      value = base * (1 + .3 * (rhythm(time - phaseOf(parts), context.offset).day - .5)) * noisy(shape.amount ?? .1, .03) * hit(.35) * (1 + .5 * surgeOf(parts) + .6 * batch)
      break
    }
    case "sawtooth": {
      const period = shape.period ?? 2700
      const position = (time + unit(seeds.noise, 1) * period) / period
      const cycle = Math.floor(position)
      // Each cycle climbs a little differently before it drops back. A release restarts the climb. Cycles too short
      // for the step settle at their middle.
      const reach = .7 + .3 * unit(seeds.noise, cycle + 11)
      const visible = clamp((period / context.step - 2) / 4, 0, 1)
      const restart = released()?.sinceRestart ?? Infinity
      const climb = visible * reach * Math.min(position - cycle, restart / period) + (1 - visible) * .425
      value = base * Math.max(0, 1 + (shape.amount ?? .35) * climb + .012 * wander(seeds.noise, time, context.step, QUICK) + (shape.jitter ?? .004) * grain(seeds.noise, time, context.step)) * hit(0)
      break
    }
    case "walk":
      value = base * noisy(shape.amount ?? .15, .02, SLOW) * hit(0) * (1 + (shape.surge === undefined ? 0 : surgeOf(parts)))
      break
    case "level": {
      const release = shape.dip ? released() : undefined
      const dent = shape.dip ? shape.dip * clamp((release?.cold ?? 0) + .35 * Math.min(1, surgeOf(parts)), 0, 1) : 0
      value = base * noisy(shape.amount ?? .02, (shape.amount ?? .02) * .5) * hit(0) * (1 - dent)
      break
    }
    case "outage": {
      // A coarse step still reports an outage that fell between two samples, as a minimum over the step would. Only the
      // height of an incident counts, not its onset or its recovery, and the look back is bounded. The lower level
      // can outlast the incident by `hold` hours, as a state that takes time to clear does.
      const heights = (back: number) => {
        const from = Math.max(time - back, time - OUTAGE_LOOK_BACK)
        return incidentsBetween(seeds.scenario, from, time).filter(incident =>
          incident.start + (incident.long ? .04 : .12) * incident.duration <= time && incident.start + (incident.long ? .8 : .7) * incident.duration >= from)
      }
      const step = context.step > 60 ? context.step : 0
      const beyond = (limit: number, back: number) => heights(back).some(incident => incident.severity * .9 > limit)
      value = beyond(shape.amount ?? .5, step) ? 0
        : shape.dip !== undefined && beyond(shape.dip, Math.max(step, Math.min(shape.hold ?? 0, 48) * HOUR)) ? base / 2 : base
      break
    }
    case "histogram": {
      const median = shape.median! * latencyFactor(parts, shape.amount ?? .14, shape.incident ?? 2.5)
      const share = shape.le === undefined ? 1 : normal(Math.log(shape.le / median) / (shape.spread ?? DEFAULT_SPREAD))
      value = base * trafficFactor(parts, .1, -.3) * share
      break
    }
    case "quantile": {
      // The tail is noisier than the middle: a high quantile rests on few requests, and has spikes the median never
      // sees. Both grow with the quantile and never shrink the value, so the lines of one family keep their order.
      const tail = Math.max(0, seeds.deviate)
      value = base * latencyFactor(parts, shape.amount ?? .14, shape.incident ?? 2.5) * Math.exp((shape.spread ?? DEFAULT_SPREAD) * seeds.deviate)
        * (1 + .07 * tail * Math.max(0, 1 + wander(seeds.noise ^ 0x68e31da4, time, context.step, QUICK)) + .2 * tail * spike(seeds.noise ^ 0x68e31da4, time, context.step, .14, .5, 8))
      break
    }
    case "queue": {
      // Work piles up while something is under way and drains afterwards.
      // A backlog is gone after eight drain times; three days bound the look back whatever the fixture asks for.
      const drain = Math.min(shape.period ?? 900, 9 * HOUR)
      const pile = (start: number, duration: number, size: number) => {
        const since = time - start
        if (since <= 0) return 0
        if (since < duration) return size * since / duration
        return since - duration > 8 * drain ? 0 : size * Math.exp(-(since - duration) / drain)
      }
      let backlog = 0
      if (seeds.site !== undefined) {
        const day = localDay(time, context.offset)
        if ((shape.surge ?? 1) !== 0) for (const surge of surgesOf(seeds.site, day, context.offset)) backlog += pile(surge.start, surge.duration, surge.size * (shape.surge ?? 1))
        const batch = batchOf(seeds.site, day, context.offset)
        backlog += pile(batch.start, batch.duration, 2 * batch.size * (shape.batch ?? 1))
      }
      const incident = shape.incident ?? 1
      if (incident !== 0) for (const item of incidentsBetween(seeds.scenario, time - 8 * drain - 2400, time)) backlog += pile(item.start, item.duration, 3 * (item.long ? EPISODE_STRAIN : item.severity) * incident)
      value = base * (noisy(shape.amount ?? .25, .08, SLOW) + 3 * backlog)
      break
    }
    case "replicas": {
      // An autoscaler follows the load a few minutes late and in whole steps.
      const then = Math.floor((time - 240) / 120) * 120
      value = Math.ceil(base * loadAt(parts, then) * (1 + .06 * wave(seeds.noise, then / 1800)))
      break
    }
    case "bell": {
      const { hour } = rhythm(time - phaseOf({ ...parts, shape: { ...shape, phase: shape.phase ?? 0 } }), context.offset)
      // The nearest top, so a hump centred near midnight is whole on both sides of it.
      const distance = ((((hour - (shape.center ?? 12.5)) % 24) + 36) % 24 - 12) / (shape.width ?? 3)
      // Passing cloud, or a quiet day: the hump keeps its place and loses some of its height.
      value = base * Math.exp(-distance * distance) * Math.max(0, 1 - (shape.amount ?? .2) * (.5 + .5 * wander(seeds.noise, time, context.step, QUICK)) + (shape.jitter ?? .03) * grain(seeds.noise, time, context.step)) * hit(0)
      break
    }
    case "price":
      value = base * Math.exp((shape.amount ?? .16) * wander(seeds.noise, time, context.step, DRIFT)) * (1 + (shape.jitter ?? .002) * grain(seeds.noise, time, context.step)) * hit(0)
      break
    case "spikes": {
      // Calm noisy baseline punctuated by sharp asymmetric burst spikes with exponential decay tails.
      const period = shape.period ?? 2400
      const bucket = Math.floor((time + unit(seeds.noise, 7) * period) / period)
      const localT = (((time + unit(seeds.noise, 7) * period) % period) + period) % period
      const trigger = unit(seeds.noise ^ 0x51ed270b, bucket)
      const peakAt = period * (0.2 + 0.55 * unit(seeds.noise ^ 0x2545f491, bucket))
      const height = trigger > 0.22 ? (shape.amount ?? 4.2) * (0.55 + 0.9 * trigger) : 0.35
      const dt = localT - peakAt
      const rise = Math.max(45, period * 0.03)
      const decay = Math.max(120, period * 0.11)
      const envelope = dt < 0 ? Math.exp(-(dt * dt) / (2 * rise * rise)) : Math.exp(-dt / decay)
      const fineSpike = spike(seeds.noise ^ 0x68e31da4, time, context.step, 0.22, 0.6, 2.2)
      const baseline = noisy(0.14, shape.jitter ?? 0.09)
      value = base * (baseline + height * envelope * (0.88 + 0.24 * grain(seeds.noise ^ 0x3c6ef372, time, context.step)) + fineSpike)
      break
    }
    case "linear": {
      // Steady linear growth over each rolling cycle with realistic wander and high-frequency jitter.
      const period = shape.period ?? 21600
      const shifted = time + unit(seeds.noise, 19) * period * 0.35
      const progress = (((shifted % period) + period) % period) / period
      const slope = shape.amount ?? 3.4
      const jitter = (shape.jitter ?? 0.08) * grain(seeds.noise, time, context.step)
      const drift = 0.09 * wander(seeds.noise, time, context.step, QUICK)
      value = base * Math.max(0.05, (1 + slope * progress) * (1 + drift + jitter))
      break
    }
    case "exponential": {
      // Exponential runaway surge (e.g., viral traffic or retry cascade) with multiplicative noise.
      const period = shape.period ?? 21600
      const shifted = time + unit(seeds.noise, 29) * period * 0.25
      const progress = (((shifted % period) + period) % period) / period
      const k = 3.2
      const norm = (Math.exp(k * progress) - 1) / (Math.exp(k) - 1)
      const gain = shape.amount ?? 7.5
      const jitter = (shape.jitter ?? 0.1) * grain(seeds.noise ^ 0x1b873593, time, context.step)
      const ripple = 0.12 * wander(seeds.noise, time, context.step, QUICK)
      value = base * Math.max(0.05, (1 + gain * norm) * (1 + ripple + jitter))
      break
    }
    case "step": {
      // Discrete regime step changes (rollouts / config changes) with brief damped ringing overshoot + noise.
      const period = shape.period ?? 3600
      const slot = Math.floor(time / period)
      const localT = (((time % period) + period) % period)
      const levels = [0.65, 1.0, 1.55, 2.25, 1.25, 1.9]
      const target = levels[((slot % levels.length) + levels.length) % levels.length]
      const prev = levels[(((slot - 1) % levels.length) + levels.length) % levels.length]
      const jump = target - prev
      const ringing = Math.exp(-localT / Math.max(120, period * 0.08)) * Math.cos((localT / Math.max(60, period * 0.04)) * Math.PI) * 0.22 * jump
      const noise = 1 + 0.06 * wander(seeds.noise, time, context.step, QUICK) + (shape.jitter ?? 0.045) * grain(seeds.noise, time, context.step)
      value = base * Math.max(0.05, (target + ringing) * noise)
      break
    }
    case "oscillating": {
      // Resonant harmonic oscillation (e.g., autoscaler hunting / GC cycles) with amplitude modulation and jitter.
      const period = shape.period ?? 1800
      const phase = (time / period) * Math.PI * 2 + unit(seeds.noise, 37) * Math.PI * 2
      const mod = 0.72 + 0.45 * Math.sin((time / (period * 3.7)) * Math.PI * 2)
      const osc = Math.sin(phase) + 0.28 * Math.sin(phase * 2.1 + 0.7)
      const amp = shape.amount ?? 0.48
      const jitter = (shape.jitter ?? 0.07) * grain(seeds.noise, time, context.step)
      value = base * Math.max(0.08, 1 + amp * mod * osc + 0.08 * wander(seeds.noise, time, context.step, QUICK) + jitter)
      break
    }
    case "bimodal": {
      // Two-regime bimodal signal jumping between fast-path floor and elevated burst ceiling with heavy jitter.
      const period = shape.period ?? 900
      const slot = Math.floor(time / period)
      const highMode = unit(seeds.noise ^ 0x9e3779b1, slot) > 0.56
      const factor = highMode ? (1 + (shape.amount ?? 2.4)) : 0.78
      const jitter = (shape.jitter ?? 0.14) * grain(seeds.noise, time, context.step)
      const ripple = 0.11 * wander(seeds.noise, time, context.step, QUICK)
      value = base * Math.max(0.05, factor * (1 + ripple + jitter))
      break
    }
  }
  if (shape.min !== undefined) value = Math.max(shape.min, value)
  if (shape.max !== undefined) value = Math.min(shape.max, value)
  return shape.integer ? Math.round(value) : value
}
