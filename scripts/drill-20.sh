#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$REPO_ROOT/scripts/go-toolchain.sh"
EV_DIR="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1"
mkdir -p "$EV_DIR"
if command -v cygpath >/dev/null 2>&1; then
  EV_DIR="$(cygpath -m "$EV_DIR")"
fi
(
  cd "$REPO_ROOT/controlplane"
  TEST_DATABASE_URL="sqlite:$GOTMPDIR/t.db" \
    M4_EVIDENCE_DIR="$EV_DIR" \
    "$GO" test -timeout 30s ./internal/gates -run '^TestM4CombinedDrill$' -count=1
)
test -s "$EV_DIR/drill-20.json"
echo "drill-20: PASS ($EV_DIR/drill-20.json)"
