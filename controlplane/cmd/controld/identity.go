package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

// callerMiddleware turns the verified authz.Actor into the api.Caller the
// product handlers authorize on. Routes authz.Middleware leaves anonymous
// (login, refresh) carry no actor and pass through untouched; every other
// route reaches the business handler with a Caller or not at all.
//
// Project memberships are loaded per request, so a revoked member loses
// access on their next request rather than when their JWT expires. A failed
// membership query never widens scope: the caller keeps their platform
// flags but an empty AuthorizedProjects.
func callerMiddleware(db *sql.DB, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := authz.ActorFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}

		caller := api.Caller{
			UserID:             actor.UserID,
			IsPlatformAdmin:    actor.IsPlatformAdmin,
			IsPlatformSRE:      actor.Role == "platform_sre",
			IsComplianceReader: actor.Role == "compliance_reader",
		}
		projects, err := loadMemberships(r.Context(), db, actor.UserID)
		if err != nil {
			slog.Error("caller membership lookup failed; continuing with no project scope",
				"user_id", actor.UserID, "err", err)
		}
		caller.AuthorizedProjects = projects

		next.ServeHTTP(w, r.WithContext(api.WithCaller(r.Context(), caller)))
	})
}

// loadMemberships returns the ids of every project the user is a member of.
// An empty, non-nil slice is returned when the user is a member of none, so
// the Caller carries a well-formed list either way.
func loadMemberships(ctx context.Context, db *sql.DB, userID string) ([]string, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT project_id FROM project_members WHERE user_id = ?`, userID)
	if err != nil {
		return []string{}, err
	}
	defer rows.Close()

	projects := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return []string{}, err
		}
		projects = append(projects, id)
	}
	if err := rows.Err(); err != nil {
		return []string{}, err
	}
	return projects, nil
}

// workerIdentityMiddleware authenticates the internal worker routes with the
// shared worker token and binds the resulting identity to the attempt named
// in the path, so the handler can reject cross-attempt writes.
//
// The token is accepted from `Authorization: Bearer <token>` or
// `X-Worker-Token`, and compared in constant time. When the server is
// started without a configured token the middleware fails closed: nothing
// can match an empty secret, so every internal call is refused instead of
// silently accepting anonymous workers.
func workerIdentityMiddleware(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credential := workerCredential(r)
		if token == "" || credential == "" ||
			subtle.ConstantTimeCompare([]byte(credential), []byte(token)) != 1 {
			writeWorkerError(w, "worker token required")
			return
		}

		id := api.WorkerIdentity{
			Role:      "worker",
			AttemptID: workerAttemptID(r.URL.Path),
			PodUID:    r.Header.Get("X-Worker-Pod-UID"),
		}
		if r.URL.Path == "/internal/readyz" {
			id.Role = "controlplane"
		}
		next.ServeHTTP(w, r.WithContext(api.WithWorkerIdentity(r.Context(), id)))
	})
}

// workerCredential extracts the presented worker token from the
// Authorization: Bearer header, falling back to X-Worker-Token.
func workerCredential(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	}
	return strings.TrimSpace(r.Header.Get("X-Worker-Token"))
}

// workerAttemptID returns the {id} segment of an /internal/attempts/{id}/...
// path, or empty for a path that names none (the handler 404s those).
func workerAttemptID(path string) string {
	rest := strings.TrimPrefix(path, "/internal/attempts/")
	if rest == path {
		return ""
	}
	return strings.SplitN(rest, "/", 2)[0]
}

// writeWorkerError answers with the same JSON error envelope the internal
// handler uses, so a worker sees one unauthenticated shape whether the
// token was rejected here or the identity was missing downstream.
func writeWorkerError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"code":    "unauthenticated",
			"message": msg,
		},
	})
}
