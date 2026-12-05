"use client";

import { useCallback, useSyncExternalStore } from "react";
import { Monitor, Moon, Sun } from "lucide-react";
import { GammaButton } from "./gamma/button";
import { GammaSelect } from "./gamma/select";
import { bridgeDemoHome, useHostBridge, type InsightsHostBridge } from "./platform/host-bridge";

export type InsightsTheme = "system" | "light" | "dark";
export const INSIGHTS_THEME_KEY = "paprika-insights-theme";
const themeEvent = "paprika-insights-theme-change";
/** A public demo build is the landing site's copy of the console: its host bridge names the page a visitor goes back to. */
export const isPublicDemo = (bridge?: InsightsHostBridge) => bridgeDemoHome(bridge) !== "";
/**
 * What a browser with no stored choice gets. The product follows the system. The public demo opens dark, as the
 * site around it is; a visitor's own choice, "system" included, is stored and wins from then on.
 */
const defaultTheme = (demo: boolean): InsightsTheme => (demo ? "dark" : "system");
let unavailableStoragePreference: InsightsTheme | undefined;

function storedTheme(demo: boolean): InsightsTheme {
  try {
    const value = window.localStorage.getItem(INSIGHTS_THEME_KEY);
    return value === "light" || value === "dark" || value === "system" ? value : defaultTheme(demo);
  } catch {
    return unavailableStoragePreference ?? defaultTheme(demo);
  }
}
function subscribeTheme(listener: () => void) {
  window.addEventListener("storage", listener);
  window.addEventListener(themeEvent, listener);
  return () => {
    window.removeEventListener("storage", listener);
    window.removeEventListener(themeEvent, listener);
  };
}
function setTheme(value: InsightsTheme) {
  unavailableStoragePreference = value;
  try { window.localStorage.setItem(INSIGHTS_THEME_KEY, value); } catch { /* A session preference still works when storage is blocked. */ }
  window.dispatchEvent(new Event(themeEvent));
}
function subscribeSystem(listener: () => void) {
  const media = window.matchMedia?.("(prefers-color-scheme: dark)");
  media?.addEventListener("change", listener);
  return () => media?.removeEventListener("change", listener);
}
const systemDark = () => window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
const serverDark = () => false;

/** Appearance is a browser preference, never part of a saved dashboard. */
export function useInsightsTheme() {
  const demo = isPublicDemo(useHostBridge());
  const stored = useCallback(() => storedTheme(demo), [demo]);
  const server = useCallback(() => defaultTheme(demo), [demo]);
  const theme = useSyncExternalStore(subscribeTheme, stored, server);
  const dark = useSyncExternalStore(subscribeSystem, systemDark, serverDark);
  return { theme, resolvedTheme: theme === "system" ? (dark ? "dark" : "light") : theme, setTheme };
}

export function InsightsThemeControl({ value, onChange, className }: { value: InsightsTheme; onChange: (theme: InsightsTheme) => void; className?: string }) {
  return <GammaSelect aria-label="Dashboard appearance" title={`Dashboard appearance: ${value}`} className={className} size="sm" value={value}
    onValueChange={(next) => onChange(next as InsightsTheme)} options={[
      { value: "light", label: "Light", icon: <Sun size={14} aria-hidden="true" /> },
      { value: "dark", label: "Dark", icon: <Moon size={14} aria-hidden="true" /> },
      { value: "system", label: "System", icon: <Monitor size={14} aria-hidden="true" /> },
    ]} />;
}

/** One click between light and dark, for a place where the three-way choice is more than a visitor needs. */
export function InsightsThemeToggle({ className }: { className?: string }) {
  const { resolvedTheme, setTheme } = useInsightsTheme();
  const next = resolvedTheme === "dark" ? "light" : "dark";
  return <GammaButton iconOnly size="sm" variant="quiet" className={className} data-theme-toggle="" aria-label={`Switch to ${next} appearance`} title={`Switch to ${next} appearance`}
    onClick={() => setTheme(next)}>{resolvedTheme === "dark" ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}</GammaButton>;
}
