package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/reconcile"
	"github.com/AriesDjae/bijih/internal/rules"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
	"github.com/AriesDjae/bijih/internal/store"
)

// PipelineInput configures a deterministic shift evaluation run.
type PipelineInput struct {
	RunID           string
	ShiftID         string
	Scenario        string
	Seed            int64
	Assets          []domain.Asset
	Frames          []domain.TelemetryFrame
	MassBalance     *domain.MassBalanceInput
	WALDir          string
	SimulateTornWAL bool
	ExpectAllAssets bool
	Now             time.Time
}

// EvaluateAndSpool runs the full OT-to-IT pipeline:
// CRC32C WAL spool -> optional torn-write crash recovery -> idempotent replay ->
// BIJIH001-BIJIH012 evaluation -> exact integer mass balance (BIJIH013-BIJIH016) ->
// SAP PM work-order outbox & SHA-256 audit chain verification.
func EvaluateAndSpool(in PipelineInput) (domain.ShiftRun, error) {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	assets := in.Assets
	if len(assets) == 0 {
		assets = sim.DefaultAssets()
	}
	shiftID := in.ShiftID
	if shiftID == "" && len(in.Frames) > 0 {
		shiftID = in.Frames[0].ShiftID
	}
	if shiftID == "" {
		shiftID = fmt.Sprintf("SHIFT-%s", now.Format("20060102-150405"))
	}
	runID := strings.TrimSpace(in.RunID)
	if runID == "" {
		scenarioSlug := sanitizeScenarioSlug(in.Scenario)
		runID = fmt.Sprintf("%s-%s", scenarioSlug, domain.DeterministicID("run", shiftID, in.Scenario, fmt.Sprintf("%d", in.Seed), now.Format(time.RFC3339Nano))[4:])
	}
	safeRunID, err := store.SanitizeRunID(runID)
	if err != nil {
		return domain.ShiftRun{}, fmt.Errorf("invalid run_id: %w", err)
	}
	runID = safeRunID

	walDir := in.WALDir
	cleanupWAL := false
	if walDir == "" {
		tmp, err := os.MkdirTemp("", "bijih-wal-*")
		if err != nil {
			return domain.ShiftRun{}, fmt.Errorf("create temp wal dir: %w", err)
		}
		walDir = tmp
		cleanupWAL = true
	} else {
		if err := os.MkdirAll(walDir, 0o755); err != nil {
			return domain.ShiftRun{}, fmt.Errorf("create wal dir: %w", err)
		}
	}
	if cleanupWAL {
		defer os.RemoveAll(walDir)
	}

	walPath := filepath.Join(walDir, runID+".wal")
	if err := os.Remove(walPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.ShiftRun{}, fmt.Errorf("reset existing wal spool: %w", err)
	}
	sp, _, err := spool.Open(walPath)
	if err != nil {
		return domain.ShiftRun{}, fmt.Errorf("open wal spool: %w", err)
	}
	ingestStats, err := sp.AppendBatch(in.Frames)
	if err != nil {
		_ = sp.Close()
		return domain.ShiftRun{}, fmt.Errorf("spool append batch: %w", err)
	}
	if err := sp.Close(); err != nil {
		return domain.ShiftRun{}, fmt.Errorf("close wal spool: %w", err)
	}

	if in.SimulateTornWAL {
		f, err := os.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return domain.ShiftRun{}, fmt.Errorf("inject simulated torn tail: %w", err)
		}
		_, _ = f.Write([]byte("BJH1\x00\x00\x00\x40\xba\xad\xf0\x0d{\"event_id\":\"partial-crash"))
		_ = f.Close()
	}

	reopened, recStats, err := spool.Open(walPath)
	if err != nil {
		return domain.ShiftRun{}, fmt.Errorf("reopen wal spool: %w", err)
	}
	replayed := make([]domain.TelemetryFrame, 0, recStats.FramesAccepted)
	if err := reopened.Replay(func(f domain.TelemetryFrame) error {
		replayed = append(replayed, f)
		return nil
	}); err != nil {
		_ = reopened.Close()
		return domain.ShiftRun{}, fmt.Errorf("replay wal spool: %w", err)
	}
	_ = reopened.Close()

	ingestStats.CorruptFramesTrunc = recStats.CorruptFramesTrunc
	ingestStats.WALBytes = recStats.WALBytes

	engine := rules.NewEngine(assets)
	alerts, assetSummaries, telemetrySeries := engine.EvaluateStreamWithOptions(
		replayed,
		ingestStats.DuplicatesDropped,
		ingestStats.DuplicatesByAsset,
		rules.EvaluateOptions{ExpectAllAssets: in.ExpectAllAssets},
	)

	var reconReport *domain.MassBalanceReport
	if in.MassBalance != nil {
		mb, err := reconcile.Reconcile(*in.MassBalance)
		if err != nil {
			return domain.ShiftRun{}, fmt.Errorf("reconcile mass balance: %w", err)
		}
		reconReport = &mb
		alerts = append(alerts, mb.Alerts...)
		assetSummaries = rules.ApplyAlertsToAssetSummaries(assetSummaries, mb.Alerts)
	}

	slices.SortFunc(alerts, func(a, b domain.Alert) int {
		if r := domain.SeverityRank(b.Severity) - domain.SeverityRank(a.Severity); r != 0 {
			return r
		}
		if !a.Timestamp.Equal(b.Timestamp) {
			if a.Timestamp.Before(b.Timestamp) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})

	outbox := erp.NewOutbox()
	outbox.SyncFromAlerts(alerts, now)
	auditLog := outbox.AuditLog()
	chainValid, err := erp.VerifyAuditChain(auditLog)
	if err != nil {
		chainValid = false
	}

	run := domain.ShiftRun{
		RunID:           runID,
		ShiftID:         shiftID,
		Scenario:        in.Scenario,
		Seed:            in.Seed,
		CreatedAt:       now,
		HealthScore:     domain.ComputeHealthScore(alerts),
		Ingest:          ingestStats,
		Assets:          assetSummaries,
		Alerts:          alerts,
		WorkOrders:      outbox.List(),
		Reconciliation:  reconReport,
		TelemetrySeries: telemetrySeries,
		AuditLog:        auditLog,
		AuditChainValid: chainValid,
	}
	verdict := domain.BuildShiftVerdict(run)
	run.Verdict = &verdict
	return run, nil
}

// ApplyWorkOrderAction executes an audited SAP PM work-order transition inside the store.
func ApplyWorkOrderAction(st *store.Store, runID, orderID, action, actor, note string, now time.Time) (domain.WorkOrder, error) {
	return ApplyWorkOrderActionWithSAP(context.Background(), st, nil, runID, orderID, action, actor, "", note, now, nil)
}

// ApplyWorkOrderActionWithSAP executes an audited SAP PM work-order transition with role attribution,
// P1 Separation of Duties, and Mock SAP S/4HANA OData delivery/DLQ replay support.
func ApplyWorkOrderActionWithSAP(
	ctx context.Context,
	st *store.Store,
	sap *erp.MockSAPServer,
	runID, orderID, action, actor, role, note string,
	now time.Time,
	onProgress func(erp.DeliveryProgress),
) (domain.WorkOrder, error) {
	if strings.TrimSpace(actor) == "" {
		actor = "shift-supervisor"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var updated domain.WorkOrder
	_, err := st.UpdateRun(runID, func(run *domain.ShiftRun) error {
		ob := erp.LoadOutbox(run.WorkOrders, run.AuditLog)
		var (
			wo  domain.WorkOrder
			err error
		)
		switch strings.ToLower(strings.TrimSpace(action)) {
		case "approve":
			wo, err = ob.ApproveWithRole(orderID, actor, role, note, now)
		case "dispatch":
			wo, err = ob.DispatchToSAP(ctx, orderID, actor, role, note, now, sap, onProgress)
		case "replay_dlq", "replay-dlq":
			wo, err = ob.ReplayDLQ(ctx, orderID, actor, role, note, now, sap, onProgress)
		case "close":
			wo, err = ob.CloseWithRole(orderID, actor, role, note, now)
		case "reject":
			wo, err = ob.RejectWithRole(orderID, actor, role, note, now)
		default:
			return fmt.Errorf("invalid work-order action %q (expected approve, dispatch, replay_dlq, close, or reject)", action)
		}
		if err != nil {
			return err
		}
		updated = wo
		run.WorkOrders = ob.List()
		run.AuditLog = ob.AuditLog()
		valid, vErr := erp.VerifyAuditChain(run.AuditLog)
		run.AuditChainValid = vErr == nil && valid
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.WorkOrder{}, err
		}
		return domain.WorkOrder{}, err
	}
	return updated, nil
}

func sanitizeScenarioSlug(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw) && b.Len() < 24; i++ {
		c := raw[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
		case c == '_' || c == '-':
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "ingest"
	}
	return strings.ToLower(slug)
}
