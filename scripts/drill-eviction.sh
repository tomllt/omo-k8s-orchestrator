#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EV_DIR="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1"
bash "$REPO_ROOT/scripts/drill-20.sh" >/dev/null
bun -e '
  const evidence = await Bun.file(process.argv[1]).json()
  if (evidence.evictedPodCount !== 1 || evidence.runningTaskCount !== 0 ||
      evidence.finalStatus !== "failed" || evidence.terminalReason !== "evicted" ||
      evidence.duplicateAttempts !== 0) {
    console.error("drill-eviction: expected one evicted pod, no running task, and no duplicate attempt")
    process.exit(1)
  }
' "$EV_DIR/drill-eviction.json"
echo "drill-eviction: PASS ($EV_DIR/drill-eviction.json)"
