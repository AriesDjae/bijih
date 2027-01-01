package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
)

// ValidateFrame verifies required envelope fields and guards against NaN/Inf telemetry corruption.
func ValidateFrame(f TelemetryFrame) error {
	if strings.TrimSpace(f.EventID) == "" {
		return errors.New("telemetry frame missing event_id")
	}
	if strings.TrimSpace(f.AssetID) == "" {
		return errors.New("telemetry frame missing asset_id")
	}
	if strings.TrimSpace(f.ShiftID) == "" {
		return errors.New("telemetry frame missing shift_id")
	}
	if f.Timestamp.IsZero() {
		return errors.New("telemetry frame missing timestamp")
	}
	if f.ReceivedAt.IsZero() {
		return errors.New("telemetry frame missing received_at")
	}
	for name, ptr := range map[string]*float64{
		"payload_tonnes":    f.PayloadTonnes,
		"speed_kmh":         f.SpeedKmh,
		"grade_pct":         f.GradePct,
		"fuel_rate_lph":     f.FuelRateLph,
		"haul_distance_km":  f.HaulDistanceKm,
		"tire_tkph":         f.TireTKPH,
		"fatigue_score":     f.FatigueScore,
		"coolant_temp_c":    f.CoolantTempC,
		"oil_pressure_kpa":  f.OilPressureKPa,
		"vibration_rms_mms": f.VibrationRMSMmS,
		"throughput_tph":    f.ThroughputTph,
		"power_mw":          f.PowerMW,
		"matte_temp_c":      f.MatteTempC,
		"so2_offgas_ppm":    f.SO2OffGasPPM,
	} {
		if ptr != nil && (math.IsNaN(*ptr) || math.IsInf(*ptr, 0)) {
			return fmt.Errorf("telemetry field %s is not finite", name)
		}
	}
	return nil
}

// ValidateMassBalanceInput ensures all integer mass and grade inputs are physically sane.
func ValidateMassBalanceInput(in MassBalanceInput) error {
	if strings.TrimSpace(in.ShiftID) == "" {
		return errors.New("mass balance input missing shift_id")
	}
	if in.PitDispatchOreKg < 0 || in.CrusherBeltScaleOreKg < 0 || in.ConcentratorFeedOreKg < 0 ||
		in.ConcentrateMassKg < 0 || in.TailingMassKg < 0 || in.SmelterFeedConcentrateKg < 0 ||
		in.SmelterCathodeCuKg < 0 || in.FleetFuelLitres < 0 || in.FleetHaulTonneKm < 0 {
		return errors.New("mass balance inputs cannot be negative")
	}
	for name, ppm := range map[string]int64{
		"feed_cu_grade_ppm":        in.FeedCuGradePPM,
		"concentrate_cu_grade_ppm": in.ConcentrateCuGradePPM,
		"tailing_cu_grade_ppm":     in.TailingCuGradePPM,
	} {
		if ppm < 0 || ppm > 1_000_000 {
			return fmt.Errorf("%s out of range [0, 1000000]: %d", name, ppm)
		}
	}
	if in.TargetRecoveryBps < 0 || in.TargetRecoveryBps > 10_000 {
		return fmt.Errorf("target_recovery_bps out of range [0, 10000]: %d", in.TargetRecoveryBps)
	}
	if in.BaselineFuelLPerKtKmBps < 0 {
		return fmt.Errorf("baseline_fuel_l_per_kt_km_bps cannot be negative: %d", in.BaselineFuelLPerKtKmBps)
	}
	for name, bps := range map[string]int64{
		"feed_moisture_bps": in.FeedMoistureBps,
		"conc_moisture_bps": in.ConcMoistureBps,
	} {
		if bps < 0 || bps > 5000 {
			return fmt.Errorf("%s out of range [0, 5000]: %d", name, bps)
		}
	}
	for name, ppb := range map[string]int64{
		"feed_au_grade_ppb":        in.FeedAuGradePPB,
		"concentrate_au_grade_ppb": in.ConcentrateAuGradePPB,
		"tailing_au_grade_ppb":     in.TailingAuGradePPB,
	} {
		if ppb < 0 || ppb > 1_000_000_000 {
			return fmt.Errorf("%s out of range [0, 1000000000]: %d", name, ppb)
		}
	}
	if in.SmelterDoreAuGrams < 0 {
		return fmt.Errorf("smelter_dore_au_grams cannot be negative: %d", in.SmelterDoreAuGrams)
	}
	return nil
}

// DedupKey returns the canonical idempotency key for a telemetry frame.
func DedupKey(assetID, eventID string) string {
	return assetID + "::" + eventID
}

// DeterministicID returns a short, stable hex identifier derived from ordered parts.
func DeterministicID(prefix string, parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			_, _ = h.Write([]byte{'|'})
		}
		_, _ = h.Write([]byte(p))
	}
	sum := hex.EncodeToString(h.Sum(nil))
	return prefix + "-" + sum[:12]
}

// SeverityRank maps severities to descending numeric priority for sorting and scoring.
func SeverityRank(s Severity) int {
	switch s {
	case SeverityCritical:
		return 4
	case SeverityHigh:
		return 3
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 1
	default:
		return 0
	}
}

// ComputeHealthScore calculates a deterministic 0..100 site health score from alerts.
func ComputeHealthScore(alerts []Alert) int {
	score := 100
	for _, a := range alerts {
		switch a.Severity {
		case SeverityCritical:
			score -= 18
		case SeverityHigh:
			score -= 9
		case SeverityMedium:
			score -= 4
		case SeverityLow:
			score -= 1
		}
	}
	if score < 0 {
		return 0
	}
	return score
}

// BpsToPercent formats integer basis points (100 bps = 1.00%) as a float percentage.
func BpsToPercent(bps int64) float64 {
	return float64(bps) / 100.0
}

// Float64Ptr returns a pointer to v.
func Float64Ptr(v float64) *float64 { return &v }

// BoolPtr returns a pointer to v.
func BoolPtr(v bool) *bool { return &v }
