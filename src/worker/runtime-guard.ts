import { execFileSync } from "node:child_process"

export function assertRpcTokenRequired(env: Record<string, string | undefined>): void {
  if (env.SENPI_RPC_REQUIRE_TOKEN !== "1") {
    throw new Error("worker must refuse to start without RPC token (SENPI_RPC_REQUIRE_TOKEN=1 required)")
  }
}

export interface CheckoutOptions {
  repoUrl: string
  worktreeDir: string
  baseCommit: string
  scopedCredentials?: Record<string, string>
}

export function resolveRepoScopedCredential(
  repoUrl: string,
  scopedCredentials?: Record<string, string>,
): string | undefined {
  if (!scopedCredentials) return undefined
  return scopedCredentials[repoUrl]
}

export function checkoutExactBaseline(opts: CheckoutOptions): { checkedOutCommit: string; credentialScoped: boolean } {
  if (!opts.baseCommit || !/^[a-f0-9]{7,40}$/i.test(opts.baseCommit)) {
    throw new Error("checkout must fail when the baseline is missing")
  }
  const cred = resolveRepoScopedCredential(opts.repoUrl, opts.scopedCredentials)
  const cloneArgs = ["clone", "--no-checkout", "--", opts.repoUrl, opts.worktreeDir]
  if (cred === undefined) {
    execFileSync("git", cloneArgs, { stdio: "pipe" })
  } else {
    // Git reads this configuration only for the clone process. In particular,
    // the header is neither a command-line argument nor clone's persisted config.
    const count = Number(process.env.GIT_CONFIG_COUNT ?? "0")
    const env = {
      ...process.env,
      GIT_CONFIG_COUNT: String(count + 2),
      [`GIT_CONFIG_KEY_${count}`]: `http.${opts.repoUrl}.extraHeader`,
      [`GIT_CONFIG_VALUE_${count}`]: `Authorization: Basic ${Buffer.from(`x-access-token:${cred}`).toString("base64")}`,
      [`GIT_CONFIG_KEY_${count + 1}`]: "http.followRedirects",
      [`GIT_CONFIG_VALUE_${count + 1}`]: "false",
      GIT_TERMINAL_PROMPT: "0",
      GIT_TRACE_CURL: "0",
      GIT_CURL_VERBOSE: "0",
    }
    try {
      execFileSync("git", ["-c", "credential.helper=", ...cloneArgs], { env, stdio: "pipe" })
    } catch {
      // Child process errors include Git's raw output, which may contain credentials.
      throw new Error("git clone failed for the repository with scoped credentials")
    }
  }
  try {
    execFileSync("git", ["-C", opts.worktreeDir, "checkout", "--detach", opts.baseCommit], { stdio: "pipe" })
  } catch {
    throw new Error(`checkout must fail when the baseline is missing: ${opts.baseCommit}`)
  }
  const head = execFileSync("git", ["-C", opts.worktreeDir, "rev-parse", "HEAD"], { encoding: "utf8" }).trim()
  if (!head.startsWith(opts.baseCommit) && opts.baseCommit !== head) {
    throw new Error(`checked out ${head} does not match exact baseline ${opts.baseCommit}`)
  }
  return { checkedOutCommit: head, credentialScoped: cred !== undefined }
}

export interface CancelServerOptions {
  attemptId: string
  podUid: string
  onCancel: (reason: string) => void
}

export function startInternalCancelServer(opts: CancelServerOptions): ReturnType<typeof Bun.serve> {
  return Bun.serve({
    port: 0,
    async fetch(req) {
      const url = new URL(req.url)
      if (req.method !== "POST" || url.pathname !== `/internal/attempts/${opts.attemptId}/cancel`) {
        return new Response(JSON.stringify({ error: "not_found" }), { status: 404 })
      }
      const callerUid = req.headers.get("x-omo-pod-uid")
      const callerAttempt = req.headers.get("x-omo-attempt-id")
      if (callerUid !== opts.podUid || callerAttempt !== opts.attemptId) {
        return new Response(JSON.stringify({ error: "forbidden" }), { status: 403 })
      }
      const body = (await req.json().catch(() => ({}))) as { reason?: string }
      opts.onCancel(body.reason ?? "cancel_requested")
      return new Response(JSON.stringify({ accepted: true, attemptId: opts.attemptId }), {
        status: 202,
        headers: { "content-type": "application/json" },
      })
    },
  })
}

export interface TemplateStep {
  id: string
  kind: string
  tool: string
  timeoutSeconds: number
}

export interface TemplateV3 {
  schemaVersion: string
  id: string
  version: string
  modelTier: string
  toolAllowlist: string[]
  steps: TemplateStep[]
  stopPolicy: { failFast: boolean; maxToolCalls: number }
}

export interface VerificationFinding {
  file: string
  line: number
  message: string
}

export interface VerificationResult {
  exitCode: number
  findings: VerificationFinding[]
}

export async function runTemplateSteps(params: {
  template: TemplateV3
  approvedModelTiers: string[]
  proxyUrl: string
  toolHandlers: Record<string, (step: TemplateStep) => Promise<void>>
  verifier: () => Promise<VerificationResult>
}): Promise<{ executedSteps: string[]; proxyCalls: number; verification: VerificationResult }> {
  const { template, approvedModelTiers, proxyUrl, toolHandlers, verifier } = params
  if (!approvedModelTiers.includes(template.modelTier)) {
    throw new Error(`unapproved model tier: ${template.modelTier}`)
  }

  const executedSteps: string[] = []
  let proxyCalls = 0
  let toolCalls = 0

  for (const step of template.steps) {
    if (!template.toolAllowlist.includes(step.tool)) {
      throw new Error(`a tool outside the allowlist must be refused: ${step.tool}`)
    }
    toolCalls++
    if (toolCalls > template.stopPolicy.maxToolCalls) {
      throw new Error("stopPolicy maxToolCalls exceeded")
    }

    // Call approved model tier via fixture proxy.
    const resp = await fetch(proxyUrl, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ modelTier: template.modelTier, stepId: step.id }),
    })
    if (!resp.ok) {
      throw new Error(`model proxy rejected request: ${resp.status}`)
    }
    proxyCalls++

    const handler = toolHandlers[step.tool]
    if (!handler) {
      throw new Error(`no handler for tool: ${step.tool}`)
    }
    await Promise.race([
      handler(step),
      new Promise<never>((_, reject) =>
        setTimeout(() => reject(new Error(`step ${step.id} timed out`)), step.timeoutSeconds * 1000),
      ),
    ])
    executedSteps.push(step.id)
  }

  const verification = await verifier()
  return { executedSteps, proxyCalls, verification }
}

export interface WorkerArtifactBundle {
  patch: string
  report: {
    baseCommit: string
    modelTier: string
    changedFiles: string[]
    verification: VerificationResult
    pushed: false
    autoMerged: false
  }
}

export function produceWorkerArtifacts(params: {
  worktreeDir: string
  baseCommit: string
  modelTier: string
  verification: VerificationResult
}): WorkerArtifactBundle {
  const patch = execFileSync("git", ["-C", params.worktreeDir, "diff", params.baseCommit], {
    encoding: "utf8",
  })
  if (patch.trim().length === 0) {
    throw new Error("a successful run must produce a non-empty patch and report")
  }
  const filesOut = execFileSync("git", ["-C", params.worktreeDir, "diff", "--name-only", params.baseCommit], {
    encoding: "utf8",
  })
  const changedFiles = filesOut
    .split("\n")
    .map((s) => s.trim())
    .filter(Boolean)

  return {
    patch,
    report: {
      baseCommit: params.baseCommit,
      modelTier: params.modelTier,
      changedFiles,
      verification: params.verification,
      pushed: false,
      autoMerged: false,
    },
  }
}
