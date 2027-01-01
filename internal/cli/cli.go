package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/AriesDjae/bijih/internal/bench"
	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/gateway"
	"github.com/AriesDjae/bijih/internal/reconcile"
	"github.com/AriesDjae/bijih/internal/report"
	"github.com/AriesDjae/bijih/internal/rules"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
	"github.com/AriesDjae/bijih/internal/store"
	"github.com/AriesDjae/bijih/internal/ui"
)

// Version identifies the release build.
const Version = "0.1.0"

// Run executes the Bijih CLI with the given arguments and output writers.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	switch args[0] {
	case "demo":
		return cmdDemo(args[1:], stdout, stderr)
	case "ingest":
		return cmdIngest(args[1:], stdout, stderr)
	case "reconcile":
		return cmdReconcile(args[1:], stdout, stderr)
	case "workorder":
		return cmdWorkOrder(args[1:], stdout, stderr)
	case "report":
		return cmdReport(args[1:], stdout, stderr)
	case "diff":
		return cmdDiff(args[1:], stdout, stderr)
	case "rules":
		return cmdRules(args[1:], stdout, stderr)
	case "bench":
		return cmdBench(args[1:], stdout, stderr)
	case "serve":
		return cmdServe(ctx, args[1:], stdout, stderr)
	case "healthcheck":
		return cmdHealthcheck(args[1:], stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "bijih v%s\n", Version)
		return 0
	case "help", "--help", "-h":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `bijih — Mining OT-to-IT Telemetry Gateway, Predictive Maintenance & Metallurgical Reconciliation Engine

Usage:
  bijih <command> [flags]

Commands:
  demo        Run full offline open-pit + concentrator + smelter demo (WAL crash recovery, rules, SAP PM approval, diff)
  ingest      Ingest NDJSON telemetry or synthetic shift through CRC32C WAL, rules, reconciliation, and work-order outbox
  reconcile   Run exact integer copper mass-balance reconciliation on JSON input or simulated shift
  workorder   Manage SAP PM-style work orders (list | approve | dispatch | replay-dlq | close | reject | export)
  report      Export a persisted shift run in text, json, markdown, handover, csv, or sarif (2.1.0)
  diff        Compare baseline vs candidate shift runs for CI regression gates (exits 1 on regression)
  rules       Display the deterministic BIJIH001-BIJIH018 rule catalog
  bench       Run reproducible offline performance, recovery, and accuracy benchmarks
  serve       Launch the embedded strict-CSP OT/IT Operations Console and Prometheus /metrics endpoint
  healthcheck Probe /healthz endpoint (for distroless container healthchecks)
  version     Print Bijih version
`)
}

func cmdDemo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", "", "optional directory to persist demo runs (defaults to temporary directory)")
	seed := fs.Int64("seed", 42, "deterministic simulation seed")
	format := fs.String("format", "text", "output format: text|json|markdown")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	dir := *dataDir
	if dir == "" {
		tmp, err := os.MkdirTemp("", "bijih-demo-*")
		if err != nil {
			fmt.Fprintf(stderr, "demo temp dir error: %v\n", err)
			return 1
		}
		defer os.RemoveAll(tmp)
		dir = tmp
	}

	st, err := store.Open(dir)
	if err != nil {
		fmt.Fprintf(stderr, "open store error: %v\n", err)
		return 1
	}

	baseTime := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	nominalDS := sim.GenerateShift(*seed, sim.ScenarioNominal, 30)
	nominalRun, err := EvaluateAndSpool(PipelineInput{
		RunID:           fmt.Sprintf("demo-nominal-s%d", *seed),
		ShiftID:         nominalDS.ShiftID,
		Scenario:        string(nominalDS.Scenario),
		Seed:            *seed,
		Assets:          nominalDS.Assets,
		Frames:          nominalDS.Frames,
		MassBalance:     &nominalDS.MassBalance,
		WALDir:          filepath.Join(dir, "wal"),
		ExpectAllAssets: true,
		Now:             baseTime,
	})
	if err != nil {
		fmt.Fprintf(stderr, "nominal pipeline error: %v\n", err)
		return 1
	}
	if err := st.SaveRun(nominalRun); err != nil {
		fmt.Fprintf(stderr, "save nominal run error: %v\n", err)
		return 1
	}

	faultDS := sim.GenerateShift(*seed, sim.ScenarioFaultShift, 30)
	faultRun, err := EvaluateAndSpool(PipelineInput{
		RunID:           fmt.Sprintf("demo-fault-s%d", *seed),
		ShiftID:         faultDS.ShiftID,
		Scenario:        string(faultDS.Scenario),
		Seed:            *seed,
		Assets:          faultDS.Assets,
		Frames:          faultDS.Frames,
		MassBalance:     &faultDS.MassBalance,
		WALDir:          filepath.Join(dir, "wal"),
		SimulateTornWAL: true,
		ExpectAllAssets: true,
		Now:             baseTime.Add(12 * time.Hour),
	})
	if err != nil {
		fmt.Fprintf(stderr, "fault pipeline error: %v\n", err)
		return 1
	}
	if err := st.SaveRun(faultRun); err != nil {
		fmt.Fprintf(stderr, "save fault run error: %v\n", err)
		return 1
	}

	smelterDS := sim.GenerateShift(*seed, sim.ScenarioSmelterUpset, 30)
	smelterRun, err := EvaluateAndSpool(PipelineInput{
		RunID:           fmt.Sprintf("demo-smelter-upset-s%d", *seed),
		ShiftID:         smelterDS.ShiftID,
		Scenario:        string(smelterDS.Scenario),
		Seed:            *seed,
		Assets:          smelterDS.Assets,
		Frames:          smelterDS.Frames,
		MassBalance:     &smelterDS.MassBalance,
		WALDir:          filepath.Join(dir, "wal"),
		ExpectAllAssets: true,
		Now:             baseTime.Add(24 * time.Hour),
	})
	if err != nil {
		fmt.Fprintf(stderr, "smelter upset pipeline error: %v\n", err)
		return 1
	}
	if err := st.SaveRun(smelterRun); err != nil {
		fmt.Fprintf(stderr, "save smelter upset run error: %v\n", err)
		return 1
	}

	// Demonstrate audited human-in-the-loop SAP PM approval on top-priority work order.
	// Any subsequent dispatch must use a different actor (e.g. maintenance-planner) to satisfy P1 SoD.
	if len(faultRun.WorkOrders) > 0 {
		topWO := faultRun.WorkOrders[0]
		if _, err := ApplyWorkOrderActionWithSAP(context.Background(), st, nil, faultRun.RunID, topWO.ID, "approve", "k3-duty-supervisor", "K3 Supervisor", "Verified via pit dispatch & camera feed; release SAP PM notification", baseTime.Add(12*time.Hour+2*time.Minute), nil); err != nil {
			fmt.Fprintf(stderr, "approve demo work order error: %v\n", err)
			return 1
		}
		faultRun, err = st.GetRun(faultRun.RunID)
		if err != nil {
			fmt.Fprintf(stderr, "reload fault run error: %v\n", err)
			return 1
		}
	}

	diffRep := report.DiffRuns(nominalRun, faultRun)

	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "text", "":
		fmt.Fprintf(stdout, "=== BIJIH OFFLINE DEMO (seed=%d) ===\n", *seed)
		fmt.Fprintf(stdout, "Baseline Nominal Shift (%s): Health=%d/100 | Alerts=%d | CuRecovery=%.2f%%\n\n",
			nominalRun.RunID, nominalRun.HealthScore, len(nominalRun.Alerts),
			domain.BpsToPercent(nominalRun.Reconciliation.CuRecoveryBps))
		textOut, err := report.FormatText(faultRun)
		if err != nil {
			fmt.Fprintf(stderr, "format text: %v\n", err)
			return 1
		}
		fmt.Fprint(stdout, string(textOut))
		diffOut, err := report.FormatDiffText(diffRep)
		if err != nil {
			fmt.Fprintf(stderr, "format diff: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "\n%s", string(diffOut))
	case "json":
		out, err := json.MarshalIndent(map[string]any{
			"nominal_run": nominalRun,
			"fault_run":   faultRun,
			"diff":        diffRep,
		}, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "marshal demo json: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(out))
	case "markdown":
		out, err := report.FormatMarkdown(faultRun)
		if err != nil {
			fmt.Fprintf(stderr, "format markdown: %v\n", err)
			return 1
		}
		fmt.Fprint(stdout, string(out))
	default:
		fmt.Fprintf(stderr, "unsupported format %q (expected text|json|markdown)\n", *format)
		return 2
	}
	return 0
}

func cmdIngest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inPath := fs.String("in", "", "path to NDJSON telemetry file (if omitted, generates synthetic shift)")
	mbPath := fs.String("mass-balance", "", "optional path to JSON MassBalanceInput file")
	scenario := fs.String("scenario", string(sim.ScenarioFaultShift), "synthetic scenario when --in is omitted: nominal|fault_shift|outage_storm|smelter_upset")
	seed := fs.Int64("seed", 42, "deterministic simulation seed")
	ticks := fs.Int("ticks", 30, "simulation ticks per asset")
	runID := fs.String("run-id", "", "optional explicit run_id")
	dataDir := fs.String("data-dir", ".bijih", "directory for persisted runs and WAL")
	format := fs.String("format", "text", "output format: text|json|markdown|handover|csv|sarif")
	outPath := fs.String("out", "", "optional output file path")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var pipeIn PipelineInput
	pipeIn.RunID = *runID
	pipeIn.Seed = *seed
	pipeIn.WALDir = filepath.Join(*dataDir, "wal")

	if *inPath != "" {
		f, err := os.Open(*inPath)
		if err != nil {
			fmt.Fprintf(stderr, "open input file: %v\n", err)
			return 1
		}
		frames, err := spool.ReadNDJSON(f)
		_ = f.Close()
		if err != nil {
			fmt.Fprintf(stderr, "parse NDJSON telemetry: %v\n", err)
			return 1
		}
		defaultCatalog := sim.DefaultAssets()
		catalogByID := make(map[string]domain.Asset, len(defaultCatalog))
		for _, a := range defaultCatalog {
			catalogByID[a.ID] = a
		}
		for i := range frames {
			if meta, ok := catalogByID[frames[i].AssetID]; ok {
				if frames[i].AssetKind == "" {
					frames[i].AssetKind = meta.Kind
				}
				if frames[i].Zone == "" {
					frames[i].Zone = meta.Zone
				}
			}
		}
		pipeIn.Scenario = "ndjson_ingest"
		pipeIn.Assets = assetsForFrames(frames, defaultCatalog)
		pipeIn.Frames = frames
		pipeIn.ExpectAllAssets = false
	} else {
		sc, err := parseScenario(*scenario)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 2
		}
		ds := sim.GenerateShift(*seed, sc, *ticks)
		pipeIn.ShiftID = ds.ShiftID
		pipeIn.Scenario = string(ds.Scenario)
		pipeIn.Assets = ds.Assets
		pipeIn.Frames = ds.Frames
		pipeIn.ExpectAllAssets = true
		mb := ds.MassBalance
		pipeIn.MassBalance = &mb
	}

	if *mbPath != "" {
		raw, err := os.ReadFile(*mbPath)
		if err != nil {
			fmt.Fprintf(stderr, "read mass-balance json: %v\n", err)
			return 1
		}
		var mb domain.MassBalanceInput
		if err := json.Unmarshal(raw, &mb); err != nil {
			fmt.Fprintf(stderr, "parse mass-balance json: %v\n", err)
			return 1
		}
		pipeIn.MassBalance = &mb
	}

	run, err := EvaluateAndSpool(pipeIn)
	if err != nil {
		fmt.Fprintf(stderr, "ingest failed: %v\n", err)
		return 1
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "open store: %v\n", err)
		return 1
	}
	if err := st.SaveRun(run); err != nil {
		fmt.Fprintf(stderr, "save run: %v\n", err)
		return 1
	}

	return writeFormattedRun(run, *format, *outPath, stdout, stderr)
}

func cmdReconcile(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reconcile", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inPath := fs.String("in", "", "optional JSON file containing MassBalanceInput")
	scenario := fs.String("scenario", string(sim.ScenarioFaultShift), "synthetic scenario when --in is omitted: nominal|fault_shift|outage_storm|smelter_upset")
	seed := fs.Int64("seed", 42, "simulation seed")
	format := fs.String("format", "text", "output format: text|json")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var input domain.MassBalanceInput
	if *inPath != "" {
		raw, err := os.ReadFile(*inPath)
		if err != nil {
			fmt.Fprintf(stderr, "read input: %v\n", err)
			return 1
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			fmt.Fprintf(stderr, "parse json: %v\n", err)
			return 1
		}
	} else {
		sc, err := parseScenario(*scenario)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 2
		}
		input = sim.GenerateShift(*seed, sc, 30).MassBalance
	}

	rep, err := reconcile.Reconcile(input)
	if err != nil {
		fmt.Fprintf(stderr, "reconcile error: %v\n", err)
		return 1
	}

	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "json":
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "marshal json: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(raw))
		return 0
	case "text", "":
	default:
		fmt.Fprintf(stderr, "unsupported format %q (expected text|json)\n", *format)
		return 2
	}

	fmt.Fprintf(stdout, "Metallurgical & Haulage Reconciliation — %s\n", rep.ShiftID)
	fmt.Fprintf(stdout, "  Balanced              : %v\n", rep.Balanced)
	fmt.Fprintf(stdout, "  Pit Dispatch Ore      : %d kg\n", rep.PitDispatchOreKg)
	fmt.Fprintf(stdout, "  Crusher Belt Scale    : %d kg (variance %d kg / %.2f%%)\n",
		rep.CrusherBeltScaleOreKg, rep.HaulageVarianceKg, domain.BpsToPercent(rep.HaulageVarianceBps))
	fmt.Fprintf(stdout, "  Feed Cu (exact)       : %d mg (%.3f t)\n", rep.FeedCuMg, float64(rep.FeedCuMg)/1e9)
	fmt.Fprintf(stdout, "  Concentrate Cu        : %d mg (%.3f t)\n", rep.ConcentrateCuMg, float64(rep.ConcentrateCuMg)/1e9)
	fmt.Fprintf(stdout, "  Tailing Cu            : %d mg (%.3f t)\n", rep.TailingCuMg, float64(rep.TailingCuMg)/1e9)
	fmt.Fprintf(stdout, "  Unaccounted Cu        : %d mg (closure error %.2f%%)\n",
		rep.UnaccountedCuMg, domain.BpsToPercent(rep.ClosureErrorBps))
	fmt.Fprintf(stdout, "  Cu Recovery           : %.2f%% (target %.2f%%)\n",
		domain.BpsToPercent(rep.CuRecoveryBps), domain.BpsToPercent(rep.TargetRecoveryBps))
	fmt.Fprintf(stdout, "  Smelter Cathode Recov : %.2f%%\n", domain.BpsToPercent(rep.SmelterRecoveryBps))
	fmt.Fprintf(stdout, "  Fleet Fuel Intensity  : %.2f L/kt-km (baseline %.2f, drift %+.2f%%)\n",
		domain.BpsToPercent(rep.FuelLPerKtKmBps), domain.BpsToPercent(rep.BaselineFuelLPerKtKmBps), domain.BpsToPercent(rep.FuelDriftBps))
	fmt.Fprintf(stdout, "  Reconciliation Alerts : %d\n", len(rep.Alerts))
	for _, a := range rep.Alerts {
		fmt.Fprintf(stdout, "    - [%s] %s: %s\n", a.Severity, a.RuleID, a.Message)
	}
	return 0
}

func cmdWorkOrder(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: bijih workorder <list|approve|dispatch|replay-dlq|close|reject|export> [flags]")
		return 2
	}
	action := strings.ToLower(args[0])
	fs := flag.NewFlagSet("workorder "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", ".bijih", "store directory")
	runID := fs.String("run", "", "run_id (defaults to latest run)")
	orderID := fs.String("id", "", "work order ID")
	actor := fs.String("actor", "maintenance-planner", "actor recorded in SHA-256 audit log")
	role := fs.String("role", "", "actor role recorded in SHA-256 audit log")
	note := fs.String("note", "", "decision note")
	format := fs.String("format", "odata", "export format: odata|csv|json")
	outPath := fs.String("out", "", "optional output file path")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "open store: %v\n", err)
		return 1
	}

	run, err := resolveRun(st, *runID)
	if err != nil {
		fmt.Fprintf(stderr, "resolve run: %v\n", err)
		return 1
	}

	switch action {
	case "list":
		fmt.Fprintf(stdout, "Work Orders for run %s (%d total, audit_chain_valid=%v):\n",
			run.RunID, len(run.WorkOrders), run.AuditChainValid)
		for _, wo := range run.WorkOrders {
			fmt.Fprintf(stdout, "  %s | P%d | %-10s | %-3s | %-10s | %-20s | %s\n",
				wo.ID, wo.Priority, wo.Status, wo.NotificationType, wo.AssetID, wo.FunctionalLocation, wo.Summary)
		}
		return 0
	case "approve", "dispatch", "replay-dlq", "replay_dlq", "close", "reject":
		if strings.TrimSpace(*orderID) == "" {
			fmt.Fprintln(stderr, "--id is required for work order transition")
			return 2
		}
		wo, err := ApplyWorkOrderActionWithSAP(context.Background(), st, nil, run.RunID, *orderID, action, *actor, *role, *note, time.Now().UTC(), nil)
		if err != nil {
			fmt.Fprintf(stderr, "transition failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Work order %s -> %s (ERP=%s, actor=%s)\n",
			wo.ID, wo.Status, wo.ExternalERPOrderID, *actor)
		return 0
	case "export":
		var payload []byte
		switch strings.ToLower(*format) {
		case "odata":
			payload, err = erp.ExportSAPODataJSON(run.WorkOrders)
		case "csv":
			payload, err = erp.ExportSafeCSV(run.WorkOrders)
		case "json":
			payload, err = json.MarshalIndent(run.WorkOrders, "", "  ")
		default:
			fmt.Fprintf(stderr, "unsupported export format %q (expected odata|csv|json)\n", *format)
			return 2
		}
		if err != nil {
			fmt.Fprintf(stderr, "export work orders: %v\n", err)
			return 1
		}
		if err := writeOutput(payload, *outPath, stdout); err != nil {
			fmt.Fprintf(stderr, "write output: %v\n", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown workorder action %q\n", action)
		return 2
	}
}

func cmdReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", ".bijih", "store directory")
	runID := fs.String("run", "", "run_id (defaults to latest)")
	format := fs.String("format", "text", "format: text|json|markdown|handover|csv|sarif")
	outPath := fs.String("out", "", "optional output file path")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "open store: %v\n", err)
		return 1
	}
	run, err := resolveRun(st, *runID)
	if err != nil {
		fmt.Fprintf(stderr, "resolve run: %v\n", err)
		return 1
	}
	return writeFormattedRun(run, *format, *outPath, stdout, stderr)
}

func cmdDiff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", ".bijih", "store directory")
	baseRef := fs.String("base", "", "baseline run_id or JSON snapshot path")
	candRef := fs.String("cand", "", "candidate run_id or JSON snapshot path")
	format := fs.String("format", "text", "output format: text|json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *baseRef == "" || *candRef == "" {
		fmt.Fprintln(stderr, "both --base and --cand are required")
		return 2
	}

	st, err := store.Open(*dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "open store: %v\n", err)
		return 1
	}
	baseRun, err := loadRunRef(st, *baseRef)
	if err != nil {
		fmt.Fprintf(stderr, "load baseline: %v\n", err)
		return 1
	}
	candRun, err := loadRunRef(st, *candRef)
	if err != nil {
		fmt.Fprintf(stderr, "load candidate: %v\n", err)
		return 1
	}

	diffRep := report.DiffRuns(baseRun, candRun)
	var out []byte
	if strings.EqualFold(*format, "json") {
		out, err = report.FormatDiffJSON(diffRep)
	} else {
		out, err = report.FormatDiffText(diffRep)
	}
	if err != nil {
		fmt.Fprintf(stderr, "format diff: %v\n", err)
		return 1
	}
	fmt.Fprint(stdout, string(out))
	if diffRep.Regressed {
		return 1
	}
	return 0
}

func cmdRules(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "format: text|json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cat := rules.Catalog()
	if strings.EqualFold(*format, "json") {
		raw, err := json.MarshalIndent(cat, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "marshal catalog: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(raw))
		return 0
	}
	fmt.Fprintf(stdout, "%-9s | %-8s | %-28s | %-3s | %-9s | %s\n",
		"RULE", "SEVERITY", "CATEGORY", "SAP", "DAMAGE", "TITLE")
	fmt.Fprintln(stdout, strings.Repeat("-", 105))
	for _, r := range cat {
		fmt.Fprintf(stdout, "%-9s | %-8s | %-28s | %-3s | %-9s | %s\n",
			r.ID, r.Severity, r.Category, r.SAPNotifType, r.SAPDamageCode, r.Title)
	}
	return 0
}

func cmdBench(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	def := bench.DefaultConfig()
	frames := fs.Int("frames", def.IngestFrames, "unique frames for ingest+WAL+rules benchmark")
	recovery := fs.Int("recovery", def.RecoveryFrames, "frames for crash torn-write recovery benchmark")
	reconcileIters := fs.Int("reconcile", def.ReconcileIters, "iterations for integer mass-balance benchmark")
	seeds := fs.Int("seeds", def.EvalSeeds, "number of seeds for nominal/fault evaluation")
	outPath := fs.String("out", "", "optional path to write Markdown report (e.g. bench/REPORT.md)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	res, err := bench.Run(bench.Config{
		IngestFrames:   *frames,
		RecoveryFrames: *recovery,
		ReconcileIters: *reconcileIters,
		EvalSeeds:      *seeds,
	})
	if err != nil {
		fmt.Fprintf(stderr, "benchmark failed: %v\n", err)
		return 1
	}
	md := bench.RenderMarkdown(res)
	if *outPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			fmt.Fprintf(stderr, "create output dir: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*outPath, []byte(md), 0o644); err != nil {
			fmt.Fprintf(stderr, "write report: %v\n", err)
			return 1
		}
	}
	fmt.Fprint(stdout, md)
	return 0
}

func cmdServe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address (defaults to loopback 127.0.0.1:8080)")
	dataDir := fs.String("data-dir", ".bijih", "store directory")
	seedDemo := fs.Bool("seed-demo", true, "seed nominal + fault shift runs automatically when store is empty")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	st, err := store.Open(*dataDir)
	if err != nil {
		logger.Error("open store failed", "data_dir", *dataDir, "err", err)
		return 1
	}

	if *seedDemo {
		existing, err := st.ListRuns()
		if err == nil && len(existing) == 0 {
			now := time.Now().UTC()
			for i, sc := range []sim.Scenario{sim.ScenarioNominal, sim.ScenarioFaultShift, sim.ScenarioSmelterUpset} {
				ds := sim.GenerateShift(42, sc, 30)
				run, err := EvaluateAndSpool(PipelineInput{
					RunID:           fmt.Sprintf("seed-%s", strings.ReplaceAll(string(sc), "_", "-")),
					ShiftID:         ds.ShiftID,
					Scenario:        string(sc),
					Seed:            42,
					Assets:          ds.Assets,
					Frames:          ds.Frames,
					MassBalance:     &ds.MassBalance,
					WALDir:          filepath.Join(*dataDir, "wal"),
					SimulateTornWAL: sc == sim.ScenarioFaultShift,
					ExpectAllAssets: true,
					Now:             now.Add(time.Duration(i) * time.Minute),
				})
				if err == nil {
					if saveErr := st.SaveRun(run); saveErr != nil {
						logger.Warn("seed run save failed", "run_id", run.RunID, "err", saveErr)
					}
				} else {
					logger.Warn("seed run evaluation failed", "scenario", sc, "err", err)
				}
			}
		}
	}

	sap := erp.NewMockSAPServer()
	gw, err := gateway.New(*dataDir, st, sap, logger)
	if err != nil {
		logger.Error("open live gateway failed", "data_dir", *dataDir, "err", err)
		return 1
	}
	defer func() { _ = gw.Close() }()

	defaultAssets := sim.DefaultAssets()
	assetByID := make(map[string]domain.Asset, len(defaultAssets))
	for _, a := range defaultAssets {
		assetByID[a.ID] = a
	}

	onWOV2 := func(reqCtx context.Context, runID, orderID, action, actor, role, note string, onProgress func(erp.DeliveryProgress)) (domain.WorkOrder, error) {
		wo, err := ApplyWorkOrderActionWithSAP(reqCtx, st, sap, runID, orderID, action, actor, role, note, time.Now().UTC(), onProgress)
		if err != nil {
			logger.Warn("workorder action failed", "run_id", runID, "order_id", orderID, "action", action, "actor", actor, "role", role, "err", err)
			return domain.WorkOrder{}, err
		}
		logger.Info("workorder action applied", "run_id", runID, "order_id", orderID, "action", action, "actor", actor, "role", role, "status", wo.Status, "erp_id", wo.ExternalERPOrderID)
		return wo, nil
	}

	srv := ui.NewServerWithDeps(ui.ServerDeps{
		Store:   st,
		Catalog: rules.Catalog(),
		Gateway: gw,
		SAP:     sap,
		Logger:  logger,
		OnWorkOrder: func(runID, orderID, action, actor, note string) (domain.WorkOrder, error) {
			return onWOV2(context.Background(), runID, orderID, action, actor, "", note, nil)
		},
		OnWorkOrderV2: onWOV2,
		OnSimulate: func(scenario, runID string, seed int64, tornWAL bool) (domain.ShiftRun, error) {
			if strings.TrimSpace(scenario) == "" {
				scenario = string(sim.ScenarioFaultShift)
			}
			sc, err := parseScenario(scenario)
			if err != nil {
				return domain.ShiftRun{}, err
			}
			ds := sim.GenerateShift(seed, sc, 30)
			run, err := EvaluateAndSpool(PipelineInput{
				RunID:           runID,
				ShiftID:         ds.ShiftID,
				Scenario:        string(sc),
				Seed:            seed,
				Assets:          ds.Assets,
				Frames:          ds.Frames,
				MassBalance:     &ds.MassBalance,
				WALDir:          filepath.Join(*dataDir, "wal"),
				SimulateTornWAL: tornWAL,
				ExpectAllAssets: true,
				Now:             time.Now().UTC(),
			})
			if err != nil {
				return domain.ShiftRun{}, err
			}
			if err := st.SaveRun(run); err != nil {
				return domain.ShiftRun{}, err
			}
			return run, nil
		},
		OnUpload: func(format string, body []byte, filename string) (domain.ShiftRun, error) {
			var (
				frames []domain.TelemetryFrame
				err    error
			)
			switch strings.ToLower(strings.TrimSpace(format)) {
			case "csv":
				frames, err = spool.ParseCSV(bytes.NewReader(body))
			case "ndjson":
				frames, err = spool.ReadNDJSON(bytes.NewReader(body))
			default:
				return domain.ShiftRun{}, fmt.Errorf("unsupported upload format %q (expected csv|ndjson)", format)
			}
			if err != nil {
				return domain.ShiftRun{}, err
			}
			if len(frames) == 0 {
				return domain.ShiftRun{}, errors.New("uploaded file contains no telemetry frames")
			}
			for i := range frames {
				if meta, ok := assetByID[frames[i].AssetID]; ok {
					if frames[i].AssetKind == "" {
						frames[i].AssetKind = meta.Kind
					}
					if frames[i].Zone == "" {
						frames[i].Zone = meta.Zone
					}
				}
			}
			shiftID := frames[0].ShiftID
			if shiftID == "" {
				shiftID = "UPLOAD-SHIFT"
			}
			scenario := "upload_" + strings.ToLower(strings.TrimSpace(format))
			run, err := EvaluateAndSpool(PipelineInput{
				ShiftID:         shiftID,
				Scenario:        scenario,
				Assets:          assetsForFrames(frames, defaultAssets),
				Frames:          frames,
				WALDir:          filepath.Join(*dataDir, "wal"),
				ExpectAllAssets: false,
				Now:             time.Now().UTC(),
			})
			if err != nil {
				return domain.ShiftRun{}, err
			}
			if err := st.SaveRun(run); err != nil {
				return domain.ShiftRun{}, err
			}
			logger.Info("telemetry upload evaluated", "run_id", run.RunID, "format", format, "filename", filename, "frames", len(frames))
			return run, nil
		},
	})
	defer srv.Wait()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		logger.Error("listen failed", "addr", *addr, "err", err)
		return 1
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveExited := make(chan struct{})
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		select {
		case <-sigCtx.Done():
			logger.Info("shutting down server")
			// Close gateway first so /api/live/stream SSE subscribers unblock immediately.
			_ = gw.Close()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := httpSrv.Shutdown(shutdownCtx); err != nil {
				logger.Warn("http server shutdown error", "err", err)
			}
			if err := srv.Shutdown(shutdownCtx); err != nil {
				logger.Warn("ui server shutdown drain error", "err", err)
			}
		case <-serveExited:
		}
	}()

	logger.Info("Bijih Operations Console listening", "addr", ln.Addr().String(), "data_dir", *dataDir)
	fmt.Fprintf(stdout, "Bijih Operations Console listening on http://%s (data-dir=%s)\n", ln.Addr().String(), *dataDir)
	serveErr := httpSrv.Serve(ln)
	close(serveExited)
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		<-shutdownDone
		_ = gw.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = srv.Shutdown(shutdownCtx)
		cancel()
		logger.Error("server error", "err", serveErr)
		return 1
	}
	<-shutdownDone
	return 0
}

func cmdHealthcheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("url", "http://127.0.0.1:8080/healthz", "health endpoint URL")
	timeout := fs.Duration("timeout", 3*time.Second, "HTTP probe timeout")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	client := &http.Client{Timeout: *timeout}
	resp, err := client.Get(*target)
	if err != nil {
		fmt.Fprintf(stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "healthcheck returned HTTP %d\n", resp.StatusCode)
		return 1
	}
	fmt.Fprintln(stdout, "ok")
	return 0
}

func parseScenario(s string) (sim.Scenario, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(sim.ScenarioNominal):
		return sim.ScenarioNominal, nil
	case string(sim.ScenarioFaultShift):
		return sim.ScenarioFaultShift, nil
	case string(sim.ScenarioOutageStorm):
		return sim.ScenarioOutageStorm, nil
	case string(sim.ScenarioSmelterUpset):
		return sim.ScenarioSmelterUpset, nil
	default:
		return "", fmt.Errorf("unknown scenario %q (expected nominal|fault_shift|outage_storm|smelter_upset)", s)
	}
}

func resolveRun(st *store.Store, runID string) (domain.ShiftRun, error) {
	if strings.TrimSpace(runID) == "" {
		return st.LatestRun()
	}
	return st.GetRun(runID)
}

func loadRunRef(st *store.Store, ref string) (domain.ShiftRun, error) {
	if info, err := os.Stat(ref); err == nil && !info.IsDir() {
		raw, err := os.ReadFile(ref)
		if err != nil {
			return domain.ShiftRun{}, err
		}
		var run domain.ShiftRun
		if err := json.Unmarshal(raw, &run); err != nil {
			return domain.ShiftRun{}, err
		}
		return run, nil
	}
	return st.GetRun(ref)
}

func writeFormattedRun(run domain.ShiftRun, format, outPath string, stdout, stderr io.Writer) int {
	var (
		out []byte
		err error
	)
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "text", "":
		out, err = report.FormatText(run)
	case "json":
		out, err = report.FormatJSON(run)
	case "markdown", "md":
		out, err = report.FormatMarkdown(run)
	case "handover":
		out, err = report.FormatHandover(run)
	case "csv":
		out, err = report.FormatCSV(run)
	case "sarif":
		out, err = report.FormatSARIF(run, rules.Catalog())
	default:
		fmt.Fprintf(stderr, "unsupported format %q (expected text|json|markdown|handover|csv|sarif)\n", format)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "format report: %v\n", err)
		return 1
	}
	if err := writeOutput(out, outPath, stdout); err != nil {
		fmt.Fprintf(stderr, "write output: %v\n", err)
		return 1
	}
	return 0
}

func writeOutput(data []byte, outPath string, stdout io.Writer) error {
	if strings.TrimSpace(outPath) == "" {
		_, err := stdout.Write(data)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(outPath, data, 0o644)
}
