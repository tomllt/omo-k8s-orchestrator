package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

// ErrInvalidBaseCommit is returned when a repository baseCommit cannot be resolved.
var ErrInvalidBaseCommit = errors.New("api: invalid base commit")

// ForbiddenSecurityParams lists environment/pod keys that callers may never override (Task 155).
var ForbiddenSecurityParams = map[string]struct{}{
	"WORKER_API_TOKEN":             {},
	"SENPI_RPC_REQUIRE_TOKEN":      {},
	"SENPI_RPC_TOKEN":              {},
	"DATABASE_URL":                 {},
	"CONTROL_PLANE_JWT_SECRET":     {},
	"AUTOMOUNTSERVICEACCOUNTTOKEN": {},
	"RUNASROOT":                    {},
	"PRIVILEGED":                   {},
}

// TemplateLimits holds the upper bounds parsed from a validated v3 template spec.
type TemplateLimits struct {
	RunBudgetSec  int `json:"runBudgetSec"`
	CPUMillicores int `json:"cpuMillicores"`
	MemoryMiB     int `json:"memoryMiB"`
}

// TemplateSpec represents the minimal validated v3 template envelope checked by
// mapping, submission, and classification patch paths.
type TemplateSpec struct {
	SchemaVersion int            `json:"schemaVersion"`
	Validated     bool           `json:"validated"`
	Limits        TemplateLimits `json:"limits"`
	Tools         []string       `json:"tools"`
}

// ParseTemplateSpec decodes a template JSON spec.
func ParseTemplateSpec(raw string) (TemplateSpec, error) {
	var spec TemplateSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return TemplateSpec{}, err
	}
	return spec, nil
}

// SubmissionConstraints are the user-supplied limits and security-sensitive fields
// validated identically on initial submission (Task 20) and classification PATCH (Task 72).
type SubmissionConstraints struct {
	RunBudgetSec       *int               `json:"runBudgetSec,omitempty"`
	RequestedResources map[string]int     `json:"requestedResources,omitempty"`
	Env                map[string]string  `json:"env,omitempty"`
	SecurityOverrides  map[string]any     `json:"securityOverrides,omitempty"`
	CallbackURL        string             `json:"callbackUrl,omitempty"`
}

// ValidateSecurityAndCallback enforces Task 155 (no security overrides) and
// Task 156 (callback URL must belong to project's HTTPS allowlist). Returns the
// resolved callbackTargetId (or empty string if no callback requested).
func ValidateSecurityAndCallback(c SubmissionConstraints, projectCallbacks map[string]string) (string, contract.ErrorCode, string) {
	if len(c.SecurityOverrides) > 0 {
		return "", contract.CodeInvalidSecurityOverride, "Security overrides are not permitted"
	}
	for k := range c.Env {
		if _, blocked := ForbiddenSecurityParams[strings.ToUpper(strings.TrimSpace(k))]; blocked {
			return "", contract.CodeInvalidSecurityOverride, fmt.Sprintf("Overriding %s is not permitted", k)
		}
	}
	if strings.TrimSpace(c.CallbackURL) != "" {
		if !strings.HasPrefix(c.CallbackURL, "https://") {
			return "", contract.CodeInvalidSecurityOverride, "Callback URL must use HTTPS"
		}
		targetID, ok := projectCallbacks[c.CallbackURL]
		if !ok || targetID == "" {
			return "", contract.CodeInvalidSecurityOverride, "Callback URL is not in project allowlist"
		}
		return targetID, "", ""
	}
	return "", "", ""
}

// ValidateTightenOnly checks that requested budget and resources do not exceed
// the pinned template's upper bounds (Task 20 & Task 72 shared validator).
func ValidateTightenOnly(c SubmissionConstraints, limits TemplateLimits) (contract.ErrorCode, string) {
	if c.RunBudgetSec != nil {
		if *c.RunBudgetSec <= 0 {
			return contract.CodeInvalidRequest, "runBudgetSec must be positive"
		}
		if limits.RunBudgetSec > 0 && *c.RunBudgetSec > limits.RunBudgetSec {
			return contract.CodeExceedsTemplateLimit, fmt.Sprintf("runBudgetSec %d exceeds template limit %d", *c.RunBudgetSec, limits.RunBudgetSec)
		}
	}
	if c.RequestedResources != nil {
		if cpu, ok := c.RequestedResources["cpuMillicores"]; ok && limits.CPUMillicores > 0 && cpu > limits.CPUMillicores {
			return contract.CodeExceedsTemplateLimit, "requested cpuMillicores exceeds template limit"
		}
		if mem, ok := c.RequestedResources["memoryMiB"]; ok && limits.MemoryMiB > 0 && mem > limits.MemoryMiB {
			return contract.CodeExceedsTemplateLimit, "requested memoryMiB exceeds template limit"
		}
	}
	return "", ""
}

// CanonicalFingerprint computes the deterministic SHA-256 hex digest over the
// caller's original semantic submission fields (M0 §4).
func CanonicalFingerprint(v any) (string, error) {
	// Go's encoding/json deterministically sorts map keys and struct fields.
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
