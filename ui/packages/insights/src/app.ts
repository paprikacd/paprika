// The workspace alone, for a host's dynamic import: its default export is InsightsApp. Loading the root entry instead
// would bring the export table of the whole public API into the host's first view.
export { default, type InsightsAppProps } from "./insights-app"
