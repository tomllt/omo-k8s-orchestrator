package events

import (
	"regexp"
	"strings"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

// RawObservation is an untrusted Worker observation payload prior to sanitization (Task 19, Task 83).
type RawObservation struct {
	TaskID          string         `json:"taskId"`
	AttemptID       string         `json:"attemptId"`
	Type            string         `json:"type"`
	Phase           string         `json:"phase"`
	Tool            string         `json:"tool"`
	DurationMs      int64          `json:"durationMs"`
	Summary         string         `json:"summary"`
	RedactedSummary string         `json:"redactedSummary"`
	// Forbidden raw fields that must NEVER be persisted:
	Reasoning      string         `json:"reasoning,omitempty"`
	Thinking       string         `json:"thinking,omitempty"`
	ChainOfThought string         `json:"chainOfThought,omitempty"`
	RawArgs        map[string]any `json:"rawArgs,omitempty"`
	Args           map[string]any `json:"args,omitempty"`
	Extra          map[string]any `json:"extra,omitempty"`
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)sk-[a-z0-9_-]{8,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{8,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?i)(password|passwd|secret|token|api_key|apikey)\s*[:=]\s*[^\s,;]+`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
}

// RedactText strips known secret/token patterns from free-form text summaries.
func RedactText(s string) string {
	out := s
	for _, re := range secretPatterns {
		out = re.ReplaceAllString(out, "[REDACTED]")
	}
	// Cap summary length to prevent unbounded raw dumps.
	const maxLen = 512
	if len(out) > maxLen {
		out = out[:maxLen] + "..."
	}
	return strings.TrimSpace(out)
}

// SanitizeObservation normalizes a raw Worker observation into a strict allowlist
// contract.TaskEvent containing only phase, tool, durationMs, redactedSummary, and summary.
// Raw reasoning, full tool arguments, and secret patterns are stripped before persistence.
func SanitizeObservation(raw RawObservation) contract.TaskEvent {
	evType := contract.EventType(raw.Type)
	if evType == "" {
		evType = contract.EventProgressNote
	}

	payload := map[string]any{}
	if p := RedactText(raw.Phase); p != "" {
		payload["phase"] = p
	}
	if t := RedactText(raw.Tool); t != "" {
		payload["tool"] = t
	}
	if raw.DurationMs > 0 {
		payload["durationMs"] = raw.DurationMs
	}
	if rs := RedactText(raw.RedactedSummary); rs != "" {
		payload["redactedSummary"] = rs
	}
	if s := RedactText(raw.Summary); s != "" {
		payload["summary"] = s
	}

	var attPtr *string
	if raw.AttemptID != "" {
		id := raw.AttemptID
		attPtr = &id
	}

	return contract.TaskEvent{
		TaskID:    raw.TaskID,
		AttemptID: attPtr,
		Type:      evType,
		Payload:   payload,
	}
}
