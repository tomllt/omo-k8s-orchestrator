import { describe, expect, test } from "bun:test"
import { execFileSync } from "node:child_process"
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import {
  checkoutExactBaseline,
  resolveRepoScopedCredential,
  startInternalCancelServer,
} from "../src/worker/runtime-guard.ts"

describe("Task 97: exact baseline checkout, repo-scoped creds & bound internal cancel", () => {
  test("fails when baseCommit is missing without falling back to default branch, and succeeds on exact SHA", () => {
    const tmp = mkdtempSync("/tmp/omo-w97-")
    try {
      const origin = join(tmp, "origin")
      execFileSync("git", ["init", origin], { stdio: "pipe" })
      execFileSync("git", ["-C", origin, "config", "user.email", "test@example.test"])
      execFileSync("git", ["-C", origin, "config", "user.name", "Test"])
      writeFileSync(join(origin, "a.txt"), "v1\n")
      execFileSync("git", ["-C", origin, "add", "."])
      execFileSync("git", ["-C", origin, "commit", "-m", "init"], { stdio: "pipe" })
      const baseSha = execFileSync("git", ["-C", origin, "rev-parse", "HEAD"], { encoding: "utf8" }).trim()

      // Missing commit must fail immediately (never fall back to default branch).
      expect(() =>
        checkoutExactBaseline({
          repoUrl: origin,
          worktreeDir: join(tmp, "wt-bad"),
          baseCommit: "0000000000000000000000000000000000000000",
        }),
      ).toThrow("checkout must fail when the baseline is missing")

      // Scoped credentials apply only to matching repo URL.
      const creds = { [origin]: "tok-origin-only" }
      expect(resolveRepoScopedCredential(origin, creds)).toBe("tok-origin-only")
      expect(resolveRepoScopedCredential("https://other.example.test/repo", creds)).toBeUndefined()

      // Exact baseCommit succeeds.
      const res = checkoutExactBaseline({
        repoUrl: origin,
        worktreeDir: join(tmp, "wt-ok"),
        baseCommit: baseSha,
        scopedCredentials: creds,
      })
      expect(res.checkedOutCommit).toBe(baseSha)
      expect(res.credentialScoped).toBe(true)
    } finally {
      rmSync(tmp, { recursive: true, force: true })
    }
  })

  test("bound internal cancel endpoint rejects mismatched identity and accepts bound caller", async () => {
    let cancelledReason = ""
    const srv = startInternalCancelServer({
      attemptId: "att_97",
      podUid: "uid-97",
      onCancel: (r) => {
        cancelledReason = r
      },
    })
    try {
      const bad = await fetch(`http://127.0.0.1:${srv.port}/internal/attempts/att_97/cancel`, {
        method: "POST",
        headers: { "x-omo-attempt-id": "att_97", "x-omo-pod-uid": "uid-wrong" },
        body: JSON.stringify({ reason: "hijack" }),
      })
      expect(bad.status).toBe(403)
      expect(cancelledReason).toBe("")

      const ok = await fetch(`http://127.0.0.1:${srv.port}/internal/attempts/att_97/cancel`, {
        method: "POST",
        headers: { "x-omo-attempt-id": "att_97", "x-omo-pod-uid": "uid-97" },
        body: JSON.stringify({ reason: "user_cancel" }),
      })
      expect(ok.status).toBe(202)
      expect(cancelledReason).toBe("user_cancel")
    } finally {
      srv.stop(true)
    }
  })
})
