package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
	"github.com/AriesDjae/bijih/internal/store"
)

func TestCLIDemoAndPersistence(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"demo", "--data-dir", dir, "--seed", "42"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("demo exited %d, stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "BIJIH OFFLINE DEMO") || !strings.Contains(out, "BIJIH001") {
		t.Fatalf("unexpected demo output:\n%s", out)
	}

	// Verify workorder list & export on persisted demo run.
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"workorder", "list", "--data-dir", dir, "--run", "demo-fault-s42"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("workorder list exited %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "APPROVED") {
		t.Fatalf("expected at least one APPROVED work order in demo run, got:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"workorder", "export", "--data-dir", dir, "--run", "demo-fault-s42", "--format", "odata"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("workorder export odata exited %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"results"`) {
		t.Fatalf("expected OData results envelope, got:\n%s", stdout.String())
	}

	// Diff baseline nominal vs fault must return exit code 1 (CI regression gate).
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"diff", "--data-dir", dir, "--base", "demo-nominal-s42", "--cand", "demo-fault-s42"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected diff regression exit code 1, got %d (stderr=%s)", code, stderr.String())
	}
}

func TestCLIIngestNDJSONAndSARIFExport(t *testing.T) {
	dir := t.TempDir()
	ndjsonPath := filepath.Join(dir, "shift.ndjson")
	ds := sim.GenerateShift(7, sim.ScenarioFaultShift, 20)
	f, err := os.Create(ndjsonPath)
	if err != nil {
		t.Fatalf("create ndjson: %v", err)
	}
	if err := spool.WriteNDJSON(f, ds.Frames); err != nil {
		t.Fatalf("write ndjson: %v", err)
	}
	_ = f.Close()

	sarifPath := filepath.Join(dir, "out.sarif")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"ingest", "--in", ndjsonPath, "--data-dir", filepath.Join(dir, "store"),
		"--run-id", "ndjson-test", "--format", "sarif", "--out", sarifPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("ingest ndjson exited %d, stderr=%s", code, stderr.String())
	}
	raw, err := os.ReadFile(sarifPath)
	if err != nil {
		t.Fatalf("read sarif: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid sarif json: %v", err)
	}
	if parsed["version"] != "2.1.0" {
		t.Fatalf("expected SARIF 2.1.0, got %v", parsed["version"])
	}
}

func TestCLIRulesReconcileAndBench(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"rules", "--format", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("rules failed: %d %s", code, stderr.String())
	}
	var cat []domain.RuleMeta
	if err := json.Unmarshal(stdout.Bytes(), &cat); err != nil || len(cat) != 18 {
		t.Fatalf("expected 18 rules, got len=%d err=%v", len(cat), err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"reconcile", "--scenario", "nominal", "--format", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("reconcile failed: %d %s", code, stderr.String())
	}
	var mb domain.MassBalanceReport
	if err := json.Unmarshal(stdout.Bytes(), &mb); err != nil || !mb.Balanced {
		t.Fatalf("expected balanced nominal report, got balanced=%v err=%v", mb.Balanced, err)
	}

	stdout.Reset()
	stderr.Reset()
	outReport := filepath.Join(t.TempDir(), "bench.md")
	if code := Run(context.Background(), []string{"bench", "--frames", "500", "--recovery", "200", "--reconcile", "200", "--seeds", "1", "--out", outReport}, &stdout, &stderr); code != 0 {
		t.Fatalf("bench failed: %d %s", code, stderr.String())
	}
	if _, err := os.Stat(outReport); err != nil {
		t.Fatalf("expected bench output file: %v", err)
	}
}

func TestCLIPathTraversalRejectionAndDemoRerunCleanliness(t *testing.T) {
	dir := t.TempDir()

	// H1 regression: malicious --run-id must be rejected BEFORE creating or truncating any WAL file.
	sentinel := filepath.Join(dir, "outside.wal")
	if err := os.WriteFile(sentinel, []byte("precious-data"), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"ingest", "--scenario", "nominal", "--data-dir", filepath.Join(dir, "store"),
		"--run-id", "../../outside",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit code for path traversal run_id")
	}
	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != "precious-data" {
		t.Fatalf("sentinel file modified or truncated: err=%v content=%q", err, string(got))
	}

	// M1 regression: running `bijih demo --data-dir` twice with the same seed must keep nominal shift clean (0 alerts).
	demoDir := filepath.Join(dir, "demo-rerun")
	for pass := 1; pass <= 2; pass++ {
		stdout.Reset()
		stderr.Reset()
		if c := Run(context.Background(), []string{"demo", "--data-dir", demoDir, "--seed", "42"}, &stdout, &stderr); c != 0 {
			t.Fatalf("demo pass %d failed with %d: %s", pass, c, stderr.String())
		}
		if !strings.Contains(stdout.String(), "Baseline Nominal Shift (demo-nominal-s42): Health=100/100 | Alerts=0") {
			t.Fatalf("demo pass %d nominal shift polluted:\n%s", pass, stdout.String())
		}
	}
}

func TestPipelineReconciliationRollUpVerdictAndSeries(t *testing.T) {
	ds := sim.GenerateShift(42, sim.ScenarioFaultShift, 30)
	run, err := EvaluateAndSpool(PipelineInput{
		RunID:           "rollup-fault",
		ShiftID:         ds.ShiftID,
		Scenario:        string(ds.Scenario),
		Seed:            42,
		Assets:          ds.Assets,
		Frames:          ds.Frames,
		MassBalance:     &ds.MassBalance,
		ExpectAllAssets: true,
	})
	if err != nil {
		t.Fatalf("EvaluateAndSpool fault: %v", err)
	}
	if run.Verdict == nil || run.Verdict.Level != domain.VerdictCritical {
		t.Fatalf("expected CRITICAL verdict, got %+v", run.Verdict)
	}
	if len(run.TelemetrySeries) == 0 {
		t.Fatalf("expected populated TelemetrySeries")
	}
	byID := make(map[string]domain.AssetHealthSummary, len(run.Assets))
	for _, a := range run.Assets {
		byID[a.Asset.ID] = a
	}
	for _, id := range []string{"CR-PRI-01", "ML-FLOT-01"} {
		s, ok := byID[id]
		if !ok || s.AlertCount == 0 || s.Status == "HEALTHY" {
			t.Fatalf("expected reconciliation alert rolled into %s, got %+v", id, s)
		}
	}

	smDS := sim.GenerateShift(42, sim.ScenarioSmelterUpset, 30)
	smRun, err := EvaluateAndSpool(PipelineInput{
		RunID:           "rollup-smelter",
		ShiftID:         smDS.ShiftID,
		Scenario:        string(smDS.Scenario),
		Seed:            42,
		Assets:          smDS.Assets,
		Frames:          smDS.Frames,
		MassBalance:     &smDS.MassBalance,
		ExpectAllAssets: true,
	})
	if err != nil {
		t.Fatalf("EvaluateAndSpool smelter_upset: %v", err)
	}
	foundBIJIH018 := false
	for _, a := range smRun.Alerts {
		if a.RuleID == "BIJIH018" {
			foundBIJIH018 = true
		}
	}
	if !foundBIJIH018 {
		t.Fatalf("expected BIJIH018 in smelter_upset run")
	}
}

func TestWorkOrderActionWithSAPOutageDLQAndReplay(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"ingest", "--scenario", "fault_shift", "--data-dir", dir, "--run-id", "sap-test"}, &stdout, &stderr); code != 0 {
		t.Fatalf("ingest failed: %d %s", code, stderr.String())
	}

	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	run, err := st.GetRun("sap-test")
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if len(run.WorkOrders) == 0 {
		t.Fatalf("expected draft work orders")
	}
	woID := run.WorkOrders[0].ID
	sap := erp.NewMockSAPServer()

	// Approve with role via CLI --role flag.
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{
		"workorder", "approve", "--data-dir", dir, "--run", "sap-test",
		"--id", woID, "--actor", "k3-sup", "--role", "K3 Supervisor", "--note", "Approved",
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("workorder approve failed: %d %s", code, stderr.String())
	}

	// Same-actor P1 dispatch must fail (SoD).
	if _, err := ApplyWorkOrderActionWithSAP(context.Background(), st, sap, "sap-test", woID, "dispatch", "k3-sup", "K3 Supervisor", "bad", time.Now().UTC(), nil); err == nil {
		t.Fatalf("expected SoD rejection for same-actor P1 dispatch")
	}

	// Dispatch during SAP outage -> FAILED_DLQ after retries.
	sap.SetOutage(true)
	var progressCount int
	wo, err := ApplyWorkOrderActionWithSAP(context.Background(), st, sap, "sap-test", woID, "dispatch", "maint-planner", "Planner", "try during outage", time.Now().UTC(), func(erp.DeliveryProgress) {
		progressCount++
	})
	if err != nil {
		t.Fatalf("dispatch during outage returned error: %v", err)
	}
	if wo.Status != domain.WorkOrderDLQ || progressCount != 3 {
		t.Fatalf("expected FAILED_DLQ with 3 attempts, got status=%s progress=%d", wo.Status, progressCount)
	}

	// Restore SAP and replay DLQ -> DISPATCHED.
	sap.SetOutage(false)
	wo, err = ApplyWorkOrderActionWithSAP(context.Background(), st, sap, "sap-test", woID, "replay_dlq", "maint-planner", "Planner", "replay", time.Now().UTC(), nil)
	if err != nil {
		t.Fatalf("replay_dlq failed: %v", err)
	}
	if wo.Status != domain.WorkOrderDispatched || !strings.HasPrefix(wo.ExternalERPOrderID, "SAP-PM-") {
		t.Fatalf("expected DISPATCHED with SAP-PM ID, got %+v", wo)
	}
}

func TestCLISmelterUpsetHandoverAndServeSeeding(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer

	if code := Run(context.Background(), []string{
		"ingest", "--scenario", "smelter_upset", "--data-dir", dir,
		"--run-id", "smelt-1", "--format", "handover",
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("ingest smelter_upset handover failed: %d %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Shift Handover Brief") {
		t.Fatalf("expected handover markdown, got:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{
		"report", "--data-dir", dir, "--run", "smelt-1", "--format", "handover",
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("report handover failed: %d %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Shift Handover Brief") {
		t.Fatalf("expected handover report, got:\n%s", stdout.String())
	}

	// Verify serve seeds nominal, fault_shift, and smelter_upset into an empty store.
	serveDir := filepath.Join(dir, "serve-store")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		var out, errBuf bytes.Buffer
		done <- Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--data-dir", serveDir}, &out, &errBuf)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := store.Open(serveDir); err == nil {
			if runs, err := st.ListRuns(); err == nil && len(runs) >= 3 {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	st, err := store.Open(serveDir)
	if err != nil {
		t.Fatalf("open serve store: %v", err)
	}
	for _, id := range []string{"seed-nominal", "seed-fault-shift", "seed-smelter-upset"} {
		if _, err := st.GetRun(id); err != nil {
			t.Fatalf("expected seeded run %s: %v", id, err)
		}
	}

	// Verify demo also persists demo-smelter-upset-s42.
	demoDir := filepath.Join(dir, "demo-3")
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"demo", "--data-dir", demoDir, "--seed", "42"}, &stdout, &stderr); code != 0 {
		t.Fatalf("demo failed: %d %s", code, stderr.String())
	}
	dst, err := store.Open(demoDir)
	if err != nil {
		t.Fatalf("open demo store: %v", err)
	}
	if _, err := dst.GetRun("demo-smelter-upset-s42"); err != nil {
		t.Fatalf("expected demo-smelter-upset-s42 persisted: %v", err)
	}
}

func TestCLIHealthcheck(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()

	var stdout, stderr bytes.Buffer
	if code := Run(context.Background(), []string{"healthcheck", "--url", okSrv.URL}, &stdout, &stderr); code != 0 {
		t.Fatalf("expected healthcheck exit 0 on 200 OK, got %d (%s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run(context.Background(), []string{"healthcheck", "--url", failSrv.URL}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected healthcheck exit 1 on 503, got %d", code)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestCLIServeV2EndpointsWired(t *testing.T) {
	serveDir := filepath.Join(t.TempDir(), "serve-v2")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--data-dir", serveDir}, &stdout, &stderr)
	}()

	var baseURL string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		text := stdout.String()
		if idx := strings.Index(text, "http://127.0.0.1:"); idx >= 0 {
			rest := text[idx:]
			if sp := strings.IndexAny(rest, " \r\n"); sp > 0 {
				baseURL = rest[:sp]
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if baseURL == "" {
		cancel()
		<-done
		t.Fatalf("serve did not report listening URL; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}

	// 1. Live gateway state
	resp, err := http.Get(baseURL + "/api/live/state")
	if err != nil {
		t.Fatalf("GET /api/live/state: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/live/state status=%d want 200", resp.StatusCode)
	}

	// 2. Mock SAP OData mount
	sapReq, _ := http.NewRequest(http.MethodGet, baseURL+erp.MockSAPPath, nil)
	sapReq.Header.Set("X-CSRF-Token", "Fetch")
	resp, err = http.DefaultClient.Do(sapReq)
	if err != nil {
		t.Fatalf("GET mock SAP: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-CSRF-Token") == "" {
		t.Fatalf("mock SAP CSRF failed: status=%d", resp.StatusCode)
	}

	// 3. Simulate endpoint
	resp, err = http.Post(baseURL+"/api/runs/simulate", "application/json", strings.NewReader(`{"scenario":"nominal","seed":9,"run_id":"wired-sim-9"}`))
	if err != nil {
		t.Fatalf("POST /api/runs/simulate: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("/api/runs/simulate status=%d want 201", resp.StatusCode)
	}

	// 4. Upload CSV template endpoint
	tplResp, err := http.Get(baseURL + "/api/templates/csv")
	if err != nil {
		t.Fatalf("GET /api/templates/csv: %v", err)
	}
	var tplBuf bytes.Buffer
	_, _ = tplBuf.ReadFrom(tplResp.Body)
	_ = tplResp.Body.Close()
	resp, err = http.Post(baseURL+"/api/runs/upload?format=csv&filename=tpl.csv", "text/csv", bytes.NewReader(tplBuf.Bytes()))
	if err != nil {
		t.Fatalf("POST /api/runs/upload: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("/api/runs/upload status=%d want 201", resp.StatusCode)
	}

	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("serve exited %d stderr=%s", code, stderr.String())
	}
}

func TestPartialUploadAndIngestOnlyRegistersPresentAssets(t *testing.T) {
	// 1. Test cmdServe POST /api/runs/upload with a 2-asset partial CSV (1 catalog + 1 custom ID).
	serveDir := filepath.Join(t.TempDir(), "serve-partial")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--data-dir", serveDir, "--seed-demo=false"}, &stdout, &stderr)
	}()

	var baseURL string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		text := stdout.String()
		if idx := strings.Index(text, "http://127.0.0.1:"); idx >= 0 {
			rest := text[idx:]
			if sp := strings.IndexAny(rest, " \r\n"); sp > 0 {
				baseURL = rest[:sp]
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if baseURL == "" {
		cancel()
		<-done
		t.Fatalf("serve did not report listening URL; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}

	partialCSV := strings.Join([]string{
		"event_id,sequence,asset_id,asset_kind,zone,shift_id,timestamp,received_at,running,coolant_temp_c,vibration_rms_mms",
		"EVT-1,1,HT-793-01,,,SHIFT-PARTIAL,2026-12-31T08:00:00Z,2026-12-31T08:00:02Z,true,86.5,2.1",
		"EVT-2,2,HT-793-01,,,SHIFT-PARTIAL,2026-12-31T08:01:00Z,2026-12-31T08:01:02Z,true,87.0,2.2",
		"EVT-3,1,HT-999-X,haul_truck,open_pit,SHIFT-PARTIAL,2026-12-31T08:00:00Z,2026-12-31T08:00:02Z,true,84.0,1.9",
		"EVT-4,2,HT-999-X,haul_truck,open_pit,SHIFT-PARTIAL,2026-12-31T08:01:00Z,2026-12-31T08:01:02Z,true,85.0,2.0",
	}, "\n")

	resp, err := http.Post(baseURL+"/api/runs/upload?format=csv&filename=partial.csv", "text/csv", strings.NewReader(partialCSV))
	if err != nil {
		t.Fatalf("POST /api/runs/upload: %v", err)
	}
	var uploadRun domain.ShiftRun
	decErr := json.NewDecoder(resp.Body).Decode(&uploadRun)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || decErr != nil {
		t.Fatalf("upload status=%d decodeErr=%v", resp.StatusCode, decErr)
	}

	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("serve exited %d stderr=%s", code, stderr.String())
	}

	assertTwoAssetPartialRun := func(t *testing.T, label string, run domain.ShiftRun) {
		t.Helper()
		if len(run.Assets) != 2 {
			t.Fatalf("%s: expected exactly 2 assets, got %d (%+v)", label, len(run.Assets), run.Assets)
		}
		for _, a := range run.Alerts {
			if a.RuleID == "BIJIH004" {
				t.Fatalf("%s: unexpected BIJIH004 false positive: %+v", label, a)
			}
		}
		byID := make(map[string]domain.AssetHealthSummary, len(run.Assets))
		for _, s := range run.Assets {
			byID[s.Asset.ID] = s
		}
		catAsset, ok := byID["HT-793-01"]
		if !ok {
			t.Fatalf("%s: missing HT-793-01 in assets", label)
		}
		if catAsset.Asset.Name == "HT-793-01" || catAsset.Asset.FunctionalLocation == "" || catAsset.Asset.Zone != domain.ZoneOpenPit {
			t.Fatalf("%s: expected HT-793-01 enriched from DefaultAssets, got %+v", label, catAsset.Asset)
		}
		customAsset, ok := byID["HT-999-X"]
		if !ok {
			t.Fatalf("%s: missing HT-999-X in assets", label)
		}
		if customAsset.Asset.Name != "HT-999-X" || customAsset.Asset.Kind != domain.AssetHaulTruck || customAsset.Asset.Zone != domain.ZoneOpenPit {
			t.Fatalf("%s: expected synthesized HT-999-X metadata, got %+v", label, customAsset.Asset)
		}
	}

	assertTwoAssetPartialRun(t, "upload_csv", uploadRun)

	// 2. Test cmdIngest --in with a 2-asset partial NDJSON file.
	ingestDir := t.TempDir()
	ndjsonPath := filepath.Join(ingestDir, "partial.ndjson")
	frames, err := spool.ParseCSV(strings.NewReader(partialCSV))
	if err != nil {
		t.Fatalf("ParseCSV for ndjson fixture: %v", err)
	}
	f, err := os.Create(ndjsonPath)
	if err != nil {
		t.Fatalf("create ndjson: %v", err)
	}
	if err := spool.WriteNDJSON(f, frames); err != nil {
		t.Fatalf("WriteNDJSON: %v", err)
	}
	_ = f.Close()

	var ingOut, ingErr bytes.Buffer
	storeDir := filepath.Join(ingestDir, "store")
	if code := Run(context.Background(), []string{
		"ingest", "--in", ndjsonPath, "--data-dir", storeDir, "--run-id", "partial-ndjson", "--format", "json",
	}, &ingOut, &ingErr); code != 0 {
		t.Fatalf("ingest partial ndjson failed (%d): %s", code, ingErr.String())
	}
	st, err := store.Open(storeDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	ingRun, err := st.GetRun("partial-ndjson")
	if err != nil {
		t.Fatalf("GetRun partial-ndjson: %v", err)
	}
	assertTwoAssetPartialRun(t, "ingest_ndjson", ingRun)
}

func TestApplyWorkOrderActionWithSAPDoesNotBlockStoreDuringOutage(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	faultDS := sim.GenerateShift(42, sim.ScenarioFaultShift, 15)
	faultRun, err := EvaluateAndSpool(PipelineInput{
		RunID:           "sap-lock-fault",
		ShiftID:         faultDS.ShiftID,
		Scenario:        string(faultDS.Scenario),
		Seed:            42,
		Assets:          faultDS.Assets,
		Frames:          faultDS.Frames,
		WALDir:          filepath.Join(dir, "wal"),
		ExpectAllAssets: true,
	})
	if err != nil {
		t.Fatalf("EvaluateAndSpool fault: %v", err)
	}
	if err := st.SaveRun(faultRun); err != nil {
		t.Fatalf("SaveRun fault: %v", err)
	}

	otherRun := domain.ShiftRun{
		RunID:           "sap-lock-other",
		ShiftID:         "SHIFT-OTHER",
		Scenario:        "nominal",
		CreatedAt:       time.Now().UTC(),
		HealthScore:     100,
		AuditChainValid: true,
	}
	if err := st.SaveRun(otherRun); err != nil {
		t.Fatalf("SaveRun other: %v", err)
	}

	woID := faultRun.WorkOrders[0].ID
	if _, err := ApplyWorkOrderActionWithSAP(context.Background(), st, nil, "sap-lock-fault", woID, "approve", "k3-sup", "K3 Supervisor", "Approved", time.Now().UTC(), nil); err != nil {
		t.Fatalf("approve failed: %v", err)
	}

	sap := erp.NewMockSAPServer()
	sap.SetOutage(true)

	inBackoff := make(chan struct{})
	var once sync.Once
	var dispatchedWO domain.WorkOrder
	var dispatchErr error
	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		dispatchedWO, dispatchErr = ApplyWorkOrderActionWithSAP(
			context.Background(), st, sap, "sap-lock-fault", woID, "dispatch",
			"maint-planner", "Maintenance Planner", "dispatch during outage", time.Now().UTC(),
			func(p erp.DeliveryProgress) {
				if p.Attempt == 1 {
					once.Do(func() { close(inBackoff) })
				}
			},
		)
	}()

	// Wait until attempt 1 has failed and Phase 2 exponential backoff (150ms + 300ms) is sleeping.
	select {
	case <-inBackoff:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SAP attempt 1 progress callback")
	}

	// Store operations on another run MUST complete rapidly without blocking on the 450ms SAP backoff!
	start := time.Now()
	gotOther, err := st.GetRun("sap-lock-other")
	if err != nil {
		t.Fatalf("concurrent GetRun failed: %v", err)
	}
	gotOther.HealthScore = 99
	if err := st.SaveRun(gotOther); err != nil {
		t.Fatalf("concurrent SaveRun failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed >= 100*time.Millisecond {
		t.Fatalf("store GetRun+SaveRun blocked during SAP outage backoff: elapsed=%v (want < 100ms)", elapsed)
	}

	// Concurrent dispatch on the same DELIVERING order must be rejected cleanly.
	if _, err := ApplyWorkOrderActionWithSAP(context.Background(), st, sap, "sap-lock-fault", woID, "dispatch", "maint-planner", "Maintenance Planner", "dup", time.Now().UTC(), nil); err == nil {
		t.Fatal("expected conflict error when dispatching an order already in DELIVERING status")
	}

	<-dispatchDone
	if dispatchErr != nil {
		t.Fatalf("primary dispatch returned error: %v", dispatchErr)
	}
	if dispatchedWO.Status != domain.WorkOrderDLQ || dispatchedWO.DeliveryAttempts != 3 {
		t.Fatalf("expected FAILED_DLQ with 3 attempts, got status=%s attempts=%d", dispatchedWO.Status, dispatchedWO.DeliveryAttempts)
	}

	reloaded, err := st.GetRun("sap-lock-fault")
	if err != nil {
		t.Fatalf("reload fault run: %v", err)
	}
	if !reloaded.AuditChainValid {
		t.Fatalf("expected valid SHA-256 audit chain after 3-phase delivery")
	}
}
