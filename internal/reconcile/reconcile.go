package reconcile

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/rules"
)

const (
	bpsScale                  = 10_000
	fuelKtKmScale             = 100_000
	kgToMgScale               = 1_000_000
	haulageVarianceLimitBps   = 350
	closureErrorLimitBps      = 250
	minCuRecoveryFloorBps     = 8400
	targetRecoveryMaxDropBps  = 300
	fuelDriftAlertThresholdBp = 1800
)

var (
	bigBpsScale      = big.NewInt(bpsScale)
	bigFuelKtKmScale = big.NewInt(fuelKtKmScale)
	bigKgToMgScale   = big.NewInt(kgToMgScale)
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

	// Exact copper mass accounting: 1 kg * 1 ppm = 1 mg.
	feedCuBig := bigMulInt64(in.ConcentratorFeedOreKg, in.FeedCuGradePPM)
	concCuBig := bigMulInt64(in.ConcentrateMassKg, in.ConcentrateCuGradePPM)
	tailCuBig := bigMulInt64(in.TailingMassKg, in.TailingCuGradePPM)

	accountedCuBig := new(big.Int).Add(concCuBig, tailCuBig)
	unaccountedCuBig := new(big.Int).Sub(feedCuBig, accountedCuBig)
	unaccountedAbsBig := new(big.Int).Abs(unaccountedCuBig)

	closureErrorBps := bigScaleDiv(unaccountedAbsBig, bigBpsScale, feedCuBig)
	cuRecoveryBps := bigScaleDiv(concCuBig, bigBpsScale, feedCuBig)

	// Smelter copper recovery: cathode Cu (kg -> mg) / smelter concentrate feed Cu (kg * ppm = mg).
	smelterFeedCuBig := bigMulInt64(in.SmelterFeedConcentrateKg, in.ConcentrateCuGradePPM)
	cathodeCuBig := new(big.Int).Mul(big.NewInt(in.SmelterCathodeCuKg), bigKgToMgScale)
	smelterRecoveryBps := bigScaleDiv(cathodeCuBig, bigBpsScale, smelterFeedCuBig)

	// Haul fleet specific fuel consumption: 100x L/(kt*km) = L * 100,000 / tonne_km.
	fuelLPerKtKmBps := bigScaleDiv(big.NewInt(in.FleetFuelLitres), bigFuelKtKmScale, big.NewInt(in.FleetHaulTonneKm))

	var fuelDriftBps int64
	if in.FleetHaulTonneKm > 0 && in.BaselineFuelLPerKtKmBps > 0 {
		diff := new(big.Int).Sub(big.NewInt(fuelLPerKtKmBps), big.NewInt(in.BaselineFuelLPerKtKmBps))
		fuelDriftBps = bigScaleDiv(diff, bigBpsScale, big.NewInt(in.BaselineFuelLPerKtKmBps))
	}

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
		Balanced:                haulageVarianceBps <= haulageVarianceLimitBps && closureErrorBps <= closureErrorLimitBps,
		Alerts:                  make([]domain.Alert, 0),
	}

	// BIJIH013: Pit-to-Crusher Haulage Tonnage Variance (> 3.50%)
	if haulageVarianceBps > haulageVarianceLimitBps {
		if alert, ok := buildReconcileAlert(
			"BIJIH013",
			"CRUSHER-BELT-01",
			"MINE-CRUSH-BELT01",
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
			"CONC-MASSBAL-01",
			"PLANT-CONC-MB01",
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
				"CONC-FLOT-01",
				"PLANT-CONC-FLOT01",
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
			"MINE-PIT-FLEET",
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

func bigMulInt64(a, b int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
}

func bigScaleDiv(num, scale, den *big.Int) int64 {
	if den == nil || den.Sign() == 0 {
		return 0
	}
	prod := new(big.Int).Mul(num, scale)
	q := new(big.Int).Quo(prod, den)
	return bigToInt64Clamped(q)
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
