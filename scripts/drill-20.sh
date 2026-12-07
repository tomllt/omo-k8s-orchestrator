#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EV_DIR="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1"
mkdir -p "$EV_DIR" "$REPO_ROOT/.tmp"
(
  cd "$REPO_ROOT/controlplane"
  PATH="/home/spark/.local/tools/go/bin:$PATH" GOTMPDIR="${GOTMPDIR:-/working_dir/c_f5a24646eeb0f8e0/.gotmp}" \
    TEST_DATABASE_URL="sqlite:$REPO_ROOT/.tmp/t.db" \
    M4_EVIDENCE_DIR="$EV_DIR" \
    go test -timeout 30s ./internal/gates -run '^TestM4CombinedDrill$' -count=1 >/dev/null
)
test -s "$EV_DIR/drill-20.json"
echo "drill-20: PASS ($EV_DIR/drill-20.json)"
