import type { Provider } from "./schema"

/**
 * The sample workspace and the public demo read from built-in sources only, so everything in them is a sample already
 * and views may show their examples at once. One real source makes it a real workspace.
 */
export function isSampleWorkspace(providers: readonly Provider[]): boolean {
  return (
    providers.length > 0 &&
    providers.every((p) => p.id.startsWith("example-") || p.id.startsWith("mock-") || p.type === "mock")
  )
}

/** The built-in sample workspace of this package, as against a host that brings its own mock server. */
export function isBuiltInSample(providers: readonly Provider[]): boolean {
  return providers.length > 0 && providers.every((p) => p.id.startsWith("example-"))
}
