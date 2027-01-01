package domain

import (
	"math"
	"testing"
	"time"
)

func TestValidateFrame(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	valid := TelemetryFrame{
		EventID:         "evt-1",
		Sequence:        1,
		AssetID:         "HT-793-01",
		AssetKind:       AssetHaulTruck,
		Zone:            ZoneOpenPit,
		ShiftID:         "SHIFT-20261231-D",
		Timestamp:       now,
		ReceivedAt:      now,
		Running:         true,
		VibrationRMSMmS: Float64Ptr(3.2),
	}
	if err := ValidateFrame(valid); err != nil {
		t.Fatalf("expected valid frame, got error: %v", err)
	}

	nanFrame := valid
	nanFrame.CoolantTempC = Float64Ptr(math.NaN())
	if err := ValidateFrame(nanFrame); err == nil {
		t.Fatalf("expected error for NaN coolant_temp_c")
	}

	missingAsset := valid
	missingAsset.AssetID = "  "
	if err := ValidateFrame(missingAsset); err == nil {
		t.Fatalf("expected error for blank asset_id")
	}
}

func TestValidateMassBalanceInput(t *testing.T) {
	in := MassBalanceInput{
		ShiftID:               "SHIFT-1",
		PitDispatchOreKg:      120_000_000,
		CrusherBeltScaleOreKg: 119_500_000,
		ConcentratorFeedOreKg: 119_500_000,
		FeedCuGradePPM:        5800,
		ConcentrateMassKg:     2_300_000,
		ConcentrateCuGradePPM: 265_000,
		TailingMassKg:         117_200_000,
		TailingCuGradePPM:     700,
	}
	if err := ValidateMassBalanceInput(in); err != nil {
		t.Fatalf("expected valid input, got: %v", err)
	}

	badGrade := in
	badGrade.ConcentrateCuGradePPM = 1_200_000
	if err := ValidateMassBalanceInput(badGrade); err == nil {
		t.Fatalf("expected out-of-range ppm error")
	}
}

func TestDeterministicIDAndHealthScore(t *testing.T) {
	id1 := DeterministicID("ALT", "BIJIH001", "HT-793-01", "evt-42")
	id2 := DeterministicID("ALT", "BIJIH001", "HT-793-01", "evt-42")
	if id1 != id2 {
		t.Fatalf("expected deterministic IDs to match: %s vs %s", id1, id2)
	}

	score := ComputeHealthScore([]Alert{
		{Severity: SeverityCritical},
		{Severity: SeverityHigh},
		{Severity: SeverityMedium},
		{Severity: SeverityLow},
	})
	if score != 68 {
		t.Fatalf("expected score 68, got %d", score)
	}
	if got := ComputeHealthScore([]Alert{
		{Severity: SeverityCritical}, {Severity: SeverityCritical},
		{Severity: SeverityCritical}, {Severity: SeverityCritical},
		{Severity: SeverityCritical}, {Severity: SeverityCritical},
	}); got != 0 {
		t.Fatalf("expected health score floor at 0, got %d", got)
	}
}

func TestValidateMassBalanceInputV2Extensions(t *testing.T) {
	base := MassBalanceInput{
		ShiftID:               "SHIFT-V2",
		PitDispatchOreKg:      120_000_000,
		CrusherBeltScaleOreKg: 119_500_000,
		ConcentratorFeedOreKg: 119_500_000,
		FeedCuGradePPM:        5800,
		ConcentrateMassKg:     2_300_000,
		ConcentrateCuGradePPM: 265_000,
		TailingMassKg:         117_200_000,
		TailingCuGradePPM:     700,
		FeedMoistureBps:       450,
		ConcMoistureBps:       850,
		StockpileDeltaKg:      -500_000, // negative stockpile drawdown is valid
		FeedAuGradePPB:        500,
		ConcentrateAuGradePPB: 15_000,
		TailingAuGradePPB:     100,
		SmelterDoreAuGrams:    12_500,
	}
	if err := ValidateMassBalanceInput(base); err != nil {
		t.Fatalf("expected valid v2 mass balance input, got: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*MassBalanceInput)
	}{
		{"negative_feed_moisture", func(in *MassBalanceInput) { in.FeedMoistureBps = -1 }},
		{"excessive_feed_moisture", func(in *MassBalanceInput) { in.FeedMoistureBps = 5001 }},
		{"negative_conc_moisture", func(in *MassBalanceInput) { in.ConcMoistureBps = -10 }},
		{"excessive_conc_moisture", func(in *MassBalanceInput) { in.ConcMoistureBps = 5001 }},
		{"negative_feed_au", func(in *MassBalanceInput) { in.FeedAuGradePPB = -1 }},
		{"excessive_feed_au", func(in *MassBalanceInput) { in.FeedAuGradePPB = 1_000_000_001 }},
		{"negative_conc_au", func(in *MassBalanceInput) { in.ConcentrateAuGradePPB = -1 }},
		{"excessive_conc_au", func(in *MassBalanceInput) { in.ConcentrateAuGradePPB = 1_000_000_001 }},
		{"negative_tail_au", func(in *MassBalanceInput) { in.TailingAuGradePPB = -1 }},
		{"excessive_tail_au", func(in *MassBalanceInput) { in.TailingAuGradePPB = 1_000_000_001 }},
		{"negative_dore_au", func(in *MassBalanceInput) { in.SmelterDoreAuGrams = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.mutate(&in)
			if err := ValidateMassBalanceInput(in); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestWorkOrderV2StatusesAndShiftRunFields(t *testing.T) {
	if WorkOrderDelivering != "DELIVERING" || WorkOrderDLQ != "FAILED_DLQ" {
		t.Fatalf("unexpected v2 work order statuses: %q, %q", WorkOrderDelivering, WorkOrderDLQ)
	}
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	wo := WorkOrder{
		ID:                "WO-1",
		Status:            WorkOrderDLQ,
		ApproverRole:      "supervisor",
		DispatchedBy:      "alice",
		DispatcherRole:    "dispatcher",
		ClosedBy:          "bob",
		DeliveryAttempts:  3,
		LastDeliveryError: "timeout",
		LastAttemptAt:     now,
	}
	if wo.DeliveryAttempts != 3 || wo.LastAttemptAt.IsZero() {
		t.Fatalf("unexpected work order fields: %+v", wo)
	}
	run := ShiftRun{
		Ingest: IngestStats{DuplicatesByAsset: map[string]int{"HT-01": 6}},
		TelemetrySeries: map[string][]TelemetryPoint{
			"HT-01": {{Timestamp: now, VibrationMmS: Float64Ptr(4.2), VibrationEWMA: Float64Ptr(4.1)}},
		},
		Assets: []AssetHealthSummary{
			{
				PeakVibrationMmS:   Float64Ptr(6.0),
				PeakCoolantTempC:   Float64Ptr(109.0),
				PeakTireTKPH:       Float64Ptr(1200.0),
				PeakSO2PPM:         Float64Ptr(300.0),
				MinOilPressureKPa:  Float64Ptr(150.0),
				PeakSpecificEnergy: Float64Ptr(15.2),
				PeakMatteTempC:     Float64Ptr(1320.0),
				MaxHeartbeatGapS:   Float64Ptr(240.0),
				WorstAlertSummary:  "Peak 109.0 C coolant",
				WorstMetricLabel:   "Coolant Temp",
			},
		},
		Reconciliation: &MassBalanceReport{
			FeedDryOreKg:          100,
			ConcentrateDryKg:      20,
			TailingDryKg:          80,
			StockpileDeltaKg:      0,
			SolidsClosureErrorBps: 50,
			FeedAuUg:              1000,
			ConcentrateAuUg:       900,
			TailingAuUg:           100,
			UnaccountedAuUg:       0,
			AuRecoveryBps:         9000,
			AuClosureErrorBps:     0,
			SmelterAuRecoveryBps:  9800,
		},
	}
	v := BuildShiftVerdict(run)
	run.Verdict = &v
	if run.Verdict.Level == "" {
		t.Fatalf("expected verdict level to be set")
	}
}

func TestBuildShiftVerdict(t *testing.T) {
	hasJargon := func(s string) bool {
		for _, bad := range []string{"BIJIH", "bps", "Bps", "BPS"} {
			if len(s) >= len(bad) {
				for i := 0; i <= len(s)-len(bad); i++ {
					if s[i:i+len(bad)] == bad {
						return true
					}
				}
			}
		}
		return false
	}

	t.Run("SafeNominalShift", func(t *testing.T) {
		assets := make([]AssetHealthSummary, 13)
		run := ShiftRun{
			HealthScore: 100,
			Assets:      assets,
			Reconciliation: &MassBalanceReport{
				Balanced: true,
			},
		}
		v := BuildShiftVerdict(run)
		if v.Level != VerdictSafe {
			t.Fatalf("got level %q, want SAFE", v.Level)
		}
		if v.EstimatedImpactUSD != 0 || v.ValuationNote != "" {
			t.Fatalf("expected zero impact and empty note on balanced shift, got %d %q", v.EstimatedImpactUSD, v.ValuationNote)
		}
		if len(v.KeyActions) == 0 {
			t.Fatalf("expected non-empty KeyActions")
		}
		if hasJargon(v.Headline) || hasJargon(v.Summary) {
			t.Fatalf("verdict contains jargon: %+v", v)
		}
	})

	t.Run("AttentionMediumOrImbalance", func(t *testing.T) {
		run := ShiftRun{
			HealthScore: 91,
			Alerts: []Alert{
				{
					ID:                "ALT-1",
					RuleID:            "BIJIH007",
					Severity:          SeverityHigh,
					AssetID:           "HT-01",
					RecommendedAction: "Reroute truck to shorter haul cycle and inspect tires.",
				},
			},
			WorkOrders: []WorkOrder{
				{ID: "WO-1", Status: WorkOrderDraft},
				{ID: "WO-2", Status: WorkOrderApproved},
			},
			Reconciliation: &MassBalanceReport{
				Balanced:        false,
				ClosureErrorBps: 200,
				UnaccountedCuMg: 1_000_000_000, // 1 tonne Cu -> $9,500
				UnaccountedAuUg: 100_000_000,   // 100 g Au -> $8,500
			},
		}
		v := BuildShiftVerdict(run)
		if v.Level != VerdictAttention {
			t.Fatalf("got level %q, want ATTENTION", v.Level)
		}
		// 1 t * $9500 + 100 g * $85 = $18,000
		if v.EstimatedImpactUSD != 18_000 {
			t.Fatalf("EstimatedImpactUSD = %d, want 18000", v.EstimatedImpactUSD)
		}
		if v.ValuationNote == "" {
			t.Fatalf("expected ValuationNote when EstimatedImpactUSD > 0")
		}
		if hasJargon(v.Headline) || hasJargon(v.Summary) {
			t.Fatalf("verdict contains jargon: %+v", v)
		}
		if len(v.KeyActions) == 0 || len(v.KeyActions) > 3 {
			t.Fatalf("expected 1..3 KeyActions, got %v", v.KeyActions)
		}
	})

	t.Run("CriticalByAlertAndClosure", func(t *testing.T) {
		runAlert := ShiftRun{
			HealthScore: 82,
			Alerts: []Alert{
				{ID: "A1", RuleID: "BIJIH006", Severity: SeverityCritical, AssetID: "HT-02", RecommendedAction: "Derate and park truck immediately."},
				{ID: "A2", RuleID: "BIJIH003", Severity: SeverityCritical, AssetID: "SM-OG-01", RecommendedAction: "Engage acid-plant scrubber bypass."},
				{ID: "A3", RuleID: "BIJIH009", Severity: SeverityCritical, AssetID: "SH-01", RecommendedAction: "Shut down asset immediately."},
				{ID: "A4", RuleID: "BIJIH001", Severity: SeverityCritical, AssetID: "HT-03", RecommendedAction: "Rotate operator immediately."},
			},
		}
		v1 := BuildShiftVerdict(runAlert)
		if v1.Level != VerdictCritical {
			t.Fatalf("got level %q, want CRITICAL", v1.Level)
		}
		if len(v1.KeyActions) != 3 {
			t.Fatalf("expected KeyActions capped at 3, got %d: %v", len(v1.KeyActions), v1.KeyActions)
		}
		if hasJargon(v1.Headline) || hasJargon(v1.Summary) {
			t.Fatalf("verdict contains jargon: %+v", v1)
		}

		// Critical solely via closure error > 250 bps when imbalanced
		runClosure := ShiftRun{
			HealthScore: 95,
			Reconciliation: &MassBalanceReport{
				Balanced:        false,
				ClosureErrorBps: 251,
				UnaccountedCuMg: -2_000_000_000, // 2 tonnes -> $19,000
			},
		}
		v2 := BuildShiftVerdict(runClosure)
		if v2.Level != VerdictCritical {
			t.Fatalf("got level %q, want CRITICAL for closure > 250 bps", v2.Level)
		}
		if v2.EstimatedImpactUSD != 19_000 {
			t.Fatalf("EstimatedImpactUSD = %d, want 19000", v2.EstimatedImpactUSD)
		}

		// Critical solely via HealthScore < 50
		v3 := BuildShiftVerdict(ShiftRun{HealthScore: 49})
		if v3.Level != VerdictCritical {
			t.Fatalf("got level %q, want CRITICAL for HealthScore < 50", v3.Level)
		}
	})
}
