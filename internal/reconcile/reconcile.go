package reconcile

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/rules"
)

const (
	bpsScale                  = 10_000
	fuelKtKmScale             = 100_000
	kgToMgScale               = 1_000_000
	gramToUgScale             = 1_000_000
	haulageVarianceLimitBps   = 350
	closureErrorLimitBps      = 250
	minCuRecoveryFloorBps     = 8400
	targetRecoveryMaxDropBps  = 300
	fuelDriftAlertThresholdBp = 1800
	minSmelterRecoveryBps     = 9550
	solidsClosureLimitBps     = 200
	auClosureLimitBps         = 300
)

var (
	bigBpsScale      = big.NewInt(bpsScale)
	bigFuelKtKmScale = big.NewInt(fuelKtKmScale)
	bigKgToMgScale   = big.NewInt(kgToMgScale)
	bigGramToUgScale = big.NewInt(gramToUgScale)
)

// Reconcile executes exact integer metallurgical mass-balance and fleet fuel-efficiency
// reconciliation using arbitrary-precision big.Int intermediate arithmetic to eliminate
// floating-point drift and int64 multiplication overflow.
func Reconcile(in domain.MassBalanceInput) (domain.MassBalanceReport, error) {
	if err := domain.ValidateMassBalanceInput(in); err != nil {
		return domain.MassBalanceReport{}, err
	}

	haulageVarianceKg := in.PitDispatchOreKg - in.CrusherBeltScaleOreKg
	haulageVarAbs := new(big.Int).Abs(big.NewInt(haulageVarianceKg))
	haulageVarianceBps := bigScaleDiv(haulageVarAbs, bigBpsScale, big.NewInt(in.PitDispatchOreKg))

	// Dry tonnage conversion (WMT -> DMT); when moisture is 0, DryKg == WetKg.
	feedDryFactor := big.NewInt(bpsScale - in.FeedMoistureBps)
	concDryFactor := big.NewInt(bpsScale - in.ConcMoistureBps)
	feedDryOreBig := bigScaleDivBig(big.NewInt(in.ConcentratorFeedOreKg), feedDryFactor, bigBpsScale)
	concDryBig := bigScaleDivBig(big.NewInt(in.ConcentrateMassKg), concDryFactor, bigBpsScale)
	tailDryBig := big.NewInt(in.TailingMassKg)

	// Exact copper mass accounting on dry tonnage: 1 kg * 1 ppm = 1 mg.
	feedCuBig := new(big.Int).Mul(feedDryOreBig, big.NewInt(in.FeedCuGradePPM))
	concCuBig := new(big.Int).Mul(concDryBig, big.NewInt(in.ConcentrateCuGradePPM))
	tailCuBig := new(big.Int).Mul(tailDryBig, big.NewInt(in.TailingCuGradePPM))

	accountedCuBig := new(big.Int).Add(concCuBig, tailCuBig)
	unaccountedCuBig := new(big.Int).Sub(feedCuBig, accountedCuBig)
	unaccountedAbsBig := new(big.Int).Abs(unaccountedCuBig)

	closureErrorBps := bigScaleDiv(unaccountedAbsBig, bigBpsScale, feedCuBig)
	cuRecoveryBps := bigScaleDiv(concCuBig, bigBpsScale, feedCuBig)

	// Smelter copper recovery on dry smelter concentrate feed.
	smelterDryFeedBig := bigScaleDivBig(big.NewInt(in.SmelterFeedConcentrateKg), concDryFactor, bigBpsScale)
	smelterFeedCuBig := new(big.Int).Mul(smelterDryFeedBig, big.NewInt(in.ConcentrateCuGradePPM))
	cathodeCuBig := new(big.Int).Mul(big.NewInt(in.SmelterCathodeCuKg), bigKgToMgScale)
	smelterRecoveryBps := bigScaleDiv(cathodeCuBig, bigBpsScale, smelterFeedCuBig)

	// Exact gold (Au) mass accounting in micrograms: 1 kg * 1 ppb = 1 ug.
	feedAuBig := new(big.Int).Mul(feedDryOreBig, big.NewInt(in.FeedAuGradePPB))
	concAuBig := new(big.Int).Mul(concDryBig, big.NewInt(in.ConcentrateAuGradePPB))
	tailAuBig := new(big.Int).Mul(tailDryBig, big.NewInt(in.TailingAuGradePPB))
	accountedAuBig := new(big.Int).Add(concAuBig, tailAuBig)
	unaccountedAuBig := new(big.Int).Sub(feedAuBig, accountedAuBig)
	unaccountedAuAbsBig := new(big.Int).Abs(unaccountedAuBig)
	auRecoveryBps := bigScaleDiv(concAuBig, bigBpsScale, feedAuBig)
	auClosureErrorBps := bigScaleDiv(unaccountedAuAbsBig, bigBpsScale, feedAuBig)

	smelterFeedAuBig := new(big.Int).Mul(smelterDryFeedBig, big.NewInt(in.ConcentrateAuGradePPB))
	doreAuBig := new(big.Int).Mul(big.NewInt(in.SmelterDoreAuGrams), bigGramToUgScale)
	smelterAuRecoveryBps := bigScaleDiv(doreAuBig, bigBpsScale, smelterFeedAuBig)

	// Solids mass conservation across dry streams and stockpile inventory delta.
	accountedSolidsBig := new(big.Int).Add(concDryBig, tailDryBig)
	accountedSolidsBig.Add(accountedSolidsBig, big.NewInt(in.StockpileDeltaKg))
	solidsGapBig := new(big.Int).Abs(new(big.Int).Sub(feedDryOreBig, accountedSolidsBig))
	solidsClosureErrorBps := bigScaleDiv(solidsGapBig, bigBpsScale, feedDryOreBig)

	// Haul fleet specific fuel consumption: 100x L/(kt*km) = L * 100,000 / tonne_km.
	fuelLPerKtKmBps := bigScaleDiv(big.NewInt(in.FleetFuelLitres), bigFuelKtKmScale, big.NewInt(in.FleetHaulTonneKm))

	var fuelDriftBps int64
	if in.FleetHaulTonneKm > 0 && in.BaselineFuelLPerKtKmBps > 0 {
		diff := new(big.Int).Sub(big.NewInt(fuelLPerKtKmBps), big.NewInt(in.BaselineFuelLPerKtKmBps))
		fuelDriftBps = bigScaleDiv(diff, bigBpsScale, big.NewInt(in.BaselineFuelLPerKtKmBps))
	}

	smelterRecBreach := in.SmelterFeedConcentrateKg > 0 && smelterRecoveryBps < minSmelterRecoveryBps
	solidsBreach := feedDryOreBig.Sign() > 0 && solidsClosureErrorBps > solidsClosureLimitBps
	auBreach := feedAuBig.Sign() > 0 && auClosureErrorBps > auClosureLimitBps
	bijih018Triggered := smelterRecBreach || solidsBreach || auBreach

	report := domain.MassBalanceReport{
		ShiftID:                 in.ShiftID,
		MeasuredAt:              in.MeasuredAt,
		PitDispatchOreKg:        in.PitDispatchOreKg,
		CrusherBeltScaleOreKg:   in.CrusherBeltScaleOreKg,
		HaulageVarianceKg:       haulageVarianceKg,
		HaulageVarianceBps:      haulageVarianceBps,
		FeedCuMg:                bigToInt64Clamped(feedCuBig),
		ConcentrateCuMg:         bigToInt64Clamped(concCuBig),
		TailingCuMg:             bigToInt64Clamped(tailCuBig),
		AccountedCuMg:           bigToInt64Clamped(accountedCuBig),
		UnaccountedCuMg:         bigToInt64Clamped(unaccountedCuBig),
		ClosureErrorBps:         closureErrorBps,
		CuRecoveryBps:           cuRecoveryBps,
		TargetRecoveryBps:       in.TargetRecoveryBps,
		SmelterRecoveryBps:      smelterRecoveryBps,
		FuelLPerKtKmBps:         fuelLPerKtKmBps,
		BaselineFuelLPerKtKmBps: in.BaselineFuelLPerKtKmBps,
		FuelDriftBps:            fuelDriftBps,
		FeedDryOreKg:            bigToInt64Clamped(feedDryOreBig),
		ConcentrateDryKg:        bigToInt64Clamped(concDryBig),
		TailingDryKg:            bigToInt64Clamped(tailDryBig),
		StockpileDeltaKg:        in.StockpileDeltaKg,
		SolidsClosureErrorBps:   solidsClosureErrorBps,
		FeedAuUg:                bigToInt64Clamped(feedAuBig),
		ConcentrateAuUg:         bigToInt64Clamped(concAuBig),
		TailingAuUg:             bigToInt64Clamped(tailAuBig),
		UnaccountedAuUg:         bigToInt64Clamped(unaccountedAuBig),
		AuRecoveryBps:           auRecoveryBps,
		AuClosureErrorBps:       auClosureErrorBps,
		SmelterAuRecoveryBps:    smelterAuRecoveryBps,
		Balanced:                haulageVarianceBps <= haulageVarianceLimitBps && closureErrorBps <= closureErrorLimitBps && !bijih018Triggered,
		Alerts:                  make([]domain.Alert, 0),
	}

	// BIJIH013: Pit-to-Crusher Haulage Tonnage Variance (> 3.50%)
	if haulageVarianceBps > haulageVarianceLimitBps {
		if alert, ok := buildReconcileAlert(
			"BIJIH013",
			"CR-PRI-01",
			"SITE-CRUSH-PRI-01",
			domain.ZoneCrushing,
			in.ShiftID,
			in.MeasuredAt,
			fmt.Sprintf("Shift %s pit-to-crusher haulage variance %.2f%% (%d kg) exceeded 3.50%% limit", in.ShiftID, domain.BpsToPercent(haulageVarianceBps), haulageVarianceKg),
			"haulage_variance_pct",
			domain.BpsToPercent(haulageVarianceBps),
			domain.BpsToPercent(haulageVarianceLimitBps),
			"%",
			map[string]string{
				"pit_dispatch_ore_kg":       strconv.FormatInt(in.PitDispatchOreKg, 10),
				"crusher_belt_scale_ore_kg": strconv.FormatInt(in.CrusherBeltScaleOreKg, 10),
				"haulage_variance_kg":       strconv.FormatInt(haulageVarianceKg, 10),
				"haulage_variance_bps":      strconv.FormatInt(haulageVarianceBps, 10),
			},
		); ok {
			report.Alerts = append(report.Alerts, alert)
		}
	}

	// BIJIH014: Copper Mass-Balance Closure Error (> 2.50%)
	if closureErrorBps > closureErrorLimitBps {
		if alert, ok := buildReconcileAlert(
			"BIJIH014",
			"ML-FLOT-01",
			"SITE-MILL-FLOT-01",
			domain.ZoneConcentrator,
			in.ShiftID,
			in.MeasuredAt,
			fmt.Sprintf("Shift %s copper mass-balance closure error %.2f%% exceeded 2.50%% limit", in.ShiftID, domain.BpsToPercent(closureErrorBps)),
			"cu_closure_error_pct",
			domain.BpsToPercent(closureErrorBps),
			domain.BpsToPercent(closureErrorLimitBps),
			"%",
			map[string]string{
				"feed_cu_mg":        feedCuBig.String(),
				"concentrate_cu_mg": concCuBig.String(),
				"tailing_cu_mg":     tailCuBig.String(),
				"unaccounted_cu_mg": unaccountedCuBig.String(),
				"closure_error_bps": strconv.FormatInt(closureErrorBps, 10),
			},
		); ok {
			report.Alerts = append(report.Alerts, alert)
		}
	}

	// BIJIH015: Concentrator Copper Recovery Drop (< 84.00% or > 3.00% below target)
	if feedCuBig.Sign() > 0 {
		belowFloor := cuRecoveryBps < minCuRecoveryFloorBps
		belowTarget := in.TargetRecoveryBps > 0 && cuRecoveryBps < in.TargetRecoveryBps-targetRecoveryMaxDropBps
		if belowFloor || belowTarget {
			thresholdBps := int64(minCuRecoveryFloorBps)
			if belowTarget && in.TargetRecoveryBps-targetRecoveryMaxDropBps > thresholdBps {
				thresholdBps = in.TargetRecoveryBps - targetRecoveryMaxDropBps
			}
			if alert, ok := buildReconcileAlert(
				"BIJIH015",
				"ML-FLOT-01",
				"SITE-MILL-FLOT-01",
				domain.ZoneConcentrator,
				in.ShiftID,
				in.MeasuredAt,
				fmt.Sprintf("Shift %s concentrator copper recovery %.2f%% fell below %.2f%% threshold (target %.2f%%)", in.ShiftID, domain.BpsToPercent(cuRecoveryBps), domain.BpsToPercent(thresholdBps), domain.BpsToPercent(in.TargetRecoveryBps)),
				"cu_recovery_pct",
				domain.BpsToPercent(cuRecoveryBps),
				domain.BpsToPercent(thresholdBps),
				"%",
				map[string]string{
					"cu_recovery_bps":     strconv.FormatInt(cuRecoveryBps, 10),
					"target_recovery_bps": strconv.FormatInt(in.TargetRecoveryBps, 10),
					"feed_cu_mg":          feedCuBig.String(),
					"concentrate_cu_mg":   concCuBig.String(),
				},
			); ok {
				report.Alerts = append(report.Alerts, alert)
			}
		}
	}

	// BIJIH016: Haul Fleet Specific Fuel Consumption Drift (>= +18.0% above baseline)
	if in.BaselineFuelLPerKtKmBps > 0 && fuelDriftBps >= fuelDriftAlertThresholdBp {
		if alert, ok := buildReconcileAlert(
			"BIJIH016",
			"HAUL-FLEET",
			"SITE-PIT-FLEET",
			domain.ZoneOpenPit,
			in.ShiftID,
			in.MeasuredAt,
			fmt.Sprintf("Shift %s haul fleet specific fuel consumption drifted +%.2f%% above baseline (threshold >= +18.00%%)", in.ShiftID, domain.BpsToPercent(fuelDriftBps)),
			"fleet_fuel_drift_pct",
			domain.BpsToPercent(fuelDriftBps),
			domain.BpsToPercent(fuelDriftAlertThresholdBp),
			"%",
			map[string]string{
				"fuel_l_per_kt_km_bps":          strconv.FormatInt(fuelLPerKtKmBps, 10),
				"baseline_fuel_l_per_kt_km_bps": strconv.FormatInt(in.BaselineFuelLPerKtKmBps, 10),
				"fuel_drift_bps":                strconv.FormatInt(fuelDriftBps, 10),
				"fleet_fuel_litres":             strconv.FormatInt(in.FleetFuelLitres, 10),
				"fleet_haul_tonne_km":           strconv.FormatInt(in.FleetHaulTonneKm, 10),
			},
		); ok {
			report.Alerts = append(report.Alerts, alert)
		}
	}

	// BIJIH018: Smelter Recovery (< 95.50%), Solids Conservation (> 2.00%), or Gold Closure (> 3.00%)
	if bijih018Triggered {
		var reasons []string
		metric := "au_closure_error_pct"
		observed := domain.BpsToPercent(auClosureErrorBps)
		threshold := domain.BpsToPercent(auClosureLimitBps)
		if smelterRecBreach {
			reasons = append(reasons, fmt.Sprintf("smelter cathode Cu recovery %.2f%% fell below 95.50%%", domain.BpsToPercent(smelterRecoveryBps)))
			metric = "smelter_cu_recovery_pct"
			observed = domain.BpsToPercent(smelterRecoveryBps)
			threshold = domain.BpsToPercent(minSmelterRecoveryBps)
		}
		if solidsBreach {
			reasons = append(reasons, fmt.Sprintf("dry solids conservation error %.2f%% exceeded 2.00%%", domain.BpsToPercent(solidsClosureErrorBps)))
			if !smelterRecBreach {
				metric = "solids_closure_error_pct"
				observed = domain.BpsToPercent(solidsClosureErrorBps)
				threshold = domain.BpsToPercent(solidsClosureLimitBps)
			}
		}
		if auBreach {
			reasons = append(reasons, fmt.Sprintf("gold (Au) closure error %.2f%% exceeded 3.00%%", domain.BpsToPercent(auClosureErrorBps)))
		}
		if alert, ok := buildReconcileAlert(
			"BIJIH018",
			"SM-FF-01",
			"SITE-SMELT-FF-01",
			domain.ZoneSmelter,
			in.ShiftID,
			in.MeasuredAt,
			fmt.Sprintf("Shift %s smelter/mass-balance breach: %s", in.ShiftID, strings.Join(reasons, "; ")),
			metric,
			observed,
			threshold,
			"%",
			map[string]string{
				"smelter_recovery_bps":     strconv.FormatInt(smelterRecoveryBps, 10),
				"solids_closure_error_bps": strconv.FormatInt(solidsClosureErrorBps, 10),
				"au_closure_error_bps":     strconv.FormatInt(auClosureErrorBps, 10),
				"feed_dry_ore_kg":          feedDryOreBig.String(),
				"feed_au_ug":               feedAuBig.String(),
				"unaccounted_au_ug":        unaccountedAuBig.String(),
			},
		); ok {
			report.Alerts = append(report.Alerts, alert)
		}
	}

	return report, nil
}

func buildReconcileAlert(
	ruleID, assetID, funcLoc string,
	zone domain.SiteZone,
	shiftID string,
	ts time.Time,
	msg, metric string,
	observed, threshold float64,
	unit string,
	evidence map[string]string,
) (domain.Alert, bool) {
	meta, ok := rules.Lookup(ruleID)
	if !ok {
		return domain.Alert{}, false
	}
	return domain.Alert{
		ID:                 domain.DeterministicID("ALT", meta.ID, assetID, shiftID),
		RuleID:             meta.ID,
		RuleTitle:          meta.Title,
		Category:           meta.Category,
		Severity:           meta.Severity,
		AssetID:            assetID,
		FunctionalLocation: funcLoc,
		Zone:               zone,
		ShiftID:            shiftID,
		EventID:            shiftID,
		Timestamp:          ts,
		Message:            msg,
		MetricName:         metric,
		ObservedValue:      observed,
		ThresholdValue:     threshold,
		Unit:               unit,
		RecommendedAction:  meta.RecommendedAction,
		Evidence:           evidence,
	}, true
}

func bigScaleDivBig(num, scale, den *big.Int) *big.Int {
	if den == nil || den.Sign() == 0 {
		return new(big.Int)
	}
	prod := new(big.Int).Mul(num, scale)
	return new(big.Int).Quo(prod, den)
}

func bigScaleDiv(num, scale, den *big.Int) int64 {
	return bigToInt64Clamped(bigScaleDivBig(num, scale, den))
}

func bigToInt64Clamped(v *big.Int) int64 {
	if v.IsInt64() {
		return v.Int64()
	}
	if v.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}
