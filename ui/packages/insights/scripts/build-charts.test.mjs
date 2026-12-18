import assert from "node:assert/strict"
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { test } from "node:test"
import { pathToFileURL } from "node:url"
import { buildChartKit } from "./build-charts.mjs"

test("buildChartKit emits runnable ESM JS, TypeScript declarations and publishable manifest", async () => {
  const out = mkdtempSync(join(tmpdir(), "paprika-chart-kit-build-"))
  try {
    const { manifest } = buildChartKit({
      outputDir: out,
      version: "1.2.3",
      publishPublic: true,
    })

    assert.equal(manifest.name, "@paprika/chart-kit")
    assert.equal(manifest.version, "1.2.3")
    assert.equal("private" in manifest, false)
    assert.equal(manifest.sideEffects, false)
    assert.ok(existsSync(join(out, "LICENSE")))
    assert.ok(existsSync(join(out, "README.md")))

    for (const [subpath, target] of Object.entries(manifest.exports)) {
      assert.ok(existsSync(join(out, target.import)), `missing JS for ${subpath}`)
      assert.ok(existsSync(join(out, target.types)), `missing .d.ts for ${subpath}`)
    }

    const reactEntry = readFileSync(join(out, manifest.exports["./react"].import), "utf8")
    assert.ok(reactEntry.startsWith('"use client"'), "./react must preserve use client directive")
    const studioEntry = readFileSync(join(out, manifest.exports["./studio"].import), "utf8")
    assert.ok(studioEntry.startsWith('"use client"'), "./studio must preserve use client directive")

    // Dynamically import compiled zero-dep entries directly in Node ESM.
    const core = await import(pathToFileURL(join(out, manifest.exports["."].import)).href)
    const sampled = core.downsamplePoints([
      { timestamp: 1000, value: 1 },
      { timestamp: 2000, value: 2 },
    ])
    assert.equal(sampled.length, 2)

    const math = await import(pathToFileURL(join(out, manifest.exports["./math"].import)).href)
    assert.deepEqual(math.sma([10, 20, 30], 2), [null, 15, 25])
    const dd = math.applyOverlayTransform([100, 120, 90], { fn: "drawdown" })
    assert.equal(dd.unitSuffix, "%")
    assert.equal(Math.round(dd.line[2]), -25)

    const metrics = await import(pathToFileURL(join(out, manifest.exports["./metrics"].import)).href)
    const summary = metrics.summarizeSeries([10, null, 20])
    assert.equal(summary.observedCount, 2)
    assert.equal(summary.missingCount, 1)
    assert.equal(metrics.formatMetricValue(16.84, "percent"), "16.8%")

    const cacheMod = await import(pathToFileURL(join(out, manifest.exports["./cache"].import)).href)
    const cache = cacheMod.createSeriesCache({ ttlMs: 1000 })
    assert.equal(await cache.getOrFetch("k", async () => 42), 42)
    assert.equal(cache.peek("k"), 42)
  } finally {
    rmSync(out, { recursive: true, force: true })
  }
})
