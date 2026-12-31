package rules_test

import (
	"sync"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/rules"
)

func TestCatalogAndLookup(t *testing.T) {
	cat := rules.Catalog()
	if len(cat) != 16 {
		t.Fatalf("expected 16 rules in catalog, got %d", len(cat))
	}

	want := []struct {
		id     string
		sev    domain.Severity
		cat    domain.RuleCategory
		wo     bool
		notif  string
		damage string
	}{
		{"BIJIH001", domain.SeverityCritical, domain.CategorySafety, true, "M2", "SAFE-FAT"},
		{"BIJIH002", domain.SeverityHigh, domain.CategorySafety, false, "M3", "SAFE-SPD"},
		{"BIJIH003", domain.SeverityCritical, domain.CategorySafety, true, "M2", "ENV-SO2"},
		{"BIJIH004", domain.SeverityHigh, domain.CategorySafety, true, "M2", "OT-STALE"},
		{"BIJIH005", domain.SeverityHigh, domain.CategoryPredictive, true, "M1", "MECH-BRG"},
		{"BIJIH006", domain.SeverityCritical, domain.CategoryPredictive, true, "M2", "THERM-CL"},
		{"BIJIH007", domain.SeverityHigh, domain.CategoryPredictive, true, "M1", "TIRE-TKPH"},
		{"BIJIH008", domain.SeverityMedium, domain.CategoryPredictive, true, "M1", "MILL-EFF"},
		{"BIJIH009", domain.SeverityCritical, domain.CategoryPredictive, true, "M2", "HYD-OIL"},
		{"BIJIH010", domain.SeverityMedium, domain.CategoryIntegrity, false, "M3", "OT-DUP"},
		{"BIJIH011", domain.SeverityMedium, domain.CategoryIntegrity, true, "M1", "OT-PLC"},
		{"BIJIH012", domain.SeverityLow, domain.CategoryIntegrity, false, "M3", "OT-CLK"},
		{"BIJIH013", domain.SeverityHigh, domain.CategoryReconciliation, true, "M1", "REC-HAUL"},
		{"BIJIH014", domain.SeverityHigh, domain.CategoryReconciliation, true, "M1", "REC-CU"},
		{"BIJIH015", domain.SeverityMedium, domain.CategoryReconciliation, false, "M3", "REC-REC"},
		{"BIJIH016", domain.SeverityMedium, domain.CategoryReconciliation, false, "M3", "EFF-FUEL"},
	}

	for i, w := range want {
		got := cat[i]
		if got.ID != w.id || got.Severity != w.sev || got.Category != w.cat ||
			got.GeneratesWorkOrder != w.wo || got.SAPNotifType != w.notif || got.SAPDamageCode != w.damage {
			t.Errorf("catalog[%d] mismatch: got %+v, want %+v", i, got, w)
		}
		if got.Title == "" || got.Description == "" || got.RecommendedAction == "" {
			t.Errorf("catalog[%d] (%s) has empty descriptive fields", i, got.ID)
		}
		looked, ok := rules.Lookup(w.id)
		if !ok || looked != got {
			t.Errorf("Lookup(%q) = (%+v, %v), want (%+v, true)", w.id, looked, ok, got)
		}
	}

	if _, ok := rules.Lookup("BIJIH999"); ok {
		t.Errorf("expected Lookup(BIJIH999) to return false")
	}

	// Verify returned slice is a defensive copy.
	cat[0].Title = "MUTATED"
	again, _ := rules.Lookup("BIJIH001")
	if again.Title == "MUTATED" {
		t.Fatalf("Catalog() did not return an isolated copy")
	}
}

func baseFrame(assetID string, kind domain.AssetKind, zone domain.SiteZone, seq uint64, ts time.Time) domain.TelemetryFrame {
	return domain.TelemetryFrame{
		EventID:    "EVT-" + assetID + "-" + ts.Format("150405") + "-" + string(rune('A'+seq%26)),
		Sequence:   seq,
		AssetID:    assetID,
		AssetKind:  kind,
		Zone:       zone,
		ShiftID:    "SHIFT-2026-D1",
		Timestamp:  ts,
		ReceivedAt: ts.Add(2 * time.Second),
		Running:    true,
	}
}

func hasRule(alerts []domain.Alert, ruleID string) bool {
	for _, a := range alerts {
		if a.RuleID == ruleID {
			return true
		}
	}
	return false
}

func countRule(alerts []domain.Alert, ruleID string) int {
	n := 0
	for _, a := range alerts {
		if a.RuleID == ruleID {
			n++
		}
	}
	return n
}

func TestRulesBIJIH001ToBIJIH012(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	assets := []domain.Asset{
		{ID: "HT-01", Name: "Haul Truck 01", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit, FunctionalLocation: "PIT-HT-01"},
		{ID: "SAG-01", Name: "SAG Mill 01", Kind: domain.AssetSAGMill, Zone: domain.ZoneConcentrator, FunctionalLocation: "CONC-SAG-01", BaselineKWhPerT: 10.0},
		{ID: "SAG-02", Name: "SAG Mill 02 Default", Kind: domain.AssetSAGMill, Zone: domain.ZoneConcentrator, FunctionalLocation: "CONC-SAG-02"},
		{ID: "SM-OG-01", Name: "OffGas Plant 01", Kind: domain.AssetOffGasPlant, Zone: domain.ZoneSmelter, FunctionalLocation: "SMLT-OG-01"},
	}
	eng := rules.NewEngine(assets)

	t.Run("BIJIH001_FatigueAndMicrosleep", func(t *testing.T) {
		// Nominal: silent
		nom := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		nom.Microsleep = domain.BoolPtr(false)
		nom.FatigueScore = domain.Float64Ptr(84.9)
		alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{nom}, 0)
		if hasRule(alerts, "BIJIH001") {
			t.Fatalf("unexpected BIJIH001 on nominal frame: %+v", alerts)
		}

		// Microsleep true
		f1 := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0)
		f1.Microsleep = domain.BoolPtr(true)
		alerts, _ = eng.EvaluateStream([]domain.TelemetryFrame{f1}, 0)
		if !hasRule(alerts, "BIJIH001") {
			t.Fatalf("expected BIJIH001 on microsleep=true")
		}

		// Fatigue >= 85
		f2 := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 3, t0)
		f2.FatigueScore = domain.Float64Ptr(85.0)
		alerts, _ = eng.EvaluateStream([]domain.TelemetryFrame{f2}, 0)
		if !hasRule(alerts, "BIJIH001") {
			t.Fatalf("expected BIJIH001 on fatigue_score=85.0")
		}
	})

	t.Run("BIJIH002_LoadedDowngradeOverspeed", func(t *testing.T) {
		// Boundary nominal cases: speed=35, grade=-5.9, payload=179.9
		for _, tc := range []struct {
			spd, grd, pay float64
		}{
			{35.0, -7.0, 220.0},
			{42.0, -5.9, 220.0},
			{42.0, -7.0, 179.9},
		} {
			f := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
			f.SpeedKmh = domain.Float64Ptr(tc.spd)
			f.GradePct = domain.Float64Ptr(tc.grd)
			f.PayloadTonnes = domain.Float64Ptr(tc.pay)
			alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{f}, 0)
			if hasRule(alerts, "BIJIH002") {
				t.Fatalf("unexpected BIJIH002 for %+v", tc)
			}
		}

		// Violated: speed > 35, grade <= -6.0, payload >= 180
		f := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0)
		f.SpeedKmh = domain.Float64Ptr(35.5)
		f.GradePct = domain.Float64Ptr(-6.0)
		f.PayloadTonnes = domain.Float64Ptr(180.0)
		alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{f}, 0)
		if !hasRule(alerts, "BIJIH002") {
			t.Fatalf("expected BIJIH002 to fire")
		}
	})

	t.Run("BIJIH003_SmelterSO2Breach", func(t *testing.T) {
		nom := baseFrame("SM-OG-01", domain.AssetOffGasPlant, domain.ZoneSmelter, 1, t0)
		nom.SO2OffGasPPM = domain.Float64Ptr(249.9)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{nom}, 0); hasRule(alerts, "BIJIH003") {
			t.Fatalf("unexpected BIJIH003 below 250 ppm")
		}

		bad := baseFrame("SM-OG-01", domain.AssetOffGasPlant, domain.ZoneSmelter, 2, t0)
		bad.SO2OffGasPPM = domain.Float64Ptr(250.0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{bad}, 0); !hasRule(alerts, "BIJIH003") {
			t.Fatalf("expected BIJIH003 at 250 ppm")
		}
	})

	t.Run("BIJIH004_HeartbeatTimeout", func(t *testing.T) {
		// Exactly 180s gap: silent
		f1 := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		f2 := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0.Add(180*time.Second))
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{f1, f2}, 0); hasRule(alerts, "BIJIH004") {
			t.Fatalf("unexpected BIJIH004 on exact 180s gap")
		}

		// 181s gap: fires
		f3 := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 3, t0.Add(181*time.Second))
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{f1, f3}, 0); !hasRule(alerts, "BIJIH004") {
			t.Fatalf("expected BIJIH004 on 181s gap")
		}
	})

	t.Run("BIJIH005_VibrationEWMAAndSlope", func(t *testing.T) {
		// Nominal low vibration
		var nomFrames []domain.TelemetryFrame
		for i, v := range []float64{3.0, 3.1, 3.2, 3.3, 3.4} {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(v)
			nomFrames = append(nomFrames, f)
		}
		if alerts, _ := eng.EvaluateStream(nomFrames, 0); hasRule(alerts, "BIJIH005") {
			t.Fatalf("unexpected BIJIH005 on nominal vibration")
		}

		// High slope (>= 0.4) but latest < 5.5 -> silent
		var lowLatest []domain.TelemetryFrame
		for i, v := range []float64{3.4, 3.9, 4.4, 4.9, 5.4} {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(v)
			lowLatest = append(lowLatest, f)
		}
		if alerts, _ := eng.EvaluateStream(lowLatest, 0); hasRule(alerts, "BIJIH005") {
			t.Fatalf("unexpected BIJIH005 when latest < 5.5")
		}

		// Linear slope >= 0.4 with latest >= 5.5 (EWMA remains < 7.5) -> fires
		var slopeRamp []domain.TelemetryFrame
		for i, v := range []float64{3.9, 4.3, 4.7, 5.1, 5.5} {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(v)
			slopeRamp = append(slopeRamp, f)
		}
		if alerts, _ := eng.EvaluateStream(slopeRamp, 0); !hasRule(alerts, "BIJIH005") {
			t.Fatalf("expected BIJIH005 on slope=0.4 and latest=5.5")
		}

		// EWMA >= 7.5 via multi-sample ramp (with zero/negative final slope so EWMA alone triggers)
		// Sequence: 6.5 -> ewma=6.5; 8.5 -> ewma=0.35*8.5+0.65*6.5=7.2; 8.2 -> ewma=0.35*8.2+0.65*7.2=7.55 >= 7.5
		var ewmaFrames []domain.TelemetryFrame
		for i, v := range []float64{6.5, 8.5, 8.2} {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(v)
			ewmaFrames = append(ewmaFrames, f)
		}
		if alerts, _ := eng.EvaluateStream(ewmaFrames, 0); !hasRule(alerts, "BIJIH005") {
			t.Fatalf("expected BIJIH005 on multi-sample EWMA >= 7.5")
		}
	})

	t.Run("BIJIH006_CoolantThermalRunaway", func(t *testing.T) {
		// 2 readings >= 102 then cool down -> silent
		var streakBroken []domain.TelemetryFrame
		for i, temp := range []float64{102.5, 103.0, 98.0, 102.5, 103.0} {
			f := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.CoolantTempC = domain.Float64Ptr(temp)
			streakBroken = append(streakBroken, f)
		}
		if alerts, _ := eng.EvaluateStream(streakBroken, 0); hasRule(alerts, "BIJIH006") {
			t.Fatalf("unexpected BIJIH006 when streak broken")
		}

		// 3 consecutive >= 102.0 -> fires
		var threeHot []domain.TelemetryFrame
		for i, temp := range []float64{102.0, 102.5, 103.0} {
			f := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.CoolantTempC = domain.Float64Ptr(temp)
			threeHot = append(threeHot, f)
		}
		if alerts, _ := eng.EvaluateStream(threeHot, 0); !hasRule(alerts, "BIJIH006") {
			t.Fatalf("expected BIJIH006 on 3 consecutive >= 102.0")
		}

		// Immediate >= 108.0 -> fires
		fHot := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		fHot.CoolantTempC = domain.Float64Ptr(108.0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{fHot}, 0); !hasRule(alerts, "BIJIH006") {
			t.Fatalf("expected BIJIH006 on single reading >= 108.0")
		}
	})

	t.Run("BIJIH007_TireTKPHOverload", func(t *testing.T) {
		nom := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		nom.TireTKPH = domain.Float64Ptr(1149.9)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{nom}, 0); hasRule(alerts, "BIJIH007") {
			t.Fatalf("unexpected BIJIH007 below 1150")
		}

		bad := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0)
		bad.TireTKPH = domain.Float64Ptr(1150.0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{bad}, 0); !hasRule(alerts, "BIJIH007") {
			t.Fatalf("expected BIJIH007 at 1150")
		}
	})

	t.Run("BIJIH008_SAGSpecificEnergyAnomaly", func(t *testing.T) {
		// Throughput <= 500 -> silent even with high kWh/t
		lowTph := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, 1, t0)
		lowTph.ThroughputTph = domain.Float64Ptr(500.0)
		lowTph.PowerMW = domain.Float64Ptr(10.0) // 20 kWh/t
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{lowTph}, 0); hasRule(alerts, "BIJIH008") {
			t.Fatalf("unexpected BIJIH008 at throughput=500")
		}

		// Custom baseline 10.0 -> +20% threshold = 12.0 kWh/t
		nomCustom := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, 2, t0)
		nomCustom.ThroughputTph = domain.Float64Ptr(1000.0)
		nomCustom.PowerMW = domain.Float64Ptr(11.9) // 11.9 kWh/t
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{nomCustom}, 0); hasRule(alerts, "BIJIH008") {
			t.Fatalf("unexpected BIJIH008 below custom threshold")
		}

		badCustom := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, 3, t0)
		badCustom.ThroughputTph = domain.Float64Ptr(1000.0)
		badCustom.PowerMW = domain.Float64Ptr(12.0) // 12.0 kWh/t == +20%
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{badCustom}, 0); !hasRule(alerts, "BIJIH008") {
			t.Fatalf("expected BIJIH008 at exact +20%% custom baseline")
		}

		// Default baseline 12.5 -> +20% threshold = 15.0 kWh/t
		badDefault := baseFrame("SAG-02", domain.AssetSAGMill, domain.ZoneConcentrator, 4, t0)
		badDefault.ThroughputTph = domain.Float64Ptr(600.0)
		badDefault.PowerMW = domain.Float64Ptr(9.0) // 15.0 kWh/t
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{badDefault}, 0); !hasRule(alerts, "BIJIH008") {
			t.Fatalf("expected BIJIH008 at exact +20%% default 12.5 baseline")
		}
	})

	t.Run("BIJIH009_OilPressureCollapse", func(t *testing.T) {
		// Stopped asset with low oil pressure -> silent
		stopped := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		stopped.Running = false
		stopped.OilPressureKPa = domain.Float64Ptr(50.0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{stopped}, 0); hasRule(alerts, "BIJIH009") {
			t.Fatalf("unexpected BIJIH009 when Running=false")
		}

		// Running with 181 kPa -> silent
		nom := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0)
		nom.OilPressureKPa = domain.Float64Ptr(181.0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{nom}, 0); hasRule(alerts, "BIJIH009") {
			t.Fatalf("unexpected BIJIH009 at 181 kPa")
		}

		// Running with 180 kPa -> fires
		bad := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 3, t0)
		bad.OilPressureKPa = domain.Float64Ptr(180.0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{bad}, 0); !hasRule(alerts, "BIJIH009") {
			t.Fatalf("expected BIJIH009 at 180 kPa while running")
		}
	})

	t.Run("BIJIH010_DuplicateReplayBurst", func(t *testing.T) {
		f := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{f}, 4); hasRule(alerts, "BIJIH010") {
			t.Fatalf("unexpected BIJIH010 with duplicatesDropped=4")
		}
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{f}, 5); !hasRule(alerts, "BIJIH010") {
			t.Fatalf("expected BIJIH010 with duplicatesDropped=5")
		}
	})

	t.Run("BIJIH011_FrozenPLCRegister", func(t *testing.T) {
		// 5 consecutive identical non-zero readings -> silent
		var five []domain.TelemetryFrame
		for i := 0; i < 5; i++ {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(3.1415)
			five = append(five, f)
		}
		if alerts, _ := eng.EvaluateStream(five, 0); hasRule(alerts, "BIJIH011") {
			t.Fatalf("unexpected BIJIH011 on only 5 identical samples")
		}

		// 6 consecutive zero readings -> silent
		var zeros []domain.TelemetryFrame
		for i := 0; i < 6; i++ {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(0.0)
			zeros = append(zeros, f)
		}
		if alerts, _ := eng.EvaluateStream(zeros, 0); hasRule(alerts, "BIJIH011") {
			t.Fatalf("unexpected BIJIH011 on zero vibration readings")
		}

		// 6 consecutive identical non-zero readings while stopped -> silent
		var stopped []domain.TelemetryFrame
		for i := 0; i < 6; i++ {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.Running = false
			f.VibrationRMSMmS = domain.Float64Ptr(3.1415)
			stopped = append(stopped, f)
		}
		if alerts, _ := eng.EvaluateStream(stopped, 0); hasRule(alerts, "BIJIH011") {
			t.Fatalf("unexpected BIJIH011 while Running=false")
		}

		// 6 consecutive identical non-zero readings while running -> fires
		var stuck []domain.TelemetryFrame
		for i := 0; i < 6; i++ {
			f := baseFrame("SAG-01", domain.AssetSAGMill, domain.ZoneConcentrator, uint64(i+1), t0.Add(time.Duration(i)*30*time.Second))
			f.VibrationRMSMmS = domain.Float64Ptr(3.1415)
			stuck = append(stuck, f)
		}
		if alerts, _ := eng.EvaluateStream(stuck, 0); !hasRule(alerts, "BIJIH011") {
			t.Fatalf("expected BIJIH011 on 6 identical non-zero running readings")
		}
	})

	t.Run("BIJIH012_ClockSkewDrift", func(t *testing.T) {
		// Exact 120s skew -> silent
		nom := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
		nom.ReceivedAt = t0.Add(120 * time.Second)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{nom}, 0); hasRule(alerts, "BIJIH012") {
			t.Fatalf("unexpected BIJIH012 at exact 120s skew")
		}

		// Buffered replay with 10 min skew -> silent
		buf := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0)
		buf.ReceivedAt = t0.Add(10 * time.Minute)
		buf.BufferedReplay = true
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{buf}, 0); hasRule(alerts, "BIJIH012") {
			t.Fatalf("unexpected BIJIH012 on BufferedReplay=true")
		}

		// Live positive skew > 120s -> fires
		pos := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 3, t0)
		pos.ReceivedAt = t0.Add(121 * time.Second)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{pos}, 0); !hasRule(alerts, "BIJIH012") {
			t.Fatalf("expected BIJIH012 on +121s live clock skew")
		}

		// Live negative skew (edge clock ahead of HQ) > 120s -> fires
		neg := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 4, t0)
		neg.ReceivedAt = t0.Add(-125 * time.Second)
		if alerts, _ := eng.EvaluateStream([]domain.TelemetryFrame{neg}, 0); !hasRule(alerts, "BIJIH012") {
			t.Fatalf("expected BIJIH012 on -125s live clock skew")
		}
	})
}

func TestCooldownSuppressionAndExpiry(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	eng := rules.NewEngine([]domain.Asset{
		{ID: "HT-01", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit},
		{ID: "HT-02", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit},
	})

	makeFatigue := func(asset string, seq uint64, offset time.Duration) domain.TelemetryFrame {
		f := baseFrame(asset, domain.AssetHaulTruck, domain.ZoneOpenPit, seq, t0.Add(offset))
		f.FatigueScore = domain.Float64Ptr(90.0)
		return f
	}

	// HT-01 fires at t+0m; suppressed at t+2m and t+9m59s; fires again at t+10m0s.
	// HT-02 fires independently at t+2m.
	// HT-01 also gets BIJIH007 (different rule) at t+2m — must NOT be blocked by BIJIH001 cooldown.
	f1 := makeFatigue("HT-01", 1, 0)
	f2 := makeFatigue("HT-01", 2, 2*time.Minute)
	f2.TireTKPH = domain.Float64Ptr(1200.0)
	f3 := makeFatigue("HT-01", 3, 9*time.Minute+59*time.Second)
	f4 := makeFatigue("HT-01", 4, 10*time.Minute)
	f5 := makeFatigue("HT-02", 1, 2*time.Minute)

	// Intentionally pass out-of-order to verify sorting before cooldown evaluation.
	input := []domain.TelemetryFrame{f4, f2, f5, f3, f1}
	origFirstEvent := input[0].EventID

	alerts, _ := eng.EvaluateStream(input, 0)
	if input[0].EventID != origFirstEvent {
		t.Fatalf("EvaluateStream mutated caller's frame slice")
	}

	ht01Fatigue := 0
	ht02Fatigue := 0
	ht01Tire := 0
	for _, a := range alerts {
		if a.AssetID == "HT-01" && a.RuleID == "BIJIH001" {
			ht01Fatigue++
		}
		if a.AssetID == "HT-02" && a.RuleID == "BIJIH001" {
			ht02Fatigue++
		}
		if a.AssetID == "HT-01" && a.RuleID == "BIJIH007" {
			ht01Tire++
		}
	}
	if ht01Fatigue != 2 {
		t.Errorf("HT-01 BIJIH001 count = %d, want 2 (t+0m and t+10m)", ht01Fatigue)
	}
	if ht02Fatigue != 1 {
		t.Errorf("HT-02 BIJIH001 count = %d, want 1", ht02Fatigue)
	}
	if ht01Tire != 1 {
		t.Errorf("HT-01 BIJIH007 count = %d, want 1", ht01Tire)
	}

	// Deterministic IDs across repeated calls.
	alertsAgain, _ := eng.EvaluateStream([]domain.TelemetryFrame{f1, f2, f3, f4, f5}, 0)
	if len(alerts) != len(alertsAgain) {
		t.Fatalf("non-deterministic alert count: %d vs %d", len(alerts), len(alertsAgain))
	}
	for i := range alerts {
		if alerts[i].ID != alertsAgain[i].ID {
			t.Errorf("non-deterministic alert ID at %d: %s vs %s", i, alerts[i].ID, alertsAgain[i].ID)
		}
		wantID := domain.DeterministicID("ALT", alerts[i].RuleID, alerts[i].AssetID, alerts[i].EventID)
		if alerts[i].ID != wantID {
			t.Errorf("alert ID = %s, want %s", alerts[i].ID, wantID)
		}
	}
}

func TestAssetHealthSummaryStatusesAndScores(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	assets := []domain.Asset{
		{ID: "A-HEALTHY", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit},
		{ID: "B-WARNING", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit},
		{ID: "C-STALE", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit},
		{ID: "D-CRITICAL", Kind: domain.AssetOffGasPlant, Zone: domain.ZoneSmelter},
	}
	eng := rules.NewEngine(assets)

	// A-HEALTHY: nominal frame
	a1 := baseFrame("A-HEALTHY", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
	a1.CoolantTempC = domain.Float64Ptr(88.0)

	// B-WARNING: BIJIH007 (HIGH) -> WARNING, score 100 - 9 = 91
	b1 := baseFrame("B-WARNING", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
	b1.TireTKPH = domain.Float64Ptr(1200.0)

	// C-STALE: BIJIH004 (HIGH, stale) without critical -> STALE, score 100 - 9 = 91
	c1 := baseFrame("C-STALE", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
	c2 := baseFrame("C-STALE", domain.AssetHaulTruck, domain.ZoneOpenPit, 2, t0.Add(200*time.Second))

	// D-CRITICAL: BIJIH004 (HIGH) + BIJIH003 (CRITICAL) -> CRITICAL overrides STALE, score 100 - 9 - 18 = 73
	d1 := baseFrame("D-CRITICAL", domain.AssetOffGasPlant, domain.ZoneSmelter, 1, t0)
	d2 := baseFrame("D-CRITICAL", domain.AssetOffGasPlant, domain.ZoneSmelter, 2, t0.Add(250*time.Second))
	d2.SO2OffGasPPM = domain.Float64Ptr(310.0)

	_, summaries := eng.EvaluateStream([]domain.TelemetryFrame{d2, c2, b1, a1, c1, d1}, 0)
	if len(summaries) != 4 {
		t.Fatalf("expected 4 summaries, got %d", len(summaries))
	}

	want := []struct {
		id     string
		status string
		score  int
		alerts int
		crits  int
	}{
		{"A-HEALTHY", "HEALTHY", 100, 0, 0},
		{"B-WARNING", "WARNING", 91, 1, 0},
		{"C-STALE", "STALE", 91, 1, 0},
		{"D-CRITICAL", "CRITICAL", 73, 2, 1},
	}

	for i, w := range want {
		s := summaries[i]
		if s.Asset.ID != w.id || s.Status != w.status || s.HealthScore != w.score ||
			s.AlertCount != w.alerts || s.CriticalAlerts != w.crits {
			t.Errorf("summary[%d] = (id=%s status=%s score=%d alerts=%d crits=%d), want %+v",
				i, s.Asset.ID, s.Status, s.HealthScore, s.AlertCount, s.CriticalAlerts, w)
		}
	}

	if summaries[3].LatestSO2PPM == nil || *summaries[3].LatestSO2PPM != 310.0 {
		t.Errorf("expected LatestSO2PPM=310.0 on D-CRITICAL, got %v", summaries[3].LatestSO2PPM)
	}
	if summaries[0].LatestCoolantTempC == nil || *summaries[0].LatestCoolantTempC != 88.0 {
		t.Errorf("expected LatestCoolantTempC=88.0 on A-HEALTHY, got %v", summaries[0].LatestCoolantTempC)
	}
}

func TestEngineConcurrentEvaluateStream(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	eng := rules.NewEngine([]domain.Asset{
		{ID: "HT-01", Kind: domain.AssetHaulTruck, Zone: domain.ZoneOpenPit},
	})
	f := baseFrame("HT-01", domain.AssetHaulTruck, domain.ZoneOpenPit, 1, t0)
	f.CoolantTempC = domain.Float64Ptr(110.0)

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			alerts, summaries := eng.EvaluateStream([]domain.TelemetryFrame{f}, 6)
			if countRule(alerts, "BIJIH006") != 1 || countRule(alerts, "BIJIH010") != 1 {
				t.Errorf("unexpected concurrent alert counts: %+v", alerts)
			}
			if len(summaries) != 1 || summaries[0].Status != "CRITICAL" {
				t.Errorf("unexpected concurrent summary: %+v", summaries)
			}
		}()
	}
	wg.Wait()
}
