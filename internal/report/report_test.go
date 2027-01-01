package report

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

func sampleCatalog() []domain.RuleMeta {
	return []domain.RuleMeta{
		{
			ID:                 "BIJIH001",
			Title:              "Operator Fatigue Microsleep",
			Category:           domain.CategorySafety,
			Severity:           domain.SeverityCritical,
			Description:        "Triggered on microsleep event or elevated fatigue score.",
			RecommendedAction:  "Dispatch pit supervisor and stand down haul truck.",
			GeneratesWorkOrder: true,
			SAPDamageCode:      "HSE-FAT",
			SAPNotifType:       "M2",
		},
		{
			ID:                 "BIJIH008",
			Title:              "SAG Mill Bearing Vibration",
			Category:           domain.CategoryPredictive,
			Severity:           domain.SeverityMedium,
			Description:        "Vibration RMS exceeds ISO-10816 warning threshold.",
			RecommendedAction:  "Schedule ultrasonic bearing inspection during shift window.",
			GeneratesWorkOrder: true,
			SAPDamageCode:      "MEC-VIB",
			SAPNotifType:       "M1",
		},
		{
			ID:                 "BIJIH012",
			Title:              "Telemetry Clock Skew Notice",
			Category:           domain.CategoryIntegrity,
			Severity:           domain.SeverityLow,
			Description:        "Minor NTP drift observed on PLC gateway.",
			RecommendedAction:  "Verify NTP peer synchronization.",
			GeneratesWorkOrder: false,
		},
	}
}

func sampleShiftRun() domain.ShiftRun {
	ts := time.Date(2026, 4, 2, 12, 30, 0, 0, time.UTC)
	return domain.ShiftRun{
		RunID:       "run-20260402-day",
		ShiftID:     "SHIFT-20260402-DAY",
		Scenario:    "smelter_upset",
		Seed:        77,
		CreatedAt:   ts,
		HealthScore: 77,
		Ingest: domain.IngestStats{
			FramesRead:         480,
			FramesAccepted:     465,
			DuplicatesDropped:  12,
			BufferedReplayed:   34,
			CorruptFramesTrunc: 3,
			WALBytes:           65536,
		},
		Assets: []domain.AssetHealthSummary{
			{
				Asset: domain.Asset{
					ID:                 "HT-793-01",
					Name:               "CAT 793F Haul Truck #1",
					Kind:               domain.AssetHaulTruck,
					Zone:               domain.ZoneOpenPit,
					FunctionalLocation: "SITE-OP-HAUL-01",
					Model:              "CAT 793F",
				},
				FramesSeen:         120,
				LastSeen:           ts,
				Status:             "CRITICAL",
				HealthScore:        60,
				AlertCount:         1,
				CriticalAlerts:     1,
				LatestCoolantTempC: domain.Float64Ptr(94.5),
			},
			{
				Asset: domain.Asset{
					ID:                 "SAG-MILL-01",
					Name:               "Primary SAG Mill 01",
					Kind:               domain.AssetSAGMill,
					Zone:               domain.ZoneConcentrator,
					FunctionalLocation: "SITE-CONC-SAG-01",
					Model:              "Metso 36ft",
				},
				FramesSeen:         120,
				LastSeen:           ts,
				Status:             "WARNING",
				HealthScore:        84,
				AlertCount:         1,
				LatestVibrationMmS: domain.Float64Ptr(8.4),
			},
		},
		Alerts: []domain.Alert{
			{
				ID:                 "ALR-002",
				RuleID:             "BIJIH008",
				RuleTitle:          "SAG Mill Bearing Vibration",
				Category:           domain.CategoryPredictive,
				Severity:           domain.SeverityMedium,
				AssetID:            "SAG-MILL-01",
				FunctionalLocation: "SITE-CONC-SAG-01",
				Zone:               domain.ZoneConcentrator,
				ShiftID:            "SHIFT-20260402-DAY",
				EventID:            "evt-202",
				Timestamp:          ts,
				Message:            "Vibration RMS 8.40 mm/s exceeds 7.10 mm/s",
				MetricName:         "vibration_rms_mms",
				ObservedValue:      8.4,
				ThresholdValue:     7.1,
				Unit:               "mm/s",
				RecommendedAction:  "Schedule ultrasonic bearing inspection",
			},
			{
				ID:                 "ALR-001",
				RuleID:             "BIJIH001",
				RuleTitle:          "Operator Fatigue Microsleep",
				Category:           domain.CategorySafety,
				Severity:           domain.SeverityCritical,
				AssetID:            "HT-793-01",
				FunctionalLocation: "SITE-OP-HAUL-01",
				Zone:               domain.ZoneOpenPit,
				ShiftID:            "SHIFT-20260402-DAY",
				EventID:            "evt-101",
				Timestamp:          ts,
				Message:            "=CMD|' /C calc'!A0 fatigue event",
				MetricName:         "fatigue_score",
				ObservedValue:      0.92,
				ThresholdValue:     0.80,
				Unit:               "score",
				RecommendedAction:  "+Stand down operator immediately",
			},
			{
				ID:                 "ALR-003",
				RuleID:             "BIJIH012",
				RuleTitle:          "Telemetry Clock Skew Notice",
				Category:           domain.CategoryIntegrity,
				Severity:           domain.SeverityLow,
				AssetID:            "GW-CONC-01",
				FunctionalLocation: "SITE-CONC-GW-01",
				Zone:               domain.ZoneConcentrator,
				ShiftID:            "SHIFT-20260402-DAY",
				EventID:            "evt-303",
				Timestamp:          ts,
				Message:            "Minor NTP drift 1.8s",
				MetricName:         "clock_skew_s",
				ObservedValue:      1.8,
				ThresholdValue:     1.0,
				Unit:               "s",
				RecommendedAction:  "Check NTP peer",
			},
		},
		WorkOrders: []domain.WorkOrder{
			{
				ID:                 "WO-001",
				IdempotencyKey:     "wo-key-1",
				NotificationType:   "M2",
				Priority:           1,
				Status:             domain.WorkOrderDraft,
				ShiftID:            "SHIFT-20260402-DAY",
				AssetID:            "HT-793-01",
				FunctionalLocation: "SITE-OP-HAUL-01",
				RuleID:             "BIJIH001",
				AlertID:            "ALR-001",
				DamageCode:         "HSE-FAT",
				Summary:            "Stand down HT-793-01 for fatigue review",
				RecommendedAction:  "Dispatch pit supervisor",
				CreatedAt:          ts,
				UpdatedAt:          ts,
			},
		},
		Reconciliation: &domain.MassBalanceReport{
			ShiftID:                 "SHIFT-20260402-DAY",
			MeasuredAt:              ts,
			PitDispatchOreKg:        42_000_000,
			CrusherBeltScaleOreKg:   41_600_000,
			HaulageVarianceKg:       -400_000,
			HaulageVarianceBps:      -95,
			FeedCuMg:                241_280_000_000,
			ConcentrateCuMg:         212_500_000_000,
			TailingCuMg:             27_500_000_000,
			AccountedCuMg:           240_000_000_000,
			UnaccountedCuMg:         -1_280_000_000,
			ClosureErrorBps:         53,
			CuRecoveryBps:           8807,
			TargetRecoveryBps:       8800,
			SmelterRecoveryBps:      9740,
			FuelLPerKtKmBps:         9350,
			BaselineFuelLPerKtKmBps: 9200,
			FuelDriftBps:            163,
			Balanced:                true,
		},
		AuditLog: []domain.AuditEntry{
			{
				Seq:       1,
				Timestamp: ts,
				Actor:     "bijih-engine",
				Action:    "EVALUATE_SHIFT",
				TargetID:  "run-20260402-day",
				Detail:    "Shift evaluated deterministically",
				PrevHash:  "0000000000000000000000000000000000000000000000000000000000000000",
				Hash:      "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
			},
		},
		AuditChainValid: true,
	}
}

func TestEscapeCSVCell(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"normal text", "normal text"},
		{"HT-793-01", "HT-793-01"},
		{"=SUM(A1:A2)", "'=SUM(A1:A2)"},
		{"+1+1", "'+1+1"},
		{"-2+3", "'-2+3"},
		{"@SUM(1,2)", "'@SUM(1,2)"},
		{"\t=CMD()", "'\t=CMD()"},
		{"\r=CMD()", "'\r=CMD()"},
		{"  =HYPERLINK(\"x\")", "'  =HYPERLINK(\"x\")"},
		{"   -42", "'   -42"},
	}
	for _, tc := range cases {
		if got := EscapeCSVCell(tc.in); got != tc.want {
			t.Errorf("EscapeCSVCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatAllRunFormats(t *testing.T) {
	run := sampleShiftRun()
	catalog := sampleCatalog()

	// 1. Text format
	txt, err := FormatText(run)
	if err != nil {
		t.Fatalf("FormatText failed: %v", err)
	}
	txtStr := string(txt)
	for _, want := range []string{
		"run-20260402-day",
		"Health Score : 77/100",
		"OT-TO-IT SPOOL & DEDUP INTEGRITY",
		"TOP ALERTS",
		"SAP PM WORK ORDERS",
		"METALLURGICAL MASS BALANCE",
		"88.07%",
		"VALID",
	} {
		if !strings.Contains(txtStr, want) {
			t.Errorf("FormatText missing %q\nOutput:\n%s", want, txtStr)
		}
	}

	// 2. JSON format
	js, err := FormatJSON(run)
	if err != nil {
		t.Fatalf("FormatJSON failed: %v", err)
	}
	var decoded domain.ShiftRun
	if err := json.Unmarshal(js, &decoded); err != nil {
		t.Fatalf("FormatJSON produced invalid JSON: %v", err)
	}
	if decoded.RunID != run.RunID || len(decoded.Alerts) != 3 || decoded.Reconciliation.CuRecoveryBps != 8807 {
		t.Fatalf("FormatJSON roundtrip mismatch: %+v", decoded)
	}

	// 3. Markdown format
	md, err := FormatMarkdown(run)
	if err != nil {
		t.Fatalf("FormatMarkdown failed: %v", err)
	}
	mdStr := string(md)
	for _, want := range []string{
		"# Bijih Shift Operations Report",
		"## Shift KPIs",
		"## OT-to-IT Spool & Dedup Integrity",
		"## Fleet & Plant Health Matrix",
		"## Alerts",
		"## SAP PM Work Orders",
		"## Metallurgical Mass Balance",
		`\|`, // pipe inside message must be escaped
	} {
		if !strings.Contains(mdStr, want) {
			t.Errorf("FormatMarkdown missing %q", want)
		}
	}

	// 4. CSV format with formula-injection neutralization
	csvBytes, err := FormatCSV(run)
	if err != nil {
		t.Fatalf("FormatCSV failed: %v", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
	if err != nil {
		t.Fatalf("FormatCSV produced invalid CSV: %v", err)
	}
	if len(rows) != 4 { // header + 3 alerts
		t.Fatalf("CSV rows = %d, want 4", len(rows))
	}
	// Highest severity alert (ALR-001) comes first after header.
	firstAlertRow := rows[1]
	if firstAlertRow[0] != "ALR-001" {
		t.Fatalf("first CSV alert = %q, want ALR-001", firstAlertRow[0])
	}
	if !strings.HasPrefix(firstAlertRow[15], "'=CMD") {
		t.Errorf("CSV message not neutralized: %q", firstAlertRow[15])
	}
	if !strings.HasPrefix(firstAlertRow[16], "'+Stand down") {
		t.Errorf("CSV recommended_action not neutralized: %q", firstAlertRow[16])
	}

	// 5. SARIF 2.1.0 format
	sarifBytes, err := FormatSARIF(run, catalog)
	if err != nil {
		t.Fatalf("FormatSARIF failed: %v", err)
	}
	var parsed struct {
		Schema  string `json:"$schema"`
		Version string `json:"version"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string `json:"ruleId"`
				Level     string `json:"level"`
				Locations []struct {
					LogicalLocations []struct {
						Name               string `json:"name"`
						FullyQualifiedName string `json:"fullyQualifiedName"`
						Kind               string `json:"kind"`
					} `json:"logicalLocations"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(sarifBytes, &parsed); err != nil {
		t.Fatalf("FormatSARIF produced invalid JSON: %v", err)
	}
	if parsed.Schema != sarifSchemaURI {
		t.Errorf("SARIF $schema = %q, want %q", parsed.Schema, sarifSchemaURI)
	}
	if parsed.Version != "2.1.0" {
		t.Errorf("SARIF version = %q, want 2.1.0", parsed.Version)
	}
	if len(parsed.Runs) != 1 || parsed.Runs[0].Tool.Driver.Name != "Bijih" {
		t.Fatalf("unexpected SARIF tool driver: %+v", parsed.Runs)
	}
	if len(parsed.Runs[0].Tool.Driver.Rules) != 3 {
		t.Errorf("SARIF rules count = %d, want 3", len(parsed.Runs[0].Tool.Driver.Rules))
	}
	results := parsed.Runs[0].Results
	if len(results) != 3 {
		t.Fatalf("SARIF results count = %d, want 3", len(results))
	}
	// Sorted: CRITICAL -> error, MEDIUM -> warning, LOW -> note.
	wantLevels := []string{"error", "warning", "note"}
	for i, wantLvl := range wantLevels {
		if results[i].Level != wantLvl {
			t.Errorf("SARIF result[%d] level = %q, want %q", i, results[i].Level, wantLvl)
		}
	}
	locs := results[0].Locations[0].LogicalLocations
	if len(locs) != 2 || locs[0].Name != "SITE-OP-HAUL-01" || locs[1].Name != "HT-793-01" {
		t.Errorf("SARIF result[0] logicalLocations mismatch: %+v", locs)
	}
}

func TestDiffRunsCleanPassAndRegressions(t *testing.T) {
	base := sampleShiftRun()

	// Clean pass: candidate resolves CRITICAL alert, improves score and recovery.
	cleanCand := sampleShiftRun()
	cleanCand.RunID = "run-clean-cand"
	cleanCand.HealthScore = 95
	cleanCand.Alerts = []domain.Alert{base.Alerts[0]} // only MEDIUM remains
	cleanCand.Reconciliation = &domain.MassBalanceReport{
		CuRecoveryBps:   8900,
		ClosureErrorBps: 40,
	}

	passDiff := DiffRuns(base, cleanCand)
	if passDiff.Regressed {
		t.Fatalf("expected clean pass, got Regressed=true reasons=%v", passDiff.RegressionReasons)
	}
	if passDiff.ScoreDelta != 18 || passDiff.CriticalDelta != -1 {
		t.Errorf("unexpected deltas on clean pass: %+v", passDiff)
	}
	if len(passDiff.ResolvedAlerts) != 2 || len(passDiff.NewAlerts) != 0 {
		t.Errorf("unexpected resolved/new alerts: resolved=%d new=%d", len(passDiff.ResolvedAlerts), len(passDiff.NewAlerts))
	}

	// Regression: score drops by 12, new HIGH alert appears, recovery drops 250 bps, closure increases 120 bps.
	badCand := sampleShiftRun()
	badCand.RunID = "run-bad-cand"
	badCand.HealthScore = 65
	badCand.Alerts = append(append([]domain.Alert{}, base.Alerts...),
		domain.Alert{
			ID:       "ALR-NEW-HIGH",
			RuleID:   "BIJIH004",
			Severity: domain.SeverityHigh,
			AssetID:  "FLASH-01",
			Zone:     domain.ZoneSmelter,
			Message:  "SO2 off-gas excursion",
		},
		domain.Alert{
			ID:       "ALR-NEW-CRIT",
			RuleID:   "BIJIH002",
			Severity: domain.SeverityCritical,
			AssetID:  "HT-793-02",
			Zone:     domain.ZoneOpenPit,
			Message:  "Tire TKPH critical overload",
		},
	)
	badCand.Reconciliation = &domain.MassBalanceReport{
		CuRecoveryBps:   8557, // -250 bps vs 8807
		ClosureErrorBps: 173,  // +120 bps vs 53
	}

	regDiff := DiffRuns(base, badCand)
	if !regDiff.Regressed {
		t.Fatalf("expected regression, got Regressed=false")
	}
	if regDiff.CriticalDelta != 1 || regDiff.ScoreDelta != -12 || regDiff.RecoveryDeltaBps != -250 || regDiff.ClosureDeltaBps != 120 {
		t.Errorf("unexpected regression deltas: %+v", regDiff)
	}
	if len(regDiff.NewAlerts) != 2 {
		t.Fatalf("NewAlerts len = %d, want 2", len(regDiff.NewAlerts))
	}
	if len(regDiff.RegressionReasons) < 5 {
		t.Errorf("expected all 5 regression reasons triggered, got %v", regDiff.RegressionReasons)
	}

	// FormatDiffText & FormatDiffJSON
	diffTxt, err := FormatDiffText(regDiff)
	if err != nil {
		t.Fatalf("FormatDiffText failed: %v", err)
	}
	if !strings.Contains(string(diffTxt), "REGRESSED") || !strings.Contains(string(diffTxt), "BIJIH004") {
		t.Errorf("FormatDiffText missing expected content:\n%s", string(diffTxt))
	}

	diffJS, err := FormatDiffJSON(regDiff)
	if err != nil {
		t.Fatalf("FormatDiffJSON failed: %v", err)
	}
	var decodedDiff domain.DiffReport
	if err := json.Unmarshal(diffJS, &decodedDiff); err != nil {
		t.Fatalf("FormatDiffJSON invalid JSON: %v", err)
	}
	if !decodedDiff.Regressed || decodedDiff.CandidateRunID != "run-bad-cand" {
		t.Errorf("FormatDiffJSON roundtrip mismatch: %+v", decodedDiff)
	}
}

func TestDiffRunsIndividualThresholdsAndBoundaries(t *testing.T) {
	makeBase := func() domain.ShiftRun {
		return domain.ShiftRun{
			RunID:       "base",
			HealthScore: 90,
			Alerts:      []domain.Alert{},
			Reconciliation: &domain.MassBalanceReport{
				CuRecoveryBps:   8800,
				ClosureErrorBps: 50,
			},
		}
	}

	cases := []struct {
		name      string
		mutate    func(*domain.ShiftRun)
		regressed bool
	}{
		{
			name: "boundary_non_regression",
			mutate: func(c *domain.ShiftRun) {
				c.HealthScore = 81 // delta -9 (> -10)
				c.Alerts = []domain.Alert{{ID: "M1", RuleID: "BIJIH008", Severity: domain.SeverityMedium, AssetID: "SAG-01", Zone: domain.ZoneConcentrator}}
				c.Reconciliation.CuRecoveryBps = 8601  // delta -199 (> -200)
				c.Reconciliation.ClosureErrorBps = 149 // delta +99 (< 100)
			},
			regressed: false,
		},
		{
			name: "score_drop_10_regresses",
			mutate: func(c *domain.ShiftRun) {
				c.HealthScore = 80 // delta -10
			},
			regressed: true,
		},
		{
			name: "new_high_alert_regresses",
			mutate: func(c *domain.ShiftRun) {
				c.Alerts = []domain.Alert{{ID: "H1", RuleID: "BIJIH004", Severity: domain.SeverityHigh, AssetID: "FLASH-01", Zone: domain.ZoneSmelter}}
			},
			regressed: true,
		},
		{
			name: "recovery_drop_200_bps_regresses",
			mutate: func(c *domain.ShiftRun) {
				c.Reconciliation.CuRecoveryBps = 8600 // delta -200
			},
			regressed: true,
		},
		{
			name: "closure_increase_100_bps_regresses",
			mutate: func(c *domain.ShiftRun) {
				c.Reconciliation.ClosureErrorBps = 150 // delta +100
			},
			regressed: true,
		},
		{
			name: "critical_delta_positive_regresses",
			mutate: func(c *domain.ShiftRun) {
				c.Alerts = []domain.Alert{{ID: "C1", RuleID: "BIJIH001", Severity: domain.SeverityCritical, AssetID: "HT-01", Zone: domain.ZoneOpenPit}}
			},
			regressed: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := makeBase()
			cand := makeBase()
			cand.RunID = "cand-" + tc.name
			tc.mutate(&cand)

			d := DiffRuns(base, cand)
			if d.Regressed != tc.regressed {
				t.Errorf("DiffRuns(%s) Regressed=%v, want %v (reasons=%v)", tc.name, d.Regressed, tc.regressed, d.RegressionReasons)
			}
			if tc.regressed && len(d.RegressionReasons) == 0 {
				t.Errorf("DiffRuns(%s) regressed without reasons", tc.name)
			}
		})
	}
}

func TestDiffRunsMissingCandidateReconciliationAndAuSolids(t *testing.T) {
	base := sampleShiftRun()

	// Missing candidate reconciliation when baseline has reconciliation must regress.
	missingRecon := sampleShiftRun()
	missingRecon.Reconciliation = nil
	d := DiffRuns(base, missingRecon)
	if !d.Regressed {
		t.Fatal("expected regression when candidate is missing reconciliation")
	}
	foundMissing := false
	for _, r := range d.RegressionReasons {
		if strings.Contains(r, "missing metallurgical reconciliation data") {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Errorf("expected missing reconciliation reason, got %v", d.RegressionReasons)
	}

	// Worsened Au recovery and solids closure error must trigger regression reasons.
	baseAu := sampleShiftRun()
	baseAu.Reconciliation.AuRecoveryBps = 8200
	baseAu.Reconciliation.SolidsClosureErrorBps = 40
	candAu := sampleShiftRun()
	candAu.Reconciliation.AuRecoveryBps = 7950        // -250 bps
	candAu.Reconciliation.SolidsClosureErrorBps = 180 // +140 bps
	dAu := DiffRuns(baseAu, candAu)
	if !dAu.Regressed {
		t.Fatal("expected regression on Au recovery drop and solids closure spike")
	}
	reasons := strings.Join(dAu.RegressionReasons, " | ")
	if !strings.Contains(reasons, "gold recovery") || !strings.Contains(reasons, "solids") {
		t.Errorf("expected gold recovery and solids closure reasons, got %v", dAu.RegressionReasons)
	}
}

func TestFormatHandoverPlainLanguageBrief(t *testing.T) {
	run := sampleShiftRun()
	run.Reconciliation.FeedDryOreKg = 40_000_000
	run.Reconciliation.ConcentrateDryKg = 800_000
	run.Reconciliation.TailingDryKg = 39_100_000
	run.Reconciliation.SolidsClosureErrorBps = 25
	run.Reconciliation.FeedAuUg = 12_500_000_000        // 12.50 kg
	run.Reconciliation.ConcentrateAuUg = 10_000_000_000 // 10.00 kg
	run.Reconciliation.TailingAuUg = 2_400_000_000      // 2.40 kg
	run.Reconciliation.UnaccountedAuUg = -100_000_000   // -0.10 kg
	run.Reconciliation.AuRecoveryBps = 8000
	run.Reconciliation.AuClosureErrorBps = 80
	run.Reconciliation.Balanced = false
	run.Assets[0].PeakCoolantTempC = domain.Float64Ptr(108.5)
	run.Assets[0].LatestCoolantTempC = domain.Float64Ptr(94.5)
	run.Assets[1].PeakVibrationMmS = domain.Float64Ptr(11.2)
	run.Assets[1].LatestVibrationMmS = domain.Float64Ptr(8.4)
	run.WorkOrders = append(run.WorkOrders, domain.WorkOrder{
		ID:               "WO-002",
		NotificationType: "M1",
		Priority:         2,
		Status:           domain.WorkOrderDLQ,
		AssetID:          "SAG-MILL-01",
		Summary:          "SAP outage delivery failed",
	})

	out, err := FormatHandover(run)
	if err != nil {
		t.Fatalf("FormatHandover failed: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"Shift Handover Brief",
		"CRITICAL",
		"Estimated",
		"reference prices",
		"1.",
		"Open Pit",
		"Concentrator",
		"108.5", // peak coolant, NOT misleading 94.5 latest tick
		"11.2",  // peak vibration
		"tonnes",
		"kg",
		"DMT",
		"241280000000", // compact exact integer mg audit note
		"12500000000",  // compact exact integer ug audit note
		"DRAFT",
		"FAILED_DLQ",
		"VALID",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("FormatHandover missing %q\nOutput:\n%s", want, s)
		}
	}
}

func TestFormatTextAndMarkdownRenderVerdictGoldAndDMT(t *testing.T) {
	run := sampleShiftRun()
	v := domain.BuildShiftVerdict(run)
	run.Verdict = &v
	run.Reconciliation.FeedDryOreKg = 40_000_000
	run.Reconciliation.SolidsClosureErrorBps = 35
	run.Reconciliation.FeedAuUg = 12_500_000_000
	run.Reconciliation.ConcentrateAuUg = 10_200_000_000
	run.Reconciliation.TailingAuUg = 2_250_000_000
	run.Reconciliation.UnaccountedAuUg = -50_000_000
	run.Reconciliation.AuRecoveryBps = 8160
	run.Reconciliation.SmelterAuRecoveryBps = 9650
	run.Reconciliation.AuClosureErrorBps = 40

	txt, err := FormatText(run)
	if err != nil {
		t.Fatalf("FormatText failed: %v", err)
	}
	txtStr := string(txt)
	for _, want := range []string{v.Headline, "DMT", "Au Recovery", "81.60%"} {
		if !strings.Contains(txtStr, want) {
			t.Errorf("FormatText missing %q\n%s", want, txtStr)
		}
	}

	md, err := FormatMarkdown(run)
	if err != nil {
		t.Fatalf("FormatMarkdown failed: %v", err)
	}
	mdStr := string(md)
	for _, want := range []string{v.Headline, "DMT", "Au Recovery", "81.60%"} {
		if !strings.Contains(mdStr, want) {
			t.Errorf("FormatMarkdown missing %q\n%s", want, mdStr)
		}
	}
}

func TestFormatHandoverIncludesCustomZoneAssets(t *testing.T) {
	ts := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	run := domain.ShiftRun{
		RunID:       "custom-zone-run",
		ShiftID:     "SHIFT-CUSTOM-01",
		Scenario:    "upload_csv",
		CreatedAt:   ts,
		HealthScore: 55,
		Assets: []domain.AssetHealthSummary{
			{
				Asset: domain.Asset{
					ID:   "HT-999-X",
					Name: "HT-999-X",
					Kind: domain.AssetHaulTruck,
					Zone: domain.SiteZone("north_bench"),
				},
				FramesSeen:        2,
				LastSeen:          ts,
				Status:            "CRITICAL",
				HealthScore:       60,
				AlertCount:        1,
				CriticalAlerts:    1,
				PeakCoolantTempC:  domain.Float64Ptr(112.0),
				WorstAlertSummary: "Engine coolant 112.0 C",
			},
			{
				Asset: domain.Asset{
					ID:   "PUMP-AUX-01",
					Name: "Tailings Booster Pump 01",
					Kind: domain.AssetKind("pump"),
					Zone: "",
				},
				FramesSeen:        2,
				LastSeen:          ts,
				Status:            "WARNING",
				HealthScore:       85,
				AlertCount:        1,
				PeakVibrationMmS:  domain.Float64Ptr(8.5),
				WorstAlertSummary: "Bearing vibration 8.5 mm/s",
			},
		},
		Alerts: []domain.Alert{
			{
				ID:       "ALT-1",
				RuleID:   "BIJIH006",
				Severity: domain.SeverityCritical,
				AssetID:  "HT-999-X",
				Zone:     domain.SiteZone("north_bench"),
				Message:  "Coolant runaway",
			},
			{
				ID:       "ALT-2",
				RuleID:   "BIJIH005",
				Severity: domain.SeverityHigh,
				AssetID:  "PUMP-AUX-01",
				Zone:     "",
				Message:  "High vibration",
			},
		},
		AuditChainValid: true,
	}

	out, err := FormatHandover(run)
	if err != nil {
		t.Fatalf("FormatHandover failed: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"## Equipment Needing Attention",
		"Other / Unassigned Units",
		"HT-999-X",
		"112.0",
		"PUMP-AUX-01",
		"8.5",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("FormatHandover missing %q\nOutput:\n%s", want, s)
		}
	}
}
