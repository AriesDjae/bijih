// Package sim implements a deterministic, seeded mining, concentrator, and
// double-flash smelter shift telemetry and metallurgical mass-balance simulator.
package sim

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

// Scenario identifies a deterministic shift simulation profile.
type Scenario string

const (
	ScenarioNominal     Scenario = "nominal"
	ScenarioFaultShift  Scenario = "fault_shift"
	ScenarioOutageStorm Scenario = "outage_storm"

	defaultTicks = 30
	pcgStreamID  = uint64(0xB1714)
)

var shiftBaseTime = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

// ShiftDataset holds all generated assets, telemetry frames, mass-balance inputs,
// and expected rule triggers for a deterministic shift run.
type ShiftDataset struct {
	ShiftID            string                  `json:"shift_id"`
	Scenario           Scenario                `json:"scenario"`
	Seed               int64                   `json:"seed"`
	Assets             []domain.Asset          `json:"assets"`
	Frames             []domain.TelemetryFrame `json:"frames"`
	MassBalance        domain.MassBalanceInput `json:"mass_balance"`
	ExpectedFaultRules []string                `json:"expected_fault_rules,omitempty"`
}

// DefaultAssets returns the 13 realistic copper-gold mining, concentrator, and
// double-flash smelter site assets mapped to SAP PM functional locations.
func DefaultAssets() []domain.Asset {
	return []domain.Asset{
		{
			ID:                 "HT-793-01",
			Name:               "Haul Truck 793-01",
			Kind:               domain.AssetHaulTruck,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-HT793-01",
			Model:              "CAT 793F",
			BaselineFuelPerKt:  92.0,
		},
		{
			ID:                 "HT-793-02",
			Name:               "Haul Truck 793-02",
			Kind:               domain.AssetHaulTruck,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-HT793-02",
			Model:              "CAT 793F",
			BaselineFuelPerKt:  92.0,
		},
		{
			ID:                 "HT-793-03",
			Name:               "Haul Truck 793-03",
			Kind:               domain.AssetHaulTruck,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-HT793-03",
			Model:              "CAT 793F",
			BaselineFuelPerKt:  92.0,
		},
		{
			ID:                 "HT-793-04",
			Name:               "Haul Truck 793-04",
			Kind:               domain.AssetHaulTruck,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-HT793-04",
			Model:              "CAT 793F",
			BaselineFuelPerKt:  92.0,
		},
		{
			ID:                 "HT-793-05",
			Name:               "Haul Truck 793-05",
			Kind:               domain.AssetHaulTruck,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-HT793-05",
			Model:              "CAT 793F",
			BaselineFuelPerKt:  92.0,
		},
		{
			ID:                 "HT-793-06",
			Name:               "Haul Truck 793-06",
			Kind:               domain.AssetHaulTruck,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-HT793-06",
			Model:              "CAT 793F",
			BaselineFuelPerKt:  92.0,
		},
		{
			ID:                 "SH-6060-01",
			Name:               "Hydraulic Shovel 6060-01",
			Kind:               domain.AssetShovel,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-SH6060-01",
			Model:              "CAT 6060",
		},
		{
			ID:                 "SH-6060-02",
			Name:               "Hydraulic Shovel 6060-02",
			Kind:               domain.AssetShovel,
			Zone:               domain.ZoneOpenPit,
			FunctionalLocation: "SITE-PIT-SH6060-02",
			Model:              "CAT 6060",
		},
		{
			ID:                 "CR-PRI-01",
			Name:               "Primary Gyratory Crusher 01",
			Kind:               domain.AssetCrusher,
			Zone:               domain.ZoneCrushing,
			FunctionalLocation: "SITE-CRUSH-PRI-01",
			Model:              "Metso Superior MKIII 60-110",
		},
		{
			ID:                 "ML-SAG-01",
			Name:               "SAG Mill 01",
			Kind:               domain.AssetSAGMill,
			Zone:               domain.ZoneConcentrator,
			FunctionalLocation: "SITE-MILL-SAG-01",
			Model:              "FLSmidth 40x24 SAG Mill",
			BaselineKWhPerT:    12.5,
		},
		{
			ID:                 "ML-FLOT-01",
			Name:               "Rougher Flotation Bank 01",
			Kind:               domain.AssetFlotation,
			Zone:               domain.ZoneConcentrator,
			FunctionalLocation: "SITE-MILL-FLOT-01",
			Model:              "Outotec TankCell e500",
		},
		{
			ID:                 "SM-FF-01",
			Name:               "Flash Smelting Furnace 01",
			Kind:               domain.AssetFlashFurnace,
			Zone:               domain.ZoneSmelter,
			FunctionalLocation: "SITE-SMELT-FF-01",
			Model:              "Metso Outotec Double-Flash Furnace",
		},
		{
			ID:                 "SM-OG-01",
			Name:               "Smelter Off-Gas Scrubber 01",
			Kind:               domain.AssetOffGasPlant,
			Zone:               domain.ZoneSmelter,
			FunctionalLocation: "SITE-SMELT-OG-01",
			Model:              "Double-Contact Acid & Off-Gas Plant",
		},
	}
}

// GenerateShift deterministically generates a full shift telemetry and metallurgical
// mass-balance dataset for the specified seed, scenario, and tick count.
// If ticks <= 0, it defaults to 30 ticks spaced 60 seconds apart from 2026-12-31T00:00:00Z.
func GenerateShift(seed int64, scenario Scenario, ticks int) ShiftDataset {
	if ticks <= 0 {
		ticks = defaultTicks
	}
	if scenario == "" {
		scenario = ScenarioNominal
	}

	rng := rand.New(rand.NewPCG(uint64(seed), pcgStreamID))
	assets := DefaultAssets()
	shiftID := fmt.Sprintf("SHIFT-20261231-%s-%d", strings.ToUpper(string(scenario)), seed)

	seqByAsset := make(map[string]uint64, len(assets))
	prevVib := make(map[string]float64, len(assets))
	frames := make([]domain.TelemetryFrame, 0, len(assets)*ticks+64)

	// Outage storm parameters: 50% of pit ticks buffered, 20% of pit frames duplicated.
	outageTicks := ticks / 2
	outageStart := ticks / 3
	if outageStart+outageTicks > ticks {
		outageStart = ticks - outageTicks
	}
	outageEnd := outageStart + outageTicks // exclusive
	dupTargetPerPitAsset := ticks / 5
	if dupTargetPerPitAsset > outageTicks {
		dupTargetPerPitAsset = outageTicks
	}
	if dupTargetPerPitAsset == 0 && ticks > 0 && outageTicks > 0 {
		dupTargetPerPitAsset = 1
	}

	var faultBufferedDup []domain.TelemetryFrame
	var outageDupQueue []domain.TelemetryFrame
	outageDupCount := make(map[string]int, len(assets))

	for tick := 0; tick < ticks; tick++ {
		ts := shiftBaseTime.Add(time.Duration(tick) * time.Minute)

		for _, asset := range assets {
			// BIJIH004: telemetry heartbeat gap of 300s (skip 4 ticks: 5, 6, 7, 8 -> gap 00:04 to 00:09).
			if scenario == ScenarioFaultShift && asset.ID == "SH-6060-01" && tick >= 5 && tick <= 8 {
				continue
			}

			seqByAsset[asset.ID]++
			seq := seqByAsset[asset.ID]
			eventID := domain.DeterministicID("evt", shiftID, asset.ID, strconv.Itoa(tick))
			rxDelay := time.Duration(1+rng.IntN(4)) * time.Second

			frame := buildNominalFrame(rng, asset, shiftID, eventID, seq, ts, ts.Add(rxDelay), prevVib)

			switch scenario {
			case ScenarioFaultShift:
				applyFaultShiftMutations(&frame, asset, tick, ticks, &faultBufferedDup)
			case ScenarioOutageStorm:
				applyOutageStormMutations(
					&frame,
					asset,
					tick,
					ticks,
					outageStart,
					outageEnd,
					dupTargetPerPitAsset,
					outageDupCount,
					&outageDupQueue,
				)
			}

			frames = append(frames, frame)
		}
	}

	// Emit buffered duplicate frames upon network reconnection.
	if scenario == ScenarioFaultShift && len(faultBufferedDup) > 0 {
		frames = append(frames, faultBufferedDup...)
	}
	if scenario == ScenarioOutageStorm && len(outageDupQueue) > 0 {
		frames = append(frames, outageDupQueue...)
	}

	var massBalance domain.MassBalanceInput
	var expectedRules []string
	measuredAt := shiftBaseTime.Add(time.Duration(ticks) * time.Minute)

	switch scenario {
	case ScenarioFaultShift:
		massBalance = buildFaultMassBalance(shiftID, measuredAt)
		expectedRules = []string{
			"BIJIH001", "BIJIH002", "BIJIH003", "BIJIH004",
			"BIJIH005", "BIJIH006", "BIJIH007", "BIJIH008",
			"BIJIH009", "BIJIH010", "BIJIH011", "BIJIH012",
			"BIJIH013", "BIJIH014", "BIJIH015", "BIJIH016",
		}
	case ScenarioOutageStorm:
		massBalance = buildNominalMassBalance(rng, shiftID, measuredAt)
		expectedRules = []string{
			"BIJIH001", "BIJIH003", "BIJIH006", "BIJIH009", "BIJIH010",
		}
	default:
		massBalance = buildNominalMassBalance(rng, shiftID, measuredAt)
		expectedRules = nil
	}

	return ShiftDataset{
		ShiftID:            shiftID,
		Scenario:           scenario,
		Seed:               seed,
		Assets:             assets,
		Frames:             frames,
		MassBalance:        massBalance,
		ExpectedFaultRules: expectedRules,
	}
}

func buildNominalFrame(
	rng *rand.Rand,
	asset domain.Asset,
	shiftID, eventID string,
	seq uint64,
	ts, rx time.Time,
	prevVib map[string]float64,
) domain.TelemetryFrame {
	f := domain.TelemetryFrame{
		EventID:    eventID,
		Sequence:   seq,
		AssetID:    asset.ID,
		AssetKind:  asset.Kind,
		Zone:       asset.Zone,
		ShiftID:    shiftID,
		Timestamp:  ts,
		ReceivedAt: rx,
		Running:    true,
	}

	nextVib := func(minV, maxV float64) float64 {
		v := round2(minV + rng.Float64()*(maxV-minV))
		if prev, ok := prevVib[asset.ID]; ok && v == prev {
			if v+0.04 <= maxV {
				v = round2(v + 0.04)
			} else {
				v = round2(v - 0.04)
			}
		}
		prevVib[asset.ID] = v
		return v
	}

	switch asset.Kind {
	case domain.AssetHaulTruck:
		f.PayloadTonnes = domain.Float64Ptr(randRange2(rng, 195.0, 222.0))
		f.SpeedKmh = domain.Float64Ptr(randRange2(rng, 18.0, 24.0))
		f.GradePct = domain.Float64Ptr(randRange2(rng, -3.5, 5.5))
		f.FuelRateLph = domain.Float64Ptr(randRange2(rng, 136.0, 156.0))
		f.HaulDistanceKm = domain.Float64Ptr(randRange2(rng, 4.2, 4.6))
		f.TireTKPH = domain.Float64Ptr(randRange2(rng, 810.0, 920.0))
		f.FatigueScore = domain.Float64Ptr(randRange2(rng, 20.0, 42.0))
		f.Microsleep = domain.BoolPtr(false)
		f.CoolantTempC = domain.Float64Ptr(randRange2(rng, 82.0, 90.0))
		f.OilPressureKPa = domain.Float64Ptr(randRange2(rng, 375.0, 430.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(2.1, 3.3))

	case domain.AssetShovel:
		f.FuelRateLph = domain.Float64Ptr(randRange2(rng, 190.0, 220.0))
		f.CoolantTempC = domain.Float64Ptr(randRange2(rng, 81.0, 89.0))
		f.OilPressureKPa = domain.Float64Ptr(randRange2(rng, 380.0, 435.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(2.2, 3.3))
		f.ThroughputTph = domain.Float64Ptr(randRange2(rng, 2100.0, 2350.0))

	case domain.AssetCrusher:
		f.ThroughputTph = domain.Float64Ptr(randRange2(rng, 2350.0, 2550.0))
		f.PowerMW = domain.Float64Ptr(randRange2(rng, 1.35, 1.55))
		f.OilPressureKPa = domain.Float64Ptr(randRange2(rng, 390.0, 440.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(2.0, 3.1))

	case domain.AssetSAGMill:
		tph := randRange2(rng, 1960.0, 2040.0)
		specEnergy := randRange2(rng, 12.3, 12.7) // within +-1.6% of 12.5 kWh/t baseline
		f.ThroughputTph = domain.Float64Ptr(tph)
		f.PowerMW = domain.Float64Ptr(round2(tph * specEnergy / 1000.0))
		f.OilPressureKPa = domain.Float64Ptr(randRange2(rng, 400.0, 445.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(2.2, 3.2))

	case domain.AssetFlotation:
		f.ThroughputTph = domain.Float64Ptr(randRange2(rng, 1940.0, 2020.0))
		f.PowerMW = domain.Float64Ptr(randRange2(rng, 4.6, 5.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(1.8, 2.8))

	case domain.AssetFlashFurnace:
		f.ThroughputTph = domain.Float64Ptr(randRange2(rng, 170.0, 185.0))
		f.PowerMW = domain.Float64Ptr(randRange2(rng, 14.8, 16.2))
		f.MatteTempC = domain.Float64Ptr(randRange2(rng, 1230.0, 1250.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(1.5, 2.3))

	case domain.AssetOffGasPlant:
		f.PowerMW = domain.Float64Ptr(randRange2(rng, 6.2, 6.8))
		f.SO2OffGasPPM = domain.Float64Ptr(randRange2(rng, 52.0, 88.0))
		f.VibrationRMSMmS = domain.Float64Ptr(nextVib(1.6, 2.4))
	}

	return f
}

func applyFaultShiftMutations(
	f *domain.TelemetryFrame,
	asset domain.Asset,
	tick, ticks int,
	bufferedDup *[]domain.TelemetryFrame,
) {
	switch asset.ID {
	case "HT-793-02":
		// BIJIH001: cabin fatigue score 91 + microsleep=true
		if tick == clampTick(8, ticks) {
			f.FatigueScore = domain.Float64Ptr(91.0)
			f.Microsleep = domain.BoolPtr(true)
		}
		// BIJIH002: loaded downgrade overspeed 42 km/h on -8.5% grade with 225t payload
		if tick == clampTick(14, ticks) {
			f.SpeedKmh = domain.Float64Ptr(42.0)
			f.GradePct = domain.Float64Ptr(-8.5)
			f.PayloadTonnes = domain.Float64Ptr(225.0)
		}

	case "HT-793-03":
		// BIJIH005: bearing vibration ramp across ticks 10..18 from 4.0 -> 8.8 mm/s
		if tick >= 10 && tick <= 18 {
			vib := round2(4.0 + float64(tick-10)*0.6)
			f.VibrationRMSMmS = domain.Float64Ptr(vib)
		} else if tick > 18 {
			// Keep bearing degraded with slight non-identical variation to avoid frozen-sensor false positive.
			vib := round2(8.1 + float64(tick%3)*0.2)
			f.VibrationRMSMmS = domain.Float64Ptr(vib)
		}
		// BIJIH006: coolant temp spike 112.5 C
		if tick == clampTick(20, ticks) {
			f.CoolantTempC = domain.Float64Ptr(112.5)
		}

	case "HT-793-05":
		// BIJIH007: tire TKPH 1225
		if tick == clampTick(12, ticks) {
			f.TireTKPH = domain.Float64Ptr(1225.0)
		}
		// BIJIH009: oil pressure collapse 142 kPa while running
		if tick == clampTick(22, ticks) {
			f.Running = true
			f.OilPressureKPa = domain.Float64Ptr(142.0)
		}

	case "ML-SAG-01":
		// BIJIH008: specific energy anomaly (29.5 MW at 1800 tph = 16.39 kWh/t vs 12.5 baseline, +31%)
		if tick >= 15 && tick <= 17 {
			f.ThroughputTph = domain.Float64Ptr(1800.0)
			f.PowerMW = domain.Float64Ptr(29.5)
		}

	case "SM-OG-01":
		// BIJIH003: smelter off-gas SO2 spike 315 ppm
		if tick == clampTick(16, ticks) {
			f.SO2OffGasPPM = domain.Float64Ptr(315.0)
		}

	case "SH-6060-01":
		// BIJIH011: frozen PLC vibration sensor (7 consecutive identical 3.45 mm/s readings)
		if tick >= 14 && tick <= 20 {
			f.VibrationRMSMmS = domain.Float64Ptr(3.45)
		}

	case "HT-793-04":
		// BIJIH012: non-buffered edge clock skew (+210s ReceivedAt - Timestamp)
		if tick == clampTick(11, ticks) {
			f.BufferedReplay = false
			f.ReceivedAt = f.Timestamp.Add(210 * time.Second)
		}

	case "HT-793-06":
		// BIJIH010: network partition buffered replay with 8 duplicate frames (same EventID)
		if tick >= 12 && tick <= 19 {
			reconnectTime := shiftBaseTime.Add(20*time.Minute + time.Duration(tick-12)*time.Second)
			f.BufferedReplay = true
			f.ReceivedAt = reconnectTime

			dup := cloneFrame(*f)
			dup.ReceivedAt = reconnectTime.Add(3 * time.Second)
			*bufferedDup = append(*bufferedDup, dup)
		}
	}
}

func applyOutageStormMutations(
	f *domain.TelemetryFrame,
	asset domain.Asset,
	tick, ticks, outageStart, outageEnd, dupTarget int,
	dupCount map[string]int,
	dupQueue *[]domain.TelemetryFrame,
) {
	// Pit LTE outage affects 50% of pit frames and duplicates 20% of pit EventIDs.
	if asset.Zone == domain.ZoneOpenPit && tick >= outageStart && tick < outageEnd {
		reconnectTime := shiftBaseTime.Add(
			time.Duration(outageEnd)*time.Minute + time.Duration(tick-outageStart)*2*time.Second,
		)
		f.BufferedReplay = true
		f.ReceivedAt = reconnectTime

		if dupCount[asset.ID] < dupTarget && (tick-outageStart)%2 == 0 {
			dupCount[asset.ID]++
			dup := cloneFrame(*f)
			dup.ReceivedAt = reconnectTime.Add(4 * time.Second)
			*dupQueue = append(*dupQueue, dup)
		} else if dupCount[asset.ID] < dupTarget && (outageEnd-tick) <= (dupTarget-dupCount[asset.ID]) {
			dupCount[asset.ID]++
			dup := cloneFrame(*f)
			dup.ReceivedAt = reconnectTime.Add(4 * time.Second)
			*dupQueue = append(*dupQueue, dup)
		}
	}

	// Inject 4 distinct mechanical and safety faults during the storm.
	switch asset.ID {
	case "HT-793-02":
		if tick == clampTick(8, ticks) {
			f.FatigueScore = domain.Float64Ptr(90.5)
			f.Microsleep = domain.BoolPtr(true)
		}
	case "HT-793-03":
		if tick == clampTick(19, ticks) {
			f.CoolantTempC = domain.Float64Ptr(111.8)
		}
	case "HT-793-05":
		if tick == clampTick(22, ticks) {
			f.Running = true
			f.OilPressureKPa = domain.Float64Ptr(145.0)
		}
	case "SM-OG-01":
		if tick == clampTick(16, ticks) {
			f.SO2OffGasPPM = domain.Float64Ptr(308.0)
		}
	}
}

func buildNominalMassBalance(rng *rand.Rand, shiftID string, measuredAt time.Time) domain.MassBalanceInput {
	// Balanced copper-gold concentrator and double-flash smelter shift:
	// - Haulage variance: ~0.40% (< 0.8%)
	// - Cu closure error: ~0.16% (< 0.5%)
	// - Cu recovery: ~88.5% (target 88.0%)
	// - Fuel intensity: within +-1.2% of 92.00 L/(kt*km) baseline (< 2%)
	beltDelta := int64(rng.IntN(200_001)) - 100_000 // +-100t -> variance stays in [0.32%, 0.48%]
	fuelJitter := int64(rng.IntN(401)) - 200        // +-200L -> fuel stays in [92.12, 92.88] L/(kt*km)

	return domain.MassBalanceInput{
		ShiftID:                  shiftID,
		MeasuredAt:               measuredAt,
		PitDispatchOreKg:         120_000_000,
		CrusherBeltScaleOreKg:    119_520_000 + beltDelta,
		ConcentratorFeedOreKg:    119_500_000,
		FeedCuGradePPM:           5_800, // 0.58% Cu -> 693,100,000,000 mg Cu
		ConcentrateMassKg:        2_315_000,
		ConcentrateCuGradePPM:    265_000, // 26.50% Cu -> 613,475,000,000 mg Cu (88.51% recovery)
		TailingMassKg:            117_185_000,
		TailingCuGradePPM:        670, // 0.067% Cu -> 78,513,950,000 mg Cu (0.16% closure error)
		SmelterFeedConcentrateKg: 2_315_000,
		SmelterCathodeCuKg:       598_100, // 97.49% smelter recovery
		TargetRecoveryBps:        8_800,   // 88.00%
		FleetFuelLitres:          48_100 + fuelJitter,
		FleetHaulTonneKm:         520_000,
		BaselineFuelLPerKtKmBps:  9_200, // 92.00 L/(kt*km)
	}
}

func buildFaultMassBalance(shiftID string, measuredAt time.Time) domain.MassBalanceInput {
	// Deliberate metallurgical & energy reconciliation anomalies:
	// - BIJIH013: Pit dispatch 125,000,000 kg vs crusher belt 118,500,000 kg (5.20% variance)
	// - BIJIH014: Cu closure error 4.83% (> 3%)
	// - BIJIH015: Cu recovery 81.20% (vs 88.00% target)
	// - BIJIH016: Fuel intensity 112.24 L/(kt*km) vs 92.00 baseline (+22.00% drift)
	return domain.MassBalanceInput{
		ShiftID:                  shiftID,
		MeasuredAt:               measuredAt,
		PitDispatchOreKg:         125_000_000,
		CrusherBeltScaleOreKg:    118_500_000,
		ConcentratorFeedOreKg:    118_500_000,
		FeedCuGradePPM:           5_800, // 687,300,000,000 mg Cu
		ConcentrateMassKg:        2_146_500,
		ConcentrateCuGradePPM:    260_000, // 558,090,000,000 mg Cu (81.20% recovery)
		TailingMassKg:            116_353_500,
		TailingCuGradePPM:        825, // 95,991,637,500 mg Cu (4.83% closure error)
		SmelterFeedConcentrateKg: 2_146_500,
		SmelterCathodeCuKg:       541_350, // 97.00% smelter recovery
		TargetRecoveryBps:        8_800,   // 88.00%
		FleetFuelLitres:          56_120,  // 11,224 bps vs 9,200 baseline (+22.00%)
		FleetHaulTonneKm:         500_000,
		BaselineFuelLPerKtKmBps:  9_200, // 92.00 L/(kt*km)
	}
}

func cloneFrame(f domain.TelemetryFrame) domain.TelemetryFrame {
	cloneFloat := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		return domain.Float64Ptr(*p)
	}
	cloneBool := func(p *bool) *bool {
		if p == nil {
			return nil
		}
		return domain.BoolPtr(*p)
	}
	f.PayloadTonnes = cloneFloat(f.PayloadTonnes)
	f.SpeedKmh = cloneFloat(f.SpeedKmh)
	f.GradePct = cloneFloat(f.GradePct)
	f.FuelRateLph = cloneFloat(f.FuelRateLph)
	f.HaulDistanceKm = cloneFloat(f.HaulDistanceKm)
	f.TireTKPH = cloneFloat(f.TireTKPH)
	f.FatigueScore = cloneFloat(f.FatigueScore)
	f.Microsleep = cloneBool(f.Microsleep)
	f.CoolantTempC = cloneFloat(f.CoolantTempC)
	f.OilPressureKPa = cloneFloat(f.OilPressureKPa)
	f.VibrationRMSMmS = cloneFloat(f.VibrationRMSMmS)
	f.ThroughputTph = cloneFloat(f.ThroughputTph)
	f.PowerMW = cloneFloat(f.PowerMW)
	f.MatteTempC = cloneFloat(f.MatteTempC)
	f.SO2OffGasPPM = cloneFloat(f.SO2OffGasPPM)
	return f
}

func clampTick(target, ticks int) int {
	if ticks <= 0 {
		return 0
	}
	if target >= ticks {
		return ticks - 1
	}
	return target
}

func randRange2(rng *rand.Rand, minV, maxV float64) float64 {
	return round2(minV + rng.Float64()*(maxV-minV))
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
