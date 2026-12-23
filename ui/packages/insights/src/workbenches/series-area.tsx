import type { CardinalityComparisonResult, LabelCollisionProjection } from "../cardinality-comparison"
import { LineStart } from "./bench"
import "../lazy-style-boundary.css?series-area"
import styles from "./series-area.module.css"

const whole = (n: number) => n.toLocaleString("en-US")

/** The two counts as areas on either side of the line, on one scale. The metric that grew most is the red one. */
export function SeriesArea({
  result,
  projection,
  omitted,
  top,
  entry,
}: {
  result: CardinalityComparisonResult
  /** Null when the counts do not hold the series themselves. */
  projection: LabelCollisionProjection | null
  omitted: string
  top: string | undefined
  entry: boolean
}) {
  const most = Math.max(result.beforeTotalSeries, result.afterTotalSeries, 1)
  const order = [...result.metricDiffs].sort((a, b) => Number(b.metric === top) - Number(a.metric === top) || b.afterSeries - a.afterSeries)
  const kind = (metric: string, index: number) => (metric === top ? "top" : index % 2 ? "a" : "b")
  const goes = (metric: string) => (omitted ? (projection?.perMetric.find((item) => item.metric === metric)?.excessRows ?? 0) : 0)

  return (
    <figure className={styles.area}>
      <div className={styles.bar} aria-hidden="true">
        {order.map((row, index) => (
          <span key={row.metric} data-kind={kind(row.metric, index)} style={{ width: `${(row.beforeSeries / most) * 100}%` }} />
        ))}
      </div>
      <div className={styles.line}>{entry ? <LineStart top="50%" /> : null}</div>
      <div className={styles.bar} role="img" aria-label={order.map((row) => `${row.metric}: ${whole(row.beforeSeries)}, then ${whole(row.afterSeries)}`).join(". ")}>
        {order.map((row, index) => {
          const go = goes(row.metric)
          return (
            <span key={row.metric} data-kind={kind(row.metric, index)} style={{ width: `${(row.afterSeries / most) * 100}%` }}>
              {go > 0 ? <i style={{ width: `${(go / Math.max(1, row.afterSeries)) * 100}%` }} /> : null}
            </span>
          )
        })}
      </div>
      <figcaption className={styles.key}>
        {order.slice(0, 6).map((row, index) => (
          <span key={row.metric} data-kind={kind(row.metric, index)}>
            <code>{row.metric}</code>, {whole(row.afterSeries)}
          </span>
        ))}
        {order.length > 6 ? <span>and {order.length - 6} more</span> : null}
        {projection && projection.totalExcessRows > 0 && omitted ? (
          <span data-kind="gone">
            {whole(projection.totalExcessRows)} would go without {omitted}
          </span>
        ) : null}
      </figcaption>
    </figure>
  )
}
