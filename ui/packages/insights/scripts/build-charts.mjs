// Build a compiled, publish-ready ESM + TypeScript declarations package for @paprika/chart-kit
// from the exact dependency-checked source graph returned by export-charts.mjs.
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs"
import { tmpdir } from "node:os"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"
import ts from "typescript"
import { CHART_ENTRIES, chartFiles } from "./export-charts.mjs"

const packageRoot = fileURLToPath(new URL("..", import.meta.url))
const workspaceNodeModules = resolve(packageRoot, "../../node_modules")
const repoLicensePath = resolve(packageRoot, "../../../LICENSE")

const RELATIVE_IMPORT_RE =
  /(\b(?:import|export)\s+[^;"'`]*?\bfrom\s*["'])(\.\.?\/[^"']+)(["'])/g

function rewriteRelativeJsExtensions(code) {
  return code.replace(RELATIVE_IMPORT_RE, (full, prefix, specifier, suffix) => {
    if (/\.(?:[cm]?js|json|css)$/.test(specifier)) return full
    return `${prefix}${specifier}.js${suffix}`
  })
}

function walkFiles(dir) {
  const out = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name)
    if (entry.isDirectory()) out.push(...walkFiles(full))
    else if (entry.isFile()) out.push(full)
  }
  return out
}

function toDistTarget(srcPath, ext) {
  return `./dist/${srcPath.replace(/^\.\//, "").replace(/\.tsx?$/, ext)}`
}

function buildReadme(name) {
  return `# ${name}

Portable chart primitives, studio style controls, sparklines, pie arcs, and statistical/financial overlay math extracted from Paprika Insights.

## Entry points

- \`${name}\` — sampling, series palettes, density ramps, event lookup, time windows, contrast, and plot geometry (zero runtime deps)
- \`${name}/math\` — SMA, EMA, Bollinger bands, z-score, rate of change, drawdown, rolling correlation, percentile rank, rebased index, spread, ratio, and declarative \`applyOverlayTransform\` / \`transformPoints\` (zero runtime deps)
- \`${name}/metrics\` — truthful \`summarizeSeries\`, asynchronous as-of \`alignSeries\`, \`niceDomain\` ticks, and unit-aware \`formatMetricValue\` (zero runtime deps)
- \`${name}/cache\` — bounded LRU + TTL + stale-while-revalidate + in-flight request deduplication \`createSeriesCache\` with hit-rate stats (zero runtime deps)
- \`${name}/react\` — \`ChartCursorProvider\`, \`EventTicks\`, \`useChartTimeWindow\` (React 18/19)
- \`${name}/studio\` — \`STYLE_LOOKS\`, \`StylePresets\`, \`StyleActions\`, \`StyleSegment\`, seeded random styles (React 18/19)
- \`${name}/series\` — D3 curve factories, \`seriesPath\`, and \`areaPath\` for gap-safe observed runs (\`d3-shape\`)
- \`${name}/sparkline\` — \`sparklineLayout\` and \`SparklineMarks\` (React 18/19 + \`d3-shape\`)
- \`${name}/pie\` — \`pieLayout\`, \`PieSlice\`, and \`PieShadow\` (React 18/19 + \`d3-shape\`)
`
}

export function buildChartKit({
  outputDir,
  name = "@paprika/chart-kit",
  version = "0.1.0",
  publishPublic = false,
}) {
  const files = chartFiles()
  const stageDir = mkdtempSync(join(tmpdir(), "paprika-chart-kit-"))
  const rootNames = []
  const clientFiles = new Set()

  try {
    for (const [file, source] of files) {
      if (file === "package.json") continue
      const staged = join(stageDir, file)
      mkdirSync(dirname(staged), { recursive: true })
      writeFileSync(staged, source, "utf8")
      rootNames.push(staged)
      if (/^\s*(?:\/\*[\s\S]*?\*\/\s*)*["']use client["']/.test(source)) {
        clientFiles.add(file.replace(/\.tsx?$/, ".js"))
      }
    }

    const outDir = resolve(outputDir)
    const distDir = join(outDir, "dist")
    rmSync(distDir, { recursive: true, force: true })
    mkdirSync(distDir, { recursive: true })

    const typeRoots = [
      join(packageRoot, "node_modules/@types"),
      join(workspaceNodeModules, "@types"),
    ].filter((dir) => existsSync(dir))

    const compilerOptions = {
      target: ts.ScriptTarget.ES2022,
      module: ts.ModuleKind.ESNext,
      moduleResolution: ts.ModuleResolutionKind.Bundler,
      jsx: ts.JsxEmit.ReactJSX,
      lib: ["lib.es2022.d.ts", "lib.dom.d.ts"],
      declaration: true,
      strict: true,
      skipLibCheck: true,
      isolatedModules: true,
      esModuleInterop: true,
      rootDir: stageDir,
      outDir: distDir,
      typeRoots,
      baseUrl: stageDir,
      paths: {
        react: [join(workspaceNodeModules, "@types/react/index.d.ts")],
        "react/jsx-runtime": [join(workspaceNodeModules, "@types/react/jsx-runtime.d.ts")],
        "d3-shape": [join(workspaceNodeModules, "@types/d3-shape/index.d.ts")],
      },
    }

    const program = ts.createProgram({ rootNames, options: compilerOptions })
    const emitResult = program.emit()
    const diagnostics = ts
      .getPreEmitDiagnostics(program)
      .concat(emitResult.diagnostics)

    if (diagnostics.length > 0) {
      const formatted = diagnostics
        .map((d) => ts.flattenDiagnosticMessageText(d.messageText, "\n"))
        .join("\n")
      throw new Error(`TypeScript compile failed for ${name}:\n${formatted}`)
    }

    for (const emitted of walkFiles(distDir)) {
      if (!emitted.endsWith(".js") && !emitted.endsWith(".d.ts")) continue
      let text = rewriteRelativeJsExtensions(readFileSync(emitted, "utf8"))
      if (emitted.endsWith(".js")) {
        const rel = emitted.slice(distDir.length + 1).replaceAll("\\", "/")
        if (clientFiles.has(rel) && !text.trimStart().startsWith('"use client"')) {
          text = `"use client";\n${text}`
        }
      }
      writeFileSync(emitted, text, "utf8")
    }

    const exportsMap = {}
    for (const [subpath, srcTarget] of Object.entries(CHART_ENTRIES)) {
      exportsMap[subpath] = {
        types: toDistTarget(srcTarget, ".d.ts"),
        import: toDistTarget(srcTarget, ".js"),
      }
    }

    const manifest = {
      name,
      version,
      ...(publishPublic ? {} : { private: true }),
      type: "module",
      license: "Apache-2.0",
      description:
        "Portable chart primitives, studio controls, sparklines, pies, and overlay math from Paprika Insights.",
      repository: {
        type: "git",
        url: "https://github.com/paprikacd/paprika.git",
        directory: "ui/packages/insights",
      },
      files: ["dist", "LICENSE", "README.md"],
      sideEffects: false,
      exports: exportsMap,
      peerDependencies: {
        react: "^18.0.0 || ^19.0.0",
        "d3-shape": "^3.2.0",
      },
      peerDependenciesMeta: {
        react: { optional: true },
        "d3-shape": { optional: true },
      },
    }

    writeFileSync(
      join(outDir, "package.json"),
      `${JSON.stringify(manifest, null, 2)}\n`,
      "utf8",
    )
    writeFileSync(join(outDir, "README.md"), buildReadme(name), "utf8")
    let licenseText =
      "Apache-2.0\nSee https://www.apache.org/licenses/LICENSE-2.0 for the full license text.\n"
    try {
      if (existsSync(repoLicensePath)) {
        licenseText = readFileSync(repoLicensePath, "utf8")
      }
    } catch {
      // Fall back to SPDX reference when invoked in an isolated workspace without repo root read access.
    }
    writeFileSync(join(outDir, "LICENSE"), licenseText, "utf8")

    return { outDir, manifest, fileCount: walkFiles(distDir).length }
  } finally {
    rmSync(stageDir, { recursive: true, force: true })
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const args = process.argv.slice(2)
  const outputDir = args[0]
  if (!outputDir || outputDir.startsWith("--")) {
    throw Error(
      "Usage: npm run build:charts -- DIRECTORY [--version X.Y.Z] [--name @scope/pkg] [--public]",
    )
  }
  let version = "0.1.0"
  let name = "@paprika/chart-kit"
  let publishPublic = false
  for (let i = 1; i < args.length; i++) {
    if (args[i] === "--version" && args[i + 1]) version = args[++i]
    else if (args[i] === "--name" && args[i + 1]) name = args[++i]
    else if (args[i] === "--public") publishPublic = true
    else throw Error(`Unknown option: ${args[i]}`)
  }
  const result = buildChartKit({ outputDir, name, version, publishPublic })
  console.log(
    `Built ${result.manifest.name}@${result.manifest.version} (${result.fileCount} dist files) in ${result.outDir}`,
  )
}
