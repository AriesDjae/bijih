package erp

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

type odataEnvelope struct {
	D odataResults `json:"d"`
}

type odataResults struct {
	Results []odataWorkOrder `json:"results"`
}

type odataMetadata struct {
	Type string `json:"type"`
}

type odataWorkOrder struct {
	Metadata           odataMetadata `json:"__metadata"`
	NotificationID     string        `json:"NotificationID"`
	ExternalERPOrderID string        `json:"ExternalERPOrderID,omitempty"`
	IdempotencyKey     string        `json:"IdempotencyKey"`
	NotificationType   string        `json:"NotificationType"`
	Priority           int           `json:"Priority"`
	Status             string        `json:"Status"`
	ShiftID            string        `json:"ShiftID"`
	EquipmentID        string        `json:"EquipmentID"`
	FunctionalLocation string        `json:"FunctionalLocation"`
	RuleID             string        `json:"RuleID"`
	AlertID            string        `json:"AlertID"`
	DamageCode         string        `json:"DamageCode"`
	ShortText          string        `json:"ShortText"`
	RecommendedAction  string        `json:"RecommendedAction"`
	ApprovedBy         string        `json:"ApprovedBy,omitempty"`
	ApproverRole       string        `json:"ApproverRole,omitempty"`
	DispatchedBy       string        `json:"DispatchedBy,omitempty"`
	DeliveryAttempts   int           `json:"DeliveryAttempts,omitempty"`
	LastDeliveryError  string        `json:"LastDeliveryError,omitempty"`
	DecisionNote       string        `json:"DecisionNote,omitempty"`
	CreatedAt          string        `json:"CreatedAt"`
	UpdatedAt          string        `json:"UpdatedAt"`
}

// ExportSAPODataJSON serializes work orders in a SAP PM OData v2-compatible JSON envelope
// ({"d":{"results":[...]}}), sorted deterministically by Priority ascending, then ID ascending.
func ExportSAPODataJSON(orders []domain.WorkOrder) ([]byte, error) {
	sorted := slices.Clone(orders)
	sortWorkOrders(sorted)

	results := make([]odataWorkOrder, 0, len(sorted))
	for _, wo := range sorted {
		results = append(results, odataWorkOrder{
			Metadata: odataMetadata{
				Type: "API_MAINTNOTIFICATION.MaintenanceNotificationType",
			},
			NotificationID:     wo.ID,
			ExternalERPOrderID: wo.ExternalERPOrderID,
			IdempotencyKey:     wo.IdempotencyKey,
			NotificationType:   wo.NotificationType,
			Priority:           wo.Priority,
			Status:             string(wo.Status),
			ShiftID:            wo.ShiftID,
			EquipmentID:        wo.AssetID,
			FunctionalLocation: wo.FunctionalLocation,
			RuleID:             wo.RuleID,
			AlertID:            wo.AlertID,
			DamageCode:         wo.DamageCode,
			ShortText:          wo.Summary,
			RecommendedAction:  wo.RecommendedAction,
			ApprovedBy:         wo.ApprovedBy,
			ApproverRole:       wo.ApproverRole,
			DispatchedBy:       wo.DispatchedBy,
			DeliveryAttempts:   wo.DeliveryAttempts,
			LastDeliveryError:  wo.LastDeliveryError,
			DecisionNote:       wo.DecisionNote,
			CreatedAt:          formatTimestamp(wo.CreatedAt),
			UpdatedAt:          formatTimestamp(wo.UpdatedAt),
		})
	}

	env := odataEnvelope{
		D: odataResults{
			Results: results,
		},
	}
	return json.MarshalIndent(env, "", "  ")
}

// ExportSafeCSV serializes work orders to CSV while neutralizing spreadsheet formula
// injection payloads (cells starting with =, +, -, @, \t, or \r are prefixed with ').
func ExportSafeCSV(orders []domain.WorkOrder) ([]byte, error) {
	sorted := slices.Clone(orders)
	sortWorkOrders(sorted)

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"id",
		"external_erp_order_id",
		"idempotency_key",
		"notification_type",
		"priority",
		"status",
		"shift_id",
		"asset_id",
		"functional_location",
		"rule_id",
		"alert_id",
		"damage_code",
		"summary",
		"recommended_action",
		"approved_by",
		"approver_role",
		"dispatched_by",
		"delivery_attempts",
		"last_delivery_error",
		"decision_note",
		"created_at",
		"updated_at",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, wo := range sorted {
		attempts := ""
		if wo.DeliveryAttempts > 0 {
			attempts = strconv.Itoa(wo.DeliveryAttempts)
		}
		row := []string{
			sanitizeCSVCell(wo.ID),
			sanitizeCSVCell(wo.ExternalERPOrderID),
			sanitizeCSVCell(wo.IdempotencyKey),
			sanitizeCSVCell(wo.NotificationType),
			sanitizeCSVCell(strconv.Itoa(wo.Priority)),
			sanitizeCSVCell(string(wo.Status)),
			sanitizeCSVCell(wo.ShiftID),
			sanitizeCSVCell(wo.AssetID),
			sanitizeCSVCell(wo.FunctionalLocation),
			sanitizeCSVCell(wo.RuleID),
			sanitizeCSVCell(wo.AlertID),
			sanitizeCSVCell(wo.DamageCode),
			sanitizeCSVCell(wo.Summary),
			sanitizeCSVCell(wo.RecommendedAction),
			sanitizeCSVCell(wo.ApprovedBy),
			sanitizeCSVCell(wo.ApproverRole),
			sanitizeCSVCell(wo.DispatchedBy),
			sanitizeCSVCell(attempts),
			sanitizeCSVCell(wo.LastDeliveryError),
			sanitizeCSVCell(wo.DecisionNote),
			sanitizeCSVCell(formatTimestamp(wo.CreatedAt)),
			sanitizeCSVCell(formatTimestamp(wo.UpdatedAt)),
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sanitizeCSVCell(s string) string {
	if s == "" {
		return ""
	}
	if isFormulaTrigger(s[0]) {
		return "'" + s
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if len(trimmed) > 0 && isFormulaTrigger(trimmed[0]) {
		return "'" + s
	}
	return s
}

func isFormulaTrigger(b byte) bool {
	switch b {
	case '=', '+', '-', '@', '\t', '\r':
		return true
	default:
		return false
	}
}

func formatTimestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
