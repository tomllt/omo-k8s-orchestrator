import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import { runTemplateSteps, type TemplateV3 } from "../src/worker/runtime-guard.ts"

describe("Task 98: approved model tier, ordered steps, tool allowlist & independent verification", () => {
  const tplPath = join(import.meta.dir, "..", "testdata", "template-v3.json")
  const baseTpl = JSON.parse(readFileSync(tplPath, "utf8")) as TemplateV3

  test("refuses tools outside allowlist and executes approved steps in order via proxy", async () => {
    const proxyRequests: Array<{ modelTier: string; stepId: string }> = []
    const proxy = Bun.serve({
      port: 0,
      async fetch(req) {
        const body = (await req.json()) as { modelTier: string; stepId: string }
        proxyRequests.push(body)
        return new Response(JSON.stringify({ ok: true }), { status: 200 })
      },
    })

    try {
      // Disallowed tool must be refused.
      const badTpl: TemplateV3 = {
        ...baseTpl,
        steps: [{ id: "step-bad", kind: "exec", tool: "curl_exfiltrate", timeoutSeconds: 5 }],
      }
      await expect(
        runTemplateSteps({
          template: badTpl,
          approvedModelTiers: ["standard"],
          proxyUrl: `http://127.0.0.1:${proxy.port}`,
          toolHandlers: {},
          verifier: async () => ({ exitCode: 0, findings: [] }),
        }),
      ).rejects.toThrow("a tool outside the allowlist must be refused")

      // Approved steps run strictly in order via fixture proxy and produce verification evidence.
      const order: string[] = []
      const res = await runTemplateSteps({
        template: baseTpl,
        approvedModelTiers: ["standard"],
        proxyUrl: `http://127.0.0.1:${proxy.port}`,
        toolHandlers: {
          read_file: async (s) => {
            order.push(s.id)
          },
          write_file: async (s) => {
            order.push(s.id)
          },
          bash_test: async (s) => {
            order.push(s.id)
          },
        },
        verifier: async () => ({
          exitCode: 0,
          findings: [{ file: "src/app.ts", line: 42, message: "all assertions passed" }],
        }),
      })

      expect(order).toEqual(["step-1-inspect", "step-2-edit", "step-3-verify"])
      expect(res.proxyCalls).toBe(3)
      expect(proxyRequests.every((r) => r.modelTier === "standard")).toBe(true)
      expect(res.verification.exitCode).toBe(0)
      expect(res.verification.findings[0]).toEqual({
        file: "src/app.ts",
        line: 42,
        message: "all assertions passed",
      })
    } finally {
      proxy.stop(true)
    }
  })
})
