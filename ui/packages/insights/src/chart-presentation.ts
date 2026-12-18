import { isFormattableTimeZone } from "./schema";

export * from "./chart-kit/geometry";

interface CalendarFormats { day: Intl.DateTimeFormat; time: Intl.DateTimeFormat; full: Intl.DateTimeFormat }
const calendarFormats = new Map<string, CalendarFormats>();

/** Formatters for one zone, cached. An unusable zone formats as UTC, so a label never throws. */
function formatsFor(timeZone: string): CalendarFormats {
  const zone = isFormattableTimeZone(timeZone) ? timeZone : "UTC";
  let formats = calendarFormats.get(zone);
  if (!formats) {
    formats = {
      day: new Intl.DateTimeFormat("en", { timeZone: zone, month: "short", day: "numeric" }),
      time: new Intl.DateTimeFormat("en", { timeZone: zone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }),
      full: new Intl.DateTimeFormat("en", { timeZone: zone, year: "numeric", month: "short", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", fractionalSecondDigits: 3, hourCycle: "h23", timeZoneName: "short" }),
    };
    calendarFormats.set(zone, formats);
  }
  return formats;
}

/** Temporal scales need Date channels, while exact tooltip datums stay numeric. */
export function timeAxisValue(timestamp: number, calendar: boolean): number | Date {
  return calendar ? new Date(timestamp) : timestamp;
}

/**
 * A calendar tick in the dashboard's zone. A span of a few days adds the time, so sub-day ticks never repeat a date.
 * Wider spans show dates, and narrower ones show clock times.
 */
export function calendarTick(value: number | Date, span: number, timeZone: string): string {
  const date = new Date(Number(value));
  if (!Number.isFinite(date.getTime())) return "—";
  const { day, time } = formatsFor(timeZone);
  if (span > 86_400_000 && span <= 345_600_000) return `${day.format(date)} ${time.format(date)}`;
  return (span > 345_600_000 ? day : time).format(date);
}

/** A full timestamp with the zone's name, for bounds and details that must say which zone they use. */
export function calendarDateTime(timestamp: number, timeZone: string): string {
  const date = new Date(timestamp);
  if (!Number.isFinite(date.getTime())) return "—";
  return formatsFor(timeZone).full.format(date);
}

/** How finely a range shows a clock. `none` is the date alone, and the order runs from coarsest to finest. */
type RangePrecision = "none" | "minute" | "second" | "millisecond";
const RANGE_PRECISIONS: readonly RangePrecision[] = ["none", "minute", "second", "millisecond"];
const rangeFormats = new Map<string, Intl.DateTimeFormat>();
const rangeZoneNames = new Map<string, Intl.DateTimeFormat>();

/** The precision a span asks for: dates from two days, minutes from an hour, seconds from a minute, else milliseconds. */
function spanPrecision(span: number): RangePrecision {
  if (span >= 2 * DAY_MS) return "none";
  if (span >= HOUR_MS) return "minute";
  if (span >= MINUTE_MS) return "second";
  return "millisecond";
}

/** The finest unit an instant carries on the zone's clock. Exact midnight carries none, so it reads as a date. */
function carriedPrecision(instant: number, timeZone: string): RangePrecision {
  if (((instant % 1000) + 1000) % 1000 !== 0) return "millisecond";
  const timeOfDay = ((wallClock(instant, timeZone) % DAY_MS) + DAY_MS) % DAY_MS;
  if (timeOfDay % MINUTE_MS !== 0) return "second";
  return timeOfDay !== 0 ? "minute" : "none";
}

function rangeFormat(timeZone: string, precision: RangePrecision): Intl.DateTimeFormat {
  const key = `${timeZone}|${precision}`;
  let format = rangeFormats.get(key);
  if (!format) {
    const options: Intl.DateTimeFormatOptions = { timeZone, year: "numeric", month: "short", day: "2-digit" };
    if (precision !== "none") {
      options.hour = "2-digit";
      options.minute = "2-digit";
      options.hourCycle = "h23";
    }
    if (precision === "second" || precision === "millisecond") options.second = "2-digit";
    if (precision === "millisecond") options.fractionalSecondDigits = 3;
    format = new Intl.DateTimeFormat("en", options);
    rangeFormats.set(key, format);
  }
  return format;
}

/** The zone's short name at an instant, such as "UTC" or "GMT+9". */
function rangeZoneName(instant: number, timeZone: string): string {
  let format = rangeZoneNames.get(timeZone);
  if (!format) {
    format = new Intl.DateTimeFormat("en", { timeZone, timeZoneName: "short" });
    rangeZoneNames.set(timeZone, format);
  }
  return format.formatToParts(new Date(instant)).find((part) => part.type === "timeZoneName")?.value ?? timeZone;
}

/**
 * Both bounds of a window in the dashboard's zone, each with the zone's name. The span picks the precision: dates from two
 * days, then minutes, seconds and milliseconds. A bound never loses a finer unit it carries, so a bound at 13:37:35.001
 * keeps its milliseconds whatever the span, and a span of two days or more adds the clock when a bound is off midnight.
 */
export function calendarRange(start: number, end: number, timeZone: string): string {
  const zone = isFormattableTimeZone(timeZone) ? timeZone : "UTC";
  const valid = (instant: number) => Number.isFinite(new Date(instant).getTime());
  let rank = valid(start) && valid(end) ? RANGE_PRECISIONS.indexOf(spanPrecision(Math.abs(end - start))) : 0;
  for (const instant of [start, end]) if (valid(instant)) rank = Math.max(rank, RANGE_PRECISIONS.indexOf(carriedPrecision(instant, zone)));
  const precision = RANGE_PRECISIONS[rank];
  const bound = (instant: number) => (valid(instant) ? `${rangeFormat(zone, precision).format(new Date(instant))} ${rangeZoneName(instant, zone)}` : "—");
  return `${bound(start)} – ${bound(end)}`;
}

export type CalendarGrain = "minute" | "hour" | "day" | "week" | "month" | "year";
export interface CalendarTick { value: number; grain: CalendarGrain }

const MINUTE_MS = 60_000, HOUR_MS = 3_600_000, DAY_MS = 86_400_000;
/** Candidate spacings, finest first. Each takes `every` units of its grain. */
const CALENDAR_STEPS: readonly { grain: CalendarGrain; every: number; approx: number }[] = [
  ...[1, 5, 10, 15, 30].map((every) => ({ grain: "minute" as const, every, approx: every * MINUTE_MS })),
  ...[1, 2, 3, 6, 12].map((every) => ({ grain: "hour" as const, every, approx: every * HOUR_MS })),
  ...[1, 2].map((every) => ({ grain: "day" as const, every, approx: every * DAY_MS })),
  { grain: "week", every: 1, approx: 7 * DAY_MS },
  ...[1, 2, 3, 6].map((every) => ({ grain: "month" as const, every, approx: every * 30.44 * DAY_MS })),
  ...[1, 2, 5, 10].map((every) => ({ grain: "year" as const, every, approx: every * 365.25 * DAY_MS })),
];

const wallFormats = new Map<string, Intl.DateTimeFormat>();
/** The zone's wall-clock fields. Unusable zones fall back to UTC, as elsewhere in this module. */
function wallFormat(timeZone: string): Intl.DateTimeFormat {
  const zone = isFormattableTimeZone(timeZone) ? timeZone : "UTC";
  let format = wallFormats.get(zone);
  if (!format) {
    format = new Intl.DateTimeFormat("en-US", { timeZone: zone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" });
    wallFormats.set(zone, format);
  }
  return format;
}

/** The wall-clock reading of an instant, as UTC milliseconds. Seconds are whole, so sub-second precision is dropped. */
function wallClock(instant: number, timeZone: string): number {
  const whole = Math.floor(instant / 1000) * 1000;
  const parts = Object.fromEntries(wallFormat(timeZone).formatToParts(new Date(whole)).map((part) => [part.type, part.value]));
  return Date.UTC(Number(parts.year), Number(parts.month) - 1, Number(parts.day), Number(parts.hour) % 24, Number(parts.minute), Number(parts.second));
}

/**
 * The instant at which a zone reads `wall`. `exact` is false when the zone never shows that reading (a spring-forward gap),
 * so a caller can skip an hour that does not exist instead of placing it at a guessed instant.
 */
function instantOfWall(wall: number, timeZone: string): { instant: number; exact: boolean } {
  const offsetAt = (instant: number) => wallClock(instant, timeZone) - Math.floor(instant / 1000) * 1000;
  const instant = wall - offsetAt(wall - offsetAt(wall));
  return { instant, exact: wallClock(instant, timeZone) === wall };
}

/**
 * The first instant at which a zone reads `wall` or later. A spring-forward gap skips the reading, so this is the
 * transition itself. The wall clock never runs backwards across a whole second except for a fall-back, which repeats
 * readings without skipping any, so a bisection over whole seconds is exact.
 */
function firstInstantAtOrAfter(wall: number, timeZone: string): number {
  let low = wall - 2 * DAY_MS, high = wall + 2 * DAY_MS;
  while (high - low > 1000) {
    const middle = Math.floor((low + high) / 2000) * 1000;
    if (wallClock(middle, timeZone) >= wall) high = middle;
    else low = middle;
  }
  return high;
}

/** Wall-clock starts of one grain's ticks, from the last start at or before `from` through `to`. */
function wallStarts(grain: CalendarGrain, every: number, from: number, to: number): number[] {
  const starts: number[] = [];
  const push = (wall: number) => { if (wall <= to) starts.push(wall); };
  if (grain === "minute" || grain === "hour" || grain === "day") {
    const unit = grain === "minute" ? MINUTE_MS : grain === "hour" ? HOUR_MS : DAY_MS;
    for (let wall = Math.floor(from / (every * unit)) * every * unit; wall <= to; wall += every * unit) push(wall);
  } else if (grain === "week") {
    const day = Math.floor(from / DAY_MS) * DAY_MS;
    // Weeks start on Monday, the first day of the local week for most of the calendar.
    for (let wall = day - ((new Date(day).getUTCDay() + 6) % 7) * DAY_MS; wall <= to; wall += 7 * DAY_MS) push(wall);
  } else {
    const monthIndex = (wall: number) => new Date(wall).getUTCFullYear() * 12 + new Date(wall).getUTCMonth();
    const monthStart = (index: number) => Date.UTC(Math.floor(index / 12), ((index % 12) + 12) % 12, 1);
    if (grain === "month") {
      for (let index = Math.floor(monthIndex(from) / every) * every; monthStart(index) <= to; index += every) push(monthStart(index));
    } else {
      for (let year = Math.floor(new Date(from).getUTCFullYear() / every) * every; Date.UTC(year, 0, 1) <= to; year += every) push(Date.UTC(year, 0, 1));
    }
  }
  return starts;
}

/**
 * Calendar ticks across [start, end], aligned to the zone's own calendar: clock times on the hour or minute, local
 * midnights for days, Mondays for weeks, the first of each month and January 1st for years. The grain is the finest
 * one that gives no more than `count` ticks. Each tick is a true instant, so a linear scale places it by elapsed time:
 * a day that is 23 hours long shows as a shorter gap, and a skipped local hour shows as a label jump.
 */
export function calendarTicks(start: number, end: number, count: number, timeZone: string): CalendarTick[] {
  if (!Number.isFinite(start) || !Number.isFinite(end) || !(end > start)) return [];
  const zone = isFormattableTimeZone(timeZone) ? timeZone : "UTC";
  const limit = Number.isFinite(count) ? Math.max(1, Math.floor(count)) : 4;
  const span = end - start;
  const step = CALENDAR_STEPS.find((candidate) => span / candidate.approx <= limit) ?? CALENDAR_STEPS.at(-1)!;
  const from = wallClock(start, zone), to = wallClock(end, zone);
  const ticks = new Map<number, CalendarTick>();
  const dated = step.grain === "day" || step.grain === "week" || step.grain === "month" || step.grain === "year";
  for (const wall of wallStarts(step.grain, step.every, from, to)) {
    const placed = instantOfWall(wall, zone);
    // A date that begins in a gap (a local midnight that never happens) starts at the transition. A clock time in a gap is skipped.
    const instant = placed.exact ? placed.instant : dated ? firstInstantAtOrAfter(wall, zone) : undefined;
    if (instant !== undefined && instant >= start && instant <= end && !ticks.has(instant)) ticks.set(instant, { value: instant, grain: step.grain });
  }
  return [...ticks.values()].sort((a, b) => a.value - b.value);
}

const calendarLabelFormats = new Map<string, { time: Intl.DateTimeFormat; day: Intl.DateTimeFormat; month: Intl.DateTimeFormat; monthYear: Intl.DateTimeFormat }>();
function labelFormats(timeZone: string) {
  const zone = isFormattableTimeZone(timeZone) ? timeZone : "UTC";
  let formats = calendarLabelFormats.get(zone);
  if (!formats) {
    formats = {
      time: new Intl.DateTimeFormat("en", { timeZone: zone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }),
      day: new Intl.DateTimeFormat("en", { timeZone: zone, month: "short", day: "numeric" }),
      month: new Intl.DateTimeFormat("en", { timeZone: zone, month: "short" }),
      monthYear: new Intl.DateTimeFormat("en", { timeZone: zone, month: "short", year: "numeric" }),
    };
    calendarLabelFormats.set(zone, formats);
  }
  return formats;
}

/**
 * A label for a calendar tick in the zone. Clock times read HH:mm; a local midnight reads as its date. Months read as
 * their name, with the year on January. Years read as the year.
 */
export function calendarTickLabel(tick: CalendarTick, timeZone: string): string {
  if (!Number.isFinite(tick.value)) return "—";
  const formats = labelFormats(timeZone);
  const wall = wallClock(tick.value, timeZone);
  const date = new Date(tick.value);
  if (tick.grain === "minute" || tick.grain === "hour") return wall % DAY_MS === 0 ? formats.day.format(date) : formats.time.format(date);
  if (tick.grain === "day" || tick.grain === "week") return formats.day.format(date);
  if (tick.grain === "month") return new Date(wall).getUTCMonth() === 0 ? formats.monthYear.format(date) : formats.month.format(date);
  return String(new Date(wall).getUTCFullYear());
}
