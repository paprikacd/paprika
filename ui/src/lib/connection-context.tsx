"use client"

import { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react"
import type { StreamStatus } from "./resilient-stream"

const MAX_BUFFERED_EVENTS = 50

interface ConnectionState {
  connected: boolean
  online: boolean
  lastRequestSucceeded: boolean | null
  streamStatus: StreamStatus
  lastEventAt: number | null
  lastSequence: bigint
  reportRequestOutcome: (succeeded: boolean) => void
  /** @deprecated Use reportRequestOutcome. */
  setConnected: (succeeded: boolean) => void
  setStreamStatus: (status: StreamStatus) => void
  pushStreamEvent: (rawEventJson: string, sequence?: bigint) => void
  clearStreamEvents: () => void
  /** Authorized live fleet events delivered via ConnectRPC StreamFleetEvents. */
  events: readonly MessageEvent["data"][]
}

const EMPTY_EVENTS: readonly MessageEvent["data"][] = []

const ConnectionContext = createContext<ConnectionState>({
  connected: false,
  online: true,
  lastRequestSucceeded: null,
  streamStatus: "idle",
  lastEventAt: null,
  lastSequence: BigInt(0),
  reportRequestOutcome: () => {},
  setConnected: () => {},
  setStreamStatus: () => {},
  pushStreamEvent: () => {},
  clearStreamEvents: () => {},
  events: EMPTY_EVENTS,
})

export function ConnectionProvider({ children }: { children: React.ReactNode }) {
  const [online, setOnline] = useState(() =>
    typeof navigator === "undefined" ? true : navigator.onLine
  )
  const [lastRequestSucceeded, setLastRequestSucceeded] = useState<boolean | null>(null)
  const [streamStatus, setStreamStatus] = useState<StreamStatus>("idle")
  const [lastEventAt, setLastEventAt] = useState<number | null>(null)
  const [lastSequence, setLastSequence] = useState<bigint>(BigInt(0))
  const [events, setEvents] = useState<readonly MessageEvent["data"][]>(EMPTY_EVENTS)

  useEffect(() => {
    const handleOnline = () => setOnline(true)
    const handleOffline = () => setOnline(false)

    window.addEventListener("online", handleOnline)
    window.addEventListener("offline", handleOffline)
    return () => {
      window.removeEventListener("online", handleOnline)
      window.removeEventListener("offline", handleOffline)
    }
  }, [])

  const reportRequestOutcome = useCallback((succeeded: boolean) => {
    setLastRequestSucceeded(succeeded)
  }, [])

  const pushStreamEvent = useCallback((rawEventJson: string, sequence?: bigint) => {
    setLastEventAt(Date.now())
    if (sequence !== undefined) {
      setLastSequence((prev) => (sequence > prev ? sequence : prev))
    }
    setEvents((prev) => {
      const next = prev.length >= MAX_BUFFERED_EVENTS ? prev.slice(prev.length - MAX_BUFFERED_EVENTS + 1) : [...prev]
      next.push(rawEventJson)
      return next
    })
  }, [])

  const clearStreamEvents = useCallback(() => {
    setEvents(EMPTY_EVENTS)
    setLastEventAt(null)
    setLastSequence(BigInt(0))
  }, [])

  const value = useMemo<ConnectionState>(() => ({
    connected: online && (streamStatus === "live" || lastRequestSucceeded === true),
    online,
    lastRequestSucceeded,
    streamStatus,
    lastEventAt,
    lastSequence,
    reportRequestOutcome,
    setConnected: reportRequestOutcome,
    setStreamStatus,
    pushStreamEvent,
    clearStreamEvents,
    events,
  }), [
    clearStreamEvents,
    events,
    lastEventAt,
    lastRequestSucceeded,
    lastSequence,
    online,
    pushStreamEvent,
    reportRequestOutcome,
    streamStatus,
  ])

  return (
    <ConnectionContext.Provider value={value}>
      {children}
    </ConnectionContext.Provider>
  )
}

export function useConnection() {
  return useContext(ConnectionContext)
}
