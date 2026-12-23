"use client"

import { useSearchParams } from "next/navigation"
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react"

import { PageHead } from "@/components/line/page-head"
import type { BreadcrumbTrailItem } from "@/components/ui/breadcrumb-trail"
import { ConsoleButton } from "@/components/ui/console-button"
import {
  WaveBreakerState,
  type AnomalyEvent,
  type SavedStreamQuery,
  type StreamEntity,
  type StreamRecord,
} from "@/gen/paprika/stream/v1/stream_pb"
import { getStreamClient, type StreamClient } from "@/lib/stream-client"
import { AlsoHere, RecordedWhen } from "./also-here"
import { ContagionNotice } from "./contagion-notice"
import { kindOptions } from "./kind-options"
import { LiveView, NotHeard } from "./live-view"
import { plural, TextButton } from "./parts"
import { newRule, type RuleToWrite } from "./recordings-view"
import { triggerDraftFromSavedSearch, type ActiveStreamFilterDraft } from "./saved-search-model"
import { SavedSearches } from "./saved-searches"
import { StreamFilterBar } from "./stream-filters"
import {
  buildCRDTriggerDraft,
  buildTriggerDraftFromRecord,
  compileStreamViewFilters,
  matchesCompiledAnomalyFilters,
  parseKindFilterValue,
  toggleQueryToken,
} from "./stream-model"
import { isOpen, streamSay } from "./stream-say"
import { UnusualNow } from "./unusual-now"
import { hasFilters, useStreamFilters } from "./use-stream-filters"
import { useStreamFeed } from "./use-stream-feed"
import { nameSavedSearch, useStreamPlace, type StreamPlaceId } from "./use-stream-place"

const RecordingsView = lazy(() => import("./recordings-view").then((module) => ({ default: module.RecordingsView })))
const RolloutGuardView = lazy(() => import("./rollout-guard-view").then((module) => ({ default: module.RolloutGuardView })))
const WatchingView = lazy(() => import("./watching-view").then((module) => ({ default: module.WatchingView })))

const placeNames: Record<StreamPlaceId, string> = {
  stream: "Stream",
  recorder: "Recordings",
  rollouts: "Rollout guard",
  horizon: "Watched closely",
}

const unknown = "Not known yet"

const placeCrumbs: Partial<Record<StreamPlaceId, readonly BreadcrumbTrailItem[]>> = {
  recorder: [{ label: placeNames.recorder }],
  rollouts: [{ label: placeNames.rollouts }],
  horizon: [{ label: placeNames.horizon }],
}

/** Splits a focus key back into what it names. The last part is the application. */
function partsOfKey(key: string): { cluster: string; namespace: string; application: string } {
  const parts = key ? key.split("/") : []
  return {
    application: parts.length >= 2 ? parts[parts.length === 2 ? 1 : 2] : "",
    namespace: parts.length >= 2 ? parts[parts.length - 2] : "",
    cluster: parts.length >= 3 ? parts[0] : "",
  }
}

export function StreamView({ client }: { client?: StreamClient } = {}) {
  const params = useSearchParams()
  const [place, go] = useStreamPlace(params.get("tab"))
  const { filters, server, client: clientFilters, listKey, change, changeSearch, applySaved, reset } = useStreamFilters(params)
  const [savedId, setSavedId] = useState<string | null>(() => params.get("view"))
  const [showResolved, setShowResolved] = useState(false)
  const [highlightedId, setHighlightedId] = useState<string | null>(null)
  const [jumpToken, setJumpToken] = useState(0)
  const [writing, setWriting] = useState<RuleToWrite | null>(null)

  const effectiveClient = useMemo(() => client ?? getStreamClient(), [client])
  const feed = useStreamFeed(effectiveClient, server, {
    liveStreamVisible: place === "stream",
    useWorker: client === undefined,
    clientFilters,
    showResolved,
  })
  const { triggerSchema, loadingTriggerSchema, loadTriggerSchema, pinFocus, inspectCapsule, setHotWindow, acknowledgeAnomaly } = feed

  const needKinds = useCallback(() => {
    if (!triggerSchema && !loadingTriggerSchema) void loadTriggerSchema(false)
  }, [loadTriggerSchema, loadingTriggerSchema, triggerSchema])
  useEffect(() => {
    if (place === "recorder") needKinds()
  }, [needKinds, place])

  const applySearch = useCallback((query: SavedStreamQuery) => {
    setSavedId(query.id)
    nameSavedSearch(query.id)
    applySaved(query)
    if (query.hotWindowSeconds > 0) void setHotWindow(query.hotWindowSeconds)
  }, [applySaved, setHotWindow])
  const clearSearch = useCallback(() => {
    setSavedId(null)
    nameSavedSearch(null)
    reset()
  }, [reset])

  // A link can name a saved search. What it holds arrives with the stream.
  const openedByLink = useRef(false)
  useEffect(() => {
    if (openedByLink.current || !savedId || feed.savedQueries.length === 0) return
    const query = feed.savedQueries.find(({ id }) => id === savedId)
    if (!query) return
    openedByLink.current = true
    queueMicrotask(() => applySearch(query))
  }, [applySearch, feed.savedQueries, savedId])

  const clusters = useMemo(() => withChosen(feed.observedClusters, filters.cluster), [feed.observedClusters, filters.cluster])
  const namespaces = useMemo(() => withChosen(feed.observedNamespaces, filters.namespace), [feed.observedNamespaces, filters.namespace])
  const kinds = useMemo(() => kindOptions(feed.observedKinds, triggerSchema?.types ?? [], filters.kind), [feed.observedKinds, filters.kind, triggerSchema])
  const anomalies = useMemo(() => {
    const compiled = compileStreamViewFilters(clientFilters)
    return feed.anomalies.filter((anomaly) => matchesCompiledAnomalyFilters(anomaly, compiled, showResolved))
  }, [clientFilters, feed.anomalies, showResolved])
  // The first answer carries all of it, so until then an empty list says nothing.
  const known = feed.horizon !== null || feed.lastSequence > 0n
  const unusual = feed.anomalies.filter(isOpen).length
  const stopped = feed.waveBreakers.filter((breaker) => breaker.state === WaveBreakerState.TRIPPED).length
  const severalClusters = clusters.length > 1

  const watch = useCallback((entity?: StreamEntity) => {
    void pinFocus({
      cluster: entity?.cluster,
      namespace: entity?.namespace,
      application: entity?.application || entity?.name,
      pinned: true,
    })
  }, [pinFocus])
  const write = useCallback((rule: RuleToWrite) => {
    setWriting(rule)
    go("recorder")
  }, [go])
  const openRecording = useCallback((id: string) => {
    go("recorder")
    void inspectCapsule(id)
  }, [go, inspectCapsule])

  const filterEntity = useCallback((entityKey: string) => change({ entityKey }), [change])
  const filterToken = useCallback((token: string) => changeSearch((search) => toggleQueryToken(search, token)), [changeSearch])
  const watchRecord = useCallback((record: StreamRecord) => watch(record.entity), [watch])
  const watchAnomaly = useCallback((anomaly: AnomalyEvent) => watch(anomaly.entity), [watch])
  const recordLike = useCallback((record: StreamRecord) => write({ draft: buildTriggerDraftFromRecord(record), visual: false }), [write])
  const showAnomaly = useCallback((id: string) => {
    setHighlightedId(id)
    setShowResolved(true)
    document.getElementById(`anomaly-${id}`)?.scrollIntoView({ behavior: "smooth", block: "nearest" })
  }, [])
  const markSeen = useCallback((id: string) => void acknowledgeAnomaly(id, false), [acknowledgeAnomaly])
  const resolve = useCallback((id: string) => void acknowledgeAnomaly(id, true), [acknowledgeAnomaly])

  const chosen = partsOfKey(filters.entityKey)
  function recordNow() {
    const namespace = filters.namespace || chosen.namespace
    const { application } = chosen
    go("recorder")
    void feed.triggerCapture({
      cluster: filters.cluster || chosen.cluster,
      namespace,
      application,
      reason: application ? `Recorded by hand: ${namespace}/${application}` : namespace ? `Recorded by hand: namespace ${namespace}` : "Recorded by hand: the whole fleet",
    })
  }
  function stopRollouts() {
    void feed.overrideWaveBreaker({
      trip: true,
      namespace: filters.namespace,
      application: filters.entityKey.split("/").pop() ?? "",
      reason: "Stopped by hand from the stream",
    })
  }

  const stopScope = filters.entityKey.split("/").pop() || filters.namespace

  const current: ActiveStreamFilterDraft = {
    cluster: filters.cluster,
    namespace: filters.namespace,
    kind: filters.kind,
    signal: filters.signal,
    minSeverity: filters.minSeverity,
    search: filters.search,
    hotWindowSeconds: feed.horizon?.hotWindowSeconds ?? 300,
  }
  const recordingNow = feed.busyAction === "capture:trigger"
  const on = feed.recordingTriggers.filter((rule) => rule.enabled).length

  const says: Record<StreamPlaceId, string> = {
    stream: streamSay({ status: feed.status, known, paused: feed.paused, queued: feed.queuedCount, perSecond: feed.horizon?.ingestRatePerSec, unusual }),
    recorder: `${feed.capsules.length === 0 ? "Nothing is recorded yet" : `${plural(feed.capsules.length, "recording")} of what happened around trouble`}. ${on === 0 ? "No rule is on." : on === 1 ? "One rule starts a recording by itself." : `${on} rules start a recording by themselves.`}`,
    rollouts: `${feed.rolloutGuards.length === 0 ? "No new version is being compared" : `${plural(feed.rolloutGuards.length, "new version")} compared with the old one`}. ${stopped === 0 ? "Nothing is stopped." : `${plural(stopped, "rollout")} stopped.`}`,
    horizon: `${feed.focusTargets.length === 0 ? "Nothing gets special attention now" : `${plural(feed.focusTargets.length, "thing")} Paprika reads more closely than the rest`}.`,
  }

  return (
    <div className="min-w-0">
      <PageHead
        title={placeNames[place]}
        say={known ? says[place] : says.stream}
        line={known && place !== "stream"}
        crumbs={placeCrumbs[place]}
        actions={
          <>
            {place === "stream" ? null : <ConsoleButton tone="quiet" onClick={() => go("stream")}>Back to the stream</ConsoleButton>}
            {feed.status === "failed" || feed.resyncRequired ? <ConsoleButton onClick={feed.reconnect}>Read it again</ConsoleButton> : null}
            {place === "stream" ? (
              <>
                {feed.paused && feed.queuedCount > 0 ? <ConsoleButton onClick={() => { feed.jumpToLive(); setJumpToken((token) => token + 1) }}>Show {feed.queuedCount} new</ConsoleButton> : null}
                <ConsoleButton onClick={feed.togglePaused}>{feed.paused ? "Go on" : "Pause"}</ConsoleButton>
              </>
            ) : null}
            {place === "rollouts" ? <ConsoleButton tone="destructive" disabled={feed.busyAction === "wave:trip"} onClick={stopRollouts}>{feed.busyAction === "wave:trip" ? "Stopping" : stopScope ? `Stop rollouts in ${stopScope}` : "Stop all rollouts"}</ConsoleButton> : null}
            {place === "stream" || place === "recorder" ? <ConsoleButton tone={place === "recorder" && writing ? "secondary" : "primary"} disabled={recordingNow} onClick={recordNow}>{recordingNow ? "Recording" : "Record now"}</ConsoleButton> : null}
          </>
        }
      />

      {feed.statusError ? (
        <p role="status" className="flex flex-wrap items-center gap-x-4 pt-3 text-status-degraded-text">
          <span className="[overflow-wrap:anywhere]">The stream has a problem: {feed.statusError}</span>
          <TextButton onClick={feed.reconnect}>Connect again</TextButton>
        </p>
      ) : null}
      {feed.actionError ? <p role="alert" className="pt-3 [overflow-wrap:anywhere] text-status-failed-text">{feed.actionError}</p> : null}
      <ContagionNotice contagions={feed.contagions} onInspectCapsule={openRecording} />

      {place === "stream" ? (
        <>
          <StreamFilterBar
            filters={filters}
            choices={{ clusters, namespaces, kinds }}
            unusualCount={unusual}
            hotWindowSeconds={feed.horizon?.hotWindowSeconds}
            busyAction={feed.busyAction}
            onChange={change}
            onHotWindow={(seconds) => void setHotWindow(seconds)}
            onNeedKinds={needKinds}
            onWatchKind={() => {
              const { kind, apiVersion } = parseKindFilterValue(filters.kind)
              write({ draft: buildCRDTriggerDraft(kind, apiVersion || undefined, filters), visual: false })
            }}
          />
          <LiveView
            feed={feed}
            showCluster={severalClusters}
            filtered={hasFilters(filters)}
            listKey={listKey}
            jumpToken={jumpToken}
            onReset={clearSearch}
            onFilterEntity={filterEntity}
            onFilterToken={filterToken}
            onPinEntity={watchRecord}
            onInspectAnomaly={showAnomaly}
            onCreateTrigger={recordLike}
            aside={
              <>
                <UnusualNow
                  known={known}
                  anomalies={anomalies}
                  openCount={unusual}
                  totalCount={feed.anomalies.length}
                  showResolved={showResolved}
                  onShowResolved={setShowResolved}
                  highlightedId={highlightedId}
                  busyAction={feed.busyAction}
                  onAcknowledge={markSeen}
                  onResolve={resolve}
                  onPinEntity={watchAnomaly}
                  onFilterEntity={filterEntity}
                />
                <SavedSearches
                  known={known}
                  queries={feed.savedQueries}
                  activeId={savedId}
                  current={current}
                  busyAction={feed.busyAction}
                  onApply={applySearch}
                  onClear={clearSearch}
                  onSave={feed.upsertSavedQuery}
                  onDelete={async (id) => {
                    const gone = await feed.deleteSavedQuery(id)
                    if (gone && savedId === id) {
                      setSavedId(null)
                      nameSavedSearch(null)
                    }
                    return gone
                  }}
                  onRecord={(query) => write({ draft: triggerDraftFromSavedSearch(query), visual: false })}
                />
                <RecordedWhen known={known} rules={feed.recordingTriggers} onOpen={() => go("recorder")} onNew={() => write(newRule())} />
                <AlsoHere places={[
                  { name: placeNames.recorder, state: !known ? unknown : feed.capsules.length > 0 ? `${feed.capsules.length} kept` : "None yet", onOpen: () => go("recorder") },
                  { name: placeNames.rollouts, state: !known ? unknown : stopped > 0 ? <b className="font-medium text-status-failed-text">{stopped} stopped</b> : feed.rolloutGuards.length > 0 ? `${feed.rolloutGuards.length} compared` : "No canary runs", onOpen: () => go("rollouts") },
                  { name: placeNames.horizon, state: !known ? unknown : feed.focusTargets.length > 0 ? plural(feed.focusTargets.length, "thing") : "Nothing now", onOpen: () => go("horizon") },
                ]} />
              </>
            }
          />
        </>
      ) : !known ? (
        <div className="pt-4"><NotHeard feed={feed} /></div>
      ) : (
        <Suspense fallback={<p role="status" className="py-6 text-muted-foreground">Opening {placeNames[place].toLowerCase()}</p>}>
          {place === "recorder" ? (
            <RecordingsView
              stats={feed.recorderStats}
              recordings={feed.capsules}
              openRecording={feed.activeCapsule}
              loadingId={feed.loadingCapsuleId}
              rules={feed.recordingTriggers}
              writing={writing}
              onWrite={setWriting}
              onOpenRecording={(id) => void inspectCapsule(id)}
              onCloseRecording={feed.closeCapsule}
              onToggleKeep={(id, keep) => void feed.toggleCapsulePin(id, keep)}
              onDeleteRule={feed.deleteRecordingTrigger}
              schema={triggerSchema}
              loadingSchema={loadingTriggerSchema}
              loadingKindSchema={feed.loadingKindSchema}
              clusterOptions={clusters}
              namespaceOptions={namespaces}
              busyAction={feed.busyAction}
              onRefreshSchema={() => void loadTriggerSchema(true)}
              onSelectKindSchema={(kind, typeId) => void feed.loadKindSchema(kind, typeId)}
              onSaveTrigger={feed.upsertRecordingTrigger}
              onTestExpression={feed.testRecordingTrigger}
            />
          ) : null}
          {place === "rollouts" ? (
            <RolloutGuardView
              guards={feed.rolloutGuards}
              breakers={feed.waveBreakers}
              busyAction={feed.busyAction}
              onInspectCapsule={openRecording}
              onResetBreaker={(breakerId) => void feed.overrideWaveBreaker({ breakerId, trip: false, reason: "Let go on by hand from the stream" })}
            />
          ) : null}
          {place === "horizon" ? (
            <WatchingView
              targets={feed.focusTargets}
              horizon={feed.horizon}
              lastSequence={feed.lastSequence}
              activeEntityKey={filters.entityKey}
              showCluster={severalClusters}
              busyAction={feed.busyAction}
              onSelectEntity={(entityKey) => {
                change({ entityKey })
                if (entityKey) go("stream")
              }}
              onTogglePin={({ cluster, namespace, application, pinned }) => void pinFocus({ cluster, namespace, application, pinned: !pinned })}
            />
          ) : null}
        </Suspense>
      )}
    </div>
  )
}

function withChosen(seen: readonly string[], chosen: string): string[] {
  return [...new Set(chosen ? [...seen, chosen] : seen)].sort()
}
