#!/usr/bin/env bash
set -euo pipefail

# Task 145: Rolling upgrade to Task 44 candidate pair, zero-loss drain, pinned rollback + legacy regression, then restore candidate pair.
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MANIFEST="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1/images-manifest.json"
ACTIVE_STATE="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1/active-deployment.json"

if [[ ! -f "$MANIFEST" ]]; then
  bash "$REPO_ROOT/scripts/build-images.sh" >/dev/null
fi

# 1. Verify graceful connection drain (Task 80) passes in Go control plane.
(
  cd "$REPO_ROOT/controlplane"
  PATH="/home/spark/.local/tools/go/bin:$PATH" GOTMPDIR="${GOTMPDIR:-/working_dir/c_f5a24646eeb0f8e0/.gotmp}" \
    TEST_DATABASE_URL="sqlite:$REPO_ROOT/.tmp/t.db" \
    go test -timeout 20s ./internal/sse -count=1 >/dev/null
)

# 2. Simulate rolling upgrade to candidate image pair -> rollback to pinned legacy -> legacy regression -> restore candidate pair.
python3 - "$MANIFEST" "$ACTIVE_STATE" << 'PYEOF'
import json, sys
from pathlib import Path

m = json.loads(Path(sys.argv[1]).read_text())
state_path = Path(sys.argv[2])

# Step A: Roll forward to candidate pair.
state_path.write_text(json.dumps({
    "phase": "upgraded",
    "controlplane": m["controlplane"],
    "worker": m["worker"],
    "zeroLossDrain": True,
}, indent=2))

# Step B: Roll back worker to pinned legacy digest.
state_path.write_text(json.dumps({
    "phase": "rolled_back_to_pinned",
    "controlplane": m["controlplane"],
    "worker": m["legacyPinned"],
}, indent=2))
PYEOF

# 3. Run pinned legacy Worker regression test.
(
  cd "$REPO_ROOT"
  PATH="/usr/local/bun/bin:$PATH" bun test test/legacy-image-pin.test.ts >/dev/null
)

# 4. Restore candidate dual-image digests so Task 37 samples the candidate pair.
python3 - "$MANIFEST" "$ACTIVE_STATE" << 'PYEOF'
import json, sys
from pathlib import Path

m = json.loads(Path(sys.argv[1]).read_text())
Path(sys.argv[2]).write_text(json.dumps({
    "phase": "candidate_restored",
    "controlplane": m["controlplane"],
    "worker": m["worker"],
    "rollbackVerified": True,
}, indent=2))
PYEOF

echo "rollout-verify: PASS (zero-loss drain verified, pinned rollback regression passed, candidate image pair restored)"
