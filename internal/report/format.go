package report

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

func isFormulaTrigger(b byte) bool {
	switch b {
	case '=', '+', '-', '@', '\t', '\r':
		return true
	default:
		return false
	}
}

// EscapeCSVCell neutralizes spreadsheet formula injection by prefixing a single quote
// whenever the raw or left-trimmed cell starts with =, +, -, @, \t, or \r.
func EscapeCSVCell(s string) string {
	if s == "" {
		return ""
	}
	if isFormulaTrigger(s[0]) {
		return "'" + s
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if len(trimmed) > 0 && isFormulaTrigger(trimmed[0]) {
		return "'" + s
	}
	return s
}

func escapeMarkdownCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.TrimSpace(s)
}

func severityCounts(alerts []domain.Alert) (crit, high, med, low, info int) {
	for _, a := range alerts {
		switch a.Severity {
		case domain.SeverityCritical:
			crit++
		case domain.SeverityHigh:
			high++
		case domain.SeverityMedium:
			med++
		case domain.SeverityLow:
			low++
		default:
			info++
		}
	}
	return
}

// FormatText renders an executive terminal summary for a ShiftRun.
func FormatText(run domain.ShiftRun) ([]byte, error) {
	var buf bytes.Buffer
	crit, high, med, low, info := severityCounts(run.Alerts)
	auditStatus := "INVALID"
	if run.AuditChainValid {
		auditStatus = "VALID"
	}

	buf.WriteString("========================================================================\n")
	fmt.Fprintf(&buf, "BIJIH SHIFT OPERATIONS SUMMARY :: %s\n", run.RunID)
	buf.WriteString("========================================================================\n")
	fmt.Fprintf(&buf, "Shift ID     : %s\n", run.ShiftID)
	fmt.Fprintf(&buf, "Scenario     : %s (seed=%d)\n", run.Scenario, run.Seed)
	fmt.Fprintf(&buf, "Evaluated At : %s\n", run.CreatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&buf, "Health Score : %d/100\n", run.HealthScore)
	if run.Verdict != nil {
		fmt.Fprintf(&buf, "Verdict      : [%s] %s\n", run.Verdict.Level, run.Verdict.Headline)
	}
	fmt.Fprintf(&buf, "Assets       : %d tracked\n", len(run.Assets))
	fmt.Fprintf(&buf, "Alerts       : %d total (CRITICAL=%d HIGH=%d MEDIUM=%d LOW=%d INFO=%d)\n",
		len(run.Alerts), crit, high, med, low, info)
	fmt.Fprintf(&buf, "Work Orders  : %d SAP PM notifications\n", len(run.WorkOrders))
	fmt.Fprintf(&buf, "Audit Chain  : %s (%d entries)\n", auditStatus, len(run.AuditLog))

	buf.WriteString("\n[OT-TO-IT SPOOL & DEDUP INTEGRITY]\n")
	fmt.Fprintf(&buf, "  Frames Read        : %d\n", run.Ingest.FramesRead)
	fmt.Fprintf(&buf, "  Frames Accepted    : %d\n", run.Ingest.FramesAccepted)
	fmt.Fprintf(&buf, "  Duplicates Dropped : %d\n", run.Ingest.DuplicatesDropped)
	fmt.Fprintf(&buf, "  Buffered Replayed  : %d\n", run.Ingest.BufferedReplayed)
	fmt.Fprintf(&buf, "  Corrupt Truncated  : %d\n", run.Ingest.CorruptFramesTrunc)
	fmt.Fprintf(&buf, "  WAL Size (bytes)   : %d\n", run.Ingest.WALBytes)

	alerts := sortAlertsCopy(run.Alerts)
	buf.WriteString("\n[TOP ALERTS]\n")
	if len(alerts) == 0 {
		buf.WriteString("  None - all monitored thresholds nominal.\n")
	} else {
		limit := len(alerts)
		if limit > 10 {
			limit = 10
		}
		for i := 0; i < limit; i++ {
			a := alerts[i]
			fmt.Fprintf(&buf, "  %2d. [%-8s] %-8s | %-12s | %-12s | %s=%.2f (thr %.2f %s) :: %s\n",
				i+1, a.Severity, a.RuleID, a.AssetID, a.Zone,
				a.MetricName, a.ObservedValue, a.ThresholdValue, a.Unit, a.Message)
		}
		if len(alerts) > limit {
			fmt.Fprintf(&buf, "  ... and %d additional alerts\n", len(alerts)-limit)
		}
	}

	buf.WriteString("\n[SAP PM WORK ORDERS]\n")
	if len(run.WorkOrders) == 0 {
		buf.WriteString("  None generated for this shift.\n")
	} else {
		for _, wo := range run.WorkOrders {
			erpSuffix := ""
			if wo.ExternalERPOrderID != "" {
				erpSuffix = " ERP=" + wo.ExternalERPOrderID
			}
			fmt.Fprintf(&buf, "  - %-16s [%-10s] %s P%d | %-12s | %-20s | %s%s\n",
				wo.ID, wo.Status, wo.NotificationType, wo.Priority,
				wo.AssetID, wo.FunctionalLocation, wo.Summary, erpSuffix)
		}
	}

	buf.WriteString("\n[METALLURGICAL MASS BALANCE]\n")
	if run.Reconciliation == nil {
		buf.WriteString("  No mass balance data recorded.\n")
	} else {
		rec := run.Reconciliation
		bal := "IMBALANCED"
		if rec.Balanced {
			bal = "BALANCED"
		}
		fmt.Fprintf(&buf, "  Status             : %s\n", bal)
		fmt.Fprintf(&buf, "  Pit vs Belt Scale  : %d kg vs %d kg (variance %+d kg / %.2f%%)\n",
			rec.PitDispatchOreKg, rec.CrusherBeltScaleOreKg,
			rec.HaulageVarianceKg, domain.BpsToPercent(rec.HaulageVarianceBps))
		fmt.Fprintf(&buf, "  Cu Recovery        : %.2f%% (target %.2f%%) | Smelter %.2f%%\n",
			domain.BpsToPercent(rec.CuRecoveryBps), domain.BpsToPercent(rec.TargetRecoveryBps),
			domain.BpsToPercent(rec.SmelterRecoveryBps))
		fmt.Fprintf(&buf, "  Cu Balance (mg)    : feed=%d conc=%d tail=%d accounted=%d unaccounted=%+d\n",
			rec.FeedCuMg, rec.ConcentrateCuMg, rec.TailingCuMg, rec.AccountedCuMg, rec.UnaccountedCuMg)
		fmt.Fprintf(&buf, "  Closure Error      : %.2f%% (%d bps)\n",
			domain.BpsToPercent(rec.ClosureErrorBps), rec.ClosureErrorBps)
		if rec.FeedDryOreKg > 0 || rec.SolidsClosureErrorBps != 0 {
			fmt.Fprintf(&buf, "  Dry Feed (DMT)     : %.1f DMT | Solids Closure %.2f%% (%d bps)\n",
				float64(rec.FeedDryOreKg)/1000.0, domain.BpsToPercent(rec.SolidsClosureErrorBps), rec.SolidsClosureErrorBps)
		}
		if hasGoldBalance(rec) {
			fmt.Fprintf(&buf, "  Au Recovery        : %.2f%% | Smelter %.2f%% | Au Closure %.2f%%\n",
				domain.BpsToPercent(rec.AuRecoveryBps), domain.BpsToPercent(rec.SmelterAuRecoveryBps),
				domain.BpsToPercent(rec.AuClosureErrorBps))
		}
		fmt.Fprintf(&buf, "  Fuel Intensity     : %.2f L/kt-km (baseline %.2f, drift %+.2f%%)\n",
			domain.BpsToPercent(rec.FuelLPerKtKmBps),
			domain.BpsToPercent(rec.BaselineFuelLPerKtKmBps),
			domain.BpsToPercent(rec.FuelDriftBps))
	}

	return buf.Bytes(), nil
}

// FormatJSON renders a canonical indented JSON representation of a ShiftRun.
func FormatJSON(run domain.ShiftRun) ([]byte, error) {
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode shift run json: %w", err)
	}
	data = append(data, '\n')
	return data, nil
}

// FormatMarkdown renders a GitHub-flavored Markdown audit report for a ShiftRun.
func FormatMarkdown(run domain.ShiftRun) ([]byte, error) {
	var buf bytes.Buffer
	crit, high, med, low, info := severityCounts(run.Alerts)
	auditStatus := "INVALID"
	if run.AuditChainValid {
		auditStatus = "VALID"
	}

	fmt.Fprintf(&buf, "# Bijih Shift Operations Report: `%s`\n\n", escapeMarkdownCell(run.RunID))
	if run.Verdict != nil {
		fmt.Fprintf(&buf, "> **%s** — %s\n\n", run.Verdict.Level, escapeMarkdownCell(run.Verdict.Headline))
	}
	buf.WriteString("## Shift KPIs\n\n")
	buf.WriteString("| Metric | Value |\n")
	buf.WriteString("| --- | --- |\n")
	fmt.Fprintf(&buf, "| Run ID | `%s` |\n", escapeMarkdownCell(run.RunID))
	fmt.Fprintf(&buf, "| Shift ID | `%s` |\n", escapeMarkdownCell(run.ShiftID))
	fmt.Fprintf(&buf, "| Scenario | `%s` (seed `%d`) |\n", escapeMarkdownCell(run.Scenario), run.Seed)
	fmt.Fprintf(&buf, "| Evaluated At (UTC) | `%s` |\n", run.CreatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&buf, "| Health Score | **%d / 100** |\n", run.HealthScore)
	fmt.Fprintf(&buf, "| Alerts | %d (CRITICAL: %d, HIGH: %d, MEDIUM: %d, LOW: %d, INFO: %d) |\n",
		len(run.Alerts), crit, high, med, low, info)
	fmt.Fprintf(&buf, "| SAP PM Work Orders | %d |\n", len(run.WorkOrders))
	fmt.Fprintf(&buf, "| Audit Hash Chain | **%s** (%d entries) |\n\n", auditStatus, len(run.AuditLog))

	buf.WriteString("## OT-to-IT Spool & Dedup Integrity\n\n")
	buf.WriteString("| Frames Read | Accepted | Duplicates Dropped | Buffered Replayed | Corrupt Truncated | WAL Bytes |\n")
	buf.WriteString("| ---: | ---: | ---: | ---: | ---: | ---: |\n")
	fmt.Fprintf(&buf, "| %d | %d | %d | %d | %d | %d |\n\n",
		run.Ingest.FramesRead, run.Ingest.FramesAccepted, run.Ingest.DuplicatesDropped,
		run.Ingest.BufferedReplayed, run.Ingest.CorruptFramesTrunc, run.Ingest.WALBytes)

	buf.WriteString("## Fleet & Plant Health Matrix\n\n")
	if len(run.Assets) == 0 {
		buf.WriteString("_No assets reported._\n\n")
	} else {
		buf.WriteString("| Asset ID | Name | Zone | Functional Location | Status | Score | Alerts |\n")
		buf.WriteString("| --- | --- | --- | --- | --- | ---: | ---: |\n")
		for _, a := range run.Assets {
			fmt.Fprintf(&buf, "| `%s` | %s | `%s` | `%s` | %s | %d | %d |\n",
				escapeMarkdownCell(a.Asset.ID),
				escapeMarkdownCell(a.Asset.Name),
				escapeMarkdownCell(string(a.Asset.Zone)),
				escapeMarkdownCell(a.Asset.FunctionalLocation),
				escapeMarkdownCell(a.Status),
				a.HealthScore,
				a.AlertCount)
		}
		buf.WriteString("\n")
	}

	alerts := sortAlertsCopy(run.Alerts)
	buf.WriteString("## Alerts\n\n")
	if len(alerts) == 0 {
		buf.WriteString("_No alerts triggered during this shift._\n\n")
	} else {
		buf.WriteString("| Severity | Rule | Asset | Zone | Metric | Observed | Threshold | Message |\n")
		buf.WriteString("| --- | --- | --- | --- | --- | ---: | ---: | --- |\n")
		for _, a := range alerts {
			fmt.Fprintf(&buf, "| **%s** | `%s` | `%s` | `%s` | `%s` | %.2f %s | %.2f %s | %s |\n",
				escapeMarkdownCell(string(a.Severity)),
				escapeMarkdownCell(a.RuleID),
				escapeMarkdownCell(a.AssetID),
				escapeMarkdownCell(string(a.Zone)),
				escapeMarkdownCell(a.MetricName),
				a.ObservedValue, escapeMarkdownCell(a.Unit),
				a.ThresholdValue, escapeMarkdownCell(a.Unit),
				escapeMarkdownCell(a.Message))
		}
		buf.WriteString("\n")
	}

	buf.WriteString("## SAP PM Work Orders\n\n")
	if len(run.WorkOrders) == 0 {
		buf.WriteString("_No work orders generated._\n\n")
	} else {
		buf.WriteString("| Work Order | Type | Priority | Status | Asset | Functional Location | Damage Code | Summary |\n")
		buf.WriteString("| --- | --- | ---: | --- | --- | --- | --- | --- |\n")
		for _, wo := range run.WorkOrders {
			fmt.Fprintf(&buf, "| `%s` | `%s` | P%d | **%s** | `%s` | `%s` | `%s` | %s |\n",
				escapeMarkdownCell(wo.ID),
				escapeMarkdownCell(wo.NotificationType),
				wo.Priority,
				escapeMarkdownCell(string(wo.Status)),
				escapeMarkdownCell(wo.AssetID),
				escapeMarkdownCell(wo.FunctionalLocation),
				escapeMarkdownCell(wo.DamageCode),
				escapeMarkdownCell(wo.Summary))
		}
		buf.WriteString("\n")
	}

	buf.WriteString("## Metallurgical Mass Balance\n\n")
	if run.Reconciliation == nil {
		buf.WriteString("_No metallurgical reconciliation attached._\n")
	} else {
		rec := run.Reconciliation
		bal := "IMBALANCED"
		if rec.Balanced {
			bal = "BALANCED"
		}
		buf.WriteString("| Indicator | Value |\n")
		buf.WriteString("| --- | --- |\n")
		fmt.Fprintf(&buf, "| Reconciliation Status | **%s** |\n", bal)
		fmt.Fprintf(&buf, "| Pit Dispatch Ore | %d kg |\n", rec.PitDispatchOreKg)
		fmt.Fprintf(&buf, "| Crusher Belt Scale Ore | %d kg |\n", rec.CrusherBeltScaleOreKg)
		fmt.Fprintf(&buf, "| Haulage Variance | %+d kg (%.2f%%) |\n", rec.HaulageVarianceKg, domain.BpsToPercent(rec.HaulageVarianceBps))
		fmt.Fprintf(&buf, "| Concentrator Cu Recovery | %.2f%% (target %.2f%%) |\n", domain.BpsToPercent(rec.CuRecoveryBps), domain.BpsToPercent(rec.TargetRecoveryBps))
		fmt.Fprintf(&buf, "| Smelter Recovery | %.2f%% |\n", domain.BpsToPercent(rec.SmelterRecoveryBps))
		fmt.Fprintf(&buf, "| Closure Error | %.2f%% (%d bps) |\n", domain.BpsToPercent(rec.ClosureErrorBps), rec.ClosureErrorBps)
		if rec.FeedDryOreKg > 0 || rec.SolidsClosureErrorBps != 0 {
			fmt.Fprintf(&buf, "| Dry Feed Ore | %.1f DMT |\n", float64(rec.FeedDryOreKg)/1000.0)
			fmt.Fprintf(&buf, "| Solids Closure Error | %.2f%% (%d bps) |\n", domain.BpsToPercent(rec.SolidsClosureErrorBps), rec.SolidsClosureErrorBps)
		}
		if hasGoldBalance(rec) {
			fmt.Fprintf(&buf, "| Concentrator Au Recovery | %.2f%% |\n", domain.BpsToPercent(rec.AuRecoveryBps))
			fmt.Fprintf(&buf, "| Smelter Au Recovery | %.2f%% |\n", domain.BpsToPercent(rec.SmelterAuRecoveryBps))
			fmt.Fprintf(&buf, "| Au Closure Error | %.2f%% (%d bps) |\n", domain.BpsToPercent(rec.AuClosureErrorBps), rec.AuClosureErrorBps)
		}
		fmt.Fprintf(&buf, "| Fuel Intensity | %.2f L/kt-km (baseline %.2f, drift %+.2f%%) |\n",
			domain.BpsToPercent(rec.FuelLPerKtKmBps),
			domain.BpsToPercent(rec.BaselineFuelLPerKtKmBps),
			domain.BpsToPercent(rec.FuelDriftBps))
	}

	return buf.Bytes(), nil
}

// FormatCSV renders a formula-injection-safe CSV export of all alerts in a ShiftRun.
func FormatCSV(run domain.ShiftRun) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	headers := []string{
		"alert_id",
		"rule_id",
		"rule_title",
		"category",
		"severity",
		"asset_id",
		"functional_location",
		"zone",
		"shift_id",
		"event_id",
		"timestamp",
		"metric_name",
		"observed_value",
		"threshold_value",
		"unit",
		"message",
		"recommended_action",
	}
	if err := w.Write(headers); err != nil {
		return nil, fmt.Errorf("write csv header: %w", err)
	}

	alerts := sortAlertsCopy(run.Alerts)
	for _, a := range alerts {
		row := []string{
			EscapeCSVCell(a.ID),
			EscapeCSVCell(a.RuleID),
			EscapeCSVCell(a.RuleTitle),
			EscapeCSVCell(string(a.Category)),
			EscapeCSVCell(string(a.Severity)),
			EscapeCSVCell(a.AssetID),
			EscapeCSVCell(a.FunctionalLocation),
			EscapeCSVCell(string(a.Zone)),
			EscapeCSVCell(a.ShiftID),
			EscapeCSVCell(a.EventID),
			EscapeCSVCell(a.Timestamp.UTC().Format(time.RFC3339)),
			EscapeCSVCell(a.MetricName),
			EscapeCSVCell(strconv.FormatFloat(a.ObservedValue, 'f', -1, 64)),
			EscapeCSVCell(strconv.FormatFloat(a.ThresholdValue, 'f', -1, 64)),
			EscapeCSVCell(a.Unit),
			EscapeCSVCell(a.Message),
			EscapeCSVCell(a.RecommendedAction),
		}
		if err := w.Write(row); err != nil {
			return nil, fmt.Errorf("write csv row: %w", err)
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush csv: %w", err)
	}
	return buf.Bytes(), nil
}
