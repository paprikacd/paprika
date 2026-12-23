"use client"

import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react"

import type { BreadcrumbTrailItem } from "@/components/ui/breadcrumb-trail"

/** Short facts beside the menu's stops, such as "2 firing", by the stop's address. */
export type StopNotes = Readonly<Record<string, string>>

const NO_NOTES: StopNotes = {}

const CrumbsContext = createContext<{
  crumbs: readonly BreadcrumbTrailItem[]
  publish: (crumbs: readonly BreadcrumbTrailItem[]) => void
  notes: StopNotes
  publishNotes: (notes: StopNotes) => void
}>({ crumbs: [], publish: () => {}, notes: NO_NOTES, publishNotes: () => {} })

/** The trail sits in the top bar and the stops in the menu; the page below them knows what they should say. */
export function PageCrumbsProvider({ children }: { children: ReactNode }) {
  const [crumbs, publish] = useState<readonly BreadcrumbTrailItem[]>([])
  const [notes, publishNotes] = useState<StopNotes>(NO_NOTES)
  const value = useMemo(() => ({ crumbs, publish, notes, publishNotes }), [crumbs, notes])
  return <CrumbsContext.Provider value={value}>{children}</CrumbsContext.Provider>
}

export function usePublishedCrumbs(): readonly BreadcrumbTrailItem[] {
  return useContext(CrumbsContext).crumbs
}

export function usePublishedStopNotes(): StopNotes {
  return useContext(CrumbsContext).notes
}

export function usePageCrumbs(crumbs: readonly BreadcrumbTrailItem[]) {
  const { publish } = useContext(CrumbsContext)
  // Callers build the list while rendering, so compare what it says.
  const key = JSON.stringify(crumbs)
  useEffect(() => {
    publish(JSON.parse(key) as BreadcrumbTrailItem[])
    return () => publish([])
  }, [key, publish])
}

/** What the page knows about the stops beside it. Taken back when the page goes. */
export function useStopNotes(notes: StopNotes) {
  const { publishNotes } = useContext(CrumbsContext)
  const key = JSON.stringify(notes)
  useEffect(() => {
    publishNotes(JSON.parse(key) as StopNotes)
    return () => publishNotes(NO_NOTES)
  }, [key, publishNotes])
}
