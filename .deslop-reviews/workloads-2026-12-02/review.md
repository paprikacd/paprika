# Workloads console review

The review uses the fleet console’s Blueprint design system and the implemented Rollouts screen. Both captures use the same two Kubernetes records, light theme and production-export route. Desktop is 1440 × 900 and touch is 390 × 844 with device scale 1. The selected workload has a 500m CPU request, a 256Mi memory request and one provider sample. Its observed CPU is 0 mCPU, memory is unreported, and the cumulative charge is AUD 0.0015. The second workload failed placement. The gallery uses a replay of these records. The browser’s live write test creates a separate, uniquely named workload.

## Findings and retests

| ID | Impact | Before | After and retest |
| --- | --- | --- | --- |
| W1 | Medium | The fleet toolbar extended the 390px document to 398px. | Mobile scope has an accessible disclosure. All eight narrow captures fit 390px including neighboring Rollouts. |
| W2 | Medium | The clickable workload label was 20px tall. Provider identity disappeared on touch. | The control fills the row. Its measured height is 58px on desktop and 76px on touch. Provider identity is visible beside the workload on touch. |
| W3 | High | Mobile selection scrolled into a stacked inspector. The failed view started at scroll position 611px. | Selection opens an inspector at the top. Inventory restores the selected row’s keyboard focus and scroll position. |
| W4 | Medium | Run and terminate appeared below usage and conditions. The desktop run action began at y=797. A failed workload required scrolling to find the rejection. | Lifecycle actions sit below identity at y=246 on desktop. The failed mobile view shows the rejection reason before tabs, with its action at y=242. |
| W5 | Medium | Four large count panels displaced the primary inventory and offered no route into exceptions. | Inline counts keep the inventory in view. Needs attention filters the two records to the one failed workload. |
| W6 | Medium | The brand asset requested from a base-path deployment did not resolve. | The production export resolves the mark under its deployment prefix. The desktop captures show the rendered mark. |
| W7 | Medium | The shared primary action and sidebar wordmark had weak contrast on their surfaces. | The primary action increases from 3.71:1 to 5.78:1 with white text. The wordmark uses the navigation foreground. |
| W8 | High | The narrow command trigger lacked an accessible name. | The same labeled command trigger opens on narrow and desktop layouts. Workloads is available as a keyboard palette destination. |
| W9 | Medium | The two query controls could diverge, and filtered-empty inventory had no local recovery action. | The URL owns the text query. Clearing inventory filters restores the rows. Retry, loading and genuinely empty data each have a distinct state. |

Baseline findings numbered nine. The visual round closed nine, including both high-impact findings, with zero open visual regressions. On a live cluster, an additional timing check found a newly provisioned workload could show its previous phase for a full fleet polling interval. The inventory now polls transitional workloads at the 15-second focused interval and stable workloads at the 60-second fleet interval.

## Coverage

| Lens | Evidence |
| --- | --- |
| Unslop | Replaced decorative count cards with actionable counts. Removed the redundant selection prompt and kept operator-facing units and failure reasons. |
| Impeccable | Matched the desktop and mobile primary flow, disclosure, focus, touch, color contrast, empty state, error and retry. The route scan returned an empty findings array before and after. |
| GPT Taste | Compared both layouts with the actual fleet shell. Preserved Barlow, navy navigation, steel actions, square boards and aligned table columns. |
| Design Taste Frontend | Compared the browser render to both concepts. Checked hierarchy, native labels, narrow wrapping, row hit areas and keyboard navigation. |
| Vercel React Best Practices | Checked query ownership, subscriptions, bounded polling, hidden detail fetches and state rendering. |
| Vercel Composition Patterns | Traced selection and actions through the inventory, inspector, shared shell and native dialog. A shared URL query drives both search inputs and the inspector owns its tab state. |

Run the browser capture with the exported UI and `node ui/e2e/workloads-review.mjs`. The complete UI suite ran with `vitest run --maxWorkers=6 --testTimeout=15000`. The build used `next build --webpack`. TypeScript and ESLint also ran. Files named `capture.json` record route, font, document width, row position, scroll, focus and overflow for each PNG. Chromium used a desktop viewport and an emulated touch viewport. Device hardware and production sign-in were outside this fixture.

[Open the comparison gallery](index.html) · [Design directions and prompts](directions/notes.md) · [Chromium verification](https://github.com/paprikacd/paprika/actions/runs/46781907916)

## Live container acceptance

On two independent disposable Kind clusters, Chromium created a workload through the console. An in-cluster Paprika agent applied the Pod. The kubelet supplied the Pod UID, runtime container ID and image digest. Three browser-submitted runs returned a unique echo string, the workload Pod hostname and a deliberate exit code of 1. The test compared each run to the same container ID and exposed its result in the console. After a UI termination, the verifier observed both the Sandbox and the Pod disappear and then confirmed the private Kind cluster was gone.

[First run](https://github.com/paprikacd/paprika/actions/runs/46788868821) · [Second run and gallery verification](https://github.com/paprikacd/paprika/actions/runs/46790147733) · [Runtime receipt](live-agent/agent-receipt.json) · [Desktop](live-agent/workloads-1440.png) · [Mobile](live-agent/workloads-390.png)

The Kind agent run leaves provider usage unreported. The comparison gallery uses the separately recorded local usage fixture. Hosted Agent37 execution is pending authenticated access to a funded workspace.

A separate local Micropod guest ran Kubernetes 1.37.0 with a fresh API server and etcd. The Workloads console test, local Sandbox lifecycle, interrupted dispatch and replacement Pod protection all passed. The cold-start fixture waits until its namespace roles are visible to the authorizer before submitting its first write.
