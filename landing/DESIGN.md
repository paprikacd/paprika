# Landing design system

The landing page uses the Paprika console's visual language: a technical instrument board for source, release, and cluster evidence. Keep product screenshots and configuration illustrations visibly distinct. Product captures on this page come from the real console connected to a local synthetic fleet; they do not represent customer deployments.

## Foundations

| Role | Value | Use |
| --- | --- | --- |
| Paper | `#f2f2f3` | Main background |
| White | `#ffffff` | Console captures and figure plates |
| Navy | `#1d2d3d` | Navigation, evidence, community, terminal |
| Steel | `#5980a6` | Accent and selected mechanisms |
| Steel dark | `#416180` | Readable actions and links on paper |
| Steel pale | `#e7f0f8` | Promotion chapter |
| Text | `#1d1f20` | Copy on light backgrounds |

The source of truth for tokens, type scales, and breakpoints is [`site.css`](site.css). Use Barlow for reading, Barlow Condensed for display and actions, and the system monospace stack for short technical labels. Keep square corners, restrained rules, and visible keyboard focus. Do not add fabricated status values, adoption metrics, customer logos, or testimonials to fill space.

## Visual grammar

Use recognizable software entities: Git revision cards, Application configuration, container Jobs, rendered manifests, Release records and Kubernetes resource stacks. Depth and light should help separate these entities. A decorative machine must not carry product meaning that is only recoverable from its caption.

The delivery sections tell four distinct stories, each with one primary figure. The separate Charts chapter below is a public, interactive showcase rather than another delivery diagram:

| Story | Diagram | Meaning |
| --- | --- | --- |
| Deployment | `diagrams/deployment.svg` | Application source resolves a revision; an optional Pipeline executes configured work; a Release renders and applies resources; health and sync observations return from the target. Stage/cluster is target configuration. |
| Pipeline | `diagrams/pipeline-running.svg`, `pipeline-blocked.svg` | Container step dependencies, bounded parallel work, and a failed prerequisite preventing a dependent step from running. Outputs are declared references. |
| Promotion | `diagrams/promotion.svg` | Separate management-cluster Application records select distinct workload targets. Verification Jobs run on the management cluster against the upstream environment. Production can retain its accepted Release while a candidate awaits approval. |
| Resource evidence | `diagrams/evidence.svg` | A synthetic desired manifest and live object differ in a field. Sync comparison and health assessment remain distinct. |

Each figure has a purpose-built mobile composition. Keep labels as native SVG text and supply adjacent HTML explanation and useful alt text. The static diagrams use Anatomy isometric primitives; their generator, license notice and product semantics live in [`diagrams/`](diagrams/README.md). No moving 3D geometry is introduced by these figures.

The earlier routing table, stage lift, environment conveyor, comparator and release press remain in the repository as previous explorations. They are no longer embedded in the landing page. Do not reintroduce multiple promotion metaphors or imply that an image/package travels between environment clusters.

## Gamma components and effects

The maintained Gamma MCP implementations of MorphTabs, SpotlightSurface and ProgressStack inform [`gamma-ui.js`](gamma-ui.js) and [`gamma-ui.css`](gamma-ui.css). These small vanilla adaptations use Paprika's tokens and do not add a React runtime. Preserve the source provenance and contracts in [`docs/design/gamma-provenance.md`](../docs/design/gamma-provenance.md).

- Tabs change readable explanatory panels, with a moving underline and short directional entrance for pointer input. Keyboard selection is immediate and uses Left/Right, Home and End.
- Spotlight surfaces add a local pointer highlight behind meaningful copy and native actions. Keyboard focus gets a centered equivalent; touch keeps normal scrolling.
- Process cards explain clearly labelled illustrative states. They do not simulate live telemetry, percentages or deployment progress.
- Reduced motion removes movement. Content stays readable if JavaScript fails or is disabled. Hover must never reveal the only explanation or action.

The page's versioned local stylesheet URLs prevent a newly published HTML page from using a previous cached layout. Bump the version suffix when changing these layout contracts.

## Imagegen direction

The built-in image generation tool produced [`gamma-delivery-vision.png`](../docs/design/gamma-delivery-vision.png) as an inspiration board. Its upright document cards, target islands, Pod stacks and quiet construction grid informed the native implementation. The generated board is design reference material and is not served as a factual product diagram. The full prompt and tool mode are recorded in [`gamma-imagegen-brief.md`](../docs/design/gamma-imagegen-brief.md).

## Install and agent onboarding

The CLI download hub uses native SVG platform motifs on dimensional plates, direct version-pinned macOS and Linux archives, architecture labels, checksums and an all-releases route. The Windows plate explicitly states that no native release is published. It must never imply an available `.exe`, MSI, PowerShell installer, or tested WSL route without new release evidence. The automatic shell installer remains separate from installing the Kubernetes operator.

The Skills & MCP section presents the one repository-shipped Paprika operations skill and three client routes: Codex, Claude Code and other remote HTTP MCP clients. Every self-hosted example uses the clearly labelled `https://paprika.example.com/mcp` placeholder. The bundled plugin's hosted-fleet default is stated separately. Showing these options does not enable the server or change account permissions.

Gamma CopyField's integrated action/recovery pattern informs the command surfaces; the existing clipboard implementation supplies fallback selection and avoids taking focus after asynchronous completion. Gamma DisclosureStack's visual pattern is adapted to native `<details>` elements for capability descriptions. Preserve selectable code, pending/success/failure feedback, named copy controls, and the read/write scope distinction.

## Captured console tour

[`tour.html`](tour.html) follows one synthetic Application through inventory, Overview target health, Application detail, its Kubernetes resource hierarchy and resource logs. The UI images come from the real compiled console connected to `test/fleetconsole`; the surrounding navigation is a guided capture viewer. Its highlighted targets advance the tour. Controls drawn inside the captures are not live controls. Keep that distinction visible, including on narrow screens and in the enlarged-image dialog.

The example `team-00/checkout-service` is healthy and synced now. Its synthetic workload logs replay an earlier dependency failure and recovery. Preserve that sequence across the app state, resource manifests, events, health history and log timestamps. Never turn it into an active incident through copy or decorative status badges. Capture provenance and refresh instructions live in [`docs/design/synthetic-tour.md`](../docs/design/synthetic-tour.md).

Use steel focus plates and restrained amber attention cues, a changing screenshot composition, readable narrative and fixed five-step progress. Keep native Previous/Next/Replay actions, keyboard Left/Right/Home/End navigation, a zoomable image and all five readable stages when JavaScript is disabled. Images remain selectable evidence; they must not introduce speculative product features.

## Content and review

Check claims against the current [feature list](../docs/features.md), [getting-started guide](../docs/getting-started.md), [Pipeline guide](../docs/guides/pipelines.md), and [promotion guide](../docs/guides/environment-promotion.md). A Pipeline is optional for a Release. Staged promotion is a configured link between separate Applications.

Run `bash hack/test-landing-install.sh` from the repository root after editing install copy or markup. Review desktop and 390px layouts, keyboard navigation, horizontal console capture scrolling, reduced motion, no-JavaScript content, tab interactions, and all four diagram stories before publishing. The static page is deployed from `landing/` by `.github/workflows/gh-pages.yml` after a merge to `master`.

## Public chart showcase

The **Charts** landing chapter is the public home for the full interactive chart catalogue and 26 synthetic dashboard lenses. The source remains in `ui/packages/insights/lab`, importing the canonical Insights chart renderers; the GitHub Pages workflow builds it and publishes the generated assets beneath `/paprika/charts/`. Do not clone chart implementations into marketing HTML or import the standalone showcase into the authenticated Next.js console.

The landing chapter uses the existing technical-instrument palette, Barlow typography, thin navy/steel rules and visible focus treatment. Keep one lazy-loaded frame, a compact row of deep-linked representative studies, a direct full-screen link, and factual prose describing the synthetic fixture data. The complete chart/navigation experience belongs to the nested gallery. At narrow widths its own scrolling is expected; the full-screen link is the accessible escape hatch.

**Product separation:** The authenticated Insights app is for connecting providers, building, saving and operating dashboards. Existing importable starter templates remain a builder function, not a marketing demo destination. Site links to the chart gallery and the demo console must resolve on the GitHub Pages origin, not assume the authenticated console is hosted on the same domain.

## Live demo console

The **Dashboards** landing chapter opens the product's own Insights console in example mode, published as static files beneath `/paprika/demo/` (owner decision, 2026-12-01: the landing page renders the demo library with the real console). `hack/build-landing-demo.mjs` builds `ui/` with the Pages base path and copies only the Insights route and its assets; no other console route is published, because the rest needs a control plane. The demo opens the sample workspace: the repository examples and the service overview. It answers every query from fixtures in the bundle and keeps a visitor's edits in their browser. The console's API paths (`/auth`, `/api`) are outside this site, so the demo page answers them itself: "no sign-in configured" for the one request the console makes when it starts, and "not available" for any other. No request leaves the site, and the demo's client has no server-side dry run.

The chapter reuses the chart showcase's stage: a row of representative dashboards, one frame, a caption and a full-screen link, then a list of every example dashboard in the demo. Three rules are specific to it:

- **The frame loads from script, never from markup.** The console is about 7 MB of application. `dashboard-demo.js` loads it when the chapter is near the viewport; without JavaScript the chapter shows a plain link in the frame's place.
- **Every dashboard in the demo is listed, and nothing else.** `hack/verify-landing-demo.mjs` compares the chapter's links, its stated count and each stated widget count with the example library, and holds the demo to a size budget.
- **Say what each example is.** Sample data is labelled; a caption names the widgets or the source that was reproduced, not an outcome the sample data cannot support.
- **It opens dark, and one click switches it.** The site around the frame is dark, so a visitor who has chosen nothing gets the dark console (owner decision, 2026-12-01). The top bar and the chart browser each carry a single button that switches between dark and light, and the choice is kept in that browser. The demo page paints the dark ground before the console's scripts have loaded. The product itself still follows the system setting.
- **The chart browser is one more tab.** The **Chart types** tab opens the console's chart browser (`?view=charts`) in the same frame. The verifier checks that the chapter's stated number of chart types is the number the browser lists.

The chapter leads with the Storefront dashboards and the three domain studies, because their sample data is the most telling: it follows the day and the week, and a rush, a release or an incident shows on every chart it touches (owner request, 2026-12-01: the earlier demo dashboards were "really boring", and so was a first pass that only gave them smoother lines). Their layouts follow the widget lab's reference studies.

## Documentation and engineering articles

The public website uses **Persuade** mode on the product landing and **Read** mode
on `/docs/` and `/blog/`. These reading surfaces extend the existing Barlow,
Barlow Condensed, paper, navy and steel system through `content.css`; do not
copy the authenticated console's independent Insights theme into them.

Keep product navigation short and expose Docs and Blog directly. The landing's
task links lead to first-Application installation, environment promotion and
real-data dashboard examples. Engineering article links come from the same
manifest as the blog index, feed and sitemap.

`content/site.json` selects canonical repository Markdown for publication.
Documentation remains in `docs/` or the relevant plugin README. Blog articles
live in `content/blog/`. `build-content.mjs` renders static pages with a clear
title, readable line lengths, source links, section navigation and local links
where a reference is published. Undisplayed implementation plans and private
deployment runbooks must not be swept into the public navigation automatically.

The guide layout keeps a quiet sidebar, a readable central article and a table
of contents. On narrow screens, the contents disclosure precedes the article
and the documentation index remains reachable from navigation. Code and tables
scroll within their own region. Text, links and the complete directory work
without JavaScript; search and code-copy controls enhance them. Search needs a
clear action, results feedback, no-results guidance and a useful fetch-failure
message. Preserve keyboard focus and do not animate reading content into view.

Each public page has a canonical URL and social metadata; guides and articles
have matching structured data and breadcrumbs. Use real publication dates and
omit unknown update dates. The project site lives under `/paprika/`, so a robots
file in that path cannot govern the host. The generated sitemap describes the
actual public routes; it is not evidence of indexing or rankings.

Every guide and blog post has a relevant conceptual illustration after its
opening paragraph. `content/site.json` owns the image, dimensions, alt text and
visible caption; the same primary image supplies Article/TechArticle schema,
WebPage `primaryImageOfPage`, Open Graph and Twitter previews. Keep the full-size
link available without JavaScript. Related articles may share a diagram when
its mechanism is relevant to both; a generic console preview is not an article
illustration.

`article-images/` contains crawlable PNGs and editable sources. The renderer in
`hack/render-article-images.mjs` exports separate desktop and mobile compositions
from documented behavior, including the existing delivery diagrams. Do not
crop away labels to make a phone image. Preserve source attribution and never
present conceptual flows, example traffic weights or synthetic resource states
as production evidence. Regenerate PNGs after editing their sources; browser
verification must decode every image at both viewport sizes and compare the
visible figure with its structured data.
