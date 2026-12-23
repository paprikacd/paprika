"use client"

import { Plus } from "lucide-react"
import { memo, useEffect, useMemo, useRef, useState } from "react"

import { Seg } from "@/components/ui/seg"
import type {
  GetRecordingTriggerSchemaResponse,
  TriggerSchemaField,
  TriggerSchemaType,
} from "@/gen/paprika/stream/v1/stream_pb"
import {
  buildCELExpression,
  defaultOperatorForField,
  suggestMapKeysForField,
  suggestValuesForField,
  type BuilderCondition,
  type BuilderLogic,
} from "./cel-rule-builder-model"
import { Field, inputClass, plural, TextButton } from "./parts"
import { RuleCodeEditor } from "./rule-code-editor"
import { RuleCondition } from "./rule-condition"
import { countTypes, RuleTypePicker } from "./rule-type-picker"

type Mode = "visual" | "code"
type RuntimeValues = GetRecordingTriggerSchemaResponse["runtimeValues"]

const customTypeId = "custom:crd"

let conditionCount = 0
const nextConditionId = () => `condition-${++conditionCount}`

/** A condition that starts from a field, with the first value the server suggests for it. */
function conditionFor(field: TriggerSchemaField, runtimeValues: RuntimeValues, types: readonly TriggerSchemaType[]): BuilderCondition {
  return {
    id: nextConditionId(),
    fieldExpr: field.celExpr,
    operator: defaultOperatorForField(field),
    value: suggestValuesForField(field, runtimeValues, types)[0] ?? "",
    mapKey: field.valueType === "map" ? (suggestMapKeysForField(field.celExpr, runtimeValues)[0] ?? "role") : undefined,
  }
}

/**
 * What a rule looks for. The picker writes the same CEL that the code editor
 * shows, and only the CEL is saved.
 */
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
  initialMode?: Mode
}) {
  const types = useMemo(() => schema?.types ?? [], [schema])
  const runtimeValues = schema?.runtimeValues

  const [mode, setMode] = useState<Mode>(initialMode)
  const [selectedTypeId, setSelectedTypeId] = useState<string>("signal:any")
  const [customKind, setCustomKind] = useState("")
  const [customApiVersion, setCustomApiVersion] = useState("")
  const [logic, setLogic] = useState<BuilderLogic>("and")
  const [conditions, setConditions] = useState<BuilderCondition[]>(() => [
    { id: nextConditionId(), fieldExpr: "severity_level", operator: ">=", value: "3" },
  ])

  const pendingHydrateTypeIdRef = useRef<string | null>(null)
  const requestedKindIdsRef = useRef<Set<string>>(new Set())
  useEffect(() => {
    const requested = requestedKindIdsRef.current
    return () => {
      requested.clear()
    }
  }, [])


  const isCustomCRD = selectedTypeId === customTypeId
  const selectedType = useMemo(
    () => (isCustomCRD ? undefined : types.find((t) => t.id === selectedTypeId) ?? types[0]),
    [isCustomCRD, selectedTypeId, types],
  )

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
      const nextConds = [conditionFor(firstField, runtimeValues, types)]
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
    const needsLazyHydrate = type.fields.length === 0 && type.fieldCount > 0
    if (needsLazyHydrate && onSelectKindSchema) {
      pendingHydrateTypeIdRef.current = type.id
      requestedKindIdsRef.current.add(type.id)
      onSelectKindSchema(type.kind, type.id)
    } else {
      pendingHydrateTypeIdRef.current = null
    }
    const firstField = type.fields[0]
    const nextConds = firstField ? [conditionFor(firstField, runtimeValues, types)] : []
    setConditions(nextConds)
    if (mode === "visual") {
      syncVisualToCEL(type.id, logic, nextConds)
    }
  }

  const handleSelectCustomCRD = (typed: string) => {
    setSelectedTypeId(customTypeId)
    const nextKind = typed || customKind || "CustomResource"
    setCustomKind(nextKind)
    const nextConds: BuilderCondition[] = [
      {
        id: nextConditionId(),
        fieldExpr: "status.phase",
        operator: "==",
        value: "",
        customValueType: "string",
      },
    ]
    setConditions(nextConds)
    if (mode === "visual") {
      syncVisualToCEL(customTypeId, logic, nextConds, nextKind, customApiVersion)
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
    const added: BuilderCondition = chosen
      ? conditionFor(chosen, runtimeValues, types)
      : { id: nextConditionId(), fieldExpr: "status.phase", operator: defaultOperatorForField(undefined), value: "" }
    const next = [...conditions, added]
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

  const counts = useMemo(() => countTypes(types), [types])
  const typeName = selectedType?.kind ?? (customKind || "this kind")
  const loadingFields = Boolean(selectedType) && loadingKindSchema === selectedType?.kind

  return (
    <div role="group" aria-label="What to look for" className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
        <Seg<Mode>
          label="How to write the rule"
          options={[{ value: "visual", label: "Pick" }, { value: "code", label: "Write CEL" }]}
          value={mode}
          onValueChange={setMode}
        />
        <p className="text-note text-muted-foreground">
          {loadingSchema ? "Reading what the clusters have" : `${plural(counts.custom, "custom kind")}, ${plural(counts.builtIn, "Kubernetes kind")} and ${plural(counts.signals, "signal")} to pick from.`}
        </p>
        <TextButton
          disabled={loadingSchema}
          onClick={() => {
            requestedKindIdsRef.current.clear()
            onRefreshSchema()
          }}
        >
          Read them again
        </TextButton>
      </div>

      <RuleTypePicker
        types={types}
        selected={selectedType}
        custom={isCustomCRD ? { kind: customKind, apiVersion: customApiVersion } : undefined}
        loadingKind={loadingKindSchema}
        onSelect={handleSelectType}
        onSelectCustom={handleSelectCustomCRD}
      />
      {isCustomCRD ? (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Kind">
            <input
              className={inputClass}
              placeholder="VirtualService"
              value={customKind}
              onChange={(event) => {
                setCustomKind(event.target.value)
                syncVisualToCEL(customTypeId, logic, conditions, event.target.value, customApiVersion)
              }}
            />
          </Field>
          <Field label="API version">
            <input
              className={inputClass}
              placeholder="Any version"
              value={customApiVersion}
              onChange={(event) => {
                setCustomApiVersion(event.target.value)
                syncVisualToCEL(customTypeId, logic, conditions, customKind, event.target.value)
              }}
            />
          </Field>
        </div>
      ) : null}

      {mode === "visual" ? (
        <div>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <Seg<BuilderLogic>
              label="How many must be true"
              options={[{ value: "and", label: "All of these" }, { value: "or", label: "Any of these" }]}
              value={logic}
              onValueChange={handleLogicChange}
            />
            <TextButton onClick={handleAddCondition}><Plus aria-hidden="true" className="mr-1 size-3.5" />Add a condition</TextButton>
          </div>
          {conditions.length === 0 && loadingFields ? <p role="status" className="pt-3 text-muted-foreground">Reading the fields of {typeName}</p> : null}
          <ul>
            {conditions.map((condition, index) => (
              <RuleCondition
                key={condition.id}
                index={index}
                condition={condition}
                fields={activeFields}
                allTypes={types}
                runtimeValues={runtimeValues}
                onChange={(patch) => handleConditionChange(condition.id, patch)}
                onRemove={() => handleRemoveCondition(condition.id)}
              />
            ))}
          </ul>
          <p className="pt-2 text-note">
            <span className="text-muted-foreground">In CEL </span>
            <code aria-label="The rule in CEL" className="font-mono text-meta [overflow-wrap:anywhere]">{expression || "nothing yet"}</code>{" "}
            <TextButton onClick={() => setMode("code")} className="ml-2">Change it by hand</TextButton>
          </p>
        </div>
      ) : (
        <RuleCodeEditor
          expression={expression}
          onChange={onChangeExpression}
          type={selectedType}
          typeName={typeName}
          types={types}
          fields={activeFields}
          runtimeValues={runtimeValues}
          loadingFields={loadingFields}
        />
      )}
    </div>
  )
})
