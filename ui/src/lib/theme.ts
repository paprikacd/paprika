"use client"

import { useEffect, useSyncExternalStore } from "react"

import { DEFAULT_PREFERENCE, SYSTEM_DARK, THEME_KEY, type ThemePreference } from "./theme-script"

type Theme = "light" | "dark"

/** Insights announces its own appearance control with this event too. */
const THEME_EVENT = "paprika-insights-theme-change"

/** For a browser that blocks storage: the choice then lasts until the page is left. */
let unstored: ThemePreference | undefined

function readPreference(): ThemePreference {
  try {
    const value = window.localStorage.getItem(THEME_KEY)
    return value === "light" || value === "dark" || value === "system" ? value : DEFAULT_PREFERENCE
  } catch {
    return unstored ?? DEFAULT_PREFERENCE
  }
}

function resolveTheme(): Theme {
  const preference = readPreference()
  if (preference !== "system") return preference
  return window.matchMedia?.(SYSTEM_DARK).matches ? "dark" : "light"
}

function subscribe(listener: () => void) {
  const media = window.matchMedia?.(SYSTEM_DARK)
  media?.addEventListener("change", listener)
  window.addEventListener("storage", listener)
  window.addEventListener(THEME_EVENT, listener)
  return () => {
    media?.removeEventListener("change", listener)
    window.removeEventListener("storage", listener)
    window.removeEventListener(THEME_EVENT, listener)
  }
}

export function setThemePreference(value: ThemePreference) {
  unstored = value
  try { window.localStorage.setItem(THEME_KEY, value) } catch { /* `unstored` holds it. */ }
  window.dispatchEvent(new Event(THEME_EVENT))
}

export function toggleTheme() {
  setThemePreference(resolveTheme() === "dark" ? "light" : "dark")
}

/** Keeps `data-theme` on <html> in step with the stored choice and the system. */
export function ThemeSync() {
  const theme = useSyncExternalStore<Theme | null>(subscribe, resolveTheme, () => null)
  useEffect(() => {
    if (theme) document.documentElement.dataset.theme = theme
  }, [theme])
  return null
}
