// Task 39: Legacy Bun control plane retired in favor of Go controlplane (controlplane/cmd/controld).
// Worker runtime (src/worker/) remains active and unchanged.

export const LEGACY_CONTROL_PLANE_RETIRED = true
export const REPLACEMENT_ENTRYPOINT = "controlplane/cmd/controld"

export function startLegacyControlPlane(): never {
  throw new Error(
    `[omo-orchestrator] Legacy Bun control plane is retired. Start the Go control plane via ${REPLACEMENT_ENTRYPOINT}.`,
  )
}

if (import.meta.main) {
  console.error(
    `[omo-orchestrator] Legacy Bun control plane is retired. Use Go controlplane (${REPLACEMENT_ENTRYPOINT}).`,
  )
  process.exit(1)
}
