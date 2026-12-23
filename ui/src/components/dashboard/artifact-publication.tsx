import { Nothing } from "@/components/dashboard/application-parts"
import { publicationWords } from "@/components/dashboard/artifact-draft"
import { Section } from "@/components/line/section"
import { ConsoleButton } from "@/components/ui/console-button"
import { CopyField } from "@/components/ui/copy-field"
import { StatusPill } from "@/components/ui/status-chip"
import type { PublishVersionedArtifactResponse, ReviewArtifactPublicationResponse } from "@/gen/paprika/v1/api_pb"

/** Checking what would be published, and then publishing exactly that. */
export function ArtifactPublication({
  review,
  reviewError,
  reviewing,
  canReview,
  onReview,
  publishError,
  publishing,
  receipt,
  published,
  onPublish,
  idempotencyKey,
  onIdempotencyKeyChange,
  notice,
}: {
  review: ReviewArtifactPublicationResponse | null
  reviewError: string | null
  reviewing: boolean
  canReview: boolean
  onReview: () => void
  publishError: string | null
  publishing: boolean
  receipt: PublishVersionedArtifactResponse | null
  published: boolean
  onPublish: () => void
  idempotencyKey: string
  onIdempotencyKeyChange: (value: string) => void
  notice: string
}) {
  const ready = Boolean(review?.readyToPublish)
  const title = receipt
    ? receipt.idempotentReplay
      ? "It was published already"
      : "Published"
    : review
      ? ready
        ? review.idempotentNoop
          ? "The same as what is published"
          : "Ready to publish"
        : "It cannot be published"
      : published
        ? "Published"
        : "Not published yet"
  const mark = receipt
    ? publicationWords(receipt.publicationState)
    : review
      ? ready
        ? ({ tone: "healthy", label: "Checked" } as const)
        : ({ tone: "failed", label: "Blocked" } as const)
      : ({ tone: "pending", label: "Not reviewed" } as const)

  return (
    <Section
      title={title}
      meta={<StatusPill tone={mark.tone} label={mark.label} />}
      data-testid="artifact-publication-review-rail"
      className="lg:max-xl:col-span-2"
    >
      {reviewError ? (
        <p role="alert" className="py-2 text-status-failed-text">
          It could not be checked. {reviewError}
        </p>
      ) : null}
      {publishError ? (
        <p role="alert" className="py-2 text-status-failed-text">
          It was not published, and your draft is still here. {publishError}
        </p>
      ) : null}

      {receipt ? (
        <div role="status" data-testid="artifact-publish-receipt" className="py-2">
          <p className="text-name leading-6">
            {receipt.idempotentReplay ? "This copy had been kept before. Nothing was written twice." : "One copy is kept that nobody can change."}
          </p>
          <Pairs
            rows={[
              ["Kept as", receipt.configMapName],
              ["Manifest", receipt.manifestHash],
            ]}
          />
          {receipt.cleanupStatus ? <p className="pt-2 text-note text-status-degraded-text">{receipt.cleanupStatus}</p> : null}
          <p className="pt-2 text-note text-muted-foreground">{receipt.publicationNotice}</p>
        </div>
      ) : null}

      {review ? (
        <>
          {review.validationIssues.length > 0 ? (
            <ul role="alert" className="py-2">
              {review.validationIssues.map((issue, idx) => (
                <li
                  key={`${issue.code}-${idx}`}
                  className={issue.blocking ? "py-1 text-status-failed-text" : "py-1 text-status-degraded-text"}
                >
                  {issue.message} <span className="font-mono text-note break-all text-muted-foreground">{issue.code}</span>
                </li>
              ))}
            </ul>
          ) : null}
          {receipt ? null : (
            <Pairs
              rows={[
                ["Kept as", review.configMapName],
                ["Manifest", review.manifestHash],
                ["Review", review.reviewToken],
              ]}
            />
          )}
          <label className="block pt-3 text-note text-(--text-secondary)">
            A key of your own, so it is never published twice (optional)
            <input
              type="text"
              value={idempotencyKey}
              onChange={(e) => onIdempotencyKeyChange(e.target.value)}
              placeholder={`pub-${review.reviewToken.slice(0, 16)}`}
              className="mt-1 h-9 w-full rounded-[4px] border border-input bg-card px-2.5 font-mono text-note text-foreground pointer-coarse:h-11"
            />
          </label>
        </>
      ) : receipt ? null : (
        <Nothing className="text-name leading-6">
          Paprika checks the images, the name and the hash first, and then you decide. Publishing keeps one copy that nobody can change.
        </Nothing>
      )}

      <div className="flex flex-wrap gap-2.5 pt-3">
        {review ? (
          <ConsoleButton tone="primary" disabled={!ready || publishing} onClick={onPublish}>
            {publishing ? "Publishing" : "Publish this copy"}
          </ConsoleButton>
        ) : null}
        <ConsoleButton tone={review || published ? "secondary" : "primary"} disabled={!canReview || reviewing} onClick={onReview}>
          {reviewing ? "Checking" : review ? "Review it again" : "Review it"}
        </ConsoleButton>
      </div>
      {receipt ? null : <p className="pt-3 text-note text-muted-foreground">{notice}</p>}
    </Section>
  )
}

function Pairs({ rows }: { rows: readonly (readonly [string, string])[] }) {
  return (
    <dl className="pt-1">
      {rows
        .filter(([, value]) => value)
        .map(([label, value]) => (
          <div key={label} className="flex items-center gap-4 border-b border-rule py-1.5">
            <dt className="w-20 flex-none text-muted-foreground">{label}</dt>
            <dd className="min-w-0 flex-1">
              <CopyField value={value} label={label.toLowerCase()} className="flex w-full justify-between" />
            </dd>
          </div>
        ))}
    </dl>
  )
}
