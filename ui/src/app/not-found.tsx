import type { Metadata } from "next"

import { Nav } from "@/components/layout/nav"
import { LineState } from "@/components/line/line-state"
import { PageHead } from "@/components/line/page-head"
import { consoleButtonClass } from "@/components/ui/console-button"
import Link from "next/link"

export const metadata: Metadata = { title: "No such page" }

/** An address nothing answers to. It stands without the menu, so it says where to go instead. */
export default function NotFound() {
  return (
    <>
      <Nav />
      <main className="mx-auto w-full max-w-7xl px-4 py-12 sm:px-6">
        <PageHead title="There is no page here" line={false} />
        <LineState
          kind="error"
          className="mt-6"
          title="Nothing in Paprika has this address."
          action={
            <Link href="/dashboard/" className={consoleButtonClass("primary")}>
              Go to the overview
            </Link>
          }
        >
          The link may be old, or a letter in it may be wrong.
        </LineState>
      </main>
    </>
  )
}
