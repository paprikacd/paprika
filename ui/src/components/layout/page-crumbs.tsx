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

const CrumbsContext = createContext<{
  crumbs: readonly BreadcrumbTrailItem[]
  publish: (crumbs: readonly BreadcrumbTrailItem[]) => void
}>({ crumbs: [], publish: () => {} })

/** The trail sits in the top bar; the page below it knows where it ends. */
export function PageCrumbsProvider({ children }: { children: ReactNode }) {
  const [crumbs, publish] = useState<readonly BreadcrumbTrailItem[]>([])
  const value = useMemo(() => ({ crumbs, publish }), [crumbs])
  return <CrumbsContext.Provider value={value}>{children}</CrumbsContext.Provider>
}

export function usePublishedCrumbs(): readonly BreadcrumbTrailItem[] {
  return useContext(CrumbsContext).crumbs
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
