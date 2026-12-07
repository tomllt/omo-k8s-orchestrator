import { PageHeader } from "../components/PageHeader"

export interface PlatformSettingsData {
  clusterName: string
  isolationTier: string
  defaultQueueTtlSec: number
  maxActiveProjects: number
  allowedResourceProfiles: string[]
  retentionDays: number
  presignMaxTtlSec: number
}

export interface PlatformSettingsPageProps {
  isPlatformAdmin?: boolean
  settings?: PlatformSettingsData
}

const DEFAULT_SETTINGS: PlatformSettingsData = {
  clusterName: "omo-prod-east",
  isolationTier: "gvisor-hardened",
  defaultQueueTtlSec: 1800,
  maxActiveProjects: 5,
  allowedResourceProfiles: ["small", "medium", "large"],
  retentionDays: 30,
  presignMaxTtlSec: 900,
}

export function PlatformSettingsPage({
  isPlatformAdmin = true,
  settings = DEFAULT_SETTINGS,
}: PlatformSettingsPageProps) {
  return (
    <>
      <PageHeader
        eyebrow="L4 · Platform · Read-only"
        title="Platform settings"
        lede="Deployment-configured cluster, isolation tier, and policy summary. Managed via IaC; read-only in console."
      />

      {!isPlatformAdmin ? (
        <section className="panel" role="alert" data-testid="settings-forbidden">
          <h2>Platform administrator access required</h2>
          <p>Only deployment-configured platform administrators may inspect global cluster settings.</p>
        </section>
      ) : (
        <section className="panel" aria-label="Read-only platform settings" data-testid="settings-readonly">
          <p role="note">Read-only deployment configuration — no write mutations are permitted from the console.</p>
          <dl>
            <dt>Cluster</dt>
            <dd>{settings.clusterName}</dd>
            <dt>Isolation tier</dt>
            <dd>{settings.isolationTier}</dd>
            <dt>Default queue TTL</dt>
            <dd>{settings.defaultQueueTtlSec}s</dd>
            <dt>Max active projects</dt>
            <dd>{settings.maxActiveProjects}</dd>
            <dt>Allowed resource profiles</dt>
            <dd>{settings.allowedResourceProfiles.join(", ")}</dd>
            <dt>Artifact &amp; event retention</dt>
            <dd>{settings.retentionDays} days</dd>
            <dt>Presigned download max TTL</dt>
            <dd>{settings.presignMaxTtlSec}s</dd>
          </dl>
        </section>
      )}
    </>
  )
}
