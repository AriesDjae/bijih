package ui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/gateway"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
	"github.com/AriesDjae/bijih/internal/store"
)

func setupTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}

	t1 := time.Date(2026, 4, 1, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 2, 8, 0, 0, 0, time.UTC)

	baseRun := domain.ShiftRun{
		RunID:       "run-baseline",
		ShiftID:     "SHIFT-BASE",
		Scenario:    "nominal",
		Seed:        10,
		CreatedAt:   t1,
		HealthScore: 95,
		Ingest: domain.IngestStats{
			FramesRead:     200,
			FramesAccepted: 198,
		},
		Alerts: []domain.Alert{
			{
				ID:        "ALR-B1",
				RuleID:    "BIJIH012",
				RuleTitle: "Clock Skew",
				Category:  domain.CategoryIntegrity,
				Severity:  domain.SeverityLow,
				AssetID:   "GW-01",
				Zone:      domain.ZoneConcentrator,
				ShiftID:   "SHIFT-BASE",
				Timestamp: t1,
				Message:   "Minor NTP drift",
			},
		},
		Reconciliation: &domain.MassBalanceReport{
			ShiftID:            "SHIFT-BASE",
			MeasuredAt:         t1,
			CuRecoveryBps:      8900,
			TargetRecoveryBps:  8800,
			SmelterRecoveryBps: 9750,
			ClosureErrorBps:    40,
			Balanced:           true,
		},
		AuditChainValid: true,
	}

	latestRun := domain.ShiftRun{
		RunID:       "run-latest",
		ShiftID:     "SHIFT-LATEST",
		Scenario:    "smelter_upset",
		Seed:        42,
		CreatedAt:   t2,
		HealthScore: 74,
		Ingest: domain.IngestStats{
			FramesRead:        320,
			FramesAccepted:    310,
			DuplicatesDropped: 8,
			BufferedReplayed:  16,
		},
		Alerts: []domain.Alert{
			{
				ID:                 "ALR-L1",
				RuleID:             "BIJIH001",
				RuleTitle:          "Operator Fatigue Microsleep",
				Category:           domain.CategorySafety,
				Severity:           domain.SeverityCritical,
				AssetID:            "HT-793-01",
				FunctionalLocation: "SITE-OP-HAUL-01",
				Zone:               domain.ZoneOpenPit,
				ShiftID:            "SHIFT-LATEST",
				Timestamp:          t2,
				Message:            "Microsleep detected",
				MetricName:         "fatigue_score",
				ObservedValue:      0.95,
				ThresholdValue:     0.80,
				Unit:               "score",
			},
			{
				ID:                 "ALR-L2",
				RuleID:             "BIJIH008",
				RuleTitle:          "SAG Mill Vibration",
				Category:           domain.CategoryPredictive,
				Severity:           domain.SeverityMedium,
				AssetID:            "SAG-01",
				FunctionalLocation: "SITE-CONC-SAG-01",
				Zone:               domain.ZoneConcentrator,
				ShiftID:            "SHIFT-LATEST",
				Timestamp:          t2,
				Message:            "Elevated RMS vibration",
				MetricName:         "vibration_rms_mms",
				ObservedValue:      8.2,
				ThresholdValue:     7.1,
				Unit:               "mm/s",
			},
		},
		WorkOrders: []domain.WorkOrder{
			{
				ID:                 "WO-001",
				IdempotencyKey:     "wo-key-001",
				NotificationType:   "M2",
				Priority:           1,
				Status:             domain.WorkOrderDraft,
				ShiftID:            "SHIFT-LATEST",
				AssetID:            "HT-793-01",
				FunctionalLocation: "SITE-OP-HAUL-01",
				RuleID:             "BIJIH001",
				AlertID:            "ALR-L1",
				DamageCode:         "HSE-FAT",
				Summary:            "Stand down haul truck for operator check",
				CreatedAt:          t2,
				UpdatedAt:          t2,
			},
		},
		Reconciliation: &domain.MassBalanceReport{
			ShiftID:            "SHIFT-LATEST",
			MeasuredAt:         t2,
			CuRecoveryBps:      8650,
			TargetRecoveryBps:  8800,
			SmelterRecoveryBps: 9700,
			ClosureErrorBps:    165,
			Balanced:           false,
		},
		AuditChainValid: true,
	}

	if err := st.SaveRun(baseRun); err != nil {
		t.Fatalf("SaveRun(baseRun) failed: %v", err)
	}
	if err := st.SaveRun(latestRun); err != nil {
		t.Fatalf("SaveRun(latestRun) failed: %v", err)
	}

	catalog := []domain.RuleMeta{
		{
			ID:                 "BIJIH001",
			Title:              "Operator Fatigue Microsleep",
			Category:           domain.CategorySafety,
			Severity:           domain.SeverityCritical,
			Description:        "Microsleep or severe fatigue event detected.",
			RecommendedAction:  "Stand down haul truck immediately.",
			GeneratesWorkOrder: true,
			SAPDamageCode:      "HSE-FAT",
			SAPNotifType:       "M2",
		},
		{
			ID:           "BIJIH008",
			Title:        "SAG Mill Vibration",
			Category:     domain.CategoryPredictive,
			Severity:     domain.SeverityMedium,
			SAPNotifType: "M1",
		},
	}

	onWO := func(runID, orderID, action, actor, note string) (domain.WorkOrder, error) {
		var result domain.WorkOrder
		_, err := st.UpdateRun(runID, func(run *domain.ShiftRun) error {
			for i := range run.WorkOrders {
				if run.WorkOrders[i].ID == orderID {
					wo := &run.WorkOrders[i]
					switch action {
					case "approve":
						if wo.Status != domain.WorkOrderDraft {
							return fmt.Errorf("cannot transition work order from %s to APPROVED", wo.Status)
						}
						wo.Status = domain.WorkOrderApproved
						wo.ApprovedBy = actor
						wo.DecisionNote = note
					case "dispatch":
						if wo.Status != domain.WorkOrderApproved {
							return fmt.Errorf("cannot dispatch work order in status %s", wo.Status)
						}
						wo.Status = domain.WorkOrderDispatched
						wo.ExternalERPOrderID = "SAP-PM-900001"
						wo.DecisionNote = note
					case "close":
						if wo.Status != domain.WorkOrderDispatched {
							return fmt.Errorf("cannot close work order in status %s", wo.Status)
						}
						wo.Status = domain.WorkOrderClosed
						wo.DecisionNote = note
					case "reject":
						if wo.Status != domain.WorkOrderDraft {
							return fmt.Errorf("cannot reject work order in status %s", wo.Status)
						}
						wo.Status = domain.WorkOrderRejected
						wo.DecisionNote = note
					default:
						return errors.New("invalid action")
					}
					wo.UpdatedAt = time.Now().UTC()
					result = *wo
					return nil
				}
			}
			return fmt.Errorf("work order %s not found", orderID)
		})
		return result, err
	}

	return NewServer(st, catalog, onWO), st
}

func assertSecurityHeaders(t *testing.T, resp *http.Response, path string) {
	t.Helper()
	wantHeaders := map[string]string{
		"Content-Security-Policy": cspHeaderValue,
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "no-referrer",
	}
	for k, want := range wantHeaders {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s header %s = %q, want %q", path, k, got, want)
		}
	}
}

func TestEmbeddedAssetsSecurityHygiene(t *testing.T) {
	forbidden := []string{
		"innerHTML",
		"outerHTML",
		"insertAdjacentHTML",
		"document.write",
		"http://",
		"https://",
		"style=",
		".style.",
		"cssText",
		"<script>",
		"onclick=",
		"onerror=",
		"javascript:",
		"eval(",
		"new Function",
	}

	seen := map[string]bool{}
	err := fs.WalkDir(embeddedAssets, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, readErr := fs.ReadFile(embeddedAssets, p)
		if readErr != nil {
			return readErr
		}
		if len(raw) == 0 {
			t.Errorf("embedded asset %s is empty", p)
		}
		seen[p] = true
		text := string(raw)
		for _, bad := range forbidden {
			if strings.Contains(text, bad) {
				t.Errorf("embedded asset %s contains forbidden pattern %q", p, bad)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir embedded assets failed: %v", err)
	}
	for _, reqAsset := range []string{"assets/index.html", "assets/style.css", "assets/app.js"} {
		if !seen[reqAsset] {
			t.Errorf("required embedded asset %s missing", reqAsset)
		}
	}
}

func TestUIEndpointsAndSecurityHeaders(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()

	// Verify static UI & assets + CSP headers.
	for _, tc := range []struct {
		path string
		ct   string
		sub  string
	}{
		{"/", "text/html", "Bijih — Mining &amp; Smelter Operations Console"},
		{"/assets/style.css", "text/css", "--copper"},
		{"/assets/app.js", "application/javascript", "document.createElement"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		h.ServeHTTP(rec, req)
		resp := rec.Result()
		assertSecurityHeaders(t, resp, tc.path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, resp.StatusCode)
		}
		if !strings.Contains(resp.Header.Get("Content-Type"), tc.ct) {
			t.Errorf("GET %s Content-Type = %q, want %q", tc.path, resp.Header.Get("Content-Type"), tc.ct)
		}
		if !strings.Contains(rec.Body.String(), tc.sub) {
			t.Errorf("GET %s body missing %q", tc.path, tc.sub)
		}
	}

	// Verify /favicon.ico returns 204 No Content with security headers (prevents browser 404 console error).
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	assertSecurityHeaders(t, rec.Result(), "/favicon.ico")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("GET /favicon.ico status = %d, want 204", rec.Code)
	}

	// Verify /healthz and /readyz.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assertSecurityHeaders(t, rec.Result(), "/healthz")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("/healthz unexpected: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"runs":2`) {
		t.Fatalf("/readyz unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// Verify /api/rules.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/rules", nil))
	assertSecurityHeaders(t, rec.Result(), "/api/rules")
	var rules []domain.RuleMeta
	if err := json.Unmarshal(rec.Body.Bytes(), &rules); err != nil || len(rules) != 2 {
		t.Fatalf("/api/rules decode failed: len=%d err=%v", len(rules), err)
	}

	// Verify /api/runs + CSP headers.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	assertSecurityHeaders(t, rec.Result(), "/api/runs")
	var runs []store.RunSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &runs); err != nil || len(runs) != 2 || runs[0].RunID != "run-latest" {
		t.Fatalf("/api/runs mismatch: runs=%+v err=%v", runs, err)
	}

	// Verify /api/runs/{id} (found, 404, 400).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-latest", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/runs/run-latest status = %d", rec.Code)
	}
	var gotRun domain.ShiftRun
	if err := json.Unmarshal(rec.Body.Bytes(), &gotRun); err != nil || gotRun.RunID != "run-latest" {
		t.Fatalf("GET /api/runs/run-latest decode failed: %v", err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/does-not-exist", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET unknown run status = %d, want 404", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/bad..id", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET invalid run ID status = %d, want 400", rec.Code)
	}

	// Verify /api/diff (valid, missing params 400, unknown run 404).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/diff?base=run-baseline&cand=run-latest", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/diff status = %d body=%s", rec.Code, rec.Body.String())
	}
	var diff domain.DiffReport
	if err := json.Unmarshal(rec.Body.Bytes(), &diff); err != nil || !diff.Regressed || diff.ScoreDelta != -21 {
		t.Fatalf("/api/diff mismatch: diff=%+v err=%v", diff, err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/diff?base=run-baseline", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/diff missing cand status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/diff?base=run-baseline&cand=missing-run", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/diff missing run status = %d, want 404", rec.Code)
	}

	// Verify unknown/traversal assets return 404 with security headers.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/nonexistent.js", nil))
	assertSecurityHeaders(t, rec.Result(), "/assets/nonexistent.js")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET missing asset status = %d, want 404", rec.Code)
	}

	// Verify /metrics Prometheus exposition format.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assertSecurityHeaders(t, rec.Result(), "/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d", rec.Code)
	}
	metricsBody := rec.Body.String()
	for _, want := range []string{
		"bijih_runs_total 2",
		"bijih_latest_health_score 74",
		`bijih_latest_alerts_total{severity="CRITICAL"} 1`,
		`bijih_latest_alerts_total{severity="MEDIUM"} 1`,
		"bijih_latest_cu_recovery_ratio 0.8650",
		"bijih_http_requests_total ",
	} {
		if !strings.Contains(metricsBody, want) {
			t.Errorf("/metrics missing %q\nOutput:\n%s", want, metricsBody)
		}
	}
}

func TestUIExportFormats(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()

	cases := []struct {
		format      string
		wantCT      string
		wantFileExt string
		wantSubstr  string
	}{
		{"json", "application/json", ".json", `"run_id": "run-latest"`},
		{"csv", "text/csv", "-alerts.csv", "alert_id,rule_id"},
		{"markdown", "text/markdown", ".md", "# Bijih Shift Operations Report"},
		{"sarif", "application/sarif+json", ".sarif.json", `"version": "2.1.0"`},
		{"text", "text/plain", ".txt", "BIJIH SHIFT OPERATIONS SUMMARY"},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/runs/run-latest/export?format="+tc.format, nil)
		h.ServeHTTP(rec, req)
		assertSecurityHeaders(t, rec.Result(), req.URL.String())

		if rec.Code != http.StatusOK {
			t.Fatalf("export format=%s status=%d body=%s", tc.format, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), tc.wantCT) {
			t.Errorf("export format=%s Content-Type=%q want %q", tc.format, rec.Header().Get("Content-Type"), tc.wantCT)
		}
		cd := rec.Header().Get("Content-Disposition")
		if !strings.Contains(cd, "attachment") || !strings.Contains(cd, tc.wantFileExt) {
			t.Errorf("export format=%s Content-Disposition=%q want attachment with %q", tc.format, cd, tc.wantFileExt)
		}
		if !strings.Contains(rec.Body.String(), tc.wantSubstr) {
			t.Errorf("export format=%s missing %q", tc.format, tc.wantSubstr)
		}
	}

	// Unsupported format -> 400
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-latest/export?format=xml", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported export format status = %d, want 400", rec.Code)
	}
}

func postJSON(target, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestUIWorkOrderActionsAndErrors(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()

	// 0a. Missing or non-JSON Content-Type -> 415 Unsupported Media Type
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/runs/run-latest/workorders/WO-001/action",
		strings.NewReader(`{"action":"approve","actor":"ops"}`))
	req.Header.Set("Content-Type", "text/plain")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain POST status = %d, want 415; body=%s", rec.Code, rec.Body.String())
	}

	// 0b. Cross-origin CSRF POST -> 403 Forbidden
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"approve","actor":"ops"}`)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}

	// 1. Invalid action -> 400
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"explode","actor":"ops"}`)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid action status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}

	// 2. Dispatch before approve -> 409 Conflict
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"dispatch","actor":"planner-1"}`)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dispatch before approve status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}

	// 3. Approve -> 200 OK
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"approve","actor":"planner-1","note":"Verified by pit superintendent"}`)
	h.ServeHTTP(rec, req)
	assertSecurityHeaders(t, rec.Result(), req.URL.Path)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var approved domain.WorkOrder
	if err := json.Unmarshal(rec.Body.Bytes(), &approved); err != nil {
		t.Fatalf("decode approved WO: %v", err)
	}
	if approved.Status != domain.WorkOrderApproved || approved.ApprovedBy != "planner-1" {
		t.Fatalf("unexpected approved WO: %+v", approved)
	}

	// 4. Dispatch after approve -> 200 OK
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"dispatch","actor":"planner-1","note":"Sent to SAP PM"}`)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dispatch status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var dispatched domain.WorkOrder
	if err := json.Unmarshal(rec.Body.Bytes(), &dispatched); err != nil {
		t.Fatalf("decode dispatched WO: %v", err)
	}
	if dispatched.Status != domain.WorkOrderDispatched || dispatched.ExternalERPOrderID != "SAP-PM-900001" {
		t.Fatalf("unexpected dispatched WO: %+v", dispatched)
	}

	// 5. Close after dispatch -> 200 OK
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"close","actor":"planner-1","note":"Completed in shift"}`)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("close status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// 6. Reject after close -> 409 Conflict
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-001/action", `{"action":"reject","actor":"planner-1"}`)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reject after close status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}

	// 7. Unknown work order -> 404 Not Found
	rec = httptest.NewRecorder()
	req = postJSON("/api/runs/run-latest/workorders/WO-999/action", `{"action":"approve","actor":"planner-1"}`)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown work order status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}

	// 8. Oversized body (> 64 KiB) -> 413 Request Entity Too Large
	oversized := `{"action":"approve","actor":"ops","note":"` + strings.Repeat("A", 70*1024) + `"}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/runs/run-latest/workorders/WO-001/action",
		bytes.NewBufferString(oversized))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413; body=%s", rec.Code, rec.Body.String())
	}

	// 9. Full HTTP roundtrip via httptest.NewServer
	ts := httptest.NewServer(h)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("httptest.NewServer GET /healthz failed: %v", err)
	}
	defer resp.Body.Close()
	assertSecurityHeaders(t, resp, "/healthz")
	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), `"status":"ok"`) {
		t.Fatalf("live server /healthz unexpected: %d %s", resp.StatusCode, string(bodyBytes))
	}
}

func setupV2TestServer(t *testing.T) (*Server, *store.Store, *gateway.Gateway, *erp.MockSAPServer) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	sap := erp.NewMockSAPServer()
	gw, err := gateway.New(dir, st, sap, nil)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	t.Cleanup(func() { _ = gw.Close() })

	t0 := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	ob := erp.NewOutbox()
	alert := domain.Alert{
		ID:                 "ALR-P1",
		RuleID:             "BIJIH001",
		RuleTitle:          "Operator Fatigue Microsleep",
		Category:           domain.CategorySafety,
		Severity:           domain.SeverityCritical,
		AssetID:            "HT-793-01",
		FunctionalLocation: "SITE-PIT-HT793-01",
		Zone:               domain.ZoneOpenPit,
		ShiftID:            "SHIFT-V2",
		Timestamp:          t0,
		Message:            "=HYPERLINK(\"http://evil\") Microsleep detected",
		RecommendedAction:  "Stand down haul truck",
	}
	ob.SyncFromAlerts([]domain.Alert{alert}, t0)
	audit := ob.AuditLog()
	valid, _ := erp.VerifyAuditChain(audit)

	vib1, vib2 := 2.4, 7.8
	cool1, cool2 := 88.0, 110.5
	run := domain.ShiftRun{
		RunID:       "run-v2",
		ShiftID:     "SHIFT-V2",
		Scenario:    "fault_shift",
		Seed:        42,
		CreatedAt:   t0,
		HealthScore: 62,
		Assets: []domain.AssetHealthSummary{
			{
				Asset: domain.Asset{
					ID:                 "HT-793-01",
					Name:               "Haul Truck 793-01",
					Kind:               domain.AssetHaulTruck,
					Zone:               domain.ZoneOpenPit,
					FunctionalLocation: "SITE-PIT-HT793-01",
				},
				FramesSeen:       2,
				LastSeen:         t0.Add(time.Minute),
				Status:           "CRITICAL",
				HealthScore:      62,
				AlertCount:       1,
				CriticalAlerts:   1,
				PeakCoolantTempC: &cool2,
			},
		},
		Alerts:     []domain.Alert{alert},
		WorkOrders: ob.List(),
		Reconciliation: &domain.MassBalanceReport{
			ShiftID:            "SHIFT-V2",
			MeasuredAt:         t0,
			CuRecoveryBps:      8550,
			TargetRecoveryBps:  8800,
			SmelterRecoveryBps: 9650,
			ClosureErrorBps:    190,
			Balanced:           true,
		},
		TelemetrySeries: map[string][]domain.TelemetryPoint{
			"HT-793-01": {
				{Timestamp: t0, CoolantTempC: &cool1, VibrationMmS: &vib1},
				{Timestamp: t0.Add(time.Minute), CoolantTempC: &cool2, VibrationMmS: &vib2},
			},
		},
		AuditLog:        audit,
		AuditChainValid: valid,
	}
	v := domain.BuildShiftVerdict(run)
	run.Verdict = &v
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("SaveRun(run-v2): %v", err)
	}

	onWOV2 := func(ctx context.Context, runID, orderID, action, actor, role, note string, onProgress func(erp.DeliveryProgress)) (domain.WorkOrder, error) {
		var out domain.WorkOrder
		_, err := st.UpdateRun(runID, func(r *domain.ShiftRun) error {
			ob := erp.LoadOutbox(r.WorkOrders, r.AuditLog)
			var (
				wo  domain.WorkOrder
				err error
			)
			now := time.Now().UTC()
			switch action {
			case "approve":
				wo, err = ob.ApproveWithRole(orderID, actor, role, note, now)
			case "dispatch":
				wo, err = ob.DispatchToSAP(ctx, orderID, actor, role, note, now, sap, onProgress)
			case "replay_dlq":
				wo, err = ob.ReplayDLQ(ctx, orderID, actor, role, note, now, sap, onProgress)
			case "close":
				wo, err = ob.CloseWithRole(orderID, actor, role, note, now)
			case "reject":
				wo, err = ob.RejectWithRole(orderID, actor, role, note, now)
			default:
				return fmt.Errorf("invalid action %q", action)
			}
			if err != nil {
				return err
			}
			out = wo
			r.WorkOrders = ob.List()
			r.AuditLog = ob.AuditLog()
			ok, vErr := erp.VerifyAuditChain(r.AuditLog)
			r.AuditChainValid = vErr == nil && ok
			return nil
		})
		return out, err
	}

	onSim := func(scenario, runID string, seed int64, tornWAL bool) (domain.ShiftRun, error) {
		if scenario == "" {
			scenario = string(sim.ScenarioNominal)
		}
		if scenario != string(sim.ScenarioNominal) && scenario != string(sim.ScenarioFaultShift) {
			return domain.ShiftRun{}, fmt.Errorf("unknown scenario %q", scenario)
		}
		if runID == "" {
			runID = fmt.Sprintf("sim-%s-%d", strings.ReplaceAll(scenario, "_", "-"), seed)
		}
		sr := domain.ShiftRun{
			RunID:           runID,
			ShiftID:         "SHIFT-SIM",
			Scenario:        scenario,
			Seed:            seed,
			CreatedAt:       time.Now().UTC(),
			HealthScore:     88,
			AuditChainValid: true,
		}
		if err := st.SaveRun(sr); err != nil {
			return domain.ShiftRun{}, err
		}
		return sr, nil
	}

	onUpload := func(format string, body []byte, filename string) (domain.ShiftRun, error) {
		var (
			frames []domain.TelemetryFrame
			err    error
		)
		switch format {
		case "csv":
			frames, err = spool.ParseCSV(bytes.NewReader(body))
		case "ndjson":
			frames, err = spool.ReadNDJSON(bytes.NewReader(body))
		default:
			return domain.ShiftRun{}, fmt.Errorf("invalid upload format %q", format)
		}
		if err != nil {
			return domain.ShiftRun{}, err
		}
		sr := domain.ShiftRun{
			RunID:           "upload-" + format,
			ShiftID:         frames[0].ShiftID,
			Scenario:        "upload_" + format,
			CreatedAt:       time.Now().UTC(),
			HealthScore:     91,
			Ingest:          domain.IngestStats{FramesRead: len(frames), FramesAccepted: len(frames)},
			AuditChainValid: true,
		}
		if err := st.SaveRun(sr); err != nil {
			return domain.ShiftRun{}, err
		}
		return sr, nil
	}

	srv := NewServerWithDeps(ServerDeps{
		Store:         st,
		Catalog:       nil,
		Gateway:       gw,
		SAP:           sap,
		OnWorkOrderV2: onWOV2,
		OnSimulate:    onSim,
		OnUpload:      onUpload,
	})
	t.Cleanup(func() { srv.Wait() })
	return srv, st, gw, sap
}

func TestV2LiveAuditVerifyTamperHandoverAndWorkOrderExports(t *testing.T) {
	srv, st, _, _ := setupV2TestServer(t)
	h := srv.Handler()

	// 1. Handover export
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-v2/export?format=handover", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("handover export status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/markdown") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "-handover.md") ||
		!strings.Contains(rec.Body.String(), "Shift Handover Brief") {
		t.Fatalf("unexpected handover response: ct=%q cd=%q", rec.Header().Get("Content-Type"), rec.Header().Get("Content-Disposition"))
	}

	// 2. Work order exports (odata, csv with formula neutralization, json, bad format)
	for _, tc := range []struct {
		format string
		wantCT string
		want   string
	}{
		{"odata", "application/json", `"results"`},
		{"csv", "text/csv", "'=HYPERLINK"},
		{"json", "application/json", `"notification_type": "M2"`},
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-v2/workorders/export?format="+tc.format, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("workorders export %s status=%d body=%s", tc.format, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), tc.wantCT) {
			t.Errorf("workorders export %s ct=%q want %q", tc.format, rec.Header().Get("Content-Type"), tc.wantCT)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("workorders export %s missing %q\n%s", tc.format, tc.want, rec.Body.String())
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-v2/workorders/export?format=xml", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid workorders export format status=%d want 400", rec.Code)
	}

	// 3. Audit verify + non-destructive tamper-test
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-v2/audit/verify", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit verify status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ver struct {
		RunID   string `json:"run_id"`
		Valid   bool   `json:"valid"`
		Entries int    `json:"entries"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ver); err != nil || !ver.Valid || ver.Entries != 1 {
		t.Fatalf("unexpected audit verify: %+v err=%v", ver, err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/runs/run-v2/audit/tamper-test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("tamper-test status=%d body=%s", rec.Code, rec.Body.String())
	}
	var tamper erp.TamperTestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &tamper); err != nil || !tamper.OriginalValid || !tamper.DetectedBroken {
		t.Fatalf("unexpected tamper-test result: %+v err=%v", tamper, err)
	}
	// Stored run must remain untampered.
	afterRun, err := st.GetRun("run-v2")
	if err != nil {
		t.Fatalf("GetRun after tamper-test: %v", err)
	}
	if ok, _ := erp.VerifyAuditChain(afterRun.AuditLog); !ok {
		t.Fatalf("tamper-test mutated stored run audit log")
	}

	// 4. GET /api/runs/{id} live-verifies audit chain even if stored boolean lies!
	if _, err := st.UpdateRun("run-v2", func(r *domain.ShiftRun) error {
		r.AuditLog[0].Detail += " sneaky-edit"
		r.AuditChainValid = true
		return nil
	}); err != nil {
		t.Fatalf("tamper stored run: %v", err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/run-v2", nil))
	var got domain.ShiftRun
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode run-v2: %v", err)
	}
	if got.AuditChainValid {
		t.Fatalf("expected GET /api/runs/run-v2 to return live-verified audit_chain_valid=false")
	}
}

func TestV2WorkOrderSoDAsyncDLQReplayAndMockSAPMount(t *testing.T) {
	srv, st, gw, sap := setupV2TestServer(t)
	h := srv.Handler()

	run, err := st.GetRun("run-v2")
	if err != nil || len(run.WorkOrders) == 0 {
		t.Fatalf("expected work order in run-v2: %v", err)
	}
	woID := run.WorkOrders[0].ID

	// Mount check for Mock SAP OData CSRF fetch
	rec := httptest.NewRecorder()
	sapReq := httptest.NewRequest(http.MethodGet, erp.MockSAPPath, nil)
	sapReq.Header.Set("X-CSRF-Token", "Fetch")
	h.ServeHTTP(rec, sapReq)
	if rec.Code != http.StatusOK || rec.Header().Get("X-CSRF-Token") == "" {
		t.Fatalf("mock SAP mount CSRF failed: code=%d token=%q body=%s", rec.Code, rec.Header().Get("X-CSRF-Token"), rec.Body.String())
	}

	// Subscribe to live events to verify sap_retry / sap_dlq / sap_delivered emission.
	evCh, unsub := gw.Subscribe()
	defer unsub()

	// Approve P1 work order with role.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/action",
		`{"action":"approve","actor":"k3-sup","role":"K3 Supervisor","note":"Approved after radio check"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Same-actor P1 dispatch -> 409 Conflict (sync and async pre-check!)
	for _, body := range []string{
		`{"action":"dispatch","actor":"k3-sup","role":"K3 Supervisor","async":false}`,
		`{"action":"dispatch","actor":"k3-sup","role":"K3 Supervisor","async":true}`,
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/action", body))
		if rec.Code != http.StatusConflict {
			t.Fatalf("SoD violation (%s) status=%d want 409 body=%s", body, rec.Code, rec.Body.String())
		}
	}

	// Async dispatch during SAP outage -> 202 Accepted with DELIVERING, completes to FAILED_DLQ.
	sap.SetOutage(true)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/action",
		`{"action":"dispatch","actor":"maint-planner","role":"Maintenance Planner","note":"send async","async":true}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async dispatch status=%d want 202 body=%s", rec.Code, rec.Body.String())
	}
	var accepted domain.WorkOrder
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil || accepted.Status != domain.WorkOrderDelivering {
		t.Fatalf("expected DELIVERING 202 payload, got %+v err=%v", accepted, err)
	}

	// Wait for tracked background goroutine to finish and persist FAILED_DLQ.
	srv.Wait()
	r, _ := st.GetRun("run-v2")
	if r.WorkOrders[0].Status != domain.WorkOrderDLQ {
		t.Fatalf("expected background DLQ status, got %s", r.WorkOrders[0].Status)
	}

	// Verify sap_retry and sap_dlq events emitted on gateway.
	seenRetry, seenDLQ := false, false
	drainDeadline := time.After(500 * time.Millisecond)
drain:
	for !(seenRetry && seenDLQ) {
		select {
		case ev := <-evCh:
			if ev.Type == "sap_retry" {
				seenRetry = true
			}
			if ev.Type == "sap_dlq" {
				seenDLQ = true
			}
		case <-drainDeadline:
			break drain
		}
	}
	if !seenRetry || !seenDLQ {
		t.Fatalf("expected sap_retry and sap_dlq events, got retry=%v dlq=%v", seenRetry, seenDLQ)
	}

	// Restore SAP and test sync replay-dlq -> 200 OK DISPATCHED.
	sap.SetOutage(false)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/replay-dlq",
		`{"actor":"maint-planner","role":"Maintenance Planner","note":"replay after restore","async":false}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("replay-dlq status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}
	var replayed domain.WorkOrder
	if err := json.Unmarshal(rec.Body.Bytes(), &replayed); err != nil || replayed.Status != domain.WorkOrderDispatched || !strings.HasPrefix(replayed.ExternalERPOrderID, "SAP-PM-") {
		t.Fatalf("unexpected replayed WO: %+v err=%v", replayed, err)
	}

	// Close without note -> 400 Bad Request
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/action",
		`{"action":"close","actor":"maint-planner","role":"Maintenance Planner","note":""}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("close without note status=%d want 400 body=%s", rec.Code, rec.Body.String())
	}

	// Replay DLQ on DISPATCHED -> 409 Conflict
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/replay-dlq",
		`{"actor":"maint-planner","role":"Maintenance Planner","async":true}`))
	if rec.Code != http.StatusConflict {
		t.Fatalf("replay-dlq on DISPATCHED status=%d want 409 body=%s", rec.Code, rec.Body.String())
	}
}

func TestV2SimulateUploadTemplatesDeleteWhatIfAndCSRF(t *testing.T) {
	srv, _, gw, _ := setupV2TestServer(t)
	h := srv.Handler()

	// CSRF check across new mutating routes.
	for _, tc := range []struct {
		method string
		path   string
		ct     string
		body   string
	}{
		{http.MethodPost, "/api/runs/simulate", "application/json", `{"scenario":"nominal"}`},
		{http.MethodPost, "/api/runs/upload?format=csv", "text/csv", "asset_id,timestamp\n"},
		{http.MethodDelete, "/api/runs/run-v2", "", ""},
		{http.MethodPost, "/api/reconcile/whatif", "application/json", `{}`},
		{http.MethodPost, "/api/v1/ingest", "application/json", `[]`},
		{http.MethodPost, "/api/live/chaos", "application/json", `{"action":"lte_cut","enabled":true}`},
		{http.MethodPost, "/api/live/sim", "application/json", `{"action":"stop"}`},
		{http.MethodPost, "/api/runs/run-v2/audit/tamper-test", "application/json", `{}`},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.ct != "" {
			req.Header.Set("Content-Type", tc.ct)
		}
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://evil.example")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("CSRF %s %s status=%d want 403", tc.method, tc.path, rec.Code)
		}
	}

	// Templates
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/templates/csv", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "bijih-sample-telemetry.csv") {
		t.Fatalf("csv template failed: code=%d ct=%q cd=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Content-Disposition"))
	}
	csvTemplate := rec.Body.Bytes()

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/templates/ndjson", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("ndjson template failed: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/templates/xml", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad template format status=%d want 400", rec.Code)
	}

	// Simulate
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/simulate", `{"scenario":"nominal","seed":7,"run_id":"sim-test-7"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("simulate status=%d want 201 body=%s", rec.Code, rec.Body.String())
	}

	// Upload bypasses LTECut!
	gw.SetLTECut(true)
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/runs/upload?format=csv&filename=sample.csv", bytes.NewReader(csvTemplate))
	req.Header.Set("Content-Type", "text/csv")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload while LTECut status=%d want 201 body=%s", rec.Code, rec.Body.String())
	}
	if gw.State().EdgeBuffered != 0 {
		t.Fatalf("upload should bypass gateway LTE buffer, got EdgeBuffered=%d", gw.State().EdgeBuffered)
	}
	gw.SetLTECut(false)

	// Upload 415 on unsupported content type & 413 > 4 MiB
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/runs/upload?format=csv", strings.NewReader("a,b"))
	req.Header.Set("Content-Type", "application/octet-stream")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("upload bad ct status=%d want 415", rec.Code)
	}
	big := bytes.Repeat([]byte("A"), (4<<20)+64)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/runs/upload?format=csv", bytes.NewReader(big))
	req.Header.Set("Content-Type", "text/csv")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("upload >4MiB status=%d want 413", rec.Code)
	}

	// Delete run
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/runs/sim-test-7", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":"sim-test-7"`) {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/sim-test-7", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted run status=%d want 404", rec.Code)
	}

	// What-If (unsaved and saved)
	mb := sim.GenerateShift(42, sim.ScenarioFaultShift, 10).MassBalance
	wiPayload, _ := json.Marshal(map[string]any{
		"input":              mb,
		"save":               true,
		"cu_price_usd_per_t": 10000,
		"au_price_usd_per_g": 90,
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/reconcile/whatif", string(wiPayload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("whatif status=%d body=%s", rec.Code, rec.Body.String())
	}
	var wiResp struct {
		Report             domain.MassBalanceReport `json:"report"`
		Verdict            domain.ShiftVerdict      `json:"verdict"`
		EstimatedImpactUSD int64                    `json:"estimated_impact_usd"`
		SavedRunID         string                   `json:"saved_run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &wiResp); err != nil {
		t.Fatalf("decode whatif: %v", err)
	}
	if !strings.HasPrefix(wiResp.SavedRunID, "whatif-") {
		t.Fatalf("expected saved_run_id with whatif- prefix, got %q", wiResp.SavedRunID)
	}
	if wiResp.EstimatedImpactUSD <= 0 {
		t.Fatalf("expected positive USD impact for imbalanced fault_shift, got %d", wiResp.EstimatedImpactUSD)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/runs/"+wiResp.SavedRunID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET saved whatif run status=%d want 200", rec.Code)
	}
}

func TestV2LiveGatewayChaosSimAndDualSSE(t *testing.T) {
	srv, _, _, _ := setupV2TestServer(t)

	// Start real HTTP server with short WriteTimeout (250ms) to prove SSE clears write deadlines!
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.Config.WriteTimeout = 250 * time.Millisecond
	ts.Start()
	defer ts.Close()

	// 1. Ingest JSON array
	frames := sim.GenerateShift(42, sim.ScenarioNominal, 2).Frames[:2]
	arrBody, _ := json.Marshal(frames)
	resp, err := http.Post(ts.URL+"/api/v1/ingest", "application/json", bytes.NewReader(arrBody))
	if err != nil {
		t.Fatalf("POST /api/v1/ingest array: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest array status=%d want 202", resp.StatusCode)
	}

	// 2. Ingest NDJSON
	var ndBuf bytes.Buffer
	_ = spool.WriteNDJSON(&ndBuf, sim.GenerateShift(42, sim.ScenarioNominal, 2).Frames[2:4])
	resp, err = http.Post(ts.URL+"/api/v1/ingest", "application/x-ndjson", &ndBuf)
	if err != nil {
		t.Fatalf("POST /api/v1/ingest ndjson: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest ndjson status=%d want 202", resp.StatusCode)
	}

	// 3. Chaos endpoints
	for _, body := range []string{
		`{"action":"lte_cut","enabled":true}`,
		`{"action":"send_burst","scenario":"fault_shift","seed":42}`,
		`{"action":"flush_edge"}`,
		`{"action":"sap_outage","enabled":true}`,
		`{"action":"sap_outage","enabled":false}`,
		`{"action":"inject_torn_wal"}`,
	} {
		resp, err = http.Post(ts.URL+"/api/live/chaos", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("chaos %s failed: %v", body, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chaos %s status=%d body=%s", body, resp.StatusCode, string(raw))
		}
		if strings.Contains(body, "inject_torn_wal") && !strings.Contains(string(raw), `"torn_wal"`) {
			t.Fatalf("inject_torn_wal missing torn_wal field: %s", string(raw))
		}
	}

	// 4. Live sim start / inject_fault / stop
	for _, body := range []string{
		`{"action":"start","scenario":"nominal","interval_ms":60}`,
		`{"action":"inject_fault","fault":"so2_breach"}`,
		`{"action":"stop"}`,
	} {
		resp, err = http.Post(ts.URL+"/api/live/sim", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("sim %s failed: %v", body, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("sim %s status=%d", body, resp.StatusCode)
		}
	}

	// 5. GET /api/live/stream survives past 250ms WriteTimeout!
	liveCtx, liveCancel := context.WithCancel(context.Background())
	defer liveCancel()
	liveReq, _ := http.NewRequestWithContext(liveCtx, http.MethodGet, ts.URL+"/api/live/stream", nil)
	liveResp, err := http.DefaultClient.Do(liveReq)
	if err != nil {
		t.Fatalf("GET /api/live/stream: %v", err)
	}
	defer liveResp.Body.Close()
	if !strings.Contains(liveResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("live/stream ct=%q", liveResp.Header.Get("Content-Type"))
	}
	liveScan := bufio.NewScanner(liveResp.Body)
	gotState := false
	for liveScan.Scan() {
		if strings.HasPrefix(liveScan.Text(), "event: state") {
			gotState = true
			break
		}
	}
	if !gotState {
		t.Fatalf("expected initial event: state from /api/live/stream")
	}
	time.Sleep(350 * time.Millisecond) // > 250ms WriteTimeout
	postResp, err := http.Post(ts.URL+"/api/live/chaos", "application/json", strings.NewReader(`{"action":"lte_cut","enabled":false}`))
	if err != nil {
		t.Fatalf("post chaos during SSE: %v", err)
	}
	_ = postResp.Body.Close()
	gotChaos := false
	for liveScan.Scan() {
		if strings.HasPrefix(liveScan.Text(), "event: chaos_state") {
			gotChaos = true
			break
		}
	}
	liveCancel()
	if !gotChaos {
		t.Fatalf("expected event: chaos_state after WriteTimeout on /api/live/stream")
	}

	// 6. GET /api/runs/{id}/stream?speed=fast emits meta, tick, done cleanly.
	repCtx, repCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer repCancel()
	repReq, _ := http.NewRequestWithContext(repCtx, http.MethodGet, ts.URL+"/api/runs/run-v2/stream?speed=fast", nil)
	repResp, err := http.DefaultClient.Do(repReq)
	if err != nil {
		t.Fatalf("GET /api/runs/run-v2/stream: %v", err)
	}
	defer repResp.Body.Close()
	var seenMeta, seenTick, seenDone bool
	repScan := bufio.NewScanner(repResp.Body)
	for repScan.Scan() {
		line := repScan.Text()
		switch line {
		case "event: meta":
			seenMeta = true
		case "event: tick":
			seenTick = true
		case "event: done":
			seenDone = true
		}
	}
	if !seenMeta || !seenTick || !seenDone {
		t.Fatalf("replay stream missing events: meta=%v tick=%v done=%v err=%v", seenMeta, seenTick, seenDone, repScan.Err())
	}
}

func TestV2CachedPrometheusMetricsNoDiskReads(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	run := domain.ShiftRun{
		RunID:       "cached-run-1",
		ShiftID:     "SHIFT-CACHE",
		Scenario:    "nominal",
		CreatedAt:   time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC),
		HealthScore: 91,
		Reconciliation: &domain.MassBalanceReport{
			CuRecoveryBps: 8825,
		},
		AuditChainValid: true,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}
	sap := erp.NewMockSAPServer()
	gw, err := gateway.New(dir, st, sap, nil)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	defer gw.Close()

	srv := NewServerWithDeps(ServerDeps{
		Store:   st,
		Gateway: gw,
		SAP:     sap,
	})
	h := srv.Handler()

	// Remove run file behind the server's back: /metrics MUST serve cached values without disk I/O!
	if err := os.Remove(filepath.Join(dir, "runs", "cached-run-1.json")); err != nil {
		t.Fatalf("remove run file: %v", err)
	}

	// Hit /healthz once so histogram count/sum are populated.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status=%d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"bijih_runs_total 1",
		"bijih_latest_health_score 91",
		"bijih_latest_cu_recovery_ratio 0.8825",
		"bijih_http_request_duration_seconds_bucket{le=\"0.005\"}",
		"bijih_http_request_duration_seconds_bucket{le=\"+Inf\"}",
		"bijih_http_request_duration_seconds_sum ",
		"bijih_http_request_duration_seconds_count ",
		"bijih_gateway_wal_bytes ",
		"bijih_gateway_edge_buffered_frames ",
		"bijih_gateway_duplicates_dropped_total ",
		"bijih_sap_outbox_delivered_total ",
		"bijih_sap_outbox_retried_total ",
		"bijih_sap_outbox_dlq_total ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics missing %q\n%s", want, body)
		}
	}
}

func TestV2RunStreamIncludesWorkOrdersByAlertIDNotWallClock(t *testing.T) {
	srv, st, _, _ := setupV2TestServer(t)

	tick0 := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	tick1 := time.Date(2026, 12, 31, 0, 5, 0, 0, time.UTC)
	tick2 := time.Date(2026, 12, 31, 0, 10, 0, 0, time.UTC)
	wallClockCreatedAt := time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC)

	c0, c1, c2 := 86.0, 112.5, 92.0
	run := domain.ShiftRun{
		RunID:       "run-replay-clock",
		ShiftID:     "SHIFT-REPLAY",
		Scenario:    "fault_shift",
		CreatedAt:   wallClockCreatedAt,
		HealthScore: 82,
		Alerts: []domain.Alert{
			{
				ID:        "ALT-MID-05",
				RuleID:    "BIJIH006",
				RuleTitle: "Coolant Runaway",
				Severity:  domain.SeverityCritical,
				AssetID:   "HT-793-01",
				Zone:      domain.ZoneOpenPit,
				ShiftID:   "SHIFT-REPLAY",
				Timestamp: tick1,
				Message:   "Coolant spike at 00:05Z",
			},
		},
		WorkOrders: []domain.WorkOrder{
			{
				ID:               "WO-MID-05",
				IdempotencyKey:   "IDEM-MID-05",
				NotificationType: "M2",
				Priority:         1,
				Status:           domain.WorkOrderDraft,
				ShiftID:          "SHIFT-REPLAY",
				AssetID:          "HT-793-01",
				RuleID:           "BIJIH006",
				AlertID:          "ALT-MID-05",
				Summary:          "Inspect radiator",
				CreatedAt:        wallClockCreatedAt, // deliberately far in the future vs simulated ticks
				UpdatedAt:        wallClockCreatedAt,
			},
		},
		TelemetrySeries: map[string][]domain.TelemetryPoint{
			"HT-793-01": {
				{Timestamp: tick0, CoolantTempC: &c0},
				{Timestamp: tick1, CoolantTempC: &c1},
				{Timestamp: tick2, CoolantTempC: &c2},
			},
		},
		AuditChainValid: true,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/runs/run-replay-clock/stream?speed=fast")
	if err != nil {
		t.Fatalf("GET replay stream: %v", err)
	}
	defer resp.Body.Close()

	type tickPayload struct {
		Tick       int                `json:"tick"`
		Alerts     []domain.Alert     `json:"alerts"`
		WorkOrders []domain.WorkOrder `json:"work_orders"`
	}
	var ticks []tickPayload
	scan := bufio.NewScanner(resp.Body)
	var curEvent string
	for scan.Scan() {
		line := scan.Text()
		if strings.HasPrefix(line, "event: ") {
			curEvent = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") && curEvent == "tick" {
			var tp tickPayload
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &tp); err != nil {
				t.Fatalf("decode tick payload: %v", err)
			}
			ticks = append(ticks, tp)
		}
	}
	if len(ticks) != 3 {
		t.Fatalf("expected 3 replay ticks, got %d", len(ticks))
	}
	if len(ticks[0].Alerts) != 0 || len(ticks[0].WorkOrders) != 0 {
		t.Fatalf("tick 1 (00:00Z) should have 0 alerts and 0 work orders, got alerts=%d wos=%d", len(ticks[0].Alerts), len(ticks[0].WorkOrders))
	}
	if len(ticks[1].Alerts) != 1 || len(ticks[1].WorkOrders) != 1 || ticks[1].WorkOrders[0].ID != "WO-MID-05" {
		t.Fatalf("tick 2 (00:05Z, non-final) must include WO-MID-05 by AlertID despite wall-clock CreatedAt; got alerts=%d wos=%+v", len(ticks[1].Alerts), ticks[1].WorkOrders)
	}
	if len(ticks[2].WorkOrders) != 1 {
		t.Fatalf("tick 3 (00:10Z) expected 1 work order, got %d", len(ticks[2].WorkOrders))
	}
}

func TestV2PrometheusHistogramSkipsSSEStreams(t *testing.T) {
	srv, _, _, _ := setupV2TestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	beforeCount := srv.histCount.Load()

	// 1. /api/live/stream must NOT increment HTTP duration histogram count.
	liveCtx, liveCancel := context.WithCancel(context.Background())
	liveReq, _ := http.NewRequestWithContext(liveCtx, http.MethodGet, ts.URL+"/api/live/stream", nil)
	liveResp, err := http.DefaultClient.Do(liveReq)
	if err != nil {
		t.Fatalf("GET /api/live/stream: %v", err)
	}
	liveScan := bufio.NewScanner(liveResp.Body)
	for liveScan.Scan() {
		if strings.HasPrefix(liveScan.Text(), "event: state") {
			break
		}
	}
	liveCancel()
	_ = liveResp.Body.Close()

	// 2. /api/runs/{id}/stream must NOT increment HTTP duration histogram count.
	repResp, err := http.Get(ts.URL + "/api/runs/run-v2/stream?speed=fast")
	if err != nil {
		t.Fatalf("GET /api/runs/run-v2/stream: %v", err)
	}
	_, _ = io.Copy(io.Discard, repResp.Body)
	_ = repResp.Body.Close()

	// Wait briefly for server handler goroutines to exit after client closes live stream.
	time.Sleep(30 * time.Millisecond)
	if got := srv.histCount.Load(); got != beforeCount {
		t.Fatalf("SSE streams poisoned HTTP duration histogram: count=%d want %d", got, beforeCount)
	}

	// 3. Normal REST endpoint (/api/runs) MUST increment histogram count.
	runsResp, err := http.Get(ts.URL + "/api/runs")
	if err != nil {
		t.Fatalf("GET /api/runs: %v", err)
	}
	_, _ = io.Copy(io.Discard, runsResp.Body)
	_ = runsResp.Body.Close()

	if got := srv.histCount.Load(); got != beforeCount+1 {
		t.Fatalf("expected /api/runs to increment histogram count to %d, got %d", beforeCount+1, got)
	}

	// Confirm /metrics reports the exact histogram count (prior to /metrics itself completing).
	metResp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	metBody, _ := io.ReadAll(metResp.Body)
	_ = metResp.Body.Close()
	wantLine := fmt.Sprintf("bijih_http_request_duration_seconds_count %d", beforeCount+1)
	if !strings.Contains(string(metBody), wantLine) {
		t.Fatalf("/metrics missing %q\n%s", wantLine, string(metBody))
	}
}

func TestV2ServerShutdownDrainsAsyncSAPWorkers(t *testing.T) {
	srv, st, _, sap := setupV2TestServer(t)
	h := srv.Handler()

	run, err := st.GetRun("run-v2")
	if err != nil || len(run.WorkOrders) == 0 {
		t.Fatalf("expected work order in run-v2: %v", err)
	}
	woID := run.WorkOrders[0].ID

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/action",
		`{"action":"approve","actor":"k3-sup","role":"K3 Supervisor","note":"Approved"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", rec.Code, rec.Body.String())
	}

	sap.SetOutage(true)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/action",
		`{"action":"dispatch","actor":"maint-planner","role":"Planner","async":true}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async dispatch status=%d want 202 body=%s", rec.Code, rec.Body.String())
	}

	// Shutdown must cancel backoff sleep and drain the tracked async worker promptly.
	start := time.Now()
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("srv.Shutdown failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1*time.Second {
		t.Fatalf("srv.Shutdown took too long (%v); expected prompt context cancellation of SAP backoff", elapsed)
	}

	// Order must be cleanly finalized to FAILED_DLQ (never stranded in DELIVERING).
	after, err := st.GetRun("run-v2")
	if err != nil {
		t.Fatalf("GetRun after Shutdown: %v", err)
	}
	if after.WorkOrders[0].Status != domain.WorkOrderDLQ {
		t.Fatalf("expected work order finalized to FAILED_DLQ after canceled shutdown, got %s", after.WorkOrders[0].Status)
	}

	// Subsequent async dispatch after Shutdown must return 503 Service Unavailable.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, postJSON("/api/runs/run-v2/workorders/"+woID+"/replay-dlq",
		`{"actor":"maint-planner","role":"Planner","async":true}`))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("async replay after Shutdown status=%d want 503 body=%s", rec.Code, rec.Body.String())
	}
}
