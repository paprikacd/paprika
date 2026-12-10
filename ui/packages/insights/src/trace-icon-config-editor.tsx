"use client"

import { useId, useRef, useState } from "react"
import { Plus, Trash2, Upload } from "lucide-react"
import {
  BUILTIN_TRACE_ICONS,
  DEFAULT_FAVICON_TEMPLATE,
  previewTraceIconRule,
  resolveFaviconUrl,
  TRACE_ICON_PRESETS,
  type TraceIconKind,
  type TraceIconMode,
  type TraceIconRule,
  type TraceIconTarget,
} from "./trace-icons"
import { TraceSpanIcon } from "./trace-span-icon"

const QUICK_EMOJIS = ["☸️", "🐙", "💳", "🐘", "⚡", "📨", "🔐", "🌐"] as const
const MAX_UPLOAD_BYTES = 24 * 1024

export interface TraceIconConfigEditorProps {
  mode: TraceIconMode
  rules: readonly TraceIconRule[]
  faviconTemplate?: string
  onChangeMode?: (mode: TraceIconMode) => void
  onChangeRules: (rules: TraceIconRule[]) => void
  onChangeFaviconTemplate: (template: string | undefined) => void
  compact?: boolean
}

const MODE_OPTIONS: readonly { value: TraceIconMode; label: string }[] = [
  { value: "auto", label: "Auto" },
  { value: "icons", label: "Icons" },
  { value: "favicons", label: "Favicons" },
  { value: "emoji", label: "Emoji" },
  { value: "none", label: "Off" },
]

export function TraceIconConfigEditor({
  mode,
  rules,
  faviconTemplate,
  onChangeMode,
  onChangeRules,
  onChangeFaviconTemplate,
  compact = false,
}: TraceIconConfigEditorProps) {
  const idPrefix = useId()
  const [uploadError, setUploadError] = useState<string | null>(null)
  const fileInputs = useRef<Record<number, HTMLInputElement | null>>({})

  const updateRule = (index: number, patch: Partial<TraceIconRule>) => {
    const next = rules.map((rule, i) => {
      if (i !== index) return rule
      const merged: TraceIconRule = { ...rule, ...patch }
      if (patch.kind && patch.kind !== rule.kind && patch.value === undefined) {
        if (patch.kind === "icon") merged.value = "kubernetes"
        else if (patch.kind === "emoji") merged.value = "🌐"
        else merged.value = "https://github.com/favicon.ico"
      }
      if (merged.target !== "attribute") delete merged.attributeKey
      return merged
    })
    onChangeRules(next)
  }

  const removeRule = (index: number) => {
    onChangeRules(rules.filter((_, i) => i !== index))
  }

  const addEmptyRule = () => {
    onChangeRules([
      ...rules,
      {
        match: "api.github.com",
        target: "any",
        kind: "favicon",
        value: "https://github.com/favicon.ico",
        label: "GitHub API",
      },
    ])
  }

  const addPreset = (presetRule: TraceIconRule) => {
    const exists = rules.some(
      (r) => r.match.toLowerCase() === presetRule.match.toLowerCase() && r.kind === presetRule.kind,
    )
    if (exists) return
    onChangeRules([...rules, { ...presetRule }])
  }

  const handleUploadFavicon = (index: number, file: File | undefined) => {
    if (!file) return
    if (file.size > MAX_UPLOAD_BYTES) {
      setUploadError("Favicon image must be 24 KB or smaller.")
      return
    }
    if (!file.type.startsWith("image/")) {
      setUploadError("Choose a PNG, SVG, ICO, WebP, or JPEG image.")
      return
    }
    setUploadError(null)
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === "string") {
        updateRule(index, { kind: "favicon", value: reader.result })
      }
    }
    reader.readAsDataURL(file)
  }

  return (
    <div
      className={`grid gap-2.5 text-[11.5px] text-[var(--gamma-ink)] ${compact ? "pt-2 border-t border-[var(--gamma-border)]" : ""}`}
      data-trace-icon-editor=""
    >
      {onChangeMode && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-[11px] font-medium text-[var(--gamma-muted)]">Span visuals</span>
          <div
            role="group"
            aria-label="Trace icon mode"
            className="inline-flex overflow-hidden rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-surface)]"
          >
            {MODE_OPTIONS.map((opt, idx) => (
              <button
                key={opt.value}
                type="button"
                aria-pressed={mode === opt.value}
                onClick={() => onChangeMode(opt.value)}
                className={`h-6 px-2 text-[11px] cursor-pointer whitespace-nowrap transition-colors ${
                  idx > 0 ? "border-l border-[var(--gamma-border)]" : ""
                } ${
                  mode === opt.value
                    ? "bg-[var(--gamma-accent-soft)] font-semibold text-[var(--gamma-ink)]"
                    : "text-[var(--gamma-muted)] hover:bg-[var(--gamma-surface-2)] hover:text-[var(--gamma-ink)]"
                }`}
              >
                {opt.label}
              </button>
            ))}
          </div>
        </div>
      )}

      <div className="grid gap-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-[11px] font-medium text-[var(--gamma-muted)]">
            Quick provider presets
          </span>
          <button
            type="button"
            onClick={addEmptyRule}
            className="inline-flex items-center gap-1 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-surface)] px-2 py-0.5 text-[11px] font-medium text-[var(--gamma-ink)] hover:bg-[var(--gamma-surface-2)] cursor-pointer"
          >
            <Plus size={12} aria-hidden="true" />
            Add rule
          </button>
        </div>
        <div className="flex flex-wrap gap-1">
          {TRACE_ICON_PRESETS.map((preset) => {
            const added = rules.some(
              (r) => r.match.toLowerCase() === preset.rule.match.toLowerCase() && r.kind === preset.rule.kind,
            )
            const preview = previewTraceIconRule(preset.rule, faviconTemplate)
            return (
              <button
                key={preset.id}
                type="button"
                disabled={added}
                onClick={() => addPreset(preset.rule)}
                className={`inline-flex items-center gap-1.5 rounded-[5px] border px-2 py-0.5 text-[11px] transition-colors ${
                  added
                    ? "border-[var(--gamma-accent)] bg-[var(--gamma-accent-soft)] text-[var(--gamma-ink)] opacity-75 cursor-default"
                    : "border-[var(--gamma-border)] bg-[var(--gamma-surface)] text-[var(--gamma-muted)] hover:bg-[var(--gamma-surface-2)] hover:text-[var(--gamma-ink)] cursor-pointer"
                }`}
              >
                {preview && <TraceSpanIcon icon={preview} size={12} />}
                <span>{added ? `${preset.label} added` : `+ ${preset.label}`}</span>
              </button>
            )
          })}
        </div>
      </div>

      {rules.length > 0 ? (
        <ul className="m-0 grid list-none gap-1.5 p-0" aria-label="Configured trace icon rules">
          {rules.map((rule, index) => {
            const preview = previewTraceIconRule(rule, faviconTemplate)
            const invalidFavicon =
              rule.kind === "favicon" &&
              rule.value.trim().length > 0 &&
              !resolveFaviconUrl(rule.value, faviconTemplate)

            return (
              <li
                key={index}
                className="grid gap-1.5 rounded-[6px] border border-[var(--gamma-border)] bg-[var(--gamma-surface)] p-2"
              >
                <div className="flex flex-wrap items-center gap-1.5">
                  <span
                    className="inline-flex size-6 flex-none items-center justify-center rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)]"
                    title="Icon preview"
                  >
                    {preview ? <TraceSpanIcon icon={preview} size={14} /> : <span className="text-[10px] text-[var(--gamma-muted)]">?</span>}
                  </span>

                  <input
                    type="text"
                    aria-label={`Rule ${index + 1} match pattern`}
                    placeholder="Match service, host, or kube-*"
                    value={rule.match}
                    maxLength={120}
                    onChange={(event) => updateRule(index, { match: event.target.value })}
                    className="h-6 min-w-[120px] flex-1 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-2 text-[11px] text-[var(--gamma-ink)]"
                  />

                  <select
                    aria-label={`Rule ${index + 1} match target`}
                    value={rule.target ?? "any"}
                    onChange={(event) => updateRule(index, { target: event.target.value as TraceIconTarget })}
                    className="h-6 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-1.5 text-[11px] text-[var(--gamma-ink)]"
                  >
                    <option value="any">Any field</option>
                    <option value="service">Service</option>
                    <option value="operation">Operation</option>
                    <option value="host">Host / domain</option>
                    <option value="attribute">Attribute</option>
                  </select>

                  {rule.target === "attribute" && (
                    <input
                      type="text"
                      aria-label={`Rule ${index + 1} attribute key`}
                      placeholder="peer.service"
                      value={rule.attributeKey ?? ""}
                      maxLength={120}
                      onChange={(event) => updateRule(index, { attributeKey: event.target.value || undefined })}
                      className="h-6 w-[108px] rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-2 font-mono text-[10.5px] text-[var(--gamma-ink)]"
                    />
                  )}

                  <select
                    aria-label={`Rule ${index + 1} visual type`}
                    value={rule.kind}
                    onChange={(event) => updateRule(index, { kind: event.target.value as TraceIconKind })}
                    className="h-6 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-1.5 text-[11px] text-[var(--gamma-ink)]"
                  >
                    <option value="favicon">Favicon / image</option>
                    <option value="icon">Built-in icon</option>
                    <option value="emoji">Emoji</option>
                  </select>

                  {rule.kind === "icon" && (
                    <select
                      aria-label={`Rule ${index + 1} icon preset`}
                      value={rule.value}
                      onChange={(event) => updateRule(index, { value: event.target.value })}
                      className="h-6 min-w-[120px] flex-1 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-1.5 text-[11px] text-[var(--gamma-ink)]"
                    >
                      {BUILTIN_TRACE_ICONS.map((item) => (
                        <option key={item.id} value={item.id}>
                          {item.emoji} {item.label}
                        </option>
                      ))}
                    </select>
                  )}

                  {rule.kind === "favicon" && (
                    <div className="flex min-w-[180px] flex-[1.5] items-center gap-1">
                      <input
                        type="text"
                        aria-label={`Rule ${index + 1} favicon URL or domain`}
                        placeholder="https://github.com/favicon.ico or github.com"
                        value={rule.value}
                        onChange={(event) => updateRule(index, { value: event.target.value })}
                        className="h-6 min-w-0 flex-1 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-2 font-mono text-[10.5px] text-[var(--gamma-ink)]"
                      />
                      <input
                        ref={(el) => { fileInputs.current[index] = el }}
                        type="file"
                        accept="image/png,image/svg+xml,image/x-icon,image/webp,image/jpeg"
                        className="hidden"
                        onChange={(event) => {
                          handleUploadFavicon(index, event.target.files?.[0])
                          event.target.value = ""
                        }}
                      />
                      <button
                        type="button"
                        title="Upload local favicon image (PNG, SVG, ICO, max 24 KB)"
                        aria-label={`Upload favicon image for rule ${index + 1}`}
                        onClick={() => fileInputs.current[index]?.click()}
                        className="inline-flex h-6 flex-none items-center gap-1 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-1.5 text-[10.5px] text-[var(--gamma-muted)] hover:bg-[var(--gamma-surface-2)] hover:text-[var(--gamma-ink)] cursor-pointer"
                      >
                        <Upload size={11} aria-hidden="true" />
                        <span>Upload</span>
                      </button>
                    </div>
                  )}

                  {rule.kind === "emoji" && (
                    <div className="flex flex-1 flex-wrap items-center gap-1">
                      <input
                        type="text"
                        aria-label={`Rule ${index + 1} emoji`}
                        placeholder="☸️"
                        value={rule.value}
                        maxLength={12}
                        onChange={(event) => updateRule(index, { value: event.target.value })}
                        className="h-6 w-14 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-bg)] px-1.5 text-center text-[13px]"
                      />
                      <div className="flex flex-wrap gap-0.5">
                        {QUICK_EMOJIS.map((emoji) => (
                          <button
                            key={emoji}
                            type="button"
                            aria-label={`Pick ${emoji} for rule ${index + 1}`}
                            onClick={() => updateRule(index, { value: emoji })}
                            className="inline-flex size-6 items-center justify-center rounded-[4px] border border-transparent text-[12px] hover:border-[var(--gamma-border)] hover:bg-[var(--gamma-surface-2)] cursor-pointer"
                          >
                            {emoji}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}

                  <button
                    type="button"
                    aria-label={`Remove rule ${index + 1}`}
                    onClick={() => removeRule(index)}
                    className="inline-flex size-6 flex-none items-center justify-center rounded-[5px] border border-transparent text-[var(--gamma-muted)] hover:border-[var(--gamma-border)] hover:bg-[var(--gamma-surface-2)] hover:text-[var(--gamma-danger,#b83b32)] cursor-pointer"
                  >
                    <Trash2 size={12} aria-hidden="true" />
                  </button>
                </div>

                {invalidFavicon && (
                  <p role="alert" className="m-0 text-[10.5px] text-[var(--gamma-danger,#b83b32)]">
                    Enter an https:// URL, a domain (e.g. github.com), or upload an image.
                  </p>
                )}
              </li>
            )
          })}
        </ul>
      ) : (
        <p className="m-0 text-[11px] text-[var(--gamma-muted)]">
          Kubernetes, GitHub, Stripe, PostgreSQL, Redis, Kafka, and external HTTP hosts are detected automatically. Add rules above to pin custom favicon URLs, uploaded images, or emojis.
        </p>
      )}

      {uploadError && (
        <p role="alert" className="m-0 text-[10.5px] text-[var(--gamma-danger,#b83b32)]">
          {uploadError}
        </p>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <label htmlFor={`${idPrefix}-tpl`} className="text-[11px] font-medium text-[var(--gamma-muted)] whitespace-nowrap">
          Favicon URL template
        </label>
        <input
          id={`${idPrefix}-tpl`}
          type="text"
          placeholder={DEFAULT_FAVICON_TEMPLATE}
          value={faviconTemplate ?? ""}
          maxLength={256}
          onChange={(event) => onChangeFaviconTemplate(event.target.value.trim() || undefined)}
          className="h-6 min-w-[200px] flex-1 rounded-[5px] border border-[var(--gamma-border)] bg-[var(--gamma-surface)] px-2 font-mono text-[10.5px] text-[var(--gamma-ink)]"
        />
      </div>
    </div>
  )
}
