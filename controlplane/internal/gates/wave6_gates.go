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

// EvaluateReleaseReadiness inspects every required evidence file in evidenceDir and
// requires both presence AND an explicit passing verdict (ok: true or verdict: PASS/APPROVE).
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
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			res.Allowed = false
			res.Reasons = append(res.Reasons, fmt.Sprintf("invalid JSON in %s", name))
			continue
		}
		okVal, hasOK := doc["ok"].(bool)
		verdictStr, hasVerdict := doc["verdict"].(string)
		verdictUpper := strings.ToUpper(strings.TrimSpace(verdictStr))
		passed := (hasOK && okVal) || (hasVerdict && (verdictUpper == "PASS" || verdictUpper == "APPROVE"))
		if !passed {
			res.Allowed = false
			res.Reasons = append(res.Reasons, fmt.Sprintf("non-passing verdict in %s", name))
		}
	}
	return res
}
