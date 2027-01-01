package erp_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

	// Legal: DRAFT -> APPROVED (must NOT fabricate ExternalERPOrderID before SAP delivery)
	approved, err := ob.ApproveWithRole(wo1ID, "supt.budi", "shift_supervisor", "Verified coolant spike", t0.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("ApproveWithRole failed: %v", err)
	}
	if approved.Status != domain.WorkOrderApproved || approved.ExternalERPOrderID != "" ||
		approved.ApprovedBy != "supt.budi" || approved.ApproverRole != "shift_supervisor" {
		t.Errorf("unexpected approved order: %+v (want empty ExternalERPOrderID)", approved)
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
	if _, err := ob.Reject(wo2ID, "planner.rina", "   ", t0); err == nil {
		t.Error("expected error rejecting with empty reason note")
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
	if _, err := ob.Dispatch(created[0].ID, "disp.sari", "Crew dispatched", t0.Add(2*time.Minute)); err != nil {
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
	if _, err := ob.ApproveWithRole(created[1].ID, "chief.eng", "superintendent", "Urgent", t0.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveWithRole failed: %v", err)
	}
	if _, err := ob.DispatchToSAP(context.Background(), created[1].ID, "planner.budi", "planner", "Dispatch to workshop", t0.Add(2*time.Minute), nil, nil); err != nil {
		t.Fatalf("DispatchToSAP failed: %v", err)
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
				ApproverRole       string `json:"ApproverRole"`
				DispatchedBy       string `json:"DispatchedBy"`
				DeliveryAttempts   int    `json:"DeliveryAttempts"`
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
		!strings.HasPrefix(parsed.D.Results[0].ExternalERPOrderID, "SAP-PM-") ||
		parsed.D.Results[0].ApproverRole != "superintendent" ||
		parsed.D.Results[0].DispatchedBy != "planner.budi" ||
		parsed.D.Results[0].DeliveryAttempts != 1 {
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

func TestExportSafeCSVLeadingTabAndCRWithFormula(t *testing.T) {
	orders := []domain.WorkOrder{
		{
			ID:           "WO-TAB",
			Priority:     1,
			Status:       domain.WorkOrderDraft,
			DecisionNote: " \t=1+1",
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
	col := make(map[string]int, len(rows[0]))
	for i, h := range rows[0] {
		col[h] = i
	}
	if got := rows[1][col["decision_note"]]; got != "' \t=1+1" {
		t.Errorf("decision_note = %q, want %q", got, "' \t=1+1")
	}
	for _, wantCol := range []string{"approver_role", "dispatched_by", "delivery_attempts", "last_delivery_error"} {
		if _, ok := col[wantCol]; !ok {
			t.Errorf("expected CSV column %q", wantCol)
		}
	}
}

func TestMockSAPServerODataProtocolAndConcurrency(t *testing.T) {
	sap := erp.NewMockSAPServer()
	h := sap.Handler()

	// POST without CSRF token must return 403.
	req := httptest.NewRequest(http.MethodPost, erp.MockSAPPath, strings.NewReader(`{"NotificationType":"M2","Equipment":"HT-01"}`))
	req.Header.Set("Idempotency-Key", "IDEM-NO-CSRF")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST without CSRF = %d, want 403", rec.Code)
	}

	// Fetch CSRF token.
	getReq := httptest.NewRequest(http.MethodGet, erp.MockSAPPath, nil)
	getReq.Header.Set("X-CSRF-Token", "Fetch")
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET CSRF = %d, want 200 (body=%s)", getRec.Code, getRec.Body.String())
	}
	csrf := getRec.Header().Get("X-CSRF-Token")
	if csrf == "" {
		t.Fatal("expected non-empty X-CSRF-Token response header")
	}

	// POST without Idempotency-Key must return 400.
	noIdem := httptest.NewRequest(http.MethodPost, erp.MockSAPPath, strings.NewReader(`{"NotificationType":"M2","Equipment":"HT-01"}`))
	noIdem.Header.Set("X-CSRF-Token", csrf)
	noIdemRec := httptest.NewRecorder()
	h.ServeHTTP(noIdemRec, noIdem)
	if noIdemRec.Code != http.StatusBadRequest {
		t.Fatalf("POST without Idempotency-Key = %d, want 400", noIdemRec.Code)
	}

	// First valid POST returns 201 Created with SAP-PM-10000001.
	post1 := httptest.NewRequest(http.MethodPost, erp.MockSAPPath, strings.NewReader(`{"NotificationType":"M2","Equipment":"HT-01"}`))
	post1.Header.Set("X-CSRF-Token", csrf)
	post1.Header.Set("Idempotency-Key", "IDEM-KEY-1")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, post1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first POST = %d, want 201 (body=%s)", rec1.Code, rec1.Body.String())
	}
	var resp1 struct {
		D struct {
			MaintenanceNotification string `json:"MaintenanceNotification"`
		} `json:"d"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode resp1: %v", err)
	}
	if resp1.D.MaintenanceNotification != "SAP-PM-10000001" {
		t.Fatalf("got %q, want SAP-PM-10000001", resp1.D.MaintenanceNotification)
	}

	// Replay with same Idempotency-Key returns 200 OK with same ID.
	post2 := httptest.NewRequest(http.MethodPost, erp.MockSAPPath, strings.NewReader(`{"NotificationType":"M2","Equipment":"HT-01"}`))
	post2.Header.Set("X-CSRF-Token", csrf)
	post2.Header.Set("Idempotency-Key", "IDEM-KEY-1")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, post2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("duplicate POST = %d, want 200", rec2.Code)
	}
	var resp2 struct {
		D struct {
			MaintenanceNotification string `json:"MaintenanceNotification"`
			IdempotentReplay        bool   `json:"IdempotentReplay"`
		} `json:"d"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("decode resp2: %v", err)
	}
	if resp2.D.MaintenanceNotification != "SAP-PM-10000001" || !resp2.D.IdempotentReplay {
		t.Fatalf("unexpected duplicate response: %+v", resp2.D)
	}

	// Outage returns 503 on both GET and POST and increments FailedOutage on POST.
	sap.SetOutage(true)
	if !sap.IsOutage() {
		t.Fatal("expected IsOutage() == true")
	}
	getOut := httptest.NewRequest(http.MethodGet, erp.MockSAPPath, nil)
	getOut.Header.Set("X-CSRF-Token", "Fetch")
	getOutRec := httptest.NewRecorder()
	h.ServeHTTP(getOutRec, getOut)
	if getOutRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET during outage = %d, want 503", getOutRec.Code)
	}
	postOut := httptest.NewRequest(http.MethodPost, erp.MockSAPPath, strings.NewReader(`{"NotificationType":"M2","Equipment":"HT-01"}`))
	postOut.Header.Set("X-CSRF-Token", csrf)
	postOut.Header.Set("Idempotency-Key", "IDEM-KEY-2")
	postOutRec := httptest.NewRecorder()
	h.ServeHTTP(postOutRec, postOut)
	if postOutRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST during outage = %d, want 503", postOutRec.Code)
	}
	stats := sap.Stats()
	if !stats.Outage || stats.DeliveredTotal != 1 || stats.DuplicatesReused != 1 || stats.FailedOutage != 1 || stats.LastERPOrderID != "SAP-PM-10000001" {
		t.Fatalf("unexpected SAP stats: %+v", stats)
	}

	// Concurrent deliveries must be thread-safe and idempotent.
	sap.SetOutage(false)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			wo := domain.WorkOrder{
				ID:               "WO-CONC",
				IdempotencyKey:   "IDEM-CONC",
				NotificationType: "M1",
				AssetID:          "SAG-01",
			}
			ids[idx], errs[idx] = erp.DeliverNotification(context.Background(), sap, wo)
		}(i)
	}
	wg.Wait()
	for i := 0; i < 8; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent DeliverNotification[%d] error: %v", i, errs[i])
		}
		if ids[i] != "SAP-PM-10000002" {
			t.Fatalf("concurrent DeliverNotification[%d] id=%q, want SAP-PM-10000002", i, ids[i])
		}
	}
}

func TestOutboxDispatchDLQReplayAndSoD(t *testing.T) {
	t0 := time.Date(2026, 6, 2, 8, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()
	sap := erp.NewMockSAPServer()

	created := ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH006", "HT-01", "SHIFT-2", "E1", domain.SeverityCritical, t0), // Priority 1
		sampleAlert("BIJIH008", "SAG-01", "SHIFT-2", "E2", domain.SeverityMedium, t0),  // Priority 3
	}, t0)
	if len(created) != 2 {
		t.Fatalf("expected 2 orders, got %d", len(created))
	}
	var p1ID, p3ID string
	for _, wo := range created {
		if wo.Priority == 1 {
			p1ID = wo.ID
		} else {
			p3ID = wo.ID
		}
	}

	// Approve P1 and verify ExternalERPOrderID stays empty.
	p1, err := ob.ApproveWithRole(p1ID, "supt.budi", "shift_supervisor", "Approved for repair", t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("ApproveWithRole P1 failed: %v", err)
	}
	if p1.ExternalERPOrderID != "" {
		t.Fatalf("ApproveWithRole fabricated ExternalERPOrderID=%q", p1.ExternalERPOrderID)
	}

	// P1 Separation of Duties: same actor (case/space-insensitive) cannot MarkDelivering or DispatchToSAP.
	if _, err := ob.MarkDelivering(p1ID, "  SUPT.BUDI  ", "planner", t0.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "separation of duties violation") {
		t.Fatalf("expected SoD violation on MarkDelivering, got %v", err)
	}
	if _, err := ob.DispatchToSAP(context.Background(), p1ID, "Supt.Budi", "planner", "try self dispatch", t0.Add(2*time.Minute), sap, nil); err == nil || !strings.Contains(err.Error(), "separation of duties violation") {
		t.Fatalf("expected SoD violation on DispatchToSAP, got %v", err)
	}

	// Simulated outage causes 3 attempts with backoff and persists FAILED_DLQ (returns nil error).
	sap.SetOutage(true)
	var progress []erp.DeliveryProgress
	dlqWO, err := ob.DispatchToSAP(context.Background(), p1ID, "planner.sari", "maintenance_planner", "Dispatch during outage", t0.Add(3*time.Minute), sap, func(p erp.DeliveryProgress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatalf("DispatchToSAP during outage returned unexpected error: %v", err)
	}
	if dlqWO.Status != domain.WorkOrderDLQ {
		t.Fatalf("expected FAILED_DLQ, got %s", dlqWO.Status)
	}
	if dlqWO.DeliveryAttempts != 3 || dlqWO.LastDeliveryError == "" || dlqWO.ExternalERPOrderID != "" {
		t.Fatalf("unexpected DLQ work order state: %+v", dlqWO)
	}
	if len(progress) != 3 || progress[0].Attempt != 1 || progress[2].Attempt != 3 || progress[2].Status != domain.WorkOrderDLQ {
		t.Fatalf("unexpected progress callbacks: %+v", progress)
	}

	// ReplayDLQ on non-DLQ order fails.
	if _, err := ob.ApproveWithRole(p3ID, "supt.budi", "shift_supervisor", "OK", t0.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveWithRole P3 failed: %v", err)
	}
	if _, err := ob.ReplayDLQ(context.Background(), p3ID, "planner.sari", "planner", "not dlq", t0.Add(4*time.Minute), sap, nil); err == nil {
		t.Fatal("expected error replaying non-DLQ order")
	}

	// Restore SAP and replay DLQ successfully.
	sap.SetOutage(false)
	replayed, err := ob.ReplayDLQ(context.Background(), p1ID, "planner.sari", "maintenance_planner", "SAP back online", t0.Add(5*time.Minute), sap, nil)
	if err != nil {
		t.Fatalf("ReplayDLQ failed: %v", err)
	}
	if replayed.Status != domain.WorkOrderDispatched || replayed.ExternalERPOrderID != "SAP-PM-10000001" ||
		replayed.DeliveryAttempts != 4 || replayed.LastDeliveryError != "" || replayed.DispatchedBy != "planner.sari" ||
		replayed.DispatcherRole != "maintenance_planner" {
		t.Fatalf("unexpected replayed order: %+v", replayed)
	}

	// CloseWithRole requires non-empty note and enforces P1 SoD.
	if _, err := ob.CloseWithRole(p1ID, "mech.andi", "technician", "   ", t0.Add(10*time.Minute)); err == nil || !strings.Contains(err.Error(), "completion note is required") {
		t.Fatalf("expected completion note error, got %v", err)
	}
	if _, err := ob.CloseWithRole(p1ID, "supt.budi", "shift_supervisor", "Self close", t0.Add(10*time.Minute)); err == nil || !strings.Contains(err.Error(), "separation of duties violation") {
		t.Fatalf("expected P1 SoD error on CloseWithRole, got %v", err)
	}
	closed, err := ob.CloseWithRole(p1ID, "mech.andi", "technician", "Replaced thermostat", t0.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("CloseWithRole P1 failed: %v", err)
	}
	if closed.Status != domain.WorkOrderClosed || closed.ClosedBy != "mech.andi" {
		t.Fatalf("unexpected closed order: %+v", closed)
	}

	// Non-P1 (Priority 3) allows same actor to dispatch and close.
	if _, err := ob.DispatchToSAP(context.Background(), p3ID, "supt.budi", "shift_supervisor", "Routine", t0.Add(6*time.Minute), sap, nil); err != nil {
		t.Fatalf("P3 same-actor dispatch failed: %v", err)
	}
	if _, err := ob.CloseWithRole(p3ID, "supt.budi", "shift_supervisor", "Inspected OK", t0.Add(7*time.Minute)); err != nil {
		t.Fatalf("P3 same-actor close failed: %v", err)
	}

	// Verify audit chain integrity.
	if ok, err := erp.VerifyAuditChain(ob.AuditLog()); !ok || err != nil {
		t.Fatalf("VerifyAuditChain failed: ok=%v err=%v", ok, err)
	}
}

func TestHasOpenWorkOrder(t *testing.T) {
	existing := []domain.WorkOrder{
		{AssetID: "HT-01", DamageCode: "THERM-CL", Status: domain.WorkOrderClosed},
		{AssetID: "HT-02", DamageCode: "THERM-CL", Status: domain.WorkOrderRejected},
		{AssetID: "SAG-01", DamageCode: "MECH-BRG", Status: domain.WorkOrderDLQ},
	}
	if erp.HasOpenWorkOrder(existing, "HT-01", "THERM-CL") {
		t.Error("CLOSED work order should not count as open")
	}
	if erp.HasOpenWorkOrder(existing, "HT-02", "THERM-CL") {
		t.Error("REJECTED work order should not count as open")
	}
	if !erp.HasOpenWorkOrder(existing, "SAG-01", "MECH-BRG") {
		t.Error("FAILED_DLQ work order should count as open")
	}
	if erp.HasOpenWorkOrder(existing, "SAG-02", "MECH-BRG") {
		t.Error("different asset should not match")
	}
}

func TestSimulateTamperCheckNonDestructive(t *testing.T) {
	t0 := time.Date(2026, 6, 3, 7, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()
	ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH006", "HT-01", "SHIFT-3", "E1", domain.SeverityCritical, t0),
	}, t0)
	entries := ob.AuditLog()
	origDetail := entries[0].Detail

	res := erp.SimulateTamperCheck(entries)
	if !res.OriginalValid || !res.DetectedBroken || res.TamperedSeq != 1 || !strings.HasSuffix(res.TamperedDetail, " [TAMPERED]") || res.VerificationErr == "" {
		t.Fatalf("unexpected TamperTestResult: %+v", res)
	}
	// Original slice must remain untouched and valid.
	if entries[0].Detail != origDetail {
		t.Fatalf("SimulateTamperCheck mutated original entry detail: %q", entries[0].Detail)
	}
	if ok, err := erp.VerifyAuditChain(entries); !ok || err != nil {
		t.Fatalf("original audit chain invalid after SimulateTamperCheck: ok=%v err=%v", ok, err)
	}
}

func TestOutboxConcurrentDispatchAndNoRevertFromDispatchedOrClosed(t *testing.T) {
	t0 := time.Date(2026, 6, 4, 8, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()
	sap := erp.NewMockSAPServer()

	created := ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH006", "HT-01", "SHIFT-4", "E1", domain.SeverityCritical, t0),
		sampleAlert("BIJIH008", "SAG-01", "SHIFT-4", "E2", domain.SeverityMedium, t0),
	}, t0)
	var p1ID, p3ID string
	for _, wo := range created {
		if wo.Priority == 1 {
			p1ID = wo.ID
		} else {
			p3ID = wo.ID
		}
	}

	if _, err := ob.ApproveWithRole(p1ID, "supt.budi", "shift_supervisor", "Approved", t0.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveWithRole p1 failed: %v", err)
	}
	if _, err := ob.ApproveWithRole(p3ID, "supt.budi", "shift_supervisor", "Approved", t0.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveWithRole p3 failed: %v", err)
	}

	// 1. Concurrent second DispatchToSAP while first is in-flight must be rejected without double-counting attempts.
	sap.SetOutage(true)
	inFlight := make(chan struct{})
	var once sync.Once
	var firstWO domain.WorkOrder
	var firstErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		firstWO, firstErr = ob.DispatchToSAP(context.Background(), p1ID, "planner.sari", "planner", "first attempt", t0.Add(2*time.Minute), sap, func(p erp.DeliveryProgress) {
			if p.Attempt == 1 {
				once.Do(func() { close(inFlight) })
			}
		})
	}()

	<-inFlight
	if _, err := ob.DispatchToSAP(context.Background(), p1ID, "planner.sari", "planner", "double click", t0.Add(2*time.Minute), sap, nil); err == nil || !strings.Contains(err.Error(), "in flight") {
		t.Fatalf("expected in-flight rejection on concurrent DispatchToSAP, got %v", err)
	}
	<-done

	if firstErr != nil {
		t.Fatalf("first DispatchToSAP returned unexpected error: %v", firstErr)
	}
	if firstWO.Status != domain.WorkOrderDLQ || firstWO.DeliveryAttempts != 3 {
		t.Fatalf("expected FAILED_DLQ with exactly 3 attempts, got status=%s attempts=%d", firstWO.Status, firstWO.DeliveryAttempts)
	}

	// 2. Persisted DELIVERING order loaded into a fresh Outbox (Task 5 handoff) must still be dispatchable.
	marked, err := ob.MarkDelivering(p1ID, "planner.sari", "planner", t0.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("MarkDelivering from DLQ failed: %v", err)
	}
	if marked.Status != domain.WorkOrderDelivering {
		t.Fatalf("expected DELIVERING, got %s", marked.Status)
	}
	fresh := erp.LoadOutbox(ob.List(), ob.AuditLog())
	sap.SetOutage(false)
	dispatched, err := fresh.DispatchToSAP(context.Background(), p1ID, "planner.sari", "planner", "SAP restored", t0.Add(4*time.Minute), sap, nil)
	if err != nil {
		t.Fatalf("DispatchToSAP from persisted DELIVERING failed: %v", err)
	}
	if dispatched.Status != domain.WorkOrderDispatched || dispatched.ExternalERPOrderID == "" || dispatched.DeliveryAttempts != 4 {
		t.Fatalf("unexpected dispatched order from fresh Outbox: %+v", dispatched)
	}

	// 3. Failing DispatchToSAP against an already-DISPATCHED order must error and leave state intact.
	sap.SetOutage(true)
	if _, err := fresh.DispatchToSAP(context.Background(), p1ID, "planner.sari", "planner", "stale retry", t0.Add(5*time.Minute), sap, nil); err == nil {
		t.Fatal("expected error dispatching already-DISPATCHED order")
	}
	gotDisp, _ := fresh.Get(p1ID)
	if gotDisp.Status != domain.WorkOrderDispatched || gotDisp.ExternalERPOrderID != dispatched.ExternalERPOrderID || gotDisp.DeliveryAttempts != 4 {
		t.Fatalf("DISPATCHED order was altered by failing DispatchToSAP: %+v", gotDisp)
	}

	// 4. Close order, then confirm failing DispatchToSAP cannot revert CLOSED back to FAILED_DLQ.
	if _, err := fresh.CloseWithRole(p1ID, "mech.andi", "technician", "Fixed coolant leak", t0.Add(6*time.Minute)); err != nil {
		t.Fatalf("CloseWithRole failed: %v", err)
	}
	if _, err := fresh.DispatchToSAP(context.Background(), p1ID, "planner.sari", "planner", "stale retry after close", t0.Add(7*time.Minute), sap, nil); err == nil {
		t.Fatal("expected error dispatching already-CLOSED order")
	}
	gotClosed, _ := fresh.Get(p1ID)
	if gotClosed.Status != domain.WorkOrderClosed || gotClosed.DeliveryAttempts != 4 {
		t.Fatalf("CLOSED order was altered by failing DispatchToSAP: %+v", gotClosed)
	}

	// 5. Concurrent canceled DispatchToSAP while a healthy dispatch is retrying cannot revert it to FAILED_DLQ.
	sap.SetOutage(true)
	p3InFlight := make(chan struct{})
	var p3Once sync.Once
	p3Done := make(chan struct{})
	var p3WO domain.WorkOrder
	var p3Err error
	go func() {
		defer close(p3Done)
		p3WO, p3Err = fresh.DispatchToSAP(context.Background(), p3ID, "supt.budi", "shift_supervisor", "primary", t0.Add(8*time.Minute), sap, func(p erp.DeliveryProgress) {
			if p.Attempt == 1 {
				p3Once.Do(func() { close(p3InFlight) })
			}
		})
	}()
	<-p3InFlight
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fresh.DispatchToSAP(canceledCtx, p3ID, "supt.budi", "shift_supervisor", "canceled duplicate", t0.Add(8*time.Minute), sap, nil); err == nil || !strings.Contains(err.Error(), "in flight") {
		t.Fatalf("expected in-flight rejection for canceled concurrent DispatchToSAP, got %v", err)
	}
	sap.SetOutage(false)
	<-p3Done
	if p3Err != nil {
		t.Fatalf("primary p3 DispatchToSAP failed: %v", p3Err)
	}
	if p3WO.Status != domain.WorkOrderDispatched || p3WO.DeliveryAttempts != 2 {
		t.Fatalf("expected p3 DISPATCHED with exactly 2 attempts, got status=%s attempts=%d", p3WO.Status, p3WO.DeliveryAttempts)
	}
	if ok, err := erp.VerifyAuditChain(fresh.AuditLog()); !ok || err != nil {
		t.Fatalf("VerifyAuditChain failed: ok=%v err=%v", ok, err)
	}
}

func TestOutboxThreePhaseDeliveryPrimitives(t *testing.T) {
	t0 := time.Date(2026, 6, 5, 8, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()
	sap := erp.NewMockSAPServer()

	created := ob.SyncFromAlerts([]domain.Alert{
		sampleAlert("BIJIH006", "HT-01", "SHIFT-5", "E1", domain.SeverityCritical, t0),
	}, t0)
	woID := created[0].ID

	if _, err := ob.ApproveWithRole(woID, "k3-sup", "K3 Supervisor", "Approved", t0.Add(time.Minute)); err != nil {
		t.Fatalf("ApproveWithRole: %v", err)
	}

	// SoD enforced in Phase 1 BeginDelivery.
	if _, _, err := ob.BeginDelivery(woID, "k3-sup", "K3 Supervisor", false, t0.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "separation of duties") {
		t.Fatalf("expected SoD rejection in BeginDelivery, got %v", err)
	}

	// replay_dlq rejects APPROVED status.
	if _, _, err := ob.BeginDelivery(woID, "planner-1", "Planner", true, t0.Add(2*time.Minute)); err == nil {
		t.Fatal("expected BeginDelivery(fromDLQOnly=true) to reject APPROVED status")
	}

	// Phase 1: APPROVED -> DELIVERING.
	snap, prev, err := ob.BeginDelivery(woID, "planner-1", "Planner", false, t0.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("BeginDelivery: %v", err)
	}
	if snap.Status != domain.WorkOrderDelivering || prev != domain.WorkOrderApproved {
		t.Fatalf("unexpected BeginDelivery result: status=%s prev=%s", snap.Status, prev)
	}

	// Second BeginDelivery while DELIVERING must fail cleanly.
	if _, _, err := ob.BeginDelivery(woID, "planner-1", "Planner", false, t0.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "in flight") {
		t.Fatalf("expected in-flight rejection on second BeginDelivery, got %v", err)
	}

	// Phase 2 during outage -> 3 attempts, non-nil Err.
	sap.SetOutage(true)
	outcome := erp.DeliverToSAP(context.Background(), sap, snap, nil)
	if outcome.Err == nil || outcome.Attempts != 3 {
		t.Fatalf("expected outage outcome with 3 attempts, got %+v", outcome)
	}

	// Phase 3: DELIVERING -> FAILED_DLQ.
	dlqWO, err := ob.CompleteDelivery(woID, "planner-1", "Planner", "outage", domain.WorkOrderDelivering, outcome, t0.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("CompleteDelivery DLQ: %v", err)
	}
	if dlqWO.Status != domain.WorkOrderDLQ || dlqWO.DeliveryAttempts != 3 || dlqWO.LastDeliveryError == "" {
		t.Fatalf("unexpected DLQ order: %+v", dlqWO)
	}

	// Phase 1 for replay_dlq: FAILED_DLQ -> DELIVERING.
	snap2, prev2, err := ob.BeginDelivery(woID, "planner-1", "Planner", true, t0.Add(4*time.Minute))
	if err != nil {
		t.Fatalf("BeginDelivery replay: %v", err)
	}
	if snap2.Status != domain.WorkOrderDelivering || prev2 != domain.WorkOrderDLQ {
		t.Fatalf("unexpected replay BeginDelivery result: status=%s prev=%s", snap2.Status, prev2)
	}

	// Phase 2 after SAP restored -> DISPATCHED.
	sap.SetOutage(false)
	outcome2 := erp.DeliverToSAP(context.Background(), sap, snap2, nil)
	if outcome2.Err != nil || outcome2.Attempts != 1 || !strings.HasPrefix(outcome2.ExternalERPOrderID, "SAP-PM-") {
		t.Fatalf("unexpected restored DeliverToSAP outcome: %+v", outcome2)
	}
	dispWO, err := ob.CompleteDelivery(woID, "planner-1", "Planner", "restored", domain.WorkOrderDelivering, outcome2, t0.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("CompleteDelivery DISPATCHED: %v", err)
	}
	if dispWO.Status != domain.WorkOrderDispatched || dispWO.DeliveryAttempts != 4 || dispWO.ExternalERPOrderID != outcome2.ExternalERPOrderID {
		t.Fatalf("unexpected dispatched order: %+v", dispWO)
	}
	if ok, err := erp.VerifyAuditChain(ob.AuditLog()); !ok || err != nil {
		t.Fatalf("VerifyAuditChain failed: ok=%v err=%v", ok, err)
	}
}
