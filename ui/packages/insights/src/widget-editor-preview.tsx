import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { PREVIEW_SIZES, usePreviewSize, type PreviewSize } from "./preview-size";
import type { PreviewFootprints } from "./canvas";
import { GammaButton } from "./gamma/button";
import "./lazy-style-boundary.css?editor";
import styles from "./editor.module.css";

const previewSizeLabels: Record<PreviewSize, string> = { fill: "Fill", dashboard: "Dashboard size", compact: "Compact view" };

/**
 * The chart editor's preview. Fill gives the tile the whole pane. Dashboard size and Compact view draw it at its footprint
 * on the dashboard, centred. A footprint wider than the pane is clamped and noted; a taller one scrolls the pane, never the chart.
 * The choice is remembered per viewer and the control is hidden on narrow screens, where the workbench stacks.
 */
export function PreviewPane({ preview, footprints, status }: { preview: ReactNode; footprints?: PreviewFootprints; status: string }) {
  const [size, chooseSize] = usePreviewSize();
  const pane = useRef<HTMLDivElement>(null);
  const [paneWidth, setPaneWidth] = useState<number>();
  useEffect(() => {
    const element = pane.current;
    if (!element || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => setPaneWidth(entry.contentRect.width));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const footprint = size === "dashboard" ? footprints?.dashboard : size === "compact" ? footprints?.compact : undefined;
  const sized = size !== "fill";
  const clamped = !!footprint && paneWidth !== undefined && footprint.width > paneWidth;
  const note = !sized ? undefined
    : !footprint ? "Approximate: the dashboard has not been measured yet, so the pane is shown."
    : clamped ? `Shown at ${Math.round(paneWidth!)} of ${Math.round(footprint.width)} px wide.`
    : undefined;
  return (
    <>
      <div className={styles.previewHeading}>
        <h3>Preview</h3>
        <div role="group" aria-label="Preview size" className={styles.previewSizeControl}>
          {PREVIEW_SIZES.map(option => (
            <GammaButton
              key={option}
              size="sm"
              variant={size === option ? "secondary" : "quiet"}
              aria-pressed={size === option}
              onClick={() => chooseSize(option)}
            >
              {previewSizeLabels[option]}
            </GammaButton>
          ))}
        </div>
        <span>{status}</span>
      </div>
      {note && <p role="status" className={styles.previewNote}>{note}</p>}
      <div ref={pane} className={styles.previewCanvas} data-preview-size={size}>
        {footprint ? (
          <div
            className={styles.previewSized}
            style={{ "--preview-width": `${footprint.width}px`, "--preview-height": `${footprint.height}px` } as CSSProperties}
          >
            {preview}
          </div>
        ) : preview}
      </div>
    </>
  );
}
