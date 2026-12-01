import { defineConfig, devices } from "@playwright/test"

// The fleet fixture listens on 3100 unless PAPRIKA_FLEET_UI_PORT names another port. A developer machine may have
// 3100 taken by something else, and the local CI job asks for a free port (hack/ci/jobs/fleet-ui-smoke.sh).
const port = process.env.PAPRIKA_FLEET_UI_PORT ?? "3100"
if (!/^[1-9]\d{1,4}$/.test(port)) throw new Error(`PAPRIKA_FLEET_UI_PORT must be a port number, got ${JSON.stringify(port)}`)
const baseURL = `http://127.0.0.1:${port}`
const desktopViewport = { width: 1920, height: 1080 }
const useExternalServer = process.env.PLAYWRIGHT_NO_WEBSERVER === "1"

export default defineConfig({
  testDir: "./e2e",
  timeout: 45_000,
  expect: {
    timeout: 10_000,
  },
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI
    ? [["line"], ["html", { open: "never" }]]
    : "line",
  use: {
    baseURL,
    viewport: desktopViewport,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  webServer: useExternalServer
    ? undefined
    : {
        command:
          `./bin/fleet-console-fixture --listen 127.0.0.1:${port} --assets ui/out --applications 250`,
        cwd: "..",
        url: `${baseURL}/readyz`,
        reuseExistingServer: false,
        timeout: 120_000,
        stdout: "pipe",
        stderr: "pipe",
      },
  projects: [
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        viewport: desktopViewport,
        contextOptions: { reducedMotion: "no-preference" },
      },
    },
    {
      name: "chromium-reduced-motion",
      use: {
        ...devices["Desktop Chrome"],
        viewport: desktopViewport,
        contextOptions: { reducedMotion: "reduce" },
      },
    },
    {
      name: "chromium-keyboard-only",
      use: {
        ...devices["Desktop Chrome"],
        viewport: desktopViewport,
        contextOptions: { reducedMotion: "no-preference" },
      },
    },
  ],
})
