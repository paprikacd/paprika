import { fileURLToPath } from "node:url"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// The dev host (dev/) on the mock engine. A fixed port that refuses to move: a stale server on 4317 fails the start
// instead of serving old code to a test.
export default defineConfig({
  root: fileURLToPath(new URL("./dev", import.meta.url)),
  plugins: [react(), tailwindcss()],
  server: {
    port: 4317,
    strictPort: true,
  },
})
