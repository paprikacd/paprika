import type { PaprikaApplicationSummary } from "../application-unification"
import { Facts } from "../page/page"
import { PlainTable, StateMark, type MarkKind } from "../page/parts"
import { clock } from "./alert-words"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

function phaseMark(phase: string): MarkKind {
  if (["Failed", "Degraded", "RolledBack"].includes(phase)) return "fail"
  if (["Progressing", "Canarying", "Pending", "OutOfSync", "Suspended"].includes(phase)) return "warn"
  return phase === "Unknown" || !phase ? "wait" : "ok"
}

/** How the application behind an alert stands. Only what was reported is shown. */
export function AlertApplication({ app }: { app: PaprikaApplicationSummary }) {
  const unwell = app.resources.filter((res) => res.health !== "Healthy" || res.syncStatus !== "Synced")
  const facts = [
    { label: "Health", value: <StateMark kind={phaseMark(app.health)}>{app.health}</StateMark> },
    { label: "Sync", value: app.outOfSync > 0 ? `${app.sync}, ${app.outOfSync} differ` : app.sync },
    ...(app.releaseRef ? [{ label: "Release", value: app.releaseRef }] : []),
    ...(app.revision ? [{ label: "Revision", value: <span className={styles.code}>{app.revision}</span> }] : []),
    ...(app.cluster ? [{ label: "Cluster", value: app.cluster }] : []),
    ...(app.currentStage ? [{ label: "Stage", value: app.currentStage }] : []),
    ...(app.sloActual !== undefined && app.sloTarget !== undefined
      ? [{ label: "Goal, 30 days", value: `${app.sloActual.toFixed(2)}% of ${app.sloTarget.toFixed(2)}%` }]
      : []),
  ]
  return (
    <div className={styles.stack}>
      <Facts items={facts} />
      {app.lifecycle.length > 0 ? (
        <ul className={styles.list} aria-label="Delivery pipeline">
          {app.lifecycle.map((step) => (
            <li key={step.id}>
              <span>{step.label}</span>
              <StateMark kind={phaseMark(step.state)}>{step.state}, {step.duration}</StateMark>
            </li>
          ))}
        </ul>
      ) : null}
      {app.releases.length > 0 ? (
        <PlainTable label="Recent releases">
          <thead>
            <tr>
              <th scope="col">Release</th>
              <th scope="col">State</th>
              <th scope="col">Pipeline and target</th>
              <th scope="col" data-num>Policies</th>
              <th scope="col" data-num>Deployed</th>
            </tr>
          </thead>
          <tbody>
            {app.releases.map((release) => (
              <tr key={release.name}>
                <th scope="row">
                  {release.name}, {release.revision}
                  <br />
                  <span className={styles.quiet}>{release.summary}</span>
                </th>
                <td><StateMark kind={phaseMark(release.phase)}>{release.phase}</StateMark></td>
                <td>{release.pipeline}, {release.target}</td>
                <td data-num>{release.policiesPassed} of {release.policiesTotal}</td>
                <td data-num>{clock(release.createdAt)}</td>
              </tr>
            ))}
          </tbody>
        </PlainTable>
      ) : null}
      {unwell.length > 0 ? (
        <ul className={styles.list} aria-label="Resources that are not well">
          {unwell.map((res) => (
            <li key={`${res.kind}/${res.name}`}>
              <span>
                <span className={styles.code}>{res.kind}/{res.name}</span>
                {res.message ? <small>{res.message}</small> : null}
              </span>
              <StateMark kind={phaseMark(res.health)}>{res.health}, {res.syncStatus}</StateMark>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  )
}
