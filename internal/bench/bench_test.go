package bench

import (
	"strings"
	"testing"
)

func TestRunBenchmarkQuick(t *testing.T) {
	res, err := Run(Config{
		IngestFrames:   1000,
		RecoveryFrames: 500,
		ReconcileIters: 500,
		EvalSeeds:      2,
	})
	if err != nil {
		t.Fatalf("bench.Run failed: %v", err)
	}
	if res.DuplicatesDropped != res.InjectedDuplicates {
		t.Fatalf("expected all %d duplicates dropped, got %d", res.InjectedDuplicates, res.DuplicatesDropped)
	}
	if res.RecoveredFrames != res.RecoveryFrames {
		t.Fatalf("expected %d recovered frames, got %d", res.RecoveryFrames, res.RecoveredFrames)
	}
	if res.CorruptTruncated != 1 {
		t.Fatalf("expected 1 torn tail truncated, got %d", res.CorruptTruncated)
	}
	if res.NominalFalseAlarms != 0 {
		t.Fatalf("expected 0 nominal false alarms, got %d", res.NominalFalseAlarms)
	}
	if res.DetectedRulesTotal != res.ExpectedRulesTotal {
		t.Fatalf("expected 100%% planted fault recall (%d/%d), got %d/%d",
			res.ExpectedRulesTotal, res.ExpectedRulesTotal, res.DetectedRulesTotal, res.ExpectedRulesTotal)
	}
	if res.ExpectedRulesTotal != 2*18 {
		t.Fatalf("expected 2 seeds x 18 rules = 36, got %d", res.ExpectedRulesTotal)
	}
	if res.FsyncSamples <= 0 || res.FsyncP50Ms < 0 || res.FsyncP95Ms < res.FsyncP50Ms || res.FsyncP99Ms < res.FsyncP95Ms {
		t.Fatalf("invalid fsync latency stats: samples=%d p50=%.3f p95=%.3f p99=%.3f",
			res.FsyncSamples, res.FsyncP50Ms, res.FsyncP95Ms, res.FsyncP99Ms)
	}
	if res.AuditChainsValid != res.AuditChainsChecked {
		t.Fatalf("expected all audit chains valid")
	}

	md := RenderMarkdown(res)
	if !strings.Contains(md, "# Bijih Offline Benchmark Report") ||
		!strings.Contains(md, "BIJIH001") ||
		!strings.Contains(md, "BIJIH018") ||
		!strings.Contains(md, "p50 / p95 / p99") {
		t.Fatalf("unexpected markdown output:\n%s", md)
	}
}
