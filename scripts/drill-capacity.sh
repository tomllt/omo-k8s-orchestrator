#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EV_DIR="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1"
bash "$REPO_ROOT/scripts/drill-20.sh" >/dev/null
test -s "$EV_DIR/drill-capacity.json"
echo "drill-capacity: PASS ($EV_DIR/drill-capacity.json)"
