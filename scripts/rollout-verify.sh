#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MANIFEST="${IMAGES_MANIFEST_OUT:-$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1/images-manifest.json}"
component="${1:-}"

if [[ ( "$component" != controlplane && "$component" != worker ) || $# -gt 2 ]]; then
  echo "usage: $0 {controlplane|worker} [deployment.json]" >&2
  exit 1
fi
if [[ $# -eq 2 && ! -f "$2" ]]; then
  echo "rollout-verify: deployment file not found: $2" >&2
  exit 1
fi
if [[ ! -f "$MANIFEST" ]]; then
  echo "rollout-verify: image manifest not found: $MANIFEST" >&2
  exit 1
fi

deployment_json() {
  if [[ $# -eq 2 ]]; then
    cat -- "$2"
  else
    kubectl get deployment "$component" -o json
  fi
}

deployment_json "$@" | bun -e '
  const [manifest, component] = process.argv.slice(1)
  const { image, digest } = (await Bun.file(manifest).json())[component]
  const { kind, metadata, spec, status } = await Bun.stdin.json()
  const container = spec?.template?.spec?.containers?.find(({ name }) => name === component)
  const repository = image.replace(/:[^/:]+$/, "")
  const [deployedImage, deployedDigest] = (container?.image ?? "").split("@")
  if (kind !== "Deployment" || !/^sha256:[a-f0-9]{64}$/.test(digest) ||
      deployedDigest !== digest || (deployedImage !== image && deployedImage !== repository)) {
    console.error(`rollout-verify: ${component} deployment image does not match ${image}@${digest}`)
    process.exit(1)
  }
  const replicas = spec.replicas ?? 1
  if (replicas < 1 || !Number.isInteger(metadata?.generation) ||
      status?.observedGeneration !== metadata.generation || status?.replicas !== replicas ||
      status?.updatedReplicas !== replicas || status?.readyReplicas !== replicas) {
    console.error(`rollout-verify: ${component} requires ${replicas} updated, ready replicas at the current generation`)
    process.exit(1)
  }
' "$MANIFEST" "$component"

source "$REPO_ROOT/scripts/go-toolchain.sh"
(
  cd "$REPO_ROOT/controlplane"
  TEST_DATABASE_URL="sqlite:$GOTMPDIR/t.db" "$GO" test -timeout 20s ./internal/sse -count=1 >/dev/null
)

echo "rollout-verify: PASS ($component image digest and readiness verified; SSE tests passed)"
