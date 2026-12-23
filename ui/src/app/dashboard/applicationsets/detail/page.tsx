"use client"

import { Code, ConnectError, createPromiseClient } from "@connectrpc/connect"
import { RefreshCw } from "lucide-react"
import Link from "next/link"
import { useSearchParams } from "next/navigation"
import { Suspense, useCallback, useEffect, useState } from "react"

import {
  ApplicationSetRollingSync,
  SetDrawing,
} from "@/components/applicationsets/rolling-sync"
import { appCount, setSentence, standingOf } from "@/components/applicationsets/set-standing"
import { LineState } from "@/components/line/line-state"
import { PageHead, PageLoading } from "@/components/line/page-head"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"
import { StatusPill } from "@/components/ui/status-chip"
import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"
import { cn } from "@/lib/utils"

const client = createPromiseClient(PaprikaService, createTransport())

function ApplicationSetDetail() {
  const searchParams = useSearchParams()
  const namespace = searchParams.get("namespace") ?? ""
  const name = searchParams.get("name") ?? ""
  const named = namespace !== "" && name !== ""

  const [set, setSet] = useState<ApplicationSet | null>(null)
  const [loading, setLoading] = useState(named)
  const [failed, setFailed] = useState(false)

  const fetchData = useCallback(async () => {
    if (!namespace || !name) return
    setLoading(true)
    setFailed(false)
    try {
      const response = await client.getApplicationSet({ namespace, name })
      setSet(response.applicationset ?? null)
    } catch (error) {
      if (error instanceof ConnectError && error.code === Code.NotFound) {
        setSet(null)
        return
      }
      setFailed(true)
      console.error(error)
    } finally {
      setLoading(false)
    }
  }, [namespace, name])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void fetchData()
  }, [fetchData])

  const title = set?.name ?? name
  const standing = set ? standingOf(set) : undefined

  return (
    <div>
      <PageHead
        title={title || "Application set"}
        say={set ? setSentence(set) : undefined}
        line={false}
        crumbs={title ? [{ label: title }] : undefined}
        actions={
          named ? (
            <>
              <Link
                href={`/dashboard/release-trains/?namespace=${encodeURIComponent(set?.namespace ?? namespace)}&owner=${encodeURIComponent(title)}`}
                className={consoleButtonClass("quiet")}
              >
                Review in release train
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
          ) : undefined
        }
      />

      {failed && set ? (
        <p role="alert" className="mt-4 text-status-failed-text">
          The set could not be read again, so this is how it was a while ago.
        </p>
      ) : null}

      <div className="mt-6">
        {set && standing ? (
          <>
            <SetDrawing applicationSet={set} />
            <div className="mt-12 grid gap-x-10 gap-y-8 lg:grid-cols-[minmax(0,5fr)_minmax(0,4fr)]">
              <ApplicationSetRollingSync applicationSet={set} />
              <Section title="This set" aria-label="This set">
                <Facts
                  className="pt-2"
                  items={[
                    {
                      label: "Makes",
                      value: set.applications === 0 ? "Nothing yet" : appCount(set.applications),
                    },
                    { label: "Namespace", value: set.namespace },
                    {
                      label: "State",
                      value: <StatusPill tone={standing.tone} label={standing.words} />,
                    },
                  ]}
                />
                <p className="pt-4">
                  <Link href="/dashboard/applicationsets/">All application sets</Link>
                </p>
              </Section>
            </div>
          </>
        ) : loading ? (
          <LineState kind="loading" title="Reading the application set" />
        ) : failed ? (
          <LineState
            kind="error"
            title="The application set could not be read"
            action={
              <ConsoleButton tone="primary" onClick={() => void fetchData()}>
                Try again
              </ConsoleButton>
            }
          >
            The applications it made keep running.
          </LineState>
        ) : (
          <LineState
            kind="empty"
            title={named ? "There is no such set" : "No set was picked"}
            action={
              <Link href="/dashboard/applicationsets/" className={consoleButtonClass()}>
                All application sets
              </Link>
            }
          />
        )}
      </div>
    </div>
  )
}

export default function ApplicationSetDetailPage() {
  return (
    <Suspense
      fallback={<PageLoading title="Application set">Reading the application set</PageLoading>}
    >
      <ApplicationSetDetail />
    </Suspense>
  )
}
