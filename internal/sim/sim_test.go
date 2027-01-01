package sim

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/reconcile"
	"github.com/AriesDjae/bijih/internal/rules"
)

func TestDefaultAssets(t *testing.T) {
	assets := DefaultAssets()
	if len(assets) != 13 {
		t.Fatalf("expected 13 default assets, got %d", len(assets))
	}

	wantFLOCs := map[string]string{
		"HT-793-01":  "SITE-PIT-HT793-01",
		"HT-793-02":  "SITE-PIT-HT793-02",
		"HT-793-03":  "SITE-PIT-HT793-03",
		"HT-793-04":  "SITE-PIT-HT793-04",
		"HT-793-05":  "SITE-PIT-HT793-05",
		"HT-793-06":  "SITE-PIT-HT793-06",
		"SH-6060-01": "SITE-PIT-SH6060-01",
		"SH-6060-02": "SITE-PIT-SH6060-02",
		"CR-PRI-01":  "SITE-CRUSH-PRI-01",
		"ML-SAG-01":  "SITE-MILL-SAG-01",
		"ML-FLOT-01": "SITE-MILL-FLOT-01",
		"SM-FF-01":   "SITE-SMELT-FF-01",
		"SM-OG-01":   "SITE-SMELT-OG-01",
	}

	seen := make(map[string]bool, len(assets))
	for _, a := range assets {
		seen[a.ID] = true
		if wantFLOCs[a.ID] != a.FunctionalLocation {
			t.Errorf("asset %s floc=%q, want %q", a.ID, a.FunctionalLocation, wantFLOCs[a.ID])
		}
		if a.Kind == domain.AssetSAGMill && a.BaselineKWhPerT != 12.5 {
			t.Errorf("SAG mill BaselineKWhPerT=%v, want 12.5", a.BaselineKWhPerT)
		}
		if a.Kind == domain.AssetHaulTruck && a.BaselineFuelPerKt != 92.0 {
			t.Errorf("haul truck %s BaselineFuelPerKt=%v, want 92.0", a.ID, a.BaselineFuelPerKt)
		}
	}
	if len(seen) != 13 {
		t.Fatalf("expected 13 unique asset IDs, got %d", len(seen))
	}

	// Ensure DefaultAssets returns an independent slice copy.
	assets[0].ID = "MUTATED"
	if fresh := DefaultAssets(); fresh[0].ID == "MUTATED" {
		t.Fatal("DefaultAssets returned shared mutable slice")
	}
}

func TestDeterminismAndDefaultTicks(t *testing.T) {
	scenarios := []Scenario{ScenarioNominal, ScenarioFaultShift, ScenarioOutageStorm, ScenarioSmelterUpset}
	for _, sc := range scenarios {
		ds1 := GenerateShift(42, sc, 0) // <= 0 defaults to 30
		ds2 := GenerateShift(42, sc, 30)
		if !reflect.DeepEqual(ds1, ds2) {
			t.Fatalf("scenario %s not deterministic for identical seed/ticks", sc)
		}

		dsDiff := GenerateShift(43, sc, 30)
		if reflect.DeepEqual(ds1.Frames, dsDiff.Frames) {
			t.Fatalf("scenario %s produced identical frames for different seeds", sc)
		}
		if ds1.Frames[0].Timestamp != time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) {
			t.Fatalf("unexpected first timestamp: %v", ds1.Frames[0].Timestamp)
		}
	}
}

func TestAllFramesAndMassBalanceValid(t *testing.T) {
	scenarios := []Scenario{ScenarioNominal, ScenarioFaultShift, ScenarioOutageStorm, ScenarioSmelterUpset}
	seeds := []int64{1, 42, 2026}
	for _, sc := range scenarios {
		for _, seed := range seeds {
			ds := GenerateShift(seed, sc, 30)
			if len(ds.Frames) == 0 {
				t.Fatalf("scenario %s seed %d produced no frames", sc, seed)
			}
			for i, f := range ds.Frames {
				if err := domain.ValidateFrame(f); err != nil {
					t.Fatalf("scenario %s seed %d frame %d invalid: %v", sc, seed, i, err)
				}
			}
			if err := domain.ValidateMassBalanceInput(ds.MassBalance); err != nil {
				t.Fatalf("scenario %s seed %d mass balance invalid: %v", sc, seed, err)
			}
		}
	}
}

func TestNominalCleanliness(t *testing.T) {
	for _, seed := range []int64{7, 42, 999} {
		ds := GenerateShift(seed, ScenarioNominal, 30)
		if ds.ExpectedFaultRules != nil {
			t.Fatalf("nominal ExpectedFaultRules = %v, want nil", ds.ExpectedFaultRules)
		}
		if len(ds.Frames) != 13*30 {
			t.Fatalf("nominal frame count = %d, want %d", len(ds.Frames), 13*30)
		}

		seenKeys := make(map[string]bool, len(ds.Frames))
		byAsset := make(map[string][]domain.TelemetryFrame, 13)
		for _, f := range ds.Frames {
			key := domain.DedupKey(f.AssetID, f.EventID)
			if seenKeys[key] {
				t.Fatalf("unexpected duplicate frame in nominal: %s", key)
			}
			seenKeys[key] = true
			if f.BufferedReplay {
				t.Fatalf("unexpected BufferedReplay=true in nominal on %s", f.AssetID)
			}
			if skew := f.ReceivedAt.Sub(f.Timestamp); skew < 0 || skew > 10*time.Second {
				t.Fatalf("unexpected clock skew %v in nominal on %s", skew, f.AssetID)
			}
			if f.FatigueScore != nil && *f.FatigueScore >= 60 {
				t.Fatalf("high fatigue %v in nominal", *f.FatigueScore)
			}
			if f.Microsleep != nil && *f.Microsleep {
				t.Fatal("microsleep=true in nominal")
			}
			if f.SpeedKmh != nil && *f.SpeedKmh > 28 {
				t.Fatalf("overspeed %v in nominal", *f.SpeedKmh)
			}
			if f.CoolantTempC != nil && *f.CoolantTempC > 95 {
				t.Fatalf("high coolant %v in nominal", *f.CoolantTempC)
			}
			if f.TireTKPH != nil && *f.TireTKPH > 1000 {
				t.Fatalf("high TKPH %v in nominal", *f.TireTKPH)
			}
			if f.OilPressureKPa != nil && *f.OilPressureKPa < 320 {
				t.Fatalf("low oil pressure %v in nominal", *f.OilPressureKPa)
			}
			if f.VibrationRMSMmS != nil && *f.VibrationRMSMmS > 3.6 {
				t.Fatalf("high vibration %v in nominal", *f.VibrationRMSMmS)
			}
			if f.SO2OffGasPPM != nil && *f.SO2OffGasPPM > 120 {
				t.Fatalf("high SO2 %v in nominal", *f.SO2OffGasPPM)
			}
			if f.AssetID == "ML-SAG-01" && f.PowerMW != nil && f.ThroughputTph != nil {
				kwhPerT := (*f.PowerMW * 1000.0) / *f.ThroughputTph
				if math.Abs(kwhPerT-12.5)/12.5 > 0.05 {
					t.Fatalf("nominal SAG specific energy drift too high: %.2f kWh/t", kwhPerT)
				}
			}
			byAsset[f.AssetID] = append(byAsset[f.AssetID], f)
		}

		// Verify 60s spacing and non-frozen vibration on every asset.
		for assetID, af := range byAsset {
			if len(af) != 30 {
				t.Fatalf("asset %s has %d frames, want 30", assetID, len(af))
			}
			for i := 1; i < len(af); i++ {
				if gap := af[i].Timestamp.Sub(af[i-1].Timestamp); gap != 60*time.Second {
					t.Fatalf("asset %s unexpected gap %v at idx %d", assetID, gap, i)
				}
				if af[i].VibrationRMSMmS != nil && af[i-1].VibrationRMSMmS != nil &&
					*af[i].VibrationRMSMmS == *af[i-1].VibrationRMSMmS {
					t.Fatalf("asset %s consecutive identical vibration %v at idx %d", assetID, *af[i].VibrationRMSMmS, i)
				}
			}
		}

		// Verify nominal mass balance tolerances including moisture, Au, solids conservation & telemetry coupling.
		mb := ds.MassBalance
		if mb.FeedMoistureBps != 450 || mb.ConcMoistureBps != 850 {
			t.Fatalf("nominal moisture = (%d, %d), want (450, 850)", mb.FeedMoistureBps, mb.ConcMoistureBps)
		}
		if mb.FeedAuGradePPB != 450 || mb.ConcentrateAuGradePPB != 18_500 || mb.SmelterDoreAuGrams <= 0 {
			t.Fatalf("nominal Au fields missing: feed=%d conc=%d dore=%d", mb.FeedAuGradePPB, mb.ConcentrateAuGradePPB, mb.SmelterDoreAuGrams)
		}
		// Verify PitDispatchOreKg, FleetFuelLitres, FleetHaulTonneKm are physically coupled to haul-truck telemetry.
		var sumPayload, sumFuel, sumTkm float64
		for _, f := range ds.Frames {
			if f.AssetKind == domain.AssetHaulTruck {
				sumPayload += *f.PayloadTonnes
				sumFuel += *f.FuelRateLph
				sumTkm += (*f.PayloadTonnes) * (*f.HaulDistanceKm)
			}
		}
		wantPitKg := int64(math.Round((sumPayload / 30.0) * 12.0 * haulCyclesPerHour * 1000.0))
		wantFuelL := int64(math.Round((sumFuel / 30.0) * 12.0))
		wantTkm := int64(math.Round((sumTkm / 30.0) * 12.0 * haulCyclesPerHour))
		if mb.PitDispatchOreKg != wantPitKg || mb.FleetFuelLitres != wantFuelL || mb.FleetHaulTonneKm != wantTkm {
			t.Fatalf("telemetry coupling mismatch: got pit=%d fuel=%d tkm=%d, want pit=%d fuel=%d tkm=%d",
				mb.PitDispatchOreKg, mb.FleetFuelLitres, mb.FleetHaulTonneKm, wantPitKg, wantFuelL, wantTkm)
		}

		rep, err := reconcile.Reconcile(mb)
		if err != nil {
			t.Fatalf("reconcile nominal failed: %v", err)
		}
		if !rep.Balanced || len(rep.Alerts) != 0 {
			t.Fatalf("nominal reconcile not clean: balanced=%v alerts=%+v", rep.Balanced, rep.Alerts)
		}
		if rep.SolidsClosureErrorBps != 0 {
			t.Fatalf("nominal SolidsClosureErrorBps = %d, want 0", rep.SolidsClosureErrorBps)
		}
		if rep.SmelterAuRecoveryBps < 9600 || rep.SmelterAuRecoveryBps > 9700 {
			t.Fatalf("nominal SmelterAuRecoveryBps = %d, want ~9650", rep.SmelterAuRecoveryBps)
		}
		haulVarPct := math.Abs(float64(rep.HaulageVarianceBps)) / 100.0
		if haulVarPct >= 0.8 {
			t.Fatalf("nominal haulage variance %.3f%% >= 0.8%%", haulVarPct)
		}
		if math.Abs(float64(rep.ClosureErrorBps))/100.0 >= 0.5 {
			t.Fatalf("nominal Cu closure error %.3f%% >= 0.5%%", float64(rep.ClosureErrorBps)/100.0)
		}
		if rep.CuRecoveryBps < 8800 || rep.CuRecoveryBps > 8900 {
			t.Fatalf("nominal Cu recovery %d bps outside ~88.5%%", rep.CuRecoveryBps)
		}
		if math.Abs(float64(rep.FuelDriftBps))/100.0 >= 2.0 {
			t.Fatalf("nominal fuel drift %.2f%% >= 2%%", float64(rep.FuelDriftBps)/100.0)
		}
	}
}

func TestFaultShiftAnomalies(t *testing.T) {
	ds := GenerateShift(42, ScenarioFaultShift, 30)

	wantRules := []string{
		"BIJIH001", "BIJIH002", "BIJIH003", "BIJIH004",
		"BIJIH005", "BIJIH006", "BIJIH007", "BIJIH008",
		"BIJIH009", "BIJIH010", "BIJIH011", "BIJIH012",
		"BIJIH013", "BIJIH014", "BIJIH015", "BIJIH016",
	}
	if !reflect.DeepEqual(ds.ExpectedFaultRules, wantRules) {
		t.Fatalf("ExpectedFaultRules=%v, want %v", ds.ExpectedFaultRules, wantRules)
	}

	byAsset := make(map[string][]domain.TelemetryFrame)
	for _, f := range ds.Frames {
		byAsset[f.AssetID] = append(byAsset[f.AssetID], f)
	}

	// BIJIH001 & BIJIH002 on HT-793-02
	var foundFatigue, foundOverspeed bool
	for _, f := range byAsset["HT-793-02"] {
		if f.FatigueScore != nil && *f.FatigueScore == 91.0 && f.Microsleep != nil && *f.Microsleep {
			foundFatigue = true
		}
		if f.SpeedKmh != nil && *f.SpeedKmh == 42.0 &&
			f.GradePct != nil && *f.GradePct == -8.5 &&
			f.PayloadTonnes != nil && *f.PayloadTonnes == 225.0 {
			foundOverspeed = true
		}
	}
	if !foundFatigue {
		t.Error("missing BIJIH001 fatigue+microsleep on HT-793-02")
	}
	if !foundOverspeed {
		t.Error("missing BIJIH002 loaded downgrade overspeed on HT-793-02")
	}

	// BIJIH005 & BIJIH006 on HT-793-03
	ht03 := byAsset["HT-793-03"]
	if len(ht03) != 30 {
		t.Fatalf("expected 30 frames for HT-793-03, got %d", len(ht03))
	}
	if *ht03[10].VibrationRMSMmS != 4.0 || *ht03[18].VibrationRMSMmS != 8.8 {
		t.Errorf("BIJIH005 ramp endpoints = (%v, %v), want (4.0, 8.8)", *ht03[10].VibrationRMSMmS, *ht03[18].VibrationRMSMmS)
	}
	for tick := 11; tick <= 18; tick++ {
		if *ht03[tick].VibrationRMSMmS <= *ht03[tick-1].VibrationRMSMmS {
			t.Errorf("BIJIH005 ramp not strictly increasing at tick %d: %v <= %v",
				tick, *ht03[tick].VibrationRMSMmS, *ht03[tick-1].VibrationRMSMmS)
		}
	}
	var foundCoolant bool
	for _, f := range ht03 {
		if f.CoolantTempC != nil && *f.CoolantTempC == 112.5 {
			foundCoolant = true
		}
	}
	if !foundCoolant {
		t.Error("missing BIJIH006 coolant 112.5 C on HT-793-03")
	}

	// BIJIH007 & BIJIH009 on HT-793-05
	var foundTKPH, foundOilCollapse bool
	for _, f := range byAsset["HT-793-05"] {
		if f.TireTKPH != nil && *f.TireTKPH == 1225.0 {
			foundTKPH = true
		}
		if f.Running && f.OilPressureKPa != nil && *f.OilPressureKPa == 142.0 {
			foundOilCollapse = true
		}
	}
	if !foundTKPH {
		t.Error("missing BIJIH007 tire TKPH 1225 on HT-793-05")
	}
	if !foundOilCollapse {
		t.Error("missing BIJIH009 oil pressure 142 kPa while running on HT-793-05")
	}

	// BIJIH008 on ML-SAG-01
	var foundSAGAnomaly bool
	for _, f := range byAsset["ML-SAG-01"] {
		if f.PowerMW != nil && *f.PowerMW == 29.5 && f.ThroughputTph != nil && *f.ThroughputTph == 1800.0 {
			foundSAGAnomaly = true
		}
	}
	if !foundSAGAnomaly {
		t.Error("missing BIJIH008 SAG specific energy anomaly on ML-SAG-01")
	}

	// BIJIH003 on SM-OG-01
	var foundSO2 bool
	for _, f := range byAsset["SM-OG-01"] {
		if f.SO2OffGasPPM != nil && *f.SO2OffGasPPM == 315.0 {
			foundSO2 = true
		}
	}
	if !foundSO2 {
		t.Error("missing BIJIH003 SO2 spike 315 ppm on SM-OG-01")
	}

	// BIJIH004 & BIJIH011 on SH-6060-01
	sh01 := byAsset["SH-6060-01"]
	var maxGap time.Duration
	maxFrozenRun := 0
	currentFrozen := 0
	for i, f := range sh01 {
		if i > 0 {
			if gap := f.Timestamp.Sub(sh01[i-1].Timestamp); gap > maxGap {
				maxGap = gap
			}
		}
		if f.VibrationRMSMmS != nil && *f.VibrationRMSMmS == 3.45 {
			currentFrozen++
			if currentFrozen > maxFrozenRun {
				maxFrozenRun = currentFrozen
			}
		} else {
			currentFrozen = 0
		}
	}
	if maxGap != 300*time.Second {
		t.Errorf("BIJIH004 SH-6060-01 max heartbeat gap = %v, want 300s", maxGap)
	}
	if maxFrozenRun != 7 {
		t.Errorf("BIJIH011 SH-6060-01 frozen 3.45 mm/s streak = %d, want 7", maxFrozenRun)
	}

	// BIJIH012 on HT-793-04
	var foundClockSkew bool
	for _, f := range byAsset["HT-793-04"] {
		if !f.BufferedReplay && f.ReceivedAt.Sub(f.Timestamp) == 210*time.Second {
			foundClockSkew = true
		}
	}
	if !foundClockSkew {
		t.Error("missing BIJIH012 non-buffered +210s clock skew on HT-793-04")
	}

	// BIJIH010 on HT-793-06
	seen06 := make(map[string]int)
	buffered06 := 0
	dup06 := 0
	for _, f := range byAsset["HT-793-06"] {
		if f.BufferedReplay {
			buffered06++
		}
		seen06[f.EventID]++
		if seen06[f.EventID] > 1 {
			dup06++
		}
	}
	if dup06 != 8 {
		t.Errorf("BIJIH010 HT-793-06 duplicate frames = %d, want 8", dup06)
	}
	if buffered06 < 8 {
		t.Errorf("BIJIH010 HT-793-06 buffered frames = %d, want >= 8", buffered06)
	}

	// BIJIH013..BIJIH016 on MassBalance (with non-zero moisture & Au, BIJIH018 kept silent)
	mb := ds.MassBalance
	if mb.FeedMoistureBps == 0 || mb.ConcMoistureBps == 0 || mb.FeedAuGradePPB == 0 {
		t.Errorf("expected non-zero moisture and Au grades in fault_shift: %+v", mb)
	}
	rep, err := reconcile.Reconcile(mb)
	if err != nil {
		t.Fatalf("reconcile fault_shift failed: %v", err)
	}
	if rep.HaulageVarianceBps < 515 || rep.HaulageVarianceBps > 525 {
		t.Errorf("BIJIH013 haulage variance = %d bps, want ~520 bps", rep.HaulageVarianceBps)
	}
	if rep.ClosureErrorBps <= 300 {
		t.Errorf("BIJIH014 closure error = %d bps, want > 300 bps", rep.ClosureErrorBps)
	}
	if rep.CuRecoveryBps < 8100 || rep.CuRecoveryBps > 8140 {
		t.Errorf("BIJIH015 Cu recovery = %d bps, want ~8120 bps", rep.CuRecoveryBps)
	}
	if rep.FuelDriftBps < 2150 || rep.FuelDriftBps > 2250 {
		t.Errorf("BIJIH016 fuel drift = %d bps, want ~+2200 bps", rep.FuelDriftBps)
	}
	if rep.SmelterRecoveryBps < 9650 || rep.SolidsClosureErrorBps > 150 || rep.AuClosureErrorBps > 200 {
		t.Errorf("fault_shift must stay clear of BIJIH018: smelter=%d solids=%d au=%d", rep.SmelterRecoveryBps, rep.SolidsClosureErrorBps, rep.AuClosureErrorBps)
	}
	gotMBRules := make(map[string]bool)
	for _, a := range rep.Alerts {
		gotMBRules[a.RuleID] = true
	}
	for _, want := range []string{"BIJIH013", "BIJIH014", "BIJIH015", "BIJIH016"} {
		if !gotMBRules[want] {
			t.Errorf("missing %s from fault_shift reconcile alerts", want)
		}
	}
	if gotMBRules["BIJIH018"] {
		t.Errorf("unexpected BIJIH018 in fault_shift reconcile alerts")
	}
}

func TestSmelterUpsetScenario(t *testing.T) {
	ds := GenerateShift(42, ScenarioSmelterUpset, 30)
	wantRules := []string{"BIJIH003", "BIJIH017", "BIJIH018"}
	if !reflect.DeepEqual(ds.ExpectedFaultRules, wantRules) {
		t.Fatalf("ExpectedFaultRules=%v, want %v", ds.ExpectedFaultRules, wantRules)
	}

	var foundSurge, foundDip, foundSO2 bool
	for _, f := range ds.Frames {
		if f.AssetID == "SM-FF-01" && f.MatteTempC != nil {
			if *f.MatteTempC == 1332.0 {
				foundSurge = true
			}
			if *f.MatteTempC < 1180.0 {
				foundDip = true
			}
		}
		if f.AssetID == "SM-OG-01" && f.SO2OffGasPPM != nil && *f.SO2OffGasPPM == 340.0 {
			foundSO2 = true
		}
	}
	if !foundSurge || !foundDip || !foundSO2 {
		t.Fatalf("missing smelter_upset telemetry spikes: surge=%v dip=%v so2=%v", foundSurge, foundDip, foundSO2)
	}

	eng := rules.NewEngine(ds.Assets)
	streamAlerts, _ := eng.EvaluateStream(ds.Frames, 0)
	mbRep, err := reconcile.Reconcile(ds.MassBalance)
	if err != nil {
		t.Fatalf("reconcile smelter_upset failed: %v", err)
	}
	if mbRep.Balanced {
		t.Fatalf("expected smelter_upset Balanced=false")
	}
	if mbRep.SmelterRecoveryBps < 9200 || mbRep.SmelterRecoveryBps > 9300 {
		t.Errorf("smelter_upset SmelterRecoveryBps = %d, want ~9250", mbRep.SmelterRecoveryBps)
	}
	if mbRep.SolidsClosureErrorBps < 280 || mbRep.SolidsClosureErrorBps > 340 {
		t.Errorf("smelter_upset SolidsClosureErrorBps = %d, want ~310", mbRep.SolidsClosureErrorBps)
	}
	if mbRep.AuClosureErrorBps < 450 || mbRep.AuClosureErrorBps > 510 {
		t.Errorf("smelter_upset AuClosureErrorBps = %d, want ~480", mbRep.AuClosureErrorBps)
	}

	gotSet := make(map[string]bool)
	for _, a := range append(streamAlerts, mbRep.Alerts...) {
		gotSet[a.RuleID] = true
	}
	wantSet := map[string]bool{"BIJIH003": true, "BIJIH017": true, "BIJIH018": true}
	if !reflect.DeepEqual(gotSet, wantSet) {
		t.Fatalf("smelter_upset triggered rules = %v, want %v", gotSet, wantSet)
	}
}

func TestOutageStormBufferedDuplicatesAndFaults(t *testing.T) {
	ds := GenerateShift(77, ScenarioOutageStorm, 30)

	seenPit := make(map[string]bool)
	uniquePit := 0
	uniquePitBuffered := 0
	dupPit := 0

	var foundFatigue, foundCoolant, foundOil, foundSO2 bool

	for _, f := range ds.Frames {
		if f.Zone == domain.ZoneOpenPit {
			key := domain.DedupKey(f.AssetID, f.EventID)
			if seenPit[key] {
				dupPit++
			} else {
				seenPit[key] = true
				uniquePit++
				if f.BufferedReplay {
					uniquePitBuffered++
					if f.ReceivedAt.Sub(f.Timestamp) < 60*time.Second {
						t.Errorf("buffered pit frame %s not delayed: skew=%v", key, f.ReceivedAt.Sub(f.Timestamp))
					}
				}
			}
		}
		if f.AssetID == "HT-793-02" && f.FatigueScore != nil && *f.FatigueScore >= 85 && f.Microsleep != nil && *f.Microsleep {
			foundFatigue = true
		}
		if f.AssetID == "HT-793-03" && f.CoolantTempC != nil && *f.CoolantTempC >= 110 {
			foundCoolant = true
		}
		if f.AssetID == "HT-793-05" && f.Running && f.OilPressureKPa != nil && *f.OilPressureKPa <= 150 {
			foundOil = true
		}
		if f.AssetID == "SM-OG-01" && f.SO2OffGasPPM != nil && *f.SO2OffGasPPM >= 300 {
			foundSO2 = true
		}
	}

	if uniquePit != 8*30 {
		t.Fatalf("expected 240 unique pit frames, got %d", uniquePit)
	}
	if uniquePitBuffered != uniquePit/2 {
		t.Fatalf("expected 50%% (%d) unique pit frames buffered, got %d", uniquePit/2, uniquePitBuffered)
	}
	if dupPit != uniquePit/5 {
		t.Fatalf("expected 20%% (%d) duplicated pit EventIDs, got %d", uniquePit/5, dupPit)
	}
	if !foundFatigue || !foundCoolant || !foundOil || !foundSO2 {
		t.Fatalf("missing outage storm faults: fatigue=%v coolant=%v oil=%v so2=%v",
			foundFatigue, foundCoolant, foundOil, foundSO2)
	}
}
