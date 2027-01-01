package gateway

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/store"
)

func newTestGateway(t *testing.T) (*Gateway, *store.Store, *erp.MockSAPServer, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	sap := erp.NewMockSAPServer()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	gw, err := New(dir, st, sap, logger)
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	t.Cleanup(func() { _ = gw.Close() })
	return gw, st, sap, dir
}

func waitForEvent(t *testing.T, ch <-chan LiveEvent, wantType string, timeout time.Duration) LiveEvent {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("subscriber channel closed before receiving %q", wantType)
			}
			if ev.Type == wantType {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event %q", wantType)
		}
	}
}

func hasRule(alerts []domain.Alert, ruleID string) bool {
	for _, a := range alerts {
		if a.RuleID == ruleID {
			return true
		}
	}
	return false
}

func TestGatewayLTECutBufferFlushAndDedup(t *testing.T) {
	gw, st, _, dir := newTestGateway(t)
	ch, unsub := gw.Subscribe()
	defer unsub()

	ds := sim.GenerateShift(42, sim.ScenarioNominal, 1) // 13 frames
	if len(ds.Frames) != 13 {
		t.Fatalf("expected 13 frames for 1 tick, got %d", len(ds.Frames))
	}

	state := gw.SetLTECut(true)
	if !state.LTECut {
		t.Fatalf("expected LTECut=true")
	}
	waitForEvent(t, ch, "chaos_state", time.Second)

	state, err := gw.IngestFrames(ds.Frames)
	if err != nil {
		t.Fatalf("IngestFrames during LTE cut: %v", err)
	}
	if state.EdgeBuffered != 13 || state.HQAccepted != 0 || state.WALBytes <= 0 {
		t.Fatalf("unexpected state during LTE cut: %+v", state)
	}
	waitForEvent(t, ch, "wal_buffered", time.Second)

	if _, err := os.Stat(filepath.Join(dir, "wal", "live.wal")); err != nil {
		t.Fatalf("expected live.wal to exist: %v", err)
	}

	// Flush must restore link, replay up to 4 duplicates through WAL, and merge all 13 frames to HQ.
	flushed, err := gw.FlushEdgeBuffer()
	if err != nil {
		t.Fatalf("FlushEdgeBuffer: %v", err)
	}
	if flushed.LTECut {
		t.Fatalf("expected LTECut=false after flush")
	}
	if flushed.EdgeBuffered != 0 || flushed.HQAccepted != 13 {
		t.Fatalf("unexpected post-flush counts: buffered=%d hq=%d", flushed.EdgeBuffered, flushed.HQAccepted)
	}
	if flushed.DuplicatesDropped != 4 {
		t.Fatalf("expected 4 replayed duplicates dropped, got %d", flushed.DuplicatesDropped)
	}
	ev := waitForEvent(t, ch, "wal_flushed", time.Second)
	if !strings.Contains(ev.Headline, "13") || !strings.Contains(ev.Headline, "4") {
		t.Fatalf("expected wal_flushed headline to include recovered & dup counts, got %q", ev.Headline)
	}

	run, err := st.GetRun(LiveRunID)
	if err != nil {
		t.Fatalf("expected persisted %s run: %v", LiveRunID, err)
	}
	if run.Ingest.DuplicatesDropped != 4 || run.Verdict == nil || len(run.TelemetrySeries) == 0 {
		t.Fatalf("unexpected persisted live run: dups=%d verdict=%v series=%d",
			run.Ingest.DuplicatesDropped, run.Verdict, len(run.TelemetrySeries))
	}
}

func TestGatewayPreservesWorkOrderDecisionsAcrossIngest(t *testing.T) {
	gw, st, _, _ := newTestGateway(t)

	if _, err := gw.InjectLiveFault("coolant_spike"); err != nil {
		t.Fatalf("InjectLiveFault: %v", err)
	}
	run, err := st.GetRun(LiveRunID)
	if err != nil {
		t.Fatalf("get live run: %v", err)
	}
	if !hasRule(run.Alerts, "BIJIH006") || len(run.WorkOrders) == 0 {
		t.Fatalf("expected BIJIH006 alert & draft work order, got alerts=%d wos=%d", len(run.Alerts), len(run.WorkOrders))
	}

	woID := run.WorkOrders[0].ID
	ob := erp.LoadOutbox(run.WorkOrders, run.AuditLog)
	if _, err := ob.ApproveWithRole(woID, "shift-boss", "K3 Supervisor", "Verified coolant spike", time.Now().UTC()); err != nil {
		t.Fatalf("approve WO: %v", err)
	}
	run.WorkOrders = ob.List()
	run.AuditLog = ob.AuditLog()
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("save approved run: %v", err)
	}
	auditLen := len(run.AuditLog)

	// Subsequent burst must preserve approval and audit trail.
	if _, err := gw.SendLiveBurst(sim.ScenarioNominal, 9); err != nil {
		t.Fatalf("SendLiveBurst: %v", err)
	}
	after, err := st.GetRun(LiveRunID)
	if err != nil {
		t.Fatalf("reload live run: %v", err)
	}
	found := false
	for _, wo := range after.WorkOrders {
		if wo.ID == woID {
			found = true
			if wo.Status != domain.WorkOrderApproved || wo.ApprovedBy != "shift-boss" {
				t.Fatalf("work order decision lost: %+v", wo)
			}
		}
	}
	if !found {
		t.Fatalf("work order %s disappeared after ingest", woID)
	}
	if len(after.AuditLog) < auditLen || !after.AuditChainValid {
		t.Fatalf("audit chain degraded: len=%d (prev %d) valid=%v", len(after.AuditLog), auditLen, after.AuditChainValid)
	}
}

func TestGatewayTornWALAndRestartRecovery(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	gw, err := New(dir, st, erp.NewMockSAPServer(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ch, unsub := gw.Subscribe()
	defer unsub()

	ds := sim.GenerateShift(7, sim.ScenarioNominal, 2) // 26 frames
	if _, err := gw.IngestFrames(ds.Frames); err != nil {
		t.Fatalf("IngestFrames: %v", err)
	}

	res, err := gw.InjectTornWAL()
	if err != nil {
		t.Fatalf("InjectTornWAL: %v", err)
	}
	if res.CorruptTruncated != 1 || res.FramesRecovered != 26 || res.BytesBefore != res.BytesAfter {
		t.Fatalf("unexpected torn WAL recovery result: %+v", res)
	}
	waitForEvent(t, ch, "torn_wal_recovered", time.Second)
	if err := gw.Close(); err != nil {
		t.Fatalf("close gateway: %v", err)
	}

	// Reopen gateway on same dataDir and verify recovered state.
	gw2, err := New(dir, st, erp.NewMockSAPServer(), nil)
	if err != nil {
		t.Fatalf("reopen gateway: %v", err)
	}
	defer func() { _ = gw2.Close() }()
	state := gw2.State()
	if state.HQAccepted != 26 || state.WALBytes != res.BytesAfter {
		t.Fatalf("unexpected state after restart: %+v", state)
	}
}

func TestGatewaySAPChaosAndCounters(t *testing.T) {
	gw, _, sap, _ := newTestGateway(t)
	ch, unsub := gw.Subscribe()
	defer unsub()

	st := gw.SetSAPOutage(true)
	if !st.SAPOutage || !sap.IsOutage() {
		t.Fatalf("expected SAP outage active")
	}
	waitForEvent(t, ch, "chaos_state", time.Second)

	gw.RecordSAPRetry()
	gw.RecordSAPRetry()
	gw.RecordSAPDLQ()

	st = gw.State()
	if st.SAPRetried != 2 || st.SAPDLQ != 1 {
		t.Fatalf("unexpected SAP counters: retried=%d dlq=%d", st.SAPRetried, st.SAPDLQ)
	}
}

func TestGatewayInjectLiveFaults(t *testing.T) {
	cases := []struct {
		kind     string
		wantRule string
	}{
		{"coolant_spike", "BIJIH006"},
		{"so2_breach", "BIJIH003"},
		{"matte_overheat", "BIJIH017"},
		{"oil_collapse", "BIJIH009"},
		{"fatigue", "BIJIH001"},
		{"vibration_ramp", "BIJIH005"},
	}

	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			gw, st, _, _ := newTestGateway(t)
			if _, err := gw.InjectLiveFault(tc.kind); err != nil {
				t.Fatalf("InjectLiveFault(%q): %v", tc.kind, err)
			}
			run, err := st.GetRun(LiveRunID)
			if err != nil {
				t.Fatalf("get live run: %v", err)
			}
			if !hasRule(run.Alerts, tc.wantRule) {
				t.Fatalf("fault %q did not trigger %s; got alerts=%+v", tc.kind, tc.wantRule, run.Alerts)
			}
		})
	}

	gw, _, _, _ := newTestGateway(t)
	if _, err := gw.InjectLiveFault("invalid_fault"); err == nil {
		t.Fatalf("expected error for unknown live fault kind")
	}
}

func TestGatewayLiveSimStartStopAndSlowSubscriber(t *testing.T) {
	gw, _, _, _ := newTestGateway(t)
	slowCh, slowUnsub := gw.Subscribe()
	defer slowUnsub()
	// Flood slow subscriber buffer before subscribing ch so EmitEvent drops without blocking slowCh.
	for i := 0; i < 100; i++ {
		gw.EmitEvent(LiveEvent{Type: "burst", Headline: "flood"})
	}
	if len(slowCh) == 0 {
		t.Fatalf("expected slow subscriber buffer to contain events")
	}

	ch, unsub := gw.Subscribe()
	defer unsub()

	// Start with interval < 40ms to verify clamping to 40ms.
	state := gw.StartLiveSim(sim.ScenarioNominal, 5)
	if !state.LiveSimRunning || state.LiveSimIntervalMs != 40 || state.LiveSimScenario != string(sim.ScenarioNominal) {
		t.Fatalf("unexpected started sim state: %+v", state)
	}
	waitForEvent(t, ch, "sim_state", time.Second)
	for i := 0; i < 3; i++ {
		waitForEvent(t, ch, "tick", 3*time.Second)
	}

	stopped := gw.StopLiveSim()
	if stopped.LiveSimRunning || stopped.LiveSimTick < 3 || stopped.HQAccepted < 39 {
		t.Fatalf("unexpected stopped sim state: %+v", stopped)
	}
}

func TestGatewayConcurrentUpdateRunPreservesApproval(t *testing.T) {
	gw, st, _, _ := newTestGateway(t)

	if _, err := gw.InjectLiveFault("coolant_spike"); err != nil {
		t.Fatalf("InjectLiveFault: %v", err)
	}
	initial, err := st.GetRun(LiveRunID)
	if err != nil {
		t.Fatalf("get initial live run: %v", err)
	}
	if len(initial.WorkOrders) == 0 {
		t.Fatalf("expected at least one drafted work order")
	}
	woID := initial.WorkOrders[0].ID

	// Hammer concurrent ticks while approving the work order via store.UpdateRun.
	gw.StartLiveSim(sim.ScenarioNominal, 40)
	var wg sync.WaitGroup
	approveErr := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(50 * time.Millisecond)
		_, err := st.UpdateRun(LiveRunID, func(run *domain.ShiftRun) error {
			ob := erp.LoadOutbox(run.WorkOrders, run.AuditLog)
			if _, err := ob.ApproveWithRole(woID, "k3-duty-sup", "K3 Supervisor", "Concurrent approval", time.Now().UTC()); err != nil {
				return err
			}
			run.WorkOrders = ob.List()
			run.AuditLog = ob.AuditLog()
			valid, vErr := erp.VerifyAuditChain(run.AuditLog)
			run.AuditChainValid = vErr == nil && valid
			return nil
		})
		approveErr <- err
	}()

	// Also run foreground bursts concurrently.
	for i := 0; i < 6; i++ {
		if _, err := gw.SendLiveBurst(sim.ScenarioNominal, int64(20+i)); err != nil {
			t.Fatalf("concurrent SendLiveBurst %d: %v", i, err)
		}
	}
	wg.Wait()
	if err := <-approveErr; err != nil {
		t.Fatalf("concurrent UpdateRun approve failed: %v", err)
	}
	gw.StopLiveSim()

	after, err := st.GetRun(LiveRunID)
	if err != nil {
		t.Fatalf("reload live run: %v", err)
	}
	found := false
	for _, wo := range after.WorkOrders {
		if wo.ID == woID {
			found = true
			if wo.Status != domain.WorkOrderApproved || wo.ApprovedBy != "k3-duty-sup" {
				t.Fatalf("concurrent approval was overwritten: %+v", wo)
			}
		}
	}
	if !found {
		t.Fatalf("work order %s missing after concurrent updates", woID)
	}
	if !after.AuditChainValid {
		t.Fatalf("audit chain invalid after concurrent updates")
	}
}

func TestGatewayDuplicatesDroppedPreservedAcrossTornWAL(t *testing.T) {
	gw, _, _, _ := newTestGateway(t)

	ds := sim.GenerateShift(11, sim.ScenarioNominal, 1) // 13 unique frames
	gw.SetLTECut(true)
	if _, err := gw.IngestFrames(ds.Frames); err != nil {
		t.Fatalf("IngestFrames during cut: %v", err)
	}
	flushed, err := gw.FlushEdgeBuffer()
	if err != nil {
		t.Fatalf("FlushEdgeBuffer: %v", err)
	}
	if flushed.DuplicatesDropped != 4 {
		t.Fatalf("expected 4 duplicates dropped after flush, got %d", flushed.DuplicatesDropped)
	}

	// Torn WAL reopen must preserve accumulated DuplicatesDropped counter.
	res, err := gw.InjectTornWAL()
	if err != nil {
		t.Fatalf("InjectTornWAL: %v", err)
	}
	if res.CorruptTruncated != 1 {
		t.Fatalf("expected 1 corrupt tail truncated, got %d", res.CorruptTruncated)
	}
	afterTorn := gw.State()
	if afterTorn.DuplicatesDropped != 4 {
		t.Fatalf("DuplicatesDropped reset across InjectTornWAL: got %d, want 4", afterTorn.DuplicatesDropped)
	}

	// Replaying 2 more duplicates after torn recovery must accumulate monotonically to 6.
	afterDup, err := gw.IngestFrames(ds.Frames[:2])
	if err != nil {
		t.Fatalf("IngestFrames post-torn dup replay: %v", err)
	}
	if afterDup.DuplicatesDropped != 6 {
		t.Fatalf("expected accumulated DuplicatesDropped=6 after post-torn replay, got %d", afterDup.DuplicatesDropped)
	}
}

func TestGatewayCloseClosesSubscribers(t *testing.T) {
	gw, _, _, _ := newTestGateway(t)
	ch1, unsub1 := gw.Subscribe()
	ch2, unsub2 := gw.Subscribe()
	defer unsub1()
	defer unsub2()

	if err := gw.Close(); err != nil {
		t.Fatalf("gw.Close: %v", err)
	}

	for idx, ch := range []<-chan LiveEvent{ch1, ch2} {
		select {
		case _, open := <-ch:
			if open {
				t.Fatalf("subscriber %d received event instead of closed channel", idx+1)
			}
		case <-time.After(300 * time.Millisecond):
			t.Fatalf("subscriber %d channel did not close on gw.Close()", idx+1)
		}
	}

	// Idempotent unsubscribe after Close must not panic.
	unsub1()
	unsub2()
}

func TestConcurrentGatewayIngestAndEmitEventNoDeadlock(t *testing.T) {
	gw, _, _, _ := newTestGateway(t)
	ch, unsub := gw.Subscribe()
	defer unsub()

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				_, _ = gw.SendLiveBurst(sim.ScenarioNominal, int64(100+i))
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				gw.EmitEvent(LiveEvent{Type: "sap_retry", Headline: "retry"})
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				_ = gw.State()
			}
		}()
		wg.Wait()
	}()

	// Drain subscriber concurrently so it stays active.
	drainStop := make(chan struct{})
	go func() {
		for {
			select {
			case <-ch:
			case <-drainStop:
				return
			}
		}
	}()
	defer close(drainStop)

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("deadlock or stall in concurrent gateway ingest and EmitEvent")
	}
}

func TestGatewayBoundedMemoryCaps(t *testing.T) {
	gw, _, _, _ := newTestGateway(t)

	// 1. bufferedFrames and bufSeen stay strictly capped at maxBufferedFrames during sustained LTE cut.
	gw.SetLTECut(true)
	baseTS := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	totalBuffered := maxBufferedFrames + 400
	batch := make([]domain.TelemetryFrame, totalBuffered)
	for i := 0; i < totalBuffered; i++ {
		batch[i] = domain.TelemetryFrame{
			EventID:         "buf-ev-" + strconv.Itoa(i),
			Sequence:        uint64(i + 1),
			AssetID:         "HT-793-01",
			AssetKind:       domain.AssetHaulTruck,
			Zone:            domain.ZoneOpenPit,
			ShiftID:         liveShiftID,
			Timestamp:       baseTS.Add(time.Duration(i) * time.Second),
			ReceivedAt:      baseTS.Add(time.Duration(i)*time.Second + time.Second),
			Running:         true,
			CoolantTempC:    domain.Float64Ptr(85.0),
			VibrationRMSMmS: domain.Float64Ptr(2.1),
		}
	}
	st, err := gw.IngestFrames(batch)
	if err != nil {
		t.Fatalf("IngestFrames bounded buffer: %v", err)
	}
	if st.EdgeBuffered != maxBufferedFrames {
		t.Fatalf("EdgeBuffered = %d, want strictly capped %d", st.EdgeBuffered, maxBufferedFrames)
	}

	gw.mu.Lock()
	bufLen := len(gw.bufferedFrames)
	bufSeenLen := len(gw.bufSeen)
	oldestKey := domain.DedupKey(batch[0].AssetID, batch[0].EventID)
	newestKey := domain.DedupKey(batch[totalBuffered-1].AssetID, batch[totalBuffered-1].EventID)
	_, oldestStillBuffered := gw.bufSeen[oldestKey]
	_, newestStillBuffered := gw.bufSeen[newestKey]
	gw.mu.Unlock()

	if bufLen != maxBufferedFrames || bufSeenLen != maxBufferedFrames {
		t.Fatalf("buffer cap violated: len(bufferedFrames)=%d len(bufSeen)=%d cap=%d", bufLen, bufSeenLen, maxBufferedFrames)
	}
	if oldestStillBuffered || !newestStillBuffered {
		t.Fatalf("expected FIFO eviction in bufSeen: oldestPresent=%v newestPresent=%v", oldestStillBuffered, newestStillBuffered)
	}

	// Flushing edge buffer must clear both bufferedFrames and bufSeen cleanly.
	flushed, err := gw.FlushEdgeBuffer()
	if err != nil {
		t.Fatalf("FlushEdgeBuffer: %v", err)
	}
	gw.mu.Lock()
	afterFlushBufLen := len(gw.bufferedFrames)
	afterFlushBufSeenLen := len(gw.bufSeen)
	gw.mu.Unlock()
	if flushed.EdgeBuffered != 0 || afterFlushBufLen != 0 || afterFlushBufSeenLen != 0 {
		t.Fatalf("expected empty buffer after flush: state=%d frames=%d seen=%d", flushed.EdgeBuffered, afterFlushBufLen, afterFlushBufSeenLen)
	}

	// 2. hqSeen stays strictly capped at maxDedupWindow under high frame volume.
	gw.mu.Lock()
	for i := 0; i < maxDedupWindow+500; i++ {
		gw.recordHQSeenLocked("HT-793-01|hq-" + strconv.Itoa(i))
	}
	hqSeenLen := len(gw.hqSeen)
	hqOrderLen := len(gw.hqSeenOrder)
	_, oldestHQPresent := gw.hqSeen["HT-793-01|hq-0"]
	_, newestHQPresent := gw.hqSeen["HT-793-01|hq-"+strconv.Itoa(maxDedupWindow+499)]
	gw.mu.Unlock()

	if hqSeenLen != maxDedupWindow || hqOrderLen != maxDedupWindow {
		t.Fatalf("hqSeen cap violated: len(hqSeen)=%d len(hqSeenOrder)=%d cap=%d", hqSeenLen, hqOrderLen, maxDedupWindow)
	}
	if oldestHQPresent || !newestHQPresent {
		t.Fatalf("expected FIFO eviction in hqSeen: oldestPresent=%v newestPresent=%v", oldestHQPresent, newestHQPresent)
	}

	// 3. seenAlerts stays strictly capped at maxSeenAlerts under high alert volume.
	gw.mu.Lock()
	for i := 0; i < maxSeenAlerts+500; i++ {
		gw.recordSeenAlertLocked("ALT-CAP-" + strconv.Itoa(i))
	}
	alertsLen := len(gw.seenAlerts)
	alertsOrderLen := len(gw.seenAlertsOrder)
	_, oldestAlertPresent := gw.seenAlerts["ALT-CAP-0"]
	_, newestAlertPresent := gw.seenAlerts["ALT-CAP-"+strconv.Itoa(maxSeenAlerts+499)]
	gw.mu.Unlock()

	if alertsLen != maxSeenAlerts || alertsOrderLen != maxSeenAlerts {
		t.Fatalf("seenAlerts cap violated: len(seenAlerts)=%d len(seenAlertsOrder)=%d cap=%d", alertsLen, alertsOrderLen, maxSeenAlerts)
	}
	if oldestAlertPresent || !newestAlertPresent {
		t.Fatalf("expected FIFO eviction in seenAlerts: oldestPresent=%v newestPresent=%v", oldestAlertPresent, newestAlertPresent)
	}
}
