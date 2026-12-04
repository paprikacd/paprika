import { defineConfig } from "vitest/config"

const shared = {
  environment: "happy-dom",
  // Give the browser test environment ownership of localStorage.
  execArgv: process.allowedNodeEnvironmentFlags.has("--no-experimental-webstorage")
    ? ["--no-experimental-webstorage"]
    : [],
  setupFiles: ["./src/test-setup.ts"],
  globals: true,
  css: false,
}

export default defineConfig({
  test: {
    projects: [
      {
        extends: true,
        test: {
          ...shared,
          name: "unit",
          include: ["src/**/*.test.{ts,tsx}"],
          exclude: ["**/node_modules/**", "**/*.contract.test.*"],
        },
      },
      {
        extends: true,
        test: {
          ...shared,
          name: "contract",
          include: ["src/**/*.contract.test.{ts,tsx}"],
        },
      },
    ],
  },
})
