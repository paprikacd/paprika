"use client"

import { createPromiseClient, type PromiseClient } from "@connectrpc/connect"
import { useEffect, useMemo, useState } from "react"

import { PaprikaService } from "@/gen/paprika/v1/api_connect"
import {
  GetIncidentReplayRequest,
  ReplayMode,
  type EvaluatedReplayRecord,
  type GetIncidentReplayResponse,
} from "@/gen/paprika/v1/api_pb"
import { createTransport } from "@/lib/transport"

export type IncidentReplayClient = Pick<
  PromiseClient<typeof PaprikaService>,
  "getIncidentReplay"
>

export interface IncidentReplayProps {
  namespace: string
  application: string
  project?: string
  initialCaseId?: string
  client?: IncidentReplayClient
}

/** How long one step stays on screen when it plays. */
const STEP_MS = 1200

/** Steps for each STEP_MS. */
export type ReplayPace = "1" | "2" | "4"

/** A saved stretch of time, where you are in it, and what was known there. */
export function useReplay({
  namespace,
  application,
  project = "default",
  initialCaseId = "",
  client,
}: IncidentReplayProps) {
  const resolved = useMemo(
    () => client ?? createPromiseClient(PaprikaService, createTransport()),
    [client]
  )

  const [mode, setMode] = useState<ReplayMode>(ReplayMode.KNOWN_THEN)
  const [playheadMs, setPlayheadMs] = useState<bigint>(BigInt(0))
  // It never starts by itself.
  const [isPlaying, setIsPlaying] = useState<boolean>(false)
  const [pace, setPace] = useState<ReplayPace>("1")
  const [data, setData] = useState<GetIncidentReplayResponse | null>(null)
  const [selectedRecordId, setSelectedRecordId] = useState<string>("")
  const [loading, setLoading] = useState<boolean>(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    async function load() {
      try {
        const res = await resolved.getIncidentReplay(
          new GetIncidentReplayRequest({
            namespace,
            application,
            project,
            caseId: initialCaseId,
            mode,
            playheadUnixMs: playheadMs,
          })
        )
        if (cancelled) return
        setData(res)
        if (playheadMs === BigInt(0) && res.playheadUnixMs > BigInt(0)) {
          setPlayheadMs(res.playheadUnixMs)
        }
        setSelectedRecordId((prev) =>
          prev && res.visibleRecords.some((r) => r.record?.recordId === prev)
            ? prev
            : res.selectedRecordId || res.visibleRecords[0]?.record?.recordId || ""
        )
        setError(null)
      } catch (err) {
        if (!cancelled) {
          setError(
            err instanceof Error ? err.message : "The replay could not be read."
          )
        }
      } finally {
        if (!cancelled) setLoading(false)
      }
    }
    void load()
    return () => {
      cancelled = true
    }
  }, [resolved, namespace, application, project, initialCaseId, mode, playheadMs])

  const seekPoints = useMemo(
    () => (data?.seekTimestampsUnixMs ?? []).map((t) => BigInt(t)),
    [data]
  )
  const currentSeekIdx = useMemo(() => {
    if (seekPoints.length === 0) return 0
    const activeMs = playheadMs > BigInt(0) ? playheadMs : data?.playheadUnixMs ?? BigInt(0)
    let best = 0
    for (let i = 0; i < seekPoints.length; i++) {
      if (seekPoints[i] <= activeMs) best = i
    }
    return best
  }, [seekPoints, playheadMs, data])

  // Playing goes from one recorded moment to the next. Nothing is filled in between.
  useEffect(() => {
    if (!isPlaying || seekPoints.length <= 1) return
    const timer = window.setInterval(() => {
      setPlayheadMs((cur) => {
        const idx = seekPoints.findIndex((t) => t > cur)
        if (idx === -1) {
          setIsPlaying(false)
          return cur
        }
        return seekPoints[idx]
      })
    }, STEP_MS / Number(pace))
    return () => window.clearInterval(timer)
  }, [isPlaying, seekPoints, pace])

  const stepPrev = () => {
    setIsPlaying(false)
    if (currentSeekIdx > 0) {
      setPlayheadMs(seekPoints[currentSeekIdx - 1])
    }
  }

  const stepNext = () => {
    setIsPlaying(false)
    if (currentSeekIdx < seekPoints.length - 1) {
      setPlayheadMs(seekPoints[currentSeekIdx + 1])
    }
  }

  const visibleRecords: EvaluatedReplayRecord[] = data?.visibleRecords ?? []
  const selectedEv =
    visibleRecords.find((r) => r.record?.recordId === selectedRecordId) ??
    visibleRecords[visibleRecords.length - 1]
  const selectedRec = selectedEv?.record

  const activePlayhead =
    playheadMs > BigInt(0) ? playheadMs : data?.playheadUnixMs ?? BigInt(0)

  /** Moves to one of the recorded moments. */
  const seek = (index: number) => {
    setIsPlaying(false)
    if (seekPoints[index] !== undefined) setPlayheadMs(seekPoints[index])
  }

  const chooseMode = (next: ReplayMode) => {
    setIsPlaying(false)
    setMode(next)
  }

  return {
    mode,
    chooseMode,
    data,
    loading,
    error,
    isPlaying,
    setIsPlaying,
    pace,
    setPace,
    seekPoints,
    currentSeekIdx,
    seek,
    stepPrev,
    stepNext,
    visibleRecords,
    selectedEv,
    selectedRec,
    setSelectedRecordId,
    activePlayhead,
  }
}

export type ReplayState = ReturnType<typeof useReplay>
