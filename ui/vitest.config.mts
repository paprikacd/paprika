import { defineConfig } from "vitest/config"
import path from "path"

export default defineConfig({
  resolve: {
    alias: [
      // TEMPORARY until Task 3: console files still import Insights as @/features/insights/*, now the package source.
      { find: /^@\/features\/insights\//, replacement: path.resolve(__dirname, "./packages/insights/src") + "/" },
      { find: "@", replacement: path.resolve(__dirname, "./src") },
    ],
  },
  test: {
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
    environment: "happy-dom",
    // Give the browser test environment ownership of localStorage.
    execArgv: process.allowedNodeEnvironmentFlags.has("--no-experimental-webstorage")
      ? ["--no-experimental-webstorage"]
      : [],
    setupFiles: ["./src/test-setup.ts"],
    globals: true,
    css: false,
  },
})
