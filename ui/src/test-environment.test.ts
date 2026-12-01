import v8 from "node:v8"
import vm from "node:vm"
import { describe, expect, it } from "vitest"

// A function that forces a garbage collection, without the test process being started with --expose-gc.
function collector(): () => void {
  v8.setFlagsFromString("--expose-gc")
  const collect = vm.runInNewContext("gc") as () => void
  v8.setFlagsFromString("--no-expose-gc")
  return collect
}

describe("the test DOM", () => {
  // happy-dom before 20.11.2 held a MutationObserver's callback only through a WeakRef. A garbage collection between
  // observe() and the mutation then stopped the observer for good, with no error. The app moves focus to a tile that
  // mounts late from a MutationObserver, so that test failed in about half of the full runs with nothing wrong in the
  // app, and passed whenever it ran alone, where a collection in those few milliseconds is rare.
  it("still tells a MutationObserver about a change made after a garbage collection", async () => {
    const root = document.createElement("div")
    document.body.append(root)
    let calls = 0
    const observer = new MutationObserver(() => { calls += 1 })
    observer.observe(root, { childList: true, subtree: true })
    try {
      await new Promise(resolve => setTimeout(resolve, 0))
      collector()()
      root.append(document.createElement("article"))
      await new Promise(resolve => setTimeout(resolve, 0))
      expect(calls).toBe(1)
    } finally {
      observer.disconnect()
      root.remove()
    }
  })
})
