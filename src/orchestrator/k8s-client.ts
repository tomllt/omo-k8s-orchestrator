import { existsSync, readFileSync } from "node:fs"
import type { K8sPodSummary } from "../shared/types.ts"

export interface K8sClientConfig {
  /** Kubernetes API server base URL (e.g. https://kubernetes.default.svc). */
  apiServer: string
  namespace: string
  bearerToken?: string
  /** Skip TLS verification only for self-signed dev clusters when explicitly set. */
  insecureSkipTlsVerify?: boolean
}

export function loadK8sConfigFromEnv(): K8sClientConfig {
  const inClusterHost = process.env.KUBERNETES_SERVICE_HOST
  const inClusterPort = process.env.KUBERNETES_SERVICE_PORT ?? "443"
  const tokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
  const nsPath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

  const apiServer =
    process.env.K8S_API_SERVER ||
    (inClusterHost ? `https://${inClusterHost}:${inClusterPort}` : "http://127.0.0.1:8001")

  const bearerToken =
    process.env.K8S_BEARER_TOKEN || (existsSync(tokenPath) ? readFileSync(tokenPath, "utf8").trim() : undefined)

  const namespace =
    process.env.K8S_NAMESPACE || (existsSync(nsPath) ? readFileSync(nsPath, "utf8").trim() : "omo-system")

  return {
    apiServer: apiServer.replace(/\/+$/, ""),
    namespace,
    bearerToken,
    insecureSkipTlsVerify: process.env.K8S_INSECURE_SKIP_TLS_VERIFY === "true",
  }
}

function toPodSummary(raw: Record<string, unknown>, fallbackNs: string): K8sPodSummary {
  const metadata = (raw.metadata ?? {}) as Record<string, unknown>
  const status = (raw.status ?? {}) as Record<string, unknown>
  const conditions = Array.isArray(status.conditions) ? (status.conditions as Array<Record<string, unknown>>) : []
  const readyCond = conditions.find((c) => c.type === "Ready")
  const ready = readyCond?.status === "True"

  return {
    name: String(metadata.name ?? ""),
    namespace: String(metadata.namespace ?? fallbackNs),
    uid: typeof metadata.uid === "string" ? metadata.uid : undefined,
    phase: (status.phase as K8sPodSummary["phase"]) ?? "Pending",
    podIP: typeof status.podIP === "string" ? status.podIP : undefined,
    ready,
    reason: typeof status.reason === "string" ? status.reason : undefined,
    message: typeof status.message === "string" ? status.message : undefined,
    labels: (metadata.labels as Record<string, string> | undefined) ?? undefined,
    annotations: (metadata.annotations as Record<string, string> | undefined) ?? undefined,
  }
}

export class KubernetesRestClient {
  readonly cfg: K8sClientConfig

  constructor(cfg: K8sClientConfig) {
    this.cfg = cfg
  }

  private headers(): Record<string, string> {
    const h: Record<string, string> = {
      Accept: "application/json",
      "Content-Type": "application/json",
    }
    if (this.cfg.bearerToken) {
      h.Authorization = `Bearer ${this.cfg.bearerToken}`
    }
    return h
  }

  private async request(path: string, init: RequestInit = {}): Promise<Response> {
    const url = `${this.cfg.apiServer}${path}`
    const fetchInit: RequestInit & { tls?: { rejectUnauthorized?: boolean } } = {
      ...init,
      headers: { ...this.headers(), ...(init.headers as Record<string, string> | undefined) },
    }
    if (this.cfg.insecureSkipTlsVerify && url.startsWith("https://")) {
      fetchInit.tls = { rejectUnauthorized: false }
    }
    return fetch(url, fetchInit)
  }

  async createPod(podManifest: Record<string, unknown>, namespace = this.cfg.namespace): Promise<K8sPodSummary> {
    const res = await this.request(`/api/v1/namespaces/${encodeURIComponent(namespace)}/pods`, {
      method: "POST",
      body: JSON.stringify(podManifest),
    })
    if (!res.ok) {
      const text = await res.text()
      throw new Error(`K8s createPod failed (${res.status}): ${text}`)
    }
    return toPodSummary((await res.json()) as Record<string, unknown>, namespace)
  }

  async getPod(name: string, namespace = this.cfg.namespace): Promise<K8sPodSummary | null> {
    const res = await this.request(
      `/api/v1/namespaces/${encodeURIComponent(namespace)}/pods/${encodeURIComponent(name)}`,
      { method: "GET" },
    )
    if (res.status === 404) return null
    if (!res.ok) {
      const text = await res.text()
      throw new Error(`K8s getPod(${name}) failed (${res.status}): ${text}`)
    }
    return toPodSummary((await res.json()) as Record<string, unknown>, namespace)
  }

  async listManagedPods(labelSelector = "app.kubernetes.io/managed-by=omo-orchestrator", namespace = this.cfg.namespace): Promise<K8sPodSummary[]> {
    const qs = new URLSearchParams({ labelSelector }).toString()
    const res = await this.request(`/api/v1/namespaces/${encodeURIComponent(namespace)}/pods?${qs}`, {
      method: "GET",
    })
    if (!res.ok) {
      const text = await res.text()
      throw new Error(`K8s listPods failed (${res.status}): ${text}`)
    }
    const body = (await res.json()) as { items?: Array<Record<string, unknown>> }
    return (body.items ?? []).map((item) => toPodSummary(item, namespace))
  }

  async deletePod(name: string, namespace = this.cfg.namespace, gracePeriodSeconds = 5): Promise<boolean> {
    const res = await this.request(
      `/api/v1/namespaces/${encodeURIComponent(namespace)}/pods/${encodeURIComponent(name)}?gracePeriodSeconds=${gracePeriodSeconds}`,
      { method: "DELETE" },
    )
    if (res.status === 404) return false
    if (!res.ok) {
      const text = await res.text()
      throw new Error(`K8s deletePod(${name}) failed (${res.status}): ${text}`)
    }
    return true
  }
}
