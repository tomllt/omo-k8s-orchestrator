#!/usr/bin/env bash
set -euo pipefail

# Tasks 40 & 143: Validate executable commands, zero placeholders, and real image tags in runbook.
SECTION="${1:-deploy}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUNBOOK="$REPO_ROOT/docs/ops/deployment-and-migration-runbook.md"
MANIFEST="$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1/images-manifest.json"

if [[ ! -f "$RUNBOOK" ]]; then
  echo "runbook-check: $SECTION section missing executable commands (runbook missing)" >&2
  exit 1
fi

python3 - "$RUNBOOK" "$SECTION" "$MANIFEST" << 'PYEOF'
import json, re, subprocess, sys
from pathlib import Path

runbook = Path(sys.argv[1]).read_text()
section = sys.argv[2].lower()
manifest_path = Path(sys.argv[3])

# Check for forbidden placeholders anywhere in runbook.
placeholders = ["TBD", "<TODO>", "INSERT_", "FIXME", "PLACEHOLDER"]
for ph in placeholders:
    if ph in runbook:
        print(f"runbook-check: forbidden placeholder {ph!r} found", file=sys.stderr)
        sys.exit(1)

header = "## Deploy" if section == "deploy" else "## Rollback"
m = re.search(rf"{re.escape(header)}\n(.*?)(?=\n## |\Z)", runbook, re.S)
if not m:
    print(f"runbook-check: {section} section missing executable commands", file=sys.stderr)
    sys.exit(1)

body = m.group(1)
blocks = re.findall(r"```bash\n(.*?)```", body, re.S)
if not blocks:
    print(f"runbook-check: {section} section missing executable commands", file=sys.stderr)
    sys.exit(1)

for idx, cmd in enumerate(blocks, 1):
    r = subprocess.run(["bash", "-n"], input=cmd, text=True, capture_output=True)
    if r.returncode != 0:
        print(f"runbook-check: syntax error in {section} block {idx}: {r.stderr}", file=sys.stderr)
        sys.exit(1)

# For rollback section, verify referenced image tags exist in built manifest.
if section == "rollback" and manifest_path.exists():
    manifest = json.loads(manifest_path.read_text())
    known_images = {
        manifest["controlplane"]["image"],
        manifest["worker"]["image"],
        manifest["legacyPinned"]["workerImage"],
    }
    referenced = set(re.findall(r"registry\.local/omo/[a-z]+:[A-Za-z0-9._-]+", body))
    unknown = referenced - known_images
    if unknown:
        print(f"runbook-check: rollback references unknown image tags: {sorted(unknown)}", file=sys.stderr)
        sys.exit(1)

print(f"runbook-check: {section} PASS ({len(blocks)} executable bash blocks verified, 0 placeholders)")
PYEOF
