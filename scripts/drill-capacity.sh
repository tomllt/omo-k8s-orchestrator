#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EV_DIR="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1"
bash "$REPO_ROOT/scripts/drill-20.sh" >/dev/null
bun -e '
  const evidence = await Bun.file(process.argv[1]).json()
  if (evidence.observedQueueReason !== "cluster_capacity" || evidence.finalStatus !== "succeeded") {
    console.error("drill-capacity: the capacity-blocked task must drain to succeeded")
    process.exit(1)
  }
' "$EV_DIR/drill-capacity.json"
echo "drill-capacity: PASS ($EV_DIR/drill-capacity.json)"
