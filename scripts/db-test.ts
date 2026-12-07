// Probe TEST_DATABASE_URL with SELECT 1. Invoked by scripts/db-test.sh.
//
// Accepted form: sqlite:<path> (also sqlite:///absolute/path and
// sqlite::memory:). Postgres is deferred to task 4b; this script never falls
// back from an unsupported scheme to SQLite.
//
// The variable is read from the caller's environment and is never modified or
// exported by this script.
import { Database } from "bun:sqlite";
import { mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";

const varName = "TEST_DATABASE_URL";
const raw = process.env[varName];

if (raw === undefined || raw.trim() === "") {
  console.error(`db-test: ${varName} is unset or empty; set it to a sqlite: path`);
  process.exit(2);
}

const url = raw.trim();

function fail(message: string): never {
  console.error(`db-test: ${message}`);
  process.exit(1);
}

if (!url.toLowerCase().startsWith("sqlite:")) {
  const scheme = url.includes(":") ? url.slice(0, url.indexOf(":") + 1) : url;
  fail(`${varName} must be a sqlite: path (got ${scheme}); Postgres support is deferred to task 4b`);
}

let path = url.slice("sqlite:".length);
// sqlite:///abs/path and sqlite://relative/path both mean the path after the
// scheme's slashes. Keep ":memory:" symbolic.
if (path.startsWith("//")) {
  path = path.slice(2);
}
if (path === "") {
  fail(`${varName} has an empty sqlite: path`);
}
if (path !== ":memory:") {
  path = resolve(path);
  mkdirSync(dirname(path), { recursive: true });
}

let db: Database | undefined;
try {
  db = new Database(path, { create: true });
  const row = db.query("SELECT 1 AS one").get() as { one: number } | null;
  if (row?.one !== 1) {
    fail(`sqlite ${path}: SELECT 1 returned ${JSON.stringify(row)}`);
  }
  console.log(`db-test: sqlite ${path}: SELECT 1 -> ${row.one}`);
} catch (error) {
  fail(`sqlite ${path}: cannot open/query database: ${(error as Error).message}`);
} finally {
  db?.close();
}
