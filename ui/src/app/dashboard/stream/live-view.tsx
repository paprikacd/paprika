"use client"

import { useRef, type ReactNode } from "react"

import { useLineEntry } from "@/components/line/line-link"
import { LineState } from "@/components/line/line-state"
import { ConsoleButton } from "@/components/ui/console-button"
import type { StreamFeedState } from "./use-stream-feed"
import type { RecordActions } from "./record-details"
import { VirtualStreamRecordList } from "./virtual-stream-list"

/**
 * The line turns down into the page and every signal is a stop on it, newest
 * first. What needs a person sits beside it.
 */
export function LiveView({
  feed,
  showCluster,
  filtered,
  listKey,
  jumpToken,
  onReset,
  aside,
  ...actions
}: {
  feed: StreamFeedState
  showCluster: boolean
  filtered: boolean
  listKey: string
  jumpToken: number
  onReset: () => void
  aside: ReactNode
} & Required<RecordActions>) {
  const { recordsWindow: list, transportStats: transport } = feed
  const live = feed.status === "live" && !feed.paused

  return (
    <div className="grid grid-cols-1 items-start gap-x-10 gap-y-8 pt-2 xl:grid-cols-[minmax(0,1fr)_340px]">
      <section aria-label="The stream" className="min-w-0">
        {list.totalMatched === 0 ? (
          <NoSignals feed={feed} filtered={filtered} onReset={onReset} />
        ) : (
          <>
            <TurnDown />
            <VirtualStreamRecordList
              totalMatched={list.totalMatched}
              totalBuffered={list.totalBuffered}
              windowStart={list.windowStart}
              records={list.items}
              showClusterBadge={showCluster}
              resetKey={listKey}
              jumpToken={jumpToken}
              live={live}
              workerActive={transport.workerActive}
              gzipActive={transport.gzipActive}
              encodedBytes={transport.encodedBytes}
              decodedBytes={transport.decodedBytes}
              onRequestViewport={feed.requestViewport}
              {...actions}
            />
          </>
        )}
      </section>
      <div className="flex min-w-0 flex-col gap-8">{aside}</div>
    </div>
  )
}

/** The bend from the menu into the first stop. */
function TurnDown() {
  const entry = useRef<HTMLSpanElement>(null)
  useLineEntry(entry)
  return (
    <div aria-hidden="true" className="relative h-5 lg:-ml-2 lg:h-7">
      <span ref={entry} data-line-entry className="absolute top-0 left-0 hidden h-[5px] w-1.5 bg-line lg:block" />
      <svg width="26" height="28" className="absolute top-0 left-0 hidden fill-none stroke-line lg:block" strokeWidth={5}><path d="M5 2.5H7.5Q21.5 2.5 21.5 16.5V28" /></svg>
      <span className="absolute inset-y-0 left-[11px] w-[5px] bg-line lg:hidden" />
    </div>
  )
}

function NoSignals({ feed, filtered, onReset }: { feed: StreamFeedState; filtered: boolean; onReset: () => void }) {
  if (filtered && feed.recordsWindow.totalBuffered > 0) {
    return (
      <LineState kind="empty" title="Nothing matches" action={<ConsoleButton onClick={onReset}>Show everything</ConsoleButton>}>
        None of the {feed.recordsWindow.totalBuffered.toLocaleString()} signals kept here match what you filter for.
      </LineState>
    )
  }
  return <NotHeard feed={feed} action={filtered ? <ConsoleButton onClick={onReset}>Show everything</ConsoleButton> : undefined} />
}

/** The page while the server has said nothing yet, or cannot be reached. */
export function NotHeard({ feed, action }: { feed: StreamFeedState; action?: ReactNode }) {
  if (feed.status === "failed" || feed.status === "unsupported") {
    return (
      <LineState kind="error" title="The stream is not connected" action={<ConsoleButton onClick={feed.reconnect}>Connect again</ConsoleButton>}>
        {feed.statusError || "Nothing can be read from it right now."}
      </LineState>
    )
  }
  return (
    <LineState kind="loading" title={feed.status === "live" ? "Listening" : "Connecting"} action={action}>
      Events, logs, metrics and traces show up here as they arrive.
    </LineState>
  )
}
