package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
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
	if err := json.Unmarshal(stdout.Bytes(), &cat); err != nil || len(cat) != 16 {
		t.Fatalf("expected 16 rules, got len=%d err=%v", len(cat), err)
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
