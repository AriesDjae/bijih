package ui

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"sync/atomic"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/report"
	"github.com/AriesDjae/bijih/internal/store"
)

const (
	cspHeaderValue      = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
	maxActionBodyBytes  = 64 << 10 // 64 KiB
	maxOrderIDLength    = 128
	maxActorLength      = 128
	maxNoteLength       = 1024
	defaultOperatorName = "control-room-operator"
)

//go:embed assets/*
var embeddedAssets embed.FS

// WorkOrderActionFunc handles human-in-the-loop SAP PM work order transitions.
type WorkOrderActionFunc func(runID, orderID, action, actor, note string) (domain.WorkOrder, error)

// Server exposes the embedded Bijih Operations Console, JSON REST API, health probes,
// and Prometheus metrics endpoint.
type Server struct {
	store         *store.Store
	catalog       []domain.RuleMeta
	onWorkOrder   WorkOrderActionFunc
	assetsFS      fs.FS
	requestsTotal atomic.Uint64
}

// NewServer constructs a Bijih HTTP Server backed by store, rule catalog, and an optional
// work-order transition callback.
func NewServer(st *store.Store, catalog []domain.RuleMeta, onWorkOrder WorkOrderActionFunc) *Server {
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic(fmt.Sprintf("embed assets sub-fs: %v", err))
	}
	catCopy := make([]domain.RuleMeta, len(catalog))
	copy(catCopy, catalog)

	return &Server{
		store:       st,
		catalog:     catCopy,
		onWorkOrder: onWorkOrder,
		assetsFS:    sub,
	}
}

// Handler returns the root http.Handler with strict security headers and request metrics
// applied uniformly across every endpoint.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /assets/{path...}", s.handleAssets)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/rules", s.handleRules)
	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("GET /api/runs/{id}", s.handleGetRun)
	mux.HandleFunc("GET /api/runs/{id}/export", s.handleExportRun)
	mux.HandleFunc("GET /api/diff", s.handleDiff)
	mux.HandleFunc("POST /api/runs/{id}/workorders/{orderId}/action", s.handleWorkOrderAction)

	csrf := http.NewCrossOriginProtection()
	protected := csrf.Handler(mux)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requestsTotal.Add(1)
		applySecurityHeaders(w.Header())
		protected.ServeHTTP(w, r)
	})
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
	if s.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "runs": 0})
		return
	}
	runs, err := s.store.ListRuns()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "error": "store unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "runs": len(runs)})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	var runsTotal int
	var latestScore int
	var latestCuRatio float64
	sevCounts := map[domain.Severity]int{
		domain.SeverityCritical: 0,
		domain.SeverityHigh:     0,
		domain.SeverityMedium:   0,
		domain.SeverityLow:      0,
		domain.SeverityInfo:     0,
	}

	if s.store != nil {
		if runs, err := s.store.ListRuns(); err == nil {
			runsTotal = len(runs)
		}
		if latest, err := s.store.LatestRun(); err == nil {
			latestScore = latest.HealthScore
			for _, a := range latest.Alerts {
				sevCounts[a.Severity]++
			}
			if latest.Reconciliation != nil {
				latestCuRatio = float64(latest.Reconciliation.CuRecoveryBps) / 10000.0
			}
		}
	}

	var buf bytes.Buffer
	buf.WriteString("# HELP bijih_runs_total Total number of persisted shift evaluation runs.\n")
	buf.WriteString("# TYPE bijih_runs_total gauge\n")
	fmt.Fprintf(&buf, "bijih_runs_total %d\n", runsTotal)

	buf.WriteString("# HELP bijih_latest_health_score Operational health score (0-100) of the latest shift run.\n")
	buf.WriteString("# TYPE bijih_latest_health_score gauge\n")
	fmt.Fprintf(&buf, "bijih_latest_health_score %d\n", latestScore)

	buf.WriteString("# HELP bijih_latest_alerts_total Count of alerts by severity in the latest shift run.\n")
	buf.WriteString("# TYPE bijih_latest_alerts_total gauge\n")
	for _, sev := range []domain.Severity{
		domain.SeverityCritical,
		domain.SeverityHigh,
		domain.SeverityMedium,
		domain.SeverityLow,
		domain.SeverityInfo,
	} {
		fmt.Fprintf(&buf, "bijih_latest_alerts_total{severity=%q} %d\n", string(sev), sevCounts[sev])
	}

	buf.WriteString("# HELP bijih_latest_cu_recovery_ratio Copper recovery ratio (0.0-1.0) in the latest shift run.\n")
	buf.WriteString("# TYPE bijih_latest_cu_recovery_ratio gauge\n")
	fmt.Fprintf(&buf, "bijih_latest_cu_recovery_ratio %.4f\n", latestCuRatio)

	buf.WriteString("# HELP bijih_http_requests_total Total HTTP requests served by Bijih.\n")
	buf.WriteString("# TYPE bijih_http_requests_total counter\n")
	fmt.Fprintf(&buf, "bijih_http_requests_total %d\n", s.requestsTotal.Load())

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleRules(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.catalog)
}

func (s *Server) handleListRuns(w http.ResponseWriter, _ *http.Request) {
	if s.store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	runs, err := s.store.ListRuns()
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "failed to list shift runs")
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	runID := r.PathValue("id")
	run, err := s.store.GetRun(runID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleExportRun(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	safeID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.store.GetRun(safeID)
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
	case "sarif":
		data, err = report.FormatSARIF(run, s.catalog)
		contentType = "application/sarif+json; charset=utf-8"
		filename = safeID + ".sarif.json"
	case "text", "txt":
		data, err = report.FormatText(run)
		contentType = "text/plain; charset=utf-8"
		filename = safeID + ".txt"
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("unsupported export format %q (allowed: json, csv, markdown, sarif, text)", format))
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

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	baseID := strings.TrimSpace(r.URL.Query().Get("base"))
	candID := strings.TrimSpace(r.URL.Query().Get("cand"))
	if baseID == "" || candID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "both base and cand query parameters are required")
		return
	}

	baseRun, err := s.store.GetRun(baseID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	candRun, err := s.store.GetRun(candID)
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
	Note   string `json:"note"`
}

func (s *Server) handleWorkOrderAction(w http.ResponseWriter, r *http.Request) {
	mediaType, _, ctErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ctErr != nil || mediaType != "application/json" {
		writeErrorJSON(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}

	safeRunID, err := store.SanitizeRunID(r.PathValue("id"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	orderID := strings.TrimSpace(r.PathValue("orderId"))
	if orderID == "" || len(orderID) > maxOrderIDLength || strings.ContainsAny(orderID, `/\`) {
		writeErrorJSON(w, http.StatusBadRequest, "invalid orderId")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxActionBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req workOrderActionRequest
	if err := dec.Decode(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "request body exceeds 64 KiB limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeErrorJSON(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "approve", "dispatch", "close", "reject":
	default:
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("invalid action %q (allowed: approve, dispatch, close, reject)", req.Action))
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = defaultOperatorName
	}
	if len(actor) > maxActorLength {
		writeErrorJSON(w, http.StatusBadRequest, "actor exceeds maximum length")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > maxNoteLength {
		writeErrorJSON(w, http.StatusBadRequest, "note exceeds maximum length")
		return
	}

	if s.onWorkOrder == nil {
		writeErrorJSON(w, http.StatusConflict, "work order workflow handler is not configured")
		return
	}

	wo, err := s.onWorkOrder(safeRunID, orderID, action, actor, note)
	if err != nil {
		status := classifyActionError(err)
		if status == http.StatusInternalServerError {
			writeErrorJSON(w, status, "internal error applying work order action")
			return
		}
		writeErrorJSON(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, wo)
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
	case strings.Contains(lower, "not found"), strings.Contains(lower, "unknown work order"), strings.Contains(lower, "does not exist"):
		return http.StatusNotFound
	case strings.Contains(lower, "invalid"), strings.Contains(lower, "required"), strings.Contains(lower, "unsupported"):
		return http.StatusBadRequest
	case strings.Contains(lower, "conflict"), strings.Contains(lower, "transition"), strings.Contains(lower, "cannot"),
		strings.Contains(lower, "already"), strings.Contains(lower, "status"), strings.Contains(lower, "state"),
		strings.Contains(lower, "closed"), strings.Contains(lower, "rejected"):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
