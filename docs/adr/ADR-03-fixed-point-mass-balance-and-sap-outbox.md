# ADR-03: Exact Integer Copper Mass-Balance Reconciliation & Audited SAP PM Work-Order Outbox

- **Status:** Accepted
- **Date:** 2026-12-31
- **Context:** Mining production accounting reconciles material movement from open-pit haul dispatch through crusher belt scales, concentrator copper recovery, and flash-smelter cathode output. Simultaneously, automated predictive maintenance systems must integrate cleanly with enterprise ERP/CMMS workflows (such as SAP PM) without letting unreviewed automation create duplicate or unauthorized work orders.

## Decision

1. **Exact Fixed-Point Integer Reconciliation (`internal/reconcile`):** Mass is stored in exact `int64` kilograms (`kg`) and copper grade in `int64` parts per million (`ppm`, `1.00% = 10,000 ppm`), making `Cu_mg = ore_kg * grade_ppm` exact without IEEE-754 floating-point drift. Ratios (`HaulageVarianceBps`, `ClosureErrorBps`, `CuRecoveryBps`, `SmelterRecoveryBps`, `FuelDriftBps`) use `math/big.Int` intermediates so multi-million-tonne annual aggregations never overflow `int64`, with zero-denominator guards throughout.
2. **Idempotent Human-in-the-Loop SAP PM Outbox (`internal/erp`):** Alerts mapped to `GeneratesWorkOrder=true` produce `DRAFT` maintenance notifications keyed by `IdempotencyKey = DeterministicID("IDEM", shiftID, assetID, ruleID)`. Transitions (`DRAFT -> APPROVED -> DISPATCHED -> CLOSED` or `DRAFT -> REJECTED`) require an explicit actor and append to a **SHA-256 hash-chained audit log** (`GENESIS -> entry_1 -> ... -> entry_n`) verified via `VerifyAuditChain`.
3. **Safe Enterprise Exports:** Exports support SAP PM OData-style JSON (`d.results[]`) and formula-injection-neutralized CSV (prefixing `'` on leading `=`, `+`, `-`, `@`, `\t`, `\r`).

## Consequences

- **Positive:** Tamper-evident maintenance governance, exact repeatable metallurgical accounting, and safe exports for Excel/SAP workflows.
- **Trade-off:** Does not connect directly to a live SAP RFC/OData gateway; integration is modeled via deterministic outbox contracts and exportable payloads.
