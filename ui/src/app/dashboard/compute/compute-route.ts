"use client"

import { useSearchParams } from "next/navigation"

export interface ComputeRoute {
  namespace: string
  /** One of the runtime ids, or null for all of them. */
  runtime: string | null
  attention: boolean
  pods: boolean
  provider: string
  machine: string
  pod: string
  tab: string
}

const keys = { namespace: "namespace", runtime: "runtime", attention: "look", pods: "pods", provider: "provider", machine: "machine", pod: "pod", tab: "tab" } as const

/** The view lives in the address, so Back and a copied link both work. */
export function useComputeRoute(): ComputeRoute {
  const params = useSearchParams()
  return {
    namespace: params.get(keys.namespace) ?? "",
    runtime: params.has(keys.runtime) ? params.get(keys.runtime) : null,
    attention: params.get(keys.attention) === "1",
    pods: params.get(keys.pods) === "1",
    provider: params.get(keys.provider) ?? "",
    machine: params.get(keys.machine) ?? "",
    pod: params.get(keys.pod) ?? "",
    tab: params.get(keys.tab) ?? "",
  }
}

const base = "/dashboard/compute/"
export type ComputePlace = "" | "providers/" | "sandboxes/"

export function computeHref(to: Partial<Omit<ComputeRoute, "attention" | "pods">> & { attention?: boolean; pods?: boolean }, place: ComputePlace = "") {
  const params = new URLSearchParams()
  for (const [name, key] of Object.entries(keys)) {
    const value = to[name as keyof ComputeRoute]
    if (value === true) params.set(key, "1")
    // An empty runtime is a choice of its own: machines that report none.
    else if (typeof value === "string" && (value || name === "runtime")) params.set(key, value)
  }
  const query = params.toString()
  return base + place + (query ? "?" + query : "")
}

/** Changes the choices on this page without leaving a step in the history. */
export function setRoute(changes: Partial<Record<keyof ComputeRoute, string | boolean | null>>) {
  const url = new URL(window.location.href)
  for (const [name, value] of Object.entries(changes)) {
    const key = keys[name as keyof ComputeRoute]
    if (value === null || value === false || (value === "" && name !== "runtime")) url.searchParams.delete(key)
    else url.searchParams.set(key, value === true ? "1" : String(value))
  }
  window.history.replaceState(null, "", url)
}
