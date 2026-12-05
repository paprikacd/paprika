// The trace waterfall alone, for host pages outside the workspace (the console's Compute pod detail). It brings the
// waterfall, its fetcher context and its stylesheet, not the workspace, so a page can import it statically.
export { TraceFetcherProvider, TraceWaterfall, type Span, type TraceColorMode } from "./trace-waterfall"
export type { FetchTrace } from "./trace-fetcher"
