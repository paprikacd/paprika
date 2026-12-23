import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp } from "lucide-react";
import type { Widget } from "./schema";
import { GammaButton } from "./gamma/button";
import { GammaInput } from "./gamma/input";
import { GammaSelect } from "./gamma/select";
import { gridPlacement, type LayoutMove } from "./layout-edit";
import type { CanvasMode } from "./responsive-layout";
import "./lazy-style-boundary.css?editor";
import styles from "./editor.module.css";

/** How large the chart is on its dashboard, and where it stands. */
export function PlaceTab({ draft, setDraft, onFieldEnd, dimensions, setSize, position, blockedMoves, move, canvasMode }: {
  draft: Widget;
  setDraft: (draft: Widget, group?: string) => void;
  /** Ends the undo step a text field is filling. */
  onFieldEnd: () => void;
  dimensions: { w: number; h: number };
  setSize: (size: { w: number; h: number }) => void;
  position: { x: number; y: number };
  blockedMoves: Partial<Record<LayoutMove, string>>;
  move: (dx: number, dy: number) => void;
  canvasMode?: CanvasMode;
}) {
  return (
    <div className={styles.stack}>
      <label className={styles.field}>
        Description
        <GammaInput
          value={draft.description ?? ""}
          onBlur={onFieldEnd}
          maxLength={500}
          placeholder="A little context for your team"
          onChange={(event) =>
            setDraft({ ...draft, description: event.target.value }, "chart:description")
          }
        />
      </label>
      <div className={styles.row}>
        <label className={styles.field}>
          Width
          <GammaSelect
            aria-label="Width"
            value={String(dimensions.w)}
            onValueChange={(value) =>
              setSize({
                w: Number(value),
                h: dimensions.h,
              })
            }
            options={Array.from({ length: 12 }, (_, i) => ({
              value: String(i + 1),
              label: `${i + 1} columns`,
            }))}
          />
        </label>
        <label className={styles.field}>
          Height
          <GammaSelect
            aria-label="Height"
            value={String(dimensions.h)}
            onValueChange={(value) =>
              setSize({
                w: dimensions.w,
                h: Number(value),
              })
            }
            options={Array.from({ length: draft.type === "stat" ? 12 : 11 }, (_, i) => {
              const rows = i + (draft.type === "stat" ? 1 : 2);
              return { value: String(rows), label: `${rows} ${rows === 1 ? "row" : "rows"}` };
            })}
          />
        </label>
      </div>
      <div className={styles.moveRow}>
        <span>Move widget</span>
        {[
          [ArrowLeft, -1, 0, "left"],
          [ArrowUp, 0, -1, "up"],
          [ArrowDown, 0, 1, "down"],
          [ArrowRight, 1, 0, "right"],
        ].map(([Icon, x, y, label]) => {
          const I = Icon as typeof ArrowLeft;
          const blocked = blockedMoves?.[label as LayoutMove];
          return (
            <GammaButton
              variant="quiet"
              size="sm"
              iconOnly
              key={String(label)}
              aria-label={`Move widget ${label}`}
              disabled={!!blocked}
              title={blocked}
              onClick={() => move(Number(x), Number(y))}
            >
              <I size={15} />
            </GammaButton>
          );
        })}
      </div>
      <p className={styles.hint} role="status">Dashboard position: {gridPlacement({ ...position, ...dimensions })}. Size and placement are committed with Apply.</p>
      {canvasMode && canvasMode !== "wide" && (
        <p className={styles.hint}>Positions refer to the wide layout. On this screen widgets follow reading order.</p>
      )}
    </div>
  );
}
