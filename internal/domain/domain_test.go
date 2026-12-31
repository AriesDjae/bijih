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
