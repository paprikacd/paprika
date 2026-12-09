// Repository scripts outside ui/ (hack/*, demo/*) reach the Insights package only through its public
// @paprika/insights-ui/testing entry, as ui/e2e does.
//
// A bare specifier resolves from the importing file's folder up, and only ui/ has node_modules/@paprika/insights-ui
// (the npm workspace symlink to ui/packages/insights), so the entry is resolved from ui/. require.resolve follows the
// package's "exports" and the symlink to the real path under ui/packages/insights, where Node strips TypeScript types
// (it refuses to inside node_modules). Needs `npm ci` in ui/.
import { createRequire } from "node:module"
import { join } from "node:path"
import { pathToFileURL } from "node:url"

// import.meta.dirname, not import.meta.url: the package's contract tests load demo/insights-gallery through Vitest,
// whose browser-like environment gives modules an http:// import.meta.url.
const fromUI = createRequire(join(import.meta.dirname, "../ui/package.json"))

export default await import(pathToFileURL(fromUI.resolve("@paprika/insights-ui/testing")).href)
