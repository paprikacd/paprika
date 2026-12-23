"use client"

import { useDeferredValue, useEffect, useMemo, useRef, useState } from "react"

import { SearchField } from "@/components/ui/search-field"
import type {
  GetRecordingTriggerSchemaResponse,
  TriggerSchemaField,
  TriggerSchemaType,
} from "@/gen/paprika/stream/v1/stream_pb"
import { buildInsertSnippetForField, getCELCompletions, type CELCompletionItem } from "./cel-rule-builder-model"
import { Nothing, plural, TextButton } from "./parts"
import { fieldOrigin } from "./rule-condition"

const noCompletion = { replaceStart: 0, replaceEnd: 0, items: [] as CELCompletionItem[] }

/** The rule as it is stored, with suggestions while you type and the fields to pick from. */
export function RuleCodeEditor({
  expression,
  onChange,
  type,
  typeName,
  types,
  fields,
  runtimeValues,
  loadingFields,
}: {
  expression: string
  onChange: (next: string) => void
  type?: TriggerSchemaType
  typeName: string
  types: readonly TriggerSchemaType[]
  fields: readonly TriggerSchemaField[]
  runtimeValues?: GetRecordingTriggerSchemaResponse["runtimeValues"]
  loadingFields: boolean
}) {
  const editor = useRef<HTMLTextAreaElement>(null)
  const blurTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const frame = useRef<number | null>(null)
  const [cursor, setCursor] = useState(0)
  const [suggesting, setSuggesting] = useState(false)
  const [picked, setPicked] = useState(0)
  const [browsing, setBrowsing] = useState(false)
  const [needle, setNeedle] = useState("")
  const deferredNeedle = useDeferredValue(needle)
  const deferredExpression = useDeferredValue(expression)

  useEffect(() => () => {
    if (blurTimer.current !== null) clearTimeout(blurTimer.current)
    if (frame.current !== null) window.cancelAnimationFrame(frame.current)
  }, [])

  const completion = useMemo(() => {
    if (!suggesting) return noCompletion
    return getCELCompletions(deferredExpression, Math.min(cursor, deferredExpression.length), type, types, runtimeValues)
  }, [cursor, deferredExpression, runtimeValues, suggesting, type, types])
  const current = completion.items.length > 0 ? Math.min(picked, completion.items.length - 1) : 0

  const matchingFields = useMemo(() => {
    if (!browsing) return []
    const clean = deferredNeedle.trim().toLowerCase()
    return clean ? fields.filter((field) => [field.path, field.celExpr, field.description].some((text) => text.toLowerCase().includes(clean))) : fields
  }, [browsing, deferredNeedle, fields])

  function write(next: string, position: number) {
    onChange(next)
    setCursor(position)
    if (frame.current !== null) window.cancelAnimationFrame(frame.current)
    frame.current = window.requestAnimationFrame(() => {
      frame.current = null
      editor.current?.focus()
      editor.current?.setSelectionRange(position, position)
    })
  }

  function complete(item: CELCompletionItem) {
    const before = expression.slice(0, completion.replaceStart)
    write(`${before}${item.insertText}${expression.slice(completion.replaceEnd)}`, before.length + item.insertText.length - (item.cursorOffsetBack ?? 0))
    setSuggesting(item.insertText.endsWith("."))
  }

  function insertField(field: TriggerSchemaField) {
    const at = editor.current?.selectionStart ?? expression.length
    const before = expression.slice(0, at)
    const snippet = buildInsertSnippetForField(field)
    const joins = before.length > 0 && !/[\s(&|!(]$/.test(before)
    const text = `${joins ? " && " : ""}${snippet.text}`
    write(`${before}${text}${expression.slice(at)}`, before.length + text.length - (snippet.cursorOffsetBack ?? 0))
  }

  function handleKey(event: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (event.ctrlKey && event.code === "Space") {
      event.preventDefault()
      setCursor(event.currentTarget.selectionStart)
      setPicked(0)
      setSuggesting(true)
      return
    }
    const { items } = completion
    if (!suggesting || items.length === 0) return
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault()
      const step = event.key === "ArrowDown" ? 1 : -1
      setPicked((prev) => (prev + step + items.length) % items.length)
    } else if (event.key === "Tab" || (event.key === "Enter" && !event.shiftKey)) {
      event.preventDefault()
      complete(items[current])
    } else if (event.key === "Escape") {
      setSuggesting(false)
    }
  }

  return (
    <div>
      <div className="flex flex-wrap items-baseline justify-between gap-x-5 pb-1.5">
        <label htmlFor="rule-code" className="text-note font-medium text-(--text-secondary)">
          The rule in CEL <span className="font-normal text-muted-foreground">Ctrl and Space suggests what can come next</span>
        </label>
        <TextButton aria-expanded={browsing} onClick={() => setBrowsing((value) => !value)}>
          {browsing ? "Hide the fields" : `See the ${plural(type?.fieldCount || fields.length, "field")} of ${typeName}`}
        </TextButton>
      </div>
      <textarea
        ref={editor}
        id="rule-code"
        aria-label="The rule in CEL"
        required
        rows={3}
        spellCheck={false}
        placeholder='kind == "Rollout" && severity_level >= 2'
        value={expression}
        onChange={(event) => {
          onChange(event.target.value)
          setCursor(event.target.selectionStart)
          setPicked(0)
          setSuggesting(true)
        }}
        onClick={(event) => {
          setCursor(event.currentTarget.selectionStart)
          setPicked(0)
        }}
        onKeyDown={handleKey}
        onBlur={() => {
          if (blurTimer.current !== null) clearTimeout(blurTimer.current)
          blurTimer.current = setTimeout(() => setSuggesting(false), 160)
        }}
        className="block w-full rounded-[4px] border border-rule-strong bg-card px-[11px] py-2 font-mono text-note leading-5 text-foreground placeholder:text-muted-foreground"
      />
      {suggesting && completion.items.length > 0 ? (
        <div role="listbox" aria-label="What can come next" className="mt-1 max-h-56 overflow-y-auto rounded-[4px] border border-rule-strong bg-card">
          {completion.items.map((item, index) => (
            <button
              key={`${item.kind}-${item.label}`}
              type="button"
              role="option"
              aria-selected={index === current}
              onMouseDown={(event) => {
                event.preventDefault()
                complete(item)
              }}
              className="flex w-full cursor-pointer items-baseline justify-between gap-3 border-b border-rule px-2.5 py-1.5 text-left text-note last:border-b-0 hover:bg-inset aria-selected:bg-selected"
            >
              <span className="min-w-0 truncate font-mono text-meta font-semibold">{item.label}</span>
              <span className="flex-none truncate text-muted-foreground">{[item.detail, item.description?.slice(0, 56)].filter(Boolean).join(", ")}</span>
            </button>
          ))}
        </div>
      ) : null}

      {browsing ? (
        <div role="group" aria-label="Fields" className="pt-3">
          <SearchField label={`Find a field of ${typeName}`} hideLabel placeholder="status, spec, conditions" value={needle} onChange={setNeedle} className="max-w-[320px]" />
          {matchingFields.length === 0 ? <Nothing>{loadingFields ? "Reading the fields." : "No field matches."}</Nothing> : (
            <ul className="mt-2 grid max-h-64 grid-cols-1 gap-x-8 overflow-y-auto sm:grid-cols-2">
              {matchingFields.map((field) => (
                <li key={field.celExpr} className="min-w-0 border-b border-rule">
                  <button type="button" title="Put it in the rule" onClick={() => insertField(field)} className="block w-full cursor-pointer py-2 text-left text-note -outline-offset-2 hover:bg-inset">
                    <span className="flex items-baseline justify-between gap-3">
                      <span className="min-w-0 truncate font-mono text-meta font-semibold text-(--text-link)">{field.celExpr}</span>
                      <span className="flex-none text-muted-foreground">{[fieldOrigin(field), field.valueType].filter(Boolean).join(", ")}</span>
                    </span>
                    {field.description ? <span className="block truncate text-(--text-secondary)">{field.description}</span> : null}
                    <FieldExamples field={field} />
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      ) : null}
    </div>
  )
}

function FieldExamples({ field }: { field: TriggerSchemaField }) {
  const allowed = field.enumValues.length > 0
  const values = allowed ? field.enumValues.slice(0, 5) : field.exampleValues.slice(0, 4)
  if (values.length === 0) return null
  return <span className="block truncate text-muted-foreground">{allowed ? "One of" : "Seen"}: {values.join(", ")}</span>
}
