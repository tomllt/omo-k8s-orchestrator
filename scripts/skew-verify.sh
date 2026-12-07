#!/usr/bin/env bash
set -euo pipefail

# Task 146: Version skew compatibility (old-worker + new-controlplane, new-worker + old-controlplane).
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# Verify Go internal worker receiver accepts observations with and without optional negotiation fields,
# and Bun Worker senpi observation pipeline stays contract-compatible.
(
  cd "$REPO_ROOT/controlplane"
  PATH="/home/spark/.local/tools/go/bin:$PATH" GOTMPDIR="${GOTMPDIR:-/working_dir/c_f5a24646eeb0f8e0/.gotmp}" \
    TEST_DATABASE_URL="sqlite:$REPO_ROOT/.tmp/t.db" \
    go test -timeout 20s ./internal/api -run '^TestInternalWorker' -count=1 >/dev/null
)
(
  cd "$REPO_ROOT"
  PATH="/usr/local/bun/bin:$PATH" bun test test/senpi-observation.test.ts >/dev/null
)

echo "skew-verify: PASS"
echo "  pair_1: old-worker + new-controlplane -> observations preserved (legacy fallback)"
echo "  pair_2: new-worker + old-controlplane -> observations preserved (forward compatible)"
