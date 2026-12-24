// Not a client module: the root layout renders the script on the server.

export type ThemePreference = "system" | "light" | "dark"

/** Shared with Insights: see ui/packages/insights/src/insights-theme.tsx. */
export const THEME_KEY = "paprika-insights-theme"
export const SYSTEM_DARK = "(prefers-color-scheme: dark)"

/** The public demo opens dark, as the site around it is. */
export const DEFAULT_PREFERENCE: ThemePreference = process.env.NEXT_PUBLIC_PAPRIKA_DEMO_HOME
  ? "dark"
  : "system"

/**
 * Sets `data-theme` on <html> before the first paint. It runs inline, ahead of
 * every module, so it repeats what theme.ts does in as few words as it can.
 */
export const themeScript = `(function(){var t;try{t=localStorage.getItem(${JSON.stringify(THEME_KEY)})}catch(e){}
if(t!=="light"&&t!=="dark"&&t!=="system")t=${JSON.stringify(DEFAULT_PREFERENCE)};
if(t==="system")t=window.matchMedia&&matchMedia(${JSON.stringify(SYSTEM_DARK)}).matches?"dark":"light";
document.documentElement.dataset.theme=t})()`
