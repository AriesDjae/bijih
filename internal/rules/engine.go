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
	matteTempMinC            = 1180.0
	matteTempMaxC            = 1310.0
	matteTempNominalC        = 1245.0
	floatCompareEps          = 1e-9
)

// EvaluateOptions configures optional stream-wide rule checks.
type EvaluateOptions struct {
	ExpectAllAssets bool
}

// Engine evaluates telemetry streams deterministically against BIJIH001-BIJIH012 and BIJIH017.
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

// ZoneOrder returns the deterministic mining-to-smelter value-chain sort order.
func ZoneOrder(zone domain.SiteZone) int {
	switch zone {
	case domain.ZoneOpenPit:
		return 0
	case domain.ZoneCrushing:
		return 1
	case domain.ZoneConcentrator:
		return 2
	case domain.ZoneSmelter:
		return 3
	default:
		return 4
	}
}

type cooldownKey struct {
	assetID string
	ruleID  string
}

type frozenTracker struct {
	active bool
	last   float64
	count  int
}

func (ft *frozenTracker) reset() {
	ft.active = false
	ft.last = 0
	ft.count = 0
}

func (ft *frozenTracker) observe(ptr *float64) (val float64, count int, triggered bool) {
	if !isFinitePtr(ptr) {
		return 0, 0, false
	}
	v := *ptr
	if v <= frozenPLCEpsilon {
		ft.reset()
		return 0, 0, false
	}
	if ft.active && math.Abs(v-ft.last) < frozenPLCEpsilon {
		ft.count++
	} else {
		ft.last = v
		ft.active = true
		ft.count = 1
	}
	return v, ft.count, ft.count >= frozenPLCSampleThreshold
}

type assetState struct {
	asset             domain.Asset
	framesSeen        int
	lastSeen          time.Time
	lastShiftID       string
	hasPrevTime       bool
	prevTimestamp     time.Time
	hasVibEWMA        bool
	vibEWMA           float64
	vibWindow         []float64
	highCoolantStreak int

	frozenVib   frozenTracker
	frozenSO2   frozenTracker
	frozenOil   frozenTracker
	frozenMatte frozenTracker

	latestVibration *float64
	latestCoolant   *float64
	latestTireTKPH  *float64
	latestSO2PPM    *float64

	peakVibration      *float64
	peakCoolant        *float64
	peakTireTKPH       *float64
	peakSO2PPM         *float64
	minOilPressure     *float64
	peakSpecificEnergy *float64
	peakMatteTemp      *float64
	maxHeartbeatGapS   *float64
}

// EvaluateStream evaluates a copy of frames in deterministic order, applying a 10-minute
// per-(asset, rule) cooldown, and returns all emitted alerts and per-asset health summaries
// sorted in value-chain order.
func (e *Engine) EvaluateStream(frames []domain.TelemetryFrame, duplicatesDropped int) ([]domain.Alert, []domain.AssetHealthSummary) {
	alerts, summaries, _ := e.EvaluateStreamWithOptions(frames, duplicatesDropped, nil, EvaluateOptions{ExpectAllAssets: false})
	return alerts, summaries
}

// EvaluateStreamWithOptions evaluates frames against BIJIH001-BIJIH012 and BIJIH017 with optional
// stream-wide checks, per-asset duplicate attribution, peak metrics, and telemetry series output.
func (e *Engine) EvaluateStreamWithOptions(frames []domain.TelemetryFrame, duplicatesDropped int, duplicatesByAsset map[string]int, opts EvaluateOptions) ([]domain.Alert, []domain.AssetHealthSummary, map[string][]domain.TelemetryPoint) {
	sorted := slices.Clone(frames)
	slices.SortFunc(sorted, compareFrames)

	states := make(map[string]*assetState, len(e.assetsByID))
	for id, asset := range e.assetsByID {
		states[id] = &assetState{asset: asset}
	}

	alerts := make([]domain.Alert, 0)
	alertsByAsset := make(map[string][]domain.Alert, len(states))
	series := make(map[string][]domain.TelemetryPoint, len(states))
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

	var maxStreamTimestamp time.Time
	streamShiftID := "SHIFT-UNKNOWN"
	for _, f := range sorted {
		if !f.Timestamp.IsZero() && f.Timestamp.After(maxStreamTimestamp) {
			maxStreamTimestamp = f.Timestamp
		}
		if f.ShiftID != "" {
			streamShiftID = f.ShiftID
		}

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
		if f.ShiftID != "" {
			st.lastShiftID = f.ShiftID
		}

		if isFinitePtr(f.VibrationRMSMmS) {
			st.latestVibration = domain.Float64Ptr(*f.VibrationRMSMmS)
			updateMax(&st.peakVibration, *f.VibrationRMSMmS)
		}
		if isFinitePtr(f.CoolantTempC) {
			st.latestCoolant = domain.Float64Ptr(*f.CoolantTempC)
			updateMax(&st.peakCoolant, *f.CoolantTempC)
		}
		if isFinitePtr(f.TireTKPH) {
			st.latestTireTKPH = domain.Float64Ptr(*f.TireTKPH)
			updateMax(&st.peakTireTKPH, *f.TireTKPH)
		}
		if isFinitePtr(f.SO2OffGasPPM) {
			st.latestSO2PPM = domain.Float64Ptr(*f.SO2OffGasPPM)
			updateMax(&st.peakSO2PPM, *f.SO2OffGasPPM)
		}
		if f.Running && isFinitePtr(f.OilPressureKPa) {
			updateMin(&st.minOilPressure, *f.OilPressureKPa)
		}
		if isFinitePtr(f.MatteTempC) {
			updateMaxDevFromNominal(&st.peakMatteTemp, *f.MatteTempC, matteTempNominalC)
		}

		var pointSE *float64
		if isFinitePtr(f.PowerMW) && isFinitePtr(f.ThroughputTph) && *f.ThroughputTph > 0 {
			se := (*f.PowerMW * 1000.0) / (*f.ThroughputTph)
			pointSE = domain.Float64Ptr(se)
			if *f.ThroughputTph > sagMinThroughputTph {
				updateMax(&st.peakSpecificEnergy, se)
			}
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
			updateMax(&st.maxHeartbeatGapS, gap.Seconds())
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
		var pointVibEWMA *float64
		if isFinitePtr(f.VibrationRMSMmS) {
			v := *f.VibrationRMSMmS
			if !st.hasVibEWMA {
				st.vibEWMA = v
				st.hasVibEWMA = true
			} else {
				st.vibEWMA = vibrationEWMAAlpha*v + (1.0-vibrationEWMAAlpha)*st.vibEWMA
			}
			pointVibEWMA = domain.Float64Ptr(st.vibEWMA)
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

		// BIJIH011: Frozen PLC / Stuck-at-Constant Sensor Register (4 analog sensors independently)
		if !f.Running {
			st.frozenVib.reset()
			st.frozenSO2.reset()
			st.frozenOil.reset()
			st.frozenMatte.reset()
		} else {
			if v, cnt, trig := st.frozenVib.observe(f.VibrationRMSMmS); trig {
				ev := map[string]string{
					"sensor":              "vibration_rms_mms",
					"stuck_value_mms":     formatFloat(v),
					"consecutive_samples": strconv.Itoa(cnt),
				}
				msg := fmt.Sprintf("Asset %s vibration register frozen at %.4f mm/s for %d consecutive running samples", f.AssetID, v, cnt)
				emit("BIJIH011", f, st.asset, msg, "frozen_vibration_samples", float64(cnt), float64(frozenPLCSampleThreshold), "samples", ev)
			}
			if v, cnt, trig := st.frozenSO2.observe(f.SO2OffGasPPM); trig {
				ev := map[string]string{
					"sensor":              "so2_offgas_ppm",
					"stuck_value_ppm":     formatFloat(v),
					"consecutive_samples": strconv.Itoa(cnt),
				}
				msg := fmt.Sprintf("Asset %s SO2 off-gas register frozen at %.4f ppm for %d consecutive running samples", f.AssetID, v, cnt)
				emit("BIJIH011", f, st.asset, msg, "frozen_so2_samples", float64(cnt), float64(frozenPLCSampleThreshold), "samples", ev)
			}
			if v, cnt, trig := st.frozenOil.observe(f.OilPressureKPa); trig {
				ev := map[string]string{
					"sensor":              "oil_pressure_kpa",
					"stuck_value_kpa":     formatFloat(v),
					"consecutive_samples": strconv.Itoa(cnt),
				}
				msg := fmt.Sprintf("Asset %s oil pressure register frozen at %.4f kPa for %d consecutive running samples", f.AssetID, v, cnt)
				emit("BIJIH011", f, st.asset, msg, "frozen_oil_pressure_samples", float64(cnt), float64(frozenPLCSampleThreshold), "samples", ev)
			}
			if v, cnt, trig := st.frozenMatte.observe(f.MatteTempC); trig {
				ev := map[string]string{
					"sensor":              "matte_temp_c",
					"stuck_value_c":       formatFloat(v),
					"consecutive_samples": strconv.Itoa(cnt),
				}
				msg := fmt.Sprintf("Asset %s matte temperature register frozen at %.4f C for %d consecutive running samples", f.AssetID, v, cnt)
				emit("BIJIH011", f, st.asset, msg, "frozen_matte_temp_samples", float64(cnt), float64(frozenPLCSampleThreshold), "samples", ev)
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

		// BIJIH017: Flash Smelting Furnace Matte Temperature Out-of-Band
		if f.Running && isFinitePtr(f.MatteTempC) {
			temp := *f.MatteTempC
			if temp < matteTempMinC {
				ev := map[string]string{
					"matte_temp_c": formatFloat(temp),
					"band":         "low_freeze_risk",
				}
				msg := fmt.Sprintf("Asset %s furnace matte temperature %.1f C dropped below freeze limit %.0f C", f.AssetID, temp, matteTempMinC)
				emit("BIJIH017", f, st.asset, msg, "matte_temp_c", temp, matteTempMinC, "C", ev)
			} else if temp >= matteTempMaxC {
				ev := map[string]string{
					"matte_temp_c": formatFloat(temp),
					"band":         "high_refractory_risk",
				}
				msg := fmt.Sprintf("Asset %s furnace matte temperature %.1f C reached refractory breach limit %.0f C", f.AssetID, temp, matteTempMaxC)
				emit("BIJIH017", f, st.asset, msg, "matte_temp_c", temp, matteTempMaxC, "C", ev)
			}
		}

		series[f.AssetID] = append(series[f.AssetID], domain.TelemetryPoint{
			Timestamp:      f.Timestamp,
			VibrationMmS:   cloneFloatPtr(f.VibrationRMSMmS),
			VibrationEWMA:  pointVibEWMA,
			CoolantTempC:   cloneFloatPtr(f.CoolantTempC),
			OilPressureKPa: cloneFloatPtr(f.OilPressureKPa),
			TireTKPH:       cloneFloatPtr(f.TireTKPH),
			SO2PPM:         cloneFloatPtr(f.SO2OffGasPPM),
			MatteTempC:     cloneFloatPtr(f.MatteTempC),
			SpecificEnergy: pointSE,
			SpeedKmh:       cloneFloatPtr(f.SpeedKmh),
			PayloadTonnes:  cloneFloatPtr(f.PayloadTonnes),
			FatigueScore:   cloneFloatPtr(f.FatigueScore),
		})
	}

	// BIJIH004 silent-death watchdog across sorted asset IDs for deterministic alert ordering.
	stateIDs := make([]string, 0, len(states))
	for id := range states {
		stateIDs = append(stateIDs, id)
	}
	slices.Sort(stateIDs)

	for _, id := range stateIDs {
		st := states[id]
		if st.framesSeen > 0 && !st.lastSeen.IsZero() && !maxStreamTimestamp.IsZero() {
			gap := maxStreamTimestamp.Sub(st.lastSeen)
			if gap.Seconds() > heartbeatTimeoutSeconds && (st.framesSeen >= 2 || opts.ExpectAllAssets) {
				updateMax(&st.maxHeartbeatGapS, gap.Seconds())
				shiftID := st.lastShiftID
				if shiftID == "" {
					shiftID = streamShiftID
				}
				stub := domain.TelemetryFrame{
					EventID:   fmt.Sprintf("silent-%d", int64(gap.Seconds())),
					AssetID:   id,
					Zone:      st.asset.Zone,
					ShiftID:   shiftID,
					Timestamp: maxStreamTimestamp,
				}
				ev := map[string]string{
					"last_seen":         st.lastSeen.UTC().Format(time.RFC3339),
					"stream_end":        maxStreamTimestamp.UTC().Format(time.RFC3339),
					"gap_seconds":       formatFloat(gap.Seconds()),
					"watchdog_detected": "true",
				}
				msg := fmt.Sprintf("Asset %s went silent for %.1fs before shift end (timeout %.0fs)", id, gap.Seconds(), heartbeatTimeoutSeconds)
				emit("BIJIH004", stub, st.asset, msg, "heartbeat_gap_s", gap.Seconds(), heartbeatTimeoutSeconds, "s", ev)
			}
		} else if opts.ExpectAllAssets && len(sorted) > 0 && st.framesSeen == 0 {
			stub := domain.TelemetryFrame{
				EventID:   "zero-frames",
				AssetID:   id,
				Zone:      st.asset.Zone,
				ShiftID:   streamShiftID,
				Timestamp: maxStreamTimestamp,
			}
			ev := map[string]string{
				"frames_seen": "0",
			}
			msg := fmt.Sprintf("Asset %s emitted zero telemetry frames during active shift", id)
			emit("BIJIH004", stub, st.asset, msg, "heartbeat_gap_s", 0, heartbeatTimeoutSeconds, "s", ev)
		}
	}

	// BIJIH010: Telemetry Duplicate Replay Burst (per-asset attribution with OT-GATEWAY fallback)
	if duplicatesDropped >= duplicateBurstThreshold {
		if meta, ok := Lookup("BIJIH010"); ok {
			shiftID := streamShiftID
			fallbackZone := domain.ZoneOpenPit
			var ts time.Time
			if len(sorted) > 0 {
				ts = sorted[len(sorted)-1].Timestamp
				for _, f := range sorted {
					if f.BufferedReplay && f.Zone != "" {
						fallbackZone = f.Zone
						break
					}
				}
				if fallbackZone == domain.ZoneOpenPit {
					for _, f := range sorted {
						if f.Zone != "" {
							fallbackZone = f.Zone
							break
						}
					}
				}
			}

			bestAssetID := ""
			bestCount := 0
			for id, count := range duplicatesByAsset {
				if count <= 0 {
					continue
				}
				if count > bestCount || (count == bestCount && (bestAssetID == "" || id < bestAssetID)) {
					bestAssetID = id
					bestCount = count
				}
			}

			assetID := "OT-GATEWAY"
			funcLoc := "SITE-OT-GW"
			zone := fallbackZone
			ev := map[string]string{
				"duplicates_dropped": strconv.Itoa(duplicatesDropped),
			}
			if bestAssetID != "" {
				assetID = bestAssetID
				ev["asset_duplicates"] = strconv.Itoa(bestCount)
				if st, ok := states[bestAssetID]; ok {
					funcLoc = st.asset.FunctionalLocation
					if st.asset.Zone != "" {
						zone = st.asset.Zone
					}
				} else if a, ok := e.assetsByID[bestAssetID]; ok {
					funcLoc = a.FunctionalLocation
					if a.Zone != "" {
						zone = a.Zone
					}
				} else {
					funcLoc = ""
				}
			}

			eventID := fmt.Sprintf("dup-burst-%d", duplicatesDropped)
			alert := domain.Alert{
				ID:                 domain.DeterministicID("ALT", meta.ID, assetID, eventID),
				RuleID:             meta.ID,
				RuleTitle:          meta.Title,
				Category:           meta.Category,
				Severity:           meta.Severity,
				AssetID:            assetID,
				FunctionalLocation: funcLoc,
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
				Evidence:           ev,
			}
			alerts = append(alerts, alert)
			if bestAssetID != "" {
				alertsByAsset[bestAssetID] = append(alertsByAsset[bestAssetID], alert)
			}
		}
	}

	summaries := make([]domain.AssetHealthSummary, 0, len(states))
	for _, id := range stateIDs {
		st := states[id]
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

		worstSummary, worstLabel := worstAlertText(assetAlerts)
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
			PeakVibrationMmS:   st.peakVibration,
			PeakCoolantTempC:   st.peakCoolant,
			PeakTireTKPH:       st.peakTireTKPH,
			PeakSO2PPM:         st.peakSO2PPM,
			MinOilPressureKPa:  st.minOilPressure,
			PeakSpecificEnergy: st.peakSpecificEnergy,
			PeakMatteTempC:     st.peakMatteTemp,
			MaxHeartbeatGapS:   st.maxHeartbeatGapS,
			WorstAlertSummary:  worstSummary,
			WorstMetricLabel:   worstLabel,
		})
	}

	sortSummariesValueChain(summaries)
	return alerts, summaries, series
}

// ApplyAlertsToAssetSummaries folds additional alerts (e.g. reconciliation findings) into
// matching AssetHealthSummary records and recomputes status, score, and worst summary.
func ApplyAlertsToAssetSummaries(summaries []domain.AssetHealthSummary, extraAlerts []domain.Alert) []domain.AssetHealthSummary {
	out := slices.Clone(summaries)
	if len(extraAlerts) == 0 {
		sortSummariesValueChain(out)
		return out
	}

	byAsset := make(map[string][]domain.Alert)
	for _, a := range extraAlerts {
		if a.AssetID == "" {
			continue
		}
		byAsset[a.AssetID] = append(byAsset[a.AssetID], a)
	}

	for i := range out {
		extras := byAsset[out[i].Asset.ID]
		if len(extras) == 0 {
			continue
		}
		prevStatus := out[i].Status
		for _, a := range extras {
			out[i].AlertCount++
			if a.Severity == domain.SeverityCritical {
				out[i].CriticalAlerts++
			}
			out[i].HealthScore -= severityPenalty(a.Severity)
			if out[i].HealthScore < 0 {
				out[i].HealthScore = 0
			}
			if out[i].CriticalAlerts > 0 {
				out[i].Status = "CRITICAL"
			} else if out[i].Status == "STALE" || a.RuleID == "BIJIH004" {
				out[i].Status = "STALE"
			} else if a.Severity == domain.SeverityHigh || a.Severity == domain.SeverityMedium {
				out[i].Status = "WARNING"
			}
		}

		best, ok := highestSeverityAlert(extras)
		if ok && (out[i].WorstAlertSummary == "" || domain.SeverityRank(best.Severity) > statusMinRank(prevStatus)) {
			out[i].WorstAlertSummary, out[i].WorstMetricLabel = formatAlertSummary(best)
		}
	}

	sortSummariesValueChain(out)
	return out
}

func sortSummariesValueChain(summaries []domain.AssetHealthSummary) {
	slices.SortFunc(summaries, func(a, b domain.AssetHealthSummary) int {
		if c := cmp.Compare(ZoneOrder(a.Asset.Zone), ZoneOrder(b.Asset.Zone)); c != 0 {
			return c
		}
		return cmp.Compare(a.Asset.ID, b.Asset.ID)
	})
}

func worstAlertText(alerts []domain.Alert) (summary, label string) {
	best, ok := highestSeverityAlert(alerts)
	if !ok {
		return "", ""
	}
	return formatAlertSummary(best)
}

func highestSeverityAlert(alerts []domain.Alert) (domain.Alert, bool) {
	if len(alerts) == 0 {
		return domain.Alert{}, false
	}
	best := alerts[0]
	for _, a := range alerts[1:] {
		br := domain.SeverityRank(best.Severity)
		ar := domain.SeverityRank(a.Severity)
		if ar > br || (ar == br && (a.Timestamp.After(best.Timestamp) || (a.Timestamp.Equal(best.Timestamp) && a.ID < best.ID))) {
			best = a
		}
	}
	return best, true
}

func formatAlertSummary(a domain.Alert) (summary, label string) {
	pctVal := a.ObservedValue
	if a.Unit == "bps" {
		pctVal = a.ObservedValue / 100.0
	}
	switch a.RuleID {
	case "BIJIH001":
		if a.MetricName == "microsleep" {
			return "Micro-sleep event", "Micro-sleep"
		}
		return fmt.Sprintf("Peak %.0f fatigue score", a.ObservedValue), "Fatigue"
	case "BIJIH002":
		return fmt.Sprintf("Peak %.1f km/h downgrade", a.ObservedValue), "Overspeed"
	case "BIJIH003":
		return fmt.Sprintf("Peak %.0f ppm SO2", a.ObservedValue), "SO2 Off-Gas"
	case "BIJIH004":
		if a.ObservedValue > 0 {
			return fmt.Sprintf("Offline %.0fs", a.ObservedValue), "Heartbeat"
		}
		return "No telemetry received", "Heartbeat"
	case "BIJIH005":
		if a.MetricName == "vibration_ewma_mms" {
			return fmt.Sprintf("Peak %.1f mm/s vibration", a.ObservedValue), "Vibration"
		}
		return fmt.Sprintf("Vibration ramp %.2f mm/s/sample", a.ObservedValue), "Vibration"
	case "BIJIH006":
		return fmt.Sprintf("Peak %.1f C coolant", a.ObservedValue), "Coolant Temp"
	case "BIJIH007":
		return fmt.Sprintf("Peak %.0f TKPH tire load", a.ObservedValue), "Tire TKPH"
	case "BIJIH008":
		return fmt.Sprintf("Peak %.1f kWh/t mill energy", a.ObservedValue), "Specific Energy"
	case "BIJIH009":
		return fmt.Sprintf("Low %.0f kPa oil pressure", a.ObservedValue), "Oil Pressure"
	case "BIJIH010":
		return fmt.Sprintf("%.0f duplicate frames dropped", a.ObservedValue), "Duplicate Replay"
	case "BIJIH011":
		return fmt.Sprintf("Frozen sensor (%.0f samples)", a.ObservedValue), "Frozen Sensor"
	case "BIJIH012":
		return fmt.Sprintf("Clock skew %.0fs", a.ObservedValue), "Clock Skew"
	case "BIJIH013":
		return fmt.Sprintf("Haulage gap %.2f%%", pctVal), "Haulage Balance"
	case "BIJIH014":
		return fmt.Sprintf("Copper gap %.2f%%", pctVal), "Copper Balance"
	case "BIJIH015":
		return fmt.Sprintf("Recovery %.2f%%", pctVal), "Cu Recovery"
	case "BIJIH016":
		return fmt.Sprintf("Fuel drift +%.1f%%", pctVal), "Fuel Drift"
	case "BIJIH017":
		return fmt.Sprintf("Matte temp %.0f C", a.ObservedValue), "Matte Temp"
	case "BIJIH018":
		return fmt.Sprintf("Smelter/Au/solids %.2f%%", pctVal), "Smelter Balance"
	default:
		return a.RuleTitle, a.MetricName
	}
}

func severityPenalty(s domain.Severity) int {
	switch s {
	case domain.SeverityCritical:
		return 18
	case domain.SeverityHigh:
		return 9
	case domain.SeverityMedium:
		return 4
	case domain.SeverityLow:
		return 1
	default:
		return 0
	}
}

func statusMinRank(status string) int {
	switch status {
	case "CRITICAL":
		return 4
	case "STALE":
		return 3
	case "WARNING":
		return 2
	default:
		return 0
	}
}

func updateMax(dst **float64, val float64) {
	if *dst == nil || val > **dst {
		*dst = domain.Float64Ptr(val)
	}
}

func updateMin(dst **float64, val float64) {
	if *dst == nil || val < **dst {
		*dst = domain.Float64Ptr(val)
	}
}

func updateMaxDevFromNominal(dst **float64, val, nominal float64) {
	if *dst == nil {
		*dst = domain.Float64Ptr(val)
		return
	}
	curDev := math.Abs(**dst - nominal)
	newDev := math.Abs(val - nominal)
	if newDev > curDev || (newDev == curDev && val > **dst) {
		*dst = domain.Float64Ptr(val)
	}
}

func cloneFloatPtr(p *float64) *float64 {
	if !isFinitePtr(p) {
		return nil
	}
	return domain.Float64Ptr(*p)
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
