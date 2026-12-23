"use client"

import Link from "next/link"

import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import type { FleetDriftFieldEntry, FleetDriftResourceEntry } from "@/gen/paprika/v1/api_pb"

import { detailWasRead, gvkString, shortFieldLabel, whatToDo } from "./fleet-model"

/** One object: what differs, who looks after it, and what is kept on purpose. */
export function FleetResource({
  entry,
  onOpenApplication,
}: {
  entry: FleetDriftResourceEntry
  onOpenApplication?: (namespace: string, name: string) => void
}) {
  const href = `/dashboard/diff/?namespace=${encodeURIComponent(entry.applicationNamespace)}&name=${encodeURIComponent(entry.applicationName)}`
  const todo = whatToDo(entry)
  const owners = [
    { label: "Owner", value: entry.owner },
    { label: "Team", value: entry.ownerLabel },
    { label: "Ask in", value: entry.onCall },
  ].filter((fact) => fact.value)

  return (
    <Section title={entry.resourceName} aria-label="Object detail">
      <p className="pb-2 text-label text-(--text-secondary)">
        {entry.kind} of {entry.applicationNamespace}/{entry.applicationName}, on{" "}
        {entry.clusterLabel || "an unnamed cluster"}
      </p>
      {!detailWasRead(entry) ? (
        <p className="pb-3 text-label text-status-degraded-text">
          {entry.unavailableReason ||
            "What differs can't be read for this object right now."}
        </p>
      ) : null}

      {entry.fields.length > 0 ? <FieldTable entry={entry} /> : null}

      <div className="py-3">
        {onOpenApplication ? (
          <ConsoleButton
            tone="primary"
            onClick={() =>
              onOpenApplication(entry.applicationNamespace, entry.applicationName)
            }
          >
            Open its diff
          </ConsoleButton>
        ) : (
          <Link href={href} className={consoleButtonClass("primary")}>
            Open its diff
          </Link>
        )}
      </div>

      <Facts
        className="text-label"
        items={[
          {
            label: "To do",
            value: <StatusPill tone={todo.tone} label={todo.label} />,
          },
          { label: "Type", value: <Mono>{gvkString(entry)}</Mono> },
          { label: "Namespace", value: entry.resourceNamespace || "Cluster-scoped" },
          ...(entry.resourceVersion
            ? [{ label: "Resource version", value: <Mono>{entry.resourceVersion}</Mono> }]
            : []),
          ...(entry.desiredRevision
            ? [{ label: "Git revision", value: <Mono>{entry.desiredRevision}</Mono> }]
            : []),
          {
            label: "Last written by",
            value: entry.lastAppliedBy ? (
              <Mono>{entry.lastAppliedBy}</Mono>
            ) : (
              "Not recorded"
            ),
          },
        ]}
      />

      <h3 className="pt-4 font-cond text-count leading-6 font-semibold">
        Who looks after it
      </h3>
      {owners.length > 0 ? (
        <Facts className="pt-1 text-label" items={owners} />
      ) : (
        <p className="text-label text-(--text-secondary)">
          Nobody is named on this application.
        </p>
      )}

      <h3 className="pt-4 font-cond text-count leading-6 font-semibold">
        Kept on purpose
      </h3>
      {entry.existingIgnoreRules.length > 0 ? (
        <ul>
          {entry.existingIgnoreRules.map((rule, index) => (
            <li
              key={`${rule.kind}-${rule.name}-${index}`}
              className="border-b border-rule py-1.5 text-note last:border-b-0"
            >
              <Mono>{rule.jsonPointers.join(", ")}</Mono>
              {rule.reason ? (
                <p className="text-(--text-secondary)">{rule.reason}</p>
              ) : null}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-label text-(--text-secondary)">
          Nothing. Every change to it counts as a difference.
        </p>
      )}
      <Link
        href={href}
        className="self-start pt-1.5 text-note font-medium text-(--text-link)"
      >
        Change what is kept
      </Link>
    </Section>
  )
}

function FieldTable({ entry }: { entry: FleetDriftResourceEntry }) {
  return (
    <div className="relative overflow-x-auto">
      <table className="w-full border-collapse text-left text-note">
        <caption className="sr-only">Fields that differ from Git</caption>
        <thead>
          <tr className="border-b border-rule-strong text-muted-foreground [&>th]:h-9 [&>th]:pr-3 [&>th]:font-medium">
            <th scope="col">
              Field ({entry.changedFieldCount}
              {entry.fieldsTruncated ? "+" : ""})
            </th>
            <th scope="col">Git says</th>
            <th scope="col">It has</th>
          </tr>
        </thead>
        <tbody>
          {entry.fields.map((field) => (
            <FieldRow key={field.path} field={field} />
          ))}
        </tbody>
      </table>
      {entry.fieldsTruncated ? (
        <p className="pt-1.5 text-note text-muted-foreground">
          The first {entry.fields.length} of {entry.changedFieldCount}.
        </p>
      ) : null}
    </div>
  )
}

function FieldRow({ field }: { field: FleetDriftFieldEntry }) {
  return (
    <tr className="border-b border-rule align-top last:border-b-0 [&>*]:py-1.5 [&>*]:pr-3">
      <th scope="row" className="font-normal" title={field.path}>
        <span className="block font-medium break-all">{shortFieldLabel(field.path)}</span>
        <span className="block text-muted-foreground">
          {field.ignored ? "Kept" : "To look at"}
          {field.fieldManager ? (
            <>
              , by <span className="font-mono break-all">{field.fieldManager}</span>
            </>
          ) : null}
        </span>
      </th>
      <td className="font-mono break-all">{field.desired || "Nothing"}</td>
      <td className="font-mono break-all">{field.live || "Nothing"}</td>
    </tr>
  )
}

function Mono({ children }: { children: string }) {
  return <span className="font-mono text-note break-all">{children}</span>
}
