// Builds one Go package of this repository into `output`, using the go toolchain on PATH.
// When run-insights.mjs pre-builds shared E2E binaries for a run, this helper copies the
// cached binary instead of invoking `go build` repeatedly across suites.
import { spawn } from "node:child_process"
import { once } from "node:events"
import { existsSync } from "node:fs"
import { copyFile, chmod } from "node:fs/promises"

const prebuiltEnvByPackage = {
  "./hack/insights-observe-e2e": "PAPRIKA_E2E_PREBUILT_OBSERVE_BIN",
  "./cmd/paprika-insights": "PAPRIKA_E2E_PREBUILT_INSIGHTS_BIN",
}

export async function buildGoBinary(repository, pkg, output) {
  const envName = prebuiltEnvByPackage[pkg]
  const prebuilt = envName ? process.env[envName] : ""
  if (prebuilt && existsSync(prebuilt)) {
    await copyFile(prebuilt, output)
    await chmod(output, 0o755)
    return output
  }
  const child = spawn("go", ["build", "-o", output, pkg], { cwd: repository, stdio: ["ignore", "pipe", "pipe"] })
  let logs = ""
  child.stdout.on("data", (data) => { logs += data })
  child.stderr.on("data", (data) => { logs += data })
  const [code] = await once(child, "exit")
  if (code !== 0) throw new Error(`go build ${pkg} failed with exit code ${code}:\n${logs}`)
  return output
}
