-- 0001_init.sql - authoritative Postgres DDL for the OMO orchestration
-- platform (PRD 13.1).
--
-- Scope of this migration unit: the 15 core table names, their primary keys,
-- the full PRD 13.1 column sets of all fifteen tables with their foreign keys,
-- the tasks_template_binding_check, the unnamed task_reviews unique key from
-- 13.1, the three PRD 13.2 named unique keys on tasks, attempts and artifacts,
-- and the enumerated CHECK constraints on users.status, tasks.status,
-- attempts.status, commands.state, artifacts.kind and task_reviews.decision.
-- Secondary indexes (PRD 13.1's task_events cursor index) and cross-row
-- constraints are added by later units; do not infer the final 13.2 contract
-- from this file yet.
--
-- The SQLite test fixture in db/migrations/sqlite/0001_init.sql is derived
-- from this file and must declare the same table set (guarded by
-- controlplane/internal/testdb/ddl_test.go).

-- Control-plane users (identity source of truth).
CREATE TABLE users (
  id            text PRIMARY KEY,
  email         text NOT NULL UNIQUE,
  password_hash text NOT NULL,
  status        text NOT NULL DEFAULT 'active'
                CHECK (status IN ('active', 'disabled')),
  refresh_token_hash text,
  refresh_token_sid  text,
  refresh_token_expires_at timestamptz,
  refresh_token_rotated_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);

-- Projects (organisation, trust domain, status).
CREATE TABLE projects (
  id            text PRIMARY KEY,
  name          text NOT NULL,
  org           text NOT NULL,
  trust_domain  text NOT NULL,
  status        text NOT NULL DEFAULT 'active',
  max_concurrency int NOT NULL DEFAULT 2,
  created_at    timestamptz NOT NULL DEFAULT now()
);

-- Project repository allow-list.
CREATE TABLE project_repos (
  project_id    text NOT NULL REFERENCES projects(id),
  repo_url      text NOT NULL,
  default_branch text NOT NULL,
  write_policy  text NOT NULL DEFAULT 'single_writer',
  PRIMARY KEY (project_id, repo_url)
);

-- Project members and roles (FR-2).
CREATE TABLE project_members (
  project_id    text NOT NULL REFERENCES projects(id),
  user_id       text NOT NULL REFERENCES users(id),
  role          text NOT NULL,
  granted_by    text NOT NULL REFERENCES users(id),
  granted_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, user_id)
);

-- Project credentials (write-only; ciphertext and fingerprint only).
CREATE TABLE project_credentials (
  project_id    text NOT NULL REFERENCES projects(id),
  name          text NOT NULL,
  cipher_ref    text NOT NULL,
  fingerprint   text NOT NULL,
  updated_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, name)
);

-- Category-to-template mapping (FR-7).
CREATE TABLE project_template_map (
  project_id    text NOT NULL REFERENCES projects(id),
  category      text NOT NULL,
  template_id   text NOT NULL,
  template_version text NOT NULL,
  PRIMARY KEY (project_id, category)
);

-- Flow templates.
CREATE TABLE templates (
  id            text NOT NULL,
  version       text NOT NULL,
  spec          jsonb NOT NULL,
  content_hash  text NOT NULL,
  impact_list   jsonb,
  published_at  timestamptz,
  PRIMARY KEY (id, version)
);

-- Tasks (template may be empty until classification binds one).
-- PRD 13.2 named unique key tasks_project_idempotency_key; exact column list
-- from the 13.1 tasks definition and FR-6:
--   UNIQUE (project_id, idempotency_key)
--
-- last_event_cursor is the highest cursor allocated to this task's event log;
-- retention_pruned_through is the highest cursor deleted by retention and
-- starts at 0 (plan task 3 card). Neither is derived with MAX().
CREATE TABLE tasks (
  id            text PRIMARY KEY,
  project_id    text NOT NULL REFERENCES projects(id),
  category      text,
  template_id   text,
  template_version text,
  template_hash text,
  status        text NOT NULL,
  queue_reason  text,
  base_commit   text,
  run_budget_sec int,
  requested_resources jsonb,
  idempotency_key text,
  version       bigint NOT NULL DEFAULT 0,
  created_at    timestamptz NOT NULL DEFAULT now(),
  queued_at     timestamptz,
  started_at    timestamptz,
  finished_at   timestamptz,
  last_event_cursor bigint NOT NULL DEFAULT 0,
  retention_pruned_through bigint NOT NULL DEFAULT 0,
  CONSTRAINT tasks_project_idempotency_key UNIQUE (project_id, idempotency_key),
  -- PRD 13.1 tasks: needs_classification is the only status that must not have
  -- a bound template yet.
  CONSTRAINT tasks_template_binding_check CHECK (status <> 'needs_classification' OR template_id IS NULL),
  -- PRD 9.1 task state machine, verbatim.
  CONSTRAINT tasks_status_check CHECK (status IN (
    'needs_classification', 'queued', 'starting', 'running', 'succeeded',
    'failed', 'failed_verification', 'waiting_approval', 'rejected',
    'expired', 'failed_start', 'cancelled', 'cancel_requested'
  ))
);

-- Attempts (launch intent, three-phase clocks, cost attribution).
-- PRD 13.2 #2 (attempts.fence is monotonic) with the exact column list from
-- the 13.1 attempts definition:
--   UNIQUE (task_id, fence)
CREATE TABLE attempts (
  id            text PRIMARY KEY,
  task_id       text NOT NULL REFERENCES tasks(id),
  fence         bigint NOT NULL,
  status        text NOT NULL,
  pod_name      text,
  pod_uid       text,
  image_digest  text,
  launch_intent jsonb,
  durable_session_id text,
  queued_deadline  timestamptz,
  start_deadline   timestamptz,
  run_deadline     timestamptz,
  cpu_millicores   int,
  core_seconds     numeric(12,3),
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT attempts_task_fence_key UNIQUE (task_id, fence),
  -- PRD 9.2 attempt state machine, verbatim.
  CONSTRAINT attempts_status_check CHECK (status IN (
    'planned', 'launching', 'bound', 'active', 'completed', 'failed',
    'aborted', 'lost', 'abandoned', 'launch_failed', 'superseded'
  ))
);

-- Repository write locks (FR-13).
CREATE TABLE repo_locks (
  project_id text NOT NULL,
  repo_url text NOT NULL,
  task_id text NOT NULL REFERENCES tasks(id),
  acquired_at timestamptz NOT NULL DEFAULT now(),
  released_at timestamptz,
  PRIMARY KEY (project_id, repo_url, task_id)
);

-- Events (attempt_id nullable: queue/classification events precede attempts).
-- PRD 13.2 constraint name: task_events_pkey. The cursor is a per-task
-- monotonic counter allocated in the inserting transaction, never from MAX().
CREATE TABLE task_events (
  task_id text NOT NULL,
  attempt_id text,
  cursor bigint NOT NULL,
  type text NOT NULL,
  at timestamptz NOT NULL,
  payload jsonb NOT NULL,
  CONSTRAINT task_events_pkey PRIMARY KEY (task_id, cursor)
);

-- Commands (attempt_id nullable: queue-time cancel precedes attempts).
CREATE TABLE commands (
  id text PRIMARY KEY,
  task_id text NOT NULL REFERENCES tasks(id),
  attempt_id text,
  session_id text,
  expected_turn text,
  type text NOT NULL,
  state text NOT NULL,
  reject_reason text,
  payload jsonb,
  recorded_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- PRD 9.3 receipt states: FR-29 says six (recorded, accepted, applied,
  -- completed, rejected, unknown); 9.3's "five" prose contradicts its graph.
  CONSTRAINT commands_state_check CHECK (state IN (
    'recorded', 'accepted', 'applied', 'completed', 'rejected', 'unknown'
  ))
);

-- Artifacts (stored per attempt).
-- PRD 13.2 #6: artifacts are unique by (task_id, attempt_id, kind); a repeated
-- write returns 409. Column list from 13.1; the unique key from 13.2:
--   UNIQUE (task_id, attempt_id, kind)
CREATE TABLE artifacts (
  id text PRIMARY KEY,
  task_id text NOT NULL REFERENCES tasks(id),
  attempt_id text NOT NULL,
  kind text NOT NULL,
  uri text NOT NULL,
  sha256 text NOT NULL,
  bytes bigint NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT artifacts_task_attempt_kind_key UNIQUE (task_id, attempt_id, kind),
  -- PRD 13.4: kind is only patch or report.
  CONSTRAINT artifacts_kind_check CHECK (kind IN ('patch', 'report'))
);

-- Human reviews (sole source of the north-star metric).
CREATE TABLE task_reviews (
  id text PRIMARY KEY,
  task_id text NOT NULL REFERENCES tasks(id),
  reviewer_id text NOT NULL REFERENCES users(id),
  decision text NOT NULL,
  reason text,
  at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (task_id, reviewer_id, decision),
  -- PRD 13.1 task_reviews.decision comment: accepted | rejected.
  CONSTRAINT task_reviews_decision_check CHECK (decision IN ('accepted', 'rejected'))
);

-- Audit log (append-only ledger for write operations).
CREATE TABLE audit_log (
  id bigserial PRIMARY KEY,
  actor text NOT NULL,
  actor_role text NOT NULL,
  project_id text,
  task_id text,
  action text NOT NULL,
  command_id text,
  outcome text NOT NULL,
  at timestamptz NOT NULL DEFAULT now(),
  detail jsonb
);
