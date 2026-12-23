"use client"

import { X } from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"

import type {
  GetRecordingTriggerSchemaResponse,
  TriggerSchemaField,
  TriggerSchemaType,
} from "@/gen/paprika/stream/v1/stream_pb"
import { cn } from "@/lib/utils"
import {
  operatorsForFieldType,
  splitArrayFieldPath,
  suggestMapKeysForField,
  suggestValuesForField,
  type BuilderCondition,
  type BuilderOperator,
  type CustomFieldValueType,
} from "./cel-rule-builder-model"
import { inputClass, selectClass } from "./parts"

const valueTypes: readonly { value: CustomFieldValueType; label: string }[] = [
  { value: "string", label: "text" },
  { value: "int", label: "whole number" },
  { value: "double", label: "number" },
  { value: "bool", label: "yes or no" },
  { value: "map", label: "names and values" },
  { value: "list", label: "list" },
]

const menuClass = "absolute z-20 mt-1 max-h-56 w-full min-w-[220px] overflow-y-auto rounded-[4px] border border-rule-strong bg-card"
const menuItemClass = "flex w-full cursor-pointer items-baseline justify-between gap-3 border-b border-rule px-2.5 py-2 text-left text-note last:border-b-0 hover:bg-inset aria-selected:bg-selected"

/** Where a field is known from, when it is not from the kind's own schema. */
export function fieldOrigin(field: TriggerSchemaField): string {
  if (field.source === "printer_column") return "column"
  if (field.source === "observed") return "seen"
  return field.preserveUnknown ? "open" : ""
}

/** A list under a field. It closes a moment after the field loses focus, so a press on it still lands. */
function useMenu() {
  const [open, setOpen] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => {
    if (timer.current !== null) clearTimeout(timer.current)
  }, [])
  function closeSoon(then?: () => void) {
    if (timer.current !== null) clearTimeout(timer.current)
    timer.current = setTimeout(() => {
      timer.current = null
      setOpen(false)
      then?.()
    }, 160)
  }
  return { open, setOpen, closeSoon }
}

export function RuleCondition({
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
  const field = fields.find((item) => item.celExpr === condition.fieldExpr)
  const typed = condition.fieldExpr.trim()
  const valueType = field?.valueType ?? condition.customValueType ?? "string"
  const operators = operatorsForFieldType(valueType)
  const operator = operators.find((item) => item.value === condition.operator) ?? operators[0]
  const name = `Condition ${index + 1}`

  const values = useMemo(() => suggestValuesForField(field, runtimeValues, allTypes), [allTypes, field, runtimeValues])
  const mapKeys = useMemo(() => suggestMapKeysForField(condition.fieldExpr, runtimeValues), [condition.fieldExpr, runtimeValues])
  const fieldMenu = useMenu()
  const valueMenu = useMenu()
  // The whole list shows until someone types, so an answered field can still be changed.
  const [typing, setTyping] = useState(false)

  const matchingFields = useMemo(() => {
    const needle = typing ? typed.toLowerCase() : ""
    return needle ? fields.filter((item) => [item.celExpr, item.path, item.description].some((text) => text.toLowerCase().includes(needle))) : fields
  }, [fields, typed, typing])
  const matchingValues = useMemo(() => {
    const needle = condition.value.trim().toLowerCase()
    return (needle ? values.filter((value) => value.toLowerCase().includes(needle)) : values).slice(0, 12)
  }, [condition.value, values])

  const offerTyped = fieldMenu.open && typed.length > 0 && !fields.some((item) => item.celExpr.toLowerCase() === typed.toLowerCase())
  const offerValues = valueMenu.open && matchingValues.length > 0 && !(matchingValues.length === 1 && matchingValues[0] === condition.value)

  return (
    <li className="flex flex-col gap-2 border-b border-rule py-3 last:border-b-0 sm:flex-row sm:items-start">
      <div className="relative min-w-0 flex-[1.4]">
        <div className="flex gap-2">
          <input
            aria-label={`${name} field`}
            className={cn(inputClass, "flex-1 font-mono text-note")}
            value={condition.fieldExpr}
            placeholder="status.phase"
            onFocus={() => {
              setTyping(false)
              fieldMenu.setOpen(true)
            }}
            onChange={(event) => {
              setTyping(true)
              onChange({ fieldExpr: event.target.value })
              fieldMenu.setOpen(true)
            }}
            onKeyDown={(event) => {
              if (event.key !== "Escape" && event.key !== "Enter") return
              fieldMenu.setOpen(false)
              setTyping(false)
            }}
            onBlur={() => fieldMenu.closeSoon(() => setTyping(false))}
          />
          {typed && !field ? (
            <select
              aria-label={`${name} custom field type`}
              title="What this field holds"
              className={cn(selectClass, "w-auto flex-none")}
              value={condition.customValueType ?? "string"}
              onChange={(event) => onChange({ customValueType: event.target.value as CustomFieldValueType })}
            >
              {valueTypes.map((type) => <option key={type.value} value={type.value}>{type.label}</option>)}
            </select>
          ) : null}
        </div>
        {splitArrayFieldPath(condition.fieldExpr) !== null ? <p className="pt-1 text-note text-muted-foreground">True when any item in the list matches.</p> : null}
        {fieldMenu.open && (matchingFields.length > 0 || offerTyped) ? (
          <div role="listbox" aria-label={`${name} field suggestions`} className={menuClass}>
            {offerTyped ? (
              <button
                type="button"
                role="option"
                aria-selected={false}
                onMouseDown={(event) => {
                  event.preventDefault()
                  onChange({ fieldExpr: typed, customValueType: condition.customValueType ?? "string" })
                  fieldMenu.setOpen(false)
                }}
                className={cn(menuItemClass, "font-medium text-(--text-link)")}
              >
                Use {typed} as it is
              </button>
            ) : null}
            {matchingFields.slice(0, 28).map((item) => (
              <button
                key={item.celExpr}
                type="button"
                role="option"
                aria-selected={item.celExpr === condition.fieldExpr}
                onMouseDown={(event) => {
                  event.preventDefault()
                  onChange({ fieldExpr: item.celExpr })
                  fieldMenu.setOpen(false)
                }}
                className={menuItemClass}
              >
                <span className="min-w-0">
                  <span className="block truncate font-mono text-meta font-semibold">{item.celExpr}</span>
                  {item.description ? <span className="block truncate text-muted-foreground">{item.description}</span> : null}
                </span>
                <span className="flex-none text-muted-foreground">{[fieldOrigin(item), item.valueType].filter(Boolean).join(", ")}</span>
              </button>
            ))}
          </div>
        ) : null}
      </div>

      <select aria-label={`${name} operator`} className={cn(selectClass, "flex-none sm:w-40")} value={operator.value} onChange={(event) => onChange({ operator: event.target.value as BuilderOperator })}>
        {operators.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
      </select>

      {operator.needsMapKey ? (
        <>
          <input
            aria-label={`${name} map key`}
            list={`map-keys-${condition.id}`}
            placeholder={condition.fieldExpr.includes("annotation") ? "owner" : "role"}
            className={cn(inputClass, "flex-1 font-mono text-note")}
            value={condition.mapKey ?? ""}
            onChange={(event) => onChange({ mapKey: event.target.value })}
          />
          {mapKeys.length > 0 ? <datalist id={`map-keys-${condition.id}`}>{mapKeys.map((key) => <option key={key} value={key} />)}</datalist> : null}
        </>
      ) : null}

      {operator.needsValue ? (
        <div className="relative min-w-0 flex-[1.1]">
          <input
            aria-label={`${name} value`}
            placeholder={valueType === "int" || valueType === "double" ? "A number" : values[0] ?? "A value"}
            className={cn(inputClass, "font-mono text-note")}
            value={condition.value}
            onFocus={() => valueMenu.setOpen(true)}
            onChange={(event) => {
              onChange({ value: event.target.value })
              valueMenu.setOpen(true)
            }}
            onKeyDown={(event) => {
              if (event.key === "Escape" || event.key === "Enter") valueMenu.setOpen(false)
            }}
            onBlur={() => valueMenu.closeSoon()}
          />
          {offerValues ? (
            <div role="listbox" aria-label={`${name} value suggestions`} className={menuClass}>
              {matchingValues.map((value) => (
                <button
                  key={value}
                  type="button"
                  role="option"
                  aria-selected={value === condition.value}
                  onMouseDown={(event) => {
                    event.preventDefault()
                    onChange({ value })
                    valueMenu.setOpen(false)
                  }}
                  className={menuItemClass}
                >
                  <span className="truncate font-mono text-meta font-medium">{value}</span>
                  <span className="flex-none text-muted-foreground">{field?.enumValues.includes(value) ? "allowed" : "seen"}</span>
                </button>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}

      <button type="button" onClick={onRemove} aria-label={`Remove condition ${index + 1}`} className="inline-flex size-9 flex-none cursor-pointer items-center justify-center self-end rounded-[4px] text-muted-foreground hover:bg-inset hover:text-foreground sm:self-start pointer-coarse:size-11">
        <X aria-hidden="true" className="size-4" />
      </button>
    </li>
  )
}
