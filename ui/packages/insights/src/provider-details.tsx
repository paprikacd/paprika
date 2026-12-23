import type { ProviderConfig, UnsupportedProvider } from "./client"
import { GammaButton } from "./gamma/button"
import { Mark } from "./page/controls"
import { Facts, Section } from "./page/page"
import { HostLink } from "./platform/host-bridge"
import type { ProviderConnectionTestReceipt, ProviderQueryProbeReceipt } from "./provider-diagnostics"
import type { Provider } from "./schema"
import { providerTypeLabel, ProviderStateMarker } from "./source-identity"
import "./lazy-style-boundary.css?provider-manager"
import styles from "./provider-manager.module.css"

function reached(provider: Provider, config?: ProviderConfig): string {
  if (provider.transport === "mcp") return "Through Paprika Observe MCP"
  if (provider.source === "observability") return "Shared with Observability MCP"
  return config?.managed ? "Managed here" : "Provisioned by your operator"
}

/** One source in full: what it is, whether it answers, and what can be done with it. */
export function ProviderDetails({
  provider,
  config,
  example,
  busy,
  connection,
  probe,
  removing,
  onExplore,
  onTest,
  onProbe,
  onEdit,
  onRemove,
  onConfirmRemove,
}: {
  provider: Provider
  config?: ProviderConfig
  example: boolean
  busy: string
  connection?: ProviderConnectionTestReceipt
  probe?: ProviderQueryProbeReceipt
  removing: boolean
  onExplore?: (provider: Provider) => void
  onTest: () => void
  onProbe: () => void
  onEdit: (config: ProviderConfig) => void
  onRemove: (ask: boolean) => void
  onConfirmRemove: (config: ProviderConfig) => void
}) {
  const shared = provider.source === "observability"
  return (
    <article aria-label={provider.name} className={styles.columns}>
      <Section title={provider.name} className={styles.named} actions={shared && provider.state ? <ProviderStateMarker state={provider.state} /> : undefined}>
        <Facts
          items={[
            { label: "Kind", value: providerTypeLabel(provider.type) },
            { label: "ID", value: <code>{shared ? (provider.providerRef ?? provider.name) : provider.id}</code> },
            ...(config ? [{ label: "Address", value: <code>{config.url}</code> }] : []),
            { label: "Carries", value: provider.capabilities.join(", ") },
            { label: "Reached", value: reached(provider, config) },
            ...(provider.minStepSeconds ? [{ label: "Finest step", value: `${provider.minStepSeconds} seconds` }] : []),
          ]}
        />
      </Section>
      {example ? null : (
        <Section title="Does it answer?">
          <div className={styles.acts}>
            <GammaButton size="sm" loading={busy === `test:${provider.id}`} disabled={!!busy} onClick={onTest}>{busy === `test:${provider.id}` ? "Testing…" : "Test connection"}</GammaButton>
            <GammaButton size="sm" loading={busy === `probe:${provider.id}`} disabled={!!busy} aria-label={`Run smoke query on ${provider.name}`} onClick={onProbe}>{busy === `probe:${provider.id}` ? "Asking…" : "Test a question"}</GammaButton>
          </div>
          {connection ? (
            <div className={styles.receipt}>
              <Mark kind={connection.ok ? "ok" : "critical"}>{connection.ok ? "Connected" : "Connection failed"}, {connection.durationMs} ms</Mark>
              {connection.message && connection.message !== "Connected" ? <p>{connection.message}</p> : null}
            </div>
          ) : probe ? null : (
            <Mark kind="info">Not tested since you opened this</Mark>
          )}
          {probe ? (
            <div className={styles.receipt}>
              <Mark kind={probe.ok ? "ok" : "critical"}>{probe.summary}, {probe.durationMs} ms</Mark>
              <p>Asked for {probe.kind}: <code>{probe.query}</code></p>
              {probe.error ? <p>{probe.error}</p> : null}
              {probe.previewLines.length ? (
                <ul>
                  {probe.previewLines.map((line, index) => <li key={index}>{line}</li>)}
                </ul>
              ) : null}
            </div>
          ) : null}
        </Section>
      )}
      {example ? null : (
        <Section title="What you can do">
          <div className={styles.acts}>
            {onExplore ? <GammaButton size="sm" disabled={!!busy} aria-label={`Explore ${provider.name}`} onClick={() => onExplore(provider)}>Ask it something</GammaButton> : null}
            {config?.managed ? (
              <>
                <GammaButton size="sm" disabled={!!busy} onClick={() => onEdit(config)}>Edit</GammaButton>
                <GammaButton size="sm" variant="quiet" disabled={!!busy} aria-label={`Remove ${provider.name}`} onClick={() => onRemove(true)}>Remove</GammaButton>
              </>
            ) : null}
          </div>
          {removing && config?.managed ? (
            <div className={styles.confirm}>
              <p>Widgets and tooltip queries using this source will need a new provider.</p>
              <div className={styles.acts}>
                <GammaButton size="sm" variant="danger" disabled={!!busy} onClick={() => onConfirmRemove(config)}>Remove provider</GammaButton>
                <GammaButton size="sm" variant="quiet" disabled={!!busy} onClick={() => onRemove(false)}>Keep it</GammaButton>
              </div>
            </div>
          ) : null}
          {shared ? (
            <p className={styles.quiet}>
              Uses your Observability access and credentials. <HostLink className={styles.link} href="/dashboard/observability/">Manage in Observability</HostLink>
            </p>
          ) : config && !config.managed ? (
            <p className={styles.quiet}>Provisioned by your operator. Update the service configuration to change this source.</p>
          ) : null}
        </Section>
      )}
    </article>
  )
}

/** A shared source that Insights lists but has no way to question. */
export function UnaskableDetails({ item }: { item: UnsupportedProvider }) {
  return (
    <article aria-label={item.name} className={styles.columns}>
      <Section title={item.name} className={styles.named}>
        <Facts items={[{ label: "Kind", value: item.typeLabel ?? providerTypeLabel(item.type) }, { label: "Reached", value: "Through Observability only" }]} />
      </Section>
      <Section title="Insights cannot ask it">
        <p className={styles.quiet}>{item.message}</p>
      </Section>
    </article>
  )
}
