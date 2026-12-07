package gates

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func validateM4Evidence(dir string, b []byte) error {
	var doc struct {
		evidenceVerdict
		ControlplaneDigest string `json:"controlplaneDigest"`
		WorkerDigest       string `json:"workerDigest"`
		Drill20            string `json:"drill20"`
		DrillCapacity      string `json:"drillCapacity"`
		DrillEviction      string `json:"drillEviction"`
		Metrics            struct {
			Metric   string `json:"metric"`
			Samples  *int   `json:"sampleCount"`
			Accepted *int   `json:"weeklyAcceptedTasks"`
		} `json:"metricsResponse"`
		Artifact struct {
			ID       string `json:"artifactId"`
			SHA256   string `json:"sha256"`
			Verified bool   `json:"verified"`
			Response struct {
				ID        string    `json:"artifactId"`
				URL       string    `json:"url"`
				ExpiresAt time.Time `json:"expiresAt"`
			} `json:"response"`
		} `json:"artifactDownload"`
		PriorGates map[string]string `json:"priorGates"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	if !doc.passes() || !nonBlank(doc.ControlplaneDigest) || !nonBlank(doc.WorkerDigest) ||
		doc.Drill20 != "drill-20.json" || doc.DrillCapacity != "drill-capacity.json" || doc.DrillEviction != "drill-eviction.json" ||
		doc.PriorGates["m1"] != "gates-m1.json" || doc.PriorGates["m2"] != "m2.json" {
		return fmt.Errorf("invalid verdict, image digests or evidence references")
	}
	m := doc.Metrics
	if m.Metric != "weekly_accepted_tasks" || m.Samples == nil || *m.Samples <= 0 ||
		m.Accepted == nil || *m.Accepted < 0 || *m.Accepted > *m.Samples {
		return fmt.Errorf("invalid metrics response")
	}
	a := doc.Artifact
	digest, err := hex.DecodeString(a.SHA256)
	if err != nil || len(digest) != 32 || !a.Verified || !nonBlank(a.ID) ||
		a.Response.ID != a.ID || !nonBlank(a.Response.URL) || a.Response.ExpiresAt.IsZero() {
		return fmt.Errorf("invalid artifact download evidence")
	}

	var baseline struct {
		evidenceVerdict
		Total     *int     `json:"totalSubmitted"`
		Converged *int     `json:"converged"`
		QueueP95  *int     `json:"queueP95Ms"`
		RunP95    *int     `json:"runP95Ms"`
		Projects  []string `json:"projects"`
		TaskIDs   []string `json:"taskIds"`
	}
	if err := readDrillReport(dir, doc.Drill20, &baseline); err != nil {
		return err
	}
	if !baseline.passes() || baseline.Total == nil || *baseline.Total <= 0 ||
		baseline.Converged == nil || *baseline.Converged != *baseline.Total ||
		baseline.QueueP95 == nil || *baseline.QueueP95 < 0 || baseline.RunP95 == nil || *baseline.RunP95 < 0 ||
		len(baseline.Projects) == 0 || len(baseline.TaskIDs) != *baseline.Total {
		return fmt.Errorf("%s: invalid baseline counters or task coverage", doc.Drill20)
	}
	tasks := make(map[string]bool, len(baseline.TaskIDs))
	for _, id := range baseline.TaskIDs {
		if !nonBlank(id) || tasks[id] {
			return fmt.Errorf("%s: invalid or duplicate task ID", doc.Drill20)
		}
		tasks[id] = true
	}
	var capacity struct {
		evidenceVerdict
		TaskID         string `json:"taskId"`
		QueueReason    string `json:"observedQueueReason"`
		FinalStatus    string `json:"finalStatus"`
		FailedCount    *int   `json:"failedCount"`
		DrainedInOrder bool   `json:"drainedInOrder"`
	}
	if err := readDrillReport(dir, doc.DrillCapacity, &capacity); err != nil {
		return err
	}
	if !capacity.passes() || !tasks[capacity.TaskID] || capacity.QueueReason != "cluster_capacity" ||
		capacity.FinalStatus != "succeeded" || capacity.FailedCount == nil || *capacity.FailedCount != 0 || !capacity.DrainedInOrder {
		return fmt.Errorf("%s: invalid capacity drill result", doc.DrillCapacity)
	}
	var eviction struct {
		evidenceVerdict
		TaskID              string `json:"taskId"`
		FinalStatus         string `json:"finalStatus"`
		TerminalReason      string `json:"terminalReason"`
		DuplicateAttempts   *int   `json:"duplicateAttempts"`
		EvictedPodCount     *int   `json:"evictedPodCount"`
		RunningTaskCount    *int   `json:"runningTaskCount"`
		LeaseReleased       bool   `json:"leaseReleased"`
		DiagnosticsReadable bool   `json:"diagnosticsReadable"`
	}
	if err := readDrillReport(dir, doc.DrillEviction, &eviction); err != nil {
		return err
	}
	if !eviction.passes() || !tasks[eviction.TaskID] || eviction.TaskID == capacity.TaskID ||
		eviction.FinalStatus != "failed" || eviction.TerminalReason != "evicted" ||
		eviction.DuplicateAttempts == nil || *eviction.DuplicateAttempts != 0 ||
		eviction.EvictedPodCount == nil || *eviction.EvictedPodCount != 1 ||
		eviction.RunningTaskCount == nil || *eviction.RunningTaskCount != 0 || !eviction.LeaseReleased || !eviction.DiagnosticsReadable {
		return fmt.Errorf("%s: invalid eviction drill result", doc.DrillEviction)
	}
	return nil
}

func readDrillReport(dir, name string, dst any) error {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err == nil {
		err = json.Unmarshal(b, dst)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
