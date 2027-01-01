package domain

import "time"

// AssetKind identifies the mining or metallurgical asset class in the operation.
type AssetKind string

const (
	AssetHaulTruck    AssetKind = "haul_truck"
	AssetShovel       AssetKind = "shovel"
	AssetCrusher      AssetKind = "crusher"
	AssetSAGMill      AssetKind = "sag_mill"
	AssetFlotation    AssetKind = "flotation"
	AssetFlashFurnace AssetKind = "flash_furnace"
	AssetOffGasPlant  AssetKind = "offgas_plant"
)

// SiteZone groups assets across the open-pit to smelter value chain.
type SiteZone string

const (
	ZoneOpenPit      SiteZone = "open_pit"
	ZoneCrushing     SiteZone = "crushing"
	ZoneConcentrator SiteZone = "concentrator"
	ZoneSmelter      SiteZone = "smelter"
)

// Severity represents deterministic operational alert severity.
type Severity string

const (
	SeverityCritical Severity = "CRITICAL"
	SeverityHigh     Severity = "HIGH"
	SeverityMedium   Severity = "MEDIUM"
	SeverityLow      Severity = "LOW"
	SeverityInfo     Severity = "INFO"
)

// RuleCategory groups BIJIH001-BIJIH018 rules by operational domain.
type RuleCategory string

const (
	CategorySafety         RuleCategory = "safety_hse"
	CategoryPredictive     RuleCategory = "predictive_maintenance"
	CategoryIntegrity      RuleCategory = "ot_it_integrity"
	CategoryReconciliation RuleCategory = "metallurgical_reconciliation"
)

// Asset describes a heavy-equipment unit or plant station registered in SAP PM hierarchy.
type Asset struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Kind               AssetKind `json:"kind"`
	Zone               SiteZone  `json:"zone"`
	FunctionalLocation string    `json:"functional_location"`
	Model              string    `json:"model"`
	BaselineKWhPerT    float64   `json:"baseline_kwh_per_t,omitempty"`
	BaselineFuelPerKt  float64   `json:"baseline_fuel_l_per_kt_km,omitempty"`
}

// TelemetryFrame is a single OT/FMS event emitted by a field asset or plant PLC.
// Pointer fields distinguish omitted sensors from real zero readings.
type TelemetryFrame struct {
	EventID        string    `json:"event_id"`
	Sequence       uint64    `json:"sequence"`
	AssetID        string    `json:"asset_id"`
	AssetKind      AssetKind `json:"asset_kind"`
	Zone           SiteZone  `json:"zone"`
	ShiftID        string    `json:"shift_id"`
	Timestamp      time.Time `json:"timestamp"`
	ReceivedAt     time.Time `json:"received_at"`
	BufferedReplay bool      `json:"buffered_replay,omitempty"`
	Running        bool      `json:"running"`

	// Open-pit haulage / fleet telemetry
	PayloadTonnes  *float64 `json:"payload_tonnes,omitempty"`
	SpeedKmh       *float64 `json:"speed_kmh,omitempty"`
	GradePct       *float64 `json:"grade_pct,omitempty"`
	FuelRateLph    *float64 `json:"fuel_rate_lph,omitempty"`
	HaulDistanceKm *float64 `json:"haul_distance_km,omitempty"`
	TireTKPH       *float64 `json:"tire_tkph,omitempty"`
	FatigueScore   *float64 `json:"fatigue_score,omitempty"`
	Microsleep     *bool    `json:"microsleep,omitempty"`

	// Mechanical health sensors
	CoolantTempC    *float64 `json:"coolant_temp_c,omitempty"`
	OilPressureKPa  *float64 `json:"oil_pressure_kpa,omitempty"`
	VibrationRMSMmS *float64 `json:"vibration_rms_mms,omitempty"`

	// Concentrator & double-flash smelter process telemetry
	ThroughputTph *float64 `json:"throughput_tph,omitempty"`
	PowerMW       *float64 `json:"power_mw,omitempty"`
	MatteTempC    *float64 `json:"matte_temp_c,omitempty"`
	SO2OffGasPPM  *float64 `json:"so2_offgas_ppm,omitempty"`
}

// RuleMeta documents a deterministic audit/operational rule in the catalog.
type RuleMeta struct {
	ID                 string       `json:"id"`
	Title              string       `json:"title"`
	Category           RuleCategory `json:"category"`
	Severity           Severity     `json:"severity"`
	Description        string       `json:"description"`
	RecommendedAction  string       `json:"recommended_action"`
	GeneratesWorkOrder bool         `json:"generates_work_order"`
	SAPDamageCode      string       `json:"sap_damage_code,omitempty"`
	SAPNotifType       string       `json:"sap_notif_type,omitempty"`
}

// Alert is a single deterministic finding produced by the rule or reconciliation engine.
type Alert struct {
	ID                 string            `json:"id"`
	RuleID             string            `json:"rule_id"`
	RuleTitle          string            `json:"rule_title"`
	Category           RuleCategory      `json:"category"`
	Severity           Severity          `json:"severity"`
	AssetID            string            `json:"asset_id"`
	FunctionalLocation string            `json:"functional_location,omitempty"`
	Zone               SiteZone          `json:"zone"`
	ShiftID            string            `json:"shift_id"`
	EventID            string            `json:"event_id,omitempty"`
	Timestamp          time.Time         `json:"timestamp"`
	Message            string            `json:"message"`
	MetricName         string            `json:"metric_name"`
	ObservedValue      float64           `json:"observed_value"`
	ThresholdValue     float64           `json:"threshold_value"`
	Unit               string            `json:"unit"`
	RecommendedAction  string            `json:"recommended_action"`
	Evidence           map[string]string `json:"evidence,omitempty"`
}

// VerdictLevel summarizes the overall shift state in plain language.
type VerdictLevel string

const (
	VerdictSafe      VerdictLevel = "SAFE"
	VerdictAttention VerdictLevel = "ATTENTION"
	VerdictCritical  VerdictLevel = "CRITICAL"
)

// ShiftVerdict translates technical telemetry and reconciliation outputs into an executive shift summary.
type ShiftVerdict struct {
	Level              VerdictLevel `json:"level"`
	Headline           string       `json:"headline"`
	Summary            string       `json:"summary"`
	KeyActions         []string     `json:"key_actions"`
	EstimatedImpactUSD int64        `json:"estimated_impact_usd,omitempty"`
	ValuationNote      string       `json:"valuation_note,omitempty"`
}

// WorkOrderStatus models the SAP PM-style human-in-the-loop lifecycle.
type WorkOrderStatus string

const (
	WorkOrderDraft      WorkOrderStatus = "DRAFT"
	WorkOrderApproved   WorkOrderStatus = "APPROVED"
	WorkOrderDelivering WorkOrderStatus = "DELIVERING"
	WorkOrderDispatched WorkOrderStatus = "DISPATCHED"
	WorkOrderClosed     WorkOrderStatus = "CLOSED"
	WorkOrderRejected   WorkOrderStatus = "REJECTED"
	WorkOrderDLQ        WorkOrderStatus = "FAILED_DLQ"
)

// WorkOrder represents a SAP PM-style maintenance notification / work order draft.
type WorkOrder struct {
	ID                 string          `json:"id"`
	IdempotencyKey     string          `json:"idempotency_key"`
	NotificationType   string          `json:"notification_type"` // M1, M2, M3
	Priority           int             `json:"priority"`          // 1 (Very High) .. 4 (Low)
	Status             WorkOrderStatus `json:"status"`
	ShiftID            string          `json:"shift_id"`
	AssetID            string          `json:"asset_id"`
	FunctionalLocation string          `json:"functional_location"`
	RuleID             string          `json:"rule_id"`
	AlertID            string          `json:"alert_id"`
	DamageCode         string          `json:"damage_code"`
	Summary            string          `json:"summary"`
	RecommendedAction  string          `json:"recommended_action"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
	ApprovedBy         string          `json:"approved_by,omitempty"`
	ApproverRole       string          `json:"approver_role,omitempty"`
	DispatchedBy       string          `json:"dispatched_by,omitempty"`
	DispatcherRole     string          `json:"dispatcher_role,omitempty"`
	ClosedBy           string          `json:"closed_by,omitempty"`
	DecisionNote       string          `json:"decision_note,omitempty"`
	ExternalERPOrderID string          `json:"external_erp_order_id,omitempty"`
	DeliveryAttempts   int             `json:"delivery_attempts,omitempty"`
	LastDeliveryError  string          `json:"last_delivery_error,omitempty"`
	LastAttemptAt      time.Time       `json:"last_attempt_at,omitempty"`
}

// AuditEntry is an immutable SHA-256 hash-chained governance log record.
type AuditEntry struct {
	Seq       uint64    `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	TargetID  string    `json:"target_id"`
	Detail    string    `json:"detail"`
	PrevHash  string    `json:"prev_hash"`
	Hash      string    `json:"hash"`
}

// MassBalanceInput captures shift production figures in exact integer units
// (kilograms for mass, ppm for metal grade where 1.00% = 10,000 ppm) to avoid
// floating-point drift in metallurgical reconciliation.
type MassBalanceInput struct {
	ShiftID                  string    `json:"shift_id"`
	MeasuredAt               time.Time `json:"measured_at"`
	PitDispatchOreKg         int64     `json:"pit_dispatch_ore_kg"`
	CrusherBeltScaleOreKg    int64     `json:"crusher_belt_scale_ore_kg"`
	ConcentratorFeedOreKg    int64     `json:"concentrator_feed_ore_kg"`
	FeedCuGradePPM           int64     `json:"feed_cu_grade_ppm"` // e.g. 5800 ppm = 0.58% Cu
	ConcentrateMassKg        int64     `json:"concentrate_mass_kg"`
	ConcentrateCuGradePPM    int64     `json:"concentrate_cu_grade_ppm"` // e.g. 265000 ppm = 26.50% Cu
	TailingMassKg            int64     `json:"tailing_mass_kg"`
	TailingCuGradePPM        int64     `json:"tailing_cu_grade_ppm"` // e.g. 700 ppm = 0.07% Cu
	SmelterFeedConcentrateKg int64     `json:"smelter_feed_concentrate_kg"`
	SmelterCathodeCuKg       int64     `json:"smelter_cathode_cu_kg"`
	TargetRecoveryBps        int64     `json:"target_recovery_bps"` // e.g. 8800 = 88.00%
	FleetFuelLitres          int64     `json:"fleet_fuel_litres"`
	FleetHaulTonneKm         int64     `json:"fleet_haul_tonne_km"`
	BaselineFuelLPerKtKmBps  int64     `json:"baseline_fuel_l_per_kt_km_bps"` // 100x L/(kt*km), e.g. 9200 = 92.00
	FeedMoistureBps          int64     `json:"feed_moisture_bps,omitempty"`
	ConcMoistureBps          int64     `json:"conc_moisture_bps,omitempty"`
	StockpileDeltaKg         int64     `json:"stockpile_delta_kg,omitempty"`
	FeedAuGradePPB           int64     `json:"feed_au_grade_ppb,omitempty"`
	ConcentrateAuGradePPB    int64     `json:"concentrate_au_grade_ppb,omitempty"`
	TailingAuGradePPB        int64     `json:"tailing_au_grade_ppb,omitempty"`
	SmelterDoreAuGrams       int64     `json:"smelter_dore_au_grams,omitempty"`
}

// MassBalanceReport stores exact integer reconciliation outputs and derived percentages.
type MassBalanceReport struct {
	ShiftID                 string    `json:"shift_id"`
	MeasuredAt              time.Time `json:"measured_at"`
	PitDispatchOreKg        int64     `json:"pit_dispatch_ore_kg"`
	CrusherBeltScaleOreKg   int64     `json:"crusher_belt_scale_ore_kg"`
	HaulageVarianceKg       int64     `json:"haulage_variance_kg"`
	HaulageVarianceBps      int64     `json:"haulage_variance_bps"` // basis points (100 bps = 1.00%)
	FeedCuMg                int64     `json:"feed_cu_mg"`           // kg * ppm = mg exact
	ConcentrateCuMg         int64     `json:"concentrate_cu_mg"`
	TailingCuMg             int64     `json:"tailing_cu_mg"`
	AccountedCuMg           int64     `json:"accounted_cu_mg"`
	UnaccountedCuMg         int64     `json:"unaccounted_cu_mg"`
	ClosureErrorBps         int64     `json:"closure_error_bps"`
	CuRecoveryBps           int64     `json:"cu_recovery_bps"`
	TargetRecoveryBps       int64     `json:"target_recovery_bps"`
	SmelterRecoveryBps      int64     `json:"smelter_recovery_bps"`
	FuelLPerKtKmBps         int64     `json:"fuel_l_per_kt_km_bps"`
	BaselineFuelLPerKtKmBps int64     `json:"baseline_fuel_l_per_kt_km_bps"`
	FuelDriftBps            int64     `json:"fuel_drift_bps"`
	FeedDryOreKg            int64     `json:"feed_dry_ore_kg,omitempty"`
	ConcentrateDryKg        int64     `json:"concentrate_dry_kg,omitempty"`
	TailingDryKg            int64     `json:"tailing_dry_kg,omitempty"`
	StockpileDeltaKg        int64     `json:"stockpile_delta_kg,omitempty"`
	SolidsClosureErrorBps   int64     `json:"solids_closure_error_bps,omitempty"`
	FeedAuUg                int64     `json:"feed_au_ug,omitempty"`
	ConcentrateAuUg         int64     `json:"concentrate_au_ug,omitempty"`
	TailingAuUg             int64     `json:"tailing_au_ug,omitempty"`
	UnaccountedAuUg         int64     `json:"unaccounted_au_ug,omitempty"`
	AuRecoveryBps           int64     `json:"au_recovery_bps,omitempty"`
	AuClosureErrorBps       int64     `json:"au_closure_error_bps,omitempty"`
	SmelterAuRecoveryBps    int64     `json:"smelter_au_recovery_bps,omitempty"`
	Balanced                bool      `json:"balanced"`
	Alerts                  []Alert   `json:"alerts"`
}

// IngestStats captures spool, deduplication, and crash-recovery telemetry integrity counters.
type IngestStats struct {
	FramesRead         int            `json:"frames_read"`
	FramesAccepted     int            `json:"frames_accepted"`
	DuplicatesDropped  int            `json:"duplicates_dropped"`
	DuplicatesByAsset  map[string]int `json:"duplicates_by_asset,omitempty"`
	BufferedReplayed   int            `json:"buffered_replayed"`
	CorruptFramesTrunc int            `json:"corrupt_frames_truncated"`
	WALBytes           int64          `json:"wal_bytes"`
}

// TelemetryPoint is a compact per-timestamp sample retained for trend charts and diagnostics.
type TelemetryPoint struct {
	Timestamp      time.Time `json:"timestamp"`
	VibrationMmS   *float64  `json:"vibration_mms,omitempty"`
	VibrationEWMA  *float64  `json:"vibration_ewma,omitempty"`
	CoolantTempC   *float64  `json:"coolant_temp_c,omitempty"`
	OilPressureKPa *float64  `json:"oil_pressure_kpa,omitempty"`
	TireTKPH       *float64  `json:"tire_tkph,omitempty"`
	SO2PPM         *float64  `json:"so2_ppm,omitempty"`
	MatteTempC     *float64  `json:"matte_temp_c,omitempty"`
	SpecificEnergy *float64  `json:"specific_energy_kwh_per_t,omitempty"`
	SpeedKmh       *float64  `json:"speed_kmh,omitempty"`
	PayloadTonnes  *float64  `json:"payload_tonnes,omitempty"`
	FatigueScore   *float64  `json:"fatigue_score,omitempty"`
}

// AssetHealthSummary aggregates operational state per asset for dashboards and reports.
type AssetHealthSummary struct {
	Asset              Asset     `json:"asset"`
	FramesSeen         int       `json:"frames_seen"`
	LastSeen           time.Time `json:"last_seen"`
	Status             string    `json:"status"` // HEALTHY, WARNING, CRITICAL, STALE
	HealthScore        int       `json:"health_score"`
	AlertCount         int       `json:"alert_count"`
	CriticalAlerts     int       `json:"critical_alerts"`
	LatestVibrationMmS *float64  `json:"latest_vibration_mms,omitempty"`
	LatestCoolantTempC *float64  `json:"latest_coolant_temp_c,omitempty"`
	LatestTireTKPH     *float64  `json:"latest_tire_tkph,omitempty"`
	LatestSO2PPM       *float64  `json:"latest_so2_ppm,omitempty"`
	PeakVibrationMmS   *float64  `json:"peak_vibration_mms,omitempty"`
	PeakCoolantTempC   *float64  `json:"peak_coolant_temp_c,omitempty"`
	PeakTireTKPH       *float64  `json:"peak_tire_tkph,omitempty"`
	PeakSO2PPM         *float64  `json:"peak_so2_ppm,omitempty"`
	MinOilPressureKPa  *float64  `json:"min_oil_pressure_kpa,omitempty"`
	PeakSpecificEnergy *float64  `json:"peak_specific_energy,omitempty"`
	PeakMatteTempC     *float64  `json:"peak_matte_temp_c,omitempty"`
	MaxHeartbeatGapS   *float64  `json:"max_heartbeat_gap_s,omitempty"`
	WorstAlertSummary  string    `json:"worst_alert_summary,omitempty"`
	WorstMetricLabel   string    `json:"worst_metric_label,omitempty"`
}

// ShiftRun is the persisted snapshot of an evaluated mining/smelter shift.
type ShiftRun struct {
	RunID           string                      `json:"run_id"`
	ShiftID         string                      `json:"shift_id"`
	Scenario        string                      `json:"scenario"`
	Seed            int64                       `json:"seed"`
	CreatedAt       time.Time                   `json:"created_at"`
	HealthScore     int                         `json:"health_score"`
	Verdict         *ShiftVerdict               `json:"verdict,omitempty"`
	Ingest          IngestStats                 `json:"ingest"`
	Assets          []AssetHealthSummary        `json:"assets"`
	Alerts          []Alert                     `json:"alerts"`
	WorkOrders      []WorkOrder                 `json:"work_orders"`
	Reconciliation  *MassBalanceReport          `json:"reconciliation,omitempty"`
	TelemetrySeries map[string][]TelemetryPoint `json:"telemetry_series,omitempty"`
	AuditLog        []AuditEntry                `json:"audit_log"`
	AuditChainValid bool                        `json:"audit_chain_valid"`
}

// DiffReport compares a baseline ShiftRun against a candidate ShiftRun for CI regression gates.
type DiffReport struct {
	BaselineRunID     string   `json:"baseline_run_id"`
	CandidateRunID    string   `json:"candidate_run_id"`
	BaselineScore     int      `json:"baseline_score"`
	CandidateScore    int      `json:"candidate_score"`
	ScoreDelta        int      `json:"score_delta"`
	NewAlerts         []Alert  `json:"new_alerts"`
	ResolvedAlerts    []Alert  `json:"resolved_alerts"`
	CriticalDelta     int      `json:"critical_delta"`
	RecoveryDeltaBps  int64    `json:"recovery_delta_bps"`
	ClosureDeltaBps   int64    `json:"closure_delta_bps"`
	Regressed         bool     `json:"regressed"`
	RegressionReasons []string `json:"regression_reasons"`
}
