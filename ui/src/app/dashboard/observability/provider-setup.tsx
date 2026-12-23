"use client"

import { useQuery } from "@tanstack/react-query"
import { useState, type ReactNode } from "react"

import type { ObservabilityClient } from "@/app/dashboard/observability/observability-view"
import { Section } from "@/components/line/section"
import { Checkbox } from "@/components/ui/checkbox"
import { ConsoleButton } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import {
  DataState,
  type ProviderTypeDetail,
  type ProviderTypeField,
  type ValidateObservabilityProviderResponse,
} from "@/gen/paprika/v1/api_pb"
import { copyToClipboard } from "@/lib/clipboard"
import type { StatusTone } from "@/lib/status-tone"

/**
 * Adds one source. The steps, the settings and the words for the credential
 * all come from the gateway. Checking the settings is optional, and nothing is
 * made until the reader creates it.
 */

const inputClass =
  "min-h-9 w-full min-w-0 rounded-[4px] border border-rule-strong bg-card px-[11px] py-1.5 font-mono text-note text-foreground placeholder:text-muted-foreground pointer-coarse:min-h-11"

export function ProviderSetup({
  client,
  type,
  onCreated,
}: {
  client: ObservabilityClient
  type: string
  onCreated: () => void
}) {
  const detail = useQuery({
    queryKey: ["console", "observability-provider-type", type],
    queryFn: async ({ signal }) =>
      client.getObservabilityProviderType({ type }, { signal }),
    staleTime: 300_000,
  })

  return detail.isPending ? (
    <p role="status" aria-live="polite" className="py-6 text-muted-foreground">Reading how to set it up</p>
  ) : detail.isError ? (
    <p role="alert" className="py-6 text-(--text-secondary)">How to set this up could not be read.</p>
  ) : detail.data && detail.data.state !== DataState.OK ? (
    <p role="status" className="py-6 text-(--text-secondary)">
      {detail.data.unavailableReason || "This kind of source is not available on this server."}
    </p>
  ) : detail.data?.typeDetail ? (
    <WizardBody
      client={client}
      detail={detail.data.typeDetail}
      onCreated={onCreated}
    />
  ) : null
}

function WizardBody({
  client,
  detail,
  onCreated,
}: {
  client: ObservabilityClient
  detail: ProviderTypeDetail
  onCreated: () => void
}) {
  const [values, setValues] = useState<Record<string, string | boolean>>({})
  const [credential, setCredential] = useState("")
  const [name, setName] = useState(detail.type)
  const [namespace, setNamespace] = useState("observability")
  const [testing, setTesting] = useState(false)
  const [verdict, setVerdict] =
    useState<ValidateObservabilityProviderResponse | null>(null)
  const [creating, setCreating] = useState(false)
  const [created, setCreated] = useState(false)
  const [actionError, setActionError] = useState("")

  const needsCredential = !!detail.credential && detail.credential.kind !== "none"

  function setValue(key: string, value: string | boolean) {
    setValues((current) => ({ ...current, [key]: value }))
  }

  function configObject(): Record<string, unknown> {
    const config: Record<string, unknown> = {}
    for (const field of detail.configFields) {
      const value = values[field.key]
      if (field.input === "boolean") {
        config[field.key] = value === true
        continue
      }
      const text = typeof value === "string" ? value.trim() : ""
      if (!text) continue
      if (field.input === "integer") {
        // Numeric knobs (the mock backend's payload shaping) submit as
        // JSON numbers so server-side integer validation applies; a
        // non-integer value is left out so the connector default stands.
        const n = Number(text)
        if (Number.isInteger(n)) config[field.key] = n
        continue
      }
      config[field.key] = field.key === "headers" ? parseHeaders(text) : text
    }
    return config
  }

  function missingRequired(): ProviderTypeField[] {
    return detail.configFields.filter((field) => {
      if (!field.required || field.input === "boolean") return false
      const value = values[field.key]
      return !(typeof value === "string" && value.trim())
    })
  }

  async function handleTest() {
    setActionError("")
    setVerdict(null)
    setTesting(true)
    try {
      setVerdict(
        await client.validateObservabilityProvider({
          type: detail.type,
          configJson: new TextEncoder().encode(JSON.stringify(configObject())),
        }),
      )
    } catch (err) {
      setActionError(errorMessage(err))
    } finally {
      setTesting(false)
    }
  }

  async function handleCreate() {
    const missing = missingRequired()
    if (missing.length > 0) {
      setActionError(
        `Fill in every required field: ${missing
          .map((field) => field.label)
          .join(", ")}.`,
      )
      return
    }
    setActionError("")
    setCreating(true)
    try {
      await client.createObservabilityProvider({
        name,
        namespace,
        type: detail.type,
        configJson: new TextEncoder().encode(JSON.stringify(configObject())),
        credentialSecretName:
          needsCredential && credential ? `${name}-credentials` : "",
        credentialDocument: needsCredential ? credential : "",
      })
      setCreated(true)
    } catch (err) {
      setActionError(errorMessage(err))
    } finally {
      setCreating(false)
    }
  }

  return <form className="pt-3" onSubmit={(event) => {
    event.preventDefault()
    void handleCreate()
  }}>
    <h2 className="font-cond text-[38px] leading-[42px] font-semibold tracking-[-0.5px]">{detail.displayName}</h2>
    <p className="max-w-[80ch] text-name leading-[22px] text-(--text-secondary)">{detail.summary}</p>
    <p className="pt-1 text-note text-muted-foreground">{detail.vendor}, {detail.category}. <span>{credentialKindLabel(detail.credential?.kind)}</span></p>

    <div className="mt-6 grid gap-10 lg:grid-cols-2">
      {/* The steps are written by the gateway. */}
      {detail.steps.length > 0 && <Section title="What to do first">
        <ol className="space-y-5 pt-1">{detail.steps.map((step, index) => <li key={`${index}-${step.title}`}>
          <p className="font-cond text-count leading-6 font-semibold">{index + 1}. {step.title}</p>
          <p className="text-(--text-secondary)">{step.body}</p>
          {step.code ? <CodeBlock code={step.code}/> : null}
        </li>)}</ol>
      </Section>}
      <Section title="Its settings">
        <div className="grid gap-[18px] pt-1">
          {detail.configFields.map((field) => <ConfigField key={field.key} field={field} value={values[field.key]} onChange={(value) => setValue(field.key, value)}/>)}
          <Field id="provider-name" label="Provider name" required help="The name Paprika keeps it under.">
            <input id="provider-name" type="text" value={name} onChange={(event) => setName(event.target.value)} className={inputClass} autoComplete="off" spellCheck={false}/>
          </Field>
          <Field id="provider-namespace" label="Namespace" required help="Where the source and its Secret are kept.">
            <input id="provider-namespace" type="text" value={namespace} onChange={(event) => setNamespace(event.target.value)} className={inputClass} autoComplete="off" spellCheck={false}/>
          </Field>
          {needsCredential ? <Field id="provider-credential" label="Credential document" help={detail.credential?.help}>
            <textarea id="provider-credential" rows={5} value={credential} onChange={(event) => setCredential(event.target.value)} className={inputClass} autoComplete="off" spellCheck={false}/>
            <p className="text-note text-muted-foreground">It is sent to the server once and never shown again.</p>
          </Field> : null}
        </div>

        {/* This checks the settings only. Reaching the source needs an approved provider. */}
        <div className="flex flex-wrap items-center gap-2.5 pt-6">
          <ConsoleButton type="submit" tone="primary" disabled={testing || creating || created}>{creating ? "Adding it" : "Create provider"}</ConsoleButton>
          <ConsoleButton onClick={() => void handleTest()} disabled={testing || creating || created}>{testing ? "Checking" : "Validate configuration"}</ConsoleButton>
        </div>
        {testing ? <p role="status" className="pt-3 text-muted-foreground">Checking the settings</p> : null}
        {verdict && !testing ? <div role="status" className="pt-3">
          {verdict.state !== DataState.OK
            ? <p className="text-(--text-secondary)">{verdict.unavailableReason || "The gateway could not check these settings."}</p>
            : <>
              <StatusPill tone={connectorStateTone(verdict.connectorState)} label={verdict.connectorState || "Unknown"}/>
              {verdict.reason ? <p className="text-(--text-secondary)">{verdict.reason}</p> : null}
            </>}
        </div> : null}
        {actionError ? <p role="alert" className="pt-3 text-status-failed-text">{actionError}</p> : null}
        {created ? <div role="status" className="mt-4 border-t border-rule pt-3">
          <p className="font-cond text-board leading-7 font-semibold">Provider created</p>
          <p className="font-mono text-note text-muted-foreground">{namespace}/{name}</p>
          <ConsoleButton className="mt-3" onClick={onCreated}>View providers</ConsoleButton>
        </div> : null}
      </Section>
    </div>
  </form>
}

function ConfigField({ field, value, onChange }: {
  field: ProviderTypeField
  value: string | boolean | undefined
  onChange: (value: string | boolean) => void
}) {
  const id = `provider-field-${field.key}`
  if (field.input === "boolean") {
    return <div>
      <div className="flex items-center gap-2.5">
        <Checkbox id={id} checked={value === true} onCheckedChange={(checked) => onChange(checked === true)}/>
        <label htmlFor={id} className="font-medium">{field.label}</label>
      </div>
      {field.help ? <p className="pt-1 text-note text-muted-foreground">{field.help}</p> : null}
    </div>
  }
  const shared = {
    id, value: typeof value === "string" ? value : "", placeholder: field.placeholder || undefined, "aria-required": field.required || undefined,
    autoComplete: "off", spellCheck: false, className: inputClass,
    onChange: (event: { target: { value: string } }) => onChange(event.target.value),
  }
  return <Field id={id} label={field.label} required={field.required} help={field.help}>
    {field.input === "text" ? <textarea rows={4} {...shared}/>
      : field.input === "integer" ? <input type="number" step={1} {...shared}/>
      : <input type={field.secret ? "password" : "text"} {...shared}/>}
  </Field>
}

function Field({ id, label, required = false, help, children }: { id: string; label: string; required?: boolean; help?: string; children: ReactNode }) {
  return <div className="grid gap-1.5">
    <p className="flex items-baseline gap-2 text-note"><label htmlFor={id} className="font-medium">{label}</label>{required ? <span className="text-muted-foreground">needed</span> : null}</p>
    {children}
    {help ? <p className="text-note text-muted-foreground">{help}</p> : null}
  </div>
}

function CodeBlock({ code }: { code: string }) {
  const [copied, setCopied] = useState(false)

  async function handleCopy() {
    try {
      await copyToClipboard(code)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      // Clipboard unavailable; the snippet is still on screen.
    }
  }

  return <div className="relative mt-2">
    <pre tabIndex={0} className="overflow-x-auto bg-inset py-3 pr-20 pl-3.5 font-mono text-meta leading-[19px] whitespace-pre">{code}</pre>
    <ConsoleButton className="absolute top-1.5 right-1.5 h-[30px] px-2.5" onClick={() => void handleCopy()}>{copied ? "Copied" : "Copy"}</ConsoleButton>
  </div>
}

function credentialKindLabel(kind: string | undefined): string {
  switch (kind) {
    case "aws-keys":
      return "AWS access keys"
    case "gcp-service-account":
      return "Google service account"
    case "none":
      return "No credentials"
    default:
      return kind ? kind : "Unknown"
  }
}

/**
 * Probe verdicts arrive in the connector's own vocabulary, so the mapping is
 * an explicit switch: a state word the console has never seen lands on
 * `unknown`, never on a guessed tone.
 */
function connectorStateTone(state: string): StatusTone {
  switch (state) {
    case "OK":
      return "healthy"
    case "Forbidden":
      return "degraded"
    case "NotConfigured":
    case "NotAvailable":
      return "pending"
    case "Error":
      return "failed"
    default:
      return "unknown"
  }
}

function parseHeaders(text: string): Record<string, string> {
  const headers: Record<string, string> = {}
  for (const line of text.split("\n")) {
    const trimmed = line.trim()
    if (!trimmed) continue
    const at = trimmed.indexOf(":")
    if (at === -1) continue
    const name = trimmed.slice(0, at).trim()
    const value = trimmed.slice(at + 1).trim()
    if (name) headers[name] = value
  }
  return headers
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err)
}
