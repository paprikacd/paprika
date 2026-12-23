"use client"

import { useCallback, useEffect, useState } from "react"

import { LineState } from "@/components/line/line-state"
import { ConsoleButton } from "@/components/ui/console-button"

const reason = (err: unknown, failed: string) => (err instanceof Error ? err.message : failed)

/** One answer a page is made of: the answer, or why there is none, and a way to ask again. */
export function useRead<T>(read: () => Promise<T | undefined>, failed: string) {
  const [value, setValue] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)

  const load = useCallback(
    async (stillWanted: () => boolean = () => true) => {
      try {
        const next = await read()
        if (!stillWanted()) return
        if (next !== undefined) setValue(next)
        setError(null)
      } catch (err) {
        if (stillWanted()) setError(reason(err, failed))
      } finally {
        if (stillWanted()) setLoading(false)
      }
    },
    [failed, read],
  )

  useEffect(() => {
    let wanted = true
    void (async () => load(() => wanted))()
    return () => {
      wanted = false
    }
  }, [load])

  return { value, setValue, error, setError, loading, reload: load }
}

/** What stands in the page's place until its answer is there. */
export function ReadState({
  what,
  loading,
  error,
  onRetry,
}: {
  /** "the agents" */
  what: string
  loading: boolean
  error: string | null
  onRetry: () => void
}) {
  if (loading) return <LineState kind="loading" title={`Reading ${what}`} className="mt-6" />
  return (
    <LineState
      kind="error"
      title={`Paprika could not read ${what}.`}
      className="mt-6"
      action={<ConsoleButton onClick={onRetry}>Try again</ConsoleButton>}
    >
      {error ?? "The control plane sent no answer."}
    </LineState>
  )
}
