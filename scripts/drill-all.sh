#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EV_DIR="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1"
bash "$REPO_ROOT/scripts/drill-20.sh"
test -s "$EV_DIR/drill-20.json"
test -s "$EV_DIR/drill-capacity.json"
test -s "$EV_DIR/drill-eviction.json"
test -s "$EV_DIR/m4.json"
echo "drill-all: PASS ($EV_DIR/m4.json)"
