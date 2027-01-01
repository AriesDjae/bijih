// Package gateway provides a thread-safe, crash-recoverable real-time OT-to-IT
// streaming gateway backed by a CRC32C WAL spool, live ticking mine simulator,
// chaos injection controls, and non-blocking event broadcasting.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/rules"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
	"github.com/AriesDjae/bijih/internal/store"
)

// LiveRunID is the persisted ShiftRun identifier maintained by the live gateway.
const LiveRunID = "live-gateway"

const (
	liveShiftID       = "SHIFT-LIVE-GATEWAY"
	maxRecentEvents   = 50
	subChannelBuf     = 64
	maxHQFrames       = 3900 // ~300 ticks across 13 assets
	maxBufferedFrames = maxHQFrames
	maxDedupWindow    = 100000
	maxSeenAlerts     = 4096
	defaultSimMs      = 900
	minSimMs          = 40
	maxSimMs          = 5000
	maxFlushReplay    = 4
)

var tornWALTail = []byte("BJH1\x00\x00\x00\x40\xba\xad\xf0\x0d{\"event_id\":\"power-loss-crash")

// LiveEvent represents a structured operational event broadcast to SSE subscribers.
type LiveEvent struct {
	Type      string    `json:"type"` // tick, burst, alert, workorder, wal_buffered, wal_flushed, torn_wal_recovered, sap_retry, sap_delivered, sap_dlq, chaos_state, sim_state
	Timestamp time.Time `json:"timestamp"`
	Headline  string    `json:"headline"`
	Detail    string    `json:"detail,omitempty"`
	Data      any       `json:"data,omitempty"`
}

// TornWALResult reports byte and frame counts for a simulated crash recovery cycle.
type TornWALResult struct {
	WALPath          string `json:"wal_path"`
	BytesBefore      int64  `json:"bytes_before"`
	BytesAfter       int64  `json:"bytes_after"`
	CorruptTruncated int    `json:"corrupt_truncated"`
	FramesRecovered  int    `json:"frames_recovered"`
}

// LiveState is a thread-safe snapshot of gateway, WAL, chaos, simulator, and SAP counters.
type LiveState struct {
	LTECut            bool        `json:"lte_cut"`
	SAPOutage         bool        `json:"sap_outage"`
	LiveSimRunning    bool        `json:"live_sim_running"`
	LiveSimScenario   string      `json:"live_sim_scenario"`
	LiveSimTick       int         `json:"live_sim_tick"`
	LiveSimIntervalMs int         `json:"live_sim_interval_ms"`
	WALBytes          int64       `json:"wal_bytes"`
	EdgeBuffered      int         `json:"edge_buffered"`
	HQAccepted        int         `json:"hq_accepted"`
	DuplicatesDropped int         `json:"duplicates_dropped"`
	CorruptTruncated  int         `json:"corrupt_truncated"`
	SAPDelivered      uint64      `json:"sap_delivered"`
	SAPRetried        uint64      `json:"sap_retried"`
	SAPDLQ            uint64      `json:"sap_dlq"`
	ActiveRunID       string      `json:"active_run_id"`
	RecentEvents      []LiveEvent `json:"recent_events"`
}

// Gateway coordinates live telemetry ingestion, CRC32C WAL durability, edge buffering,
// chaos controls, real-time ticking simulation, and live event fan-out.
type Gateway struct {
	dataDir string
	walPath string
	store   *store.Store
	sap     *erp.MockSAPServer
	logger  *slog.Logger
	assets  []domain.Asset
	engine  *rules.Engine

	mu                sync.Mutex
	sp                *spool.Spool
	closed            bool
	lteCut            bool
	liveSimRunning    bool
	liveSimScenario   string
	liveSimTick       int
	liveSimIntervalMs int
	walBytes          int64
	hqAccepted        int
	duplicatesDropped int
	corruptTruncated  int
	activeRunID       string
	lastFrameTS       time.Time
	faultSeq          uint64
	hqFrames          []domain.TelemetryFrame
	hqSeen            map[string]struct{}
	hqSeenOrder       []string
	hqSeenHead        int
	bufferedFrames    []domain.TelemetryFrame
	bufSeen           map[string]struct{}
	seenAlerts        map[string]struct{}
	seenAlertsOrder   []string
	seenAlertsHead    int
	recentEvents      []LiveEvent

	sapRetried atomic.Uint64
	sapDLQ     atomic.Uint64

	subMu     sync.RWMutex
	subClosed bool
	nextSubID uint64
	subs      map[uint64]chan LiveEvent

	simMu     sync.Mutex
	simCancel context.CancelFunc
	simDone   chan struct{}
}

func defaultSpoolOptions() spool.Options {
	return spool.Options{
		SyncOnAppend:   true,
		MaxDedupWindow: maxDedupWindow,
	}
}

// New opens <dataDir>/wal/live.wal with durable per-append fsync, replays existing frames,
// and returns a ready Gateway instance.
func New(dataDir string, st *store.Store, sap *erp.MockSAPServer, logger *slog.Logger) (*Gateway, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("gateway data directory cannot be empty")
	}
	if sap == nil {
		sap = erp.NewMockSAPServer()
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	walPath := filepath.Join(filepath.Clean(dataDir), "wal", "live.wal")
	sp, recStats, err := spool.OpenWithOptions(walPath, defaultSpoolOptions())
	if err != nil {
		return nil, fmt.Errorf("open live wal spool: %w", err)
	}

	assets := sim.DefaultAssets()
	g := &Gateway{
		dataDir:           filepath.Clean(dataDir),
		walPath:           walPath,
		store:             st,
		sap:               sap,
		logger:            logger,
		assets:            assets,
		engine:            rules.NewEngine(assets),
		sp:                sp,
		liveSimIntervalMs: defaultSimMs,
		walBytes:          recStats.WALBytes,
		duplicatesDropped: recStats.DuplicatesDropped,
		corruptTruncated:  recStats.CorruptFramesTrunc,
		hqSeen:            make(map[string]struct{}),
		bufSeen:           make(map[string]struct{}),
		seenAlerts:        make(map[string]struct{}),
		recentEvents:      make([]LiveEvent, 0, maxRecentEvents),
		subs:              make(map[uint64]chan LiveEvent),
	}

	if err := sp.Replay(func(f domain.TelemetryFrame) error {
		key := domain.DedupKey(f.AssetID, f.EventID)
		if _, exists := g.hqSeen[key]; exists {
			return nil
		}
		g.appendHQFrameLocked(f, key)
		return nil
	}); err != nil {
		_ = sp.Close()
		return nil, fmt.Errorf("replay live wal spool: %w", err)
	}

	if g.hqAccepted > 0 {
		g.activeRunID = LiveRunID
	}
	if g.store != nil {
		if existing, err := g.store.GetRun(LiveRunID); err == nil {
			g.activeRunID = LiveRunID
			for _, a := range existing.Alerts {
				g.recordSeenAlertLocked(a.ID)
			}
		}
	}

	return g, nil
}

// State returns a point-in-time snapshot of gateway state and counters.
func (g *Gateway) State() LiveState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.snapshotLocked()
}

func (g *Gateway) snapshotLocked() LiveState {
	sapStats := g.sap.Stats()
	events := make([]LiveEvent, len(g.recentEvents))
	copy(events, g.recentEvents)
	return LiveState{
		LTECut:            g.lteCut,
		SAPOutage:         sapStats.Outage,
		LiveSimRunning:    g.liveSimRunning,
		LiveSimScenario:   g.liveSimScenario,
		LiveSimTick:       g.liveSimTick,
		LiveSimIntervalMs: g.liveSimIntervalMs,
		WALBytes:          g.walBytes,
		EdgeBuffered:      len(g.bufferedFrames),
		HQAccepted:        g.hqAccepted,
		DuplicatesDropped: g.duplicatesDropped,
		CorruptTruncated:  g.corruptTruncated,
		SAPDelivered:      sapStats.DeliveredTotal,
		SAPRetried:        g.sapRetried.Load(),
		SAPDLQ:            g.sapDLQ.Load(),
		ActiveRunID:       g.activeRunID,
		RecentEvents:      events,
	}
}

// Subscribe registers a non-blocking SSE event listener channel and returns an idempotent unsubscribe function.
// If the gateway is already closed, Subscribe returns a pre-closed channel and a no-op unsubscribe function.
func (g *Gateway) Subscribe() (<-chan LiveEvent, func()) {
	ch := make(chan LiveEvent, subChannelBuf)
	g.subMu.Lock()
	if g.subClosed {
		g.subMu.Unlock()
		close(ch)
		return ch, func() {}
	}
	g.nextSubID++
	id := g.nextSubID
	g.subs[id] = ch
	g.subMu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			g.subMu.Lock()
			if existing, ok := g.subs[id]; ok {
				delete(g.subs, id)
				close(existing)
			}
			g.subMu.Unlock()
		})
	}
	return ch, unsub
}

// EmitEvent records ev in the bounded event ring, logs it via slog, and broadcasts non-blockingly.
func (g *Gateway) EmitEvent(ev LiveEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	g.mu.Lock()
	if len(g.recentEvents) >= maxRecentEvents {
		copy(g.recentEvents, g.recentEvents[1:])
		g.recentEvents[len(g.recentEvents)-1] = ev
	} else {
		g.recentEvents = append(g.recentEvents, ev)
	}
	g.mu.Unlock()

	g.logger.Info("gateway event", "type", ev.Type, "headline", ev.Headline, "detail", ev.Detail)

	g.subMu.RLock()
	if !g.subClosed {
		for _, ch := range g.subs {
			select {
			case ch <- ev:
			default:
				// Drop on full channel so slow subscribers never stall ingestion.
			}
		}
	}
	g.subMu.RUnlock()
}

func (g *Gateway) emitEvents(events []LiveEvent) {
	for _, ev := range events {
		g.EmitEvent(ev)
	}
}

// RecordSAPRetry increments the SAP delivery retry counter.
func (g *Gateway) RecordSAPRetry() {
	g.sapRetried.Add(1)
}

// RecordSAPDLQ increments the SAP dead-letter queue counter.
func (g *Gateway) RecordSAPDLQ() {
	g.sapDLQ.Add(1)
}

// SetLTECut toggles the simulated edge-to-HQ LTE link cut and emits chaos_state.
func (g *Gateway) SetLTECut(cut bool) LiveState {
	g.mu.Lock()
	g.lteCut = cut
	g.mu.Unlock()

	headline := "LTE link restored — HQ live evaluation active"
	if cut {
		headline = "LTE link cut — buffering telemetry in local CRC32C WAL"
	}
	g.EmitEvent(LiveEvent{
		Type:     "chaos_state",
		Headline: headline,
		Data:     map[string]bool{"lte_cut": cut, "sap_outage": g.sap.IsOutage()},
	})
	return g.State()
}

// SetSAPOutage toggles simulated SAP S/4HANA OData gateway downtime and emits chaos_state.
func (g *Gateway) SetSAPOutage(outage bool) LiveState {
	g.sap.SetOutage(outage)

	g.mu.Lock()
	lteCut := g.lteCut
	g.mu.Unlock()

	headline := "SAP S/4HANA OData gateway restored"
	if outage {
		headline = "SAP S/4HANA OData outage injected (HTTP 503)"
	}
	g.EmitEvent(LiveEvent{
		Type:     "chaos_state",
		Headline: headline,
		Data:     map[string]bool{"lte_cut": lteCut, "sap_outage": outage},
	})
	return g.State()
}

// IngestFrames durably appends frames into live.wal, either buffering at the edge during an LTE
// link cut or merging into HQ evaluation and updating the live-gateway ShiftRun snapshot.
func (g *Gateway) IngestFrames(frames []domain.TelemetryFrame) (LiveState, error) {
	if len(frames) == 0 {
		return g.State(), nil
	}

	g.mu.Lock()
	if g.closed {
		st := g.snapshotLocked()
		g.mu.Unlock()
		return st, spool.ErrSpoolClosed
	}

	before := g.sp.Stats()
	stats, err := g.sp.AppendBatch(frames)
	g.walBytes = stats.WALBytes
	dupDelta := stats.DuplicatesDropped - before.DuplicatesDropped
	if dupDelta > 0 {
		g.duplicatesDropped += dupDelta
	}
	g.corruptTruncated += stats.CorruptFramesTrunc - before.CorruptFramesTrunc
	if err != nil {
		st := g.snapshotLocked()
		g.mu.Unlock()
		return st, fmt.Errorf("append live wal batch: %w", err)
	}

	newFrames := make([]domain.TelemetryFrame, 0, len(frames))
	batchSeen := make(map[string]struct{}, len(frames))
	for _, f := range frames {
		key := domain.DedupKey(f.AssetID, f.EventID)
		if _, dup := batchSeen[key]; dup {
			continue
		}
		batchSeen[key] = struct{}{}
		if _, exists := g.hqSeen[key]; exists {
			continue
		}
		if _, exists := g.bufSeen[key]; exists {
			continue
		}
		newFrames = append(newFrames, f)
	}

	var events []LiveEvent
	if g.lteCut {
		for _, f := range newFrames {
			key := domain.DedupKey(f.AssetID, f.EventID)
			g.appendBufferedFrameLocked(f, key)
		}
		headline := fmt.Sprintf("LTE link cut — %d frames buffered safely in local CRC32C WAL", len(newFrames))
		detail := ""
		if dupDelta > 0 {
			detail = fmt.Sprintf("%d duplicate frames blocked idempotently", dupDelta)
		}
		events = append(events, LiveEvent{
			Type:     "wal_buffered",
			Headline: headline,
			Detail:   detail,
			Data: map[string]any{
				"buffered_added":     len(newFrames),
				"edge_buffered":      len(g.bufferedFrames),
				"duplicates_blocked": dupDelta,
				"wal_bytes":          g.walBytes,
			},
		})
	} else {
		for _, f := range newFrames {
			key := domain.DedupKey(f.AssetID, f.EventID)
			g.appendHQFrameLocked(f, key)
		}
		run, evalEvents, evalErr := g.evaluateAndPersistLocked(stats, g.currentScenarioLocked())
		if evalErr != nil {
			g.mu.Unlock()
			return g.State(), evalErr
		}
		events = append(events, LiveEvent{
			Type:     "burst",
			Headline: fmt.Sprintf("Ingested %d new frames (%d duplicates dropped) — Health %d/100", len(newFrames), dupDelta, run.HealthScore),
			Detail:   fmt.Sprintf("WAL %d bytes, HQ total %d frames, active alerts %d", g.walBytes, g.hqAccepted, len(run.Alerts)),
			Data: map[string]any{
				"accepted_added":     len(newFrames),
				"duplicates_dropped": dupDelta,
				"hq_accepted":        g.hqAccepted,
				"health_score":       run.HealthScore,
				"active_alerts":      len(run.Alerts),
			},
		})
		events = append(events, evalEvents...)
	}

	g.mu.Unlock()
	g.emitEvents(events)
	return g.State(), nil
}

// FlushEdgeBuffer restores the LTE link, replays up to 4 buffered frames back through the WAL
// to exercise idempotent deduplication, merges unique frames into HQ, and updates live-gateway.
func (g *Gateway) FlushEdgeBuffer() (LiveState, error) {
	g.mu.Lock()
	if g.closed {
		st := g.snapshotLocked()
		g.mu.Unlock()
		return st, spool.ErrSpoolClosed
	}

	g.lteCut = false
	buffered := g.bufferedFrames
	g.bufferedFrames = nil
	clear(g.bufSeen)

	if len(buffered) == 0 {
		g.mu.Unlock()
		g.EmitEvent(LiveEvent{
			Type:     "wal_flushed",
			Headline: "LTE link restored — edge buffer was empty (0 frames pending)",
		})
		return g.State(), nil
	}

	now := time.Now().UTC()
	replayCount := min(len(buffered), maxFlushReplay)
	replayBatch := make([]domain.TelemetryFrame, replayCount)
	for i := 0; i < replayCount; i++ {
		f := buffered[i]
		f.BufferedReplay = true
		if f.ReceivedAt.Before(f.Timestamp) {
			f.ReceivedAt = now
		}
		replayBatch[i] = f
	}

	before := g.sp.Stats()
	stats, err := g.sp.AppendBatch(replayBatch)
	g.walBytes = stats.WALBytes
	dupsBlocked := stats.DuplicatesDropped - before.DuplicatesDropped
	if dupsBlocked > 0 {
		g.duplicatesDropped += dupsBlocked
	}
	g.corruptTruncated += stats.CorruptFramesTrunc - before.CorruptFramesTrunc
	if err != nil {
		g.mu.Unlock()
		return g.State(), fmt.Errorf("replay buffered frames through wal: %w", err)
	}

	recovered := 0
	for _, f := range buffered {
		f.BufferedReplay = true
		if f.ReceivedAt.Before(f.Timestamp) {
			f.ReceivedAt = now
		}
		key := domain.DedupKey(f.AssetID, f.EventID)
		if _, exists := g.hqSeen[key]; exists {
			continue
		}
		g.appendHQFrameLocked(f, key)
		recovered++
	}

	run, evalEvents, evalErr := g.evaluateAndPersistLocked(stats, g.currentScenarioLocked())
	if evalErr != nil {
		g.mu.Unlock()
		return g.State(), evalErr
	}

	events := make([]LiveEvent, 0, 1+len(evalEvents))
	events = append(events, LiveEvent{
		Type:     "wal_flushed",
		Headline: fmt.Sprintf("WAL flushed — %d frames recovered, %d duplicates blocked", recovered, dupsBlocked),
		Detail:   fmt.Sprintf("HQ total %d frames, Health %d/100, active alerts %d", g.hqAccepted, run.HealthScore, len(run.Alerts)),
		Data: map[string]any{
			"frames_recovered":   recovered,
			"duplicates_blocked": dupsBlocked,
			"hq_accepted":        g.hqAccepted,
			"health_score":       run.HealthScore,
		},
	})
	events = append(events, evalEvents...)

	g.mu.Unlock()
	g.emitEvents(events)
	return g.State(), nil
}

// InjectTornWAL appends a partial corrupt BJH1 frame tail to live.wal, reopens the WAL to
// verify CRC32C truncation recovery, and emits torn_wal_recovered.
func (g *Gateway) InjectTornWAL() (TornWALResult, error) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return TornWALResult{}, spool.ErrSpoolClosed
	}

	if err := g.sp.Close(); err != nil {
		g.mu.Unlock()
		return TornWALResult{}, fmt.Errorf("close live wal before torn inject: %w", err)
	}

	info, err := os.Stat(g.walPath)
	if err != nil {
		if reopen, _, rErr := spool.OpenWithOptions(g.walPath, defaultSpoolOptions()); rErr == nil {
			g.sp = reopen
		}
		g.mu.Unlock()
		return TornWALResult{}, fmt.Errorf("stat live wal before torn inject: %w", err)
	}
	bytesBefore := info.Size()

	f, err := os.OpenFile(g.walPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		if reopen, _, rErr := spool.OpenWithOptions(g.walPath, defaultSpoolOptions()); rErr == nil {
			g.sp = reopen
		}
		g.mu.Unlock()
		return TornWALResult{}, fmt.Errorf("open live wal for torn tail append: %w", err)
	}
	_, writeErr := f.Write(tornWALTail)
	_ = f.Sync()
	_ = f.Close()
	if writeErr != nil {
		if reopen, _, rErr := spool.OpenWithOptions(g.walPath, defaultSpoolOptions()); rErr == nil {
			g.sp = reopen
		}
		g.mu.Unlock()
		return TornWALResult{}, fmt.Errorf("append torn wal tail: %w", writeErr)
	}

	reopened, recStats, err := spool.OpenWithOptions(g.walPath, defaultSpoolOptions())
	if err != nil {
		g.mu.Unlock()
		return TornWALResult{}, fmt.Errorf("reopen live wal after torn inject: %w", err)
	}
	g.sp = reopened
	g.walBytes = recStats.WALBytes
	g.corruptTruncated += recStats.CorruptFramesTrunc

	res := TornWALResult{
		WALPath:          g.walPath,
		BytesBefore:      bytesBefore,
		BytesAfter:       recStats.WALBytes,
		CorruptTruncated: recStats.CorruptFramesTrunc,
		FramesRecovered:  recStats.FramesAccepted,
	}
	g.mu.Unlock()

	g.EmitEvent(LiveEvent{
		Type:     "torn_wal_recovered",
		Headline: fmt.Sprintf("Torn WAL recovered — %d corrupt tail truncated, %d frames intact", res.CorruptTruncated, res.FramesRecovered),
		Detail:   fmt.Sprintf("WAL size %d -> %d bytes", res.BytesBefore, res.BytesAfter),
		Data:     res,
	})
	return res, nil
}

// StartLiveSim starts (or restarts) the continuous 13-asset ticking simulation loop.
// intervalMs is clamped to [40, 5000] (defaults to 900 when <= 0).
func (g *Gateway) StartLiveSim(scenario sim.Scenario, intervalMs int) LiveState {
	if scenario == "" {
		scenario = sim.ScenarioNominal
	}
	if intervalMs <= 0 {
		intervalMs = defaultSimMs
	} else if intervalMs < minSimMs {
		intervalMs = minSimMs
	} else if intervalMs > maxSimMs {
		intervalMs = maxSimMs
	}

	g.simMu.Lock()
	g.stopLiveSimLocked()

	g.mu.Lock()
	if g.closed {
		st := g.snapshotLocked()
		g.mu.Unlock()
		g.simMu.Unlock()
		return st
	}
	g.liveSimRunning = true
	g.liveSimScenario = string(scenario)
	g.liveSimIntervalMs = intervalMs
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	g.simCancel = cancel
	g.simDone = done
	g.mu.Unlock()

	go g.runSimLoop(ctx, done, scenario, time.Duration(intervalMs)*time.Millisecond)
	g.simMu.Unlock()

	g.EmitEvent(LiveEvent{
		Type:     "sim_state",
		Headline: fmt.Sprintf("Live simulation started (%s, %dms/tick)", scenario, intervalMs),
		Data: map[string]any{
			"running":     true,
			"scenario":    string(scenario),
			"interval_ms": intervalMs,
		},
	})
	return g.State()
}

// StopLiveSim stops and joins the running simulation goroutine cleanly.
func (g *Gateway) StopLiveSim() LiveState {
	g.simMu.Lock()
	wasRunning := g.stopLiveSimLocked()
	g.simMu.Unlock()

	if wasRunning {
		g.EmitEvent(LiveEvent{
			Type:     "sim_state",
			Headline: "Live simulation stopped",
			Data:     map[string]any{"running": false},
		})
	}
	return g.State()
}

func (g *Gateway) stopLiveSimLocked() bool {
	if g.simCancel == nil {
		return false
	}
	cancel := g.simCancel
	done := g.simDone
	g.simCancel = nil
	g.simDone = nil
	cancel()
	if done != nil {
		<-done
	}
	g.mu.Lock()
	g.liveSimRunning = false
	g.mu.Unlock()
	return true
}

func (g *Gateway) runSimLoop(ctx context.Context, done chan struct{}, scenario sim.Scenario, interval time.Duration) {
	defer close(done)

	tickBuckets := buildTickBuckets(sim.GenerateShift(42, scenario, 30))
	if len(tickBuckets) == 0 {
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			g.mu.Lock()
			if g.closed {
				g.mu.Unlock()
				return
			}
			g.liveSimTick++
			tickNum := g.liveSimTick
			ts := g.nextTimestampLocked(100 * time.Millisecond)
			g.mu.Unlock()

			template := tickBuckets[(tickNum-1)%len(tickBuckets)]
			frames := make([]domain.TelemetryFrame, len(template))
			readings := make(map[string]map[string]any, len(template))
			for i, src := range template {
				f := cloneLiveFrame(src)
				f.EventID = fmt.Sprintf("live-%s-t%d-%s", scenario, tickNum, f.AssetID)
				f.Sequence = uint64(tickNum)
				f.ShiftID = liveShiftID
				f.Timestamp = ts
				f.ReceivedAt = ts.Add(500 * time.Millisecond)
				f.BufferedReplay = false
				frames[i] = f
				readings[f.AssetID] = summarizeFrameReadings(f)
			}

			state, err := g.IngestFrames(frames)
			if err != nil {
				if errors.Is(err, spool.ErrSpoolClosed) {
					return
				}
				g.logger.Warn("live sim tick ingest failed", "tick", tickNum, "err", err)
				continue
			}
			var activeAlerts, healthScore int
			if g.store != nil {
				if run, err := g.store.GetRun(LiveRunID); err == nil {
					activeAlerts = len(run.Alerts)
					healthScore = run.HealthScore
				}
			}
			g.EmitEvent(LiveEvent{
				Type:     "tick",
				Headline: fmt.Sprintf("Tick #%d (%s) — %d frames ingested", tickNum, scenario, len(frames)),
				Detail:   fmt.Sprintf("WAL %d B | Buffered %d | HQ %d | Dups %d | Alerts %d", state.WALBytes, state.EdgeBuffered, state.HQAccepted, state.DuplicatesDropped, activeAlerts),
				Data: map[string]any{
					"tick":               tickNum,
					"scenario":           string(scenario),
					"wal_bytes":          state.WALBytes,
					"edge_buffered":      state.EdgeBuffered,
					"hq_accepted":        state.HQAccepted,
					"duplicates_dropped": state.DuplicatesDropped,
					"active_alerts":      activeAlerts,
					"health_score":       healthScore,
					"latest_readings":    readings,
				},
			})
		}
	}
}

// InjectLiveFault emits a real fault telemetry frame through IngestFrames.
func (g *Gateway) InjectLiveFault(kind string) (LiveState, error) {
	g.mu.Lock()
	g.faultSeq++
	seq := g.faultSeq
	ts := g.nextTimestampLocked(time.Second)
	g.mu.Unlock()

	normalized := strings.ToLower(strings.TrimSpace(kind))
	frame := domain.TelemetryFrame{
		EventID:    fmt.Sprintf("live-fault-%s-%d", normalized, seq),
		Sequence:   100000 + seq,
		ShiftID:    liveShiftID,
		Timestamp:  ts,
		ReceivedAt: ts.Add(500 * time.Millisecond),
		Running:    true,
	}

	switch normalized {
	case "coolant_spike":
		frame.AssetID = "HT-793-03"
		frame.AssetKind = domain.AssetHaulTruck
		frame.Zone = domain.ZoneOpenPit
		frame.CoolantTempC = domain.Float64Ptr(113.5)
	case "so2_breach":
		frame.AssetID = "SM-OG-01"
		frame.AssetKind = domain.AssetOffGasPlant
		frame.Zone = domain.ZoneSmelter
		frame.SO2OffGasPPM = domain.Float64Ptr(325.0)
	case "matte_overheat":
		frame.AssetID = "SM-FF-01"
		frame.AssetKind = domain.AssetFlashFurnace
		frame.Zone = domain.ZoneSmelter
		frame.MatteTempC = domain.Float64Ptr(1335.0)
	case "oil_collapse":
		frame.AssetID = "HT-793-05"
		frame.AssetKind = domain.AssetHaulTruck
		frame.Zone = domain.ZoneOpenPit
		frame.OilPressureKPa = domain.Float64Ptr(135.0)
	case "fatigue":
		frame.AssetID = "HT-793-02"
		frame.AssetKind = domain.AssetHaulTruck
		frame.Zone = domain.ZoneOpenPit
		frame.Microsleep = domain.BoolPtr(true)
		frame.FatigueScore = domain.Float64Ptr(92.0)
	case "vibration_ramp":
		frame.AssetID = "HT-793-03"
		frame.AssetKind = domain.AssetHaulTruck
		frame.Zone = domain.ZoneOpenPit
		frame.VibrationRMSMmS = domain.Float64Ptr(8.9)
	default:
		return g.State(), fmt.Errorf("unknown live fault kind %q (expected coolant_spike|so2_breach|matte_overheat|oil_collapse|fatigue|vibration_ramp)", kind)
	}

	return g.IngestFrames([]domain.TelemetryFrame{frame})
}

// SendLiveBurst ingests a 5-tick deterministic burst from sim.GenerateShift through IngestFrames.
func (g *Gateway) SendLiveBurst(scenario sim.Scenario, seed int64) (LiveState, error) {
	if scenario == "" {
		scenario = sim.ScenarioFaultShift
	}
	ds := sim.GenerateShift(seed, scenario, 5)
	return g.IngestFrames(ds.Frames)
}

// Close stops the live simulator goroutine, closes the underlying WAL spool, and closes all active SSE subscribers.
func (g *Gateway) Close() error {
	g.simMu.Lock()
	g.stopLiveSimLocked()
	g.simMu.Unlock()

	g.mu.Lock()
	alreadyClosed := g.closed
	g.closed = true
	var closeErr error
	if !alreadyClosed && g.sp != nil {
		closeErr = g.sp.Close()
	}
	g.mu.Unlock()

	g.subMu.Lock()
	if !g.subClosed {
		g.subClosed = true
		for id, ch := range g.subs {
			delete(g.subs, id)
			close(ch)
		}
	}
	g.subMu.Unlock()
	return closeErr
}

func (g *Gateway) appendHQFrameLocked(f domain.TelemetryFrame, key string) {
	g.recordHQSeenLocked(key)
	g.hqAccepted++
	if f.Timestamp.After(g.lastFrameTS) {
		g.lastFrameTS = f.Timestamp
	}
	if len(g.hqFrames) >= maxHQFrames {
		copy(g.hqFrames, g.hqFrames[1:])
		g.hqFrames[len(g.hqFrames)-1] = f
	} else {
		g.hqFrames = append(g.hqFrames, f)
	}
}

func (g *Gateway) recordHQSeenLocked(key string) {
	if _, exists := g.hqSeen[key]; exists {
		return
	}
	if len(g.hqSeenOrder) < maxDedupWindow {
		g.hqSeenOrder = append(g.hqSeenOrder, key)
	} else {
		oldest := g.hqSeenOrder[g.hqSeenHead]
		delete(g.hqSeen, oldest)
		g.hqSeenOrder[g.hqSeenHead] = key
		g.hqSeenHead = (g.hqSeenHead + 1) % maxDedupWindow
	}
	g.hqSeen[key] = struct{}{}
}

func (g *Gateway) appendBufferedFrameLocked(f domain.TelemetryFrame, key string) {
	if _, exists := g.bufSeen[key]; exists {
		return
	}
	if len(g.bufferedFrames) >= maxBufferedFrames {
		evicted := g.bufferedFrames[0]
		evictedKey := domain.DedupKey(evicted.AssetID, evicted.EventID)
		delete(g.bufSeen, evictedKey)
		copy(g.bufferedFrames, g.bufferedFrames[1:])
		g.bufferedFrames[len(g.bufferedFrames)-1] = f
	} else {
		g.bufferedFrames = append(g.bufferedFrames, f)
	}
	g.bufSeen[key] = struct{}{}
	if f.Timestamp.After(g.lastFrameTS) {
		g.lastFrameTS = f.Timestamp
	}
}

func (g *Gateway) recordSeenAlertLocked(id string) bool {
	if _, exists := g.seenAlerts[id]; exists {
		return false
	}
	if len(g.seenAlertsOrder) < maxSeenAlerts {
		g.seenAlertsOrder = append(g.seenAlertsOrder, id)
	} else {
		oldest := g.seenAlertsOrder[g.seenAlertsHead]
		delete(g.seenAlerts, oldest)
		g.seenAlertsOrder[g.seenAlertsHead] = id
		g.seenAlertsHead = (g.seenAlertsHead + 1) % maxSeenAlerts
	}
	g.seenAlerts[id] = struct{}{}
	return true
}

func (g *Gateway) nextTimestampLocked(minStep time.Duration) time.Time {
	now := time.Now().UTC()
	if !g.lastFrameTS.IsZero() && !now.After(g.lastFrameTS) {
		now = g.lastFrameTS.Add(minStep)
	}
	return now
}

func (g *Gateway) currentScenarioLocked() string {
	if g.liveSimScenario != "" {
		return g.liveSimScenario
	}
	return "live_stream"
}

func (g *Gateway) evaluateAndPersistLocked(stats domain.IngestStats, scenario string) (domain.ShiftRun, []LiveEvent, error) {
	now := time.Now().UTC()
	alerts, summaries, series := g.engine.EvaluateStreamWithOptions(
		g.hqFrames,
		g.duplicatesDropped,
		stats.DuplicatesByAsset,
		rules.EvaluateOptions{ExpectAllAssets: false},
	)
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

	ingestStats := stats
	ingestStats.DuplicatesDropped = g.duplicatesDropped
	ingestStats.CorruptFramesTrunc = g.corruptTruncated
	ingestStats.WALBytes = g.walBytes

	var (
		run    domain.ShiftRun
		newWOs []domain.WorkOrder
	)
	applyMerge := func(dst *domain.ShiftRun) {
		ob := erp.LoadOutbox(dst.WorkOrders, dst.AuditLog)
		newWOs = ob.SyncFromAlerts(alerts, now)
		auditLog := ob.AuditLog()
		chainValid, vErr := erp.VerifyAuditChain(auditLog)
		if vErr != nil {
			chainValid = false
		}

		dst.RunID = LiveRunID
		dst.ShiftID = liveShiftID
		dst.Scenario = scenario
		dst.CreatedAt = now
		dst.HealthScore = domain.ComputeHealthScore(alerts)
		dst.Ingest = ingestStats
		dst.Assets = summaries
		dst.Alerts = alerts
		dst.WorkOrders = ob.List()
		dst.TelemetrySeries = series
		dst.AuditLog = auditLog
		dst.AuditChainValid = chainValid
		verdict := domain.BuildShiftVerdict(*dst)
		dst.Verdict = &verdict
		run = *dst
	}

	if g.store != nil {
		_, err := g.store.UpdateRun(LiveRunID, func(dst *domain.ShiftRun) error {
			newWOs = nil
			applyMerge(dst)
			return nil
		})
		if errors.Is(err, store.ErrNotFound) {
			fresh := domain.ShiftRun{}
			applyMerge(&fresh)
			if saveErr := g.store.SaveRun(fresh); saveErr != nil {
				return domain.ShiftRun{}, nil, fmt.Errorf("persist live gateway run: %w", saveErr)
			}
		} else if err != nil {
			return domain.ShiftRun{}, nil, fmt.Errorf("update live gateway run: %w", err)
		}
	} else {
		fresh := domain.ShiftRun{}
		applyMerge(&fresh)
	}
	g.activeRunID = LiveRunID

	var events []LiveEvent
	for _, a := range alerts {
		if !g.recordSeenAlertLocked(a.ID) {
			continue
		}
		events = append(events, LiveEvent{
			Type:      "alert",
			Timestamp: a.Timestamp,
			Headline:  fmt.Sprintf("[%s] %s on %s", a.Severity, a.RuleID, a.AssetID),
			Detail:    a.Message,
			Data:      a,
		})
	}
	for _, wo := range newWOs {
		events = append(events, LiveEvent{
			Type:      "workorder",
			Timestamp: wo.CreatedAt,
			Headline:  fmt.Sprintf("Drafted %s (P%d) for %s", wo.ID, wo.Priority, wo.AssetID),
			Detail:    wo.Summary,
			Data:      wo,
		})
	}
	return run, events, nil
}

func buildTickBuckets(ds sim.ShiftDataset) [][]domain.TelemetryFrame {
	if len(ds.Frames) == 0 {
		return nil
	}
	minTS := ds.Frames[0].Timestamp
	for _, f := range ds.Frames[1:] {
		if f.Timestamp.Before(minTS) {
			minTS = f.Timestamp
		}
	}
	byTick := make(map[int][]domain.TelemetryFrame)
	maxTick := 0
	for _, f := range ds.Frames {
		if f.BufferedReplay {
			continue
		}
		t := int(f.Timestamp.Sub(minTS) / time.Minute)
		if t < 0 {
			t = 0
		}
		byTick[t] = append(byTick[t], f)
		if t > maxTick {
			maxTick = t
		}
	}
	buckets := make([][]domain.TelemetryFrame, 0, maxTick+1)
	for i := 0; i <= maxTick; i++ {
		if len(byTick[i]) > 0 {
			buckets = append(buckets, byTick[i])
		}
	}
	return buckets
}

func summarizeFrameReadings(f domain.TelemetryFrame) map[string]any {
	out := make(map[string]any, 4)
	if f.CoolantTempC != nil {
		out["coolant_temp_c"] = *f.CoolantTempC
	}
	if f.VibrationRMSMmS != nil {
		out["vibration_rms_mms"] = *f.VibrationRMSMmS
	}
	if f.OilPressureKPa != nil {
		out["oil_pressure_kpa"] = *f.OilPressureKPa
	}
	if f.SO2OffGasPPM != nil {
		out["so2_offgas_ppm"] = *f.SO2OffGasPPM
	}
	if f.MatteTempC != nil {
		out["matte_temp_c"] = *f.MatteTempC
	}
	if f.FatigueScore != nil {
		out["fatigue_score"] = *f.FatigueScore
	}
	return out
}

func cloneLiveFrame(f domain.TelemetryFrame) domain.TelemetryFrame {
	cf := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		return domain.Float64Ptr(*p)
	}
	cb := func(p *bool) *bool {
		if p == nil {
			return nil
		}
		return domain.BoolPtr(*p)
	}
	f.PayloadTonnes = cf(f.PayloadTonnes)
	f.SpeedKmh = cf(f.SpeedKmh)
	f.GradePct = cf(f.GradePct)
	f.FuelRateLph = cf(f.FuelRateLph)
	f.HaulDistanceKm = cf(f.HaulDistanceKm)
	f.TireTKPH = cf(f.TireTKPH)
	f.FatigueScore = cf(f.FatigueScore)
	f.Microsleep = cb(f.Microsleep)
	f.CoolantTempC = cf(f.CoolantTempC)
	f.OilPressureKPa = cf(f.OilPressureKPa)
	f.VibrationRMSMmS = cf(f.VibrationRMSMmS)
	f.ThroughputTph = cf(f.ThroughputTph)
	f.PowerMW = cf(f.PowerMW)
	f.MatteTempC = cf(f.MatteTempC)
	f.SO2OffGasPPM = cf(f.SO2OffGasPPM)
	return f
}
