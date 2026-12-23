"use client"

import { createPromiseClient } from "@connectrpc/connect"
import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useCallback, useEffect, useState } from "react"

import { SetList } from "@/components/applicationsets/set-list"
import { setsSentence } from "@/components/applicationsets/set-standing"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

const client = createPromiseClient(PaprikaService, createTransport())

export default function ApplicationSetsPage() {
  const [sets, setSets] = useState<ApplicationSet[]>()
  const [loading, setLoading] = useState(true)
  const [failed, setFailed] = useState(false)

  const fetchData = useCallback(async () => {
    setLoading(true)
    setFailed(false)
    try {
      const response = await client.listApplicationSets({})
      setSets(response.applicationsets ?? [])
    } catch (error) {
      setFailed(true)
      console.error(error)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void fetchData()
  }, [fetchData])

  return (
    <div>
      <PageHead
        title="Application sets"
        say={sets && sets.length > 0 ? setsSentence(sets) : undefined}
        line={false}
        actions={
          <>
            <Link
              href="/dashboard/applications/"
              className={consoleButtonClass("quiet")}
            >
              All applications
            </Link>
            <ConsoleButton onClick={() => void fetchData()} disabled={loading}>
              <RefreshCw
                aria-hidden="true"
                strokeWidth={1.75}
                className={cn("size-4", loading && "motion-safe:animate-spin")}
              />
              Refresh
            </ConsoleButton>
          </>
        }
      />

      {failed && sets ? (
        <p role="alert" className="mt-4 text-status-failed-text">
          The sets could not be read again, so this is how they were a while ago.
        </p>
      ) : null}

      <div className="mt-6">
        {sets && sets.length > 0 ? (
          <SetList sets={sets} />
        ) : failed ? (
          <LineState
            kind="error"
            title="The application sets could not be read"
            action={
              <ConsoleButton tone="primary" onClick={() => void fetchData()}>
                Try again
              </ConsoleButton>
            }
          >
            The applications they made keep running.
          </LineState>
        ) : sets ? (
          <LineState kind="empty" title="No application sets yet">
            Add an ApplicationSet to your cluster and it makes applications from
            a template: one for every folder, cluster or entry it finds.
          </LineState>
        ) : (
          <LineState kind="loading" title="Reading application sets" />
        )}
      </div>
    </div>
  )
}
