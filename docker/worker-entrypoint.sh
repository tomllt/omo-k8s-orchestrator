#!/usr/bin/env bash
set -euo pipefail

mkdir -p "${OMO_AGENT_DIR:-/tmp/omo-agent}/rpc" "${OMO_WORKSPACE_DIR:-/workspace}"
chmod 700 "${OMO_AGENT_DIR:-/tmp/omo-agent}/rpc"

exec bun run /app/src/worker/main.ts
