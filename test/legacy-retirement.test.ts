import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import {
  LEGACY_CONTROL_PLANE_RETIRED,
  REPLACEMENT_ENTRYPOINT,
  startLegacyControlPlane,
} from "../src/orchestrator/main.ts"

describe("Legacy Bun control plane retirement (Task 39)", () => {
  test("legacy orchestrator entry refuses to start the old control plane and points to Go controld", () => {
    expect(LEGACY_CONTROL_PLANE_RETIRED).toBe(true)
    expect(REPLACEMENT_ENTRYPOINT).toBe("controlplane/cmd/controld")
    expect(() => startLegacyControlPlane()).toThrow(/retired/i)
  })

  test("migration guide documents contract mapping, compatibility window, and non-migratable items", () => {
    const doc = readFileSync(
      join(import.meta.dir, "..", "docs", "migration", "legacy-bun-controlplane-retirement.md"),
      "utf8",
    )
    expect(doc).toContain("Contract Mapping")
    expect(doc).toContain("Compatibility Window")
    expect(doc).toContain("Non-Migratable Items")
    expect(doc).toContain("controlplane/cmd/controld")
    expect(doc).toContain("src/worker/")
  })
})
