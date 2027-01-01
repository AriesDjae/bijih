package ui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/erp"
	"github.com/AriesDjae/bijih/internal/gateway"
	"github.com/AriesDjae/bijih/internal/reconcile"
	"github.com/AriesDjae/bijih/internal/report"
	"github.com/AriesDjae/bijih/internal/sim"
	"github.com/AriesDjae/bijih/internal/spool"
	"github.com/AriesDjae/bijih/internal/store"
)

const (
	cspHeaderValue        = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
	maxActionBodyBytes    = 64 << 10 // 64 KiB
	maxControlBodyBytes   = 16 << 10 // 16 KiB
	maxUploadBodyBytes    = 4 << 20  // 4 MiB
	maxOrderIDLength      = 128
	maxActorLength        = 128
	maxRoleLength         = 64
	maxNoteLength         = 1024
	maxAsyncDispatches    = 16
	asyncDispatchTimeout  = 30 * time.Second
	sseKeepaliveInterval  = 15 * time.Second
	defaultOperatorName   = "control-room-operator"
	defaultCuPriceUSDPerT = 9500.0
	defaultAuPriceUSDPerG = 85.0
)

var (
	//go:embed assets/*
	embeddedAssets embed.FS

	httpDurationBuckets = []float64{0.005, 0.025, 0.1, 0.5, 1.0}
	httpDurationLabels  = []string{"0.005", "0.025", "0.1", "0.5", "1.0"}
)

// WorkOrderActionFunc handles human-in-the-loop SAP PM work order transitions (v1 API).
type WorkOrderActionFunc func(runID, orderID, action, actor, note string) (domain.WorkOrder, error)

// WorkOrderActionV2Func handles v2 SAP PM work order transitions with context, role attribution,
// and real-time delivery progress callbacks.
type WorkOrderActionV2Func func(ctx context.Context, runID, orderID, action, actor, role, note string, onProgress func(erp.DeliveryProgress)) (domain.WorkOrder, error)

// SimulateRunFunc executes and persists a deterministic simulated shift run.
type SimulateRunFunc func(scenario, runID string, seed int64, tornWAL bool) (domain.ShiftRun, error)

// UploadRunFunc parses, evaluates, and persists an uploaded CSV or NDJSON telemetry batch.
type UploadRunFunc func(format string, body []byte, filename string) (domain.ShiftRun, error)

// ServerDeps groups all optional and required dependencies for the v2 Bijih HTTP server.
type ServerDeps struct {
	Store         *store.Store
	Catalog       []domain.RuleMeta
	Gateway       *gateway.Gateway
	SAP           *erp.MockSAPServer
	OnWorkOrder   WorkOrderActionFunc
	OnWorkOrderV2 WorkOrderActionV2Func
	OnSimulate    SimulateRunFunc
	OnUpload      UploadRunFunc
	Logger        *slog.Logger
}

type metricsSnapshot struct {
	runsTotal         int
	latestScore       int
	latestCuRatio     float64
	sevCounts         [5]int
	walBytes          int64
	edgeBuffered      int
	duplicatesDropped int
	sapDelivered      uint64
	sapRetried        uint64
	sapDLQ            uint64
}

// Server exposes the embedded Bijih Operations Console, v1/v2 REST API, dual SSE streams,
// Mock SAP S/4HANA OData endpoint, health probes, and cached Prometheus metrics.
type Server struct {
	deps          ServerDeps
	assetsFS      fs.FS
	logger        *slog.Logger
	ctx           context.Context
	cancel        context.CancelFunc
	asyncMu       sync.Mutex
	shuttingDown  bool
	asyncWG       sync.WaitGroup
	asyncSem      chan struct{}
	metricsCache  atomic.Pointer[metricsSnapshot]
	requestsTotal atomic.Uint64
	histBuckets   [6]atomic.Uint64 // len(httpDurationBuckets) + 1 (+Inf)
	histSumNanos  atomic.Uint64
	histCount     atomic.Uint64
}

// NewServer constructs a backwards-compatible v1 Bijih HTTP Server.
func NewServer(st *store.Store, catalog []domain.RuleMeta, onWorkOrder WorkOrderActionFunc) *Server {
	return NewServerWithDeps(ServerDeps{
		Store:       st,
		Catalog:     catalog,
		OnWorkOrder: onWorkOrder,
	})
}

// NewServerWithDeps constructs a v2 Bijih HTTP Server with live gateway, Mock SAP OData,
// async work order dispatch, simulation, upload, what-if, audit verification, and cached metrics.
func NewServerWithDeps(deps ServerDeps) *Server {
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic(fmt.Sprintf("embed assets sub-fs: %v", err))
	}
	catCopy := make([]domain.RuleMeta, len(deps.Catalog))
	copy(catCopy, deps.Catalog)
	deps.Catalog = catCopy

	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	srvCtx, srvCancel := context.WithCancel(context.Background())
	s := &Server{
		deps:     deps,
		assetsFS: sub,
		logger:   logger,
		ctx:      srvCtx,
		cancel:   srvCancel,
		asyncSem: make(chan struct{}, maxAsyncDispatches),
	}
	s.refreshMetricsCache()
	return s
}

// Wait blocks until all tracked async background workers (such as SAP deliveries) finish.
func (s *Server) Wait() {
	s.asyncWG.Wait()
}

// Shutdown cancels the server's lifecycle context and waits for all tracked async background
// workers to drain, returning ctx.Err() if ctx expires first.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.asyncMu.Lock()
	s.shuttingDown = true
	s.cancel()
	s.asyncMu.Unlock()

	done := make(chan struct{})
	go func() {
		s.asyncWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Handler returns the root http.Handler with CSRF protection, strict security headers,
// and request latency observation applied uniformly across every endpoint.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Static UI & probes
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /favicon.ico", s.handleFavicon)
	mux.HandleFunc("GET /assets/{path...}", s.handleAssets)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/rules", s.handleRules)

	// Run lifecycle, export, diff, templates, what-if
	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("POST /api/runs/simulate", s.handleSimulateRun)
	mux.HandleFunc("POST /api/runs/upload", s.handleUploadRun)
	mux.HandleFunc("GET /api/runs/{id}", s.handleGetRun)
	mux.HandleFunc("DELETE /api/runs/{id}", s.handleDeleteRun)
	mux.HandleFunc("GET /api/runs/{id}/export", s.handleExportRun)
	mux.HandleFunc("GET /api/runs/{id}/stream", s.handleRunStream)
	mux.HandleFunc("GET /api/diff", s.handleDiff)
	mux.HandleFunc("GET /api/templates/{format}", s.handleTemplate)
	mux.HandleFunc("POST /api/reconcile/whatif", s.handleWhatIf)

	// Work orders & audit integrity
	mux.HandleFunc("GET /api/runs/{id}/workorders/export", s.handleExportWorkOrders)
	mux.HandleFunc("POST /api/runs/{id}/workorders/{orderId}/action", s.handleWorkOrderAction)
	mux.HandleFunc("POST /api/runs/{id}/workorders/{orderId}/replay-dlq", s.handleWorkOrderReplayDLQ)
	mux.HandleFunc("GET /api/runs/{id}/audit/verify", s.handleAuditVerify)
	mux.HandleFunc("POST /api/runs/{id}/audit/tamper-test", s.handleAuditTamperTest)

	// Live gateway, chaos lab, real-time simulator, SSE stream
	mux.HandleFunc("POST /api/v1/ingest", s.handleV1Ingest)
	mux.HandleFunc("GET /api/live/state", s.handleLiveState)
	mux.HandleFunc("POST /api/live/chaos", s.handleLiveChaos)
	mux.HandleFunc("POST /api/live/sim", s.handleLiveSim)
	mux.HandleFunc("GET /api/live/stream", s.handleLiveStream)

	// Embedded Mock SAP S/4HANA OData endpoint
	if s.deps.SAP != nil {
		mux.Handle(erp.MockSAPPath, s.deps.SAP.Handler())
	}

	csrf := http.NewCrossOriginProtection()
	protected := csrf.Handler(mux)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		s.requestsTotal.Add(1)
		applySecurityHeaders(w.Header())
		protected.ServeHTTP(w, r)
		if !isStreamingPath(r.URL.Path) {
			s.observeDuration(time.Since(start))
		}
	})
}

func isStreamingPath(p string) bool {
	return p == "/api/live/stream" || strings.HasSuffix(p, "/stream")
}

func (s *Server) observeDuration(d time.Duration) {
	secs := d.Seconds()
	if d > 0 {
		s.histSumNanos.Add(uint64(d))
	}
	s.histCount.Add(1)
	for i, bound := range httpDurationBuckets {
		if secs <= bound {
			s.histBuckets[i].Add(1)
		}
	}
	s.histBuckets[len(httpDurationBuckets)].Add(1)
}

func (s *Server) refreshMetricsCache() {
	snap := &metricsSnapshot{}
	if s.deps.Store != nil {
		if runs, err := s.deps.Store.ListRuns(); err == nil {
			snap.runsTotal = len(runs)
		}
		if latest, err := s.deps.Store.LatestRun(); err == nil {
			snap.latestScore = latest.HealthScore
			for _, a := range latest.Alerts {
				snap.sevCounts[severityIndex(a.Severity)]++
			}
			if latest.Reconciliation != nil {
				snap.latestCuRatio = float64(latest.Reconciliation.CuRecoveryBps) / 10000.0
			}
		}
	}
	if s.deps.Gateway != nil {
		st := s.deps.Gateway.State()
		snap.walBytes = st.WALBytes
		snap.edgeBuffered = st.EdgeBuffered
		snap.duplicatesDropped = st.DuplicatesDropped
		snap.sapDelivered = st.SAPDelivered
		snap.sapRetried = st.SAPRetried
		snap.sapDLQ = st.SAPDLQ
	} else if s.deps.SAP != nil {
		snap.sapDelivered = s.deps.SAP.Stats().DeliveredTotal
	}
	s.metricsCache.Store(snap)
}

func severityIndex(sev domain.Severity) int {
	switch sev {
	case domain.SeverityCritical:
		return 0
	case domain.SeverityHigh:
		return 1
	case domain.SeverityMedium:
		return 2
	case domain.SeverityLow:
		return 3
	default:
		return 4
	}
}

func applySecurityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", cspHeaderValue)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"error":"internal serialization failure"}`, http.StatusInternalServerError)
		return
	}
	data = append(data, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeErrorJSON(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSONStrict(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) (int, string) {
	mediaType, _, ctErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ctErr != nil || mediaType != "application/json" {
		return http.StatusUnsupportedMediaType, "Content-Type must be application/json"
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return http.StatusRequestEntityTooLarge, fmt.Sprintf("request body exceeds %d KiB limit", maxBytes>>10)
		}
		return http.StatusBadRequest, "invalid JSON request body"
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return http.StatusBadRequest, "request body must contain a single JSON object"
	}
	return 0, ""
}

func (s *Server) handleIndex(w http.ResponseWriter, _ *http.Request) {
	data, err := fs.ReadFile(s.assetsFS, "index.html")
	if err != nil {
		http.Error(w, "dashboard asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleFavicon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAssets(w http.ResponseWriter, r *http.Request) {
	rawPath := r.PathValue("path")
	cleaned := strings.TrimPrefix(path.Clean("/"+rawPath), "/")
	if cleaned == "" || cleaned == "." || strings.Contains(cleaned, "..") || strings.Contains(cleaned, `\`) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.assetsFS, cleaned)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	switch path.Ext(cleaned) {
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	if s.deps.Store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "runs": 0})
		return
	}
	runs, err := s.deps.Store.ListRuns()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "error": "store unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "runs": len(runs)})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	snap := s.metricsCache.Load()
	if snap == nil {
		snap = &metricsSnapshot{}
	}
	// Refresh pure in-memory gateway/SAP counters without any disk I/O.
	walBytes := snap.walBytes
	edgeBuffered := snap.edgeBuffered
	dupsDropped := snap.duplicatesDropped
	sapDelivered := snap.sapDelivered
	sapRetried := snap.sapRetried
	sapDLQ := snap.sapDLQ
	if s.deps.Gateway != nil {
		gs := s.deps.Gateway.State()
		walBytes = gs.WALBytes
		edgeBuffered = gs.EdgeBuffered
		dupsDropped = gs.DuplicatesDropped
		sapDelivered = gs.SAPDelivered
		sapRetried = gs.SAPRetried
		sapDLQ = gs.SAPDLQ
	} else if s.deps.SAP != nil {
		sapDelivered = s.deps.SAP.Stats().DeliveredTotal
	}

	var buf bytes.Buffer
	buf.WriteString("# HELP bijih_runs_total Total number of persisted shift evaluation runs.\n")
	buf.WriteString("# TYPE bijih_runs_total gauge\n")
	fmt.Fprintf(&buf, "bijih_runs_total %d\n", snap.runsTotal)

	buf.WriteString("# HELP bijih_latest_health_score Operational health score (0-100) of the latest shift run.\n")
	buf.WriteString("# TYPE bijih_latest_health_score gauge\n")
	fmt.Fprintf(&buf, "bijih_latest_health_score %d\n", snap.latestScore)

	buf.WriteString("# HELP bijih_latest_alerts_total Count of alerts by severity in the latest shift run.\n")
	buf.WriteString("# TYPE bijih_latest_alerts_total gauge\n")
	for i, sev := range []domain.Severity{
		domain.SeverityCritical,
		domain.SeverityHigh,
		domain.SeverityMedium,
		domain.SeverityLow,
		domain.SeverityInfo,
	} {
		fmt.Fprintf(&buf, "bijih_latest_alerts_total{severity=%q} %d\n", string(sev), snap.sevCounts[i])
	}

	buf.WriteString("# HELP bijih_latest_cu_recovery_ratio Copper recovery ratio (0.0-1.0) in the latest shift run.\n")
	buf.WriteString("# TYPE bijih_latest_cu_recovery_ratio gauge\n")
	fmt.Fprintf(&buf, "bijih_latest_cu_recovery_ratio %.4f\n", snap.latestCuRatio)

	buf.WriteString("# HELP bijih_http_requests_total Total HTTP requests served by Bijih.\n")
	buf.WriteString("# TYPE bijih_http_requests_total counter\n")
	fmt.Fprintf(&buf, "bijih_http_requests_total %d\n", s.requestsTotal.Load())

	buf.WriteString("# HELP bijih_http_request_duration_seconds HTTP request latency distribution in seconds.\n")
	buf.WriteString("# TYPE bijih_http_request_duration_seconds histogram\n")
	for i, lbl := range httpDurationLabels {
		fmt.Fprintf(&buf, "bijih_http_request_duration_seconds_bucket{le=%q} %d\n", lbl, s.histBuckets[i].Load())
	}
	fmt.Fprintf(&buf, "bijih_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", s.histBuckets[len(httpDurationBuckets)].Load())
	fmt.Fprintf(&buf, "bijih_http_request_duration_seconds_sum %.6f\n", float64(s.histSumNanos.Load())/1e9)
	fmt.Fprintf(&buf, "bijih_http_request_duration_seconds_count %d\n", s.histCount.Load())

	buf.WriteString("# HELP bijih_gateway_wal_bytes Current size in bytes of the live gateway CRC32C WAL spool.\n")
	buf.WriteString("# TYPE bijih_gateway_wal_bytes gauge\n")
	fmt.Fprintf(&buf, "bijih_gateway_wal_bytes %d\n", walBytes)

	buf.WriteString("# HELP bijih_gateway_edge_buffered_frames Number of telemetry frames buffered locally during an LTE cut.\n")
	buf.WriteString("# TYPE bijih_gateway_edge_buffered_frames gauge\n")
	fmt.Fprintf(&buf, "bijih_gateway_edge_buffered_frames %d\n", edgeBuffered)

	buf.WriteString("# HELP bijih_gateway_duplicates_dropped_total Total duplicate telemetry frames dropped idempotently by the live gateway.\n")
	buf.WriteString("# TYPE bijih_gateway_duplicates_dropped_total counter\n")
	fmt.Fprintf(&buf, "bijih_gateway_duplicates_dropped_total %d\n", dupsDropped)

	buf.WriteString("# HELP bijih_sap_outbox_delivered_total Total work orders delivered to the Mock SAP S/4HANA OData endpoint.\n")
	buf.WriteString("# TYPE bijih_sap_outbox_delivered_total counter\n")
	fmt.Fprintf(&buf, "bijih_sap_outbox_delivered_total %d\n", sapDelivered)

	buf.WriteString("# HELP bijih_sap_outbox_retried_total Total SAP outbox retry attempts recorded.\n")
	buf.WriteString("# TYPE bijih_sap_outbox_retried_total counter\n")
	fmt.Fprintf(&buf, "bijih_sap_outbox_retried_total %d\n", sapRetried)

	buf.WriteString("# HELP bijih_sap_outbox_dlq_total Total SAP outbox deliveries routed to the dead-letter queue.\n")
	buf.WriteString("# TYPE bijih_sap_outbox_dlq_total counter\n")
	fmt.Fprintf(&buf, "bijih_sap_outbox_dlq_total %d\n", sapDLQ)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleRules(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Catalog)
}

func (s *Server) handleListRuns(w http.ResponseWriter, _ *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	runs, err := s.deps.Store.ListRuns()
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "failed to list shift runs")
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	runID := r.PathValue("id")
	run, err := s.deps.Store.GetRun(runID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	// Live-verify the SHA-256 audit hash chain on every read rather than trusting stored flags.
	valid, vErr := erp.VerifyAuditChain(run.AuditLog)
	run.AuditChainValid = vErr == nil && valid
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleDeleteRun(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.deps.Store.DeleteRun(safeID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.refreshMetricsCache()
	writeJSON(w, http.StatusOK, map[string]string{"deleted": safeID})
}

func (s *Server) handleExportRun(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.deps.Store.GetRun(safeID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}

	var (
		data        []byte
		contentType string
		filename    string
	)
	switch format {
	case "json":
		data, err = report.FormatJSON(run)
		contentType = "application/json; charset=utf-8"
		filename = safeID + ".json"
	case "csv":
		data, err = report.FormatCSV(run)
		contentType = "text/csv; charset=utf-8"
		filename = safeID + "-alerts.csv"
	case "markdown", "md":
		data, err = report.FormatMarkdown(run)
		contentType = "text/markdown; charset=utf-8"
		filename = safeID + ".md"
	case "handover":
		data, err = report.FormatHandover(run)
		contentType = "text/markdown; charset=utf-8"
		filename = safeID + "-handover.md"
	case "sarif":
		data, err = report.FormatSARIF(run, s.deps.Catalog)
		contentType = "application/sarif+json; charset=utf-8"
		filename = safeID + ".sarif.json"
	case "text", "txt":
		data, err = report.FormatText(run)
		contentType = "text/plain; charset=utf-8"
		filename = safeID + ".txt"
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("unsupported export format %q (allowed: json, csv, markdown, handover, sarif, text)", format))
		return
	}
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "failed to format export")
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleExportWorkOrders(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.deps.Store.GetRun(safeID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "odata"
	}

	var (
		data        []byte
		contentType string
		filename    string
	)
	switch format {
	case "odata":
		data, err = erp.ExportSAPODataJSON(run.WorkOrders)
		contentType = "application/json; charset=utf-8"
		filename = safeID + "-workorders.odata.json"
	case "csv":
		data, err = erp.ExportSafeCSV(run.WorkOrders)
		contentType = "text/csv; charset=utf-8"
		filename = safeID + "-workorders.csv"
	case "json":
		data, err = json.MarshalIndent(run.WorkOrders, "", "  ")
		contentType = "application/json; charset=utf-8"
		filename = safeID + "-workorders.json"
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("unsupported work order export format %q (allowed: odata, csv, json)", format))
		return
	}
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "failed to export work orders")
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.deps.Store.GetRun(safeID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	valid, vErr := erp.VerifyAuditChain(run.AuditLog)
	errStr := ""
	if vErr != nil {
		errStr = vErr.Error()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":  safeID,
		"valid":   valid && vErr == nil,
		"entries": len(run.AuditLog),
		"error":   errStr,
	})
}

func (s *Server) handleAuditTamperTest(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.deps.Store.GetRun(safeID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	res := erp.SimulateTamperCheck(run.AuditLog)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	baseID := strings.TrimSpace(r.URL.Query().Get("base"))
	candID := strings.TrimSpace(r.URL.Query().Get("cand"))
	if baseID == "" || candID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "both base and cand query parameters are required")
		return
	}

	baseRun, err := s.deps.Store.GetRun(baseID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	candRun, err := s.deps.Store.GetRun(candID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}

	diff := report.DiffRuns(baseRun, candRun)
	writeJSON(w, http.StatusOK, diff)
}

type workOrderActionRequest struct {
	Action string `json:"action"`
	Actor  string `json:"actor"`
	Role   string `json:"role"`
	Note   string `json:"note"`
	Async  bool   `json:"async"`
}

type replayDLQRequest struct {
	Actor string `json:"actor"`
	Role  string `json:"role"`
	Note  string `json:"note"`
	Async bool   `json:"async"`
}

func (s *Server) handleWorkOrderAction(w http.ResponseWriter, r *http.Request) {
	safeRunID, orderID, ok := validateWorkOrderPath(w, r)
	if !ok {
		return
	}
	var req workOrderActionRequest
	if code, msg := decodeJSONStrict(w, r, maxActionBodyBytes, &req); code != 0 {
		writeErrorJSON(w, code, msg)
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "approve", "dispatch", "close", "reject", "replay_dlq":
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("invalid action %q (allowed: approve, dispatch, close, reject, replay_dlq)", req.Action))
		return
	}
	s.executeWorkOrderAction(w, r, safeRunID, orderID, action, req.Actor, req.Role, req.Note, req.Async)
}

func (s *Server) handleWorkOrderReplayDLQ(w http.ResponseWriter, r *http.Request) {
	safeRunID, orderID, ok := validateWorkOrderPath(w, r)
	if !ok {
		return
	}
	var req replayDLQRequest
	if code, msg := decodeJSONStrict(w, r, maxActionBodyBytes, &req); code != 0 {
		writeErrorJSON(w, code, msg)
		return
	}
	s.executeWorkOrderAction(w, r, safeRunID, orderID, "replay_dlq", req.Actor, req.Role, req.Note, req.Async)
}

func validateWorkOrderPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	safeRunID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return "", "", false
	}
	orderID := strings.TrimSpace(r.PathValue("orderId"))
	if orderID == "" || len(orderID) > maxOrderIDLength || strings.ContainsAny(orderID, `/\`) {
		writeErrorJSON(w, http.StatusBadRequest, "invalid orderId")
		return "", "", false
	}
	return safeRunID, orderID, true
}

func (s *Server) executeWorkOrderAction(w http.ResponseWriter, r *http.Request, safeRunID, orderID, action, actor, role, note string, async bool) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = defaultOperatorName
	}
	if len(actor) > maxActorLength {
		writeErrorJSON(w, http.StatusBadRequest, "actor exceeds maximum length")
		return
	}
	role = strings.TrimSpace(role)
	if len(role) > maxRoleLength {
		writeErrorJSON(w, http.StatusBadRequest, "role exceeds maximum length")
		return
	}
	note = strings.TrimSpace(note)
	if len(note) > maxNoteLength {
		writeErrorJSON(w, http.StatusBadRequest, "note exceeds maximum length")
		return
	}

	if s.deps.OnWorkOrderV2 == nil && s.deps.OnWorkOrder == nil {
		writeErrorJSON(w, http.StatusConflict, "work order workflow handler is not configured")
		return
	}

	onProgress := s.makeSAPProgressCallback(safeRunID)

	if async && (action == "dispatch" || action == "replay_dlq") && s.deps.OnWorkOrderV2 != nil && s.deps.Store != nil {
		// Guard against spawning tracked workers concurrently with Shutdown().
		s.asyncMu.Lock()
		if s.shuttingDown {
			s.asyncMu.Unlock()
			writeErrorJSON(w, http.StatusServiceUnavailable, "server is shutting down")
			return
		}
		// Reserve a bounded worker slot before transitioning the persisted order to DELIVERING.
		select {
		case s.asyncSem <- struct{}{}:
		default:
			s.asyncMu.Unlock()
			writeErrorJSON(w, http.StatusServiceUnavailable, "too many concurrent SAP deliveries in flight")
			return
		}
		s.asyncWG.Add(1)
		s.asyncMu.Unlock()

		fromDLQOnly := action == "replay_dlq"
		var delivering domain.WorkOrder
		_, err := s.deps.Store.UpdateRun(safeRunID, func(run *domain.ShiftRun) error {
			ob := erp.LoadOutbox(run.WorkOrders, run.AuditLog)
			wo, _, err := ob.BeginDelivery(orderID, actor, role, fromDLQOnly, time.Now().UTC())
			if err != nil {
				return err
			}
			delivering = wo
			run.WorkOrders = ob.List()
			run.AuditLog = ob.AuditLog()
			valid, vErr := erp.VerifyAuditChain(run.AuditLog)
			run.AuditChainValid = vErr == nil && valid
			return nil
		})
		if err != nil {
			<-s.asyncSem
			s.asyncWG.Done()
			s.writeActionError(w, err)
			return
		}

		s.refreshMetricsCache()
		go func() {
			defer s.asyncWG.Done()
			defer func() { <-s.asyncSem }()
			bgCtx, cancel := context.WithTimeout(s.ctx, asyncDispatchTimeout)
			defer cancel()

			// Phase 2 (no store lock held): execute SAP OData delivery with retries.
			outcome := erp.DeliverToSAP(bgCtx, s.deps.SAP, delivering, onProgress)

			// Phase 3 (brief store lock): finalize to DISPATCHED or FAILED_DLQ and audit.
			var finalized domain.WorkOrder
			_, finErr := s.deps.Store.UpdateRun(safeRunID, func(run *domain.ShiftRun) error {
				ob := erp.LoadOutbox(run.WorkOrders, run.AuditLog)
				wo, err := ob.CompleteDelivery(orderID, actor, role, note, domain.WorkOrderDelivering, outcome, time.Now().UTC())
				if err != nil {
					return err
				}
				finalized = wo
				run.WorkOrders = ob.List()
				run.AuditLog = ob.AuditLog()
				valid, vErr := erp.VerifyAuditChain(run.AuditLog)
				run.AuditChainValid = vErr == nil && valid
				return nil
			})
			if finErr != nil {
				s.logger.Warn("async work order delivery finalization failed", "run_id", safeRunID, "order_id", orderID, "action", action, "err", finErr)
			} else {
				s.logger.Info("async work order delivery completed", "run_id", safeRunID, "order_id", orderID, "action", action, "actor", actor, "role", role, "status", finalized.Status, "erp_id", finalized.ExternalERPOrderID)
			}
			s.refreshMetricsCache()
		}()
		writeJSON(w, http.StatusAccepted, delivering)
		return
	}

	var (
		wo  domain.WorkOrder
		err error
	)
	if s.deps.OnWorkOrderV2 != nil {
		wo, err = s.deps.OnWorkOrderV2(r.Context(), safeRunID, orderID, action, actor, role, note, onProgress)
	} else {
		wo, err = s.deps.OnWorkOrder(safeRunID, orderID, action, actor, note)
	}
	if err != nil {
		s.writeActionError(w, err)
		return
	}
	s.refreshMetricsCache()
	writeJSON(w, http.StatusOK, wo)
}

func (s *Server) makeSAPProgressCallback(runID string) func(erp.DeliveryProgress) {
	if s.deps.Gateway == nil {
		return nil
	}
	gw := s.deps.Gateway
	return func(prog erp.DeliveryProgress) {
		switch prog.Status {
		case domain.WorkOrderDelivering:
			gw.RecordSAPRetry()
			gw.EmitEvent(gateway.LiveEvent{
				Type:     "sap_retry",
				Headline: fmt.Sprintf("SAP delivery attempt %d/%d failed for %s — retrying", prog.Attempt, prog.MaxAttempts, prog.OrderID),
				Detail:   prog.Error,
				Data:     map[string]any{"run_id": runID, "progress": prog},
			})
		case domain.WorkOrderDispatched:
			gw.EmitEvent(gateway.LiveEvent{
				Type:     "sap_delivered",
				Headline: fmt.Sprintf("SAP PM order %s created for %s (attempt %d/%d)", prog.ExternalERPOrderID, prog.OrderID, prog.Attempt, prog.MaxAttempts),
				Data:     map[string]any{"run_id": runID, "progress": prog},
			})
		case domain.WorkOrderDLQ:
			gw.RecordSAPDLQ()
			gw.EmitEvent(gateway.LiveEvent{
				Type:     "sap_dlq",
				Headline: fmt.Sprintf("SAP delivery exhausted for %s — moved to DLQ", prog.OrderID),
				Detail:   prog.Error,
				Data:     map[string]any{"run_id": runID, "progress": prog},
			})
		}
		// Gateway/SAP counters are read live in-memory by handleMetrics, and the store cache
		// refreshes immediately after delivery completes.
	}
}

func (s *Server) writeActionError(w http.ResponseWriter, err error) {
	status := classifyActionError(err)
	if status == http.StatusInternalServerError {
		writeErrorJSON(w, status, "internal error applying work order action")
		return
	}
	writeErrorJSON(w, status, err.Error())
}

type simulateRunRequest struct {
	Scenario        string `json:"scenario"`
	Seed            int64  `json:"seed"`
	RunID           string `json:"run_id"`
	SimulateTornWAL bool   `json:"simulate_torn_wal"`
}

func (s *Server) handleSimulateRun(w http.ResponseWriter, r *http.Request) {
	if s.deps.OnSimulate == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "simulation handler is not configured")
		return
	}
	var req simulateRunRequest
	if code, msg := decodeJSONStrict(w, r, maxControlBodyBytes, &req); code != 0 {
		writeErrorJSON(w, code, msg)
		return
	}
	runID := strings.TrimSpace(req.RunID)
	if runID != "" {
		safeID, err := store.SanitizeRunID(runID)
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, err.Error())
			return
		}
		runID = safeID
	}
	run, err := s.deps.OnSimulate(strings.TrimSpace(req.Scenario), runID, req.Seed, req.SimulateTornWAL)
	if err != nil {
		status := classifyActionError(err)
		if status == http.StatusInternalServerError {
			writeErrorJSON(w, status, "failed to simulate shift run")
			return
		}
		writeErrorJSON(w, status, err.Error())
		return
	}
	s.refreshMetricsCache()
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) handleUploadRun(w http.ResponseWriter, r *http.Request) {
	if s.deps.OnUpload == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "upload handler is not configured")
		return
	}
	mediaType, _, ctErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ctErr != nil {
		writeErrorJSON(w, http.StatusUnsupportedMediaType, "Content-Type must be text/csv, application/x-ndjson, application/ndjson, or text/plain")
		return
	}
	switch mediaType {
	case "text/csv", "application/x-ndjson", "application/ndjson", "text/plain":
	default:
		writeErrorJSON(w, http.StatusUnsupportedMediaType, "Content-Type must be text/csv, application/x-ndjson, application/ndjson, or text/plain")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "upload payload exceeds 4 MiB limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "failed to read upload payload")
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "upload payload is empty")
		return
	}

	filename := sanitizeFilename(r.URL.Query().Get("filename"))
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		switch {
		case strings.HasSuffix(strings.ToLower(filename), ".csv") || mediaType == "text/csv":
			format = "csv"
		case strings.HasSuffix(strings.ToLower(filename), ".ndjson") || mediaType == "application/x-ndjson" || mediaType == "application/ndjson":
			format = "ndjson"
		}
	}
	if format != "csv" && format != "ndjson" {
		writeErrorJSON(w, http.StatusBadRequest, "format must be csv or ndjson")
		return
	}

	// Upload intentionally bypasses gateway.LTECut so offline field logs always evaluate immediately.
	run, err := s.deps.OnUpload(format, body, filename)
	if err != nil {
		status := classifyUploadError(err)
		if status == http.StatusInternalServerError {
			writeErrorJSON(w, status, "failed to evaluate uploaded telemetry")
			return
		}
		writeErrorJSON(w, status, err.Error())
		return
	}
	s.refreshMetricsCache()
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) handleTemplate(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(strings.TrimSpace(r.PathValue("format")))
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="bijih-sample-telemetry.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(spool.SampleCSVTemplate())
	case "ndjson":
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="bijih-sample-telemetry.ndjson"`)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(spool.SampleNDJSONTemplate())
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("unsupported template format %q (allowed: csv, ndjson)", format))
	}
}

type whatIfRequest struct {
	Input          domain.MassBalanceInput `json:"input"`
	Save           bool                    `json:"save"`
	RunID          string                  `json:"run_id"`
	CuPriceUSDPerT float64                 `json:"cu_price_usd_per_t"`
	AuPriceUSDPerG float64                 `json:"au_price_usd_per_g"`
}

func (s *Server) handleWhatIf(w http.ResponseWriter, r *http.Request) {
	var req whatIfRequest
	if code, msg := decodeJSONStrict(w, r, maxActionBodyBytes, &req); code != 0 {
		writeErrorJSON(w, code, msg)
		return
	}
	if math.IsNaN(req.CuPriceUSDPerT) || math.IsInf(req.CuPriceUSDPerT, 0) || req.CuPriceUSDPerT < 0 {
		writeErrorJSON(w, http.StatusBadRequest, "cu_price_usd_per_t must be a finite non-negative number")
		return
	}
	if math.IsNaN(req.AuPriceUSDPerG) || math.IsInf(req.AuPriceUSDPerG, 0) || req.AuPriceUSDPerG < 0 {
		writeErrorJSON(w, http.StatusBadRequest, "au_price_usd_per_g must be a finite non-negative number")
		return
	}

	cuPrice := req.CuPriceUSDPerT
	if cuPrice == 0 {
		cuPrice = defaultCuPriceUSDPerT
	}
	auPrice := req.AuPriceUSDPerG
	if auPrice == 0 {
		auPrice = defaultAuPriceUSDPerG
	}

	rep, err := reconcile.Reconcile(req.Input)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}

	now := time.Now().UTC()
	shiftID := strings.TrimSpace(req.Input.ShiftID)
	if shiftID == "" {
		shiftID = "WHATIF-SHIFT"
	}
	tmpRun := domain.ShiftRun{
		ShiftID:         shiftID,
		Scenario:        "what_if",
		CreatedAt:       now,
		HealthScore:     domain.ComputeHealthScore(rep.Alerts),
		Alerts:          rep.Alerts,
		Reconciliation:  &rep,
		AuditChainValid: true,
	}
	verdict := domain.BuildShiftVerdict(tmpRun)

	var impactUSD int64
	if !rep.Balanced {
		cuTonnes := math.Abs(float64(rep.UnaccountedCuMg)) / 1e9
		auGrams := math.Abs(float64(rep.UnaccountedAuUg)) / 1e6
		impactUSD = int64(math.Round(cuTonnes*cuPrice + auGrams*auPrice))
		if impactUSD > 0 {
			verdict.EstimatedImpactUSD = impactUSD
			verdict.ValuationNote = fmt.Sprintf("Illustrative estimate using $%.0f/t Cu and $%.0f/g Au reference prices (not live market feeds).", cuPrice, auPrice)
		}
	}
	tmpRun.Verdict = &verdict

	var savedRunID string
	if req.Save {
		if s.deps.Store == nil {
			writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
			return
		}
		if strings.TrimSpace(req.RunID) != "" {
			safeID, idErr := store.SanitizeRunID(strings.TrimSpace(req.RunID))
			if idErr != nil {
				writeErrorJSON(w, http.StatusBadRequest, idErr.Error())
				return
			}
			savedRunID = safeID
		} else {
			savedRunID = "whatif-" + domain.DeterministicID("wi", shiftID, now.Format(time.RFC3339Nano))[3:]
		}
		tmpRun.RunID = savedRunID
		if err := s.deps.Store.SaveRun(tmpRun); err != nil {
			s.writeStoreError(w, err)
			return
		}
		s.refreshMetricsCache()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"report":               rep,
		"verdict":              verdict,
		"estimated_impact_usd": impactUSD,
		"saved_run_id":         savedRunID,
	})
}

func (s *Server) handleV1Ingest(w http.ResponseWriter, r *http.Request) {
	if s.deps.Gateway == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "live gateway is not configured")
		return
	}
	mediaType, _, ctErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ctErr != nil {
		writeErrorJSON(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json, application/x-ndjson, application/ndjson, or text/plain")
		return
	}
	switch mediaType {
	case "application/json", "application/x-ndjson", "application/ndjson", "text/plain":
	default:
		writeErrorJSON(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json, application/x-ndjson, application/ndjson, or text/plain")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "ingest payload exceeds 4 MiB limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "failed to read ingest payload")
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "ingest payload is empty")
		return
	}

	var frames []domain.TelemetryFrame
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &frames); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "invalid JSON array payload")
			return
		}
		for i, f := range frames {
			if err := domain.ValidateFrame(f); err != nil {
				writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("frame %d: %v", i, err))
				return
			}
		}
	} else {
		frames, err = spool.ReadNDJSON(bytes.NewReader(trimmed))
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if len(frames) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "ingest payload contains no telemetry frames")
		return
	}

	state, err := s.deps.Gateway.IngestFrames(frames)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "failed to ingest frames")
		return
	}
	s.refreshMetricsCache()
	writeJSON(w, http.StatusAccepted, state)
}

func (s *Server) handleLiveState(w http.ResponseWriter, _ *http.Request) {
	if s.deps.Gateway == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "live gateway is not configured")
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Gateway.State())
}

type chaosRequest struct {
	Action   string `json:"action"`
	Enabled  bool   `json:"enabled"`
	Scenario string `json:"scenario"`
	Seed     int64  `json:"seed"`
}

func (s *Server) handleLiveChaos(w http.ResponseWriter, r *http.Request) {
	if s.deps.Gateway == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "live gateway is not configured")
		return
	}
	var req chaosRequest
	if code, msg := decodeJSONStrict(w, r, maxControlBodyBytes, &req); code != 0 {
		writeErrorJSON(w, code, msg)
		return
	}

	var (
		state   gateway.LiveState
		tornRes *gateway.TornWALResult
		err     error
	)
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "lte_cut":
		state = s.deps.Gateway.SetLTECut(req.Enabled)
	case "sap_outage":
		state = s.deps.Gateway.SetSAPOutage(req.Enabled)
	case "inject_torn_wal":
		res, injErr := s.deps.Gateway.InjectTornWAL()
		if injErr != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "failed to inject torn WAL tail")
			return
		}
		tornRes = &res
		state = s.deps.Gateway.State()
	case "flush_edge":
		state, err = s.deps.Gateway.FlushEdgeBuffer()
	case "send_burst":
		sc, scErr := parseSimScenario(req.Scenario, sim.ScenarioFaultShift)
		if scErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, scErr.Error())
			return
		}
		state, err = s.deps.Gateway.SendLiveBurst(sc, req.Seed)
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("invalid chaos action %q", req.Action))
		return
	}
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "chaos action failed")
		return
	}
	s.refreshMetricsCache()

	resp := map[string]any{"state": state}
	if tornRes != nil {
		resp["torn_wal"] = tornRes
	}
	writeJSON(w, http.StatusOK, resp)
}

type liveSimRequest struct {
	Action     string `json:"action"`
	Scenario   string `json:"scenario"`
	IntervalMs int    `json:"interval_ms"`
	Fault      string `json:"fault"`
}

func (s *Server) handleLiveSim(w http.ResponseWriter, r *http.Request) {
	if s.deps.Gateway == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "live gateway is not configured")
		return
	}
	var req liveSimRequest
	if code, msg := decodeJSONStrict(w, r, maxControlBodyBytes, &req); code != 0 {
		writeErrorJSON(w, code, msg)
		return
	}

	var (
		state gateway.LiveState
		err   error
	)
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "start":
		sc, scErr := parseSimScenario(req.Scenario, sim.ScenarioNominal)
		if scErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, scErr.Error())
			return
		}
		state = s.deps.Gateway.StartLiveSim(sc, req.IntervalMs)
	case "stop":
		state = s.deps.Gateway.StopLiveSim()
	case "inject_fault":
		state, err = s.deps.Gateway.InjectLiveFault(req.Fault)
		if err != nil {
			status := classifyActionError(err)
			if status == http.StatusInternalServerError {
				writeErrorJSON(w, status, "failed to inject live fault")
				return
			}
			writeErrorJSON(w, status, err.Error())
			return
		}
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("invalid live sim action %q (allowed: start, stop, inject_fault)", req.Action))
		return
	}
	s.refreshMetricsCache()
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleLiveStream(w http.ResponseWriter, r *http.Request) {
	if s.deps.Gateway == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "live gateway is not configured")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrorJSON(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	// Clear http.Server.WriteTimeout so long-lived SSE streams stay open cleanly.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	setSSEHeaders(w.Header())
	w.WriteHeader(http.StatusOK)

	ch, unsub := s.deps.Gateway.Subscribe()
	defer unsub()

	if err := writeSSEEvent(w, flusher, "state", s.deps.Gateway.State()); err != nil {
		return
	}

	keepalive := time.NewTicker(sseKeepaliveInterval)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			evType := ev.Type
			if evType == "" {
				evType = "message"
			}
			if err := writeSSEEvent(w, flusher, evType, ev); err != nil {
				return
			}
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleRunStream(w http.ResponseWriter, r *http.Request) {
	if s.deps.Store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.deps.Store.GetRun(safeID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErrorJSON(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	// Clear http.Server.WriteTimeout so deterministic replays never time out mid-shift.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	delay := replayDelay(r.URL.Query().Get("speed"), r.URL.Query().Get("test"))
	ticks, byTS := indexRunTicks(run.TelemetrySeries)

	setSSEHeaders(w.Header())
	w.WriteHeader(http.StatusOK)

	if err := writeSSEEvent(w, flusher, "meta", map[string]any{
		"run_id":         run.RunID,
		"shift_id":       run.ShiftID,
		"scenario":       run.Scenario,
		"total_ticks":    len(ticks),
		"speed_delay_ms": delay.Milliseconds(),
		"health_score":   run.HealthScore,
	}); err != nil {
		return
	}

	for i, ts := range ticks {
		if r.Context().Err() != nil || s.ctx.Err() != nil {
			return
		}
		isLast := i == len(ticks)-1
		alerts := make([]domain.Alert, 0)
		seenAlertIDs := make(map[string]struct{}, len(run.Alerts))
		for _, a := range run.Alerts {
			if isLast || !a.Timestamp.After(ts) {
				alerts = append(alerts, a)
				if a.ID != "" {
					seenAlertIDs[a.ID] = struct{}{}
				}
			}
		}
		orders := make([]domain.WorkOrder, 0)
		for _, wo := range run.WorkOrders {
			if isLast {
				orders = append(orders, wo)
				continue
			}
			if _, ok := seenAlertIDs[wo.AlertID]; ok {
				orders = append(orders, wo)
			}
		}
		if err := writeSSEEvent(w, flusher, "tick", map[string]any{
			"tick":        i + 1,
			"total_ticks": len(ticks),
			"timestamp":   ts,
			"readings":    byTS[ts],
			"alerts":      alerts,
			"work_orders": orders,
		}); err != nil {
			return
		}
		if !isLast {
			timer := time.NewTimer(delay)
			select {
			case <-r.Context().Done():
				timer.Stop()
				return
			case <-s.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}

	_ = writeSSEEvent(w, flusher, "done", map[string]any{
		"run_id":           run.RunID,
		"total_ticks":      len(ticks),
		"health_score":     run.HealthScore,
		"alert_count":      len(run.Alerts),
		"work_order_count": len(run.WorkOrders),
	})
}

func setSSEHeaders(h http.Header) {
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func replayDelay(speed, testFlag string) time.Duration {
	if testFlag == "1" {
		return 5 * time.Millisecond
	}
	switch strings.ToLower(strings.TrimSpace(speed)) {
	case "0", "fast":
		return 5 * time.Millisecond
	case "10":
		return 35 * time.Millisecond
	case "4":
		return 120 * time.Millisecond
	default:
		return 450 * time.Millisecond
	}
}

func indexRunTicks(series map[string][]domain.TelemetryPoint) ([]time.Time, map[time.Time]map[string]domain.TelemetryPoint) {
	byTS := make(map[time.Time]map[string]domain.TelemetryPoint)
	for assetID, points := range series {
		for _, pt := range points {
			ts := pt.Timestamp.UTC()
			if byTS[ts] == nil {
				byTS[ts] = make(map[string]domain.TelemetryPoint)
			}
			byTS[ts][assetID] = pt
		}
	}
	ticks := make([]time.Time, 0, len(byTS))
	for ts := range byTS {
		ticks = append(ticks, ts)
	}
	slices.SortFunc(ticks, func(a, b time.Time) int {
		return a.Compare(b)
	})
	return ticks, byTS
}

func parseSimScenario(raw string, def sim.Scenario) (sim.Scenario, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return def, nil
	}
	switch s {
	case string(sim.ScenarioNominal):
		return sim.ScenarioNominal, nil
	case string(sim.ScenarioFaultShift):
		return sim.ScenarioFaultShift, nil
	case string(sim.ScenarioOutageStorm):
		return sim.ScenarioOutageStorm, nil
	case string(sim.ScenarioSmelterUpset):
		return sim.ScenarioSmelterUpset, nil
	default:
		return "", fmt.Errorf("unknown scenario %q (expected nominal|fault_shift|outage_storm|smelter_upset)", raw)
	}
}

func sanitizeFilename(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	base := path.Base(strings.ReplaceAll(trimmed, `\`, "/"))
	var b strings.Builder
	for i := 0; i < len(base) && b.Len() < 120; i++ {
		c := base[i]
		if c >= 32 && c != 127 {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidRunID):
		writeErrorJSON(w, http.StatusBadRequest, "invalid run_id")
	case errors.Is(err, store.ErrNotFound):
		writeErrorJSON(w, http.StatusNotFound, "run not found")
	default:
		writeErrorJSON(w, http.StatusInternalServerError, "internal storage error")
	}
}

func classifyActionError(err error) int {
	if errors.Is(err, store.ErrInvalidRunID) {
		return http.StatusBadRequest
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return http.StatusNotFound
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "separation of duties"), strings.Contains(lower, "in flight"):
		return http.StatusConflict
	case strings.Contains(lower, "not found"), strings.Contains(lower, "unknown work order"), strings.Contains(lower, "does not exist"):
		return http.StatusNotFound
	case strings.Contains(lower, "invalid"), strings.Contains(lower, "required"), strings.Contains(lower, "unsupported"),
		strings.Contains(lower, "unknown scenario"), strings.Contains(lower, "unknown live fault"):
		return http.StatusBadRequest
	case strings.Contains(lower, "conflict"), strings.Contains(lower, "transition"), strings.Contains(lower, "cannot"),
		strings.Contains(lower, "already"), strings.Contains(lower, "status"), strings.Contains(lower, "state"),
		strings.Contains(lower, "closed"), strings.Contains(lower, "rejected"):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func classifyUploadError(err error) int {
	if errors.Is(err, store.ErrInvalidRunID) {
		return http.StatusBadRequest
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "csv"), strings.Contains(lower, "ndjson"), strings.Contains(lower, "invalid"),
		strings.Contains(lower, "missing"), strings.Contains(lower, "empty"), strings.Contains(lower, "exceeds"),
		strings.Contains(lower, "unsupported"), strings.Contains(lower, "no telemetry"), strings.Contains(lower, "row "),
		strings.Contains(lower, "line "), strings.Contains(lower, "timestamp"):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
