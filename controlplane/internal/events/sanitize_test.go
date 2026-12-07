package events_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// Task 19: sanitization pipeline preserves allowlisted metadata and strips sentinels, secrets, reasoning, and raw args.
func TestSentinelAbsent(t *testing.T) {
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_s19', 'S19', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_s19', 'prj_s19', 'running', 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_s19', 'tsk_s19', 1, 'active')`)

	const (
		sentinelSecret = "sk-SENTINEL9999SECRETKEY"
		sentinelReason = "RAW_CHAIN_OF_THOUGHT_SENTINEL_XYZ"
		sentinelArg    = "FULL_TOOL_ARG_SENTINEL_ABC"
	)

	sanitized := events.SanitizeObservation(events.RawObservation{
		TaskID:          "tsk_s19",
		AttemptID:       "att_s19",
		Phase:           "implement",
		Tool:            "bash",
		DurationMs:      420,
		Summary:         "Ran unit tests with token=" + sentinelSecret + " successfully",
		RedactedSummary: "Executed test suite (Bearer " + sentinelSecret + ")",
		Reasoning:       sentinelReason,
		Thinking:        sentinelReason,
		ChainOfThought:  sentinelReason,
		RawArgs:         map[string]any{"cmd": sentinelArg},
		Args:            map[string]any{"input": sentinelArg},
	})

	tx, err := db.Handle.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	persisted, err := events.Append(context.Background(), tx, sanitized)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("append sanitized event: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if persisted.Cursor != 1 {
		t.Fatalf("expected persisted cursor 1, got %d", persisted.Cursor)
	}

	// Query real DB: positive event exists, and zero sentinels/secrets/raw reasoning/raw args exist.
	var payloadJSON string
	if err := db.Handle.QueryRow(`SELECT payload FROM task_events WHERE task_id = 'tsk_s19' AND cursor = 1`).Scan(&payloadJSON); err != nil {
		t.Fatalf("the observation must be persisted before the sentinel check: %v", err)
	}

	for _, want := range []string{`"phase":"implement"`, `"tool":"bash"`, `"durationMs":420`, `[REDACTED]`} {
		if !strings.Contains(payloadJSON, want) {
			t.Fatalf("expected positive allowlisted field %q in %s", want, payloadJSON)
		}
	}
	for _, forbidden := range []string{sentinelSecret, sentinelReason, sentinelArg, "chainOfThought", "rawArgs", "thinking"} {
		if strings.Contains(payloadJSON, forbidden) {
			t.Fatalf("forbidden sentinel %q leaked into task_events: %s", forbidden, payloadJSON)
		}
	}
}
