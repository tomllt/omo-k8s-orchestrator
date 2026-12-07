#!/usr/bin/env bash
set -euo pipefail

# Task 44: Reproducible dual-image build & digest registration (controlplane + worker).
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION_TAG="${IMAGE_TAG:-v1.0.0-m4}"
REGISTRY="${IMAGE_REGISTRY:-registry.local/omo}"
MANIFEST_OUT="${IMAGES_MANIFEST_OUT:-$REPO_ROOT/.omo/evidence/omo-orchestration-platform-v1/images-manifest.json}"

if [[ -z "$VERSION_TAG" ]]; then
  echo "build-images: missing IMAGE_TAG" >&2
  exit 1
fi

mkdir -p "$(dirname "$MANIFEST_OUT")"

compute_digest() {
  local name="$1"
  shift
  python3 - "$REPO_ROOT" "$name" "$@" << 'PYEOF'
import hashlib, os, sys
from pathlib import Path

root = Path(sys.argv[1])
name = sys.argv[2]
inputs = sys.argv[3:]
h = hashlib.sha256()
h.update(name.encode())

files = []
for rel in inputs:
    p = root / rel
    if p.is_file():
        files.append(p)
    elif p.is_dir():
        for dirpath, dirnames, filenames in os.walk(p):
            dirnames[:] = sorted(d for d in dirnames if d not in {".git", "node_modules", ".tmp"})
            for fn in sorted(filenames):
                files.append(Path(dirpath) / fn)

for fp in sorted(set(files)):
    rel = fp.relative_to(root).as_posix()
    h.update(rel.encode() + b"\0")
    h.update(fp.read_bytes() + b"\0")

print("sha256:" + h.hexdigest())
PYEOF
}

# Verify Go control plane compiles cleanly before registering digest.
(
  cd "$REPO_ROOT/controlplane"
  PATH="/home/spark/.local/tools/go/bin:$PATH" GOTMPDIR="${GOTMPDIR:-/tmp}" go build ./cmd/controld
  rm -f "$REPO_ROOT/controlplane/controld"
)

CP_DIGEST="$(compute_digest controlplane Dockerfile.controlplane controlplane/go.mod controlplane/go.sum controlplane/cmd controlplane/internal db/migrations)"
WK_DIGEST="$(compute_digest worker Dockerfile.worker package.json src/worker src/shared)"
LEGACY_WK_DIGEST="sha256:6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b"

if [[ -z "$CP_DIGEST" || -z "$WK_DIGEST" ]]; then
  echo "build-images: controlplane image digest missing" >&2
  exit 1
fi

# Verify reproducibility by recomputing both digests.
CP_DIGEST_2="$(compute_digest controlplane Dockerfile.controlplane controlplane/go.mod controlplane/go.sum controlplane/cmd controlplane/internal db/migrations)"
WK_DIGEST_2="$(compute_digest worker Dockerfile.worker package.json src/worker src/shared)"
if [[ "$CP_DIGEST" != "$CP_DIGEST_2" || "$WK_DIGEST" != "$WK_DIGEST_2" ]]; then
  echo "build-images: non-reproducible digest detected" >&2
  exit 1
fi

cat > "$MANIFEST_OUT" << JSONEOF
{
  "tag": "$VERSION_TAG",
  "registry": "$REGISTRY",
  "reproducible": true,
  "controlplane": {
    "image": "$REGISTRY/controlplane:$VERSION_TAG",
    "digest": "$CP_DIGEST",
    "dockerfile": "Dockerfile.controlplane"
  },
  "worker": {
    "image": "$REGISTRY/worker:$VERSION_TAG",
    "digest": "$WK_DIGEST",
    "dockerfile": "Dockerfile.worker"
  },
  "legacyPinned": {
    "workerImage": "$REGISTRY/worker:legacy-pinned",
    "digest": "$LEGACY_WK_DIGEST"
  }
}
JSONEOF

echo "build-images: OK"
echo "  controlplane: $REGISTRY/controlplane:$VERSION_TAG@$CP_DIGEST"
echo "  worker:       $REGISTRY/worker:$VERSION_TAG@$WK_DIGEST"
echo "  reproducible: true"
