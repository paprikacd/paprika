// Export the TypeScript sources the public chart entries actually import.
// A host can compile them with its own JSX runtime, without installing Insights.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { dirname, join, relative, resolve } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"
import ts from "typescript"

const root = fileURLToPath(new URL("../src/", import.meta.url))
export const CHART_ENTRIES = {
  ".": "./chart-kit/public.ts",
  "./math": "./chart-kit/math.ts",
  "./metrics": "./chart-kit/metrics.ts",
  "./cache": "./chart-kit/cache.ts",
  "./react": "./chart-kit/react.ts",
  "./studio": "./chart-kit/studio.tsx",
  "./pie": "./chart-kit/pie.tsx",
  "./series": "./chart-kit/series.ts",
  "./sparkline": "./chart-kit/sparkline.tsx",
}
const entries = CHART_ENTRIES

export function chartFiles() {
  const files = new Map()
  function visit(file, { react, shape }) {
    if (files.has(file)) return
    const source = readFileSync(join(root, file), "utf8")
    files.set(file, source)
    for (const { fileName } of ts.preProcessFile(source, true, true).importedFiles) {
      if (fileName === "react" && react) continue
      if (fileName === "d3-shape" && shape) continue
      const base = relative(root, resolve(root, dirname(file), fileName))
      if (!fileName.startsWith(".") || base.startsWith("..")) throw Error(`Unexpected dependency in ${file}: ${fileName}`)
      const target = [`${base}.ts`, `${base}.tsx`].find(path => existsSync(join(root, path)))
      if (!target) throw Error(`Cannot export ${fileName} from ${file}`)
      visit(target, { react, shape })
    }
  }
  for (const [name, path] of Object.entries(entries)) {
    visit(path.slice(2), {
      react: !new Set([".", "./math", "./metrics", "./cache", "./series"]).has(name),
      shape: ["./pie", "./series", "./sparkline"].includes(name),
    })
  }
  files.set("package.json", JSON.stringify({
    name: "@paprika/chart-kit", version: "0.1.0", private: true, type: "module", license: "Apache-2.0",
    sideEffects: false, exports: entries,
    peerDependencies: { react: "^18.0.0 || ^19.0.0", "d3-shape": "^3.2.0" },
    peerDependenciesMeta: { react: { optional: true }, "d3-shape": { optional: true } },
  }, null, 2) + "\n")
  return files
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [, , output, mode] = process.argv
  if (!output || (mode && mode !== "--check")) throw Error("Usage: npm run export:charts -- DIRECTORY [--check]")
  const files = chartFiles()
  if (!mode) mkdirSync(output)
  for (const [file, source] of files) {
    const path = join(output, file)
    if (mode) {
      if (readFileSync(path, "utf8") !== source) throw Error(`Out of date: ${path}`)
    } else {
      mkdirSync(dirname(path), { recursive: true })
      writeFileSync(path, source, { flag: "wx" })
    }
  }
  console.log(`${mode ? "Verified" : "Exported"} ${files.size} chart files in ${output}`)
}
