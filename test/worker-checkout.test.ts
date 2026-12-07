import { describe, expect, test } from "bun:test"
import { execFileSync } from "node:child_process"
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import {
  checkoutExactBaseline,
  resolveRepoScopedCredential,
  startInternalCancelServer,
} from "../src/worker/runtime-guard.ts"

describe("Task 97: exact baseline checkout, repo-scoped creds & bound internal cancel", () => {
  test("fails when baseCommit is missing without falling back to default branch, and succeeds on exact SHA", () => {
    const tmp = mkdtempSync(join(tmpdir(), "omo-w97-"))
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
  }, 60_000)

  test("delivers a repo credential only during clone without recording it in Git", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "omo-w97-auth-"))
    const token = "test-private-repo-token"
    const authorization = "Basic " + Buffer.from(`x-access-token:${token}`).toString("base64")
    const received: (string | null)[] = []
    const server = Bun.serve({
      hostname: "127.0.0.1",
      port: 0,
      async fetch(request) {
        const auth = request.headers.get("authorization")
        const [, repo, ...file] = new URL(request.url).pathname.split("/")
        if (repo !== "public.git") received.push(auth)
        if (repo === "reject.git") return new Response(token, { status: 403 })
        if (repo === "private.git" && auth !== authorization) {
          return new Response(null, { status: 401, headers: { "WWW-Authenticate": 'Basic realm="test"' } })
        }
        const asset = Bun.file(join(tmp, "origin.git", ...file))
        return (await asset.exists()) ? new Response(asset) : new Response(null, { status: 404 })
      },
    })
    try {
      execFileSync("git", ["init", "-q", tmp])
      execFileSync("git", ["-C", tmp, "-c", "user.email=test@example.test", "-c", "user.name=Test", "commit", "-qm", "baseline", "--allow-empty"])
      execFileSync("git", ["clone", "-q", "--bare", tmp, join(tmp, "origin.git")])
      execFileSync("git", ["-C", join(tmp, "origin.git"), "update-server-info"])
      const baseCommit = execFileSync("git", ["-C", tmp, "rev-parse", "HEAD"], { encoding: "utf8" }).trim()
      const privateRepo = new URL("private.git", server.url).href
      const publicRepo = new URL("public.git", server.url).href
      const rejectedRepo = new URL("reject.git", server.url).href
      const trace = join(tmp, "git-trace.jsonl")
      const gitConfigPath = join(tmp, "empty-gitconfig")
      writeFileSync(gitConfigPath, "")
      const runCheckout = async (repoUrl: string, name: string) => {
        const checkout = Bun.spawn(
          [process.execPath, "-e", `
            import { checkoutExactBaseline } from "./src/worker/runtime-guard.ts"
            console.log(JSON.stringify(checkoutExactBaseline(JSON.parse(process.env.CHECKOUT_TEST_OPTIONS))))
          `],
          {
            env: {
              ...process.env,
              CHECKOUT_TEST_OPTIONS: JSON.stringify({
                repoUrl, baseCommit, worktreeDir: join(tmp, name),
                scopedCredentials: { [privateRepo]: token, [rejectedRepo]: token },
              }),
              GIT_CONFIG_NOSYSTEM: "1",
              GIT_CONFIG_GLOBAL: gitConfigPath,
              GIT_TERMINAL_PROMPT: "0",
              GIT_TRACE2_EVENT: trace,
            },
            stdout: "pipe",
            stderr: "pipe",
          },
        )
        const [exit, stdout, stderr] = await Promise.all([
          checkout.exited, new Response(checkout.stdout).text(), new Response(checkout.stderr).text(),
        ])
        return { exit, stdout, stderr }
      }

      const scoped = await runCheckout(privateRepo, "private")
      expect(scoped.stderr).toBe("")
      expect(scoped.exit).toBe(0)
      expect(JSON.parse(scoped.stdout)).toEqual({ checkedOutCommit: baseCommit, credentialScoped: true })
      expect(received).toContain(authorization)
      const gitConfig = readFileSync(join(tmp, "private", ".git", "config"), "utf8")
      expect(gitConfig).not.toContain(token)
      expect(gitConfig).not.toContain(authorization)

      const unscoped = await runCheckout(publicRepo, "public")
      expect(unscoped.exit).toBe(0)
      expect(JSON.parse(unscoped.stdout)).toEqual({ checkedOutCommit: baseCommit, credentialScoped: false })

      const rejected = await runCheckout(rejectedRepo, "rejected")
      expect(rejected.exit).not.toBe(0)
      expect(rejected.stderr).not.toContain(token)
      expect(rejected.stderr).not.toContain(authorization)
      const argv = readFileSync(trace, "utf8").split("\n").filter(Boolean)
        .map((line) => JSON.parse(line)).filter((entry) => entry.event === "start")
        .map((entry) => entry.argv)
      expect(argv.some((args) => args.includes("clone") && args.includes(privateRepo))).toBe(true)
      expect(JSON.stringify(argv)).not.toContain(token)
      expect(JSON.stringify(argv)).not.toContain(authorization)
    } finally {
      server.stop(true)
      rmSync(tmp, { recursive: true, force: true })
    }
  }, 60_000)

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
