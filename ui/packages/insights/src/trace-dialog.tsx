"use client"

import { lazy, Suspense, useEffect, useId, useRef, useState } from "react"
import { X } from "lucide-react"
import { GammaButton } from "./gamma/button"
import { lockBodyScroll } from "./gamma/scroll-lock"
import { usePortalContainer } from "./platform/portal-container"
import { TraceWaterfall, type TraceColorMode } from "./trace-waterfall"
import type { TraceIconConfig } from "./trace-icons"
import type { SeriesPaletteName } from "./series-palette"
import type { Threshold } from "./schema"
import { formatMetric, fullDateTimeFormat } from "./chart-data"
import { Mark } from "./page/controls"
import { validTimestamp } from "./widget-context"
import styles from "./trace-dialog.module.css"
import { activeElementFrom, focusLeftWith } from "./platform/dom-root"

const TraceIconConfigEditor = lazy(() => import("./trace-icon-config-editor")
  .then(module => ({ default: module.TraceIconConfigEditor })))

/** A trace needs a common time axis and enough room to compare its spans. */
export function TraceDialog({
  traceId,
  onClose,
  decimals,
  trace,
  palette,
  colorMode,
  thresholds,
  iconConfig,
}: {
  traceId: string
  onClose: () => void
  decimals?: number
  /** What the search said of this trace; its spans are read when it opens. */
  trace?: { operation?: string; service?: string; durationMs: number; startTime: number; status?: string }
  palette?: SeriesPaletteName
  colorMode?: TraceColorMode
  thresholds?: readonly Threshold[]
  iconConfig?: TraceIconConfig
}) {
  const dialog = useRef<HTMLDialogElement>(null), close = useRef<HTMLButtonElement>(null), id = useId()
  const [showIconEditor, setShowIconEditor] = useState(false)
  const [previewIcons, setPreviewIcons] = useState<TraceIconConfig>()
  const activeIcons = previewIcons ?? iconConfig
  const failed = /^(error|fail|failed|failure|status_code_error)$/i.test(trace?.status?.trim() ?? "")
  const scrollRoot = usePortalContainer()
  useEffect(() => {
    const element = dialog.current
    if (!element) return
    const opener = activeElementFrom(element)
    element.showModal()
    close.current?.focus()
    const unlock = lockBodyScroll(scrollRoot)
    return () => {
      const restore = focusLeftWith(element)
      if (element.open) element.close()
      unlock()
      if (restore && opener instanceof HTMLElement && opener.isConnected) opener.focus()
    }
  }, [scrollRoot])
  return <dialog ref={dialog} className={styles.dialog} aria-label="Trace detail" aria-describedby={`${id}-title`} onCancel={event => { event.preventDefault(); onClose() }} onKeyDown={event => event.stopPropagation()}>
    <header className={styles.header}>
      <div>
        <h2 id={`${id}-title`}>{trace?.operation || trace?.service || "Trace detail"}</h2>
        <p>
          {failed ? <Mark kind="critical">Failed</Mark> : null}
          {trace ? <span>{[
            trace.operation && trace.service,
            Number.isFinite(trace.durationMs) && trace.durationMs >= 0 && formatMetric(trace.durationMs, "ms", false, decimals),
            validTimestamp(trace.startTime) && `from ${fullDateTimeFormat.format(new Date(trace.startTime))}`,
          ].filter(Boolean).join(", ")}</span> : null}
          <code>{traceId}</code>
        </p>
      </div>
      <GammaButton ref={close} variant="quiet" size="sm" iconOnly aria-label="Close trace detail" onClick={onClose}><X size={18} aria-hidden="true" /></GammaButton>
    </header>
    <div className={styles.content}>
      <TraceWaterfall
        traceId={traceId}
        decimals={decimals}
        palette={palette}
        colorMode={colorMode}
        thresholds={thresholds}
        iconConfig={activeIcons}
      />
      <details className={styles.visuals} onToggle={event => setShowIconEditor(event.currentTarget.open)}>
        <summary>Span logos</summary>
        {showIconEditor && <Suspense fallback={<p role="status">Loading logo options…</p>}>
          <div className={styles.visualsNote}>
            <p>Changes apply to this open trace.</p>
            {previewIcons && <GammaButton size="sm" variant="quiet" onClick={() => setPreviewIcons(undefined)}>Reset preview</GammaButton>}
          </div>
          <TraceIconConfigEditor
            mode={activeIcons?.mode ?? "auto"}
            rules={activeIcons?.rules ?? []}
            faviconTemplate={activeIcons?.faviconTemplate}
            onChangeMode={mode => setPreviewIcons(previous => ({ ...(previous ?? iconConfig), mode }))}
            onChangeRules={rules => setPreviewIcons(previous => ({ ...(previous ?? iconConfig), rules }))}
            onChangeFaviconTemplate={faviconTemplate => setPreviewIcons(previous => ({ ...(previous ?? iconConfig), faviconTemplate }))}
          />
        </Suspense>}
      </details>
    </div>
  </dialog>
}
