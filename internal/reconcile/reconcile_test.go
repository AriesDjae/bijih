package reconcile_test

import (
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/reconcile"
)

func nominalInput() domain.MassBalanceInput {
	// Nominal balanced shift:
	// Pit dispatch: 100,000,000 kg (100,000 t); Crusher belt: 99,000,000 kg -> 1.00% variance (100 bps <= 350 bps)
	// Concentrator feed: 100,000,000 kg @ 6,000 ppm (0.60% Cu) -> FeedCu = 600,000,000,000 mg (600,000 kg Cu)
	// Concentrate: 2,000,000 kg @ 264,000 ppm (26.40% Cu) -> ConcCu = 528,000,000,000 mg (88.00% recovery = 8800 bps)
	// Tailing: 98,000,000 kg @ 700 ppm (0.07% Cu) -> TailCu = 68,600,000,000 mg
	// AccountedCu = 596,600,000,000 mg; Unaccounted = 3,400,000,000 mg -> ClosureError = 56 bps (0.56% <= 2.50%)
	// Smelter feed: 2,000,000 kg @ 264,000 ppm -> 528,000,000,000 mg; Cathode: 517,440 kg -> 9800 bps (98.00%)
	// Fuel: 92,000 L over 1,000,000 t-km -> 9200 (92.00 L/kt-km), baseline 9200 -> 0 bps drift
	return domain.MassBalanceInput{
		ShiftID:                  "SHIFT-2026-0601-D",
		MeasuredAt:               time.Date(2026, 6, 1, 18, 0, 0, 0, time.UTC),
		PitDispatchOreKg:         100_000_000,
		CrusherBeltScaleOreKg:    99_000_000,
		ConcentratorFeedOreKg:    100_000_000,
		FeedCuGradePPM:           6_000,
		ConcentrateMassKg:        2_000_000,
		ConcentrateCuGradePPM:    264_000,
		TailingMassKg:            98_000_000,
		TailingCuGradePPM:        700,
		SmelterFeedConcentrateKg: 2_000_000,
		SmelterCathodeCuKg:       517_440,
		TargetRecoveryBps:        8800,
		FleetFuelLitres:          92_000,
		FleetHaulTonneKm:         1_000_000,
		BaselineFuelLPerKtKmBps:  9200,
	}
}

func TestReconcileNominalBalancedShift(t *testing.T) {
	rep, err := reconcile.Reconcile(nominalInput())
	if err != nil {
		t.Fatalf("Reconcile returned unexpected error: %v", err)
	}
	if !rep.Balanced {
		t.Errorf("expected Balanced=true, got false")
	}
	if len(rep.Alerts) != 0 {
		t.Errorf("expected 0 alerts on nominal shift, got %+v", rep.Alerts)
	}
	if rep.HaulageVarianceKg != 1_000_000 || rep.HaulageVarianceBps != 100 {
		t.Errorf("haulage variance = (%d kg, %d bps), want (1000000, 100)", rep.HaulageVarianceKg, rep.HaulageVarianceBps)
	}
	if rep.FeedCuMg != 600_000_000_000 || rep.ConcentrateCuMg != 528_000_000_000 || rep.TailingCuMg != 68_600_000_000 {
		t.Errorf("unexpected Cu masses: feed=%d conc=%d tail=%d", rep.FeedCuMg, rep.ConcentrateCuMg, rep.TailingCuMg)
	}
	if rep.AccountedCuMg != 596_600_000_000 || rep.UnaccountedCuMg != 3_400_000_000 {
		t.Errorf("unexpected accounted/unaccounted: %d / %d", rep.AccountedCuMg, rep.UnaccountedCuMg)
	}
	if rep.ClosureErrorBps != 56 {
		t.Errorf("ClosureErrorBps = %d, want 56", rep.ClosureErrorBps)
	}
	if rep.CuRecoveryBps != 8800 {
		t.Errorf("CuRecoveryBps = %d, want 8800", rep.CuRecoveryBps)
	}
	if rep.SmelterRecoveryBps != 9800 {
		t.Errorf("SmelterRecoveryBps = %d, want 9800", rep.SmelterRecoveryBps)
	}
	if rep.FuelLPerKtKmBps != 9200 || rep.FuelDriftBps != 0 {
		t.Errorf("fuel = (%d bps, drift %d bps), want (9200, 0)", rep.FuelLPerKtKmBps, rep.FuelDriftBps)
	}
}

func TestReconcileZeroInputsNoPanic(t *testing.T) {
	rep, err := reconcile.Reconcile(domain.MassBalanceInput{
		ShiftID:    "SHIFT-ZERO",
		MeasuredAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("unexpected error on zero input: %v", err)
	}
	if !rep.Balanced {
		t.Errorf("expected Balanced=true on zero input")
	}
	if len(rep.Alerts) != 0 {
		t.Errorf("expected 0 alerts on zero input, got %+v", rep.Alerts)
	}
	if rep.HaulageVarianceBps != 0 || rep.ClosureErrorBps != 0 || rep.CuRecoveryBps != 0 ||
		rep.SmelterRecoveryBps != 0 || rep.FuelLPerKtKmBps != 0 || rep.FuelDriftBps != 0 {
		t.Errorf("expected all derived bps to be 0, got %+v", rep)
	}
}

func TestReconcileValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*domain.MassBalanceInput)
	}{
		{"missing_shift_id", func(in *domain.MassBalanceInput) { in.ShiftID = "   " }},
		{"negative_pit_ore", func(in *domain.MassBalanceInput) { in.PitDispatchOreKg = -1 }},
		{"grade_above_1m_ppm", func(in *domain.MassBalanceInput) { in.FeedCuGradePPM = 1_000_001 }},
		{"negative_grade", func(in *domain.MassBalanceInput) { in.TailingCuGradePPM = -5 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := nominalInput()
			tc.mod(&in)
			if _, err := reconcile.Reconcile(in); err == nil {
				t.Errorf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestReconcileHugeMultiMillionTonneNoOverflow(t *testing.T) {
	// 500,000,000 tonnes = 500,000,000,000 kg (5e11 kg) annual megamine throughput.
	// FeedCuMg = 5e11 * 10,000 = 5e15 mg (fits in int64),
	// BUT ConcentrateCuMg * 10,000 = 4.4e15 * 10,000 = 4.4e19 > math.MaxInt64 (~9.22e18)!
	// And Smelter cathodeCuMg * 10,000 = 4.312e9 * 1e6 * 1e4 = 4.312e19 > math.MaxInt64!
	// Without math/big.Int, int64 multiplication would silently wrap negative/corrupt.
	in := domain.MassBalanceInput{
		ShiftID:                  "ANNUAL-2026-MEGA",
		MeasuredAt:               time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC),
		PitDispatchOreKg:         500_000_000_000,
		CrusherBeltScaleOreKg:    495_000_000_000, // 1.00% variance = 100 bps
		ConcentratorFeedOreKg:    500_000_000_000,
		FeedCuGradePPM:           10_000, // 1.00% Cu -> 5e15 mg Cu
		ConcentrateMassKg:        22_000_000_000,
		ConcentrateCuGradePPM:    200_000, // 20.00% Cu -> 4.4e15 mg Cu (88.00% recovery)
		TailingMassKg:            478_000_000_000,
		TailingCuGradePPM:        1_200, // 0.12% Cu -> 5.736e14 mg Cu
		SmelterFeedConcentrateKg: 22_000_000_000,
		SmelterCathodeCuKg:       4_312_000_000, // 98.00% of 4.4e9 kg Cu
		TargetRecoveryBps:        8800,
		FleetFuelLitres:          460_000_000,
		FleetHaulTonneKm:         5_000_000_000, // 92.00 L/kt-km -> 9200
		BaselineFuelLPerKtKmBps:  9200,
	}

	rep, err := reconcile.Reconcile(in)
	if err != nil {
		t.Fatalf("Reconcile failed on huge input: %v", err)
	}
	if rep.HaulageVarianceBps != 100 {
		t.Errorf("HaulageVarianceBps = %d, want 100", rep.HaulageVarianceBps)
	}
	if rep.CuRecoveryBps != 8800 {
		t.Errorf("CuRecoveryBps = %d, want 8800 (overflow check)", rep.CuRecoveryBps)
	}
	// Unaccounted = 5e15 - (4.4e15 + 5.736e14) = 2.64e13 mg -> 2.64e13 * 10000 / 5e15 = 52 bps
	if rep.ClosureErrorBps != 52 {
		t.Errorf("ClosureErrorBps = %d, want 52 (overflow check)", rep.ClosureErrorBps)
	}
	if rep.SmelterRecoveryBps != 9800 {
		t.Errorf("SmelterRecoveryBps = %d, want 9800 (overflow check)", rep.SmelterRecoveryBps)
	}
	if rep.FuelLPerKtKmBps != 9200 || rep.FuelDriftBps != 0 {
		t.Errorf("fuel = (%d, drift %d), want (9200, 0)", rep.FuelLPerKtKmBps, rep.FuelDriftBps)
	}
	if !rep.Balanced || len(rep.Alerts) != 0 {
		t.Errorf("expected balanced with 0 alerts, got balanced=%v alerts=%+v", rep.Balanced, rep.Alerts)
	}
}

func TestReconcileRulesBIJIH013ToBIJIH016(t *testing.T) {
	hasRule := func(alerts []domain.Alert, id string) bool {
		for _, a := range alerts {
			if a.RuleID == id {
				return true
			}
		}
		return false
	}

	t.Run("BIJIH013_HaulageVariance", func(t *testing.T) {
		// Exact 3.50% (350 bps) -> balanced & silent
		in := nominalInput()
		in.CrusherBeltScaleOreKg = 96_500_000
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.HaulageVarianceBps != 350 || !rep.Balanced || hasRule(rep.Alerts, "BIJIH013") {
			t.Errorf("expected balanced & silent at 350 bps, got bps=%d balanced=%v alerts=%+v", rep.HaulageVarianceBps, rep.Balanced, rep.Alerts)
		}

		// 3.51% (351 bps) -> fires BIJIH013 & Balanced=false with aligned AssetID/FLOC
		in.CrusherBeltScaleOreKg = 96_490_000
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.HaulageVarianceBps != 351 || rep.Balanced || !hasRule(rep.Alerts, "BIJIH013") {
			t.Errorf("expected BIJIH013 and Balanced=false at 351 bps, got bps=%d balanced=%v alerts=%+v", rep.HaulageVarianceBps, rep.Balanced, rep.Alerts)
		}
		for _, a := range rep.Alerts {
			if a.RuleID == "BIJIH013" && (a.AssetID != "CR-PRI-01" || a.FunctionalLocation != "SITE-CRUSH-PRI-01" || a.Zone != domain.ZoneCrushing) {
				t.Errorf("BIJIH013 asset metadata = (%s, %s, %s), want (CR-PRI-01, SITE-CRUSH-PRI-01, crushing)", a.AssetID, a.FunctionalLocation, a.Zone)
			}
		}

		// Negative variance (crusher belt scale exceeds pit dispatch by 5.00%) -> fires BIJIH013
		in.CrusherBeltScaleOreKg = 105_000_000
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.HaulageVarianceKg != -5_000_000 || rep.HaulageVarianceBps != 500 || rep.Balanced || !hasRule(rep.Alerts, "BIJIH013") {
			t.Errorf("expected BIJIH013 on negative 5%% variance, got kg=%d bps=%d balanced=%v", rep.HaulageVarianceKg, rep.HaulageVarianceBps, rep.Balanced)
		}
	})

	t.Run("BIJIH014_CopperClosureError", func(t *testing.T) {
		// Exact 2.50% (250 bps) -> balanced & silent (keep solids conserved via StockpileDeltaKg=3M)
		// FeedCu = 600e9 mg; ConcCu = 528e9 mg; 2.50% unaccounted = 15e9 mg -> TailCu = 57e9 mg (95e6 kg @ 600 ppm = 57e9 mg)
		in := nominalInput()
		in.TailingMassKg = 95_000_000
		in.StockpileDeltaKg = 3_000_000
		in.TailingCuGradePPM = 600
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.SolidsClosureErrorBps != 0 {
			t.Errorf("expected SolidsClosureErrorBps=0, got %d", rep.SolidsClosureErrorBps)
		}
		if rep.ClosureErrorBps != 250 || !rep.Balanced || hasRule(rep.Alerts, "BIJIH014") {
			t.Errorf("expected balanced & silent at 250 bps, got bps=%d balanced=%v alerts=%+v", rep.ClosureErrorBps, rep.Balanced, rep.Alerts)
		}

		// > 2.50% closure error -> fires BIJIH014 & Balanced=false with aligned AssetID/FLOC
		in.TailingCuGradePPM = 500 // TailCu = 47.5e9 -> unaccounted = 24.5e9 -> 408 bps
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.ClosureErrorBps != 408 || rep.Balanced || !hasRule(rep.Alerts, "BIJIH014") {
			t.Errorf("expected BIJIH014 and Balanced=false at 408 bps, got bps=%d balanced=%v alerts=%+v", rep.ClosureErrorBps, rep.Balanced, rep.Alerts)
		}
		for _, a := range rep.Alerts {
			if a.RuleID == "BIJIH014" && (a.AssetID != "ML-FLOT-01" || a.FunctionalLocation != "SITE-MILL-FLOT-01" || a.Zone != domain.ZoneConcentrator) {
				t.Errorf("BIJIH014 asset metadata = (%s, %s, %s), want (ML-FLOT-01, SITE-MILL-FLOT-01, concentrator)", a.AssetID, a.FunctionalLocation, a.Zone)
			}
		}
	})

	t.Run("BIJIH015_CopperRecoveryDrop", func(t *testing.T) {
		// Case A: Below 84.00% floor (83.00% = 8300 bps) even with TargetRecoveryBps=0
		in := nominalInput()
		in.TargetRecoveryBps = 0
		in.ConcentrateMassKg = 2_000_000
		in.ConcentrateCuGradePPM = 249_000 // 498e9 / 600e9 = 8300 bps
		in.TailingMassKg = 98_000_000
		in.TailingCuGradePPM = 1_040 // keep Cu & solids closure balanced
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.CuRecoveryBps != 8300 || !hasRule(rep.Alerts, "BIJIH015") {
			t.Errorf("expected BIJIH015 at 8300 bps, got bps=%d alerts=%+v", rep.CuRecoveryBps, rep.Alerts)
		}
		for _, a := range rep.Alerts {
			if a.RuleID == "BIJIH015" && (a.AssetID != "ML-FLOT-01" || a.FunctionalLocation != "SITE-MILL-FLOT-01" || a.Zone != domain.ZoneConcentrator) {
				t.Errorf("BIJIH015 asset metadata = (%s, %s, %s), want (ML-FLOT-01, SITE-MILL-FLOT-01, concentrator)", a.AssetID, a.FunctionalLocation, a.Zone)
			}
		}

		// Case B: Above 84.00% floor (86.00%) but > 3.00% below 90.00% target (8600 < 9000 - 300)
		in2 := nominalInput()
		in2.TargetRecoveryBps = 9000
		in2.ConcentrateCuGradePPM = 258_000 // 516e9 / 600e9 = 8600 bps
		in2.TailingMassKg = 98_000_000
		in2.TailingCuGradePPM = 857 // balanced Cu & solids closure
		rep2, err := reconcile.Reconcile(in2)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep2.CuRecoveryBps != 8600 || !hasRule(rep2.Alerts, "BIJIH015") {
			t.Errorf("expected BIJIH015 at 8600 bps vs target 9000 bps, got bps=%d alerts=%+v", rep2.CuRecoveryBps, rep2.Alerts)
		}

		// Case C: Exactly 3.00% below target (8700 == 9000 - 300) and >= 8400 -> silent
		in3 := nominalInput()
		in3.TargetRecoveryBps = 9000
		in3.ConcentrateCuGradePPM = 261_000 // 522e9 / 600e9 = 8700 bps
		in3.TailingMassKg = 98_000_000
		in3.TailingCuGradePPM = 796
		rep3, err := reconcile.Reconcile(in3)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep3.CuRecoveryBps != 8700 || hasRule(rep3.Alerts, "BIJIH015") {
			t.Errorf("unexpected BIJIH015 at exact -3.00%% boundary, got bps=%d alerts=%+v", rep3.CuRecoveryBps, rep3.Alerts)
		}
	})

	t.Run("BIJIH016_FleetFuelDrift", func(t *testing.T) {
		// +17.99% drift -> silent (baseline 10000, actual 11799 -> 1799 bps)
		in := nominalInput()
		in.BaselineFuelLPerKtKmBps = 10_000
		in.FleetHaulTonneKm = 1_000_000
		in.FleetFuelLitres = 117_990 // 11799 bps
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.FuelDriftBps != 1799 || hasRule(rep.Alerts, "BIJIH016") {
			t.Errorf("unexpected BIJIH016 at 1799 bps, got drift=%d alerts=%+v", rep.FuelDriftBps, rep.Alerts)
		}

		// Exact +18.00% drift (1800 bps) -> fires BIJIH016 with aligned FLOC
		in.FleetFuelLitres = 118_000 // 11800 bps -> +1800 bps drift
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.FuelDriftBps != 1800 || !hasRule(rep.Alerts, "BIJIH016") {
			t.Errorf("expected BIJIH016 at 1800 bps, got drift=%d alerts=%+v", rep.FuelDriftBps, rep.Alerts)
		}
		for _, a := range rep.Alerts {
			if a.RuleID == "BIJIH016" && (a.AssetID != "HAUL-FLEET" || a.FunctionalLocation != "SITE-PIT-FLEET" || a.Zone != domain.ZoneOpenPit) {
				t.Errorf("BIJIH016 asset metadata = (%s, %s, %s), want (HAUL-FLEET, SITE-PIT-FLEET, open_pit)", a.AssetID, a.FunctionalLocation, a.Zone)
			}
		}

		// Negative drift (-10.00%, fuel savings) -> signed negative bps, no alert
		in.FleetFuelLitres = 90_000 // 9000 bps -> -1000 bps drift
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.FuelDriftBps != -1000 || hasRule(rep.Alerts, "BIJIH016") {
			t.Errorf("expected FuelDriftBps=-1000 and silent, got drift=%d alerts=%+v", rep.FuelDriftBps, rep.Alerts)
		}
	})

	t.Run("ReconcileAlertsToERPOutbox", func(t *testing.T) {
		// Trigger all 4 reconciliation alerts simultaneously: BIJIH013 & BIJIH014 generate work orders;
		// BIJIH015 & BIJIH016 do not.
		in := nominalInput()
		in.CrusherBeltScaleOreKg = 90_000_000 // 10% haulage variance -> BIJIH013 (WO=true)
		in.ConcentrateCuGradePPM = 240_000    // 80% recovery -> BIJIH015 (WO=false)
		in.TailingCuGradePPM = 500            // large closure error -> BIJIH014 (WO=true)
		in.FleetFuelLitres = 120_000          // >+30% fuel drift -> BIJIH016 (WO=false)

		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(rep.Alerts) != 4 {
			t.Fatalf("expected all 4 reconciliation alerts, got %d: %+v", len(rep.Alerts), rep.Alerts)
		}

		ob := erp.NewOutbox()
		orders := ob.SyncFromAlerts(rep.Alerts, in.MeasuredAt)
		if len(orders) != 2 {
			t.Fatalf("expected 2 work orders (BIJIH013, BIJIH014), got %d: %+v", len(orders), orders)
		}
	})
}

func TestReconcileMoistureAndGoldExactMath(t *testing.T) {
	// Wet feed: 100,000,000 kg @ 5.00% moisture -> Dry feed: 95,000,000 kg
	// Wet conc: 2,000,000 kg @ 10.00% moisture -> Dry conc: 1,800,000 kg
	// Dry tail: 93,000,000 kg + StockpileDelta 200,000 kg -> accounted solids 95,000,000 kg (0 bps error)
	// Cu: feed 95M * 6000 = 570e9 mg; conc 1.8M * 280000 = 504e9 mg (8842 bps); tail 93M * 700 = 65.1e9 mg (closure 15 bps)
	// Smelter: dry feed 1.8M kg * 280000 = 504e9 mg; cathode 493,920 kg -> 9800 bps
	// Au (1 kg * 1 ppb = 1 ug):
	//   feedAu = 95M * 500 = 47,500,000,000 ug (47.5 kg Au)
	//   concAu = 1.8M * 20,000 = 36,000,000,000 ug (36.0 kg Au, 7578 bps)
	//   tailAu = 93M * 120 = 11,160,000,000 ug (11.16 kg Au)
	//   unaccountedAu = 340,000,000 ug -> closure = 71 bps (0.71% <= 3.00%)
	//   doreAu = 34,740 g = 34,740,000,000 ug -> smelterAuRecovery = 9650 bps (96.50%)
	in := domain.MassBalanceInput{
		ShiftID:                  "SHIFT-AU-MOIST",
		MeasuredAt:               time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC),
		PitDispatchOreKg:         100_000_000,
		CrusherBeltScaleOreKg:    99_000_000, // wet-to-wet = 100 bps
		ConcentratorFeedOreKg:    100_000_000,
		FeedMoistureBps:          500,
		FeedCuGradePPM:           6_000,
		ConcentrateMassKg:        2_000_000,
		ConcMoistureBps:          1000,
		ConcentrateCuGradePPM:    280_000,
		TailingMassKg:            93_000_000,
		TailingCuGradePPM:        700,
		StockpileDeltaKg:         200_000,
		SmelterFeedConcentrateKg: 2_000_000,
		SmelterCathodeCuKg:       493_920,
		TargetRecoveryBps:        8800,
		FeedAuGradePPB:           500,
		ConcentrateAuGradePPB:    20_000,
		TailingAuGradePPB:        120,
		SmelterDoreAuGrams:       34_740,
		FleetFuelLitres:          92_000,
		FleetHaulTonneKm:         1_000_000,
		BaselineFuelLPerKtKmBps:  9200,
	}

	rep, err := reconcile.Reconcile(in)
	if err != nil {
		t.Fatalf("Reconcile returned error: %v", err)
	}
	if !rep.Balanced || len(rep.Alerts) != 0 {
		t.Fatalf("expected Balanced=true & 0 alerts, got balanced=%v alerts=%+v", rep.Balanced, rep.Alerts)
	}
	if rep.HaulageVarianceBps != 100 {
		t.Errorf("HaulageVarianceBps = %d, want 100 (wet-to-wet)", rep.HaulageVarianceBps)
	}
	if rep.FeedDryOreKg != 95_000_000 || rep.ConcentrateDryKg != 1_800_000 || rep.TailingDryKg != 93_000_000 || rep.StockpileDeltaKg != 200_000 {
		t.Errorf("unexpected dry solids: feed=%d conc=%d tail=%d stock=%d", rep.FeedDryOreKg, rep.ConcentrateDryKg, rep.TailingDryKg, rep.StockpileDeltaKg)
	}
	if rep.SolidsClosureErrorBps != 0 {
		t.Errorf("SolidsClosureErrorBps = %d, want 0", rep.SolidsClosureErrorBps)
	}
	if rep.FeedCuMg != 570_000_000_000 || rep.ConcentrateCuMg != 504_000_000_000 || rep.TailingCuMg != 65_100_000_000 {
		t.Errorf("unexpected dry-basis Cu mg: feed=%d conc=%d tail=%d", rep.FeedCuMg, rep.ConcentrateCuMg, rep.TailingCuMg)
	}
	if rep.CuRecoveryBps != 8842 || rep.ClosureErrorBps != 15 || rep.SmelterRecoveryBps != 9800 {
		t.Errorf("unexpected Cu bps: rec=%d closure=%d smelter=%d", rep.CuRecoveryBps, rep.ClosureErrorBps, rep.SmelterRecoveryBps)
	}
	if rep.FeedAuUg != 47_500_000_000 || rep.ConcentrateAuUg != 36_000_000_000 || rep.TailingAuUg != 11_160_000_000 || rep.UnaccountedAuUg != 340_000_000 {
		t.Errorf("unexpected Au ug: feed=%d conc=%d tail=%d unacc=%d", rep.FeedAuUg, rep.ConcentrateAuUg, rep.TailingAuUg, rep.UnaccountedAuUg)
	}
	if rep.AuRecoveryBps != 7578 || rep.AuClosureErrorBps != 71 || rep.SmelterAuRecoveryBps != 9650 {
		t.Errorf("unexpected Au bps: rec=%d closure=%d smelter=%d", rep.AuRecoveryBps, rep.AuClosureErrorBps, rep.SmelterAuRecoveryBps)
	}

	// Huge annual gold throughput overflow guard (500M t * 10,000 ppb = 5e15 ug; * 10000 = 5e19 > math.MaxInt64).
	huge := in
	huge.PitDispatchOreKg = 500_000_000_000
	huge.CrusherBeltScaleOreKg = 495_000_000_000
	huge.ConcentratorFeedOreKg = 500_000_000_000
	huge.FeedMoistureBps = 0
	huge.ConcMoistureBps = 0
	huge.ConcentrateMassKg = 20_000_000_000
	huge.TailingMassKg = 480_000_000_000
	huge.StockpileDeltaKg = 0
	huge.SmelterFeedConcentrateKg = 20_000_000_000
	huge.SmelterCathodeCuKg = 5_488_000_000 // 98% of 5.6e9 kg Cu
	huge.FeedAuGradePPB = 10_000            // 5e15 ug
	huge.ConcentrateAuGradePPB = 200_000    // 4e15 ug (8000 bps)
	huge.TailingAuGradePPB = 2_000          // 0.96e15 ug (closure 80 bps)
	huge.SmelterDoreAuGrams = 3_860_000_000 // 9650 bps
	huge.FleetFuelLitres = 460_000_000
	huge.FleetHaulTonneKm = 5_000_000_000
	huge.TailingCuGradePPM = 0
	huge.ConcentrateCuGradePPM = 280_000
	huge.FeedCuGradePPM = 12_000
	huge.TailingCuGradePPM = 833 // ~4e14 mg -> balanced
	hugeRep, err := reconcile.Reconcile(huge)
	if err != nil {
		t.Fatalf("huge Au reconcile error: %v", err)
	}
	if hugeRep.AuRecoveryBps != 8000 || hugeRep.AuClosureErrorBps != 80 || hugeRep.SmelterAuRecoveryBps != 9650 {
		t.Errorf("huge Au overflow check failed: rec=%d closure=%d smelter=%d", hugeRep.AuRecoveryBps, hugeRep.AuClosureErrorBps, hugeRep.SmelterAuRecoveryBps)
	}
}

func TestReconcileBIJIH018AllTriggers(t *testing.T) {
	findBIJIH018 := func(alerts []domain.Alert) (domain.Alert, bool) {
		for _, a := range alerts {
			if a.RuleID == "BIJIH018" {
				return a, true
			}
		}
		return domain.Alert{}, false
	}

	t.Run("smelter_recovery_boundary", func(t *testing.T) {
		in := nominalInput()
		// 528,000 kg Cu * 0.9550 = 504,240 kg exact -> 9550 bps silent
		in.SmelterCathodeCuKg = 504_240
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.SmelterRecoveryBps != 9550 || !rep.Balanced {
			t.Fatalf("expected silent & balanced at 9550 bps, got bps=%d balanced=%v alerts=%+v", rep.SmelterRecoveryBps, rep.Balanced, rep.Alerts)
		}

		// 504,239 kg -> 9549 bps -> fires BIJIH018 & Balanced=false
		in.SmelterCathodeCuKg = 504_239
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		a, ok := findBIJIH018(rep.Alerts)
		if !ok || rep.Balanced {
			t.Fatalf("expected BIJIH018 & Balanced=false at 9549 bps, got balanced=%v alerts=%+v", rep.Balanced, rep.Alerts)
		}
		if a.AssetID != "SM-FF-01" || a.FunctionalLocation != "SITE-SMELT-FF-01" || a.Zone != domain.ZoneSmelter {
			t.Errorf("BIJIH018 metadata = (%s, %s, %s)", a.AssetID, a.FunctionalLocation, a.Zone)
		}
		for _, key := range []string{"smelter_recovery_bps", "solids_closure_error_bps", "au_closure_error_bps", "feed_dry_ore_kg", "feed_au_ug", "unaccounted_au_ug"} {
			if _, exists := a.Evidence[key]; !exists {
				t.Errorf("BIJIH018 missing evidence key %q", key)
			}
		}
	})

	t.Run("solids_closure_boundary", func(t *testing.T) {
		in := nominalInput()
		in.TailingMassKg = 96_000_000 // gap 2M / 100M = 200 bps exact -> silent
		in.TailingCuGradePPM = 714    // keep Cu closure balanced
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.SolidsClosureErrorBps != 200 || !rep.Balanced {
			t.Fatalf("expected silent & balanced at 200 bps solids error, got bps=%d balanced=%v alerts=%+v", rep.SolidsClosureErrorBps, rep.Balanced, rep.Alerts)
		}

		in.TailingMassKg = 95_990_000 // gap 2.01M / 100M = 201 bps -> fires BIJIH018
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if _, ok := findBIJIH018(rep.Alerts); !ok || rep.Balanced {
			t.Fatalf("expected BIJIH018 & Balanced=false at 201 bps solids error, got bps=%d balanced=%v", rep.SolidsClosureErrorBps, rep.Balanced)
		}
	})

	t.Run("au_closure_boundary", func(t *testing.T) {
		in := nominalInput()
		// FeedAu = 100M * 500 = 50e9 ug; ConcAu = 2M * 20000 = 40e9 ug; TailAu needed for exact 300 bps = 8.5e9 ug (1.5e9 / 50e9 = 300 bps)
		// 98M * 86 = 8.428e9 -> 314 bps (>300); with StockpileDelta=0, Conc=2M, Tail=98M:
		// Use FeedAu=490 ppb -> 49e9 ug; Conc=2M @ 20000 = 40e9; Tail=98M @ 77 = 7.546e9 -> unacc=1.454e9 -> 296 bps (silent)
		in.FeedAuGradePPB = 490
		in.ConcentrateAuGradePPB = 20_000
		in.TailingAuGradePPB = 77
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.AuClosureErrorBps != 296 || !rep.Balanced {
			t.Fatalf("expected silent & balanced at 296 bps Au error, got bps=%d balanced=%v", rep.AuClosureErrorBps, rep.Balanced)
		}

		// Drop TailingAuGradePPB to 76 -> unacc=1.552e9 -> 316 bps (> 300) -> fires BIJIH018
		in.TailingAuGradePPB = 76
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if _, ok := findBIJIH018(rep.Alerts); !ok || rep.Balanced {
			t.Fatalf("expected BIJIH018 & Balanced=false at %d bps Au error, got balanced=%v", rep.AuClosureErrorBps, rep.Balanced)
		}
		ob := erp.NewOutbox()
		orders := ob.SyncFromAlerts(rep.Alerts, in.MeasuredAt)
		if len(orders) != 1 || orders[0].RuleID != "BIJIH018" {
			t.Fatalf("expected 1 SAP PM work order for BIJIH018, got %+v", orders)
		}
	})
}
