package erp_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
)

func sampleAlert(ruleID, assetID, shiftID, eventID string, sev domain.Severity, ts time.Time) domain.Alert {
	return domain.Alert{
		ID:                 domain.DeterministicID("ALT", ruleID, assetID, eventID),
		RuleID:             ruleID,
		Severity:           sev,
		AssetID:            assetID,
		FunctionalLocation: "SITE-" + assetID,
		Zone:               domain.ZoneOpenPit,
		ShiftID:            shiftID,
		EventID:            eventID,
		Timestamp:          ts,
		Message:            "Alert " + ruleID + " on " + assetID,
		RecommendedAction:  "Inspect " + assetID,
	}
}

func TestOutboxIdempotentSyncAndReload(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 8, 30, 0, 0, time.UTC)
	ob := erp.NewOutbox()

	alerts := []domain.Alert{
		// GeneratesWorkOrder=true (CRITICAL -> Priority 1, M2, THERM-CL)
		sampleAlert("BIJIH006", "HT-01", "SHIFT-1", "EVT-1", domain.SeverityCritical, t0),
		// Duplicate (ShiftID, AssetID, RuleID) in same batch -> skipped
		sampleAlert("BIJIH006", "HT-01", "SHIFT-1", "EVT-2", domain.SeverityCritical, t0.Add(15*time.Minute)),
		// GeneratesWorkOrder=false -> skipped
		sampleAlert("BIJIH002", "HT-01", "SHIFT-1", "EVT-3", domain.SeverityHigh, t0),
		// GeneratesWorkOrder=false -> skipped
		sampleAlert("BIJIH010", "OT-GATEWAY", "SHIFT-1", "EVT-4", domain.SeverityMedium, t0),
		// GeneratesWorkOrder=true (MEDIUM -> Priority 3, M1, MILL-EFF)
		sampleAlert("BIJIH008", "SAG-01", "SHIFT-1", "EVT-5", domain.SeverityMedium, t0),
		// GeneratesWorkOrder=true (HIGH -> Priority 2, M1, MECH-BRG)
		sampleAlert("BIJIH005", "SAG-01", "SHIFT-1", "EVT-6", domain.SeverityHigh, t0),
	}

	created := ob.SyncFromAlerts(alerts, t0)
	if len(created) != 3 {
		t.Fatalf("expected 3 created work orders, got %d", len(created))
	}

	// Re-syncing same alerts must be a complete no-op.
	again := ob.SyncFromAlerts(alerts, t0.Add(time.Minute))
	if len(again) != 0 {
		t.Fatalf("expected 0 work orders on idempotent re-sync, got %d", len(again))
	}

	// Verify deterministic ordering: Priority asc (1, 2, 3), then ID asc.
	listed := ob.List()
	if len(listed) != 3 {
		t.Fatalf("List() len = %d, want 3", len(listed))
	}
	if listed[0].Priority != 1 || listed[0].RuleID != "BIJIH006" || listed[0].NotificationType != "M2" || listed[0].DamageCode != "THERM-CL" {
		t.Errorf("listed[0] unexpected: %+v", listed[0])
	}
	if listed[1].Priority != 2 || listed[1].RuleID != "BIJIH005" || listed[1].NotificationType != "M1" || listed[1].DamageCode != "MECH-BRG" {
		t.Errorf("listed[1] unexpected: %+v", listed[1])
	}
	if listed[2].Priority != 3 || listed[2].RuleID != "BIJIH008" || listed[2].NotificationType != "M1" || listed[2].DamageCode != "MILL-EFF" {
		t.Errorf("listed[2] unexpected: %+v", listed[2])
	}

	// Verify deterministic IdempotencyKey and ID format.
	wantIdem := domain.DeterministicID("IDEM", "SHIFT-1", "HT-01", "BIJIH006")
	wantWOID := domain.DeterministicID("WO", wantIdem)
	if listed[0].IdempotencyKey != wantIdem || listed[0].ID != wantWOID || listed[0].Status != domain.WorkOrderDraft {
		t.Errorf("unexpected work order keys/status: %+v", listed[0])
	}

	// Verify LoadOutbox preserves idempotency and audit log.
	reloaded := erp.LoadOutbox(ob.List(), ob.AuditLog())
	if dupAfterReload := reloaded.SyncFromAlerts(alerts, t0.Add(2*time.Minute)); len(dupAfterReload) != 0 {
		t.Fatalf("expected 0 new orders after LoadOutbox re-sync, got %d", len(dupAfterReload))
	}
	if ok, err := erp.VerifyAuditChain(reloaded.AuditLog()); !ok || err != nil {
		t.Fatalf("VerifyAuditChain after reload failed: ok=%v err=%v", ok, err)
	}
}

func TestOutboxLegalAndIllegalTransitions(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()

	created := ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH006", "HT-01", "SHIFT-1", "E1", domain.SeverityCritical, t0),
		sampleAlert("BIJIH007", "HT-02", "SHIFT-1", "E2", domain.SeverityHigh, t0),
	}, t0)
	if len(created) != 2 {
		t.Fatalf("expected 2 orders, got %d", len(created))
	}
	wo1ID := created[0].ID
	wo2ID := created[1].ID

	// Illegal transitions from DRAFT: Dispatch, Close, empty actor, unknown ID.
	if _, err := ob.Dispatch(wo1ID, "planner.a", "skip approve", t0); err == nil {
		t.Error("expected error dispatching DRAFT order")
	}
	if _, err := ob.Close(wo1ID, "planner.a", "skip all", t0); err == nil {
		t.Error("expected error closing DRAFT order")
	}
	if _, err := ob.Approve(wo1ID, "   ", "blank actor", t0); err == nil {
		t.Error("expected error approving with empty actor")
	}
	if _, err := ob.Approve("WO-NONEXISTENT", "planner.a", "note", t0); err == nil {
		t.Error("expected error approving unknown work order")
	}

	// Legal: DRAFT -> APPROVED
	approved, err := ob.Approve(wo1ID, "supt.budi", "Verified coolant spike", t0.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	wantERP := "SAP-PM-" + wo1ID[3:11]
	if approved.Status != domain.WorkOrderApproved || approved.ExternalERPOrderID != wantERP || approved.ApprovedBy != "supt.budi" {
		t.Errorf("unexpected approved order: %+v (want ExternalERPOrderID=%s)", approved, wantERP)
	}

	// Illegal from APPROVED: Approve again, Reject, Close
	if _, err := ob.Approve(wo1ID, "supt.budi", "double", t0); err == nil {
		t.Error("expected error re-approving APPROVED order")
	}
	if _, err := ob.Reject(wo1ID, "supt.budi", "too late", t0); err == nil {
		t.Error("expected error rejecting APPROVED order")
	}
	if _, err := ob.Close(wo1ID, "supt.budi", "skip dispatch", t0); err == nil {
		t.Error("expected error closing APPROVED order")
	}

	// Legal: APPROVED -> DISPATCHED
	dispatched, err := ob.Dispatch(wo1ID, "disp.sari", "Sent to heavy workshop bay 2", t0.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if dispatched.Status != domain.WorkOrderDispatched {
		t.Errorf("expected DISPATCHED, got %s", dispatched.Status)
	}

	// Illegal from DISPATCHED: Approve, Dispatch again, Reject
	if _, err := ob.Approve(wo1ID, "disp.sari", "no", t0); err == nil {
		t.Error("expected error approving DISPATCHED order")
	}
	if _, err := ob.Dispatch(wo1ID, "disp.sari", "double", t0); err == nil {
		t.Error("expected error dispatching DISPATCHED order")
	}
	if _, err := ob.Reject(wo1ID, "disp.sari", "no", t0); err == nil {
		t.Error("expected error rejecting DISPATCHED order")
	}

	// Legal: DISPATCHED -> CLOSED
	closed, err := ob.Close(wo1ID, "mech.andi", "Thermostat replaced and pressure tested", t0.Add(60*time.Minute))
	if err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if closed.Status != domain.WorkOrderClosed {
		t.Errorf("expected CLOSED, got %s", closed.Status)
	}

	// Illegal from CLOSED: any transition
	if _, err := ob.Close(wo1ID, "mech.andi", "again", t0); err == nil {
		t.Error("expected error re-closing CLOSED order")
	}
	if _, err := ob.Reject(wo1ID, "mech.andi", "no", t0); err == nil {
		t.Error("expected error rejecting CLOSED order")
	}

	// Legal: DRAFT -> REJECTED on wo2
	if _, err := ob.Reject(wo2ID, "", "empty actor", t0); err == nil {
		t.Error("expected error rejecting with empty actor")
	}
	rejected, err := ob.Reject(wo2ID, "planner.rina", "False positive during sensor swap", t0.Add(15*time.Minute))
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.Status != domain.WorkOrderRejected || rejected.ExternalERPOrderID != "" {
		t.Errorf("unexpected rejected order: %+v", rejected)
	}
	if _, err := ob.Approve(wo2ID, "planner.rina", "undo", t0); err == nil {
		t.Error("expected error approving REJECTED order")
	}

	// Get reflects final states.
	got1, ok := ob.Get(wo1ID)
	if !ok || got1.Status != domain.WorkOrderClosed {
		t.Errorf("Get(%s) = (%+v, %v), want CLOSED", wo1ID, got1, ok)
	}

	// Audit log should contain exactly 2 drafted + 3 transitions on wo1 + 1 reject on wo2 = 6 entries.
	log := ob.AuditLog()
	if len(log) != 6 {
		t.Fatalf("AuditLog len = %d, want 6", len(log))
	}
	if ok, err := erp.VerifyAuditChain(log); !ok || err != nil {
		t.Fatalf("VerifyAuditChain failed on valid log: ok=%v err=%v", ok, err)
	}
}

func TestAuditChainTamperDetectionAndJSONRoundtrip(t *testing.T) {
	// Empty chain is valid.
	if ok, err := erp.VerifyAuditChain(nil); !ok || err != nil {
		t.Fatalf("empty audit chain should be valid: ok=%v err=%v", ok, err)
	}

	t0 := time.Date(2026, 6, 1, 10, 0, 0, 123456789, time.FixedZone("WITA", 8*3600))
	ob := erp.NewOutbox()
	created := ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH003", "SM-01", "SHIFT-1", "E1", domain.SeverityCritical, t0),
	}, t0)
	if _, err := ob.Approve(created[0].ID, "eng.hse", "Immediate scrubber check", t0.Add(time.Minute)); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if _, err := ob.Dispatch(created[0].ID, "eng.hse", "Crew dispatched", t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	log := ob.AuditLog()
	if log[0].PrevHash != "GENESIS" || log[0].Seq != 1 {
		t.Fatalf("unexpected genesis entry: %+v", log[0])
	}

	// JSON roundtrip must preserve hash chain validity.
	raw, err := json.Marshal(log)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var roundtripped []domain.AuditEntry
	if err := json.Unmarshal(raw, &roundtripped); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if ok, err := erp.VerifyAuditChain(roundtripped); !ok || err != nil {
		t.Fatalf("VerifyAuditChain failed after JSON roundtrip: ok=%v err=%v", ok, err)
	}

	// Tamper 1: alter Detail on entry 2.
	tamperedDetail := append([]domain.AuditEntry(nil), log...)
	tamperedDetail[1].Detail += " (altered)"
	if ok, err := erp.VerifyAuditChain(tamperedDetail); ok || err == nil {
		t.Error("expected VerifyAuditChain to detect altered Detail")
	}

	// Tamper 2: alter Hash on entry 1.
	tamperedHash := append([]domain.AuditEntry(nil), log...)
	tamperedHash[0].Hash = strings.Repeat("0", 64)
	if ok, err := erp.VerifyAuditChain(tamperedHash); ok || err == nil {
		t.Error("expected VerifyAuditChain to detect altered Hash")
	}

	// Tamper 3: alter genesis PrevHash.
	tamperedGenesis := append([]domain.AuditEntry(nil), log...)
	tamperedGenesis[0].PrevHash = "NOT-GENESIS"
	tamperedGenesis[0].Hash = erp.ComputeEntryHash(tamperedGenesis[0])
	if ok, err := erp.VerifyAuditChain(tamperedGenesis); ok || err == nil {
		t.Error("expected VerifyAuditChain to reject invalid genesis PrevHash")
	}

	// Tamper 4: break sequence numbering (delete entry 2).
	tamperedSeq := []domain.AuditEntry{log[0], log[2]}
	if ok, err := erp.VerifyAuditChain(tamperedSeq); ok || err == nil {
		t.Error("expected VerifyAuditChain to detect broken sequence")
	}
}

func TestExportSAPODataJSON(t *testing.T) {
	// Empty export yields {"d":{"results":[]}}
	emptyBytes, err := erp.ExportSAPODataJSON(nil)
	if err != nil {
		t.Fatalf("ExportSAPODataJSON(nil) error: %v", err)
	}
	var parsedEmpty struct {
		D struct {
			Results []map[string]any `json:"results"`
		} `json:"d"`
	}
	if err := json.Unmarshal(emptyBytes, &parsedEmpty); err != nil {
		t.Fatalf("failed to parse empty OData JSON: %v", err)
	}
	if parsedEmpty.D.Results == nil || len(parsedEmpty.D.Results) != 0 {
		t.Fatalf("expected non-nil empty results array, got %#v", parsedEmpty.D.Results)
	}

	t0 := time.Date(2026, 6, 1, 11, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()
	created := ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH008", "SAG-01", "SHIFT-1", "E1", domain.SeverityMedium, t0),
		sampleAlert("BIJIH009", "HT-01", "SHIFT-1", "E2", domain.SeverityCritical, t0),
	}, t0)
	if _, err := ob.Approve(created[1].ID, "chief.eng", "Urgent", t0.Add(time.Minute)); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}

	data, err := erp.ExportSAPODataJSON(ob.List())
	if err != nil {
		t.Fatalf("ExportSAPODataJSON error: %v", err)
	}

	var parsed struct {
		D struct {
			Results []struct {
				NotificationID     string `json:"NotificationID"`
				ExternalERPOrderID string `json:"ExternalERPOrderID"`
				Priority           int    `json:"Priority"`
				Status             string `json:"Status"`
				EquipmentID        string `json:"EquipmentID"`
				DamageCode         string `json:"DamageCode"`
			} `json:"results"`
		} `json:"d"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal OData JSON: %v", err)
	}
	if len(parsed.D.Results) != 2 {
		t.Fatalf("expected 2 OData results, got %d", len(parsed.D.Results))
	}
	if parsed.D.Results[0].Priority != 1 || parsed.D.Results[0].EquipmentID != "HT-01" ||
		!strings.HasPrefix(parsed.D.Results[0].ExternalERPOrderID, "SAP-PM-") {
		t.Errorf("unexpected first OData record: %+v", parsed.D.Results[0])
	}
	if parsed.D.Results[1].Priority != 3 || parsed.D.Results[1].DamageCode != "MILL-EFF" {
		t.Errorf("unexpected second OData record: %+v", parsed.D.Results[1])
	}
}

func TestExportSafeCSVFormulaInjection(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	orders := []domain.WorkOrder{
		{
			ID:                 "WO-000000000001",
			IdempotencyKey:     "IDEM-000000000001",
			NotificationType:   "M2",
			Priority:           1,
			Status:             domain.WorkOrderApproved,
			ShiftID:            "SHIFT-1",
			AssetID:            "=CMD|' /C calc'!A0",
			FunctionalLocation: "+SUM(A1:A10)",
			RuleID:             "BIJIH001",
			AlertID:            "ALT-1",
			DamageCode:         "-2+3",
			Summary:            "@SUM(1+1)*cmd|' /C calc'!A0",
			RecommendedAction:  "\t=1+1",
			ApprovedBy:         "\r=HYPERLINK(\"http://evil\")",
			DecisionNote:       "  =1+1",
			CreatedAt:          t0,
			UpdatedAt:          t0,
		},
		{
			ID:                 "WO-000000000002",
			IdempotencyKey:     "IDEM-000000000002",
			NotificationType:   "M1",
			Priority:           2,
			Status:             domain.WorkOrderDraft,
			ShiftID:            "SHIFT-1",
			AssetID:            "HT-01",
			FunctionalLocation: "MINE-PIT-HT01",
			RuleID:             "BIJIH005",
			AlertID:            "ALT-2",
			DamageCode:         "MECH-BRG",
			Summary:            "Normal bearing alert, inspect soon",
			RecommendedAction:  "Schedule ultrasonic check",
			CreatedAt:          t0,
			UpdatedAt:          t0,
		},
	}

	raw, err := erp.ExportSafeCSV(orders)
	if err != nil {
		t.Fatalf("ExportSafeCSV failed: %v", err)
	}

	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatalf("csv.Reader failed: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 CSV rows (header + 2 records), got %d", len(rows))
	}

	col := make(map[string]int, len(rows[0]))
	for i, h := range rows[0] {
		col[h] = i
	}

	row1 := rows[1]
	formulaFields := []struct {
		name string
		want string
	}{
		{"asset_id", "'=CMD|' /C calc'!A0"},
		{"functional_location", "'+SUM(A1:A10)"},
		{"damage_code", "'-2+3"},
		{"summary", "'@SUM(1+1)*cmd|' /C calc'!A0"},
		{"recommended_action", "'\t=1+1"},
		{"approved_by", "'\r=HYPERLINK(\"http://evil\")"},
		{"decision_note", "'  =1+1"},
	}
	for _, f := range formulaFields {
		got := row1[col[f.name]]
		if got != f.want {
			t.Errorf("CSV column %s = %q, want neutralized %q", f.name, got, f.want)
		}
	}

	// Normal fields must remain untouched.
	row2 := rows[2]
	if row2[col["asset_id"]] != "HT-01" || row2[col["summary"]] != "Normal bearing alert, inspect soon" {
		t.Errorf("normal CSV cells unexpectedly altered: asset_id=%q summary=%q", row2[col["asset_id"]], row2[col["summary"]])
	}
}
