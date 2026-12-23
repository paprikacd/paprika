const LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "[::1]", "::1"])

export function isLoopback(url: URL): boolean {
  return LOOPBACK_HOSTS.has(url.hostname)
}

/**
 * Where an approval sends the browser back to. A loopback address is the
 * computer the browser is on; anything else is named by its host.
 */
export function returnAddress(raw: string): { local: boolean; host: string } {
  try {
    const url = new URL(raw)
    return { local: isLoopback(url), host: url.host || raw }
  } catch {
    return { local: false, host: raw }
  }
}
