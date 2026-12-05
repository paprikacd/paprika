"use client"

import { createContext, useContext, useEffect, type ReactNode } from "react"

export type TileHeightReporter = (widgetId: string, idealHeightPx: number) => void

const AutoTileHeightContext = createContext<TileHeightReporter | null>(null)

export function AutoTileHeightProvider({
  onReport,
  children,
}: {
  onReport: TileHeightReporter | null
  children: ReactNode
}) {
  return (
    <AutoTileHeightContext.Provider value={onReport}>
      {children}
    </AutoTileHeightContext.Provider>
  )
}

/** Reports a widget's computed ideal pixel height up to the surrounding Specimen or DashboardCanvas. */
export function useReportAutoTileHeight(widgetId: string, idealHeightPx: number | undefined) {
  const report = useContext(AutoTileHeightContext)
  useEffect(() => {
    if (!report || idealHeightPx === undefined || !Number.isFinite(idealHeightPx) || idealHeightPx <= 0) return
    report(widgetId, Math.round(idealHeightPx))
  }, [report, widgetId, idealHeightPx])
}
