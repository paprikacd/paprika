"use client"

import { X } from "lucide-react"
import Link from "next/link"
import { useState } from "react"

import { CodeBlock, Nothing, SMALL_BUTTON, TEXT_LINK, TextTabs, counted, useApplicationSay } from "@/components/dashboard/application-parts"
import { CasebookLine } from "@/components/dashboard/casebook-line"
import { captureTone, casebookSay, clock, covers, evidenceKind, keptOf, noteKind } from "@/components/dashboard/casebook-words"
import { useCasebook, type CasebookState, type InvestigationCasebookProps } from "@/components/dashboard/use-casebook"
import { LineState } from "@/components/line/line-state"
import { Facts, Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusGlyph, StatusPill } from "@/components/ui/status-chip"
import { CasebookNoteKind, type CasebookDetail, type CasebookEvidenceItem } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

export type { CasebookClient, InvestigationCasebookProps } from "@/components/dashboard/use-casebook"

const FIELD = "h-9 w-full min-w-0 rounded-[4px] border border-input bg-card px-2.5 text-console text-foreground pointer-coarse:h-11"

/** Moments that were kept as they were, with the story people add to them. */
export function InvestigationCasebook(props: InvestigationCasebookProps) {
  const book = useCasebook(props)
  const { detail, capture, summaries, selectedItem } = book
  useApplicationSay(detail ? casebookSay(detail) : null)

  if (book.loading) return <LineState kind="loading" title="Reading its saved cases" className="mt-6" />

  if (book.error) {
    return (
      <LineState kind="error" title="The casebook could not be read" className="mt-6">
        {book.error}
      </LineState>
    )
  }

  const problem = book.actionError ? (
    <p role="alert" className="pt-3 text-status-failed-text">
      {book.actionError}
    </p>
  ) : null

  if (!detail || !capture) {
    return (
      <div className="pt-6">
        <LineState
          kind="empty"
          title={`Nothing is kept from ${props.application} yet`}
          action={
            book.showCaptureForm ? undefined : (
              <ConsoleButton tone="primary" onClick={() => book.setShowCaptureForm(true)}>
                Capture what is happening
              </ConsoleButton>
            )
          }
        >
          A case holds the last few minutes as they are now, so you can still read them after the live data is gone.
        </LineState>
        {problem}
        {book.showCaptureForm ? <CaptureForm book={book} /> : null}
      </div>
    )
  }

  return (
    <div className="pt-1">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {summaries.length > 1 ? (
          <TextTabs
            label="Saved cases"
            value={book.activeCaseId}
            onValueChange={(caseId) => void book.openCase(caseId)}
            options={summaries.map((summary) => ({ value: summary.caseId, label: summary.title }))}
            className="max-w-full"
          />
        ) : (
          <h2 className="font-cond text-board leading-7 font-semibold">{detail.title}</h2>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2.5">
          <StatusPill tone={captureTone(capture.captureState)} label={capture.statusLabel || "Saved"} />
          <span className="text-note text-muted-foreground">change {detail.revision}</span>
          <ConsoleButton className={SMALL_BUTTON} disabled={book.comparing} onClick={() => void book.handleCompareWithCurrent()}>
            {book.comparing ? "Comparing" : "Compare with now"}
          </ConsoleButton>
          <ConsoleButton
            tone="primary"
            className={SMALL_BUTTON}
            aria-expanded={book.showCaptureForm}
            onClick={() => book.setShowCaptureForm((open) => !open)}
          >
            Capture again
          </ConsoleButton>
        </div>
      </div>
      {problem}
      {book.readOnly ? (
        <p role="alert" className="pt-3 text-status-failed-text">
          {detail.schemaNotice}
        </p>
      ) : null}
      {book.showCaptureForm ? <CaptureForm book={book} /> : null}
      {book.comparison ? <Comparison book={book} /> : null}

      <CasebookLine capture={capture} selected={selectedItem} onSelect={book.setSelectedEvidenceId} />

      <div className="mt-8 grid gap-x-10 gap-y-8 lg:grid-cols-2 xl:grid-cols-[minmax(0,1.2fr)_minmax(0,1.2fr)_minmax(0,1fr)]">
        {selectedItem ? (
          <Evidence item={selectedItem} />
        ) : (
          <Section title="Evidence">
            <Nothing>This case holds no evidence.</Nothing>
          </Section>
        )}
        <Story book={book} detail={detail} />
        <KeptAndAround book={book} detail={detail} {...props} />
      </div>
    </div>
  )
}

function Evidence({ item }: { item: CasebookEvidenceItem }) {
  return (
    <Section title={evidenceKind(item.kind)} meta={clock(item.selectedTimeUnixMs || item.capturedAtUnixMs)} data-testid="casebook-evidence">
      <p className="py-1 text-name leading-6">{item.summary || item.unavailableReason || "It came with no summary."}</p>
      {item.detail ? <p className="pb-1 text-(--text-secondary)">{item.detail}</p> : null}
      <CodeBlock tabIndex={0} aria-label="What was asked" className="my-2 max-h-40">
        {item.sourceQueryIdentity}
      </CodeBlock>
      <Facts
        className="pt-1"
        items={[
          ...(item.provider ? [{ label: "From", value: item.provider }] : []),
          { label: "Covers", value: covers(item.windowStartUnixMs, item.windowEndExclusiveUnixMs) },
          { label: "Saved", value: clock(item.capturedAtUnixMs) },
          ...(item.observationCount
            ? [{ label: "Holds", value: `${counted(item.observationCount, "point")}${item.truncated ? ", cut short" : ""}` }]
            : []),
          { label: "Unit", value: item.units && item.units !== "—" ? item.units : "none" },
          { label: "Commit", value: item.revision ? <span className="font-mono text-note break-all">{item.revision}</span> : "not reported" },
        ]}
      />
    </Section>
  )
}

function Story({ book, detail }: { book: CasebookState; detail: CasebookDetail }) {
  return (
    <Section
      title="The story"
      actions={
        book.readOnly ? null : (
          <>
            <ConsoleButton
              tone="quiet"
              className={SMALL_BUTTON}
              onClick={() => {
                book.setNarrativeDraft(detail.narrative)
                book.setEditingNarrative((editing) => !editing)
              }}
            >
              {book.editingNarrative ? "Not now" : "Edit"}
            </ConsoleButton>
            <ConsoleButton className={SMALL_BUTTON} aria-expanded={book.showAddNote} onClick={() => book.setShowAddNote((open) => !open)}>
              Add a note
            </ConsoleButton>
          </>
        )
      }
    >
      {book.editingNarrative ? (
        <form onSubmit={book.handleSaveNarrative} className="flex flex-col items-start gap-2.5 py-1">
          <textarea
            rows={5}
            aria-label="The story"
            value={book.narrativeDraft}
            onChange={(e) => book.setNarrativeDraft(e.target.value)}
            className={cn(FIELD, "h-auto py-2 leading-6 pointer-coarse:h-auto")}
          />
          <ConsoleButton type="submit" className={SMALL_BUTTON} disabled={book.saving}>
            Save the story
          </ConsoleButton>
        </form>
      ) : (
        <p className="py-1 text-[15px] leading-[22px]">
          {detail.narrative || <span className="text-(--text-secondary)">Nobody has written down what happened yet.</span>}
        </p>
      )}

      {book.showAddNote && !book.readOnly ? (
        <form aria-label="Add a note" onSubmit={book.handleAddNote} className="mt-2 flex flex-col items-start gap-2.5 border-l-[5px] border-line pl-4">
          <label className="block w-full text-note text-(--text-secondary)">
            Kind of note
            <select
              value={String(book.newNoteKind)}
              onChange={(e) => book.setNewNoteKind(Number(e.target.value) as CasebookNoteKind)}
              className={cn(FIELD, "mt-1")}
            >
              <option value={String(CasebookNoteKind.OBSERVATION)}>Seen: what you saw</option>
              <option value={String(CasebookNoteKind.CANDIDATE_EXPLANATION)}>Maybe: what may explain it</option>
              <option value={String(CasebookNoteKind.NEXT_ACTION)}>Next: what to do</option>
            </select>
          </label>
          <label className="block w-full text-note text-(--text-secondary)">
            The note
            <input type="text" required value={book.newNoteBody} onChange={(e) => book.setNewNoteBody(e.target.value)} className={cn(FIELD, "mt-1")} />
          </label>
          <ConsoleButton type="submit" className={SMALL_BUTTON} disabled={book.saving}>
            Save note
          </ConsoleButton>
        </form>
      ) : null}

      {detail.notes.length ? (
        <ul className="mt-2 border-t border-rule">
          {detail.notes.map((note) => (
            <li key={note.noteId} className="flex items-start gap-3 border-b border-rule py-2 last:border-b-0">
              <div className="min-w-0 flex-1">
                <p className="text-note text-muted-foreground">
                  {noteKind(note.kind)}
                  {note.author ? `, ${note.author}` : ""}
                </p>
                <p className="break-words">{note.body}</p>
              </div>
              {book.readOnly ? null : (
                <button
                  type="button"
                  disabled={book.saving}
                  onClick={() => void book.handleDeleteNote(note.noteId)}
                  aria-label={`Remove the note: ${note.body}`}
                  className="inline-flex size-7 flex-none cursor-pointer items-center justify-center rounded-[4px] text-(--text-secondary) hover:bg-inset hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring pointer-coarse:size-11"
                >
                  <X aria-hidden="true" strokeWidth={1.75} className="size-4" />
                </button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="pt-1 text-note text-muted-foreground">No notes yet.</p>
      )}
    </Section>
  )
}

function KeptAndAround({
  book,
  detail,
  namespace,
  application,
}: { book: CasebookState; detail: CasebookDetail } & InvestigationCasebookProps) {
  const [part, setPart] = useState<"kept" | "around">("kept")
  const capture = book.capture
  if (!capture) return null
  return (
    <Section
      className="lg:max-xl:col-span-2"
      actions={
        <TextTabs
          className="order-first mr-auto"
          label="What was kept, or around it"
          value={part}
          onValueChange={setPart}
          options={[
            { value: "kept", label: "What was kept" },
            { value: "around", label: "Around it" },
          ]}
        />
      }
    >
      {part === "kept" ? (
        <>
          <ul>
            {keptOf(book.manifest).map((kept) => (
              <li key={kept.label} className="flex gap-2.5 border-b border-rule py-2">
                <StatusGlyph tone={kept.tone} label={kept.tone === "healthy" ? "Kept" : "Missing"} className="mt-0.5" />
                <span className="min-w-0">
                  {kept.label}
                  {kept.detail ? <span className="block text-note text-(--text-secondary)">{kept.detail}</span> : null}
                </span>
              </li>
            ))}
          </ul>
          <p className="pt-2.5 text-note text-muted-foreground">{detail.immutabilityNotice}</p>
          {capture.truncated && capture.truncationNotice ? <p className="pt-1.5 text-note text-status-degraded-text">{capture.truncationNotice}</p> : null}
          {capture.redactionNotice ? <p className="pt-1.5 text-note text-muted-foreground">{capture.redactionNotice}</p> : null}
        </>
      ) : (
        <>
          <Facts
            className="py-2"
            items={[
              { label: "Captured", value: `${clock(capture.capturedAtUnixMs)}${capture.capturedBy ? `, by ${capture.capturedBy}` : ""}` },
              { label: "Covers", value: covers(capture.windowStartUnixMs, capture.windowEndExclusiveUnixMs) },
              ...(capture.schematicNodes.length ? [{ label: "Services", value: capture.schematicNodes.join(", ") }] : []),
              ...(capture.retentionPolicy ? [{ label: "Kept for", value: capture.retentionPolicy }] : []),
              { label: "Capture", value: <CopyField value={capture.captureId} label="capture id" /> },
              ...(capture.contentDigest ? [{ label: "Digest", value: <CopyField value={capture.contentDigest} label="content digest" /> }] : []),
            ]}
          />
          {capture.schematicNodes.length ? (
            <p className="text-note text-muted-foreground">How these services talk to each other is not part of what was kept.</p>
          ) : null}
          <p className="pt-1.5 text-note text-muted-foreground">{detail.sharingBoundaryNotice}</p>
        </>
      )}
      <Link
        href={`/dashboard/application/?${new URLSearchParams({ namespace, name: application, tab: "replay" })}`}
        className={cn(TEXT_LINK, "mt-3 self-start text-note")}
      >
        Play it back
      </Link>
    </Section>
  )
}

function Comparison({ book }: { book: CasebookState }) {
  const { comparison } = book
  if (!comparison) return null
  const same = comparison.liveRevision && comparison.liveRevision === comparison.savedRevision
  return (
    <Section
      role="region"
      aria-label="Compared with now"
      title="Now"
      className="mt-5"
      actions={
        <ConsoleButton tone="quiet" className={SMALL_BUTTON} onClick={() => book.setComparison(null)}>
          Close
        </ConsoleButton>
      }
    >
      <p className="text-name leading-6">{comparison.liveSummary}</p>
      {comparison.liveFindings.length ? (
        <ul className="pt-1">
          {comparison.liveFindings.map((finding, index) => (
            <li key={`${finding.title}-${index}`} className="border-b border-rule py-1.5 last:border-b-0">
              {finding.title}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-(--text-secondary)">Nothing stands out now.</p>
      )}
      <p className="pt-1.5 text-note text-(--text-secondary)">
        {same ? (
          <>
            Still on commit <span className="font-mono">{comparison.liveRevision}</span>, as when it was saved.
          </>
        ) : (
          <>
            Now on commit <span className="font-mono">{comparison.liveRevision || "not reported"}</span>, saved on{" "}
            <span className="font-mono">{comparison.savedRevision || "not reported"}</span>.
          </>
        )}
      </p>
      <p className="pt-1.5 text-note text-muted-foreground">
        {comparison.comparisonNotice} {comparison.sharingBoundaryNotice}
      </p>
    </Section>
  )
}

function CaptureForm({ book }: { book: CasebookState }) {
  return (
    <Section title="Capture what is happening" className="mt-5 max-w-[760px]">
      <form aria-label="Capture what is happening" onSubmit={book.handleCaptureSnapshot} className="flex flex-col items-start gap-3 pt-2">
        <div className="grid w-full gap-3 sm:grid-cols-[minmax(0,1fr)_140px]">
          <label className="block text-note text-(--text-secondary)">
            What to call it
            <input type="text" required value={book.captureTitle} onChange={(e) => book.setCaptureTitle(e.target.value)} className={cn(FIELD, "mt-1")} />
          </label>
          <label className="block text-note text-(--text-secondary)">
            Minutes back
            <input
              type="number"
              min={1}
              max={1440}
              value={book.captureWindowMins}
              onChange={(e) => book.setCaptureWindowMins(e.target.value)}
              className={cn(FIELD, "mt-1")}
            />
          </label>
        </div>
        <label className="block w-full text-note text-(--text-secondary)">
          What happened (you can write it later)
          <input type="text" value={book.captureNarrative} onChange={(e) => book.setCaptureNarrative(e.target.value)} className={cn(FIELD, "mt-1")} />
        </label>
        <ConsoleButton type="submit" tone="primary" disabled={book.saving}>
          {book.saving ? "Saving" : "Capture it"}
        </ConsoleButton>
      </form>
    </Section>
  )
}
