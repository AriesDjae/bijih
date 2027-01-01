package erp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"github.com/AriesDjae/bijih/internal/domain"
)

// MockSAPPath is the simulated SAP S/4HANA OData MaintenanceNotification endpoint.
const MockSAPPath = "/mock-sap/sap/opu/odata/sap/API_MAINTNOTIFICATION/MaintenanceNotification"

const maxSAPRequestBytes = 64 << 10

// SAPServerStats reports cumulative request and outage metrics for MockSAPServer.
type SAPServerStats struct {
	Outage           bool   `json:"outage"`
	DeliveredTotal   uint64 `json:"delivered_total"`
	DuplicatesReused uint64 `json:"duplicates_reused"`
	FailedOutage     uint64 `json:"failed_outage"`
	LastERPOrderID   string `json:"last_erp_order_id,omitempty"`
}

// MockSAPServer simulates a SAP S/4HANA OData endpoint with CSRF token validation,
// Idempotency-Key deduplication, and toggleable gateway outage injection.
type MockSAPServer struct {
	mu               sync.Mutex
	csrfTokens       map[string]struct{}
	byIdemKey        map[string]string
	nextSeq          uint64
	outage           bool
	deliveredTotal   uint64
	duplicatesReused uint64
	failedOutage     uint64
	lastERPOrderID   string
}

// NewMockSAPServer constructs a ready MockSAPServer with sequential IDs starting at SAP-PM-10000001.
func NewMockSAPServer() *MockSAPServer {
	return &MockSAPServer{
		csrfTokens: make(map[string]struct{}),
		byIdemKey:  make(map[string]string),
		nextSeq:    10000001,
	}
}

// SetOutage toggles simulated SAP gateway downtime (HTTP 503).
func (s *MockSAPServer) SetOutage(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outage = down
}

// IsOutage reports whether the simulated SAP gateway is currently unavailable.
func (s *MockSAPServer) IsOutage() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outage
}

// Stats returns a thread-safe snapshot of server metrics.
func (s *MockSAPServer) Stats() SAPServerStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SAPServerStats{
		Outage:           s.outage,
		DeliveredTotal:   s.deliveredTotal,
		DuplicatesReused: s.duplicatesReused,
		FailedOutage:     s.failedOutage,
		LastERPOrderID:   s.lastERPOrderID,
	}
}

// Handler returns the http.Handler serving MockSAPPath.
func (s *MockSAPServer) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != MockSAPPath {
			writeSAPJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}

		switch r.Method {
		case http.MethodGet:
			s.handleGet(w, r)
		case http.MethodPost:
			s.handlePost(w, r)
		default:
			writeSAPJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	})
}

func (s *MockSAPServer) handleGet(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("X-CSRF-Token")), "Fetch") {
		writeSAPJSON(w, http.StatusBadRequest, map[string]string{"error": "missing X-CSRF-Token: Fetch header"})
		return
	}

	s.mu.Lock()
	if s.outage {
		s.mu.Unlock()
		writeSAPJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "SAP S/4HANA OData gateway unavailable (simulated outage)"})
		return
	}
	token := generateCSRFToken()
	s.csrfTokens[token] = struct{}{}
	s.mu.Unlock()

	w.Header().Set("X-CSRF-Token", token)
	writeSAPJSON(w, http.StatusOK, map[string]any{"status": "ready", "csrf_issued": true})
}

func (s *MockSAPServer) handlePost(w http.ResponseWriter, r *http.Request) {
	csrf := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	s.mu.Lock()
	if s.outage {
		s.failedOutage++
		s.mu.Unlock()
		writeSAPJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "SAP S/4HANA OData gateway unavailable (simulated outage)"})
		return
	}
	_, validCSRF := s.csrfTokens[csrf]
	s.mu.Unlock()

	if csrf == "" || !validCSRF {
		writeSAPJSON(w, http.StatusForbidden, map[string]string{"error": "invalid or missing X-CSRF-Token"})
		return
	}
	if idemKey == "" {
		writeSAPJSON(w, http.StatusBadRequest, map[string]string{"error": "missing Idempotency-Key header"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSAPRequestBytes)
	var payload struct {
		NotificationType string `json:"NotificationType"`
		Equipment        string `json:"Equipment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeSAPJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "payload exceeds 64 KiB limit"})
			return
		}
		writeSAPJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outage {
		s.failedOutage++
		writeSAPJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "SAP S/4HANA OData gateway unavailable (simulated outage)"})
		return
	}
	if existing, dup := s.byIdemKey[idemKey]; dup {
		s.duplicatesReused++
		writeSAPJSON(w, http.StatusOK, map[string]any{
			"d": map[string]any{
				"MaintenanceNotification": existing,
				"IdempotentReplay":        true,
			},
		})
		return
	}

	erpID := fmt.Sprintf("SAP-PM-%d", s.nextSeq)
	s.nextSeq++
	s.byIdemKey[idemKey] = erpID
	s.deliveredTotal++
	s.lastERPOrderID = erpID
	writeSAPJSON(w, http.StatusCreated, map[string]any{
		"d": map[string]any{
			"MaintenanceNotification": erpID,
			"NotificationType":        payload.NotificationType,
			"Equipment":               payload.Equipment,
		},
	})
}

// DeliverNotification performs a real two-step OData round-trip (GET CSRF token,
// then POST with X-CSRF-Token and Idempotency-Key) directly against sap.Handler().
func DeliverNotification(ctx context.Context, sap *MockSAPServer, wo domain.WorkOrder) (string, error) {
	if sap == nil {
		return "", errors.New("mock SAP server is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	idemKey := strings.TrimSpace(wo.IdempotencyKey)
	if idemKey == "" {
		return "", errors.New("work order idempotency key is required for SAP delivery")
	}

	handler := sap.Handler()

	// Step 1: Fetch CSRF token.
	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, MockSAPPath, nil)
	if err != nil {
		return "", fmt.Errorf("build SAP CSRF request: %w", err)
	}
	getReq.Header.Set("X-CSRF-Token", "Fetch")
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		return "", fmt.Errorf("SAP CSRF fetch failed (HTTP %d): %s", getRec.Code, strings.TrimSpace(getRec.Body.String()))
	}
	token := strings.TrimSpace(getRec.Header().Get("X-CSRF-Token"))
	if token == "" {
		return "", errors.New("SAP CSRF response missing X-CSRF-Token header")
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Step 2: POST maintenance notification with CSRF token and Idempotency-Key.
	bodyBytes, err := json.Marshal(map[string]any{
		"NotificationID":     wo.ID,
		"IdempotencyKey":     idemKey,
		"NotificationType":   wo.NotificationType,
		"Priority":           wo.Priority,
		"Equipment":          wo.AssetID,
		"FunctionalLocation": wo.FunctionalLocation,
		"DamageCode":         wo.DamageCode,
		"ShortText":          wo.Summary,
	})
	if err != nil {
		return "", fmt.Errorf("encode SAP notification payload: %w", err)
	}
	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, MockSAPPath, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("build SAP POST request: %w", err)
	}
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("X-CSRF-Token", token)
	postReq.Header.Set("Idempotency-Key", idemKey)
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusCreated && postRec.Code != http.StatusOK {
		return "", fmt.Errorf("SAP notification delivery failed (HTTP %d): %s", postRec.Code, strings.TrimSpace(postRec.Body.String()))
	}

	var resp struct {
		D struct {
			MaintenanceNotification string `json:"MaintenanceNotification"`
		} `json:"d"`
	}
	if err := json.Unmarshal(postRec.Body.Bytes(), &resp); err != nil {
		return "", fmt.Errorf("decode SAP response: %w", err)
	}
	if resp.D.MaintenanceNotification == "" {
		return "", errors.New("SAP response missing MaintenanceNotification ID")
	}
	return resp.D.MaintenanceNotification, nil
}

func generateCSRFToken() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func writeSAPJSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
