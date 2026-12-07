#!/usr/bin/env bash
# db-test.sh verifies that TEST_DATABASE_URL points at a reachable SQLite test
# database. It never sets or exports TEST_DATABASE_URL: the caller owns it.
#
#   TEST_DATABASE_URL=sqlite:./.tmp/omo-test.db bash scripts/db-test.sh
#
# Postgres is deferred to task 4b; a postgres:// value is rejected loudly rather
# than silently replaced by SQLite. The probe itself is Bun (bun:sqlite).
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

if [[ -z "${TEST_DATABASE_URL:-}" || -z "${TEST_DATABASE_URL//[[:space:]]/}" ]]; then
	printf '%s\n' "db-test: TEST_DATABASE_URL is unset or empty; set it to a sqlite: path" >&2
	exit 2
fi

if ! command -v bun >/dev/null 2>&1; then
	printf '%s\n' "db-test: bun is required to probe TEST_DATABASE_URL (SELECT 1)" >&2
	exit 3
fi

exec bun "${script_dir}/db-test.ts"
