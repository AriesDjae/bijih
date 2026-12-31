package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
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
		{"/", "text/html", "BIJIH OT/IT CONTROL CONSOLE"},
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

	// Verify /healthz and /readyz.
	rec := httptest.NewRecorder()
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
