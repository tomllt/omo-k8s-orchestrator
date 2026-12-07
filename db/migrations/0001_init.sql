-- 0001_init.sql - authoritative Postgres DDL for the OMO orchestration
-- platform (PRD 13.1, 13.2 and M0 signoff §2-§7).
--
-- The SQLite test fixture in db/migrations/sqlite/0001_init.sql is derived
-- from this file and must declare the same table, column, key and CHECK set.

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

-- Projects (organisation, trust domain, status, optimistic version, resource profiles).
CREATE TABLE projects (
  id            text PRIMARY KEY,
  name          text NOT NULL,
  org           text NOT NULL,
  trust_domain  text NOT NULL,
  status        text NOT NULL DEFAULT 'active',
  max_concurrency int NOT NULL DEFAULT 2,
  version       bigint NOT NULL DEFAULT 0,
  allowed_resource_profiles jsonb,
  created_at    timestamptz NOT NULL DEFAULT now()
);

-- Project repository allow-list.
CREATE TABLE project_repos (
  project_id    text NOT NULL REFERENCES projects(id),
  repo_url      text NOT NULL,
  default_branch text NOT NULL,
  write_policy  text NOT NULL DEFAULT 'single_writer',
  allowed       boolean NOT NULL DEFAULT true,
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

-- Tasks (template may be empty only for needs_classification or
-- rejected/classification_timeout per M0 §3 truth table).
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
  terminal_reason text,
  queued_deadline timestamptz,
  execution_input jsonb,
  submission_fingerprint text,
  submitted_by  text REFERENCES users(id),
  retries_review_id text,
  CONSTRAINT tasks_project_idempotency_key UNIQUE (project_id, idempotency_key),
  -- M0 §3 template-binding truth table (no SQL NULL escape on terminal_reason).
  CONSTRAINT tasks_template_binding_check CHECK (
    (
      (status = 'needs_classification' OR (status = 'rejected' AND COALESCE(terminal_reason, '') = 'classification_timeout'))
      AND template_id IS NULL AND template_version IS NULL AND template_hash IS NULL
    )
    OR (
      status <> 'needs_classification'
      AND NOT (status = 'rejected' AND COALESCE(terminal_reason, '') = 'classification_timeout')
      AND template_id IS NOT NULL AND template_version IS NOT NULL AND template_hash IS NOT NULL
    )
  ),
  -- PRD 9.1 task state machine, verbatim.
  CONSTRAINT tasks_status_check CHECK (status IN (
    'needs_classification', 'queued', 'starting', 'running', 'succeeded',
    'failed', 'failed_verification', 'waiting_approval', 'rejected',
    'expired', 'failed_start', 'cancelled', 'cancel_requested'
  ))
);

-- Attempts (launch intent, three-phase clocks, cost attribution).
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
  CONSTRAINT attempts_task_id_id_key UNIQUE (task_id, id),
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

CREATE UNIQUE INDEX repo_locks_single_unreleased_idx
  ON repo_locks (project_id, repo_url)
  WHERE released_at IS NULL;

-- Events (attempt_id nullable: queue/classification events precede attempts).
CREATE TABLE task_events (
  task_id text NOT NULL,
  attempt_id text,
  cursor bigint NOT NULL,
  type text NOT NULL,
  at timestamptz NOT NULL,
  payload jsonb NOT NULL,
  CONSTRAINT task_events_pkey PRIMARY KEY (task_id, cursor),
  CONSTRAINT task_events_attempt_id_nonempty_check CHECK (attempt_id IS NULL OR attempt_id <> ''),
  CONSTRAINT task_events_task_attempt_fkey FOREIGN KEY (task_id, attempt_id) REFERENCES attempts(task_id, id)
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
  CONSTRAINT commands_attempt_id_nonempty_check CHECK (attempt_id IS NULL OR attempt_id <> ''),
  CONSTRAINT commands_task_attempt_fkey FOREIGN KEY (task_id, attempt_id) REFERENCES attempts(task_id, id),
  -- PRD 9.3 receipt states (M0 §3 six states).
  CONSTRAINT commands_state_check CHECK (state IN (
    'recorded', 'accepted', 'applied', 'completed', 'rejected', 'unknown'
  ))
);

-- Artifacts (stored per attempt).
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

CREATE UNIQUE INDEX task_reviews_single_accepted_idx
  ON task_reviews (task_id, decision)
  WHERE decision = 'accepted';

ALTER TABLE tasks
  ADD CONSTRAINT tasks_retries_review_id_fkey
  FOREIGN KEY (retries_review_id) REFERENCES task_reviews(id);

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
