package rules

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

const (
	cooldownWindow           = 10 * time.Minute
	defaultBaselineKWhPerT   = 12.5
	fatigueScoreThreshold    = 85.0
	overspeedKmhThreshold    = 35.0
	downgradePctThreshold    = -6.0
	loadedPayloadThreshold   = 180.0
	so2OffGasPPMThreshold    = 250.0
	heartbeatTimeoutSeconds  = 180.0
	vibrationEWMAAlpha       = 0.35
	vibrationEWMAThreshold   = 7.5
	vibrationSlopeWindow     = 5
	vibrationSlopeThreshold  = 0.4
	vibrationSlopeLatestMin  = 5.5
	coolantCriticalTempC     = 108.0
	coolantSustainedTempC    = 102.0
	coolantSustainedStreak   = 3
	tireTKPHThreshold        = 1150.0
	sagMinThroughputTph      = 500.0
	sagSpecificEnergyOverPct = 0.20
	oilPressureCollapseKPa   = 180.0
	duplicateBurstThreshold  = 5
	frozenPLCSampleThreshold = 6
	frozenPLCEpsilon         = 1e-9
	clockSkewThreshold       = 120 * time.Second
	floatCompareEps          = 1e-9
)

// Engine evaluates telemetry streams deterministically against BIJIH001-BIJIH012.
// Engine is immutable after construction and safe for concurrent EvaluateStream calls.
type Engine struct {
	assetsByID map[string]domain.Asset
}

// NewEngine creates a rule evaluation engine preloaded with the asset registry.
func NewEngine(assets []domain.Asset) *Engine {
	byID := make(map[string]domain.Asset, len(assets))
	for _, a := range assets {
		if a.ID == "" {
			continue
		}
		byID[a.ID] = a
	}
	return &Engine{assetsByID: byID}
}

type cooldownKey struct {
	assetID string
	ruleID  string
}

type assetState struct {
	asset             domain.Asset
	framesSeen        int
	lastSeen          time.Time
	hasPrevTime       bool
	prevTimestamp     time.Time
	hasVibEWMA        bool
	vibEWMA           float64
	vibWindow         []float64
	highCoolantStreak int
	hasFrozenVib      bool
	lastFrozenVib     float64
	frozenVibCount    int

	latestVibration *float64
	latestCoolant   *float64
	latestTireTKPH  *float64
	latestSO2PPM    *float64
}

// EvaluateStream evaluates a copy of frames in deterministic order against BIJIH001-BIJIH012,
// applying a 10-minute per-(asset, rule) cooldown, and returns all emitted alerts and
// per-asset health summaries sorted by Asset.ID.
func (e *Engine) EvaluateStream(frames []domain.TelemetryFrame, duplicatesDropped int) ([]domain.Alert, []domain.AssetHealthSummary) {
	sorted := slices.Clone(frames)
	slices.SortFunc(sorted, compareFrames)

	states := make(map[string]*assetState, len(e.assetsByID))
	for id, asset := range e.assetsByID {
		states[id] = &assetState{asset: asset}
	}

	alerts := make([]domain.Alert, 0)
	alertsByAsset := make(map[string][]domain.Alert, len(states))
	lastFired := make(map[cooldownKey]time.Time)

	emit := func(ruleID string, f domain.TelemetryFrame, asset domain.Asset, msg, metric string, observed, threshold float64, unit string, evidence map[string]string) {
		key := cooldownKey{assetID: f.AssetID, ruleID: ruleID}
		if prev, ok := lastFired[key]; ok && f.Timestamp.Sub(prev) < cooldownWindow {
			return
		}
		meta, ok := Lookup(ruleID)
		if !ok {
			return
		}
		zone := f.Zone
		if zone == "" {
			zone = asset.Zone
		}
		alert := domain.Alert{
			ID:                 domain.DeterministicID("ALT", ruleID, f.AssetID, f.EventID),
			RuleID:             meta.ID,
			RuleTitle:          meta.Title,
			Category:           meta.Category,
			Severity:           meta.Severity,
			AssetID:            f.AssetID,
			FunctionalLocation: asset.FunctionalLocation,
			Zone:               zone,
			ShiftID:            f.ShiftID,
			EventID:            f.EventID,
			Timestamp:          f.Timestamp,
			Message:            msg,
			MetricName:         metric,
			ObservedValue:      observed,
			ThresholdValue:     threshold,
			Unit:               unit,
			RecommendedAction:  meta.RecommendedAction,
			Evidence:           evidence,
		}
		lastFired[key] = f.Timestamp
		alerts = append(alerts, alert)
		alertsByAsset[f.AssetID] = append(alertsByAsset[f.AssetID], alert)
	}

	for _, f := range sorted {
		st, ok := states[f.AssetID]
		if !ok {
			st = &assetState{
				asset: domain.Asset{
					ID:   f.AssetID,
					Name: f.AssetID,
					Kind: f.AssetKind,
					Zone: f.Zone,
				},
			}
			states[f.AssetID] = st
		}

		st.framesSeen++
		st.lastSeen = f.Timestamp

		if isFinitePtr(f.VibrationRMSMmS) {
			st.latestVibration = domain.Float64Ptr(*f.VibrationRMSMmS)
		}
		if isFinitePtr(f.CoolantTempC) {
			st.latestCoolant = domain.Float64Ptr(*f.CoolantTempC)
		}
		if isFinitePtr(f.TireTKPH) {
			st.latestTireTKPH = domain.Float64Ptr(*f.TireTKPH)
		}
		if isFinitePtr(f.SO2OffGasPPM) {
			st.latestSO2PPM = domain.Float64Ptr(*f.SO2OffGasPPM)
		}

		// BIJIH001: Cabin Micro-Sleep / Severe Operator Fatigue
		microsleep := f.Microsleep != nil && *f.Microsleep
		highFatigue := isFinitePtr(f.FatigueScore) && *f.FatigueScore >= fatigueScoreThreshold
		if microsleep || highFatigue {
			ev := map[string]string{
				"microsleep": strconv.FormatBool(microsleep),
			}
			if isFinitePtr(f.FatigueScore) {
				ev["fatigue_score"] = formatFloat(*f.FatigueScore)
			}
			if microsleep {
				msg := fmt.Sprintf("Asset %s detected cabin micro-sleep event", f.AssetID)
				if highFatigue {
					msg = fmt.Sprintf("Asset %s detected cabin micro-sleep with severe fatigue score %.1f", f.AssetID, *f.FatigueScore)
				}
				emit("BIJIH001", f, st.asset, msg, "microsleep", 1, 1, "event", ev)
			} else {
				msg := fmt.Sprintf("Asset %s operator fatigue score %.1f reached threshold %.1f", f.AssetID, *f.FatigueScore, fatigueScoreThreshold)
				emit("BIJIH001", f, st.asset, msg, "fatigue_score", *f.FatigueScore, fatigueScoreThreshold, "score", ev)
			}
		}

		// BIJIH002: Haul Truck Overspeed on Loaded Downgrade
		if isFinitePtr(f.SpeedKmh) && isFinitePtr(f.GradePct) && isFinitePtr(f.PayloadTonnes) {
			if *f.SpeedKmh > overspeedKmhThreshold && *f.GradePct <= downgradePctThreshold && *f.PayloadTonnes >= loadedPayloadThreshold {
				ev := map[string]string{
					"speed_kmh":      formatFloat(*f.SpeedKmh),
					"grade_pct":      formatFloat(*f.GradePct),
					"payload_tonnes": formatFloat(*f.PayloadTonnes),
				}
				msg := fmt.Sprintf("Asset %s overspeed %.1f km/h on %.1f%% downgrade with %.1f t payload", f.AssetID, *f.SpeedKmh, *f.GradePct, *f.PayloadTonnes)
				emit("BIJIH002", f, st.asset, msg, "speed_kmh", *f.SpeedKmh, overspeedKmhThreshold, "km/h", ev)
			}
		}

		// BIJIH003: Smelter Off-Gas SO2 Threshold Breach
		if isFinitePtr(f.SO2OffGasPPM) && *f.SO2OffGasPPM >= so2OffGasPPMThreshold {
			ev := map[string]string{
				"so2_offgas_ppm": formatFloat(*f.SO2OffGasPPM),
			}
			msg := fmt.Sprintf("Asset %s off-gas SO2 concentration %.1f ppm breached threshold %.1f ppm", f.AssetID, *f.SO2OffGasPPM, so2OffGasPPMThreshold)
			emit("BIJIH003", f, st.asset, msg, "so2_offgas_ppm", *f.SO2OffGasPPM, so2OffGasPPMThreshold, "ppm", ev)
		}

		// BIJIH004: Active Asset Heartbeat Timeout / Stale Telemetry
		if st.hasPrevTime && !f.Timestamp.IsZero() && !st.prevTimestamp.IsZero() {
			gap := f.Timestamp.Sub(st.prevTimestamp)
			if gap.Seconds() > heartbeatTimeoutSeconds {
				ev := map[string]string{
					"previous_timestamp": st.prevTimestamp.UTC().Format(time.RFC3339),
					"current_timestamp":  f.Timestamp.UTC().Format(time.RFC3339),
					"gap_seconds":        formatFloat(gap.Seconds()),
				}
				msg := fmt.Sprintf("Asset %s telemetry gap %.1fs exceeded heartbeat timeout %.0fs", f.AssetID, gap.Seconds(), heartbeatTimeoutSeconds)
				emit("BIJIH004", f, st.asset, msg, "heartbeat_gap_s", gap.Seconds(), heartbeatTimeoutSeconds, "s", ev)
			}
		}
		if !f.Timestamp.IsZero() {
			st.prevTimestamp = f.Timestamp
			st.hasPrevTime = true
		}

		// BIJIH005: Bearing Vibration Degradation Ramp
		if isFinitePtr(f.VibrationRMSMmS) {
			v := *f.VibrationRMSMmS
			if !st.hasVibEWMA {
				st.vibEWMA = v
				st.hasVibEWMA = true
			} else {
				st.vibEWMA = vibrationEWMAAlpha*v + (1.0-vibrationEWMAAlpha)*st.vibEWMA
			}
			st.vibWindow = append(st.vibWindow, v)
			if len(st.vibWindow) > vibrationSlopeWindow {
				st.vibWindow = st.vibWindow[len(st.vibWindow)-vibrationSlopeWindow:]
			}

			ewmaBreached := st.vibEWMA >= vibrationEWMAThreshold
			slope := 0.0
			hasSlope := len(st.vibWindow) == vibrationSlopeWindow
			slopeBreached := false
			if hasSlope {
				slope = linearSlope5(st.vibWindow)
				slopeBreached = slope >= vibrationSlopeThreshold-floatCompareEps && v >= vibrationSlopeLatestMin
			}

			if ewmaBreached || slopeBreached {
				ev := map[string]string{
					"latest_vibration_mms": formatFloat(v),
					"vibration_ewma_mms":   formatFloat(st.vibEWMA),
				}
				if hasSlope {
					ev["vibration_slope_mms_per_sample"] = formatFloat(slope)
				}
				if ewmaBreached {
					msg := fmt.Sprintf("Asset %s bearing vibration EWMA %.2f mm/s reached threshold %.2f mm/s (latest %.2f mm/s)", f.AssetID, st.vibEWMA, vibrationEWMAThreshold, v)
					emit("BIJIH005", f, st.asset, msg, "vibration_ewma_mms", st.vibEWMA, vibrationEWMAThreshold, "mm/s", ev)
				} else {
					msg := fmt.Sprintf("Asset %s bearing vibration slope %.2f mm/s/sample >= %.2f with latest %.2f mm/s", f.AssetID, slope, vibrationSlopeThreshold, v)
					emit("BIJIH005", f, st.asset, msg, "vibration_slope_mms_per_sample", slope, vibrationSlopeThreshold, "mm/s/sample", ev)
				}
			}
		}

		// BIJIH006: Engine Coolant Thermal Runaway
		if isFinitePtr(f.CoolantTempC) {
			temp := *f.CoolantTempC
			if temp >= coolantSustainedTempC {
				st.highCoolantStreak++
			} else {
				st.highCoolantStreak = 0
			}
			if temp >= coolantCriticalTempC || st.highCoolantStreak >= coolantSustainedStreak {
				ev := map[string]string{
					"coolant_temp_c":            formatFloat(temp),
					"consecutive_high_readings": strconv.Itoa(st.highCoolantStreak),
				}
				threshold := coolantSustainedTempC
				msg := fmt.Sprintf("Asset %s engine coolant remained >= %.1f C for %d consecutive readings (latest %.1f C)", f.AssetID, coolantSustainedTempC, st.highCoolantStreak, temp)
				if temp >= coolantCriticalTempC {
					threshold = coolantCriticalTempC
					msg = fmt.Sprintf("Asset %s engine coolant temperature %.1f C reached runaway threshold %.1f C", f.AssetID, temp, coolantCriticalTempC)
				}
				emit("BIJIH006", f, st.asset, msg, "coolant_temp_c", temp, threshold, "C", ev)
			}
		}

		// BIJIH007: Ultra-Class Tire TKPH Thermal Overload
		if isFinitePtr(f.TireTKPH) && *f.TireTKPH >= tireTKPHThreshold {
			ev := map[string]string{
				"tire_tkph": formatFloat(*f.TireTKPH),
			}
			msg := fmt.Sprintf("Asset %s tire thermal index %.1f TKPH reached overload threshold %.0f TKPH", f.AssetID, *f.TireTKPH, tireTKPHThreshold)
			emit("BIJIH007", f, st.asset, msg, "tire_tkph", *f.TireTKPH, tireTKPHThreshold, "TKPH", ev)
		}

		// BIJIH008: SAG Mill Specific Energy Anomaly
		if (st.asset.Kind == domain.AssetSAGMill || f.AssetKind == domain.AssetSAGMill) &&
			isFinitePtr(f.PowerMW) && isFinitePtr(f.ThroughputTph) && *f.ThroughputTph > sagMinThroughputTph {
			baseline := st.asset.BaselineKWhPerT
			if baseline <= 0 {
				baseline = defaultBaselineKWhPerT
			}
			specificEnergy := (*f.PowerMW * 1000.0) / (*f.ThroughputTph)
			threshold := baseline * (1.0 + sagSpecificEnergyOverPct)
			if specificEnergy >= threshold-floatCompareEps {
				pctAbove := ((specificEnergy - baseline) / baseline) * 100.0
				ev := map[string]string{
					"specific_energy_kwh_per_t": formatFloat(specificEnergy),
					"baseline_kwh_per_t":        formatFloat(baseline),
					"power_mw":                  formatFloat(*f.PowerMW),
					"throughput_tph":            formatFloat(*f.ThroughputTph),
					"pct_above_baseline":        formatFloat(pctAbove),
				}
				msg := fmt.Sprintf("Asset %s SAG mill specific energy %.2f kWh/t exceeded baseline %.2f kWh/t by %.1f%%", f.AssetID, specificEnergy, baseline, pctAbove)
				emit("BIJIH008", f, st.asset, msg, "specific_energy_kwh_per_t", specificEnergy, threshold, "kWh/t", ev)
			}
		}

		// BIJIH009: Engine / Hydraulic Oil Pressure Collapse
		if f.Running && isFinitePtr(f.OilPressureKPa) && *f.OilPressureKPa <= oilPressureCollapseKPa {
			ev := map[string]string{
				"oil_pressure_kpa": formatFloat(*f.OilPressureKPa),
				"running":          "true",
			}
			msg := fmt.Sprintf("Asset %s oil pressure collapsed to %.1f kPa while running (threshold <= %.0f kPa)", f.AssetID, *f.OilPressureKPa, oilPressureCollapseKPa)
			emit("BIJIH009", f, st.asset, msg, "oil_pressure_kpa", *f.OilPressureKPa, oilPressureCollapseKPa, "kPa", ev)
		}

		// BIJIH011: Frozen PLC / Stuck-at-Constant Sensor Register
		if !f.Running {
			st.frozenVibCount = 0
			st.hasFrozenVib = false
		} else if isFinitePtr(f.VibrationRMSMmS) {
			v := *f.VibrationRMSMmS
			if math.Abs(v) < frozenPLCEpsilon {
				st.frozenVibCount = 0
				st.hasFrozenVib = false
			} else if st.hasFrozenVib && math.Abs(v-st.lastFrozenVib) < frozenPLCEpsilon {
				st.frozenVibCount++
			} else {
				st.lastFrozenVib = v
				st.hasFrozenVib = true
				st.frozenVibCount = 1
			}
			if st.frozenVibCount >= frozenPLCSampleThreshold {
				ev := map[string]string{
					"stuck_value_mms":     formatFloat(v),
					"consecutive_samples": strconv.Itoa(st.frozenVibCount),
				}
				msg := fmt.Sprintf("Asset %s vibration register frozen at %.4f mm/s for %d consecutive running samples", f.AssetID, v, st.frozenVibCount)
				emit("BIJIH011", f, st.asset, msg, "frozen_vibration_samples", float64(st.frozenVibCount), float64(frozenPLCSampleThreshold), "samples", ev)
			}
		}

		// BIJIH012: Edge-to-HQ Clock Skew Drift
		if !f.BufferedReplay && !f.ReceivedAt.IsZero() && !f.Timestamp.IsZero() {
			signedSkew := f.ReceivedAt.Sub(f.Timestamp)
			absSkew := signedSkew
			if absSkew < 0 {
				absSkew = -absSkew
			}
			if absSkew > clockSkewThreshold {
				ev := map[string]string{
					"timestamp":           f.Timestamp.UTC().Format(time.RFC3339),
					"received_at":         f.ReceivedAt.UTC().Format(time.RFC3339),
					"signed_skew_seconds": formatFloat(signedSkew.Seconds()),
				}
				msg := fmt.Sprintf("Asset %s live telemetry clock skew %.1fs exceeded %.0fs drift limit", f.AssetID, absSkew.Seconds(), clockSkewThreshold.Seconds())
				emit("BIJIH012", f, st.asset, msg, "clock_skew_s", absSkew.Seconds(), clockSkewThreshold.Seconds(), "s", ev)
			}
		}
	}

	// BIJIH010: Telemetry Duplicate Replay Burst (stream-level integrity check)
	if duplicatesDropped >= duplicateBurstThreshold {
		if meta, ok := Lookup("BIJIH010"); ok {
			shiftID := "SHIFT-UNKNOWN"
			zone := domain.ZoneOpenPit
			var ts time.Time
			if len(sorted) > 0 {
				last := sorted[len(sorted)-1]
				if last.ShiftID != "" {
					shiftID = last.ShiftID
				}
				ts = last.Timestamp
				for _, f := range sorted {
					if f.BufferedReplay && f.Zone != "" {
						zone = f.Zone
						break
					}
				}
			}
			assetID := "OT-GATEWAY"
			eventID := fmt.Sprintf("dup-burst-%d", duplicatesDropped)
			alerts = append(alerts, domain.Alert{
				ID:                 domain.DeterministicID("ALT", meta.ID, assetID, eventID),
				RuleID:             meta.ID,
				RuleTitle:          meta.Title,
				Category:           meta.Category,
				Severity:           meta.Severity,
				AssetID:            assetID,
				FunctionalLocation: "SITE-OT-GW",
				Zone:               zone,
				ShiftID:            shiftID,
				EventID:            eventID,
				Timestamp:          ts,
				Message:            fmt.Sprintf("OT gateway dropped %d duplicate telemetry frames (threshold >= %d)", duplicatesDropped, duplicateBurstThreshold),
				MetricName:         "duplicates_dropped",
				ObservedValue:      float64(duplicatesDropped),
				ThresholdValue:     float64(duplicateBurstThreshold),
				Unit:               "frames",
				RecommendedAction:  meta.RecommendedAction,
				Evidence: map[string]string{
					"duplicates_dropped": strconv.Itoa(duplicatesDropped),
				},
			})
		}
	}

	summaries := make([]domain.AssetHealthSummary, 0, len(states))
	for id, st := range states {
		assetAlerts := alertsByAsset[id]
		critCount := 0
		hasHighOrMed := false
		hasStale := false
		for _, a := range assetAlerts {
			switch a.Severity {
			case domain.SeverityCritical:
				critCount++
			case domain.SeverityHigh, domain.SeverityMedium:
				hasHighOrMed = true
			}
			if a.RuleID == "BIJIH004" {
				hasStale = true
			}
		}

		status := "HEALTHY"
		switch {
		case critCount > 0:
			status = "CRITICAL"
		case hasStale:
			status = "STALE"
		case hasHighOrMed:
			status = "WARNING"
		}

		summaries = append(summaries, domain.AssetHealthSummary{
			Asset:              st.asset,
			FramesSeen:         st.framesSeen,
			LastSeen:           st.lastSeen,
			Status:             status,
			HealthScore:        domain.ComputeHealthScore(assetAlerts),
			AlertCount:         len(assetAlerts),
			CriticalAlerts:     critCount,
			LatestVibrationMmS: st.latestVibration,
			LatestCoolantTempC: st.latestCoolant,
			LatestTireTKPH:     st.latestTireTKPH,
			LatestSO2PPM:       st.latestSO2PPM,
		})
	}

	slices.SortFunc(summaries, func(a, b domain.AssetHealthSummary) int {
		return cmp.Compare(a.Asset.ID, b.Asset.ID)
	})

	return alerts, summaries
}

func compareFrames(a, b domain.TelemetryFrame) int {
	if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
		return c
	}
	if c := cmp.Compare(a.AssetID, b.AssetID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Sequence, b.Sequence); c != 0 {
		return c
	}
	return cmp.Compare(a.EventID, b.EventID)
}

func linearSlope5(vals []float64) float64 {
	// OLS slope over x = [0, 1, 2, 3, 4], xBar = 2, sum((x_i - xBar)^2) = 10.
	return (-2.0*vals[0] - vals[1] + vals[3] + 2.0*vals[4]) / 10.0
}

func isFinitePtr(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0)
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 3, 64)
}
