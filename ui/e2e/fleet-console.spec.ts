import {
  expect,
  test as base,
  type Locator,
  type Page,
  type Request,
  type TestInfo,
} from "@playwright/test"

// The same port playwright.config.ts gives the fixture.
const baseURL = `http://127.0.0.1:${process.env.PAPRIKA_FLEET_UI_PORT ?? "3100"}`
const keyboardProject = "chromium-keyboard-only"
const projectKey = "team-00/payments"
const fuzzyApplication = "team-00/checkout-service"

type EventAuditFixtures = {
  eventAudit: void
}

const test = base.extend<EventAuditFixtures>({
  eventAudit: [
    async ({ page }, use) => {
      const eventRequests: string[] = []
      const recordRequest = (request: Request) => {
        if (new URL(request.url()).pathname === "/events") {
          eventRequests.push(request.url())
        }
      }

      page.on("request", recordRequest)
      await use(undefined)
      page.off("request", recordRequest)

      expect(
        eventRequests,
        "the compiled console must never request the unauthorised legacy event stream",
      ).toEqual([])
    },
    { auto: true },
  ],
})

test("serves the compiled shell with exact links that all resolve", async ({ page }) => {
  await page.goto("/dashboard/applications")

  await expect(page.getByRole("heading", { level: 1, name: "Applications" })).toBeVisible()
  const navigation = page.getByRole("navigation", { name: "Fleet sections" })
  const expectedLinks = [
    ["Overview", "/dashboard/"],
    ["Applications", "/dashboard/applications/"],
    // The section you are in opens its smaller stops; the others stay shut.
    ["All applications", "/dashboard/applications/"],
    ["Application sets", "/dashboard/applicationsets/"],
    ["Workloads", "/dashboard/workloads/"],
    ["Compute", "/dashboard/compute/"],
    ["Fleet map", "/dashboard/map/"],
    ["Stream", "/dashboard/stream/"],
    ["Insights", "/dashboard/insights/?panel=dashboards"],
    ["Intelligence", "/dashboard/pipelines/intelligence/"],
    ["Pipelines", "/dashboard/pipelines/"],
    ["Rollouts", "/dashboard/rollouts/"],
    ["Release trains", "/dashboard/release-trains/"],
    ["Sync & diff", "/dashboard/diff/"],
    ["Repositories", "/dashboard/repositories/"],
    ["Templates", "/dashboard/templates/"],
    ["Clusters", "/dashboard/clusters/"],
    ["Observability", "/dashboard/observability/"],
    ["Your access", "/dashboard/access/"],
    ["Connected agents", "/dashboard/agents/"],
  ] as const

  // The rail carries these destinations, in this order, and nothing else:
  // an extra, missing or reordered entry fails here.
  await expect
    .poll(() =>
      navigation
        .getByRole("link")
        .evaluateAll((links) => links.map((link) => link.getAttribute("href"))),
    )
    .toEqual(expectedLinks.map(([, href]) => href))
  for (const [name, href] of expectedLinks) {
    await expect(navigation.getByRole("link", { name, exact: true })).toHaveAttribute("href", href)
  }

  // The nav no longer carries disabled placeholders, so the guarantee that
  // clause bought — no dead entries in the rail — is asserted directly: every
  // href must be served by a compiled route of its own. The export routes any
  // unknown extensionless path to the application shell with a 200, so the
  // shell is fetched first and used as the negative control.
  const notFound = await page.request.get("/dashboard/not-a-compiled-route/")
  expect(notFound.status()).toBe(200)
  const shell = await notFound.text()

  for (const [name, href] of expectedLinks) {
    const response = await page.request.get(href)
    expect(response.status(), `${name} → ${href} must be served`).toBe(200)
    expect(
      await response.text(),
      `${name} → ${href} must be a compiled route, not the not-found shell`,
    ).not.toBe(shell)
  }
})

test("applies a namespaced project facet and typo-tolerant application search", async ({
  page,
}, testInfo) => {
  // Project is scoped from the console header, and its options are the server's
  // project facet buckets. They are labelled by name alone, so the run is
  // namespaced to team-00 first: exactly one `payments` bucket is then on
  // offer, and choosing it must still write the namespaced key.
  await page.goto("/dashboard/applications?view=table&namespace=team-00")
  await expect(page.getByRole("table", { name: "Applications" })).toBeVisible()
  const sentinel = page.getByTestId("fleet-load-more-sentinel")
  await expect(sentinel).toContainText("21 loaded / 21 indexed")

  // The three scopes sit behind one control in the top bar.
  await activate(page, page.getByRole("button", { name: /^Fleet scope/ }), testInfo)
  // The page's own "Group by" can read "Project" too, so look inside the control.
  const projectScope = page.getByRole("dialog", { name: "Fleet scope" }).getByRole("combobox", { name: "Project" })
  await expect(projectScope).toHaveCount(1)
  await activate(page, projectScope, testInfo)
  const projectOption = page.getByRole("option").filter({ hasText: /^payments/ })
  await expect(projectOption).toHaveCount(1)
  await chooseOption(page, projectOption, testInfo)

  await expect.poll(() => queryValues(page, "project")).toEqual([projectKey])
  await expect(sentinel).toContainText("9 loaded / 9 indexed")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog", { name: "Fleet scope" })).toHaveCount(0)

  // Every filter sits behind one control. An entry's count is what selecting it
  // yields — facets are self-excluding — so the count printed on it is asserted
  // against the scope it produces, and toggling it off must give the project
  // scope back.
  await activate(page, page.getByRole("button", { name: "Filter", exact: true }), testInfo)
  const rolloutChip = page
    .getByRole("group", { name: "Filters", exact: true })
    .getByRole("button", { name: /^Paused, \d+ applications$/ })
  await expect(rolloutChip).toHaveCount(1)
  const chipLabel = await rolloutChip.getAttribute("aria-label")
  const chipCount = Number(/^Paused, (\d+) applications$/.exec(chipLabel ?? "")?.[1])
  expect(chipCount).toBeGreaterThan(0)
  expect(chipCount).toBeLessThan(9)

  await activate(page, rolloutChip, testInfo)
  await expect.poll(() => queryValues(page, "rollout")).toEqual(["paused"])
  await expect(rolloutChip).toHaveAttribute("aria-pressed", "true")
  await expect(sentinel).toContainText(`${chipCount} loaded / ${chipCount} indexed`)

  await activate(page, rolloutChip, testInfo)
  await expect.poll(() => queryValues(page, "rollout")).toEqual([])
  await expect(sentinel).toContainText("9 loaded / 9 indexed")

  const search = page.getByRole("searchbox", {
    name: "Filter applications by name, project, cluster or revision",
  })
  await enterText(page, search, "checkout servce", testInfo)
  await expect.poll(() => queryValue(page, "q")).toBe("checkout servce")

  await expect(page.getByRole("row", { name: fuzzyApplication })).toBeVisible()
  await expect(sentinel).toContainText("1 loaded / 1 indexed")
})

test("preserves URL state through Treemap, Matrix, and Table with keyboard selection", async ({
  page,
}, testInfo) => {
  const initialQuery = new URLSearchParams({
    project: projectKey,
    health: "healthy",
    q: "checkout service",
    view: "treemap",
  })
  await page.goto(`/dashboard/applications?${initialQuery.toString()}`)

  const treemap = page.getByRole("application", { name: "Fleet treemap" })
  await expect(treemap).toBeVisible()
  await expect(treemap).toHaveAttribute(
    "data-motion",
    testInfo.project.name === "chromium-reduced-motion" ? "reduced" : "enabled",
  )

  await tabTo(page, treemap)
  await page.keyboard.press("Home")
  await expect(page.getByRole("status", { name: "Treemap selection" })).toContainText("checkout-service")

  const selected = queryValue(page, "selected")
  await activate(
    page,
    page.getByRole("button", { name: "Show Matrix view" }),
    testInfo,
  )
  await expect(page.getByRole("table", { name: "Fleet matrix" })).toBeVisible()
  await expectQueryState(page, {
    project: projectKey,
    health: "healthy",
    q: "checkout service",
    selected,
    view: "matrix",
  })

  await activate(
    page,
    page.getByRole("button", { name: "Show Table view" }),
    testInfo,
  )
  await expect(page.getByRole("table", { name: "Applications" })).toBeVisible()
  await expectQueryState(page, {
    project: projectKey,
    health: "healthy",
    q: "checkout service",
    selected,
    // The table is the default view, so the address does not name it.
    view: null,
  })
  const applicationRow = page.getByRole("row", { name: fuzzyApplication })
  await expect(applicationRow).toBeVisible()
  await activate(page, applicationRow, testInfo)
  await expect(page).toHaveURL(/\/dashboard\/application\/?\?namespace=team-00&name=checkout-service/)
  await expect(page.getByRole("heading", {name: "checkout-service", exact: true})).toBeVisible()
  if (testInfo.project.name === keyboardProject) {
    // Sections stand in groups. Tab enters the one that is open, then the arrows
    // walk all of them in order, whether their group is open or not.
    await tabTo(page, page.getByRole("tab", {name: "Overview", exact: true}))
    await page.keyboard.press("ArrowRight")
    await page.keyboard.press("ArrowRight")
  } else {
    await activate(page, page.getByRole("button", {name: /^Runtime, /}), testInfo)
    await activate(page, page.getByRole("tab", {name: "Health", exact: true}), testInfo)
  }
  await expect(page.getByRole("tab", {name: "Health", exact: true})).toHaveAttribute("aria-selected", "true")
  await expect(page.getByRole("heading", {name: "Right now", exact: true})).toBeVisible()
})

test("loads the next cursor page without replacing existing applications", async ({
  page,
}, testInfo) => {
  await page.goto("/dashboard/applications?view=table")

  const sentinel = page.getByTestId("fleet-load-more-sentinel")
  await expect(sentinel).toContainText("100 loaded / 250 indexed")
  await activate(
    page,
    page.getByRole("button", { name: "Load 100 more applications" }),
    testInfo,
  )
  await expect(sentinel).toContainText("200 loaded / 250 indexed")
})

test("keeps the fleet-wide instrument summary truthful and readable on desktop and mobile", async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto("/dashboard")
  const strip = page.getByRole("region", { name: "Fleet signals" })
  await expect(strip).toBeVisible()
  await expect(strip).toHaveAttribute("aria-busy", "false")
  await expect(strip.locator("[data-fleet-signal]")).toHaveCount(4)
  await expect(strip).toContainText("Whole fleet, not narrowed by filters")
  await expect(strip.getByText("Applications", { exact: true })).toBeVisible()
  await expect(strip.getByText("Healthy", { exact: true })).toBeVisible()
  await expect(strip.getByText("Moving", { exact: true })).toBeVisible()
  await expect(strip.getByText("Need you", { exact: true })).toBeVisible()
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width < 600 ? 844 : 900 })
    // The strip redraws to its new width a frame after the window changes.
    await expect.poll(
      () => strip.evaluate(element => element.scrollWidth - element.clientWidth),
      { message: "signal strip overflow at viewport " + width },
    ).toBeLessThanOrEqual(1)
    const geometry = await strip.evaluate(element => {
      const rect = element.getBoundingClientRect()
      return {
        left: rect.left, right: rect.right,
        cells: [...element.querySelectorAll("[data-fleet-signal]")].map(cell => {
          const bounds = cell.getBoundingClientRect()
          const value = cell.querySelector("[aria-label]")?.getBoundingClientRect()
          return { left: bounds.left, right: bounds.right, numberLeft: value?.left, numberRight: value?.right }
        }),
      }
    })
    for (const cell of geometry.cells) {
      expect(cell.left).toBeGreaterThanOrEqual(geometry.left - 1)
      expect(cell.right).toBeLessThanOrEqual(geometry.right + 1)
      expect(cell.numberLeft).toBeGreaterThanOrEqual(cell.left - 1)
      expect(cell.numberRight).toBeLessThanOrEqual(cell.right + 1)
    }
    await testInfo.attach("fleet-signals-" + width + "px", {
      body: await strip.screenshot({ animations: "disabled" }),
      contentType: "image/png",
    })
  }
})

test("opens a real Application deep link from highest-impact attention", async ({
  page,
}, testInfo) => {
  await page.goto("/dashboard")

  // "Needs you" is the server-ranked (`sort=impact`) window, worst first.
  const attention = page.getByRole("region", { name: "Needs you", exact: true })
  const applicationLink = attention.getByRole("listitem").first().getByRole("link").first()
  await expect(applicationLink).toBeVisible()
  const href = await applicationLink.getAttribute("href")
  expect(href).toBeTruthy()

  const destination = new URL(href!, baseURL)
  const applicationName = destination.searchParams.get("name")
  const namespace = destination.searchParams.get("namespace")
  expect(applicationName).toBeTruthy()
  expect(namespace).toBeTruthy()

  await activate(page, applicationLink, testInfo)
  await expect(page).toHaveURL(destination.toString())
  await expect(page.getByRole("heading", { level: 1, name: applicationName! })).toBeVisible()
  await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toContainText(
    applicationName!,
  )
  // The "Current Phase" card became the journey on the line: the same lifecycle
  // phase read, so the deep link still has to land on a rendered detail rather
  // than an empty shell.
  await expect(page.getByRole("heading", { name: /^The way to / })).toBeVisible()
  await expect(
    page.getByRole("heading", { name: "Application not found", exact: true }),
  ).toHaveCount(0)
})

test("redirects the legacy applications hash to the dedicated inventory", async ({ page }) => {
  await page.goto("/dashboard#applications")

  await expect(page).toHaveURL(`${baseURL}/dashboard/applications/`)
  await expect(page.getByRole("heading", { level: 1, name: "Applications" })).toBeVisible()
})

async function activate(
  page: Page,
  target: Locator,
  testInfo: TestInfo,
  key: "Enter" | "Space" = "Enter",
) {
  const locator = target.first()
  await expect(locator).toBeVisible()
  if (testInfo.project.name !== keyboardProject) {
    await locator.click()
    return
  }

  await tabTo(page, locator)
  await page.keyboard.press(key)
}

/**
 * Commits one option of an open listbox. A listbox is arrow-driven rather than
 * tab-driven, so the keyboard-only project cannot reach it through `activate`.
 */
async function chooseOption(page: Page, option: Locator, testInfo: TestInfo) {
  const locator = option.first()
  await expect(locator).toBeVisible()
  if (testInfo.project.name !== keyboardProject) {
    await locator.click()
    return
  }

  for (let attempt = 0; attempt < 250; attempt += 1) {
    if (await locator.evaluate((element) => element.hasAttribute("data-highlighted"))) {
      await page.keyboard.press("Enter")
      return
    }
    await page.keyboard.press("ArrowDown")
  }
  throw new Error("keyboard navigation did not reach the requested option")
}

async function enterText(page: Page, target: Locator, value: string, testInfo: TestInfo) {
  const locator = target.first()
  await expect(locator).toBeVisible()
  if (testInfo.project.name !== keyboardProject) {
    await locator.fill(value)
    return
  }

  await tabTo(page, locator)
  await page.keyboard.press("Control+A")
  await page.keyboard.type(value)
}

async function tabTo(page: Page, target: Locator) {
  const locator = target.first()
  await locator.scrollIntoViewIfNeeded()
  for (let attempt = 0; attempt < 250; attempt += 1) {
    if (await locator.evaluate((element) => element === document.activeElement)) return
    await page.keyboard.press("Tab")
  }
  throw new Error("keyboard navigation did not reach the requested control")
}

function queryValue(page: Page, key: string) {
  return new URL(page.url()).searchParams.get(key)
}

function queryValues(page: Page, key: string) {
  return new URL(page.url()).searchParams.getAll(key)
}

async function expectQueryState(page: Page, expected: Record<string, string | null>) {
  await expect.poll(() => {
    const search = new URL(page.url()).searchParams
    return Object.fromEntries(Object.keys(expected).map((key) => [key, search.get(key)]))
  }).toEqual(expected)
}


test("inspects retained dependency failures after recovery", async ({ page }) => {
  await page.goto("/dashboard/application/?namespace=team-00&name=checkout-service")
  await expect(page.getByRole("link", { name: "Grafana (opens in a new tab)", exact: true })).toBeVisible()
  await page.getByRole("button", { name: /^Runtime, / }).click()
  await page.getByRole("tab", { name: "Health", exact: true }).click()
  await page.getByText("Unexpected HTTP status", { exact: true }).click()
  await expect(page.getByText("Expected HTTP 200, received HTTP 503", { exact: true })).toBeVisible()
  const issue = page.locator("details").filter({ has: page.getByRole("heading", { name: "Unexpected HTTP status", exact: true }) })
  const dependencies = issue.getByLabel("Dependency check results")
  await expect(dependencies.getByText("database_app", { exact: true })).toBeVisible()
  await expect(dependencies.getByText("dependency unavailable", { exact: true })).toBeVisible()
  await issue.getByText("Captured response", { exact: true }).click()
  await expect(issue.locator("pre").filter({hasText:'"status": "degraded"'})).toBeVisible()
})
