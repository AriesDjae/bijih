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
	if res.AuditChainsValid != res.AuditChainsChecked {
		t.Fatalf("expected all audit chains valid")
	}

	md := RenderMarkdown(res)
	if !strings.Contains(md, "# Bijih Offline Benchmark Report") || !strings.Contains(md, "BIJIH001") {
		t.Fatalf("unexpected markdown output:\n%s", md)
	}
}
