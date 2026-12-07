import { expect, test } from "bun:test"
import { execFileSync, spawnSync } from "node:child_process"
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { delimiter, join } from "node:path"

const root = join(import.meta.dir, "..")
const scripts = join(root, "scripts")
const bash = process.platform === "win32"
  ? Bun.which("bash", { PATH: join(execFileSync("git", ["--exec-path"], { encoding: "utf8" }).trim(), "../../../bin") }) ?? "bash"
  : "bash"

test("operational shell scripts parse and contain no workstation-specific paths", () => {
  for (const name of readdirSync(scripts).filter((file) => file.endsWith(".sh"))) {
    const path = join(scripts, name)
    const result = spawnSync(bash, ["-n", path], { encoding: "utf8" })
    expect({ name, error: result.error?.message ?? result.stderr, status: result.status })
      .toEqual({ name, error: "", status: 0 })
    expect(readFileSync(path, "utf8"), name).not.toMatch(/\/(?:home|working_dir)\//)
  }
}, 20_000)

test("rollout verifies supplied Kubernetes state and does not fabricate missing evidence", () => {
  const tmp = mkdtempSync(join(tmpdir(), "omo-rollout-"))
  try {
    const file = join(tmp, "deployment.json")
    const manifest = join(tmp, "manifest.json")
    // Deployment verification should not depend on the SSE suite's Go cache.
    writeFileSync(join(tmp, "go"), "#!/usr/bin/env bash\nexit 0\n", { mode: 0o755 })
    const digest = "sha256:" + "a".repeat(64)
    const image = "registry.example/omo/controlplane:v1"
    writeFileSync(manifest, JSON.stringify({ controlplane: { image, digest } }))
    const run = () => spawnSync(bash, [join(scripts, "rollout-verify.sh"), "controlplane", file], {
      encoding: "utf8",
      env: { ...process.env, PATH: tmp + delimiter + process.env.PATH, IMAGES_MANIFEST_OUT: manifest },
    })
    const missing = run()
    expect(missing.status).toBe(1)
    expect(missing.stderr).toContain("deployment file")
    const state = (tag: string, readyReplicas: number) => ({
      kind: "Deployment",
      metadata: { generation: 2 },
      spec: { replicas: 2, template: { spec: { containers: [
        { name: "controlplane", image: `${image}@${tag}` },
      ] } } },
      status: { observedGeneration: 2, replicas: 2, updatedReplicas: 2, readyReplicas },
    })
    for (const [document, expected] of [
      [state(digest, 2), 0],
      [state("sha256:" + "b".repeat(64), 2), 1],
      [state(digest, 1), 1],
      [{ ...state(digest, 2), status: { ...state(digest, 2).status, updatedReplicas: 1 } }, 1],
    ] as const) {
      const before = JSON.stringify(document)
      writeFileSync(file, before)
      const result = run()
      expect({ error: expected === 0 ? result.stderr : "", status: result.status })
        .toEqual({ error: "", status: expected })
      expect(readFileSync(file, "utf8")).toBe(before)
    }
  } finally {
    rmSync(tmp, { recursive: true, force: true })
  }
}, 30_000)

test("capacity and eviction drills reject different failures in their evidence", () => {
  const tmp = mkdtempSync(join(tmpdir(), "omo-drills-"))
  try {
    const scriptDir = join(tmp, "scripts")
    const evidence = join(tmp, ".omo", "evidence", "omo-orchestration-platform-v1")
    mkdirSync(scriptDir)
    mkdirSync(evidence, { recursive: true })
    for (const drill of ["capacity", "eviction"]) {
      copyFileSync(join(scripts, `drill-${drill}.sh`), join(scriptDir, `drill-${drill}.sh`))
    }
    writeFileSync(join(scriptDir, "drill-20.sh"), "#!/usr/bin/env bash\nexit 0\n")
    const capacity = { observedQueueReason: "cluster_capacity", finalStatus: "succeeded" }
    const eviction = { evictedPodCount: 1, runningTaskCount: 0, finalStatus: "failed", terminalReason: "evicted", duplicateAttempts: 0 }
    for (const [name, good, bad] of [
      ["capacity", capacity, { ...capacity, finalStatus: "queued" }],
      ["eviction", eviction, { ...eviction, runningTaskCount: 1 }],
    ] as const) {
      const path = join(evidence, `drill-${name}.json`)
      const script = join(scriptDir, `drill-${name}.sh`)
      writeFileSync(path, JSON.stringify(good))
      expect(spawnSync(bash, [script], { encoding: "utf8" }).status, name).toBe(0)
      writeFileSync(path, JSON.stringify(bad))
      expect(spawnSync(bash, [script], { encoding: "utf8" }).status, name).toBe(1)
    }
  } finally {
    rmSync(tmp, { recursive: true, force: true })
  }
}, 20_000)
