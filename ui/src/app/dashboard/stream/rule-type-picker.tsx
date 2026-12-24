"use client"

import { ChevronDown } from "lucide-react"
import { useDeferredValue, useMemo, useState } from "react"

import { SearchField } from "@/components/ui/search-field"
import { Seg } from "@/components/ui/seg"
import type { TriggerSchemaType } from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import { plural } from "./parts"

type Category = "all" | "cluster_crd" | "k8s_builtin" | "stream_signal"

function categoryWord(category: string): string {
  if (category === "cluster_crd") return "Custom kind"
  if (category === "k8s_builtin") return "Kubernetes"
  return "Signal"
}

export const countTypes = (types: readonly TriggerSchemaType[]) => ({
  custom: types.filter((type) => type.category === "cluster_crd").length,
  builtIn: types.filter((type) => type.category === "k8s_builtin").length,
  signals: types.filter((type) => type.category !== "cluster_crd" && type.category !== "k8s_builtin").length,
})

/** What the rule looks at: a kind of signal, a Kubernetes kind, or one the server has not seen. */
export function RuleTypePicker({ types, selected, custom, loadingKind, onSelect, onSelectCustom }: {
  types: readonly TriggerSchemaType[]
  selected?: TriggerSchemaType
  /** A kind typed by hand, when that is what was chosen. */
  custom?: { kind: string; apiVersion: string }
  loadingKind?: string | null
  onSelect: (type: TriggerSchemaType) => void
  onSelectCustom: (typed: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [category, setCategory] = useState<Category>("all")
  const [search, setSearch] = useState("")
  const deferredSearch = useDeferredValue(search)
  const counts = useMemo(() => countTypes(types), [types])
  const typed = search.trim()

  const matches = useMemo(() => {
    if (!open) return []
    const needle = deferredSearch.trim().toLowerCase()
    return types.filter((type) =>
      (category === "all" || type.category === category) &&
      (!needle || [type.kind, type.apiVersion, type.resource, type.description].some((text) => text.toLowerCase().includes(needle))))
  }, [category, deferredSearch, open, types])

  function close() {
    setOpen(false)
    setSearch("")
  }

  return (
    <div>
      <p id="rule-looks-at" className="pb-1.5 text-note font-medium text-(--text-secondary)">What to look at</p>
      <button
        type="button"
        aria-expanded={open}
        aria-label="Choose what to look at"
        onClick={() => setOpen((value) => !value)}
        className="flex min-h-11 w-full cursor-pointer items-center gap-3 rounded-[4px] border border-rule-strong bg-card px-[11px] py-1.5 text-left hover:bg-inset"
      >
        <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
          <b className="font-cond text-[20px] leading-6 font-semibold">{custom ? custom.kind || "Your own kind" : selected?.kind ?? "Choose a kind or a signal"}</b>
          <span className="ml-2.5 text-note text-muted-foreground">{custom ? custom.apiVersion || "typed by hand" : selected ? [selected.apiVersion, categoryWord(selected.category)].filter(Boolean).join(", ") : null}</span>
        </span>
        <ChevronDown aria-hidden="true" className={cn("size-4 flex-none text-muted-foreground", open && "rotate-180")} />
      </button>
      {selected && !custom ? (
        <p className="pt-1 text-note text-muted-foreground">
          {loadingKind === selected.kind ? "Reading its fields" : plural(selected.fieldCount || selected.fields.length, "field")}
          {selected.clusters.length > 0 ? `, on ${selected.clusters.join(", ")}` : ""}
        </p>
      ) : null}

      {open ? (
        <div className="mt-2 rounded-[4px] border border-rule-strong bg-card p-3">
          <div className="flex flex-wrap items-center gap-3">
            <SearchField label="Find a kind or a signal" hideLabel placeholder="Rollout, Certificate, Pod" value={search} onChange={setSearch} className="flex-[1_1_14rem]" />
            <Seg<Category>
              label="Which to show"
              options={[
                { value: "all", label: "All", hint: String(types.length) },
                { value: "cluster_crd", label: "Custom kinds", hint: String(counts.custom) },
                { value: "k8s_builtin", label: "Kubernetes", hint: String(counts.builtIn) },
                { value: "stream_signal", label: "Signals", hint: String(counts.signals) },
              ]}
              value={category}
              onValueChange={setCategory}
            />
          </div>
          <div role="listbox" aria-label="Kinds and signals" className="mt-2 max-h-64 overflow-y-auto">
            {matches.map((type) => (
              <button
                key={type.id}
                type="button"
                role="option"
                aria-selected={!custom && type.id === selected?.id}
                onClick={() => {
                  onSelect(type)
                  close()
                }}
                className="block w-full cursor-pointer border-b border-rule px-1 py-2 text-left -outline-offset-2 hover:bg-inset aria-selected:bg-selected pointer-coarse:min-h-11"
              >
                <span className="flex items-baseline justify-between gap-3">
                  <span className="min-w-0 [overflow-wrap:anywhere]"><b className="font-semibold">{type.kind}</b> <span className="text-note text-muted-foreground">{[type.apiVersion, categoryWord(type.category)].filter(Boolean).join(", ")}</span></span>
                  <span className="flex-none text-note text-muted-foreground tabular-nums">{plural(type.fieldCount || type.fields.length, "field")}</span>
                </span>
                {type.description ? <span className="block truncate text-note text-(--text-secondary)">{type.description}</span> : null}
              </button>
            ))}
            <button
              type="button"
              role="option"
              aria-selected={Boolean(custom)}
              onClick={() => {
                onSelectCustom(typed)
                close()
              }}
              className="block w-full cursor-pointer px-1 py-2 text-left font-medium text-(--text-link) -outline-offset-2 hover:bg-inset pointer-coarse:min-h-11"
            >
              {typed ? `Use ${typed}, though it is not on the list` : "Use a kind that is not on the list"}
            </button>
          </div>
        </div>
      ) : null}
    </div>
  )
}
