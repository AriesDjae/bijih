# ADR-03: Exact Integer WMT→DMT, Cu/Au & Solids Reconciliation and Transactional SAP PM Outbox

- **Status:** Accepted
- **Date:** 2027-01-01
- **Context:** Copper-gold production accounting must reconcile wet-to-dry moisture conversions, solids conservation, copper, and precious metals from open-pit dispatch through concentrator flotation and double-flash smelting without IEEE-754 drift or integer overflow. Maintenance alerts entering SAP PM must prevent duplicate tickets, reflect real ERP delivery outcomes (including transient outages and dead-letter queues), enforce governance controls on P1 faults, and expose tamper-evident audit trails.

## Decision

1. **Exact Fixed-Point Metallurgical & Solids Reconciliation (`internal/reconcile`):**
   - Dry mass converts from wet metric tonnage (`WMT -> DMT`) via `math/big.Int` moisture scaling (`dry = wet * (10000 - moistureBps) / 10000`).
   - Copper mass is tracked in exact milligrams (`kg * ppm = exact mg`); gold (`Au`) is tracked in exact micrograms (`kg * ppb = exact µg`, smelter doré `g * 1e6 = µg`).
   - Solids conservation compares dry concentrator feed against `concentrateDry + tailingDry + stockpileDelta`.
   - All percentage ratios (basis points) and fleet fuel intensity use `math/big.Int` intermediates with zero-denominator guards and clamped `int64` output conversion, eliminating floating-point rounding drift and overflow across large shifts.
2. **Transactional SAP PM Outbox & Embedded Mock S/4HANA OData Server (`internal/erp/outbox.go`, `internal/erp/sapsim.go`):**
   - Alerts with `GeneratesWorkOrder=true` draft notifications keyed by `IdempotencyKey = DeterministicID("IDEM", shiftID, assetID, ruleID)`. `Approve` transitions `DRAFT -> APPROVED` without fabricating an `ExternalERPOrderID`; sequential `SAP-PM-*` IDs are assigned only upon confirmed delivery.
   - `DeliverNotification` performs a two-step OData round-trip against `MockSAPServer` (`/mock-sap/sap/opu/odata/sap/API_MAINTNOTIFICATION/MaintenanceNotification`): `GET` with `X-CSRF-Token: Fetch`, then `POST` with `X-CSRF-Token` and `Idempotency-Key` (reusing the original order ID on idempotent replay; supporting toggleable HTTP 503 outage injection).
   - `DispatchToSAP` guards against concurrent in-flight delivery for the same order, transitions through `DELIVERING`, executes up to **3 attempts** with exponential backoff (`150 ms << (attempt - 1)`), and persists `FAILED_DLQ` plus `LastDeliveryError` when exhausted. `ReplayDLQ` retries dead-lettered orders once the gateway recovers.
3. **Governance, Separation of Duties & Tamper-Evident Audit Chain (`internal/erp/audit.go`, `internal/erp/export.go`):**
   - **P1 Separation of Duties:** A `Priority == 1` work order approved by actor `A` cannot be dispatched or closed by actor `A` (case-insensitive match rejected).
   - **Mandatory Notes:** `Reject` requires a non-empty reason note; `Close` requires a non-empty completion note.
   - **SHA-256 Hash Chain & Non-Destructive Tamper Simulation:** Every creation and transition appends to an immutable chain (`GENESIS -> entry_1 -> ... -> entry_n`). `ComputeEntryHash` binds `Seq`, UTC `RFC3339Nano` timestamp, length-delimited `Actor`/`Action`/`TargetID`/`Detail` (preventing field-boundary collisions), and `PrevHash`. `SimulateTamperCheck` clones the slice, appends `" [TAMPERED]"` to entry 0's `Detail` without recomputing hashes, and verifies failure without mutating persisted data.
   - **Safe Exports:** `ExportSAPODataJSON` emits OData v2 `d.results[]` envelopes; `ExportSafeCSV` prefixes `'` onto cells starting with `=`, `+`, `-`, `@`, `\t`, or `\r`.

## Consequences

- **Positive:** Exact repeatable Cu/Au/solids accounting, realistic SAP PM CSRF/idempotency/retry/DLQ failure semantics, enforceable P1 governance, and verifiable tamper detection offline.
- **Trade-off:** ERP delivery targets an embedded local `MockSAPServer` rather than a live SAP RFC/OData endpoint, keeping the workbench self-contained and deterministic.
