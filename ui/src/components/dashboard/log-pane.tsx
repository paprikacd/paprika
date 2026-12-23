import { cn } from "@/lib/utils"

/** Past this many lines, numbering them costs more than it helps. */
const MAX_NUMBERED = 3000

/** A log on the inset ground, one number per line. */
export function LogPane({ text, className }: { text: string; className?: string }) {
  const lines = text.replace(/\n$/, "").split("\n")
  const numbered = lines.length <= MAX_NUMBERED
  return (
    <div
      tabIndex={0}
      className={cn(
        "overflow-auto bg-inset px-[18px] py-3.5 font-mono text-note leading-[22px] text-log-text focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
        className,
      )}
    >
      {numbered ? (
        lines.map((line, index) => (
          <div key={index} className="flex gap-4">
            <span
              aria-hidden="true"
              className="w-6 flex-none text-right text-muted-foreground select-none"
            >
              {index + 1}
            </span>
            <span className="min-w-0 break-words whitespace-pre-wrap">{line}</span>
          </div>
        ))
      ) : (
        <pre className="m-0 whitespace-pre-wrap">{text}</pre>
      )}
    </div>
  )
}
