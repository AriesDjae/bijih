package erp

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/rules"
)

const systemActor = "bijih-engine"

// Outbox manages SAP PM-style maintenance work orders with human-in-the-loop
// state transitions and an immutable SHA-256 hash-chained audit trail.
type Outbox struct {
	mu        sync.RWMutex
	orders    map[string]domain.WorkOrder
	byIdemKey map[string]string
	auditLog  []domain.AuditEntry
}

// NewOutbox returns an empty, ready-to-use Outbox.
func NewOutbox() *Outbox {
	return &Outbox{
		orders:    make(map[string]domain.WorkOrder),
		byIdemKey: make(map[string]string),
		auditLog:  make([]domain.AuditEntry, 0),
	}
}

// LoadOutbox reconstructs an Outbox from persisted work orders and audit log entries.
func LoadOutbox(orders []domain.WorkOrder, log []domain.AuditEntry) *Outbox {
	o := &Outbox{
		orders:    make(map[string]domain.WorkOrder, len(orders)),
		byIdemKey: make(map[string]string, len(orders)),
		auditLog:  make([]domain.AuditEntry, len(log)),
	}
	for _, wo := range orders {
		if wo.ID == "" {
			continue
		}
		o.orders[wo.ID] = wo
		if wo.IdempotencyKey != "" {
			o.byIdemKey[wo.IdempotencyKey] = wo.ID
		}
	}
	copy(o.auditLog, log)
	return o
}

// SyncFromAlerts creates DRAFT work orders for alerts whose rule metadata sets
// GeneratesWorkOrder=true, deduplicating idempotently per (ShiftID, AssetID, RuleID).
// It returns only the newly created work orders.
func (o *Outbox) SyncFromAlerts(alerts []domain.Alert, now time.Time) []domain.WorkOrder {
	o.mu.Lock()
	defer o.mu.Unlock()

	created := make([]domain.WorkOrder, 0)
	for _, a := range alerts {
		meta, ok := rules.Lookup(a.RuleID)
		if !ok || !meta.GeneratesWorkOrder {
			continue
		}
		idemKey := domain.DeterministicID("IDEM", a.ShiftID, a.AssetID, a.RuleID)
		if _, exists := o.byIdemKey[idemKey]; exists {
			continue
		}

		sev := a.Severity
		if sev == "" {
			sev = meta.Severity
		}
		summary := strings.TrimSpace(a.Message)
		if summary == "" {
			summary = meta.Title
		}
		action := strings.TrimSpace(a.RecommendedAction)
		if action == "" {
			action = meta.RecommendedAction
		}
		ts := now.UTC()
		if now.IsZero() {
			ts = a.Timestamp.UTC()
		}

		wo := domain.WorkOrder{
			ID:                 domain.DeterministicID("WO", idemKey),
			IdempotencyKey:     idemKey,
			NotificationType:   meta.SAPNotifType,
			Priority:           severityToPriority(sev),
			Status:             domain.WorkOrderDraft,
			ShiftID:            a.ShiftID,
			AssetID:            a.AssetID,
			FunctionalLocation: a.FunctionalLocation,
			RuleID:             a.RuleID,
			AlertID:            a.ID,
			DamageCode:         meta.SAPDamageCode,
			Summary:            summary,
			RecommendedAction:  action,
			CreatedAt:          ts,
			UpdatedAt:          ts,
		}

		o.orders[wo.ID] = wo
		o.byIdemKey[idemKey] = wo.ID
		o.appendAuditLocked(
			ts,
			systemActor,
			"WORK_ORDER_DRAFTED",
			wo.ID,
			fmt.Sprintf("rule=%s asset=%s shift=%s alert=%s priority=%d idem=%s", wo.RuleID, wo.AssetID, wo.ShiftID, wo.AlertID, wo.Priority, wo.IdempotencyKey),
		)
		created = append(created, wo)
	}
	return created
}

// Approve transitions a work order from DRAFT to APPROVED and assigns a deterministic SAP PM order ID.
func (o *Outbox) Approve(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to approve work order")
	}
	note = strings.TrimSpace(note)

	o.mu.Lock()
	defer o.mu.Unlock()

	wo, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderDraft {
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot approve from status %s", wo.ID, wo.Status)
	}

	ts := now.UTC()
	wo.Status = domain.WorkOrderApproved
	wo.ApprovedBy = actor
	wo.DecisionNote = note
	wo.ExternalERPOrderID = buildExternalERPOrderID(wo.ID)
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_APPROVED",
		wo.ID,
		formatTransitionDetail(domain.WorkOrderDraft, domain.WorkOrderApproved, wo.ExternalERPOrderID, note),
	)
	return wo, nil
}

// Dispatch transitions a work order from APPROVED to DISPATCHED.
func (o *Outbox) Dispatch(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to dispatch work order")
	}
	note = strings.TrimSpace(note)

	o.mu.Lock()
	defer o.mu.Unlock()

	wo, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderApproved {
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot dispatch from status %s", wo.ID, wo.Status)
	}

	ts := now.UTC()
	wo.Status = domain.WorkOrderDispatched
	if note != "" {
		wo.DecisionNote = note
	}
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_DISPATCHED",
		wo.ID,
		formatTransitionDetail(domain.WorkOrderApproved, domain.WorkOrderDispatched, wo.ExternalERPOrderID, note),
	)
	return wo, nil
}

// Close transitions a work order from DISPATCHED to CLOSED.
func (o *Outbox) Close(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to close work order")
	}
	note = strings.TrimSpace(note)

	o.mu.Lock()
	defer o.mu.Unlock()

	wo, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderDispatched {
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot close from status %s", wo.ID, wo.Status)
	}

	ts := now.UTC()
	wo.Status = domain.WorkOrderClosed
	if note != "" {
		wo.DecisionNote = note
	}
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_CLOSED",
		wo.ID,
		formatTransitionDetail(domain.WorkOrderDispatched, domain.WorkOrderClosed, wo.ExternalERPOrderID, note),
	)
	return wo, nil
}

// Reject transitions a work order from DRAFT to REJECTED.
func (o *Outbox) Reject(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to reject work order")
	}
	note = strings.TrimSpace(note)

	o.mu.Lock()
	defer o.mu.Unlock()

	wo, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderDraft {
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot reject from status %s", wo.ID, wo.Status)
	}

	ts := now.UTC()
	wo.Status = domain.WorkOrderRejected
	wo.DecisionNote = note
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_REJECTED",
		wo.ID,
		formatTransitionDetail(domain.WorkOrderDraft, domain.WorkOrderRejected, wo.ExternalERPOrderID, note),
	)
	return wo, nil
}

// List returns all work orders sorted deterministically by Priority ascending, then ID ascending.
func (o *Outbox) List() []domain.WorkOrder {
	o.mu.RLock()
	defer o.mu.RUnlock()

	out := make([]domain.WorkOrder, 0, len(o.orders))
	for _, wo := range o.orders {
		out = append(out, wo)
	}
	sortWorkOrders(out)
	return out
}

// Get returns a single work order by ID.
func (o *Outbox) Get(orderID string) (domain.WorkOrder, bool) {
	o.mu.RLock()
	defer o.mu.RUnlock()

	wo, ok := o.orders[orderID]
	return wo, ok
}

// AuditLog returns a copy of the immutable hash-chained audit trail.
func (o *Outbox) AuditLog() []domain.AuditEntry {
	o.mu.RLock()
	defer o.mu.RUnlock()

	out := make([]domain.AuditEntry, len(o.auditLog))
	copy(out, o.auditLog)
	return out
}

func (o *Outbox) appendAuditLocked(ts time.Time, actor, action, targetID, detail string) {
	prevHash := GenesisHash
	if len(o.auditLog) > 0 {
		prevHash = o.auditLog[len(o.auditLog)-1].Hash
	}
	entry := domain.AuditEntry{
		Seq:       uint64(len(o.auditLog) + 1),
		Timestamp: ts.UTC(),
		Actor:     actor,
		Action:    action,
		TargetID:  targetID,
		Detail:    detail,
		PrevHash:  prevHash,
	}
	entry.Hash = ComputeEntryHash(entry)
	o.auditLog = append(o.auditLog, entry)
}

func severityToPriority(sev domain.Severity) int {
	switch sev {
	case domain.SeverityCritical:
		return 1
	case domain.SeverityHigh:
		return 2
	case domain.SeverityMedium:
		return 3
	default:
		return 4
	}
}

func buildExternalERPOrderID(orderID string) string {
	if len(orderID) >= 11 {
		return "SAP-PM-" + orderID[3:11]
	}
	sum := sha256.Sum256([]byte(orderID))
	return "SAP-PM-" + hex.EncodeToString(sum[:])[:8]
}

func formatTransitionDetail(from, to domain.WorkOrderStatus, externalID, note string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "transition=%s->%s", from, to)
	if externalID != "" {
		fmt.Fprintf(&b, " erp_id=%s", externalID)
	}
	if note != "" {
		fmt.Fprintf(&b, " note=%s", note)
	}
	return b.String()
}

func sortWorkOrders(orders []domain.WorkOrder) {
	slices.SortFunc(orders, func(a, b domain.WorkOrder) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
