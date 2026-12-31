package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/reconcile"
	"github.com/AriesDjae/bijih/internal/rules"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
)

// Config controls reproducible offline benchmark sizes.
type Config struct {
	IngestFrames   int
	RecoveryFrames int
	ReconcileIters int
	EvalSeeds      int
}

// DefaultConfig returns realistic local benchmark sizes.
func DefaultConfig() Config {
	return Config{
		IngestFrames:   25_000,
		RecoveryFrames: 10_000,
		ReconcileIters: 10_000,
		EvalSeeds:      5,
	}
}

// Result captures measured performance, crash-recovery, and accuracy metrics.
type Result struct {
	MeasuredAt         time.Time `json:"measured_at"`
	GoVersion          string    `json:"go_version"`
	OS                 string    `json:"os"`
	Arch               string    `json:"arch"`
	NumCPU             int       `json:"num_cpu"`
	IngestFrames       int       `json:"ingest_frames"`
	InjectedDuplicates int       `json:"injected_duplicates"`
	DuplicatesDropped  int       `json:"duplicates_dropped"`
	IngestDurationMs   float64   `json:"ingest_duration_ms"`
	IngestFramesPerSec float64   `json:"ingest_frames_per_sec"`
	WALBytes           int64     `json:"wal_bytes"`
	RecoveryFrames     int       `json:"recovery_frames"`
	RecoveredFrames    int       `json:"recovered_frames"`
	CorruptTruncated   int       `json:"corrupt_truncated"`
	RecoveryDurationMs float64   `json:"recovery_duration_ms"`
	NominalSeeds       int       `json:"nominal_seeds"`
	NominalFalseAlarms int       `json:"nominal_false_alarms"`
	FaultSeeds         int       `json:"fault_seeds"`
	ExpectedRulesTotal int       `json:"expected_rules_total"`
	DetectedRulesTotal int       `json:"detected_rules_total"`
	FaultRecallPct     float64   `json:"fault_recall_pct"`
	AuditChainsChecked int       `json:"audit_chains_checked"`
	AuditChainsValid   int       `json:"audit_chains_valid"`
	ReconcileIters     int       `json:"reconcile_iters"`
	ReconcileMs        float64   `json:"reconcile_ms"`
	ReconcileOpsPerSec float64   `json:"reconcile_ops_per_sec"`
	HeapAllocMiB       float64   `json:"heap_alloc_mib"`
	SysMemMiB          float64   `json:"sys_mem_mib"`
}

// Run executes the deterministic offline benchmark suite inside a temporary directory.
func Run(cfg Config) (Result, error) {
	if cfg.IngestFrames <= 0 {
		cfg.IngestFrames = DefaultConfig().IngestFrames
	}
	if cfg.RecoveryFrames <= 0 {
		cfg.RecoveryFrames = DefaultConfig().RecoveryFrames
	}
	if cfg.ReconcileIters <= 0 {
		cfg.ReconcileIters = DefaultConfig().ReconcileIters
	}
	if cfg.EvalSeeds <= 0 {
		cfg.EvalSeeds = DefaultConfig().EvalSeeds
	}

	tmpDir, err := os.MkdirTemp("", "bijih-bench-*")
	if err != nil {
		return Result{}, fmt.Errorf("create temp bench dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	res := Result{
		MeasuredAt:     time.Now().UTC(),
		GoVersion:      runtime.Version(),
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		NumCPU:         runtime.NumCPU(),
		IngestFrames:   cfg.IngestFrames,
		RecoveryFrames: cfg.RecoveryFrames,
		ReconcileIters: cfg.ReconcileIters,
		NominalSeeds:   cfg.EvalSeeds,
		FaultSeeds:     cfg.EvalSeeds,
	}

	// 1. Telemetry ingest + CRC32C WAL + dedup + rule evaluation throughput.
	assets := sim.DefaultAssets()
	ticks := (cfg.IngestFrames / len(assets)) + 1
	ds := sim.GenerateShift(42, sim.ScenarioNominal, ticks)
	uniqueFrames := ds.Frames
	if len(uniqueFrames) > cfg.IngestFrames {
		uniqueFrames = uniqueFrames[:cfg.IngestFrames]
	}
	dupCount := len(uniqueFrames) / 10
	if dupCount < 1 && len(uniqueFrames) > 0 {
		dupCount = 1
	}
	payload := make([]domain.TelemetryFrame, 0, len(uniqueFrames)+dupCount)
	payload = append(payload, uniqueFrames...)
	for i := 0; i < dupCount; i++ {
		dup := uniqueFrames[i%len(uniqueFrames)]
		dup.BufferedReplay = true
		payload = append(payload, dup)
	}
	res.IngestFrames = len(uniqueFrames)
	res.InjectedDuplicates = dupCount

	walPath := filepath.Join(tmpDir, "ingest.wal")
	startIngest := time.Now()
	sp, _, err := spool.Open(walPath)
	if err != nil {
		return Result{}, fmt.Errorf("open ingest wal: %w", err)
	}
	st, err := sp.AppendBatch(payload)
	if err != nil {
		_ = sp.Close()
		return Result{}, fmt.Errorf("append batch: %w", err)
	}
	replayed := make([]domain.TelemetryFrame, 0, len(uniqueFrames))
	if err := sp.Replay(func(f domain.TelemetryFrame) error {
		replayed = append(replayed, f)
		return nil
	}); err != nil {
		_ = sp.Close()
		return Result{}, fmt.Errorf("replay wal: %w", err)
	}
	_ = sp.Close()

	eng := rules.NewEngine(assets)
	_, _ = eng.EvaluateStream(replayed, st.DuplicatesDropped)
	ingestDur := time.Since(startIngest)

	res.DuplicatesDropped = st.DuplicatesDropped
	res.WALBytes = st.WALBytes
	res.IngestDurationMs = float64(ingestDur.Microseconds()) / 1000.0
	if ingestDur.Seconds() > 0 {
		res.IngestFramesPerSec = float64(len(payload)) / ingestDur.Seconds()
	}

	// 2. Crash & torn-write WAL recovery benchmark.
	recTicks := (cfg.RecoveryFrames / len(assets)) + 1
	recDS := sim.GenerateShift(99, sim.ScenarioNominal, recTicks)
	recFrames := recDS.Frames
	if len(recFrames) > cfg.RecoveryFrames {
		recFrames = recFrames[:cfg.RecoveryFrames]
	}
	res.RecoveryFrames = len(recFrames)

	recPath := filepath.Join(tmpDir, "recovery.wal")
	recSp, _, err := spool.Open(recPath)
	if err != nil {
		return Result{}, fmt.Errorf("open recovery wal: %w", err)
	}
	if _, err := recSp.AppendBatch(recFrames); err != nil {
		_ = recSp.Close()
		return Result{}, fmt.Errorf("append recovery batch: %w", err)
	}
	if err := recSp.Close(); err != nil {
		return Result{}, fmt.Errorf("close recovery wal: %w", err)
	}
	// Inject a simulated crash torn-write tail (truncated frame).
	f, err := os.OpenFile(recPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Result{}, fmt.Errorf("inject torn tail: %w", err)
	}
	_, _ = f.Write([]byte("BJH1\x00\x00\x01\x00\xde\xad\xbe\xef{\"event_id\":\"torn"))
	_ = f.Close()

	startRec := time.Now()
	reopened, recStats, err := spool.Open(recPath)
	if err != nil {
		return Result{}, fmt.Errorf("reopen torn wal: %w", err)
	}
	_ = reopened.Close()
	recDur := time.Since(startRec)

	res.RecoveredFrames = recStats.FramesAccepted
	res.CorruptTruncated = recStats.CorruptFramesTrunc
	res.RecoveryDurationMs = float64(recDur.Microseconds()) / 1000.0

	// 3. Multi-seed fault detection recall, nominal false alarms, and audit chain integrity.
	for i := 0; i < cfg.EvalSeeds; i++ {
		nom := sim.GenerateShift(int64(101+i), sim.ScenarioNominal, 30)
		nomAlerts, _ := evaluateDataset(nom)
		res.NominalFalseAlarms += len(nomAlerts)

		flt := sim.GenerateShift(int64(201+i), sim.ScenarioFaultShift, 30)
		fltAlerts, outbox := evaluateDataset(flt)
		seenRules := make(map[string]struct{}, len(fltAlerts))
		for _, a := range fltAlerts {
			seenRules[a.RuleID] = struct{}{}
		}
		for _, expected := range flt.ExpectedFaultRules {
			res.ExpectedRulesTotal++
			if _, ok := seenRules[expected]; ok {
				res.DetectedRulesTotal++
			}
		}
		res.AuditChainsChecked++
		if ok, err := erp.VerifyAuditChain(outbox.AuditLog()); err == nil && ok {
			res.AuditChainsValid++
		}
	}
	if res.ExpectedRulesTotal > 0 {
		res.FaultRecallPct = (float64(res.DetectedRulesTotal) / float64(res.ExpectedRulesTotal)) * 100.0
	}

	// 4. Exact integer mass-balance reconciliation throughput.
	mbInput := sim.GenerateShift(77, sim.ScenarioFaultShift, 30).MassBalance
	startMB := time.Now()
	for i := 0; i < cfg.ReconcileIters; i++ {
		if _, err := reconcile.Reconcile(mbInput); err != nil {
			return Result{}, fmt.Errorf("reconcile bench iter %d: %w", i, err)
		}
	}
	mbDur := time.Since(startMB)
	res.ReconcileMs = float64(mbDur.Microseconds()) / 1000.0
	if mbDur.Seconds() > 0 {
		res.ReconcileOpsPerSec = float64(cfg.ReconcileIters) / mbDur.Seconds()
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	res.HeapAllocMiB = float64(ms.HeapAlloc) / (1024 * 1024)
	res.SysMemMiB = float64(ms.Sys) / (1024 * 1024)

	return res, nil
}

func evaluateDataset(ds sim.ShiftDataset) ([]domain.Alert, *erp.Outbox) {
	seen := make(map[string]struct{}, len(ds.Frames))
	deduped := make([]domain.TelemetryFrame, 0, len(ds.Frames))
	dups := 0
	for _, f := range ds.Frames {
		k := domain.DedupKey(f.AssetID, f.EventID)
		if _, ok := seen[k]; ok {
			dups++
			continue
		}
		seen[k] = struct{}{}
		deduped = append(deduped, f)
	}
	eng := rules.NewEngine(ds.Assets)
	alerts, _ := eng.EvaluateStream(deduped, dups)
	if mb, err := reconcile.Reconcile(ds.MassBalance); err == nil {
		alerts = append(alerts, mb.Alerts...)
	}
	slices.SortFunc(alerts, func(a, b domain.Alert) int {
		if r := domain.SeverityRank(b.Severity) - domain.SeverityRank(a.Severity); r != 0 {
			return r
		}
		return strings.Compare(a.ID, b.ID)
	})
	ob := erp.NewOutbox()
	ob.SyncFromAlerts(alerts, ds.MassBalance.MeasuredAt)
	return alerts, ob
}

// RenderMarkdown renders a transparent, reproducible benchmark report.
func RenderMarkdown(r Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Bijih Offline Benchmark Report\n\n")
	fmt.Fprintf(&b, "Generated deterministically by `bijih bench` on `%s`.\n\n", r.MeasuredAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "## Environment\n\n")
	fmt.Fprintf(&b, "- **Go Runtime:** `%s`\n", r.GoVersion)
	fmt.Fprintf(&b, "- **OS / Arch:** `%s/%s`\n", r.OS, r.Arch)
	fmt.Fprintf(&b, "- **Logical CPUs:** `%d`\n", r.NumCPU)
	fmt.Fprintf(&b, "- **External Dependencies:** `0` (pure Go standard library)\n\n")

	fmt.Fprintf(&b, "## Measured Results\n\n")
	fmt.Fprintf(&b, "| Benchmark | Metric | Measured |\n")
	fmt.Fprintf(&b, "| --- | --- | ---: |\n")
	fmt.Fprintf(&b, "| End-to-End OT Ingest + CRC32C WAL + Dedup + Rules | Total frames processed (`%d` unique + `%d` dupes) | **%.1f ms** (**%.0f frames/s**) |\n",
		r.IngestFrames, r.InjectedDuplicates, r.IngestDurationMs, r.IngestFramesPerSec)
	fmt.Fprintf(&b, "| Idempotent Deduplication | Duplicates dropped | **%d / %d** |\n",
		r.DuplicatesDropped, r.InjectedDuplicates)
	fmt.Fprintf(&b, "| WAL Disk Footprint | CRC32C-framed binary WAL size | **%.2f MiB** |\n",
		float64(r.WALBytes)/(1024*1024))
	fmt.Fprintf(&b, "| Crash & Torn-Write WAL Recovery | Frames recovered cleanly (`%d` corrupt tail truncated) | **%d / %d** in **%.2f ms** |\n",
		r.CorruptTruncated, r.RecoveredFrames, r.RecoveryFrames, r.RecoveryDurationMs)
	fmt.Fprintf(&b, "| Multi-Seed Nominal Shifts (`%d` seeds) | False alarms | **%d** |\n",
		r.NominalSeeds, r.NominalFalseAlarms)
	fmt.Fprintf(&b, "| Multi-Seed Fault Shifts (`%d` seeds, `BIJIH001`–`BIJIH016`) | Planted fault recall | **%d / %d (%.1f%%)** |\n",
		r.FaultSeeds, r.DetectedRulesTotal, r.ExpectedRulesTotal, r.FaultRecallPct)
	fmt.Fprintf(&b, "| SAP PM Governance Audit Trail | Valid SHA-256 hash chains | **%d / %d** |\n",
		r.AuditChainsValid, r.AuditChainsChecked)
	fmt.Fprintf(&b, "| Exact Integer Mass-Balance Reconciliation | `%d` shift reconciliations | **%.2f ms** (**%.0f ops/s**) |\n",
		r.ReconcileIters, r.ReconcileMs, r.ReconcileOpsPerSec)
	fmt.Fprintf(&b, "| Runtime Memory Snapshot | HeapAlloc / Sys | **%.2f MiB / %.2f MiB** |\n\n",
		r.HeapAllocMiB, r.SysMemMiB)

	fmt.Fprintf(&b, "## Honest Scope & Limits\n\n")
	fmt.Fprintf(&b, "- All telemetry and metallurgical shift figures are generated synthetically by `internal/sim` to test engineering invariants deterministically.\n")
	fmt.Fprintf(&b, "- Measurements reflect single-machine local SSD execution without live SCADA PLC polling, remote LTE radio links, or live SAP RFC network round-trips.\n")
	return b.String()
}
