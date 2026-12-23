import type { Workload, WorkloadRun } from "@/gen/paprika/v1/workloads_pb"
import type { StatusTone } from "@/lib/status-tone"

import { providerName } from "../compute/compute-model"
import { tone } from "./workload-model"

const suffixes: Record<string, number> = {
  "": 1, m: 1e-3, k: 1e3, K: 1e3, M: 1e6, G: 1e9, T: 1e12, Ki: 2 ** 10, Mi: 2 ** 20, Gi: 2 ** 30, Ti: 2 ** 40,
}

/** A Kubernetes quantity such as 500m or 4Gi as a number, or nothing when it is not one. */
export function quantity(text: string) {
  const match = /^(\d+(?:\.\d+)?)([a-zA-Z]*)$/.exec(text.trim())
  const factor = match ? suffixes[match[2]] : undefined
  return match && factor !== undefined ? Number(match[1]) * factor : undefined
}

/** How much of what it asked for it uses. Can pass 100. */
export function shareOfRequest(workload: Workload) {
  const share = (used: number | undefined, asked: number | undefined) =>
    used === undefined || !asked ? undefined : Math.round((100 * used) / asked)
  const { usage } = workload
  return {
    cpu: share(usage?.cpuMillicores === undefined ? undefined : Number(usage.cpuMillicores) / 1000, quantity(workload.requestedCpu)),
    memory: share(usage?.memoryBytes === undefined ? undefined : Number(usage.memoryBytes), quantity(workload.requestedMemory)),
  }
}

const phaseWords: Record<string, string> = {
  Pending: "Waiting for a place", Provisioning: "Getting ready", Terminating: "Shutting down",
}
export const phaseWord = (phase: string) => phaseWords[phase] ?? (phase || "Not reported")
export const phaseMark = (phase: string): { tone: StatusTone; label: string } =>
  ({ tone: phase === "Terminating" ? "pending" : tone(phase), label: phaseWord(phase) })

const runWords: Record<string, string> = { Succeeded: "Worked", Pending: "Waiting" }
export const runMark = (phase: string): { tone: StatusTone; label: string } =>
  ({ tone: tone(phase), label: runWords[phase] ?? (phase || "Not reported") })

/** 53 s, 18 min, 3 h 10 min, 4 days. */
export function lasted(ms: number) {
  const seconds = Math.max(0, Math.round(ms / 1000))
  if (seconds < 100) return `${seconds} s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 100) return `${minutes} min`
  const hours = Math.floor(minutes / 60)
  if (hours < 48) return minutes % 60 && hours < 10 ? `${hours} h ${minutes % 60} min` : `${hours} h`
  return `${Math.floor(hours / 24)} days`
}

const at = (stamp: string) => {
  const time = Date.parse(stamp)
  return Number.isFinite(time) ? time : undefined
}

export function timeLeft(workload: Workload, now: number) {
  const ends = at(workload.expiresAt)
  if (ends === undefined) return undefined
  return ends <= now ? "Time is up" : `${lasted(ends - now)} left`
}

export function runTook(run: WorkloadRun, now: number) {
  const from = at(run.startedAt)
  if (from === undefined) return undefined
  return Math.max(0, (at(run.finishedAt) ?? now) - from)
}

/** Where everything sits between the start of the sandbox and its end, in percent. */
export function lifeOf(workload: Workload, runs: WorkloadRun[], now: number) {
  const born = at(workload.createdAt)
  if (born === undefined) return undefined
  const ends = at(workload.expiresAt)
  const last = Math.max(now, ends ?? 0, born + 1)
  const place = (time: number) => Math.min(100, Math.max(0, (100 * (time - born)) / (last - born)))
  const longest = Math.max(1, ...runs.map(run => runTook(run, now) ?? 0))
  return {
    born, ends, last, now: place(now), place,
    runs: runs.flatMap(run => {
      const from = at(run.startedAt)
      const took = runTook(run, now)
      return from === undefined || took === undefined ? [] : [{ run, took, left: place(from), depth: took / longest }]
    }),
  }
}

export const inTrouble = (workload: Workload) => workload.phase === "Failed" || workload.phase === "Degraded"

/** The list's first sentence. */
export function workloadsSay(items: Workload[]) {
  if (!items.length) return "No sandbox is running here."
  const providers = new Set(items.map(item => item.adapter).filter(Boolean))
  const where = providers.size === 0 ? "" : providers.size === 1 ? ` on ${providerName([...providers][0])}` : ` on ${providers.size} providers`
  const ready = items.filter(item => item.phase === "Ready").length
  const bad = items.filter(inTrouble).length
  const first = `${items.length} ${items.length === 1 ? "sandbox" : "sandboxes"}${where}.`
  const second = ready === items.length ? (items.length === 1 ? "It is ready" : "All of them are ready") : ready === 0 ? "None is ready" : `${ready} ${ready === 1 ? "is" : "are"} ready`
  return `${first} ${second}${bad ? `, and ${bad} ${bad === 1 ? "is" : "are"} in trouble` : ""}.`
}
