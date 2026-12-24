"use client"

import { useEffect } from "react"

import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton } from "@/components/ui/console-button"

/**
 * The console's failure surface.
 *
 * A component that throws must not take the page with it: the operator keeps
 * the menu and the top bar, and the page says plainly what failed and offers
 * the one action that can help, which is rendering again.
 */
function isChunkLoadError(error: Error): boolean {
  const text = `${error.name} ${error.message}`
  return /ChunkLoadError|Failed to load chunk|Loading chunk/i.test(text)
}

export default function DashboardError({
  error,
  reset,
}: {
  error: Error & { digest?: string }
  reset: () => void
}) {
  useEffect(() => {
    console.error(error)
  }, [error])

  const staleChunk = isChunkLoadError(error)

  return (
    <>
      <PageHead
        title={staleChunk ? "Paprika was updated" : "This page did not open"}
        line={false}
      />
      <LineState
        kind="error"
        className="mt-6"
        title={
          staleChunk
            ? "A newer version of the console was deployed while this tab was open."
            : error.message || "The view raised an error."
        }
        action={
          <ConsoleButton
            tone="primary"
            onClick={() => (staleChunk ? window.location.reload() : reset())}
          >
            {staleChunk ? "Reload page" : "Render again"}
          </ConsoleButton>
        }
      >
        {staleChunk
          ? "Reload this page to fetch the latest view bundle."
          : "The rest of Paprika keeps working. Rendering again usually clears it."}
      </LineState>
    </>
  )
}
