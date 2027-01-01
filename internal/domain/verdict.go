package domain

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	refCuUSDPerTonne = 9500.0
	refAuUSDPerGram  = 85.0
	valuationNote    = "Illustrative estimate using $9,500/t Cu and $85/g Au reference prices (not live market feeds)."
)

// BuildShiftVerdict produces a plain-language executive verdict for a ShiftRun.
func BuildShiftVerdict(run ShiftRun) ShiftVerdict {
	var critCount, highCount, medCount int
	for _, a := range run.Alerts {
		switch a.Severity {
		case SeverityCritical:
			critCount++
		case SeverityHigh:
			highCount++
		case SeverityMedium:
			medCount++
		}
	}

	draftCount := 0
	for _, wo := range run.WorkOrders {
		if wo.Status == WorkOrderDraft {
			draftCount++
		}
	}

	reconImbalanced := run.Reconciliation != nil && !run.Reconciliation.Balanced
	majorClosure := reconImbalanced && run.Reconciliation.ClosureErrorBps > 250

	var level VerdictLevel
	switch {
	case critCount > 0 || run.HealthScore < 50 || majorClosure:
		level = VerdictCritical
	case highCount > 0 || medCount > 0 || run.HealthScore < 85 || reconImbalanced:
		level = VerdictAttention
	default:
		level = VerdictSafe
	}

	var impactUSD int64
	var note string
	var cuTonnes, auGrams float64
	if reconImbalanced {
		cuTonnes = math.Abs(float64(run.Reconciliation.UnaccountedCuMg)) / 1e9
		auGrams = math.Abs(float64(run.Reconciliation.UnaccountedAuUg)) / 1e6
		impactUSD = int64(math.Round(cuTonnes*refCuUSDPerTonne + auGrams*refAuUSDPerGram))
		if impactUSD > 0 {
			note = valuationNote
		}
	}

	headline := buildVerdictHeadline(level, critCount, highCount, medCount, reconImbalanced, run.HealthScore, len(run.Assets))
	summary := buildVerdictSummary(critCount, highCount, reconImbalanced, cuTonnes, auGrams, draftCount)
	actions := buildVerdictActions(run.Alerts, reconImbalanced, draftCount)

	return ShiftVerdict{
		Level:              level,
		Headline:           headline,
		Summary:            summary,
		KeyActions:         actions,
		EstimatedImpactUSD: impactUSD,
		ValuationNote:      note,
	}
}

func buildVerdictHeadline(level VerdictLevel, critCount, highCount, medCount int, reconImbalanced bool, healthScore, assetCount int) string {
	switch level {
	case VerdictCritical:
		switch {
		case critCount > 0 && reconImbalanced:
			return fmt.Sprintf("Critical action required — %d %s & metal imbalance detected", critCount, pluralWord(critCount, "emergency", "emergencies"))
		case critCount > 0:
			return fmt.Sprintf("Critical action required — %d %s need immediate attention", critCount, pluralWord(critCount, "emergency", "emergencies"))
		case reconImbalanced:
			return "Critical action required — major metal imbalance detected"
		default:
			return fmt.Sprintf("Critical action required — site health dropped to %d/100", healthScore)
		}
	case VerdictAttention:
		switch {
		case highCount > 0 && medCount > 0:
			return fmt.Sprintf("Attention needed — %d high and %d medium issues to review", highCount, medCount)
		case highCount > 0:
			return fmt.Sprintf("Attention needed — %d high-priority %s to review", highCount, pluralWord(highCount, "issue", "issues"))
		case medCount > 0:
			return fmt.Sprintf("Attention needed — %d medium-priority %s to review", medCount, pluralWord(medCount, "issue", "issues"))
		case reconImbalanced:
			return "Attention needed — production balance needs review"
		default:
			return fmt.Sprintf("Attention needed — site health at %d/100", healthScore)
		}
	default:
		if assetCount > 0 {
			return fmt.Sprintf("Operations normal — all %d units running within safe limits", assetCount)
		}
		return "Operations normal — site running within safe limits"
	}
}

func buildVerdictSummary(critCount, highCount int, reconImbalanced bool, cuTonnes, auGrams float64, draftCount int) string {
	parts := make([]string, 0, 3)
	if critCount == 0 && highCount == 0 {
		parts = append(parts, "No critical or high-priority alerts were raised across the shift.")
	} else {
		parts = append(parts, fmt.Sprintf("Found %d critical and %d high-priority %s across the shift.", critCount, highCount, pluralWord(critCount+highCount, "alert", "alerts")))
	}

	if reconImbalanced {
		switch {
		case cuTonnes > 0 && auGrams > 0:
			parts = append(parts, fmt.Sprintf("Approximately %.2f t of copper and %.1f g of gold are unaccounted for.", cuTonnes, auGrams))
		case cuTonnes > 0:
			parts = append(parts, fmt.Sprintf("Approximately %.2f t of copper is unaccounted for.", cuTonnes))
		case auGrams > 0:
			parts = append(parts, fmt.Sprintf("Approximately %.1f g of gold is unaccounted for.", auGrams))
		default:
			parts = append(parts, "Production balance is outside normal tolerance.")
		}
	}

	if draftCount > 0 {
		parts = append(parts, fmt.Sprintf("%d draft work %s awaiting supervisor approval.", draftCount, pluralWord(draftCount, "order is", "orders are")))
	}
	return strings.Join(parts, " ")
}

func buildVerdictActions(alerts []Alert, reconImbalanced bool, draftCount int) []string {
	sorted := slices.Clone(alerts)
	slices.SortFunc(sorted, func(a, b Alert) int {
		if c := cmp.Compare(SeverityRank(b.Severity), SeverityRank(a.Severity)); c != 0 {
			return c
		}
		if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})

	actions := make([]string, 0, 3)
	seen := make(map[string]bool, 3)
	for _, a := range sorted {
		if len(actions) >= 3 {
			break
		}
		step := strings.TrimSpace(a.RecommendedAction)
		if step == "" {
			continue
		}
		if a.AssetID != "" {
			step = a.AssetID + ": " + step
		}
		if seen[step] {
			continue
		}
		seen[step] = true
		actions = append(actions, step)
	}

	if reconImbalanced && len(actions) < 3 {
		actions = append(actions, "Review crusher belt scales, automatic samplers, and moisture readings to close the production balance.")
	}
	if draftCount > 0 && len(actions) < 3 {
		actions = append(actions, fmt.Sprintf("Review and approve %d pending draft work %s before dispatch.", draftCount, pluralWord(draftCount, "order", "orders")))
	}
	if len(actions) == 0 {
		actions = append(actions, "No urgent action required — shift ready for normal handover.")
	}
	return actions
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
