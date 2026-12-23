import { useState } from "react";
import { formatMetric, latestPoint } from "./chart-data";
import { widgetSeriesColors } from "./chart-kit/identity";
import { GammaButton } from "./gamma/button";
import type { QueryResult, Widget } from "./schema";
import { displaySeriesNames } from "./series-display";
import "./lazy-style-boundary.css?explorer";
import styles from "./explorer.module.css";

const SHOWN = 8;

/** Every line of the answer with its latest, lowest and highest reported value. */
export function ExplorerLines({ series, widget }: { series: NonNullable<QueryResult["series"]>; widget: Widget }) {
  const [all, setAll] = useState(false);
  if (!series.length) return null;
  const names = displaySeriesNames(series);
  const colors = widgetSeriesColors(series, widget);
  const reading = (value: number | null | undefined) => value === null || value === undefined ? "Not reported" : formatMetric(value, widget.unit);
  return (
    <div className={styles.lines}>
      <table>
        <caption className={styles.srOnly}>The lines in this answer</caption>
        <thead>
          <tr><th scope="col">Line</th><th scope="col">Latest</th><th scope="col">Lowest</th><th scope="col">Highest</th></tr>
        </thead>
        <tbody>
          {series.slice(0, all ? undefined : SHOWN).map((entry, index) => {
            let low: number | undefined, high: number | undefined;
            for (const { value } of entry.points) {
              if (value === null || !Number.isFinite(value)) continue;
              if (low === undefined || value < low) low = value;
              if (high === undefined || value > high) high = value;
            }
            return (
              <tr key={index}>
                <th scope="row"><i aria-hidden="true" style={{ background: colors[index]?.color }} />{names[index]}</th>
                <td>{reading(latestPoint(entry)?.value)}</td>
                <td>{reading(low)}</td>
                <td>{reading(high)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {series.length > SHOWN && !all ? (
        <GammaButton variant="quiet" size="sm" onClick={() => setAll(true)}>Show all {series.length.toLocaleString()} lines</GammaButton>
      ) : null}
    </div>
  );
}
