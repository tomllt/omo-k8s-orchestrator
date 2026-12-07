import { describe, expect, test } from "bun:test"
import { existsSync, readFileSync } from "node:fs"
import { join } from "node:path"

interface LegacyImagePin {
  name: string
  image: string
  digest: string
  pinnedAt: string
  sourceFiles: string[]
}

describe("Task 15: legacy Worker image pin", () => {
  const root = join(import.meta.dir, "..")
  const pinPath = join(root, "testdata", "legacy-worker-image.json")

  test("legacy image pin exists with valid image and sha256 digest", () => {
    if (!existsSync(pinPath)) {
      throw new Error("legacy image pin missing")
    }
    const pin = JSON.parse(readFileSync(pinPath, "utf8")) as LegacyImagePin
    expect(pin.image).toMatch(/^ghcr\.io\/.+\/.+:.+/)
    expect(pin.digest).toMatch(/^sha256:[a-f0-9]{64}$/)
    expect(pin.sourceFiles.length).toBeGreaterThanOrEqual(3)
    for (const rel of pin.sourceFiles) {
      expect(existsSync(join(root, rel))).toBe(true)
    }
  })

  test("legacy e2e suite file remains intact for pinned rollback verification", () => {
    const e2ePath = join(root, "test", "orchestrator-k8s-e2e.test.ts")
    expect(existsSync(e2ePath)).toBe(true)
    const content = readFileSync(e2ePath, "utf8")
    expect(content).toContain("Kubernetes Task Orchestrator end-to-end lifecycle")
  })
})
