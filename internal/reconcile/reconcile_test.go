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

		// 3.51% (351 bps) -> fires BIJIH013 & Balanced=false
		in.CrusherBeltScaleOreKg = 96_490_000
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.HaulageVarianceBps != 351 || rep.Balanced || !hasRule(rep.Alerts, "BIJIH013") {
			t.Errorf("expected BIJIH013 and Balanced=false at 351 bps, got bps=%d balanced=%v alerts=%+v", rep.HaulageVarianceBps, rep.Balanced, rep.Alerts)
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
		// Exact 2.50% (250 bps) -> balanced & silent
		// FeedCu = 600e9 mg; ConcCu = 528e9 mg; 2.50% unaccounted = 15e9 mg -> TailCu = 57e9 mg (95e6 kg @ 600 ppm = 57e9 mg)
		in := nominalInput()
		in.TailingMassKg = 95_000_000
		in.TailingCuGradePPM = 600
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.ClosureErrorBps != 250 || !rep.Balanced || hasRule(rep.Alerts, "BIJIH014") {
			t.Errorf("expected balanced & silent at 250 bps, got bps=%d balanced=%v alerts=%+v", rep.ClosureErrorBps, rep.Balanced, rep.Alerts)
		}

		// > 2.50% closure error -> fires BIJIH014 & Balanced=false
		in.TailingCuGradePPM = 500 // TailCu = 47.5e9 -> unaccounted = 24.5e9 -> 408 bps
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.ClosureErrorBps != 408 || rep.Balanced || !hasRule(rep.Alerts, "BIJIH014") {
			t.Errorf("expected BIJIH014 and Balanced=false at 408 bps, got bps=%d balanced=%v alerts=%+v", rep.ClosureErrorBps, rep.Balanced, rep.Alerts)
		}
	})

	t.Run("BIJIH015_CopperRecoveryDrop", func(t *testing.T) {
		// Case A: Below 84.00% floor (83.00% = 8300 bps) even with TargetRecoveryBps=0
		in := nominalInput()
		in.TargetRecoveryBps = 0
		in.ConcentrateMassKg = 2_000_000
		in.ConcentrateCuGradePPM = 249_000 // 498e9 / 600e9 = 8300 bps
		in.TailingMassKg = 100_000_000
		in.TailingCuGradePPM = 1_020 // keep closure balanced
		rep, err := reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.CuRecoveryBps != 8300 || !hasRule(rep.Alerts, "BIJIH015") {
			t.Errorf("expected BIJIH015 at 8300 bps, got bps=%d alerts=%+v", rep.CuRecoveryBps, rep.Alerts)
		}

		// Case B: Above 84.00% floor (86.00%) but > 3.00% below 90.00% target (8600 < 9000 - 300)
		in2 := nominalInput()
		in2.TargetRecoveryBps = 9000
		in2.ConcentrateCuGradePPM = 258_000 // 516e9 / 600e9 = 8600 bps
		in2.TailingMassKg = 100_000_000
		in2.TailingCuGradePPM = 840 // balanced closure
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
		in3.TailingMassKg = 100_000_000
		in3.TailingCuGradePPM = 780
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

		// Exact +18.00% drift (1800 bps) -> fires BIJIH016
		in.FleetFuelLitres = 118_000 // 11800 bps -> +1800 bps drift
		rep, err = reconcile.Reconcile(in)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if rep.FuelDriftBps != 1800 || !hasRule(rep.Alerts, "BIJIH016") {
			t.Errorf("expected BIJIH016 at 1800 bps, got drift=%d alerts=%+v", rep.FuelDriftBps, rep.Alerts)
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
