import type { WidgetOptions } from "./schema";
import { contrastRatio } from "./chart-kit/contrast";

export { contrastRatio } from "./chart-kit/contrast";

export const DEFAULT_WIDGET_TEXT = "#27332e";
export const DEFAULT_WIDGET_BACKGROUND = "#ffffff";

export function readableTextColor(background: string) {
  // White first, then Gamma ink, whichever reaches WCAG AA (4.5:1).
  if (contrastRatio("#ffffff", background) >= 4.5) return "#ffffff";
  if (contrastRatio(DEFAULT_WIDGET_TEXT, background) >= 4.5) return DEFAULT_WIDGET_TEXT;
  // Mid-tone backgrounds can fail with both; white failed, so black passes (one of the two always reaches 4.5:1).
  return "#000000";
}

/** Keep explicit imported choices; adapt only the default foreground. */
export function widgetTextColor(options?: WidgetOptions) {
  return (
    options?.textColor ??
    (options?.background ? readableTextColor(options.background) : undefined)
  );
}
