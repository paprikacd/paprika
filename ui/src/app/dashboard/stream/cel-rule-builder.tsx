"use client"

import {
  ChevronDown,
  ChevronRight,
  Code2,
  Database,
  Plus,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Trash2,
} from "lucide-react"
import { memo, useDeferredValue, useEffect, useMemo, useRef, useState } from "react"

import type {
  GetRecordingTriggerSchemaResponse,
  TriggerSchemaField,
  TriggerSchemaType,
} from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import {
  buildCELExpression,
  buildInsertSnippetForField,
  defaultOperatorForField,
  getCELCompletions,
  operatorsForFieldType,
  splitArrayFieldPath,
  suggestMapKeysForField,
  suggestValuesForField,
  type BuilderCondition,
  type BuilderLogic,
  type BuilderOperator,
  type CELCompletionItem,
  type CustomFieldValueType,
} from "./cel-rule-builder-model"

type BuilderMode = "visual" | "code"
type CategoryFilter = "all" | "cluster_crd" | "k8s_builtin" | "stream_signal"

const CUSTOM_CRD_TYPE_ID = "custom:crd"
const EMPTY_COMPLETION = { replaceStart: 0, replaceEnd: 0, items: [] as CELCompletionItem[] }

const CUSTOM_TYPE_OPTIONS: readonly { value: CustomFieldValueType; label: string }[] = [
  { value: "string", label: "string" },
  { value: "int", label: "int" },
  { value: "double", label: "double" },
  { value: "bool", label: "bool" },
  { value: "map", label: "map" },
  { value: "list", label: "list" },
]

let condSeq = 1
function nextCondId(): string {
  condSeq += 1
  return `cond-${condSeq}`
}

function categoryBadge(cat: string): string {
  switch (cat) {
    case "cluster_crd":
      return "CRD"
    case "k8s_builtin":
      return "K8s"
    default:
      return "Signal"
  }
}

function fieldSourceLabel(field: TriggerSchemaField): string {
  if (field.source === "printer_column") return "col"
  if (field.source === "observed") return "live"
  if (field.preserveUnknown) return "open"
  return ""
}

export const CELRuleBuilder = memo(function CELRuleBuilder({
  expression,
  onChangeExpression,
  schema,
  loadingSchema,
  loadingKindSchema,
  onRefreshSchema,
  onSelectKindSchema,
  initialMode = "visual",
}: {
  expression: string
  onChangeExpression: (next: string) => void
  schema: GetRecordingTriggerSchemaResponse | null
  loadingSchema: boolean
  loadingKindSchema?: string | null
  onRefreshSchema: () => void
  onSelectKindSchema?: (kind: string, typeId?: string) => void
  initialMode?: BuilderMode
}) {
  const types = useMemo(() => schema?.types ?? [], [schema])
  const runtimeValues = schema?.runtimeValues

  const [mode, setMode] = useState<BuilderMode>(initialMode)
  const [categoryFilter, setCategoryFilter] = useState<CategoryFilter>("all")
  const [typeSearch, setTypeSearch] = useState("")
  const [typePickerOpen, setTypePickerOpen] = useState(false)
  const [selectedTypeId, setSelectedTypeId] = useState<string>("signal:any")
  const [customKind, setCustomKind] = useState("")
  const [customApiVersion, setCustomApiVersion] = useState("")
  const [logic, setLogic] = useState<BuilderLogic>("and")
  const [conditions, setConditions] = useState<BuilderCondition[]>(() => [
    { id: nextCondId(), fieldExpr: "severity_level", operator: ">=", value: "3" },
  ])

  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const acBlurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const rafIdRef = useRef<number | null>(null)
  const pendingHydrateTypeIdRef = useRef<string | null>(null)
  const requestedKindIdsRef = useRef<Set<string>>(new Set())
  const [cursorPos, setCursorPos] = useState(0)
  const [acOpen, setAcOpen] = useState(false)
  const [acIndex, setAcIndex] = useState(0)
  const [explorerOpen, setExplorerOpen] = useState(false)
  const [explorerFieldQuery, setExplorerFieldQuery] = useState("")

  useEffect(() => {
    const requested = requestedKindIdsRef.current
    return () => {
      if (acBlurTimerRef.current !== null) {
        clearTimeout(acBlurTimerRef.current)
        acBlurTimerRef.current = null
      }
      if (rafIdRef.current !== null && typeof window !== "undefined") {
        window.cancelAnimationFrame(rafIdRef.current)
        rafIdRef.current = null
      }
      requested.clear()
    }
  }, [])

  const isCustomCRD = selectedTypeId === CUSTOM_CRD_TYPE_ID
  const selectedType = useMemo(
    () => (isCustomCRD ? undefined : types.find((t) => t.id === selectedTypeId) ?? types[0]),
    [isCustomCRD, selectedTypeId, types],
  )

  const categoryCounts = useMemo(() => {
    let crd = 0
    let k8s = 0
    let sig = 0
    for (const t of types) {
      if (t.category === "cluster_crd") crd++
      else if (t.category === "k8s_builtin") k8s++
      else sig++
    }
    return { all: types.length, crd, k8s, sig }
  }, [types])

  const deferredTypeSearch = useDeferredValue(typeSearch)
  const deferredExplorerQuery = useDeferredValue(explorerFieldQuery)
  const deferredExpr = useDeferredValue(expression)

  const filteredTypes = useMemo(() => {
    if (!typePickerOpen) return []
    const q = deferredTypeSearch.trim().toLowerCase()
    return types.filter((t) => {
      if (categoryFilter !== "all" && t.category !== categoryFilter) return false
      if (!q) return true
      return (
        t.kind.toLowerCase().includes(q) ||
        t.apiVersion.toLowerCase().includes(q) ||
        t.resource.toLowerCase().includes(q) ||
        t.description.toLowerCase().includes(q)
      )
    })
  }, [categoryFilter, deferredTypeSearch, typePickerOpen, types])

  const activeFields = useMemo<readonly TriggerSchemaField[]>(() => {
    if (selectedType) return selectedType.fields
    const anySig = types.find((t) => t.id === "signal:any")
    return anySig?.fields ?? []
  }, [selectedType, types])

  useEffect(() => {
    if (!selectedType || isCustomCRD) return
    if (
      selectedType.fields.length === 0 &&
      selectedType.fieldCount > 0 &&
      onSelectKindSchema &&
      !requestedKindIdsRef.current.has(selectedType.id)
    ) {
      requestedKindIdsRef.current.add(selectedType.id)
      onSelectKindSchema(selectedType.kind, selectedType.id)
      return
    }
    if (
      pendingHydrateTypeIdRef.current === selectedType.id &&
      selectedType.fields.length > 0
    ) {
      pendingHydrateTypeIdRef.current = null
      const firstField = selectedType.fields[0]
      const defaultValue = suggestValuesForField(firstField, runtimeValues, types)[0] ?? ""
      const nextConds: BuilderCondition[] = [
        {
          id: nextCondId(),
          fieldExpr: firstField.celExpr,
          operator: defaultOperatorForField(firstField),
          value: defaultValue,
          mapKey:
            firstField.valueType === "map"
              ? (suggestMapKeysForField(firstField.celExpr, runtimeValues)[0] ?? "role")
              : undefined,
        },
      ]
      setConditions(nextConds)
      if (mode === "visual") {
        const built = buildCELExpression(
          {
            targetTypeId: selectedType.id,
            customKind,
            customApiVersion,
            logic,
            conditions: nextConds,
          },
          types,
        )
        if (built) {
          onChangeExpression(built)
        }
      }
    }
  }, [
    customApiVersion,
    customKind,
    isCustomCRD,
    logic,
    mode,
    onChangeExpression,
    onSelectKindSchema,
    runtimeValues,
    selectedType,
    types,
  ])

  const syncVisualToCEL = (
    nextTypeId: string,
    nextLogic: BuilderLogic,
    nextConditions: BuilderCondition[],
    nextCustomKind = customKind,
    nextCustomApi = customApiVersion,
  ) => {
    const built = buildCELExpression(
      {
        targetTypeId: nextTypeId,
        customKind: nextCustomKind,
        customApiVersion: nextCustomApi,
        logic: nextLogic,
        conditions: nextConditions,
      },
      types,
    )
    if (built) {
      onChangeExpression(built)
    }
  }

  const handleSelectType = (type: TriggerSchemaType) => {
    setSelectedTypeId(type.id)
    setTypePickerOpen(false)
    setTypeSearch("")
    const needsLazyHydrate = type.fields.length === 0 && type.fieldCount > 0
    if (needsLazyHydrate && onSelectKindSchema) {
      pendingHydrateTypeIdRef.current = type.id
      requestedKindIdsRef.current.add(type.id)
      onSelectKindSchema(type.kind, type.id)
    } else {
      pendingHydrateTypeIdRef.current = null
    }
    const firstField = type.fields[0]
    const defaultValue = firstField
      ? (suggestValuesForField(firstField, runtimeValues, types)[0] ?? "")
      : ""
    const nextConds: BuilderCondition[] = firstField
      ? [
          {
            id: nextCondId(),
            fieldExpr: firstField.celExpr,
            operator: defaultOperatorForField(firstField),
            value: defaultValue,
            mapKey:
              firstField.valueType === "map"
                ? (suggestMapKeysForField(firstField.celExpr, runtimeValues)[0] ?? "role")
                : undefined,
          },
        ]
      : []
    setConditions(nextConds)
    if (mode === "visual") {
      syncVisualToCEL(type.id, logic, nextConds)
    }
  }

  const handleSelectCustomCRD = () => {
    setSelectedTypeId(CUSTOM_CRD_TYPE_ID)
    setTypePickerOpen(false)
    const nextKind = typeSearch.trim() || customKind || "CustomResource"
    setCustomKind(nextKind)
    setTypeSearch("")
    const nextConds: BuilderCondition[] = [
      {
        id: nextCondId(),
        fieldExpr: "status.phase",
        operator: "==",
        value: "",
        customValueType: "string",
      },
    ]
    setConditions(nextConds)
    if (mode === "visual") {
      syncVisualToCEL(CUSTOM_CRD_TYPE_ID, logic, nextConds, nextKind, customApiVersion)
    }
  }

  const handleConditionChange = (id: string, patch: Partial<BuilderCondition>) => {
    const next = conditions.map((c) => {
      if (c.id !== id) return c
      const updated = { ...c, ...patch }
      if (patch.fieldExpr !== undefined && patch.fieldExpr !== c.fieldExpr) {
        const field = activeFields.find((f) => f.celExpr === patch.fieldExpr)
        if (field) {
          updated.customValueType = undefined
          updated.operator = defaultOperatorForField(field)
          const suggestions = suggestValuesForField(field, runtimeValues, types)
          updated.value = suggestions[0] ?? ""
          updated.mapKey =
            field.valueType === "map"
              ? (suggestMapKeysForField(field.celExpr, runtimeValues)[0] ?? "")
              : undefined
        } else if (!updated.customValueType) {
          updated.customValueType = "string"
        }
      }
      if (patch.customValueType && patch.customValueType !== c.customValueType) {
        updated.operator = defaultOperatorForField({
          valueType: patch.customValueType,
          celExpr: updated.fieldExpr,
        })
      }
      return updated
    })
    setConditions(next)
    syncVisualToCEL(selectedTypeId, logic, next)
  }

  const handleAddCondition = () => {
    const unused = activeFields.find((f) => !conditions.some((c) => c.fieldExpr === f.celExpr))
    const chosen = unused ?? activeFields[0]
    const next: BuilderCondition[] = [
      ...conditions,
      {
        id: nextCondId(),
        fieldExpr: chosen?.celExpr ?? "status.phase",
        operator: defaultOperatorForField(chosen),
        value: chosen ? (suggestValuesForField(chosen, runtimeValues, types)[0] ?? "") : "",
        mapKey:
          chosen?.valueType === "map"
            ? (suggestMapKeysForField(chosen.celExpr, runtimeValues)[0] ?? "role")
            : undefined,
      },
    ]
    setConditions(next)
    syncVisualToCEL(selectedTypeId, logic, next)
  }

  const handleRemoveCondition = (id: string) => {
    const next = conditions.filter((c) => c.id !== id)
    setConditions(next)
    syncVisualToCEL(selectedTypeId, logic, next)
  }

  const handleLogicChange = (nextLogic: BuilderLogic) => {
    setLogic(nextLogic)
    syncVisualToCEL(selectedTypeId, nextLogic, conditions)
  }

  const completion = useMemo(() => {
    if (mode !== "code" || !acOpen) return EMPTY_COMPLETION
    const boundedCursor = Math.min(cursorPos, deferredExpr.length)
    return getCELCompletions(deferredExpr, boundedCursor, selectedType, types, runtimeValues)
  }, [acOpen, cursorPos, deferredExpr, mode, runtimeValues, selectedType, types])

  const safeAcIndex = completion.items.length > 0 ? Math.min(acIndex, completion.items.length - 1) : 0

  const applyCompletion = (item: CELCompletionItem) => {
    const before = expression.slice(0, completion.replaceStart)
    const after = expression.slice(completion.replaceEnd)
    const next = `${before}${item.insertText}${after}`
    const nextCursor =
      before.length + item.insertText.length - (item.cursorOffsetBack ?? 0)
    onChangeExpression(next)
    setCursorPos(nextCursor)
    setAcOpen(item.insertText.endsWith("."))
    if (rafIdRef.current !== null) window.cancelAnimationFrame(rafIdRef.current)
    rafIdRef.current = window.requestAnimationFrame(() => {
      rafIdRef.current = null
      const el = textareaRef.current
      if (el) {
        el.focus()
        el.setSelectionRange(nextCursor, nextCursor)
      }
    })
  }

  const insertFieldAtCursor = (field: TriggerSchemaField) => {
    const el = textareaRef.current
    const pos = el ? el.selectionStart : expression.length
    const before = expression.slice(0, pos)
    const after = expression.slice(pos)
    const needsSpace = before.length > 0 && !/[\s(&|!(]$/.test(before)
    const snippet = buildInsertSnippetForField(field)
    const inserted = `${needsSpace ? " && " : ""}${snippet.text}`
    const next = `${before}${inserted}${after}`
    const nextPos = before.length + inserted.length - (snippet.cursorOffsetBack ?? 0)
    onChangeExpression(next)
    setCursorPos(nextPos)
    if (rafIdRef.current !== null) window.cancelAnimationFrame(rafIdRef.current)
    rafIdRef.current = window.requestAnimationFrame(() => {
      rafIdRef.current = null
      if (textareaRef.current) {
        textareaRef.current.focus()
        textareaRef.current.setSelectionRange(nextPos, nextPos)
      }
    })
  }

  const explorerFields = useMemo(() => {
    if (!explorerOpen) return []
    const q = deferredExplorerQuery.trim().toLowerCase()
    if (!q) return activeFields
    return activeFields.filter(
      (f) =>
        f.path.toLowerCase().includes(q) ||
        f.celExpr.toLowerCase().includes(q) ||
        f.description.toLowerCase().includes(q),
    )
  }, [activeFields, deferredExplorerQuery, explorerOpen])

  return (
    <div className="space-y-3 border border-rule bg-card p-3" aria-label="CEL rule constructor">
      {/* Mode Switcher + Cluster Schema Status */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-rule/80 pb-2.5">
        <div
          className="inline-flex border border-rule bg-inset p-0.5"
          role="tablist"
          aria-label="CEL editor mode"
        >
          <button
            type="button"
            role="tab"
            aria-selected={mode === "visual"}
            onClick={() => setMode("visual")}
            className={cn(
              "inline-flex h-7 cursor-pointer items-center gap-1.5 px-2.5 font-cond text-meta font-medium",
              mode === "visual"
                ? "bg-card text-foreground shadow-2xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <SlidersHorizontal className="size-3.5" />
            Visual builder
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={mode === "code"}
            onClick={() => setMode("code")}
            className={cn(
              "inline-flex h-7 cursor-pointer items-center gap-1.5 px-2.5 font-cond text-meta font-medium",
              mode === "code"
                ? "bg-card text-foreground shadow-2xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <Code2 className="size-3.5" />
            CEL code + autocomplete
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-2 font-mono text-[11px] text-muted-foreground">
          <span className="inline-flex items-center gap-1">
            <Database className="size-3 text-steel-700" />
            {loadingSchema
              ? "Discovering K8s API schemas…"
              : `${categoryCounts.crd} CRDs · ${categoryCounts.k8s} K8s · ${categoryCounts.sig} signals`}
          </span>
          <button
            type="button"
            disabled={loadingSchema}
            onClick={() => {
              requestedKindIdsRef.current.clear()
              onRefreshSchema()
            }}
            title="Re-discover live Kubernetes API resources, CRDs, OpenAPI v3 schemas, and namespaces from attached clusters"
            className="inline-flex h-6 cursor-pointer items-center gap-1 border border-rule bg-inset/60 px-2 text-[11px] text-neutral-700 hover:bg-inset hover:text-foreground disabled:opacity-50"
          >
            <RefreshCw className={cn("size-3", loadingSchema && "animate-spin")} />
            Refresh K8s API
          </button>
        </div>
      </div>

      {/* Shared Cluster CRD / Resource Type Selector */}
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-cond text-meta font-medium text-neutral-700">
            Target cluster CRD, Kubernetes kind, or signal
          </span>
          {selectedType ? (
            <span className="font-mono text-[11px] text-muted-foreground">
              {selectedType.fieldCount || selectedType.fields.length} schema fields
              {loadingKindSchema === selectedType.kind ? " · loading fields…" : ""}
              {selectedType.clusters.length > 0 ? ` · ${selectedType.clusters.join(", ")}` : ""}
              {selectedType.category === "cluster_crd" || selectedType.category === "k8s_builtin"
                ? " · K8s OpenAPI v3"
                : ""}
            </span>
          ) : isCustomCRD ? (
            <span className="font-mono text-[11px] text-primary">Custom CRD / GVK target</span>
          ) : null}
        </div>

        <div className="relative">
          <button
            type="button"
            aria-expanded={typePickerOpen}
            aria-label="Select target cluster CRD or resource type"
            onClick={() => setTypePickerOpen((v) => !v)}
            className="flex w-full cursor-pointer items-center justify-between gap-2 border border-rule bg-inset/40 px-3 py-2 text-left hover:border-steel-700"
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              {isCustomCRD ? (
                <>
                  <span className="bg-primary/10 px-1.5 py-px font-mono text-[10px] font-semibold uppercase text-primary">
                    Custom CRD
                  </span>
                  <span className="font-mono text-note font-semibold text-foreground">
                    {customKind || "Custom Kind"}
                  </span>
                  {customApiVersion ? (
                    <span className="font-mono text-[11px] text-muted-foreground">
                      {customApiVersion}
                    </span>
                  ) : null}
                </>
              ) : selectedType ? (
                <>
                  <span className="bg-steel-700/10 px-1.5 py-px font-mono text-[10px] font-semibold uppercase text-steel-800">
                    {categoryBadge(selectedType.category)}
                  </span>
                  <span className="font-mono text-note font-semibold text-foreground">
                    {selectedType.kind}
                  </span>
                  {selectedType.apiVersion ? (
                    <span className="font-mono text-[11px] text-muted-foreground">
                      {selectedType.apiVersion}
                    </span>
                  ) : null}
                </>
              ) : (
                <span className="text-note text-muted-foreground">Select CRD, K8s kind, or signal…</span>
              )}
            </div>
            <ChevronDown className="size-4 flex-none text-muted-foreground" />
          </button>

          {typePickerOpen ? (
            <div
              role="listbox"
              aria-label="Cluster CRDs and resource types"
              className="mt-1 space-y-2 border border-steel-700 bg-card p-2.5 shadow-sm"
            >
              <div className="flex flex-wrap items-center gap-2">
                <div className="relative min-w-[12rem] flex-1">
                  <Search className="pointer-events-none absolute top-2 left-2.5 size-3.5 text-muted-foreground" />
                  <input
                    type="text"
                    aria-label="Search cluster CRDs and types"
                    placeholder="Filter by Kind, group, or CRD name (e.g. Rollout, Certificate, Pod)…"
                    value={typeSearch}
                    onChange={(e) => setTypeSearch(e.target.value)}
                    className="h-7 w-full border border-rule bg-inset/40 pr-2 pl-8 font-mono text-meta text-foreground focus:border-steel-700 focus:outline-none"
                  />
                </div>
                <div className="inline-flex flex-wrap gap-1 font-mono text-[11px]">
                  {(
                    [
                      ["all", `All (${categoryCounts.all})`],
                      ["cluster_crd", `CRDs (${categoryCounts.crd})`],
                      ["k8s_builtin", `K8s (${categoryCounts.k8s})`],
                      ["stream_signal", `Signals (${categoryCounts.sig})`],
                    ] as const
                  ).map(([key, label]) => (
                    <button
                      key={key}
                      type="button"
                      onClick={() => setCategoryFilter(key)}
                      className={cn(
                        "cursor-pointer px-2 py-0.5",
                        categoryFilter === key
                          ? "bg-primary font-semibold text-primary-foreground"
                          : "bg-inset text-neutral-700 hover:text-foreground",
                      )}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>

              <div className="max-h-56 divide-y divide-rule/70 overflow-y-auto border border-rule">
                {filteredTypes.map((t) => {
                  const active = t.id === selectedType?.id
                  return (
                    <button
                      key={t.id}
                      type="button"
                      role="option"
                      aria-selected={active}
                      onClick={() => handleSelectType(t)}
                      className={cn(
                        "flex w-full cursor-pointer flex-col gap-0.5 px-3 py-2 text-left transition-colors hover:bg-inset/70",
                        active && "bg-inset",
                      )}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <span
                            className={cn(
                              "px-1.5 py-px font-mono text-[10px] font-semibold uppercase",
                              t.category === "cluster_crd"
                                ? "bg-primary/10 text-primary"
                                : "bg-steel-700/10 text-steel-800",
                            )}
                          >
                            {categoryBadge(t.category)}
                          </span>
                          <span className="font-mono text-meta font-semibold text-foreground">
                            {t.kind}
                          </span>
                          {t.apiVersion ? (
                            <span className="font-mono text-[11px] text-muted-foreground">
                              {t.apiVersion}
                            </span>
                          ) : null}
                        </div>
                        <span className="font-mono text-[10px] text-muted-foreground">
                          {t.fieldCount || t.fields.length} fields
                        </span>
                      </div>
                      {t.description ? (
                        <p className="truncate text-[11px] text-muted-foreground">
                          {t.description}
                        </p>
                      ) : null}
                    </button>
                  )
                })}

                <button
                  type="button"
                  role="option"
                  aria-selected={isCustomCRD}
                  onClick={handleSelectCustomCRD}
                  className="flex w-full cursor-pointer items-center justify-between gap-2 bg-inset/40 px-3 py-2 text-left font-mono text-meta text-primary hover:bg-inset"
                >
                  <span>
                    + Custom CRD / Kind{typeSearch.trim() ? `: "${typeSearch.trim()}"` : "…"}
                  </span>
                  <span className="text-[10px] text-muted-foreground">any Kind + custom fields</span>
                </button>
              </div>
            </div>
          ) : null}
        </div>

        {isCustomCRD ? (
          <div className="grid grid-cols-1 gap-2 pt-1 sm:grid-cols-2">
            <label className="block space-y-0.5">
              <span className="block font-mono text-[10px] text-muted-foreground">Custom Kind</span>
              <input
                type="text"
                aria-label="Custom CRD kind"
                placeholder="e.g. Certificate, VirtualService, Sandbox"
                value={customKind}
                onChange={(e) => {
                  const next = e.target.value
                  setCustomKind(next)
                  syncVisualToCEL(CUSTOM_CRD_TYPE_ID, logic, conditions, next, customApiVersion)
                }}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:outline-none"
              />
            </label>
            <label className="block space-y-0.5">
              <span className="block font-mono text-[10px] text-muted-foreground">
                apiVersion (optional)
              </span>
              <input
                type="text"
                aria-label="Custom CRD apiVersion"
                placeholder="e.g. cert-manager.io/v1"
                value={customApiVersion}
                onChange={(e) => {
                  const next = e.target.value
                  setCustomApiVersion(next)
                  syncVisualToCEL(CUSTOM_CRD_TYPE_ID, logic, conditions, customKind, next)
                }}
                className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:outline-none"
              />
            </label>
          </div>
        ) : null}
      </div>

      {/* Mode A: Visual Rule Constructor */}
      {mode === "visual" ? (
        <div className="space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="font-cond text-meta font-medium text-neutral-700">Conditions</span>
              <div className="inline-flex border border-rule bg-inset p-0.5 font-mono text-[11px]">
                <button
                  type="button"
                  aria-pressed={logic === "and"}
                  onClick={() => handleLogicChange("and")}
                  className={cn(
                    "cursor-pointer px-2 py-0.5",
                    logic === "and" ? "bg-card font-semibold text-foreground" : "text-muted-foreground",
                  )}
                >
                  Match ALL (&&)
                </button>
                <button
                  type="button"
                  aria-pressed={logic === "or"}
                  onClick={() => handleLogicChange("or")}
                  className={cn(
                    "cursor-pointer px-2 py-0.5",
                    logic === "or" ? "bg-card font-semibold text-foreground" : "text-muted-foreground",
                  )}
                >
                  Match ANY (||)
                </button>
              </div>
            </div>

            <button
              type="button"
              onClick={handleAddCondition}
              className="inline-flex h-7 cursor-pointer items-center gap-1 border border-rule bg-card px-2 font-mono text-[11px] font-medium text-steel-800 hover:border-steel-700 hover:bg-inset"
            >
              <Plus className="size-3" />
              Add condition
            </button>
          </div>

          <div className="space-y-2">
            {conditions.length === 0 && loadingKindSchema === selectedType?.kind ? (
              <div className="border border-rule/80 bg-inset/35 px-3 py-2 font-mono text-[11px] text-muted-foreground">
                Loading OpenAPI v3 fields for {selectedType?.kind}…
              </div>
            ) : null}
            {conditions.map((cond, idx) => (
              <ConditionBuilderRow
                key={cond.id}
                index={idx}
                condition={cond}
                fields={activeFields}
                allTypes={types}
                runtimeValues={runtimeValues}
                onChange={(patch) => handleConditionChange(cond.id, patch)}
                onRemove={() => handleRemoveCondition(cond.id)}
              />
            ))}
          </div>

          {/* Live Generated CEL Preview */}
          <div className="space-y-1 border-t border-rule/80 pt-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-mono text-[10px] font-semibold uppercase tracking-[0.05em] text-muted-foreground">
                Generated CEL expression
              </span>
              <button
                type="button"
                onClick={() => setMode("code")}
                className="cursor-pointer font-mono text-[11px] text-steel-700 hover:underline"
              >
                Customize in CEL code →
              </button>
            </div>
            <code
              aria-label="Generated CEL expression preview"
              className="block max-w-full overflow-x-auto break-words bg-inset px-2.5 py-2 font-mono text-meta text-foreground"
            >
              {expression || "(Select a target type or add a condition to generate CEL)"}
            </code>
          </div>
        </div>
      ) : null}

      {/* Mode B: CEL Code Editor with Cursor-Aware Autocomplete & Field Explorer */}
      {mode === "code" ? (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label htmlFor="cel-trigger-expression" className="font-cond text-meta font-medium text-neutral-700">
              CEL expression{" "}
              <span className="font-normal text-muted-foreground">
                (supports <code className="font-mono">status.</code>, <code className="font-mono">spec.</code>,{" "}
                <code className="font-mono">conditions.exists(...)</code>, <code className="font-mono">annotations[&quot;...&quot;]</code>, or Ctrl+Space)
              </span>
            </label>
            <button
              type="button"
              onClick={() => setExplorerOpen((v) => !v)}
              aria-expanded={explorerOpen}
              className="inline-flex cursor-pointer items-center gap-1 font-mono text-[11px] text-steel-700 hover:underline"
            >
              {explorerOpen ? <ChevronDown className="size-3" /> : <ChevronRight className="size-3" />}
              Browse {selectedType?.kind ?? "cluster"} fields ({selectedType?.fieldCount || activeFields.length})
            </button>
          </div>

          <div className="relative">
            <textarea
              ref={textareaRef}
              id="cel-trigger-expression"
              aria-label="CEL expression"
              required
              rows={3}
              spellCheck={false}
              placeholder='kind == "Rollout" && has(status.conditions) && status.conditions.exists(c, c.type == "Healthy" && c.status == "False")'
              value={expression}
              onChange={(e) => {
                onChangeExpression(e.target.value)
                setCursorPos(e.target.selectionStart)
                setAcIndex(0)
                setAcOpen(true)
              }}
              onClick={(e) => {
                setCursorPos(e.currentTarget.selectionStart)
                setAcIndex(0)
              }}
              onKeyDown={(e) => {
                if (e.ctrlKey && e.code === "Space") {
                  e.preventDefault()
                  setCursorPos(e.currentTarget.selectionStart)
                  setAcIndex(0)
                  setAcOpen(true)
                  return
                }
                if (!acOpen || completion.items.length === 0) return
                if (e.key === "ArrowDown") {
                  e.preventDefault()
                  setAcIndex((prev) => (prev + 1) % completion.items.length)
                } else if (e.key === "ArrowUp") {
                  e.preventDefault()
                  setAcIndex((prev) => (prev - 1 + completion.items.length) % completion.items.length)
                } else if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                  e.preventDefault()
                  applyCompletion(completion.items[safeAcIndex] ?? completion.items[0])
                } else if (e.key === "Escape") {
                  setAcOpen(false)
                }
              }}
              onBlur={() => {
                if (acBlurTimerRef.current !== null) clearTimeout(acBlurTimerRef.current)
                acBlurTimerRef.current = setTimeout(() => {
                  acBlurTimerRef.current = null
                  setAcOpen(false)
                }, 160)
              }}
              className="w-full border border-rule bg-inset/35 px-3 py-2 font-mono text-meta leading-relaxed text-foreground focus:border-steel-700 focus:bg-card focus:outline-none"
            />

            {acOpen && completion.items.length > 0 ? (
              <div
                role="listbox"
                aria-label="CEL autocomplete suggestions"
                className="mt-1 max-h-52 divide-y divide-rule/60 overflow-y-auto border border-steel-700 bg-card shadow-sm"
              >
                {completion.items.map((item, idx) => {
                  const selected = idx === safeAcIndex
                  return (
                    <button
                      key={`${item.kind}-${item.label}`}
                      type="button"
                      role="option"
                      aria-selected={selected}
                      onMouseDown={(e) => {
                        e.preventDefault()
                        applyCompletion(item)
                      }}
                      className={cn(
                        "flex w-full cursor-pointer items-baseline justify-between gap-2 px-2.5 py-1.5 text-left font-mono text-[11px]",
                        selected ? "bg-primary text-primary-foreground" : "hover:bg-inset",
                      )}
                    >
                      <span className="min-w-0 truncate font-semibold">{item.label}</span>
                      <span
                        className={cn(
                          "flex-none truncate text-[10px]",
                          selected ? "text-primary-foreground/80" : "text-muted-foreground",
                        )}
                      >
                        {item.detail}
                        {item.description ? ` · ${item.description.slice(0, 56)}` : ""}
                      </span>
                    </button>
                  )
                })}
              </div>
            ) : null}
          </div>

          {explorerOpen ? (
            <div className="space-y-2 border border-rule bg-inset/40 p-2.5" aria-label="Cluster schema field explorer">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-mono text-[11px] font-semibold text-foreground">
                  {selectedType?.kind ?? (customKind || "Custom")} ({selectedType?.apiVersion || customApiVersion || "stream"}) — click any field to insert
                </span>
                <input
                  type="text"
                  aria-label="Filter schema fields"
                  placeholder="Filter fields (e.g. conditions, status, spec)…"
                  value={explorerFieldQuery}
                  onChange={(e) => setExplorerFieldQuery(e.target.value)}
                  className="h-6 border border-rule bg-card px-2 font-mono text-[11px] text-foreground focus:border-steel-700 focus:outline-none"
                />
              </div>
              <div className="grid max-h-52 grid-cols-1 gap-1 overflow-y-auto sm:grid-cols-2">
                {explorerFields.length === 0 && loadingKindSchema === selectedType?.kind ? (
                  <span className="col-span-full px-2 py-2 font-mono text-[11px] text-muted-foreground">
                    Loading OpenAPI v3 fields for {selectedType?.kind}…
                  </span>
                ) : null}
                {explorerFields.map((field) => {
                  const srcBadge = fieldSourceLabel(field)
                  return (
                    <button
                      key={field.celExpr}
                      type="button"
                      onClick={() => insertFieldAtCursor(field)}
                      className="flex cursor-pointer flex-col items-start gap-0.5 border border-rule bg-card px-2 py-1.5 text-left hover:border-steel-700 hover:bg-inset/50"
                    >
                      <div className="flex w-full items-center justify-between gap-2 font-mono text-[11px]">
                        <span className="truncate font-semibold text-steel-800">{field.celExpr}</span>
                        <span className="flex flex-none items-center gap-1 text-[10px] text-muted-foreground">
                          {srcBadge ? <span className="text-primary">{srcBadge}</span> : null}
                          <span>{field.valueType}</span>
                        </span>
                      </div>
                      {field.description ? (
                        <span className="line-clamp-1 text-[10px] text-muted-foreground">{field.description}</span>
                      ) : null}
                      {field.enumValues.length > 0 ? (
                        <span className="truncate font-mono text-[10px] text-neutral-600">
                          enum: {field.enumValues.slice(0, 5).join(", ")}
                        </span>
                      ) : field.exampleValues.length > 0 ? (
                        <span className="truncate font-mono text-[10px] text-neutral-600">
                          live: {field.exampleValues.slice(0, 4).join(", ")}
                        </span>
                      ) : null}
                    </button>
                  )
                })}
              </div>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
})

function ConditionBuilderRow({
  index,
  condition,
  fields,
  allTypes,
  runtimeValues,
  onChange,
  onRemove,
}: {
  index: number
  condition: BuilderCondition
  fields: readonly TriggerSchemaField[]
  allTypes: readonly TriggerSchemaType[]
  runtimeValues?: GetRecordingTriggerSchemaResponse["runtimeValues"]
  onChange: (patch: Partial<BuilderCondition>) => void
  onRemove: () => void
}) {
  const selectedField = fields.find((f) => f.celExpr === condition.fieldExpr)
  const isCustomField = Boolean(condition.fieldExpr.trim()) && !selectedField
  const effectiveType = selectedField?.valueType ?? condition.customValueType ?? "string"
  const isArrayItem = splitArrayFieldPath(condition.fieldExpr) !== null
  const operators = operatorsForFieldType(effectiveType)
  const activeOp = operators.find((o) => o.value === condition.operator) ?? operators[0]

  const valueSuggestions = useMemo(
    () => suggestValuesForField(selectedField, runtimeValues, allTypes),
    [allTypes, runtimeValues, selectedField],
  )
  const mapKeySuggestions = useMemo(
    () => suggestMapKeysForField(condition.fieldExpr, runtimeValues),
    [condition.fieldExpr, runtimeValues],
  )

  const [valMenuOpen, setValMenuOpen] = useState(false)
  const [fieldMenuOpen, setFieldMenuOpen] = useState(false)
  const [fieldDirty, setFieldDirty] = useState(false)
  const fieldBlurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const valBlurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    return () => {
      if (fieldBlurTimerRef.current !== null) {
        clearTimeout(fieldBlurTimerRef.current)
        fieldBlurTimerRef.current = null
      }
      if (valBlurTimerRef.current !== null) {
        clearTimeout(valBlurTimerRef.current)
        valBlurTimerRef.current = null
      }
    }
  }, [])

  const filteredFields = useMemo(() => {
    const q = fieldDirty ? condition.fieldExpr.trim().toLowerCase() : ""
    if (!q) return fields
    return fields.filter(
      (f) =>
        f.celExpr.toLowerCase().includes(q) ||
        f.path.toLowerCase().includes(q) ||
        f.description.toLowerCase().includes(q),
    )
  }, [condition.fieldExpr, fieldDirty, fields])

  const filteredValues = useMemo(() => {
    const q = condition.value.trim().toLowerCase()
    if (!q) return valueSuggestions.slice(0, 12)
    return valueSuggestions.filter((v) => v.toLowerCase().includes(q)).slice(0, 12)
  }, [condition.value, valueSuggestions])

  const customTypedPath = condition.fieldExpr.trim()
  const showCustomPathOption =
    fieldMenuOpen &&
    customTypedPath.length > 0 &&
    !fields.some((f) => f.celExpr.toLowerCase() === customTypedPath.toLowerCase())

  return (
    <div className="flex flex-col gap-2 border border-rule/80 bg-inset/35 p-2 sm:flex-row sm:items-start">
      {/* Field Autocomplete Picker (supports discovered CRD fields + array items + arbitrary custom paths!) */}
      <div className="relative min-w-0 flex-[1.4]">
        <div className="flex items-center gap-1">
          <input
            type="text"
            aria-label={`Condition ${index + 1} field`}
            value={condition.fieldExpr}
            placeholder="CRD field, array[].prop, or custom path (e.g. status.custom.flag)…"
            onFocus={() => {
              setFieldDirty(false)
              setFieldMenuOpen(true)
            }}
            onChange={(e) => {
              setFieldDirty(true)
              onChange({ fieldExpr: e.target.value })
              setFieldMenuOpen(true)
            }}
            onKeyDown={(e) => {
              if (e.key === "Escape" || e.key === "Enter") {
                setFieldMenuOpen(false)
                setFieldDirty(false)
              }
            }}
            onBlur={() => {
              if (fieldBlurTimerRef.current !== null) clearTimeout(fieldBlurTimerRef.current)
              fieldBlurTimerRef.current = setTimeout(() => {
                fieldBlurTimerRef.current = null
                setFieldMenuOpen(false)
                setFieldDirty(false)
              }, 160)
            }}
            className="h-8 min-w-0 flex-1 border border-rule bg-card px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:outline-none"
          />
          {isCustomField ? (
            <select
              aria-label={`Condition ${index + 1} custom field type`}
              value={condition.customValueType ?? "string"}
              onChange={(e) =>
                onChange({ customValueType: e.target.value as CustomFieldValueType })
              }
              title="Value type for this custom field path"
              className="h-8 flex-none border border-primary/40 bg-card px-1.5 font-mono text-[11px] text-primary"
            >
              {CUSTOM_TYPE_OPTIONS.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          ) : null}
        </div>

        {isArrayItem ? (
          <span className="mt-0.5 block font-mono text-[10px] text-steel-700">
            array match · generates .exists(item, …)
          </span>
        ) : null}

        {fieldMenuOpen && (filteredFields.length > 0 || showCustomPathOption) ? (
          <div
            role="listbox"
            aria-label={`Condition ${index + 1} field suggestions`}
            className="absolute z-20 mt-0.5 max-h-56 w-full divide-y divide-rule/60 overflow-y-auto border border-steel-700 bg-card shadow-sm"
          >
            {showCustomPathOption ? (
              <button
                type="button"
                role="option"
                aria-selected={false}
                onMouseDown={(e) => {
                  e.preventDefault()
                  onChange({ fieldExpr: customTypedPath, customValueType: condition.customValueType ?? "string" })
                  setFieldMenuOpen(false)
                }}
                className="flex w-full cursor-pointer items-center justify-between gap-2 bg-primary/5 px-2 py-1.5 text-left font-mono text-[11px] text-primary hover:bg-primary/10"
              >
                <span className="truncate font-semibold">
                  + Use custom field: {customTypedPath}
                </span>
                <span className="flex-none text-[10px]">custom</span>
              </button>
            ) : null}

            {filteredFields.slice(0, 28).map((f) => {
              const srcBadge = fieldSourceLabel(f)
              return (
                <button
                  key={f.celExpr}
                  type="button"
                  role="option"
                  aria-selected={f.celExpr === condition.fieldExpr}
                  onMouseDown={(e) => {
                    e.preventDefault()
                    onChange({ fieldExpr: f.celExpr })
                    setFieldMenuOpen(false)
                  }}
                  className="flex w-full cursor-pointer flex-col gap-0.5 px-2 py-1.5 text-left hover:bg-inset"
                >
                  <div className="flex items-center justify-between gap-2 font-mono text-[11px]">
                    <span className="truncate font-semibold text-foreground">{f.celExpr}</span>
                    <span className="flex flex-none items-center gap-1 text-[10px] text-muted-foreground">
                      {srcBadge ? <span className="text-primary">{srcBadge}</span> : null}
                      <span>{f.valueType}</span>
                    </span>
                  </div>
                  {f.description ? (
                    <span className="truncate text-[10px] text-muted-foreground">{f.description}</span>
                  ) : null}
                </button>
              )
            })}
          </div>
        ) : null}
      </div>

      {/* Operator Select */}
      <select
        aria-label={`Condition ${index + 1} operator`}
        value={activeOp.value}
        onChange={(e) => onChange({ operator: e.target.value as BuilderOperator })}
        className="h-8 flex-none border border-rule bg-card px-2 font-mono text-meta text-foreground sm:w-40"
      >
        {operators.map((op) => (
          <option key={op.value} value={op.value}>
            {op.label}
          </option>
        ))}
      </select>

      {/* Optional Map Key Input */}
      {activeOp.needsMapKey ? (
        <input
          type="text"
          aria-label={`Condition ${index + 1} map key`}
          list={`map-keys-${condition.id}`}
          placeholder={condition.fieldExpr.includes("annotation") ? "annotation key (e.g. owner)" : "key (e.g. role)"}
          value={condition.mapKey ?? ""}
          onChange={(e) => onChange({ mapKey: e.target.value })}
          className="h-8 min-w-0 flex-1 border border-rule bg-card px-2 font-mono text-meta text-foreground"
        />
      ) : null}
      {activeOp.needsMapKey && mapKeySuggestions.length > 0 ? (
        <datalist id={`map-keys-${condition.id}`}>
          {mapKeySuggestions.map((k) => (
            <option key={k} value={k} />
          ))}
        </datalist>
      ) : null}

      {/* Value Input with Enum & Live Value Autocomplete */}
      {activeOp.needsValue ? (
        <div className="relative min-w-0 flex-[1.1]">
          <input
            type="text"
            aria-label={`Condition ${index + 1} value`}
            placeholder={
              effectiveType === "int" || effectiveType === "double"
                ? "numeric value…"
                : valueSuggestions[0]
                  ? `e.g. ${valueSuggestions[0]}`
                  : "value…"
            }
            value={condition.value}
            onFocus={() => setValMenuOpen(true)}
            onChange={(e) => {
              onChange({ value: e.target.value })
              setValMenuOpen(true)
            }}
            onKeyDown={(e) => {
              if (e.key === "Escape" || e.key === "Enter") {
                setValMenuOpen(false)
              }
            }}
            onBlur={() => {
              if (valBlurTimerRef.current !== null) clearTimeout(valBlurTimerRef.current)
              valBlurTimerRef.current = setTimeout(() => {
                valBlurTimerRef.current = null
                setValMenuOpen(false)
              }, 160)
            }}
            className="h-8 w-full border border-rule bg-card px-2 font-mono text-meta text-foreground focus:border-steel-700 focus:outline-none"
          />
          {valMenuOpen &&
          filteredValues.length > 0 &&
          !(filteredValues.length === 1 && filteredValues[0] === condition.value) ? (
            <div
              role="listbox"
              aria-label={`Condition ${index + 1} value suggestions`}
              className="absolute z-20 mt-0.5 max-h-44 w-full divide-y divide-rule/60 overflow-y-auto border border-steel-700 bg-card shadow-sm"
            >
              {filteredValues.map((val) => (
                <button
                  key={val}
                  type="button"
                  role="option"
                  aria-selected={val === condition.value}
                  onMouseDown={(e) => {
                    e.preventDefault()
                    onChange({ value: val })
                    setValMenuOpen(false)
                  }}
                  className="flex w-full cursor-pointer items-center justify-between gap-2 px-2 py-1.5 text-left font-mono text-[11px] hover:bg-inset"
                >
                  <span className="truncate font-medium text-foreground">{val}</span>
                  <span className="flex-none text-[10px] text-muted-foreground">
                    {selectedField?.enumValues.includes(val) ? "enum" : "live"}
                  </span>
                </button>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}

      <button
        type="button"
        onClick={onRemove}
        aria-label={`Remove condition ${index + 1}`}
        className="inline-flex h-8 w-8 flex-none cursor-pointer items-center justify-center border border-rule bg-card text-neutral-600 hover:border-status-failed-line hover:text-status-failed-text"
      >
        <Trash2 className="size-3.5" />
      </button>
    </div>
  )
}
