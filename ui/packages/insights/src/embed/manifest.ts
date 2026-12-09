// The embed's identity, from paprika-charts' manifest.ts. The version is the package's, read from package.json when
// the bundle is built, so the bundle, its data-mfe-version attribute and the packed tarball always agree.
import { version } from "../../package.json"

export interface InsightsMFEManifest {
  readonly name: string
  readonly version: string
  readonly sourceRepository: string
  readonly sourcePath: string
  readonly customElementTag: string
  readonly exposes: Readonly<Record<string, string>>
  readonly sharedDependencies: readonly string[]
  readonly hostContracts: readonly string[]
}

export const INSIGHTS_MFE_MANIFEST: InsightsMFEManifest = {
  name: "@paprika/insights-ui",
  version,
  sourceRepository: "https://github.com/paprikacd/paprika",
  sourcePath: "ui/packages/insights",
  customElementTag: "paprika-insights",
  exposes: {
    "./embed": "./src/embed/index.ts",
    "./mock": "./src/mock/index.ts",
    "./core": "./src/core.ts",
  },
  // The embed bundle carries its own React; a host's React is never shared with it.
  sharedDependencies: [],
  hostContracts: ["InsightsClient", "InsightsHostBridge", "InsightsEmbedProps"],
} as const
