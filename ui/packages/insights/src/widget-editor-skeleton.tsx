"use client"

import type { ReactNode } from "react"
import { ArrowLeft } from "lucide-react"
import { GammaButton } from "./gamma/button"
import { LineRule } from "./page/page"
import styles from "./insights.module.css"

/**
 * Holds the focused editor's footprint while its chunk loads, at the sizes editor.module.css uses: the head, the two
 * fields, the line, the chart, and the two columns under it. The live preview is already on screen, so it is rendered
 * here too and stays where it was instead of blanking the view. Back to dashboard works while the editor loads.
 */
export function WidgetEditorSkeleton({ preview, onClose }: { preview: ReactNode; onClose?: () => void }) {
  return (
    <section className={styles.editorSkeleton} aria-busy="true" aria-label="Widget editor">
      <header className={styles.editorSkeletonHeader}>
        <p role="status">Loading editor…</p>
        {onClose && (
          <GammaButton variant="quiet" size="sm" onClick={onClose}>
            <ArrowLeft size={16} aria-hidden="true" /><span>Back to dashboard</span>
          </GammaButton>
        )}
      </header>
      <LineRule />
      <div className={styles.editorSkeletonBody}>
        <div className={styles.editorSkeletonPreview}>
          <div className={styles.editorSkeletonPreviewCanvas} data-skeleton-preview="">{preview}</div>
        </div>
        <div className={styles.editorSkeletonColumn} aria-hidden="true"><span className={styles.skeletonBar} /></div>
        <div className={styles.editorSkeletonColumn} aria-hidden="true">
          <span className={styles.skeletonBar} />
          <span className={styles.skeletonBlock} />
        </div>
      </div>
    </section>
  )
}
