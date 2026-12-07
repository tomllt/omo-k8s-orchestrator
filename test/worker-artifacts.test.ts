import { describe, expect, test } from "bun:test"
import { execFileSync } from "node:child_process"
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { checkoutExactBaseline, produceWorkerArtifacts } from "../src/worker/runtime-guard.ts"

describe("Task 99: non-empty patch/report without push/merge & evidence-gated terminal SSE replay", () => {
  test("produces non-empty patch and structured report without pushing or auto-merging", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "omo-w99-"))
    try {
      const origin = join(tmp, "origin")
      execFileSync("git", ["init", origin], { stdio: "pipe" })
      execFileSync("git", ["-C", origin, "config", "user.email", "test@example.test"])
      execFileSync("git", ["-C", origin, "config", "user.name", "Test"])
      writeFileSync(join(origin, "hello.ts"), "export const x = 1\n")
      execFileSync("git", ["-C", origin, "add", "."])
      execFileSync("git", ["-C", origin, "commit", "-m", "base"], { stdio: "pipe" })
      const baseSha = execFileSync("git", ["-C", origin, "rev-parse", "HEAD"], { encoding: "utf8" }).trim()

      const wt = join(tmp, "worktree")
      checkoutExactBaseline({ repoUrl: origin, worktreeDir: wt, baseCommit: baseSha })

      // Empty diff must be rejected.
      expect(() =>
        produceWorkerArtifacts({
          worktreeDir: wt,
          baseCommit: baseSha,
          modelTier: "standard",
          verification: { exitCode: 0, findings: [] },
        }),
      ).toThrow("a successful run must produce a non-empty patch and report")

      // Make a change and produce artifacts.
      writeFileSync(join(wt, "hello.ts"), "export const x = 2\n")
      const bundle = produceWorkerArtifacts({
        worktreeDir: wt,
        baseCommit: baseSha,
        modelTier: "standard",
        verification: { exitCode: 0, findings: [{ file: "hello.ts", line: 1, message: "ok" }] },
      })

      expect(bundle.patch).toContain("-export const x = 1")
      expect(bundle.patch).toContain("+export const x = 2")
      expect(bundle.report.changedFiles).toEqual(["hello.ts"])
      expect(bundle.report.pushed).toBe(false)
      expect(bundle.report.autoMerged).toBe(false)

      // Origin HEAD must remain completely unchanged (no branch push / auto-merge).
      const originHeadAfter = execFileSync("git", ["-C", origin, "rev-parse", "HEAD"], { encoding: "utf8" }).trim()
      expect(originHeadAfter).toBe(baseSha)

      // Authenticated worker delivers evidence -> control plane transitions to succeeded & replays via SSE.
      const sseEvents: string[] = []
      let terminalStatus = "running"
      const cp = Bun.serve({
        port: 0,
        async fetch(req) {
          const url = new URL(req.url)
          if (req.method === "POST" && url.pathname === "/internal/attempts/att_99/complete") {
            if (req.headers.get("x-omo-mtls-role") !== "worker") {
              return new Response("unauthorized", { status: 401 })
            }
            const body = (await req.json()) as { patchLength: number; exitCode: number; refsUnchanged: boolean }
            if (body.patchLength > 0 && body.exitCode === 0 && body.refsUnchanged) {
              terminalStatus = "succeeded"
              sseEvents.push(`id: 1\nevent: task_succeeded\ndata: ${JSON.stringify({ status: terminalStatus })}\n\n`)
            }
            return new Response(JSON.stringify({ status: terminalStatus }), { status: 200 })
          }
          if (req.method === "GET" && url.pathname === "/api/v1/tasks/tsk_99/stream") {
            return new Response(sseEvents.join(""), {
              status: 200,
              headers: { "content-type": "text/event-stream" },
            })
          }
          return new Response("not found", { status: 404 })
        },
      })

      try {
        const res = await fetch(`http://127.0.0.1:${cp.port}/internal/attempts/att_99/complete`, {
          method: "POST",
          headers: { "content-type": "application/json", "x-omo-mtls-role": "worker" },
          body: JSON.stringify({
            patchLength: bundle.patch.length,
            exitCode: bundle.report.verification.exitCode,
            refsUnchanged: originHeadAfter === baseSha,
          }),
        })
        expect(res.status).toBe(200)
        expect(terminalStatus).toBe("succeeded")

        const sse = await (await fetch(`http://127.0.0.1:${cp.port}/api/v1/tasks/tsk_99/stream`)).text()
        expect(sse).toContain("task_succeeded")
      } finally {
        cp.stop(true)
      }
    } finally {
      rmSync(tmp, { recursive: true, force: true })
    }
  }, 60_000)
})
