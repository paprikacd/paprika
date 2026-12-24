# Landing design system

Three kinds of page live here, each with its own stylesheets: the front page and the Insights demo ("one line", in [`line/`](line/)), the captured console tour (`tour.html`, `site.css`, `gamma-ui.*`), and the documentation and blog (`content.css`).

## One line

The front page is one route through one fleet. A commit enters on the left, and the black line it travels on runs down the whole page: through each section's stop, round the fork in the pipelines, up to the gate an agent needs opened, and home in the footer. Around the line stands the fleet: a field of blocks, each one a workload. The parts of the picture mean something, so keep their meaning when you change them:

| In the picture | On the page |
| --- | --- |
| The line | The release route: solid where it has been, hollow where it is still to go |
| The red stop | Where the release is now. One per picture |
| A block | One workload. It lights red when it runs the new release |
| The share of lit blocks | The canary's share of traffic, step by step |
| The wall and its gate | `paprika:write`: shut until you open it |

- **Colour and type** are the console's Signal Line tokens, in [`line/tokens.css`](line/tokens.css): ink and paper, one paprika red for what is live, Barlow Condensed for display, Barlow to read, JetBrains Mono for things you type. Light and dark are one state, `<html data-theme>`, kept in the browser.
- **Each fact once.** One heading, one lead and one picture that carries the point. No card grids, badges or repeated calls to action.
- **Motion is slow and slight**: a current of light passes over the blocks, the way wind passes over grass. It stops for readers who ask for less motion. Never make motion carry information.
- **Charts are the product's own.** The page never draws a look-alike: what hangs on it is a console widget, running on sample data.
- **Only what Paprika does today.** Check every sentence against the code before you change it, and label examples as sample data. Things in preview say so.

### How it is put together

| File | What it does |
| --- | --- |
| `index.html`, `insights.html` | The pages, written by hand. Examples stand in their first state; controls that need a script are `.js-only` |
| `line/base.css`, `home.css`, `wall.css`, `insights.css` | The shared frame, the front page, the chart wall and the demo |
| `line/scene.js` | Named states in the markup: `data-scene`, `data-set-scene`, `data-when`, `data-states` |
| `line/rollout.js`, `agents.js` | The examples with logic of their own. Each has a plain function that the tests call and a small part that draws it |
| `line/fleet.js` | Every picture: five scenes, one WebGL engine. `<div data-fleet="share">` gets a canvas, and `steer()` sets the canary's share or opens the gate |
| `line/art/` | The logo, and a still of each scene for browsers without a graphics card, WebGL or scripts |
| `line/catalogue.mjs`, `render.mjs` | Which charts hang on the wall, in which order and size, and the tiles that `build-content.mjs` puts in the page |
| `line/wall.js` | The wall: masonry, filters, looks and the large view |
| `line/insights.js` | The six live dashboards of the demo |

The charts come from `ui/packages/insights/lab/src/wall/`: a module that draws the console's widgets, and whole dashboards through its embed viewer, into boxes the page hands it. `hack/build-landing-with-charts.sh` builds it into `line/charts/`. It loads when a reader comes near the wall, never with the page, and `hack/verify-landing-charts.mjs` holds it to a size budget. It brings Tailwind's base styles held to the charts (`reset.css`), so neither side restyles the other.

The wall shows each type in the console's chart browser once. When a type is added there, `hack/verify-landing-charts.mjs` fails until it has an entry in `catalogue.mjs`. The order matters: `pack()` hangs each tile where it fits highest, and `line.test.mjs` fails when an order leaves holes.

After changing a scene in `fleet.js`, draw its stills again with `hack/render-landing-fleet.py`. Opened straight from this folder, the front page shows a link where the chart wall goes; the assembled site has the wall. Stylesheet and script addresses carry a version (`?v=line-2`): raise it when the markup and the styles change together.

## Install and agents

The install section shows the Helm command for the operator first, then the command line installer, then how to check both. Addresses in examples are always `https://paprika.example.com`. Copy buttons say what happened, fall back to a selection when the clipboard is refused, and never take the keyboard's place. `hack/test-landing-install.sh` holds the exact commands.

## The gallery and the demo console

The full chart catalogue is built from `ui/packages/insights/lab` and published beneath `/paprika/charts/`. The product's own Insights console, in example mode, is published beneath `/paprika/demo/` (`hack/build-landing-demo.mjs`): only the Insights route, answering every query from fixtures in the bundle, and with no request leaving the site. It opens dark until a visitor picks a side.

`insights.html` is the way in: six dashboards live in the page, in the console's read-only viewer, then a link to every example dashboard in the console. `hack/verify-landing-demo.mjs` compares that list, its count and each stated widget count with the example library, and holds the demo to a size budget. Links to both must resolve on the GitHub Pages origin; never assume that the signed-in console is on the same domain.

## Captured console tour

[`tour.html`](tour.html) follows one synthetic Application through inventory, Overview target health, Application detail, its Kubernetes resource hierarchy and resource logs. The UI images come from the real compiled console connected to `test/fleetconsole`; the surrounding navigation is a guided capture viewer. Its highlighted targets advance the tour. Controls drawn inside the captures are not live controls. Keep that distinction visible, including on narrow screens and in the enlarged-image dialog.

The example `team-00/checkout-service` is healthy and synced now. Its synthetic workload logs replay an earlier dependency failure and recovery. Preserve that sequence across the app state, resource manifests, events, health history and log timestamps. Never turn it into an active incident through copy or decorative status badges. Capture provenance and refresh instructions live in [`docs/design/synthetic-tour.md`](../docs/design/synthetic-tour.md).

Use steel focus plates and restrained amber attention cues, a changing screenshot composition, readable narrative and fixed five-step progress. Keep native Previous/Next/Replay actions, keyboard Left/Right/Home/End navigation, a zoomable image and all five readable stages when JavaScript is disabled. Images remain selectable evidence; they must not introduce speculative product features.

## Content and review

Check claims against the code, the [feature list](../docs/features.md), the [getting-started guide](../docs/getting-started.md), the [Pipeline guide](../docs/guides/pipelines.md) and the [promotion guide](../docs/guides/environment-promotion.md).

Run `npm test --prefix landing` and `bash hack/test-landing-install.sh` after editing copy or markup. Before publishing, look at both pages in light and dark at 1440 and 390 pixels, with the keyboard, with less motion and without JavaScript; `verify-browser.mjs` does the same in Chromium and keeps its pictures. The site is published from `landing/` by `.github/workflows/gh-pages.yml` after a merge to `master`.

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
