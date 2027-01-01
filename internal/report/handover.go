package report

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

var stageOrder = []struct {
	zone  domain.SiteZone
	label string
}{
	{domain.ZoneOpenPit, "Open Pit"},
	{domain.ZoneCrushing, "Crushing"},
	{domain.ZoneConcentrator, "Concentrator"},
	{domain.ZoneSmelter, "Smelter"},
}

// FormatHandover renders a plain-language Shift Handover Brief in Markdown designed
// for a shift supervisor or non-metallurgist to read in 30 seconds.
func FormatHandover(run domain.ShiftRun) ([]byte, error) {
	verdict := domain.BuildShiftVerdict(run)
	if run.Verdict != nil {
		verdict = *run.Verdict
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Shift Handover Brief — %s\n\n", escapeMarkdownCell(run.ShiftID))
	fmt.Fprintf(&buf, "_Run `%s` | Scenario `%s` | Evaluated %s UTC | Health Score **%d/100**_\n\n",
		escapeMarkdownCell(run.RunID),
		escapeMarkdownCell(run.Scenario),
		run.CreatedAt.UTC().Format(time.RFC3339),
		run.HealthScore,
	)

	// Verdict headline and plain summary.
	fmt.Fprintf(&buf, "## Verdict: %s — %s\n\n", verdict.Level, escapeMarkdownCell(verdict.Headline))
	fmt.Fprintf(&buf, "%s\n\n", escapeMarkdownCell(verdict.Summary))

	// Illustrative production value at risk.
	if verdict.EstimatedImpactUSD > 0 {
		buf.WriteString("## Illustrative Production Value at Risk\n\n")
		fmt.Fprintf(&buf, "- **Estimated Exposure:** %s\n", formatUSD(verdict.EstimatedImpactUSD))
		note := verdict.ValuationNote
		if note == "" {
			note = "Illustrative estimate based on static reference prices (not live market feeds)."
		}
		fmt.Fprintf(&buf, "- _Disclaimer: %s_\n\n", escapeMarkdownCell(note))
	}

	// Top immediate actions (1..3).
	buf.WriteString("## Top Immediate Actions\n\n")
	actions := verdict.KeyActions
	if len(actions) > 3 {
		actions = actions[:3]
	}
	if len(actions) == 0 {
		buf.WriteString("1. No urgent action required — proceed with normal handover.\n\n")
	} else {
		for i, action := range actions {
			fmt.Fprintf(&buf, "%d. %s\n", i+1, escapeMarkdownCell(action))
		}
		buf.WriteString("\n")
	}

	// Equipment needing attention grouped by operational stage (peak readings, not latest ticks).
	buf.WriteString("## Equipment Needing Attention\n\n")
	byZone := make(map[domain.SiteZone][]domain.AssetHealthSummary)
	totalAttention := 0
	for _, a := range run.Assets {
		if a.Status == "HEALTHY" && a.AlertCount == 0 {
			continue
		}
		byZone[a.Asset.Zone] = append(byZone[a.Asset.Zone], a)
		totalAttention++
	}
	if totalAttention == 0 {
		buf.WriteString("_All tracked equipment operated within normal limits._\n\n")
	} else {
		knownZones := make(map[domain.SiteZone]bool, len(stageOrder))
		for _, stage := range stageOrder {
			knownZones[stage.zone] = true
			writeZoneAttentionSection(&buf, stage.label, byZone[stage.zone])
		}
		var otherItems []domain.AssetHealthSummary
		for _, a := range run.Assets {
			if a.Status == "HEALTHY" && a.AlertCount == 0 {
				continue
			}
			if !knownZones[a.Asset.Zone] {
				otherItems = append(otherItems, a)
			}
		}
		writeZoneAttentionSection(&buf, "Other / Unassigned Units", otherItems)
	}

	// Copper & Gold production summary in human units with exact integer audit note.
	buf.WriteString("## Copper & Gold Production Summary\n\n")
	if run.Reconciliation == nil {
		buf.WriteString("_No metallurgical reconciliation data recorded for this shift._\n\n")
	} else {
		rec := run.Reconciliation
		bal := "IMBALANCED"
		if rec.Balanced {
			bal = "BALANCED"
		}
		dmt := float64(rec.FeedDryOreKg) / 1000.0
		if dmt == 0 {
			dmt = float64(rec.CrusherBeltScaleOreKg) / 1000.0
		}
		buf.WriteString("| Metric | Value |\n")
		buf.WriteString("| --- | --- |\n")
		fmt.Fprintf(&buf, "| Mass Balance Status | **%s** |\n", bal)
		fmt.Fprintf(&buf, "| Ore Processed | %.1f DMT |\n", dmt)
		fmt.Fprintf(&buf, "| Copper (Cu) Recovery | %.2f%% (target %.2f%%) |\n",
			domain.BpsToPercent(rec.CuRecoveryBps), domain.BpsToPercent(rec.TargetRecoveryBps))
		fmt.Fprintf(&buf, "| Copper Output (Concentrate / Tailings) | %.2f tonnes / %.2f tonnes (unaccounted %+.2f tonnes) |\n",
			float64(rec.ConcentrateCuMg)/1e9, float64(rec.TailingCuMg)/1e9, float64(rec.UnaccountedCuMg)/1e9)
		fmt.Fprintf(&buf, "| Cu Closure Error | %.2f%% |\n", domain.BpsToPercent(rec.ClosureErrorBps))
		if rec.SolidsClosureErrorBps != 0 || rec.FeedDryOreKg > 0 {
			fmt.Fprintf(&buf, "| Solids Closure Error | %.2f%% |\n", domain.BpsToPercent(rec.SolidsClosureErrorBps))
		}

		hasAu := hasGoldBalance(rec)
		if hasAu {
			fmt.Fprintf(&buf, "| Gold (Au) Recovery | %.2f%% |\n", domain.BpsToPercent(rec.AuRecoveryBps))
			fmt.Fprintf(&buf, "| Gold Output (Concentrate / Tailings) | %.3f kg / %.3f kg (unaccounted %+.3f kg) |\n",
				float64(rec.ConcentrateAuUg)/1e9, float64(rec.TailingAuUg)/1e9, float64(rec.UnaccountedAuUg)/1e9)
			fmt.Fprintf(&buf, "| Au Closure Error | %.2f%% |\n", domain.BpsToPercent(rec.AuClosureErrorBps))
		}

		fmt.Fprintf(&buf, "\n_Audit precision note: Cu (mg) feed=%d conc=%d tail=%d unaccounted=%d",
			rec.FeedCuMg, rec.ConcentrateCuMg, rec.TailingCuMg, rec.UnaccountedCuMg)
		if hasAu {
			fmt.Fprintf(&buf, " | Au (µg) feed=%d conc=%d tail=%d unaccounted=%d",
				rec.FeedAuUg, rec.ConcentrateAuUg, rec.TailingAuUg, rec.UnaccountedAuUg)
		}
		buf.WriteString("._\n\n")
	}

	// Pending SAP PM Work Orders & Audit Chain status.
	buf.WriteString("## Pending SAP PM Work Orders & Audit Chain\n\n")
	var pending []domain.WorkOrder
	var draftCount, approvedCount, dlqCount int
	for _, wo := range run.WorkOrders {
		switch wo.Status {
		case domain.WorkOrderDraft:
			draftCount++
			pending = append(pending, wo)
		case domain.WorkOrderApproved:
			approvedCount++
			pending = append(pending, wo)
		case domain.WorkOrderDLQ:
			dlqCount++
			pending = append(pending, wo)
		case domain.WorkOrderDelivering:
			pending = append(pending, wo)
		}
	}
	auditStatus := "INVALID"
	if run.AuditChainValid {
		auditStatus = "VALID"
	}
	fmt.Fprintf(&buf, "- **Pending Work Orders:** %d (Draft: %d, Approved: %d, DLQ: %d)\n",
		len(pending), draftCount, approvedCount, dlqCount)
	fmt.Fprintf(&buf, "- **Audit Hash Chain:** **%s** (%d entries)\n", auditStatus, len(run.AuditLog))
	if len(pending) > 0 {
		buf.WriteString("\n| Work Order | Status | Priority | Asset | Summary |\n")
		buf.WriteString("| --- | --- | ---: | --- | --- |\n")
		for _, wo := range pending {
			fmt.Fprintf(&buf, "| `%s` | **%s** | P%d | `%s` | %s |\n",
				escapeMarkdownCell(wo.ID),
				escapeMarkdownCell(string(wo.Status)),
				wo.Priority,
				escapeMarkdownCell(wo.AssetID),
				escapeMarkdownCell(wo.Summary),
			)
		}
	}
	buf.WriteString("\n")
	return buf.Bytes(), nil
}

func writeZoneAttentionSection(buf *bytes.Buffer, heading string, items []domain.AssetHealthSummary) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(buf, "### %s\n\n", heading)
	buf.WriteString("| Asset | Status | Alerts | Peak Readings | Summary |\n")
	buf.WriteString("| --- | --- | ---: | --- | --- |\n")
	for _, a := range items {
		name := fmt.Sprintf("`%s`", escapeMarkdownCell(a.Asset.ID))
		if a.Asset.Name != "" && a.Asset.Name != a.Asset.ID {
			name = fmt.Sprintf("`%s` (%s)", escapeMarkdownCell(a.Asset.ID), escapeMarkdownCell(a.Asset.Name))
		}
		summary := a.WorstAlertSummary
		if summary == "" {
			summary = a.WorstMetricLabel
		}
		if summary == "" {
			summary = "-"
		}
		fmt.Fprintf(buf, "| %s | **%s** | %d | %s | %s |\n",
			name,
			escapeMarkdownCell(a.Status),
			a.AlertCount,
			escapeMarkdownCell(formatPeakReadings(a)),
			escapeMarkdownCell(summary),
		)
	}
	buf.WriteString("\n")
}

func formatPeakReadings(a domain.AssetHealthSummary) string {
	parts := make([]string, 0, 4)
	if a.PeakCoolantTempC != nil {
		parts = append(parts, fmt.Sprintf("Coolant peak %.1f °C", *a.PeakCoolantTempC))
	}
	if a.PeakVibrationMmS != nil {
		parts = append(parts, fmt.Sprintf("Vibration peak %.1f mm/s", *a.PeakVibrationMmS))
	}
	if a.PeakTireTKPH != nil {
		parts = append(parts, fmt.Sprintf("Tire peak %.0f TKPH", *a.PeakTireTKPH))
	}
	if a.PeakSO2PPM != nil {
		parts = append(parts, fmt.Sprintf("SO2 peak %.0f ppm", *a.PeakSO2PPM))
	}
	if a.MinOilPressureKPa != nil {
		parts = append(parts, fmt.Sprintf("Oil min %.0f kPa", *a.MinOilPressureKPa))
	}
	if a.PeakSpecificEnergy != nil {
		parts = append(parts, fmt.Sprintf("Energy peak %.2f kWh/t", *a.PeakSpecificEnergy))
	}
	if a.PeakMatteTempC != nil {
		parts = append(parts, fmt.Sprintf("Matte peak %.0f °C", *a.PeakMatteTempC))
	}
	if a.MaxHeartbeatGapS != nil {
		parts = append(parts, fmt.Sprintf("Max gap %.0f s", *a.MaxHeartbeatGapS))
	}
	if len(parts) == 0 {
		// Fall back to latest readings only when no peak metrics are recorded.
		if a.LatestCoolantTempC != nil {
			parts = append(parts, fmt.Sprintf("Coolant %.1f °C", *a.LatestCoolantTempC))
		}
		if a.LatestVibrationMmS != nil {
			parts = append(parts, fmt.Sprintf("Vibration %.1f mm/s", *a.LatestVibrationMmS))
		}
		if a.LatestTireTKPH != nil {
			parts = append(parts, fmt.Sprintf("Tire %.0f TKPH", *a.LatestTireTKPH))
		}
		if a.LatestSO2PPM != nil {
			parts = append(parts, fmt.Sprintf("SO2 %.0f ppm", *a.LatestSO2PPM))
		}
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

func hasGoldBalance(rec *domain.MassBalanceReport) bool {
	return rec != nil && (rec.FeedAuUg != 0 || rec.ConcentrateAuUg != 0 || rec.TailingAuUg != 0 ||
		rec.AuRecoveryBps != 0 || rec.AuClosureErrorBps != 0 || rec.SmelterAuRecoveryBps != 0)
}

func formatUSD(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := strconv.FormatInt(v, 10)
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	out.WriteByte('$')
	rem := len(s) % 3
	if rem == 0 {
		rem = 3
	}
	out.WriteString(s[:rem])
	for i := rem; i < len(s); i += 3 {
		out.WriteByte(',')
		out.WriteString(s[i : i+3])
	}
	return out.String()
}
