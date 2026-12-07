import { describe, expect, test } from "bun:test"
import { getAuthState, setAuthState } from "./auth-core"
import { buildStreamUrl, TaskEventStream } from "./sse"

describe("SSE stream auth path (Task 137)", () => {
  test("never places tokens in URL query string and refreshes on 401", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "expired_tok", expiresAt: null, user: { id: "u1", email: "u1@example.com" } },
    })

    const requestedUrls: string[] = []
    const authHeaders: (string | null)[] = []
    let call = 0

    const stream = new TaskEventStream(
      {
        taskId: "tsk_auth",
        fetchImpl: (async (input: RequestInfo | URL, init?: RequestInit) => {
          call += 1
          requestedUrls.push(String(input))
          authHeaders.push(new Headers(init?.headers).get("Authorization"))
          if (call === 1) {
            return new Response(null, { status: 401 })
          }
          return new Response("", { status: 200 })
        }) as unknown as typeof fetch,
      },
      {
        onEvent: () => {},
        onUnauthorized: async () => "fresh_tok",
      },
    )

    await stream.connect()
    await stream.done
    expect(buildStreamUrl("tsk_auth")).toBe("/api/v1/tasks/tsk_auth/stream")
    for (const u of requestedUrls) {
      expect(u).not.toContain("token=")
      expect(u).not.toContain("expired_tok")
      expect(u).not.toContain("fresh_tok")
    }
    expect(authHeaders).toEqual(["Bearer expired_tok", "Bearer fresh_tok"])
  })

  test("clears session when 401 cannot be refreshed", async () => {
    setAuthState({
      status: "signed-in",
      session: { accessToken: "dead_tok", expiresAt: null, user: { id: "u1", email: "u1@example.com" } },
    })
    const stream = new TaskEventStream(
      {
        taskId: "tsk_dead",
        fetchImpl: (async () => new Response(null, { status: 401 })) as unknown as typeof fetch,
      },
      {
        onEvent: () => {},
        onUnauthorized: async () => null,
      },
    )
    await stream.connect()
    await stream.done
    expect(getAuthState().status).toBe("signed-out")
  })
})
