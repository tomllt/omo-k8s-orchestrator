package gates

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MetricThresholds represents the single centralized threshold config (ops/metric-thresholds.json).
type MetricThresholds struct {
	Version                   string  `json:"version"`
	MaxFailureRate            float64 `json:"maxFailureRate"`
	MaxQueueP95Ms             int64   `json:"maxQueueP95Ms"`
	MaxStartP95Ms             int64   `json:"maxStartP95Ms"`
	MaxRunP95Ms               int64   `json:"maxRunP95Ms"`
	MaxExternalP95Ms          int64   `json:"maxExternalP95Ms"`
	MinRecoveryDrillPassRate  float64 `json:"minRecoveryDrillPassRate"`
	MinCrossProjectDenialRate float64 `json:"minCrossProjectDenialRate"`
}

// ObservedMetrics holds the observed drill/runtime metrics compared against thresholds.
type ObservedMetrics struct {
	FailureRate            float64 `json:"failureRate"`
	QueueP95Ms             int64   `json:"queueP95Ms"`
	StartP95Ms             int64   `json:"startP95Ms"`
	RunP95Ms               int64   `json:"runP95Ms"`
	ExternalP95Ms          int64   `json:"externalP95Ms"`
	RecoveryDrillPassRate  float64 `json:"recoveryDrillPassRate"`
	CrossProjectDenialRate float64 `json:"crossProjectDenialRate"`
}

// ThresholdViolation reports a single regressed metric with its delta.
type ThresholdViolation struct {
	Metric   string  `json:"metric"`
	Observed float64 `json:"observed"`
	Limit    float64 `json:"limit"`
	Delta    float64 `json:"delta"`
}

// LoadMetricThresholds loads the single authoritative threshold file.
func LoadMetricThresholds(path string) (MetricThresholds, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return MetricThresholds{}, err
	}
	var cfg MetricThresholds
	if err := json.Unmarshal(b, &cfg); err != nil {
		return MetricThresholds{}, err
	}
	return cfg, nil
}

// EvaluateMetricThresholds compares observed metrics against cfg and returns all violations.
func EvaluateMetricThresholds(cfg MetricThresholds, obs ObservedMetrics) []ThresholdViolation {
	var v []ThresholdViolation
	if obs.FailureRate > cfg.MaxFailureRate {
		v = append(v, ThresholdViolation{
			Metric: "failureRate", Observed: obs.FailureRate, Limit: cfg.MaxFailureRate,
			Delta: obs.FailureRate - cfg.MaxFailureRate,
		})
	}
	if obs.QueueP95Ms > cfg.MaxQueueP95Ms {
		v = append(v, ThresholdViolation{
			Metric: "queueP95Ms", Observed: float64(obs.QueueP95Ms), Limit: float64(cfg.MaxQueueP95Ms),
			Delta: float64(obs.QueueP95Ms - cfg.MaxQueueP95Ms),
		})
	}
	if obs.StartP95Ms > cfg.MaxStartP95Ms {
		v = append(v, ThresholdViolation{
			Metric: "startP95Ms", Observed: float64(obs.StartP95Ms), Limit: float64(cfg.MaxStartP95Ms),
			Delta: float64(obs.StartP95Ms - cfg.MaxStartP95Ms),
		})
	}
	if obs.RunP95Ms > cfg.MaxRunP95Ms {
		v = append(v, ThresholdViolation{
			Metric: "runP95Ms", Observed: float64(obs.RunP95Ms), Limit: float64(cfg.MaxRunP95Ms),
			Delta: float64(obs.RunP95Ms - cfg.MaxRunP95Ms),
		})
	}
	if obs.ExternalP95Ms > cfg.MaxExternalP95Ms {
		v = append(v, ThresholdViolation{
			Metric: "externalP95Ms", Observed: float64(obs.ExternalP95Ms), Limit: float64(cfg.MaxExternalP95Ms),
			Delta: float64(obs.ExternalP95Ms - cfg.MaxExternalP95Ms),
		})
	}
	if obs.RecoveryDrillPassRate < cfg.MinRecoveryDrillPassRate {
		v = append(v, ThresholdViolation{
			Metric: "recoveryDrillPassRate", Observed: obs.RecoveryDrillPassRate, Limit: cfg.MinRecoveryDrillPassRate,
			Delta: obs.RecoveryDrillPassRate - cfg.MinRecoveryDrillPassRate,
		})
	}
	if obs.CrossProjectDenialRate < cfg.MinCrossProjectDenialRate {
		v = append(v, ThresholdViolation{
			Metric: "crossProjectDenialRate", Observed: obs.CrossProjectDenialRate, Limit: cfg.MinCrossProjectDenialRate,
			Delta: obs.CrossProjectDenialRate - cfg.MinCrossProjectDenialRate,
		})
	}
	return v
}

// RequiredReleaseEvidence enumerates the M0-M4 and F1-F4 evidence files checked by Task 144.
var RequiredReleaseEvidence = []string{
	"m0.json",
	"gates-m1.json",
	"m2.json",
	"m3.json",
	"m4.json",
	"f1-verdict.json",
	"f2-verdict.json",
	"f3-verdict.json",
	"f4-verdict.json",
}

// ReleaseReadinessResult reports whether a release evidence directory passes all gates.
type ReleaseReadinessResult struct {
	Allowed bool     `json:"allowed"`
	Reasons []string `json:"reasons"`
}

// EvaluateReleaseReadiness requires passing, structurally valid evidence for
// every stage, including the drill reports referenced by M4.
func EvaluateReleaseReadiness(evidenceDir string) ReleaseReadinessResult {
	res := ReleaseReadinessResult{Allowed: true}
	for _, name := range RequiredReleaseEvidence {
		fp := filepath.Join(evidenceDir, name)
		b, err := os.ReadFile(fp)
		if err != nil {
			res.Allowed = false
			res.Reasons = append(res.Reasons, fmt.Sprintf("missing required evidence: %s", name))
			continue
		}
		var errEvidence error
		switch name {
		case "m4.json":
			errEvidence = validateM4Evidence(evidenceDir, b)
		default:
			errEvidence = validateCheckEvidence(name, b)
		}
		if errEvidence != nil {
			res.Allowed = false
			res.Reasons = append(res.Reasons, fmt.Sprintf("%s: %v", name, errEvidence))
		}
	}
	return res
}

type evidenceVerdict struct {
	OK      *bool   `json:"ok"`
	Verdict *string `json:"verdict"`
}

func (v evidenceVerdict) passes() bool {
	if v.OK == nil && v.Verdict == nil || v.OK != nil && !*v.OK {
		return false
	}
	if v.Verdict == nil {
		return true
	}
	verdict := strings.ToUpper(strings.TrimSpace(*v.Verdict))
	return verdict == "PASS" || verdict == "APPROVE"
}

func nonBlank(s string) bool { return strings.TrimSpace(s) != "" }

func validateCheckEvidence(name string, b []byte) error {
	type check struct {
		Name     string `json:"name"`
		Passed   *bool  `json:"passed"`
		OK       *bool  `json:"ok"`
		Evidence string `json:"evidence"`
		TaskID   int    `json:"taskId"`
	}
	var doc struct {
		evidenceVerdict
		Checks []check `json:"checks"`
	}
	// The M1/M2 producers emit arrays of name/ok/evidence records.
	legacy := (name == "gates-m1.json" || name == "m2.json") && strings.HasPrefix(strings.TrimSpace(string(b)), "[")
	if legacy {
		if err := json.Unmarshal(b, &doc.Checks); err != nil {
			return err
		}
	} else {
		if err := json.Unmarshal(b, &doc); err != nil {
			return err
		}
		if !doc.passes() {
			return fmt.Errorf("non-passing verdict")
		}
	}
	if len(doc.Checks) == 0 {
		return fmt.Errorf("missing checks")
	}
	seen := make(map[string]bool, len(doc.Checks))
	for _, c := range doc.Checks {
		passed := c.Passed != nil && *c.Passed
		if legacy {
			passed = c.OK != nil && *c.OK && nonBlank(c.Evidence) && (name != "m2.json" || c.TaskID > 0)
		}
		key := strings.TrimSpace(c.Name)
		if key == "" || seen[key] || !passed {
			return fmt.Errorf("invalid, duplicate or non-passing check %q", c.Name)
		}
		seen[key] = true
	}
	return nil
}
