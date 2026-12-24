/** Only plain web addresses, and none that carries a password. */
export function safeOperationalLink(raw: string): boolean {
  try {
    const url = new URL(raw)
    return ["https:", "http:"].includes(url.protocol) && !url.username && !url.password
  } catch {
    return false
  }
}
