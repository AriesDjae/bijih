package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/AriesDjae/bijih/internal/domain"
)

func alertSignature(a domain.Alert) string {
	return a.RuleID + "|" + a.AssetID + "|" + string(a.Zone)
}

func sortAlertsCopy(alerts []domain.Alert) []domain.Alert {
	out := make([]domain.Alert, len(alerts))
	copy(out, alerts)
	sort.Slice(out, func(i, j int) bool {
		ri, rj := domain.SeverityRank(out[i].Severity), domain.SeverityRank(out[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if out[i].RuleID != out[j].RuleID {
			return out[i].RuleID < out[j].RuleID
		}
		if out[i].AssetID != out[j].AssetID {
			return out[i].AssetID < out[j].AssetID
		}
		if out[i].Zone != out[j].Zone {
			return out[i].Zone < out[j].Zone
		}
		if !out[i].Timestamp.Equal(out[j].Timestamp) {
			return out[i].Timestamp.Before(out[j].Timestamp)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func indexAlertsBySignature(alerts []domain.Alert) map[string]domain.Alert {
	sorted := sortAlertsCopy(alerts)
	bySig := make(map[string]domain.Alert, len(sorted))
	for _, a := range sorted {
		sig := alertSignature(a)
		if _, exists := bySig[sig]; !exists {
			bySig[sig] = a
		}
	}
	return bySig
}

func countCriticalAlerts(alerts []domain.Alert) int {
	n := 0
	for _, a := range alerts {
		if a.Severity == domain.SeverityCritical {
			n++
		}
	}
	return n
}

// DiffRuns compares a baseline ShiftRun against a candidate ShiftRun for CI/operations
// regression gating.
func DiffRuns(baseline, candidate domain.ShiftRun) domain.DiffReport {
	baseSigs := indexAlertsBySignature(baseline.Alerts)
	candSigs := indexAlertsBySignature(candidate.Alerts)

	newAlerts := make([]domain.Alert, 0)
	for sig, a := range candSigs {
		if _, existed := baseSigs[sig]; !existed {
			newAlerts = append(newAlerts, a)
		}
	}
	resolvedAlerts := make([]domain.Alert, 0)
	for sig, a := range baseSigs {
		if _, stillPresent := candSigs[sig]; !stillPresent {
			resolvedAlerts = append(resolvedAlerts, a)
		}
	}

	newAlerts = sortAlertsCopy(newAlerts)
	resolvedAlerts = sortAlertsCopy(resolvedAlerts)

	scoreDelta := candidate.HealthScore - baseline.HealthScore
	criticalDelta := countCriticalAlerts(candidate.Alerts) - countCriticalAlerts(baseline.Alerts)

	var recoveryDeltaBps int64
	var closureDeltaBps int64
	reasons := make([]string, 0)
	if baseline.Reconciliation != nil && candidate.Reconciliation == nil {
		reasons = append(reasons, "candidate shift is missing metallurgical reconciliation data")
	} else if baseline.Reconciliation != nil && candidate.Reconciliation != nil {
		recoveryDeltaBps = candidate.Reconciliation.CuRecoveryBps - baseline.Reconciliation.CuRecoveryBps
		closureDeltaBps = candidate.Reconciliation.ClosureErrorBps - baseline.Reconciliation.ClosureErrorBps
	}

	if criticalDelta > 0 {
		reasons = append(reasons, fmt.Sprintf("critical alerts increased by %d", criticalDelta))
	}
	if scoreDelta <= -10 {
		reasons = append(reasons, fmt.Sprintf("health score dropped by %d points (%d -> %d)", -scoreDelta, baseline.HealthScore, candidate.HealthScore))
	}
	for _, a := range newAlerts {
		if a.Severity == domain.SeverityCritical || a.Severity == domain.SeverityHigh {
			reasons = append(reasons, fmt.Sprintf("new %s alert %s on %s (%s)", a.Severity, a.RuleID, a.AssetID, a.Zone))
		}
	}
	if recoveryDeltaBps <= -200 {
		reasons = append(reasons, fmt.Sprintf("copper recovery regressed by %.2f%% (%d bps)", domain.BpsToPercent(recoveryDeltaBps), recoveryDeltaBps))
	}
	if closureDeltaBps >= 100 {
		reasons = append(reasons, fmt.Sprintf("mass balance closure error worsened by +%.2f%% (+%d bps)", domain.BpsToPercent(closureDeltaBps), closureDeltaBps))
	}
	if baseline.Reconciliation != nil && candidate.Reconciliation != nil {
		if baseline.Reconciliation.AuRecoveryBps != 0 || candidate.Reconciliation.AuRecoveryBps != 0 {
			auRecoveryDeltaBps := candidate.Reconciliation.AuRecoveryBps - baseline.Reconciliation.AuRecoveryBps
			if auRecoveryDeltaBps <= -200 {
				reasons = append(reasons, fmt.Sprintf("gold recovery regressed by %.2f%% (%d bps)", domain.BpsToPercent(auRecoveryDeltaBps), auRecoveryDeltaBps))
			}
		}
		if baseline.Reconciliation.SolidsClosureErrorBps != 0 || candidate.Reconciliation.SolidsClosureErrorBps != 0 {
			solidsClosureDeltaBps := candidate.Reconciliation.SolidsClosureErrorBps - baseline.Reconciliation.SolidsClosureErrorBps
			if solidsClosureDeltaBps >= 100 {
				reasons = append(reasons, fmt.Sprintf("solids mass balance closure error worsened by +%.2f%% (+%d bps)", domain.BpsToPercent(solidsClosureDeltaBps), solidsClosureDeltaBps))
			}
		}
	}

	return domain.DiffReport{
		BaselineRunID:     baseline.RunID,
		CandidateRunID:    candidate.RunID,
		BaselineScore:     baseline.HealthScore,
		CandidateScore:    candidate.HealthScore,
		ScoreDelta:        scoreDelta,
		NewAlerts:         newAlerts,
		ResolvedAlerts:    resolvedAlerts,
		CriticalDelta:     criticalDelta,
		RecoveryDeltaBps:  recoveryDeltaBps,
		ClosureDeltaBps:   closureDeltaBps,
		Regressed:         len(reasons) > 0,
		RegressionReasons: reasons,
	}
}

// FormatDiffText renders a human-readable terminal summary of a shift DiffReport.
func FormatDiffText(d domain.DiffReport) ([]byte, error) {
	var buf bytes.Buffer
	status := "PASS"
	if d.Regressed {
		status = "REGRESSED"
	}

	fmt.Fprintf(&buf, "BIJIH SHIFT DIFF GATE: %s\n", status)
	fmt.Fprintf(&buf, "Baseline Run  : %s (Score %d/100)\n", d.BaselineRunID, d.BaselineScore)
	fmt.Fprintf(&buf, "Candidate Run : %s (Score %d/100)\n", d.CandidateRunID, d.CandidateScore)
	fmt.Fprintf(&buf, "Score Delta   : %+d\n", d.ScoreDelta)
	fmt.Fprintf(&buf, "Critical Delta: %+d\n", d.CriticalDelta)
	fmt.Fprintf(&buf, "Recovery Delta: %+.2f%% (%+d bps)\n", domain.BpsToPercent(d.RecoveryDeltaBps), d.RecoveryDeltaBps)
	fmt.Fprintf(&buf, "Closure Delta : %+.2f%% (%+d bps)\n", domain.BpsToPercent(d.ClosureDeltaBps), d.ClosureDeltaBps)
	fmt.Fprintf(&buf, "New Alerts    : %d\n", len(d.NewAlerts))
	fmt.Fprintf(&buf, "Resolved      : %d\n", len(d.ResolvedAlerts))

	if len(d.RegressionReasons) > 0 {
		buf.WriteString("\nRegression Reasons:\n")
		for _, r := range d.RegressionReasons {
			fmt.Fprintf(&buf, "  - %s\n", r)
		}
	}
	if len(d.NewAlerts) > 0 {
		buf.WriteString("\nNew Alerts:\n")
		for _, a := range d.NewAlerts {
			fmt.Fprintf(&buf, "  - [%s] %s %s (%s): %s\n", a.Severity, a.RuleID, a.AssetID, a.Zone, a.Message)
		}
	}
	if len(d.ResolvedAlerts) > 0 {
		buf.WriteString("\nResolved Alerts:\n")
		for _, a := range d.ResolvedAlerts {
			fmt.Fprintf(&buf, "  - [%s] %s %s (%s): %s\n", a.Severity, a.RuleID, a.AssetID, a.Zone, a.Message)
		}
	}

	return buf.Bytes(), nil
}

// FormatDiffJSON renders a canonical indented JSON representation of a DiffReport.
func FormatDiffJSON(d domain.DiffReport) ([]byte, error) {
	if d.NewAlerts == nil {
		d.NewAlerts = []domain.Alert{}
	}
	if d.ResolvedAlerts == nil {
		d.ResolvedAlerts = []domain.Alert{}
	}
	if d.RegressionReasons == nil {
		d.RegressionReasons = []string{}
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode diff json: %w", err)
	}
	data = append(data, '\n')
	return data, nil
}
