import { ExternalLink } from "lucide-react"

const DOCS = "https://paprikacd.github.io/paprika/docs"

export const docsHref = (page: string) => `${DOCS}/${page}/`

/** A page of Paprika's guide, with what the reader finds there. */
export function DocsLink({ page, children, note }: { page: string; children: string; note?: string }) {
  return (
    <a
      href={docsHref(page)}
      target="_blank"
      rel="noopener noreferrer"
      className="group block border-b border-rule py-[9px] text-foreground no-underline last:border-b-0 hover:no-underline"
    >
      <span className="flex items-center gap-[7px] text-name leading-[22px] font-medium text-(--text-link) group-hover:underline">
        {children}
        <ExternalLink aria-hidden="true" className="size-[15px] flex-none" strokeWidth={1.75} />
      </span>
      {note ? <span className="block text-(--text-secondary)">{note}</span> : null}
    </a>
  )
}
