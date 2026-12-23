"use client"

import Link from "next/link"
import { useState } from "react"

import {
  LineEntry,
  Nothing,
  TEXT_LINK,
  TextTabs,
  Track,
  counted,
  useApplicationSay,
} from "@/components/dashboard/application-parts"
import { LineRule } from "@/components/line/line-link"
import { Section } from "@/components/line/section"
import { Station } from "@/components/line/station"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { SearchField } from "@/components/ui/search-field"
import { StatusPill } from "@/components/ui/status-chip"
import type { Application } from "@/gen/paprika/v1/api_pb"
import { copyToClipboard } from "@/lib/clipboard"
import { cn } from "@/lib/utils"

import { sourceFacts } from "./overview"

interface Setting {
  key: string
  asked: string | undefined
  /** What the last successful release was applied with. Undefined when that was not reported. */
  applied: string | undefined
  waits: boolean
}

/** The application's settings, and the ones the last release was not applied with yet. */
export function settingsOf(application: Application): Setting[] {
  const asked = application.parameters ?? {}
  const applied = application.appliedParameters ?? {}
  // An empty record means that nothing was reported, not that nothing was set.
  const known = Object.keys(applied).length > 0
  const keys = known ? [...new Set([...Object.keys(asked), ...Object.keys(applied)])] : Object.keys(asked)
  return keys.map((key) => ({
    key,
    asked: asked[key],
    applied: applied[key],
    waits: known && asked[key] !== applied[key],
  }))
}

export function settingsSay(settings: readonly Setting[]): string {
  if (!settings.length) return "It has no settings of its own. It uses its template or source as they are."
  const waiting = settings.filter((setting) => setting.waits).length
  return `${counted(settings.length, "setting")} of its own. ${
    waiting ? `${waiting} ${waiting === 1 ? "is" : "are"} not applied yet.` : "What it asks for is what it was given."
  }`
}

export function toYaml(settings: readonly Setting[]): string {
  return settings
    .filter((setting) => setting.asked !== undefined)
    .map((setting) => `${setting.key}: ${JSON.stringify(setting.asked)}`)
    .join("\n")
}

/** What this application asks for on top of its source, each setting a stop on the line. */
export function ManifestTab({ application }: { application: Application }) {
  const settings = settingsOf(application)
  const [which, setWhich] = useState<"all" | "waits">("all")
  const [find, setFind] = useState("")
  const [copied, setCopied] = useState("")
  const needle = find.trim().toLowerCase()
  const shown = settings.filter(
    (setting) =>
      (which === "all" || setting.waits) &&
      (!needle || `${setting.key} ${setting.asked ?? ""}`.toLowerCase().includes(needle)),
  )
  useApplicationSay(
    Object.keys(application.appliedParameters ?? {}).length || !settings.length
      ? settingsSay(settings)
      : `${counted(settings.length, "setting")} of its own, on top of its source.`,
  )

  const copy = async () => {
    try {
      await copyToClipboard(toYaml(settings))
      setCopied("Copied")
    } catch {
      setCopied("It could not be copied. Try again.")
    }
  }
  const query = new URLSearchParams({ namespace: application.namespace, name: application.name })

  return (
    <div className="grid gap-x-14 gap-y-8 lg:grid-cols-[minmax(0,3fr)_minmax(0,1fr)]">
      <div className="min-w-0">
        {settings.length ? (
          <>
            <div className="flex flex-wrap items-center justify-between gap-x-5 gap-y-2 pb-7">
              <TextTabs
                label="Which settings"
                value={which}
                onValueChange={setWhich}
                options={[
                  { value: "all", label: "All", count: settings.length },
                  { value: "waits", label: "Not applied yet", count: settings.filter((setting) => setting.waits).length },
                ]}
              />
              <SearchField label="Find a setting" hideLabel placeholder="Find a setting" value={find} onChange={setFind} className="w-full sm:w-56" />
            </div>
            <div className="relative max-sm:hidden lg:-ml-2">
              <LineEntry className="h-[5px] w-[calc(38%-12px)] bg-line" />
              <i
                aria-hidden="true"
                className="absolute top-0 left-[calc(38%-20px)] h-7 w-[22.5px] rounded-tr-[20px] border-t-[5px] border-r-[5px] border-line"
              />
            </div>
            <table className="w-full border-separate border-spacing-0 text-left sm:mt-5">
              <caption className="sr-only">Settings of {application.name}</caption>
              <thead>
                <tr className="text-note">
                  <th scope="col" className="w-[38%] pb-2 font-medium text-muted-foreground">
                    Setting
                  </th>
                  <th scope="col" className="pb-2 pl-7 font-medium">
                    {application.name} asks for
                  </th>
                </tr>
              </thead>
              <tbody>
                {shown.map((setting) => (
                  <tr key={setting.key}>
                    <th scope="row" className="relative py-3 pr-6 font-normal break-all text-(--text-secondary)">
                      {setting.key}
                      <Track className="absolute inset-y-0 -right-[2.5px] h-auto w-[5px]" />
                      <Station
                        state={setting.waits ? "warn" : "done"}
                        className="absolute top-1/2 -right-[9px] -translate-y-1/2"
                      />
                    </th>
                    <td className="py-1.5 pl-7">
                      <div className="flex flex-wrap items-center justify-between gap-x-4">
                        <span
                          className={cn(
                            "min-w-0 font-cond font-semibold break-all",
                            setting.asked === undefined
                              ? "text-count text-muted-foreground"
                              : setting.asked.length > 40
                                ? "text-count leading-6"
                                : "text-[32px] leading-10",
                          )}
                        >
                          {setting.asked === undefined ? "no longer set" : setting.asked || "(empty)"}
                        </span>
                        {setting.waits ? (
                          <StatusPill
                            tone="degraded"
                            label={setting.applied === undefined ? "not applied yet" : `applied with ${setting.applied || "nothing"}`}
                            className="whitespace-normal"
                          />
                        ) : null}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {shown.length === 0 ? (
              <Nothing>{needle ? "No setting by that name." : "Everything it asks for has been applied."}</Nothing>
            ) : null}
          </>
        ) : (
          <>
            <LineRule className="mt-1" />
            <Nothing className="pt-5">This application sets nothing of its own.</Nothing>
          </>
        )}
      </div>

      <Section title="Where it comes from" className="border-t-0 pt-0">
        <dl>
          {sourceFacts(application, undefined).map((row) => (
            <div key={row.label} className="border-b border-rule py-2 last:border-b-0">
              <dt className="text-note text-muted-foreground">{row.label}</dt>
              <dd className="min-w-0">
                {row.copy ? (
                  <CopyField value={row.value} label={row.label.toLowerCase()} className="flex max-w-full justify-between" />
                ) : (
                  row.value
                )}
              </dd>
            </div>
          ))}
        </dl>
        <p className="flex flex-wrap gap-x-5 pt-3">
          <Link href={`/dashboard/diff/?${query}`} className={TEXT_LINK}>
            Compare with Git
          </Link>
          {application.templateRef ? (
            <Link href="/dashboard/templates/" className={TEXT_LINK}>
              Templates
            </Link>
          ) : null}
        </p>
        {settings.length ? (
          <div className="pt-6">
            <ConsoleButton className="w-full" onClick={() => void copy()}>
              Copy all as YAML
            </ConsoleButton>
            <p role="status" className="pt-2 text-note text-muted-foreground">
              {copied || "These go on top of the source each time Paprika renders it."}
            </p>
          </div>
        ) : null}
      </Section>
    </div>
  )
}
