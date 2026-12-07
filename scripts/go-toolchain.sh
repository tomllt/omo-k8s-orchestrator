#!/usr/bin/env bash
# Source from an operational script before invoking Go.
if ! GO="$(command -v go)"; then
  if [[ -z "${GOROOT:-}" || ! -x "$GOROOT/bin/go" ]]; then
    echo "Go was not found on PATH or under GOROOT" >&2
    exit 1
  fi
  GO="$GOROOT/bin/go"
fi

GO_TEMP="$(mktemp -d)"
trap 'rm -rf -- "$GO_TEMP"' EXIT
export GOTMPDIR="$GO_TEMP"
if command -v cygpath >/dev/null 2>&1; then
  export GOTMPDIR="$(cygpath -m "$GO_TEMP")"
fi
