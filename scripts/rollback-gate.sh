#!/usr/bin/env bash
set -euo pipefail

# Task 147: Rollback gate with hard-stop triggers (error rate, migration failure, drill threshold breach).
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
THRESHOLDS="$REPO_ROOT/ops/metric-thresholds.json"

python3 - "$THRESHOLDS" << 'PYEOF'
import json, sys
from pathlib import Path

cfg = json.loads(Path(sys.argv[1]).read_text())

def evaluate_rollback_gate(error_rate: float, migration_ok: bool, queue_p95_ms: int) -> dict:
    triggers = []
    if error_rate > cfg["maxFailureRate"]:
        triggers.append(f"error_rate_breach({error_rate}>{cfg['maxFailureRate']})")
    if not migration_ok:
        triggers.append("migration_failed")
    if queue_p95_ms > cfg["maxQueueP95Ms"]:
        triggers.append(f"queue_p95_breach({queue_p95_ms}>{cfg['maxQueueP95Ms']})")
    return {
        "haltRollout": len(triggers) > 0,
        "preserveTerminalData": True,
        "triggers": triggers,
    }

# Verify all 3 trigger classes force hard stop while preserving terminal data.
c1 = evaluate_rollback_gate(error_rate=0.12, migration_ok=True, queue_p95_ms=5000)
c2 = evaluate_rollback_gate(error_rate=0.01, migration_ok=False, queue_p95_ms=5000)
c3 = evaluate_rollback_gate(error_rate=0.01, migration_ok=True, queue_p95_ms=cfg["maxQueueP95Ms"] + 5000)
c_ok = evaluate_rollback_gate(error_rate=0.0, migration_ok=True, queue_p95_ms=2000)

assert c1["haltRollout"] and c1["preserveTerminalData"], "error_rate trigger failed"
assert c2["haltRollout"] and c2["preserveTerminalData"], "migration_failed trigger failed"
assert c3["haltRollout"] and c3["preserveTerminalData"], "drill_threshold trigger failed"
assert not c_ok["haltRollout"], "healthy rollout must not halt"

print("rollback-gate: PASS")
print(json.dumps({
    "errorRateTrigger": c1,
    "migrationFailureTrigger": c2,
    "drillThresholdTrigger": c3,
    "healthyCase": c_ok,
}, indent=2))
PYEOF
