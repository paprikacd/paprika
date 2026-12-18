import { cpSync, existsSync } from "node:fs"
import { fileURLToPath } from "node:url"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig, type Plugin } from "vite"

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url))
const CSS_PLACEHOLDER = /(["'`])__PAPRIKA_INSIGHTS_EMBED_CSS__\1/g

/**
 * Writes the one compiled stylesheet's text into the bundle in place of element.ts's placeholder, so a shadow root can
 * adopt it without fetching anything. The sheet is still emitted as dist/embed/insights-embed.css.
 */
function inlineEmbedStylesheet(): Plugin {
  return {
    name: "paprika-insights-inline-embed-css",
    apply: "build",
    enforce: "post",
    generateBundle(_options, bundle) {
      const sheets = Object.values(bundle).filter((item) => item.type === "asset" && item.fileName.endsWith(".css"))
      if (sheets.length !== 1) this.error(`The embed build must emit exactly one stylesheet, found ${sheets.length}`)
      const sheet = sheets[0]
      const text = sheet.type === "asset" ? (typeof sheet.source === "string" ? sheet.source : new TextDecoder().decode(sheet.source)) : ""
      let replaced = 0
      for (const item of Object.values(bundle)) {
        if (item.type !== "chunk") continue
        item.code = item.code.replace(CSS_PLACEHOLDER, () => {
          replaced++
          return JSON.stringify(text)
        })
      }
      if (replaced !== 1) this.error(`Expected one stylesheet placeholder in the embed bundle, replaced ${replaced}`)
    },
  }
}

export default defineConfig(({ command, mode }) => {
  // The embed sandbox: a page with hostile host CSS that loads the built bundle beside the mock engine.
  // `vite build --mode sandbox` builds it into dist/embed-sandbox; `vite preview --mode sandbox` serves it on 4318.
  if (mode === "sandbox") {
    return {
      root: here("./embed-sandbox"),
      plugins: [
        {
          name: "paprika-insights-sandbox-bundle",
          apply: "build",
          closeBundle() {
            // The sandbox loads the real bundle, as a host would: a copy of dist/embed beside the page.
            if (!existsSync(here("./dist/embed/element.js"))) throw new Error("Build the embed first: npm run build")
            cpSync(here("./dist/embed"), here("./dist/embed-sandbox/embed"), { recursive: true })
          },
        } satisfies Plugin,
      ],
      define: { "process.env.NODE_ENV": JSON.stringify("production") },
      build: { outDir: here("./dist/embed-sandbox"), emptyOutDir: true },
      preview: { port: 4318, strictPort: true },
    }
  }

  // The embed bundle: an ESM entry (element.js) with React included, its on-demand chunks, and one stylesheet. It is
  // built as an app with a script entry rather than in library mode, because library mode keeps ESM whitespace.
  if (command === "build") {
    return {
      // Chunks are imported relative to element.js, wherever a host serves the folder.
      base: "./",
      plugins: [react(), tailwindcss(), inlineEmbedStylesheet()],
      define: { "process.env.NODE_ENV": JSON.stringify("production") },
      build: {
        outDir: here("./dist/embed"),
        emptyOutDir: true,
        cssCodeSplit: false,
        sourcemap: false,
        // Fonts are data URLs: the faces are declared in the host document, where a relative URL would resolve
        // against the host page rather than this folder.
        assetsInlineLimit: () => true,
        modulePreload: { polyfill: false },
        rollupOptions: {
          input: here("./src/embed/element.ts"),
          preserveEntrySignatures: "strict",
          output: {
            format: "es",
            entryFileNames: "element.js",
            // Views loaded on demand (the chart browser, the example library, map data) stay in chunks.
            chunkFileNames: "chunks/[name]-[hash].js",
            assetFileNames: "insights-embed[extname]",
          },
          onwarn(warning, warn) {
            // The package's modules keep their "use client" directives for the console; a bundle ignores them.
            if (warning.code === "MODULE_LEVEL_DIRECTIVE") return
            warn(warning)
          },
        },
      },
    }
  }

  // The dev host (dev/) on the mock engine. Defaults to loopback on 4317 so local checks and serve.mjs are
  // unaffected by ambient PORT vars; set INSIGHTS_DEV_HOST / INSIGHTS_DEV_PORT (or `npm run dev:hosted`) for
  // containerized or remote previews.
  const devPort = Number(process.env.INSIGHTS_DEV_PORT || 4317)
  const devHost = process.env.INSIGHTS_DEV_HOST || "127.0.0.1"
  return {
    root: here("./dev"),
    plugins: [react(), tailwindcss()],
    server: {
      host: devHost,
      port: devPort,
      strictPort: true,
      allowedHosts: process.env.INSIGHTS_DEV_ALLOWED_HOSTS === "true" || devHost === "0.0.0.0" ? true : undefined,
      hmr: process.env.DISABLE_HMR === "true" ? false : undefined,
      fs: {
        allow: [here("../../..")],
      },
    },
  }
})
