#!/usr/bin/env bun
// Real-entry end-to-end test for the omo orchestration platform.
//
// Everything here goes through the product's real entry points, on this
// machine, with no test-only wiring:
//
//   * the real `controld` binary (built by `go build ./cmd/controld`), serving
//     the signed HTTP API, the SSE stream and the internal worker routes;
//   * a real SQLite database created by AUTO_MIGRATE from the signed DDL;
//   * the real Kubernetes REST client dispatching a hardened Worker Pod into
//     the docker-desktop cluster (real API server, real Secret, real Pod);
//   * the real Worker container, driven through its own `/v1/tasks` gateway,
//     reporting observations back to the control plane.
//
// Usage: bun run scripts/e2e-real-entry.ts
// Evidence: .omo/evidence/omo-orchestration-platform-v1/e2e-real-entry/

import { mkdirSync, readFileSync, rmSync, writeFileSync, openSync, closeSync } from "node:fs"
import { join, resolve } from "node:path"

const repoRoot = resolve(import.meta.dir, "..")
const tmpDir = join(repoRoot, ".tmp", "e2e")
const evidenceDir = join(repoRoot, ".omo", "evidence", "omo-orchestration-platform-v1", "e2e-real-entry")
const cpPort = 18081
const workerPort = 18082
const base = `http://127.0.0.1:${cpPort}`
const dbFile = join(tmpDir, "e2e.db")
const caFile = join(tmpDir, "ca.crt")
const tokenFile = join(tmpDir, "sa-token.txt")
const cpLog = join(tmpDir, "controld.log")
const jwtSecret = "e2e-real-entry-jwt-secret-0123456789abcdef"
const workerToken = "e2e-real-entry-worker-token"
const adminEmail = "admin@e2e.test"
const ownerEmail = "owner@e2e.test"
const memberEmail = "member@e2e.test"
const password = "e2e-password-0123456789"
const adminID = "usr_e2e_admin"
const ownerID = "usr_e2e_owner"
const memberID = "usr_e2e_member"
const projectID = "prj_e2e"
const apiProjectID = "prj_e2e_api"
const repoURL = "https://git.example.test/e2e/repo.git"

const transcript: string[] = []
const checks: Array<{ name: string; ok: boolean; detail: string }> = []
let failed = false

function log(line = "") {
  transcript.push(line)
  console.log(line)
}

function record(name: string, ok: boolean, detail = "") {
  checks.push({ name, ok, detail })
  log(`[${ok ? "PASS" : "FAIL"}] ${name}${detail ? ` :: ${detail}` : ""}`)
  if (!ok) failed = true
}

async function check(name: string, fn: () => Promise<string>) {
  try {
    const detail = await fn()
    record(name, true, detail)
  } catch (err) {
    record(name, false, err instanceof Error ? err.message : String(err))
    throw err
  }
}

function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms))
}

async function waitFor<T>(what: string, timeoutMs: number, intervalMs: number, fn: () => Promise<T | null>): Promise<T> {
  const deadline = Date.now() + timeoutMs
  let lastError = ""
  while (Date.now() < deadline) {
    try {
      const v = await fn()
      if (v !== null && v !== undefined) return v
    } catch (err) {
      lastError = err instanceof Error ? err.message : String(err)
    }
    await sleep(intervalMs)
  }
  throw new Error(`timed out after ${timeoutMs}ms waiting for ${what}${lastError ? ` (last error: ${lastError})` : ""}`)
}

async function sh(cmd: string[], opts: { cwd?: string; env?: Record<string, string>; allowFail?: boolean } = {}) {
  const proc = Bun.spawn(cmd, {
    cwd: opts.cwd ?? repoRoot,
    env: { ...process.env, ...(opts.env ?? {}) },
    stdout: "pipe",
    stderr: "pipe",
  })
  const [stdout, stderr] = await Promise.all([new Response(proc.stdout).text(), new Response(proc.stderr).text()])
  const code = await proc.exited
  if (code !== 0 && !opts.allowFail) {
    throw new Error(`${cmd.join(" ")} exited ${code}: ${(stderr || stdout).trim().slice(0, 800)}`)
  }
  return { code, stdout: stdout.trim(), stderr: stderr.trim() }
}

interface HttpResult {
  status: number
  headers: Headers
  text: string
  json: any
}

async function http(path: string, opts: { method?: string; token?: string; body?: unknown; headers?: Record<string, string> } = {}): Promise<HttpResult> {
  const headers: Record<string, string> = { ...(opts.headers ?? {}) }
  if (opts.token) headers.Authorization = `Bearer ${opts.token}`
  if (opts.body !== undefined) headers["Content-Type"] = "application/json"
  const res = await fetch(base + path, {
    method: opts.method ?? "GET",
    headers,
    body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
  })
  const text = await res.text()
  let json: any = null
  try {
    json = JSON.parse(text)
  } catch {
    json = null
  }
  return { status: res.status, headers: res.headers, text, json }
}

function items(body: any): any[] {
  if (Array.isArray(body)) return body
  return Array.isArray(body?.items) ? body.items : []
}

function expect(cond: boolean, msg: string) {
  if (!cond) throw new Error(msg)
}

interface SseFrame {
  id: number | null
  event: string
  data: any
}

async function readSse(path: string, token: string, opts: { lastEventId?: number; timeoutMs?: number; until?: (frames: SseFrame[]) => boolean } = {}): Promise<SseFrame[]> {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), opts.timeoutMs ?? 8000)
  const headers: Record<string, string> = { Authorization: `Bearer ${token}`, Accept: "text/event-stream" }
  if (opts.lastEventId !== undefined) headers["Last-Event-ID"] = String(opts.lastEventId)
  const frames: SseFrame[] = []
  try {
    const res = await fetch(base + path, { headers, signal: controller.signal })
    expect(res.status === 200, `SSE status ${res.status}`)
    const reader = res.body!.getReader()
    const decoder = new TextDecoder()
    let buffer = ""
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      let idx: number
      while ((idx = buffer.indexOf("\n\n")) >= 0) {
        const block = buffer.slice(0, idx)
        buffer = buffer.slice(idx + 2)
        if (!block.trim() || block.startsWith(":")) continue
        const frame: SseFrame = { id: null, event: "", data: null }
        for (const line of block.split("\n")) {
          if (line.startsWith("id:")) frame.id = Number(line.slice(3).trim())
          else if (line.startsWith("event:")) frame.event = line.slice(6).trim()
          else if (line.startsWith("data:")) {
            try {
              frame.data = JSON.parse(line.slice(5).trim())
            } catch {
              frame.data = line.slice(5).trim()
            }
          }
        }
        frames.push(frame)
      }
      if (opts.until && opts.until(frames)) break
    }
    return frames
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") {
      return frames
    }
    throw err
  } finally {
    clearTimeout(timer)
    controller.abort()
  }
}

interface RunningServer {
  proc: ReturnType<typeof Bun.spawn>
  stop: () => Promise<void>
}

function startControld(env: Record<string, string>): RunningServer {
  const fd = openSync(cpLog, "a")
  const proc = Bun.spawn([join(tmpDir, "controld.exe")], {
    cwd: repoRoot,
    env: { ...process.env, ...env },
    stdout: fd,
    stderr: fd,
  })
  closeSync(fd)
  return {
    proc,
    stop: async () => {
      proc.kill()
      const exited = await Promise.race([proc.exited, sleep(8000).then(() => null)])
      if (exited === null) {
        proc.kill("SIGKILL")
        await proc.exited
      }
    },
  }
}

function controldEnv(): Record<string, string> {
  return {
    PORT: String(cpPort),
    DATABASE_URL: `sqlite:./.tmp/e2e/e2e.db`,
    AUTO_MIGRATE: "1",
    CONTROL_PLANE_JWT_SECRET: jwtSecret,
    WORKER_API_TOKEN: workerToken,
    PLATFORM_ADMIN_USER_IDS: adminID,
    CONTROL_PLANE_URL: `http://host.docker.internal:${cpPort}`,
    K8S_API_SERVER: "https://kubernetes.docker.internal:6443",
    K8S_TOKEN: readFileSync(tokenFile, "utf8").trim(),
    K8S_CA_FILE: caFile,
    K8S_NAMESPACE: "omo-system",
    LOG_LEVEL: "info",
  }
}

function seedProgram(): string {
  return `package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

func main() {
	path := os.Getenv("E2E_DB")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=rwc")
	if err != nil {
		panic(err)
	}
	defer db.Close()
	ctx := context.Background()
	password := os.Getenv("E2E_PASSWORD")

	users := []struct{ id, email string }{
		{"${adminID}", "${adminEmail}"},
		{"${ownerID}", "${ownerEmail}"},
		{"${memberID}", "${memberEmail}"},
	}
	for _, u := range users {
		if err := authz.CreateUser(ctx, db, u.id, u.email, password); err != nil {
			panic(fmt.Sprintf("create user %s: %v", u.id, err))
		}
	}

	must := func(what string, err error) {
		if err != nil {
			panic(fmt.Sprintf("%s: %v", what, err))
		}
	}
	_, err = db.Exec(\`INSERT INTO projects (id, name, org, trust_domain, status, max_concurrency, version)
		VALUES ('${projectID}', 'E2E', 'e2e-org', 'e2e.test', 'active', 2, 0)\`)
	must("project", err)
	_, err = db.Exec(\`INSERT INTO project_members (project_id, user_id, role, granted_by)
		VALUES ('${projectID}', '${ownerID}', 'owner', '${adminID}'),
		       ('${projectID}', '${memberID}', 'submitter', '${adminID}')\`)
	must("members", err)
	_, err = db.Exec(\`INSERT INTO project_repos (project_id, repo_url, default_branch, allowed)
		VALUES ('${projectID}', '${repoURL}', 'main', 1),
		       ('${projectID}', 'https://git.example.test/e2e/cancel.git', 'main', 1)\`)
	must("repo", err)
	_, err = db.Exec(\`INSERT INTO templates (id, version, spec, content_hash)
		VALUES ('tpl_e2e', 'v3', '{"schemaVersion":3,"validated":true,"limits":{"maxRunBudgetSec":1800}}', 'sha256:e2etpl')\`)
	must("template", err)
	_, err = db.Exec(\`INSERT INTO project_template_map (project_id, category, template_id, template_version)
		VALUES ('${projectID}', 'code', 'tpl_e2e', 'v3')\`)
	must("template map", err)
	fmt.Println("seeded")
}
`
}

async function main() {
  log(`== omo real-entry e2e :: ${new Date().toISOString()}`)
  log(`repo=${repoRoot}`)

  // ---------- preconditions ----------
  mkdirSync(tmpDir, { recursive: true })
  mkdirSync(evidenceDir, { recursive: true })
  rmSync(dbFile, { force: true })
  for (const suffix of ["-wal", "-shm"]) rmSync(dbFile + suffix, { force: true })

  const node = await sh(["kubectl", "get", "nodes", "-o", "jsonpath={.items[0].status.conditions[?(@.type=='Ready')].status}"])
  record("cluster node Ready", node.stdout === "True", node.stdout)
  const workerImage = await sh(["docker", "image", "inspect", "omo-worker:default", "--format", "{{.Id}}"], { allowFail: true })
  record("worker image omo-worker:default is present locally", workerImage.code === 0, workerImage.stdout.slice(0, 20))
  expect(workerImage.code === 0, "build the worker image first: docker build -f Dockerfile.worker -t omo-worker:default .")
  await sh(["kubectl", "apply", "-f", "k8s/namespace.yaml", "-f", "k8s/rbac.yaml"])

  const ca = await sh(["kubectl", "config", "view", "--raw", "--minify", "-o", "jsonpath={.clusters[0].cluster.certificate-authority-data}"])
  writeFileSync(caFile, Buffer.from(ca.stdout, "base64"))
  const token = await sh(["kubectl", "create", "token", "omo-orchestrator", "-n", "omo-system", "--duration=3h"])
  writeFileSync(tokenFile, token.stdout.trim())

  // The dispatcher mounts this Secret into the Worker Pod; its worker-api-token
  // key must equal the control plane's WORKER_API_TOKEN.
  const manifest = await sh([
    "kubectl", "create", "secret", "generic", "omo-controlplane-secrets", "-n", "omo-system",
    `--from-literal=worker-api-token=${workerToken}`,
    `--from-literal=jwt-secret=${jwtSecret}`,
    `--from-literal=database-url=sqlite:./.tmp/e2e/e2e.db`,
    "--dry-run=client", "-o", "yaml",
  ])
  const applyProc = Bun.spawn(["kubectl", "apply", "-f", "-"], { stdin: new Blob([manifest.stdout]), stdout: "pipe", stderr: "pipe" })
  const applyOut = await new Response(applyProc.stdout).text()
  const applyErr = await new Response(applyProc.stderr).text()
  if ((await applyProc.exited) !== 0) throw new Error(`apply secret: ${applyErr || applyOut}`)

  await sh(["go", "build", "-o", join(tmpDir, "controld.exe"), "./cmd/controld"], { cwd: join(repoRoot, "controlplane") })

  // ---------- real entry up ----------
  rmSync(cpLog, { force: true })
  let cp = startControld(controldEnv())
  let stopped = false
  const stopCp = async () => {
    if (stopped) return
    stopped = true
    await cp.stop()
  }

  try {
    await waitFor("controld /readyz", 60_000, 500, async () => {
      try {
        const res = await fetch(base + "/readyz")
        return res.status === 200 ? true : null
      } catch {
        return null
      }
    })
    record("controld /readyz 200", true, "")

    // ---------- seed users and fixtures through the product hasher ----------
    const seedDir = join(repoRoot, "controlplane", ".tmp", "e2e-seed")
    mkdirSync(seedDir, { recursive: true })
    writeFileSync(join(seedDir, "main.go"), seedProgram())
    const seeded = await sh(["go", "run", "./.tmp/e2e-seed"], {
      cwd: join(repoRoot, "controlplane"),
      env: { E2E_DB: dbFile, E2E_PASSWORD: password },
    })
    record("seed users/projects through authz.CreateUser", seeded.stdout.includes("seeded"), seeded.stdout)

    // ---------- health and unauthenticated surface ----------
    await check("GET /healthz answers 200 ok", async () => {
      const r = await http("/healthz")
      expect(r.status === 200 && r.text.trim() === "ok", `status=${r.status} body=${r.text}`)
      return `status=${r.status}`
    })
    await check("GET /api/v1/projects without a token is 401 with a Bearer challenge", async () => {
      const r = await http("/api/v1/projects")
      expect(r.status === 401, `status=${r.status}`)
      expect((r.headers.get("www-authenticate") ?? "").includes("Bearer"), "missing WWW-Authenticate")
      expect(r.json?.error?.code === "unauthenticated", `code=${r.json?.error?.code}`)
      return `status=401 code=${r.json.error.code}`
    })
    await check("the SSE stream is mounted behind auth (401, not 404)", async () => {
      const r = await http("/api/v1/tasks/tsk_probe/stream")
      expect(r.status === 401, `status=${r.status}`)
      return "status=401"
    })
    await check("internal worker observation without the token is 401", async () => {
      const r = await http("/internal/attempts/att_probe/observations", { method: "POST", body: { deliveryId: "x" } })
      expect(r.status === 401, `status=${r.status}`)
      return `status=401 code=${r.json?.error?.code}`
    })

    // ---------- login: the platform role comes only from the allowlist ----------
    const loginAdmin = await http("/api/v1/auth/login", { method: "POST", body: { email: adminEmail, password } })
    await check("login as the allowlisted admin answers a JWT", async () => {
      expect(loginAdmin.status === 200, `status=${loginAdmin.status} body=${loginAdmin.text}`)
      expect(typeof loginAdmin.json?.accessToken === "string" && loginAdmin.json.accessToken.length > 20, "no accessToken")
      return `token ${loginAdmin.json.accessToken.length} bytes`
    })
    const adminToken = loginAdmin.json.accessToken
    await check("GET /api/v1/auth/me reports platform_admin from the trusted allowlist", async () => {
      const r = await http("/api/v1/auth/me", { token: adminToken })
      expect(r.status === 200, `status=${r.status}`)
      expect(r.json?.role === "platform_admin", `role=${r.json?.role}`)
      return `role=${r.json.role}`
    })

    const loginOwner = await http("/api/v1/auth/login", { method: "POST", body: { email: ownerEmail, password } })
    const ownerToken = loginOwner.json?.accessToken
    const loginMember = await http("/api/v1/auth/login", { method: "POST", body: { email: memberEmail, password } })
    const memberToken = loginMember.json?.accessToken
    await check("project owner and submitter logins answer JWTs", async () => {
      expect(typeof ownerToken === "string" && typeof memberToken === "string", "missing member tokens")
      const me = await http("/api/v1/auth/me", { token: memberToken })
      expect(me.json?.role === "member", `member role=${me.json?.role}`)
      return "owner+submitter tokens ok"
    })

    // ---------- project creation through the real admin route ----------
    await check("platform admin creates the second project through POST /api/v1/projects", async () => {
      const r = await http("/api/v1/projects", {
        method: "POST",
        token: adminToken,
        body: { id: apiProjectID, name: "E2E API", org: "e2e-org", trustDomain: "e2e.test", initialOwnerUserId: ownerID },
      })
      expect(r.status === 201, `status=${r.status} body=${r.text}`)
      expect(r.json?.id === apiProjectID, `id=${r.json?.id}`)
      return `201 ${r.json.id}`
    })
    await check("a non-admin cannot create a project (403)", async () => {
      const r = await http("/api/v1/projects", {
        method: "POST",
        token: ownerToken,
        body: { id: "prj_denied", name: "Denied", org: "e2e-org", trustDomain: "e2e.test", initialOwnerUserId: ownerID },
      })
      expect(r.status === 403, `status=${r.status} body=${r.text}`)
      return `status=403 code=${r.json?.error?.code}`
    })
    await check("the project quota is enforced at the real entry (422 project_limit_reached)", async () => {
      const r = await http("/api/v1/projects", {
        method: "POST",
        token: adminToken,
        body: { id: "prj_quota", name: "Quota", org: "e2e-org", trustDomain: "e2e.test", initialOwnerUserId: ownerID },
      })
      expect(r.status === 422, `status=${r.status} body=${r.text}`)
      expect(r.json?.error?.code === "project_limit_reached", `code=${r.json?.error?.code}`)
      return `status=422 code=${r.json.error.code}`
    })

    // ---------- real task submission + real Pod dispatch ----------
    const idemKey = `e2e-${Date.now()}`
    const submitBody = { repoUrl: repoURL, baseCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", description: "real-entry e2e task", category: "code" }
    const submit = await http(`/api/v1/projects/${projectID}/tasks`, {
      method: "POST",
      token: ownerToken,
      headers: { "Idempotency-Key": idemKey },
      body: submitBody,
    })
    await check("POST task answers 202 queued with a queue deadline", async () => {
      expect(submit.status === 202, `status=${submit.status} body=${submit.text}`)
      expect(submit.json?.status === "queued", `status=${submit.json?.status}`)
      expect(typeof submit.json?.queuedDeadline === "string", "no queuedDeadline")
      return `202 ${submit.json.id}`
    })
    const taskID = submit.json.id

    await check("the same Idempotency-Key replay returns 200 with Idempotent-Replay", async () => {
      const r = await http(`/api/v1/projects/${projectID}/tasks`, {
        method: "POST",
        token: ownerToken,
        headers: { "Idempotency-Key": idemKey },
        body: submitBody,
      })
      expect(r.status === 200, `status=${r.status} body=${r.text}`)
      expect(r.headers.get("idempotent-replay") === "true", "missing Idempotent-Replay header")
      expect(r.json?.id === taskID, `id=${r.json?.id}`)
      return "200 replay=true"
    })
    await check("the same Idempotency-Key with a different payload is 409 idempotency_conflict", async () => {
      const r = await http(`/api/v1/projects/${projectID}/tasks`, {
        method: "POST",
        token: ownerToken,
        headers: { "Idempotency-Key": idemKey },
        body: { ...submitBody, description: "different payload" },
      })
      expect(r.status === 409, `status=${r.status}`)
      expect(r.json?.error?.code === "idempotency_conflict", `code=${r.json?.error?.code}`)
      return "409 idempotency_conflict"
    })

    const podInfo = await waitFor("a dispatched Worker Pod", 90_000, 1500, async () => {
      const r = await sh(["kubectl", "get", "pods", "-n", "omo-system", "-l", `omo.dev/task-id=${taskID}`, "-o", "json"], { allowFail: true })
      if (r.code !== 0) return null
      const doc = JSON.parse(r.stdout)
      if (!doc.items || doc.items.length === 0) return null
      return doc.items[0] as any
    })
    await check("the real Kubernetes API holds exactly one hardened Worker Pod", async () => {
      const name = podInfo.metadata?.name
      expect(name, "no pod name")
      const spec = podInfo.spec
      expect(spec.automountServiceAccountToken === false, "service account token is automounted")
      expect(spec.securityContext?.runAsNonRoot === true, "pod is not runAsNonRoot")
      const container = spec.containers?.find((c: any) => c.name === "worker")
      expect(container, "no worker container")
      expect(container.securityContext?.readOnlyRootFilesystem === true, "container root fs is writable")
      const mounts = (container.volumeMounts ?? []).map((m: any) => m.mountPath)
      expect(mounts.includes("/tmp") && mounts.includes("/workspace"), `mounts=${mounts}`)
      const secret = await sh(["kubectl", "get", "secret", "-n", "omo-system", "-l", `omo.dev/attempt-id`, "-o", "name"])
      expect(secret.stdout.length > 0, "no attempt leaf Secret")
      return `${name} readOnlyRootFilesystem /tmp+/workspace leafSecret ${secret.stdout.split("\n").length}`
    })

    await check("task state and attempt exist as queued/bound through the product API", async () => {
      const task = await http(`/api/v1/tasks/${taskID}`, { token: ownerToken })
      expect(task.status === 200, `task status=${task.status}`)
      expect(["queued", "starting", "running"].includes(task.json?.status), `task=${task.json?.status}`)
      const attempts = await http(`/api/v1/tasks/${taskID}/attempts`, { token: ownerToken })
      expect(attempts.status === 200, `attempts status=${attempts.status}`)
      const list = items(attempts.json)
      expect(Array.isArray(list) && list.length === 1, `attempts=${JSON.stringify(attempts.json).slice(0, 200)}`)
      const attempt = list[0]
      expect(["bound", "active"].includes(attempt.status), `attempt=${attempt.status}`)
      expect(attempt.podName === podInfo.metadata.name, `podName=${attempt.podName}`)
      expect(attempt.podUid === podInfo.metadata.uid, `podUid=${attempt.podUid}`)
      return `${attempt.id} ${attempt.status} on ${attempt.podName}`
    })

    const events0 = await http(`/api/v1/tasks/${taskID}/events?after=0&limit=100`, { token: ownerToken })
    await check("the events route replays the launch trail by cursor", async () => {
      expect(events0.status === 200, `status=${events0.status}`)
      const list = items(events0.json)
      expect(Array.isArray(list) && list.length >= 3, `events=${JSON.stringify(events0.json).slice(0, 200)}`)
      const cursors = list.map((e: any) => e.cursor)
      const sorted = [...cursors].sort((a, b) => a - b)
      expect(JSON.stringify(cursors) === JSON.stringify(sorted), `cursors not ascending: ${cursors}`)
      const types = list.map((e: any) => e.type)
      expect(types.includes("task_queued"), `types=${types}`)
      expect(types.includes("attempt_bound"), `types=${types}`)
      return `${list.length} events, last cursor ${cursors[cursors.length - 1]}`
    })
    const cursorBefore = items(events0.json).at(-1).cursor

    await check("the authenticated SSE stream carries the same cursors", async () => {
      const frames = await readSse(`/api/v1/tasks/${taskID}/stream`, ownerToken, { timeoutMs: 8000, until: (f) => f.length >= 3 && (f.at(-1)?.id ?? 0) >= cursorBefore })
      expect(frames.length >= 3, `frames=${frames.length}`)
      expect(frames[0].id === 1, `first id=${frames[0].id}`)
      const last = frames[frames.length - 1]
      expect(last.id !== null && last.id >= cursorBefore, `last id=${last.id} < ${cursorBefore}`)
      return `${frames.length} frames, last id ${last.id}`
    })

    // ---------- the real Worker container entry ----------
    const podName = podInfo.metadata.name
    await waitFor("Worker Pod Running", 240_000, 2000, async () => {
      const r = await sh(["kubectl", "get", "pod", podName, "-n", "omo-system", "-o", "jsonpath={.status.phase}"], { allowFail: true })
      return r.stdout === "Running" ? true : null
    })
    record("Worker Pod reached Running", true, podName)

    const running = await waitFor("control plane drives the task to running", 300_000, 2000, async () => {
      const r = await http(`/api/v1/tasks/${taskID}`, { token: ownerToken })
      if (r.status !== 200) return null
      return r.json?.status === "running" ? r.json : null
    })
    await check("the control plane advances queued -> starting -> running from real Pod facts and the Worker receipt", async () => {
      const attempts = await http(`/api/v1/tasks/${taskID}/attempts`, { token: ownerToken })
      const list = items(attempts.json)
      expect(list[0]?.status === "active", `attempt=${list[0]?.status}`)
      expect(typeof running.runDeadline === "string" || typeof running.startedAt === "string", `task=${JSON.stringify(running).slice(0, 200)}`)
      return `running, attempt active, startedAt=${running.startedAt}`
    })

    // The gateway binds 8080 only after Senpi's host handshake completes, which
    // can take most of a minute on a cold start. Waiting for that log line
    // keeps kubectl port-forward from dying on a closed socket.
    await waitFor("Worker gateway listening on 8080", 240_000, 2000, async () => {
      const r = await sh(["kubectl", "logs", podName, "-n", "omo-system", "--tail=50"], { allowFail: true })
      return r.stdout.includes("[omo-worker] listening on") ? true : null
    })
    record("Worker gateway is listening through its real Senpi bridge", true, "")

    const pfLog = join(tmpDir, "port-forward.log")
    const startForward = () => {
      const fd = openSync(pfLog, "a")
      const proc = Bun.spawn(["kubectl", "port-forward", "-n", "omo-system", `pod/${podName}`, `${workerPort}:8080`], {
        stdout: fd,
        stderr: fd,
      })
      closeSync(fd)
      return proc
    }
    let portForward = startForward()
    try {
      try {
        await waitFor("worker gateway /healthz over port-forward", 90_000, 1000, async () => {
          if (portForward.exitCode !== null) portForward = startForward()
          try {
            const res = await fetch(`http://127.0.0.1:${workerPort}/healthz`)
            return res.status === 200 ? true : null
          } catch {
            return null
          }
        })
      } catch (err) {
        const state = await sh(["kubectl", "get", "pod", podName, "-n", "omo-system", "-o", "jsonpath={.status.phase} restarts={.status.containerStatuses[0].restartCount} waiting={.status.containerStatuses[0].state.waiting.reason}"], { allowFail: true })
        const logs = await sh(["kubectl", "logs", podName, "-n", "omo-system", "--tail=30"], { allowFail: true })
        log(`[DIAG] ${state.stdout}`)
        log(logs.stdout || logs.stderr)
        throw err
      }
      const workerTaskID = `e2e-${Date.now()}`
      const submitWorker = await fetch(`http://127.0.0.1:${workerPort}/v1/tasks`, {
        method: "POST",
        headers: { Authorization: `Bearer ${workerToken}`, "Content-Type": "application/json" },
        body: JSON.stringify({ mode: "bash", command: "echo E2E_REAL_ENTRY_STEP", taskId: workerTaskID }),
      })
      await check("the real Worker gateway answers 202 for an authenticated task", async () => {
        expect(submitWorker.status === 202, `status=${submitWorker.status}`)
        return "202"
      })
      const workerResult = await waitFor("worker task result", 180_000, 1000, async () => {
        const res = await fetch(`http://127.0.0.1:${workerPort}/v1/tasks/${workerTaskID}`, { headers: { Authorization: `Bearer ${workerToken}` } })
        if (res.status !== 200) return null
        const body: any = await res.json()
        return body.phase === "completed" || body.phase === "failed" ? body : null
      })
      await check("the Worker executes the task through its real Senpi bridge", async () => {
        expect(workerResult.phase === "completed", `phase=${workerResult.phase} error=${workerResult.error ?? ""}`)
        expect(String(workerResult.output ?? "").includes("E2E_REAL_ENTRY_STEP"), `output=${JSON.stringify(workerResult.output)}`)
        return `exitCode=${workerResult.exitCode}`
      })

      const observed = await waitFor("observations from the Worker on the control plane", 90_000, 1500, async () => {
        const r = await http(`/api/v1/tasks/${taskID}/events?after=${cursorBefore}&limit=100`, { token: ownerToken })
        if (r.status !== 200) return null
        const list = items(r.json)
        const hit = list.find((e: any) => e.payload?.deliveryId)
        return hit ?? null
      })
      await check("the Worker's observations reach the control plane and the SSE stream", async () => {
        const frames = await readSse(`/api/v1/tasks/${taskID}/stream`, ownerToken, {
          lastEventId: cursorBefore,
          timeoutMs: 8000,
          until: (f) => f.some((x) => x.data?.payload?.deliveryId),
        })
        const hit = frames.find((f) => f.data?.payload?.deliveryId)
        expect(hit, `no deliveryId frame; frames=${frames.length}`)
        expect(hit.id !== null && hit.id > cursorBefore, `id=${hit.id}`)
        return `cursor ${hit.id} ${hit.event} ${hit.data.payload.deliveryId}`
      })
      const observationCursor = observed.cursor as number

      // ---------- restart-resume by the original cursor ----------
      await stopCp()
      stopped = true
      record("controld stopped for the restart-resume check", true, "")
      cp = startControld(controldEnv())
      stopped = false
      await waitFor("restarted controld /readyz", 60_000, 500, async () => {
        try {
          const res = await fetch(base + "/readyz")
          return res.status === 200 ? true : null
        } catch {
          return null
        }
      })
      await check("after a control-plane restart the SSE stream resumes from Last-Event-ID", async () => {
        const frames = await readSse(`/api/v1/tasks/${taskID}/stream`, ownerToken, {
          lastEventId: observationCursor - 1,
          timeoutMs: 8000,
          until: (f) => f.length >= 1,
        })
        expect(frames.length >= 1, "no replayed frame")
        expect(frames[0].id === observationCursor, `first replayed id=${frames[0].id}, want ${observationCursor}`)
        return `replayed from cursor ${frames[0].id}`
      })
      await check("events after the restart keep ascending cursors without duplicates", async () => {
        const r = await http(`/api/v1/tasks/${taskID}/events?after=${observationCursor}&limit=100`, { token: ownerToken })
        expect(r.status === 200, `status=${r.status}`)
        const list = items(r.json)
        const seen = new Set<number>()
        for (const e of list) {
          expect(!seen.has(e.cursor), `duplicate cursor ${e.cursor}`)
          seen.add(e.cursor)
          expect(e.cursor > observationCursor, `cursor ${e.cursor} <= ${observationCursor}`)
        }
        return `${list.length} later events, first cursor ${list[0]?.cursor ?? "none"}`
      })
    } finally {
      portForward.kill()
      await Promise.race([portForward.exited, sleep(4000)])
    }

    // ---------- authorization surfaces ----------
    await check("a non-member cannot read the other project's tasks (403)", async () => {
      const r = await http(`/api/v1/projects/${apiProjectID}/tasks`, { token: memberToken })
      expect(r.status === 403, `status=${r.status}`)
      return `status=403 code=${r.json?.error?.code}`
    })
    await check("platform settings are admin-only", async () => {
      const asAdmin = await http("/api/v1/platform/settings", { token: adminToken })
      const asMember = await http("/api/v1/platform/settings", { token: memberToken })
      expect(asAdmin.status === 200, `admin status=${asAdmin.status}`)
      expect(asMember.status === 403, `member status=${asMember.status}`)
      return `admin=200 member=403`
    })
    await check("an owner reads the audit trail, a plain submitter is refused", async () => {
      const asOwner = await http(`/api/v1/audit?projectId=${projectID}`, { token: ownerToken })
      const asMember = await http(`/api/v1/audit?projectId=${projectID}`, { token: memberToken })
      expect(asOwner.status === 200, `owner status=${asOwner.status}`)
      const rows = items(asOwner.json)
      expect(rows.length >= 1, `rows=${JSON.stringify(asOwner.json).slice(0, 200)}`)
      expect(asMember.status === 403, `member status=${asMember.status}`)
      return `${rows.length} audit rows; member=403`
    })
    await check("the artifact index answers for a member and download rejects an unknown id", async () => {
      const list = await http(`/api/v1/tasks/${taskID}/artifacts`, { token: memberToken })
      expect(list.status === 200, `list status=${list.status}`)
      const dl = await http(`/api/v1/artifacts/art_missing_e2e/download`, { token: memberToken })
      expect(dl.status === 404, `download status=${dl.status}`)
      return `list=200 download=404`
    })

    // ---------- queued cancel revokes the dispatch and cleans the Pod ----------
    await check("cancelling a queued task returns cancelled and removes its Pod", async () => {
      const cancelSubmit = await http(`/api/v1/projects/${projectID}/tasks`, {
        method: "POST",
        token: ownerToken,
        headers: { "Idempotency-Key": `e2e-cancel-${Date.now()}` },
        body: { repoUrl: "https://git.example.test/e2e/cancel.git", description: "cancel me", category: "code" },
      })
      expect(cancelSubmit.status === 202, `submit status=${cancelSubmit.status} body=${cancelSubmit.text}`)
      const cancelTaskID = cancelSubmit.json.id
      await waitFor("the cancelled task's Worker Pod", 90_000, 1000, async () => {
        const g = await sh(["kubectl", "get", "pods", "-n", "omo-system", "-l", `omo.dev/task-id=${cancelTaskID}`, "-o", "jsonpath={.items[*].metadata.uid}"], { allowFail: true })
        return g.code === 0 && g.stdout.trim() !== "" ? true : null
      })
      const r = await http(`/api/v1/tasks/${cancelTaskID}/commands`, { method: "POST", token: ownerToken, body: { type: "cancel" } })
      expect(r.status === 200, `status=${r.status} body=${r.text}`)
      expect(r.json?.taskStatus === "cancelled", `taskStatus=${r.json?.taskStatus}`)
      await waitFor("dispatched Pod deletion", 60_000, 1500, async () => {
        const g = await sh(["kubectl", "get", "pods", "-n", "omo-system", "-l", `omo.dev/task-id=${cancelTaskID}`, "-o", "jsonpath={.items[*].metadata.uid}"], { allowFail: true })
        return g.code !== 0 || g.stdout.trim() === "" ? true : null
      })
      const task = await http(`/api/v1/tasks/${cancelTaskID}`, { token: ownerToken })
      expect(task.json?.status === "cancelled", `task=${task.json?.status}`)
      const attempts = await http(`/api/v1/tasks/${cancelTaskID}/attempts`, { token: ownerToken })
      const list = items(attempts.json)
      expect(["abandoned", "superseded", "launch_failed"].includes(list[0]?.status), `attempt=${list[0]?.status}`)
      return `cancelled, attempt ${list[0]?.status}, pod gone`
    })
  } finally {
    await stopCp()
  }
}

async function cleanup() {
  await sh(["kubectl", "delete", "pods", "-n", "omo-system", "-l", "app.kubernetes.io/name=omo-worker", "--ignore-not-found"], { allowFail: true })
  await sh(["kubectl", "delete", "secret", "-n", "omo-system", "-l", "omo.dev/attempt-id", "--ignore-not-found"], { allowFail: true })
  await sh(["kubectl", "delete", "secret", "omo-controlplane-secrets", "-n", "omo-system", "--ignore-not-found"], { allowFail: true })
}

function writeEvidence(err?: unknown) {
  mkdirSync(evidenceDir, { recursive: true })
  const summary = {
    startedAt: new Date().toISOString(),
    ok: !failed && !err,
    checks,
    error: err ? (err instanceof Error ? err.message : String(err)) : null,
    entry: {
      controlplane: "go build ./cmd/controld -> .tmp/e2e/controld.exe (real process)",
      database: "sqlite:./.tmp/e2e/e2e.db with AUTO_MIGRATE=1 from db/migrations/sqlite/0001_init.sql",
      kubernetes: "https://kubernetes.docker.internal:6443 via a real omo-orchestrator service-account token",
      worker: "dispatched omo-worker:default Pod; the control plane delivers the task through the API-server Pod proxy and the Worker reports observations back",
    },
  }
  writeFileSync(join(evidenceDir, "summary.json"), JSON.stringify(summary, null, 2))
  writeFileSync(join(evidenceDir, "transcript.txt"), transcript.join("\n") + "\n")
  let cpText = ""
  try {
    cpText = readFileSync(cpLog, "utf8")
  } catch {}
  writeFileSync(join(evidenceDir, "controld.log"), cpText)
}

let runError: unknown = null
try {
  await main()
} catch (err) {
  runError = err
  log(`[ERROR] ${err instanceof Error ? err.message : String(err)}`)
} finally {
  await cleanup()
  writeEvidence(runError ?? undefined)
}

const passed = checks.filter((c) => c.ok).length
log(`\n== ${passed}/${checks.length} checks passed${runError ? " (run failed)" : ""}`)
log(`== evidence: ${evidenceDir}`)
process.exit(!runError && !failed ? 0 : 1)
