package main

import (
	"database/sql"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

func main() {
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		fmt.Println("open:", err)
		os.Exit(1)
	}
	defer db.Close()
	hash, err := authz.HashPassword(os.Getenv("GATE_PASSWORD"))
	if err != nil {
		fmt.Println("hash:", err)
		os.Exit(1)
	}
	stmts := []struct {
		label string
		sql   string
		args  []any
	}{
		{"user", `INSERT INTO users (id, email, password_hash, status) VALUES ($1,$2,$3,'active') ON CONFLICT (id) DO UPDATE SET password_hash = EXCLUDED.password_hash`, []any{"usr_env", "env@example.test", hash}},
		{"project", `INSERT INTO projects (id, name, org, trust_domain) VALUES ($1,$2,$3,$4) ON CONFLICT (id) DO NOTHING`, []any{"prj_env", "Env Project", "omo", "example.test"}},
		{"member", `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, []any{"prj_env", "usr_env", "owner", "usr_env"}},
		{"repo", `INSERT INTO project_repos (project_id, repo_url, default_branch, write_policy, allowed) VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, []any{"prj_env", "https://example.test/env.git", "main", "read_write", true}},
	}
	for _, s := range stmts {
		if _, err := db.Exec(s.sql, s.args...); err != nil {
			fmt.Println(s.label+":", err)
			os.Exit(1)
		}
	}
	fmt.Println("seeded usr_env / prj_env / env repo")
}
