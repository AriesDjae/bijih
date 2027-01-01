package erp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
	"github.com/AriesDjae/bijih/internal/rules"
)

const (
	systemActor        = "bijih-engine"
	maxDeliveryAttempt = 3
)

var backoffBase = 150 * time.Millisecond

// DeliveryProgress reports each SAP PM OData delivery attempt from DispatchToSAP or ReplayDLQ.
type DeliveryProgress struct {
	OrderID            string                 `json:"order_id"`
	Attempt            int                    `json:"attempt"`
	MaxAttempts        int                    `json:"max_attempts"`
	Status             domain.WorkOrderStatus `json:"status"`
	Error              string                 `json:"error,omitempty"`
	ExternalERPOrderID string                 `json:"external_erp_order_id,omitempty"`
}

// DeliveryOutcome captures the result of an out-of-lock SAP PM OData delivery attempt sequence.
type DeliveryOutcome struct {
	ExternalERPOrderID string
	Attempts           int
	Err                error
}

// Outbox manages SAP PM-style maintenance work orders with human-in-the-loop
// state transitions and an immutable SHA-256 hash-chained audit trail.
type Outbox struct {
	mu        sync.RWMutex
	orders    map[string]domain.WorkOrder
	byIdemKey map[string]string
	inFlight  map[string]struct{}
	auditLog  []domain.AuditEntry
}

// NewOutbox returns an empty, ready-to-use Outbox.
func NewOutbox() *Outbox {
	return &Outbox{
		orders:    make(map[string]domain.WorkOrder),
		byIdemKey: make(map[string]string),
		inFlight:  make(map[string]struct{}),
		auditLog:  make([]domain.AuditEntry, 0),
	}
}

// LoadOutbox reconstructs an Outbox from persisted work orders and audit log entries.
func LoadOutbox(orders []domain.WorkOrder, log []domain.AuditEntry) *Outbox {
	o := &Outbox{
		orders:    make(map[string]domain.WorkOrder, len(orders)),
		byIdemKey: make(map[string]string, len(orders)),
		inFlight:  make(map[string]struct{}),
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

// ApproveWithRole transitions a work order from DRAFT to APPROVED without fabricating
// an ExternalERPOrderID; the SAP PM order ID is only assigned after confirmed OData delivery.
func (o *Outbox) ApproveWithRole(orderID, actor, role, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to approve work order")
	}
	role = strings.TrimSpace(role)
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
	wo.ApproverRole = role
	wo.DecisionNote = note
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_APPROVED",
		wo.ID,
		formatTransitionDetail(domain.WorkOrderDraft, domain.WorkOrderApproved, wo.ExternalERPOrderID, role, note),
	)
	return wo, nil
}

// Approve transitions a work order from DRAFT to APPROVED.
func (o *Outbox) Approve(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	return o.ApproveWithRole(orderID, actor, "", note, now)
}

// MarkDelivering transitions a work order from APPROVED or FAILED_DLQ to DELIVERING,
// enforcing P1 Separation of Duties against the approving actor.
func (o *Outbox) MarkDelivering(orderID, actor, role string, now time.Time) (domain.WorkOrder, error) {
	wo, _, err := o.markDelivering(orderID, actor, role, true, true, false, now)
	return wo, err
}

// BeginDelivery executes Phase 1 of a transactional 3-phase SAP delivery: it validates the
// source status (APPROVED for dispatch, FAILED_DLQ for replay_dlq) and P1 Separation of Duties,
// transitions the work order to DELIVERING, appends a WORK_ORDER_DELIVERING audit entry, and
// returns the work-order snapshot and prior status so Phase 2 can run without holding store locks.
func (o *Outbox) BeginDelivery(orderID, actor, role string, fromDLQOnly bool, now time.Time) (domain.WorkOrder, domain.WorkOrderStatus, error) {
	return o.markDelivering(orderID, actor, role, !fromDLQOnly, fromDLQOnly, true, now)
}

func (o *Outbox) markDelivering(orderID, actor, role string, allowApproved, allowDLQ, strictActionErr bool, now time.Time) (domain.WorkOrder, domain.WorkOrderStatus, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, "", errors.New("actor is required to dispatch work order")
	}
	role = strings.TrimSpace(role)

	o.mu.Lock()
	defer o.mu.Unlock()

	wo, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, "", fmt.Errorf("work order %q not found", orderID)
	}
	allowed := (allowApproved && wo.Status == domain.WorkOrderApproved) ||
		(allowDLQ && wo.Status == domain.WorkOrderDLQ)
	if !allowed {
		if strictActionErr {
			if allowDLQ && !allowApproved {
				return domain.WorkOrder{}, "", fmt.Errorf("illegal transition for %s: cannot replay DLQ from status %s", wo.ID, wo.Status)
			}
			if wo.Status == domain.WorkOrderDelivering {
				return domain.WorkOrder{}, "", fmt.Errorf("illegal transition for %s: delivery already in flight (status %s)", wo.ID, wo.Status)
			}
			return domain.WorkOrder{}, "", fmt.Errorf("illegal transition for %s: cannot dispatch from status %s", wo.ID, wo.Status)
		}
		return domain.WorkOrder{}, "", fmt.Errorf("illegal transition for %s: cannot mark delivering from status %s", wo.ID, wo.Status)
	}
	if err := checkP1SeparationOfDuties(wo, actor, "dispatched"); err != nil {
		return domain.WorkOrder{}, "", err
	}

	prev := wo.Status
	ts := now.UTC()
	wo.Status = domain.WorkOrderDelivering
	wo.DispatchedBy = actor
	wo.DispatcherRole = role
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_DELIVERING",
		wo.ID,
		formatTransitionDetail(prev, domain.WorkOrderDelivering, wo.ExternalERPOrderID, role, ""),
	)
	return wo, prev, nil
}

// DeliverToSAP performs SAP PM OData notification delivery with exponential backoff retries
// (up to 3 attempts), invoking onProgress after each attempt. It holds no outbox or store locks.
func DeliverToSAP(
	ctx context.Context,
	sap *MockSAPServer,
	wo domain.WorkOrder,
	onProgress func(DeliveryProgress),
) DeliveryOutcome {
	if ctx == nil {
		ctx = context.Background()
	}
	if sap == nil {
		sap = NewMockSAPServer()
	}

	var (
		sapID    string
		lastErr  error
		attempts int
	)
	for attempt := 1; attempt <= maxDeliveryAttempt; attempt++ {
		attempts = attempt
		id, err := DeliverNotification(ctx, sap, wo)
		if err == nil {
			sapID = id
			lastErr = nil
			if onProgress != nil {
				onProgress(DeliveryProgress{
					OrderID:            wo.ID,
					Attempt:            attempt,
					MaxAttempts:        maxDeliveryAttempt,
					Status:             domain.WorkOrderDispatched,
					ExternalERPOrderID: sapID,
				})
			}
			break
		}
		lastErr = err
		progStatus := domain.WorkOrderDelivering
		if attempt == maxDeliveryAttempt || ctx.Err() != nil {
			progStatus = domain.WorkOrderDLQ
		}
		if onProgress != nil {
			onProgress(DeliveryProgress{
				OrderID:     wo.ID,
				Attempt:     attempt,
				MaxAttempts: maxDeliveryAttempt,
				Status:      progStatus,
				Error:       err.Error(),
			})
		}
		if attempt == maxDeliveryAttempt || ctx.Err() != nil {
			break
		}
		delay := backoffBase << (attempt - 1)
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			lastErr = ctx.Err()
			return DeliveryOutcome{
				Attempts: attempts,
				Err:      lastErr,
			}
		}
	}
	return DeliveryOutcome{
		ExternalERPOrderID: sapID,
		Attempts:           attempts,
		Err:                lastErr,
	}
}

// CompleteDelivery executes Phase 3 of a transactional 3-phase SAP delivery: it verifies the
// work order is still in DELIVERING status, finalizes it to DISPATCHED or FAILED_DLQ, and
// appends the corresponding SHA-256 audit entry.
func (o *Outbox) CompleteDelivery(
	orderID, actor, role, note string,
	prevStatus domain.WorkOrderStatus,
	outcome DeliveryOutcome,
	now time.Time,
) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to finalize work order delivery")
	}
	role = strings.TrimSpace(role)
	note = strings.TrimSpace(note)
	if prevStatus == "" {
		prevStatus = domain.WorkOrderDelivering
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	return o.finalizeDeliveryLocked(orderID, actor, role, note, prevStatus, outcome, now)
}

func (o *Outbox) finalizeDeliveryLocked(
	orderID, actor, role, note string,
	prevStatus domain.WorkOrderStatus,
	outcome DeliveryOutcome,
	now time.Time,
) (domain.WorkOrder, error) {
	cur, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	// Never revert or overwrite an order whose status changed concurrently (e.g., DISPATCHED or CLOSED).
	if cur.Status != domain.WorkOrderDelivering {
		return cur, fmt.Errorf("cannot finalize delivery for %s: status changed concurrently to %s", cur.ID, cur.Status)
	}

	ts := now.UTC()
	cur.DispatchedBy = actor
	cur.DispatcherRole = role
	if note != "" {
		cur.DecisionNote = note
	}
	cur.DeliveryAttempts += outcome.Attempts
	cur.LastAttemptAt = ts
	cur.UpdatedAt = ts

	if outcome.Err == nil {
		cur.Status = domain.WorkOrderDispatched
		cur.ExternalERPOrderID = outcome.ExternalERPOrderID
		cur.LastDeliveryError = ""
		o.orders[cur.ID] = cur
		o.appendAuditLocked(
			ts,
			actor,
			"WORK_ORDER_DISPATCHED",
			cur.ID,
			formatTransitionDetail(prevStatus, domain.WorkOrderDispatched, cur.ExternalERPOrderID, role, note),
		)
		return cur, nil
	}

	cur.Status = domain.WorkOrderDLQ
	cur.LastDeliveryError = outcome.Err.Error()
	o.orders[cur.ID] = cur
	dlqNote := note
	if dlqNote == "" {
		dlqNote = cur.LastDeliveryError
	} else {
		dlqNote = dlqNote + "; error=" + cur.LastDeliveryError
	}
	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_DLQ",
		cur.ID,
		formatTransitionDetail(prevStatus, domain.WorkOrderDLQ, cur.ExternalERPOrderID, role, dlqNote),
	)
	return cur, nil
}

// DispatchToSAP delivers an APPROVED, DELIVERING, or FAILED_DLQ work order to the mock SAP PM
// OData endpoint with exponential backoff retries (up to 3 attempts) and P1 Separation of Duties.
// Exhausted retries persist FAILED_DLQ and return (wo, nil) as a valid transactional outcome.
func (o *Outbox) DispatchToSAP(
	ctx context.Context,
	orderID, actor, role, note string,
	now time.Time,
	sap *MockSAPServer,
	onProgress func(DeliveryProgress),
) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to dispatch work order")
	}
	role = strings.TrimSpace(role)
	note = strings.TrimSpace(note)

	o.mu.Lock()
	wo, ok := o.orders[orderID]
	if !ok {
		o.mu.Unlock()
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderApproved && wo.Status != domain.WorkOrderDelivering && wo.Status != domain.WorkOrderDLQ {
		o.mu.Unlock()
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot dispatch from status %s", wo.ID, wo.Status)
	}
	if err := checkP1SeparationOfDuties(wo, actor, "dispatched"); err != nil {
		o.mu.Unlock()
		return domain.WorkOrder{}, err
	}
	if o.inFlight == nil {
		o.inFlight = make(map[string]struct{})
	}
	if _, busy := o.inFlight[wo.ID]; busy {
		o.mu.Unlock()
		return domain.WorkOrder{}, fmt.Errorf("work order %s already has a delivery in flight", wo.ID)
	}
	claimID := wo.ID
	o.inFlight[claimID] = struct{}{}
	prevStatus := wo.Status
	wo.Status = domain.WorkOrderDelivering
	o.orders[wo.ID] = wo
	snapshot := wo
	o.mu.Unlock()

	released := false
	defer func() {
		if !released {
			o.mu.Lock()
			delete(o.inFlight, claimID)
			released = true
			o.mu.Unlock()
		}
	}()

	outcome := DeliverToSAP(ctx, sap, snapshot, onProgress)

	o.mu.Lock()
	delete(o.inFlight, claimID)
	released = true
	defer o.mu.Unlock()

	return o.finalizeDeliveryLocked(orderID, actor, role, note, prevStatus, outcome, now)
}

// ReplayDLQ retries SAP PM OData delivery for a work order currently in FAILED_DLQ.
func (o *Outbox) ReplayDLQ(
	ctx context.Context,
	orderID, actor, role, note string,
	now time.Time,
	sap *MockSAPServer,
	onProgress func(DeliveryProgress),
) (domain.WorkOrder, error) {
	o.mu.RLock()
	wo, ok := o.orders[orderID]
	o.mu.RUnlock()
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderDLQ {
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot replay DLQ from status %s", wo.ID, wo.Status)
	}
	return o.DispatchToSAP(ctx, orderID, actor, role, note, now, sap, onProgress)
}

// Dispatch transitions a work order from APPROVED to DISPATCHED via an ephemeral MockSAPServer.
func (o *Outbox) Dispatch(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	return o.DispatchToSAP(context.Background(), orderID, actor, "", note, now, nil, nil)
}

// CloseWithRole transitions a work order from DISPATCHED to CLOSED with a required completion note
// and P1 Separation of Duties enforcement.
func (o *Outbox) CloseWithRole(orderID, actor, role, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to close work order")
	}
	role = strings.TrimSpace(role)
	note = strings.TrimSpace(note)
	if note == "" {
		return domain.WorkOrder{}, errors.New("a completion note is required to close a work order")
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	wo, ok := o.orders[orderID]
	if !ok {
		return domain.WorkOrder{}, fmt.Errorf("work order %q not found", orderID)
	}
	if wo.Status != domain.WorkOrderDispatched {
		return domain.WorkOrder{}, fmt.Errorf("illegal transition for %s: cannot close from status %s", wo.ID, wo.Status)
	}
	if err := checkP1SeparationOfDuties(wo, actor, "closed"); err != nil {
		return domain.WorkOrder{}, err
	}

	ts := now.UTC()
	wo.Status = domain.WorkOrderClosed
	wo.ClosedBy = actor
	wo.DecisionNote = note
	wo.UpdatedAt = ts
	o.orders[wo.ID] = wo

	o.appendAuditLocked(
		ts,
		actor,
		"WORK_ORDER_CLOSED",
		wo.ID,
		formatTransitionDetail(domain.WorkOrderDispatched, domain.WorkOrderClosed, wo.ExternalERPOrderID, role, note),
	)
	return wo, nil
}

// Close transitions a work order from DISPATCHED to CLOSED.
func (o *Outbox) Close(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	return o.CloseWithRole(orderID, actor, "", note, now)
}

// RejectWithRole transitions a work order from DRAFT to REJECTED with a required reason note.
func (o *Outbox) RejectWithRole(orderID, actor, role, note string, now time.Time) (domain.WorkOrder, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return domain.WorkOrder{}, errors.New("actor is required to reject work order")
	}
	role = strings.TrimSpace(role)
	note = strings.TrimSpace(note)
	if note == "" {
		return domain.WorkOrder{}, errors.New("a reason note is required to reject a work order")
	}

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
		formatTransitionDetail(domain.WorkOrderDraft, domain.WorkOrderRejected, wo.ExternalERPOrderID, role, note),
	)
	return wo, nil
}

// Reject transitions a work order from DRAFT to REJECTED.
func (o *Outbox) Reject(orderID, actor, note string, now time.Time) (domain.WorkOrder, error) {
	return o.RejectWithRole(orderID, actor, "", note, now)
}

// HasOpenWorkOrder reports whether existing contains a non-terminal work order
// (DRAFT, APPROVED, DELIVERING, DISPATCHED, or FAILED_DLQ) matching assetID and damageCode.
func HasOpenWorkOrder(existing []domain.WorkOrder, assetID, damageCode string) bool {
	assetID = strings.TrimSpace(assetID)
	damageCode = strings.TrimSpace(damageCode)
	for _, wo := range existing {
		if !strings.EqualFold(strings.TrimSpace(wo.AssetID), assetID) ||
			!strings.EqualFold(strings.TrimSpace(wo.DamageCode), damageCode) {
			continue
		}
		switch wo.Status {
		case domain.WorkOrderDraft, domain.WorkOrderApproved, domain.WorkOrderDelivering, domain.WorkOrderDispatched, domain.WorkOrderDLQ:
			return true
		}
	}
	return false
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

func checkP1SeparationOfDuties(wo domain.WorkOrder, actor, verb string) error {
	if wo.Priority == 1 && strings.EqualFold(strings.TrimSpace(actor), strings.TrimSpace(wo.ApprovedBy)) {
		return fmt.Errorf("separation of duties violation: P1 work order %s was approved by %q and must be %s by a different actor/role", wo.ID, wo.ApprovedBy, verb)
	}
	return nil
}

func formatTransitionDetail(from, to domain.WorkOrderStatus, externalID, role, note string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "transition=%s->%s", from, to)
	if role != "" {
		fmt.Fprintf(&b, " role=%s", role)
	}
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
