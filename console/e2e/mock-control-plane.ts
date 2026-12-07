// Dev-only mock control plane for task-32 browser evidence. It serves the
// built console from console/dist and implements just enough of the four
// signed auth routes to prove the cookie-backed session model:
//
//   POST /api/v1/auth/login   -> access token in JSON + httpOnly refresh cookie
//   POST /api/v1/auth/refresh -> rotates the cookie, returns only an access token
//   GET  /api/v1/auth/me      -> resolves the user from the Bearer access token
//   POST /api/v1/auth/logout  -> clears the cookie
//
// This file is never imported by the app or the Vite build.

import { join, normalize } from "node:path"

const dist = join(import.meta.dir, "..", "dist")
const port = Number(process.env.PORT ?? 5180)
const cookieName = "omo_refresh"

let forceRefresh401 = process.env.MOCK_REFRESH_401 === "1"
let sequence = 0

function envelope(code: string, message: string) {
  return {
    error: {
      code,
      message,
      details: {},
      requestId: `mock-${sequence}`,
    },
  }
}

function json(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  })
}

function refreshCookie(value: string, maxAge = 30 * 24 * 60 * 60): string {
  return `${cookieName}=${value}; HttpOnly; SameSite=Strict; Path=/api/v1/auth; Max-Age=${maxAge}`
}

function cookieFrom(request: Request): string | null {
  const header = request.headers.get("cookie") ?? ""
  const match = new RegExp(`(?:^|;\\s*)${cookieName}=([^;]*)`).exec(header)
  return match?.[1] || null
}

Bun.serve({
  port,
  async fetch(request) {
    const url = new URL(request.url)
    const path = url.pathname
    console.log(`[mock] ${request.method} ${path}`)

    if (path === "/api/v1/auth/login" && request.method === "POST") {
      const body = (await request.json().catch(() => null)) as
        | { email?: unknown; password?: unknown }
        | null
      const email = typeof body?.email === "string" ? body.email.trim() : ""
      const password = typeof body?.password === "string" ? body.password : ""
      if (!email || !password) {
        console.log("[mock] login rejected: missing email or password")
        return json(401, envelope("unauthenticated", "Authentication required"))
      }
      sequence += 1
      const refresh = `refresh-${sequence}`
      console.log(
        `[mock] login accepted email=${email} set-cookie="${cookieName}=<opaque>; HttpOnly; SameSite=Strict; Path=/api/v1/auth"`,
      )
      return json(
        200,
        { accessToken: `access-${sequence}`, user: { id: "u-e2e", email } },
        { "Set-Cookie": refreshCookie(refresh) },
      )
    }

    if (path === "/api/v1/auth/refresh" && request.method === "POST") {
      const cookie = cookieFrom(request)
      const accepted = !forceRefresh401 && cookie !== null
      console.log(
        `[mock] refresh cookiePresent=${cookie !== null} force401=${forceRefresh401} -> ${accepted ? 200 : 401}`,
      )
      if (!accepted) {
        return json(401, envelope("unauthenticated", "Authentication required"))
      }
      sequence += 1
      const refresh = `refresh-${sequence}`
      return json(
        200,
        { accessToken: `access-${sequence}` },
        { "Set-Cookie": refreshCookie(refresh) },
      )
    }

    if (path === "/api/v1/auth/me" && request.method === "GET") {
      const authorization = request.headers.get("authorization") ?? ""
      const accepted = authorization.startsWith("Bearer access-")
      console.log(`[mock] me authorization=${authorization || "<missing>"} -> ${accepted ? 200 : 401}`)
      if (!accepted) {
        return json(401, envelope("unauthenticated", "Authentication required"))
      }
      return json(200, {
        user: { id: "u-e2e", email: "e2e@example.test" },
        roles: { platform: false, projects: [] },
      })
    }

    if (path === "/api/v1/auth/logout" && request.method === "POST") {
      console.log(`[mock] logout cookiePresent=${cookieFrom(request) !== null}`)
      return new Response(null, {
        status: 204,
        headers: { "Set-Cookie": refreshCookie("", 0) },
      })
    }

    if (path === "/__expire") {
      forceRefresh401 = true
      console.log("[mock] expire: cleared the refresh cookie; future refreshes answer 401")
      return new Response(null, {
        status: 204,
        headers: { "Set-Cookie": refreshCookie("", 0) },
      })
    }

    if (path.startsWith("/api/")) {
      return json(404, envelope("not_found", "No such mock route"))
    }

    const filePath = normalize(join(dist, path))
    if (!filePath.startsWith(dist)) return new Response("not found", { status: 404 })
    const file = Bun.file(filePath)
    if (await file.exists()) return new Response(file)
    return new Response(Bun.file(join(dist, "index.html")), {
      headers: { "Content-Type": "text/html; charset=utf-8" },
    })
  },
})

console.log(`[mock] listening on http://127.0.0.1:${port} (dist=${dist})`)
