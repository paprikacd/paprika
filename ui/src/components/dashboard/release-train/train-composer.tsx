"use client"

import { X } from "lucide-react"
import { useState } from "react"

import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import {
  ReleaseTrainCompatibilityStatus,
  type Application,
} from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { parseMemberKey, type DraftCompatibilityRow } from "./model"
import type { ReleaseTrainPlanData } from "./use-release-train-plan"

const FIELD =
  "h-9 w-full min-w-0 rounded-[4px] border border-input bg-card px-[11px] text-console text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring pointer-coarse:h-11"

/** How many applications are offered to tick; the rest are added by name. */
const OFFERED = 12

/**
 * Who is on a train and how they fit. Saving a change makes a new revision and
 * keeps the old one; nothing here moves a release.
 */
export function TrainComposer({ data }: { data: ReleaseTrainPlanData }) {
  const { draft, saving, composer } = data
  const change = composer === "change"
  return (
    <Section
      title={change ? "Change this train" : "A new train"}
      aria-label={change ? "Change this train" : "A new train"}
      actions={
        <ConsoleButton tone="quiet" onClick={data.closeComposer}>
          Close
        </ConsoleButton>
      }
    >
      <p className="max-w-[75ch] pb-3 text-label text-(--text-secondary)">
        Pick the applications that go together. Saving pins the release each one has
        now, as a new revision, and moves nothing.
      </p>
      <div className="grid gap-x-5 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
        <TextField
          label="Name"
          value={draft.name}
          onChange={draft.setName}
          placeholder="train-2027.01"
        />
        <TextField
          label="Namespace"
          value={draft.namespace}
          onChange={draft.setNamespace}
          placeholder="production"
        />
        <TextField
          label="Project"
          value={draft.project}
          onChange={draft.setProject}
          placeholder="default"
        />
        <TextField
          label="What it is for"
          value={draft.description}
          onChange={draft.setDescription}
          placeholder="Optional"
        />
      </div>
      <div className="grid gap-x-10 gap-y-6 pt-5 lg:grid-cols-2">
        <Members
          members={draft.members}
          setMembers={draft.setMembers}
          namespace={draft.namespace}
          availableApps={data.availableApps}
        />
        <Fits rows={draft.compat} setRows={draft.setCompat} members={draft.members} />
      </div>
      <div className="flex flex-wrap items-center gap-2.5 pt-5">
        <ConsoleButton
          tone="primary"
          disabled={saving || draft.members.length === 0 || !draft.name.trim()}
          onClick={() => void data.save()}
        >
          Save the train
        </ConsoleButton>
        <ConsoleButton
          disabled={saving || draft.members.length === 0}
          onClick={() => void data.review()}
        >
          Check it without saving
        </ConsoleButton>
      </div>
    </Section>
  )
}

function TextField({
  label,
  value,
  onChange,
  placeholder,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  placeholder?: string
}) {
  return (
    <label className="flex min-w-0 flex-col gap-1">
      <span className="text-note font-medium">{label}</span>
      <input
        type="text"
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        className={FIELD}
      />
    </label>
  )
}

function Members({
  members,
  setMembers,
  namespace,
  availableApps,
}: {
  members: readonly string[]
  setMembers: React.Dispatch<React.SetStateAction<string[]>>
  namespace: string
  availableApps: readonly Application[]
}) {
  const [typed, setTyped] = useState("")
  const add = () => {
    if (!typed.trim()) return
    const parsed = parseMemberKey(typed, namespace)
    const key = `${parsed.namespace}/${parsed.name}`
    setMembers((previous) => (previous.includes(key) ? previous : [...previous, key]))
    setTyped("")
  }
  const remove = (key: string) =>
    setMembers((previous) => previous.filter((member) => member !== key))

  return (
    <div className="min-w-0">
      <h3 className="font-cond text-count leading-6 font-semibold">
        Who is on it ({members.length})
      </h3>
      {members.length > 0 ? (
        <ul>
          {members.map((key) => (
            <li
              key={key}
              className="flex min-h-9 items-center justify-between gap-2 border-b border-rule text-label"
            >
              <span className="min-w-0 truncate">{key}</span>
              <RemoveButton label={`Remove ${key}`} onClick={() => remove(key)} />
            </li>
          ))}
        </ul>
      ) : null}
      <div className="flex gap-2 pt-3">
        <input
          type="text"
          aria-label="Add an application by name"
          value={typed}
          onChange={(event) => setTyped(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter") {
              event.preventDefault()
              add()
            }
          }}
          placeholder="namespace/application or application"
          className={FIELD}
        />
        <ConsoleButton onClick={add}>Add</ConsoleButton>
      </div>
      {availableApps.length > 0 ? (
        <fieldset className="pt-3">
          <legend className="text-note text-muted-foreground">
            {availableApps.length > OFFERED
              ? `The first ${OFFERED} of ${availableApps.length} applications`
              : "Applications here"}
          </legend>
          <div className="grid gap-x-5 pt-1 sm:grid-cols-2">
            {availableApps.slice(0, OFFERED).map((app) => {
              const key = `${app.namespace}/${app.name}`
              return (
                <label
                  key={key}
                  title={key}
                  className="flex min-h-8 min-w-0 cursor-pointer items-center gap-2 text-label pointer-coarse:min-h-11"
                >
                  <input
                    type="checkbox"
                    checked={members.includes(key)}
                    onChange={(event) =>
                      event.target.checked
                        ? setMembers((previous) => [...previous, key])
                        : remove(key)
                    }
                    className="size-4 flex-none accent-line"
                  />
                  <span className="truncate">{app.name}</span>
                </label>
              )
            })}
          </div>
        </fieldset>
      ) : null}
    </div>
  )
}

function Fits({
  rows,
  setRows,
  members,
}: {
  rows: readonly DraftCompatibilityRow[]
  setRows: React.Dispatch<React.SetStateAction<DraftCompatibilityRow[]>>
  members: readonly string[]
}) {
  const update = (index: number, patch: Partial<DraftCompatibilityRow>) =>
    setRows((previous) =>
      previous.map((row, at) => (at === index ? { ...row, ...patch } : row)),
    )
  return (
    <div className="min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-cond text-count leading-6 font-semibold">
          How two of them fit
        </h3>
        <ConsoleButton
          className="h-[30px] px-[11px] text-note"
          onClick={() =>
            setRows((previous) => [
              ...previous,
              {
                from: members[0] ?? "",
                to: members[1] ?? "",
                status: ReleaseTrainCompatibilityStatus.COMPATIBLE,
                note: "",
              },
            ])
          }
        >
          Say how two fit
        </ConsoleButton>
      </div>
      {rows.length === 0 ? (
        <p className="pt-1 text-label text-(--text-secondary)">
          Nothing said by a person. What promotions and owners show is worked out when
          the train is checked.
        </p>
      ) : (
        <ul>
          {rows.map((row, index) => (
            <li
              key={index}
              className="grid grid-cols-2 gap-2 border-b border-rule py-3 last:border-b-0"
            >
              <input
                type="text"
                aria-label={`Assumption ${index + 1} from`}
                value={row.from}
                onChange={(event) => update(index, { from: event.target.value })}
                placeholder="This one"
                className={FIELD}
              />
              <input
                type="text"
                aria-label={`Assumption ${index + 1} to`}
                value={row.to}
                onChange={(event) => update(index, { to: event.target.value })}
                placeholder="Needs this one"
                className={FIELD}
              />
              <select
                aria-label={`Assumption ${index + 1} status`}
                value={row.status}
                onChange={(event) =>
                  update(index, {
                    status: Number(event.target.value) as ReleaseTrainCompatibilityStatus,
                  })
                }
                className={FIELD}
              >
                <option value={ReleaseTrainCompatibilityStatus.COMPATIBLE}>They fit</option>
                <option value={ReleaseTrainCompatibilityStatus.UNKNOWN}>Nobody knows</option>
                <option value={ReleaseTrainCompatibilityStatus.INCOMPATIBLE}>
                  They clash
                </option>
              </select>
              <div className="flex items-center gap-1">
                <input
                  type="text"
                  aria-label={`Assumption ${index + 1} note`}
                  value={row.note}
                  onChange={(event) => update(index, { note: event.target.value })}
                  placeholder="How you know"
                  className={FIELD}
                />
                <RemoveButton
                  label={`Remove assumption ${index + 1}`}
                  onClick={() =>
                    setRows((previous) => previous.filter((_, at) => at !== index))
                  }
                />
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function RemoveButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-label={label}
      onClick={onClick}
      className={cn(
        "inline-flex size-8 flex-none cursor-pointer items-center justify-center rounded-[4px] border-0 bg-transparent text-muted-foreground",
        "hover:bg-inset hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:size-11",
      )}
    >
      <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
    </button>
  )
}
