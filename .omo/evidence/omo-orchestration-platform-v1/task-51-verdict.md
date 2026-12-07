# Task 51: Independent Migration Verdict (15 Signed Tables)

Date: 2026-12-07
Verification command: `TEST_DATABASE_URL=sqlite:./.tmp/t.db go test -v ./internal/testdb -run '^TestParityRealTables$' -count=1`

| Table / Check | M0 / PRD Contract | Verdict |
| --- | --- | --- |
| `users` (10 cols) | PRD 13.1 + M0 §7 | PASS |
| `projects` (9 cols: +`version`, +`allowed_resource_profiles`) | PRD 13.1 + M0 §2 (Task 49) | PASS |
| `project_repos` (5 cols: +`allowed`) | PRD 13.1 + M0 §2 (Task 49) | PASS |
| `project_members` (5 cols) | PRD 13.1 | PASS |
| `project_credentials` (5 cols) | PRD 13.1 | PASS |
| `project_template_map` (4 cols) | PRD 13.1 | PASS |
| `templates` (6 cols) | PRD 13.1 | PASS |
| `tasks` (25 cols: +6 signed submission/deadline cols) | PRD 13.1 + M0 §4 (Task 3) | PASS |
| `tasks_template_binding_check` (truth table, no SQL NULL escape) | M0 §3 (Task 47) | PASS |
| `attempts` (15 cols + `UNIQUE(task_id, id)`) | PRD 13.1/13.2 (Task 50) | PASS |
| `repo_locks` (`repo_locks_single_unreleased_idx` partial unique) | M0 §3 (Task 48) | PASS |
| `task_events` (composite FK `(task_id, attempt_id)` + non-empty check) | M0 §5 (Task 50) | PASS |
| `commands` (composite FK `(task_id, attempt_id)` + non-empty check) | M0 §5 (Task 50) | PASS |
| `artifacts` (8 cols + `artifacts_task_attempt_kind_key`) | PRD 13.1/13.2 | PASS |
| `task_reviews` (`task_reviews_single_accepted_idx` partial unique) | M0 §2/§5 (Task 160) | PASS |
| `audit_log` (10 cols) | PRD 13.1 | PASS |
| 15-table `parity.CompareSchemas` & Postgres DDL column alignment | Task 51 | PASS |
