import { LineEntry } from "@/components/dashboard/application-parts"
import type { GetApplicationPromotionResponse, PromotionCheckItem } from "@/gen/paprika/v1/api_pb"
import type { StatusTone } from "@/lib/status-tone"
import { cn } from "@/lib/utils"

export function checkStatusTone(status: string): StatusTone {
  switch (status.trim().toLowerCase()) {
    case "passed":
      return "healthy"
    case "failed":
    case "missing":
      return "failed"
    case "blocked":
      return "degraded"
    case "pending":
      return "progressing"
    default:
      return "unknown"
  }
}

export function checkStatusLabel(status: string): string {
  switch (status.trim().toLowerCase()) {
    case "passed":
      return "Passed"
    case "failed":
      return "Failed"
    case "blocked":
      return "Waiting"
    case "missing":
      return "Missing"
    case "pending":
      return "Running"
    default:
      return status || "Unknown"
  }
}

const isOpen = (check: PromotionCheckItem) => checkStatusTone(check.status) === "healthy"

/** A gate is two posts when it is open, and one bar across the line when it is not. */
const BAR: Partial<Record<StatusTone, string>> = {
  failed: "bg-status-failed-text",
  degraded: "bg-status-degraded-line",
  progressing: "bg-live",
}

/** A short name is the largest thing here. A long one still has to fit. */
const nameSize = (name: string) =>
  name.length > 14
    ? "text-[32px] leading-9"
    : name.length > 8
      ? "text-[56px] leading-[54px] tracking-[-0.9px]"
      : "text-[80px] leading-[70px] tracking-[-1.4px]"

/**
 * The next release on its way to a stage. It stands where it was stopped: the
 * line is solid up to the first gate that has not opened, and bare after it.
 */
export function PromotionGates({
  data,
  selected,
  onSelect,
}: {
  data: GetApplicationPromotionResponse
  selected: string
  onSelect: (code: string) => void
}) {
  const { candidate, acceptedDeployment: accepted, checks } = data
  const shut = checks.findIndex((check) => !isOpen(check))
  const reached = shut === -1 ? checks.length : shut
  const stage = data.targetStage || "the target"
  const from = candidate?.sourceApplicationName || data.routeLabel.split("→")[0]?.trim() || "What comes before"
  const nextName = candidate?.sourceReleaseName || "Nothing yet"
  const Next = (
    <span
      className={cn("block truncate text-right font-cond font-semibold", candidate ? "text-live-text" : "text-muted-foreground", nameSize(nextName))}
      title={candidate?.sourceReleaseName}
    >
      {nextName}
    </span>
  )

  return (
    <section aria-label={`The way into ${stage}`} className="pt-4 max-lg:flex max-lg:flex-col lg:-ml-2">
      <div
        className="lg:grid"
        style={{ gridTemplateColumns: `minmax(0,2.6fr) repeat(${Math.max(1, checks.length)}, minmax(0,1.15fr)) minmax(0,2fr)` }}
      >
        {/* Where it comes from. */}
        <div className="min-w-0">
          <div className="flex h-[88px] items-end justify-end pr-3 pb-1 max-lg:h-auto max-lg:justify-start">{reached === 0 ? Next : <span className="min-w-0 lg:hidden">{Next}</span>}</div>
          <LineEntry className="h-[5px] bg-line" />
          <div className="bg-inset px-[18px] py-3 lg:mr-4 lg:ml-2">
            <p className="font-cond text-[32px] leading-9 font-semibold break-words">{from}</p>
            <p className="text-(--text-secondary)">
              {candidate ? `${candidate.sourceReleaseName} is ready to move on` : "No release has come this far yet"}
            </p>
          </div>
        </div>

        {checks.map((check, index) => {
          const open = isOpen(check)
          const tone = checkStatusTone(check.status)
          const here = index === reached - 1 && reached > 0
          return (
            <button
              key={check.code}
              type="button"
              aria-pressed={selected === check.code}
              onClick={() => onSelect(check.code)}
              className="relative block min-w-0 cursor-pointer text-center focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring max-lg:mt-2 max-lg:flex max-lg:w-full max-lg:items-center max-lg:justify-between max-lg:gap-3 max-lg:border-b max-lg:border-rule max-lg:py-2.5 max-lg:text-left"
            >
              <span aria-hidden="true" className="relative block h-[93px] max-lg:hidden">
                <i
                  className={cn(
                    "absolute inset-x-0 bottom-0 h-[5px]",
                    index < reached ? "bg-line" : index === reached ? "border-y-[1.5px] border-line bg-[linear-gradient(90deg,var(--route-line)_50%,transparent_50%)]" : "border-y-[1.5px] border-line",
                  )}
                />
                {open ? (
                  <i className="absolute top-1 left-1/2 h-[22px] w-1.5 -translate-x-1/2 bg-ahead" />
                ) : (
                  <i className={cn("absolute top-1 -bottom-[45px] left-1/2 w-1.5 -translate-x-1/2", BAR[tone] ?? "bg-ahead")} />
                )}
              </span>
              {here ? <span className="absolute top-0 right-0 flex h-[88px] items-end pb-1 max-lg:hidden">{Next}</span> : null}
              {open ? <i aria-hidden="true" className="mx-auto mt-[23px] block h-[22px] w-1.5 bg-ahead max-lg:hidden" /> : <i aria-hidden="true" className="block h-[45px] max-lg:hidden" />}
              <span
                className={cn(
                  "block px-1 pt-1.5 font-cond text-count leading-6 font-semibold break-words",
                  selected === check.code && "underline decoration-2 underline-offset-4",
                )}
              >
                {check.label}
              </span>
              <span
                className={cn(
                  "block text-note max-lg:flex-none",
                  tone === "failed" ? "text-status-failed-text" : tone === "degraded" ? "text-status-degraded-text" : "text-(--text-secondary)",
                )}
              >
                {checkStatusLabel(check.status)}
              </span>
            </button>
          )
        })}
        {checks.length === 0 ? (
          <div className="max-lg:hidden">
            <div className="h-[88px]" />
            <i aria-hidden="true" className="block h-[5px] border-y-[1.5px] border-line" />
            <p className="px-3 pt-3 text-center text-note text-muted-foreground">No checks are recorded yet</p>
          </div>
        ) : null}

        {/* Where it goes. */}
        <div className="min-w-0 max-lg:mt-4">
          <p
            className={cn(
              "flex h-[88px] items-end truncate pb-1 pl-[18px] font-cond font-semibold max-lg:h-auto max-lg:pl-0",
              nameSize(accepted?.releaseName ?? "Nothing yet"),
              !accepted?.deployed && "text-muted-foreground",
            )}
          >
            <span className="truncate" title={accepted?.releaseName}>
              {accepted?.deployed ? accepted.releaseName || accepted.revision || "Unnamed" : "Nothing yet"}
            </span>
          </p>
          <i aria-hidden="true" className="block h-[5px] bg-line" />
          <div className="bg-inset px-[18px] py-3">
            <p className="font-cond text-[32px] leading-9 font-semibold break-words">{stage}</p>
            <p className="text-(--text-secondary)">
              {accepted?.deployed ? "What runs there now" : "Nothing has been accepted there"}
              {data.targetCluster ? `, on ${data.targetCluster}` : ""}
            </p>
          </div>
        </div>
      </div>
    </section>
  )
}
