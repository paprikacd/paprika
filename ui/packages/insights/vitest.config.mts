import { fileURLToPath } from "node:url"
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
  resolve: {
    // TEMPORARY until Task 3/4: the console's generated protos and two console helpers (see tsconfig.json paths).
    alias: [
      { find: /^@\/gen\//, replacement: fileURLToPath(new URL("../../src/gen/", import.meta.url)) },
      { find: /^@\/lib\//, replacement: fileURLToPath(new URL("../../src/lib/", import.meta.url)) },
    ],
  },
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
        // Contract tests load shared repo files (the demo gallery, the console's e2e helpers) from outside the package.
        server: { fs: { allow: [fileURLToPath(new URL("../../..", import.meta.url))] } },
        test: {
          ...shared,
          name: "contract",
          include: ["src/**/*.contract.test.{ts,tsx}"],
        },
      },
    ],
  },
})
