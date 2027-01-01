package rules

import "github.com/AriesDjae/bijih/internal/domain"

var catalog = []domain.RuleMeta{
	{
		ID:                 "BIJIH001",
		Title:              "Cabin Micro-Sleep / Severe Operator Fatigue",
		Category:           domain.CategorySafety,
		Severity:           domain.SeverityCritical,
		Description:        "Triggered when cabin fatigue monitoring detects micro-sleep or fatigue score >= 85.",
		RecommendedAction:  "Immediately dispatch supervisor radio intervention, instruct safe haul truck stop, and rotate operator.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "SAFE-FAT",
		SAPNotifType:       "M2",
	},
	{
		ID:                 "BIJIH002",
		Title:              "Haul Truck Overspeed on Loaded Downgrade",
		Category:           domain.CategorySafety,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when a loaded haul truck (>= 180 t) exceeds 35 km/h on a downgrade <= -6.0%.",
		RecommendedAction:  "Alert pit dispatch to coach operator on retarder usage and review ramp speed-limit compliance.",
		GeneratesWorkOrder: false,
		SAPDamageCode:      "SAFE-SPD",
		SAPNotifType:       "M3",
	},
	{
		ID:                 "BIJIH003",
		Title:              "Smelter Off-Gas SO2 Threshold Breach",
		Category:           domain.CategorySafety,
		Severity:           domain.SeverityCritical,
		Description:        "Triggered when smelter off-gas SO2 concentration reaches or exceeds 250 ppm.",
		RecommendedAction:  "Engage acid-plant scrubber bypass mitigation, verify off-gas duct integrity, and alert HSE control room.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "ENV-SO2",
		SAPNotifType:       "M2",
	},
	{
		ID:                 "BIJIH004",
		Title:              "Active Asset Heartbeat Timeout / Stale Telemetry",
		Category:           domain.CategorySafety,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when an active asset has a mid-stream telemetry gap > 180 seconds, goes silent for > 180 seconds before shift end (trailing silent-death watchdog), or reports zero frames in a full-fleet sweep.",
		RecommendedAction:  "Verify field mesh radio coverage, edge gateway spool connectivity, and onboard telemetry controller power.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "OT-STALE",
		SAPNotifType:       "M2",
	},
	{
		ID:                 "BIJIH005",
		Title:              "Bearing Vibration Degradation Ramp",
		Category:           domain.CategoryPredictive,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when bearing vibration EWMA (alpha=0.35) >= 7.5 mm/s or 5-sample linear slope >= 0.4 mm/s/sample with latest >= 5.5 mm/s.",
		RecommendedAction:  "Schedule ultrasonic bearing inspection, lubrication oil sampling, and planned bearing replacement prior to seizure.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "MECH-BRG",
		SAPNotifType:       "M1",
	},
	{
		ID:                 "BIJIH006",
		Title:              "Engine Coolant Thermal Runaway",
		Category:           domain.CategoryPredictive,
		Severity:           domain.SeverityCritical,
		Description:        "Triggered when engine coolant temperature reaches >= 108.0 C or remains >= 102.0 C for 3 consecutive readings.",
		RecommendedAction:  "Derate and park asset safely; inspect radiator core fouling, thermostat valve, water pump, and coolant level.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "THERM-CL",
		SAPNotifType:       "M2",
	},
	{
		ID:                 "BIJIH007",
		Title:              "Ultra-Class Tire TKPH Thermal Overload",
		Category:           domain.CategoryPredictive,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when ultra-class haul truck tire TKPH reaches or exceeds 1150.",
		RecommendedAction:  "Reroute truck to shorter haul cycle, reduce speed cap, and inspect tire pressure and tread core temperature.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "TIRE-TKPH",
		SAPNotifType:       "M1",
	},
	{
		ID:                 "BIJIH008",
		Title:              "SAG Mill Specific Energy Anomaly",
		Category:           domain.CategoryPredictive,
		Severity:           domain.SeverityMedium,
		Description:        "Triggered when SAG mill specific energy (kWh/t) exceeds asset baseline by >= 20% while throughput > 500 tph.",
		RecommendedAction:  "Inspect SAG mill liner wear, ball charge level, feed fragmentation size (P80), and cyclone split.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "MILL-EFF",
		SAPNotifType:       "M1",
	},
	{
		ID:                 "BIJIH009",
		Title:              "Engine / Hydraulic Oil Pressure Collapse",
		Category:           domain.CategoryPredictive,
		Severity:           domain.SeverityCritical,
		Description:        "Triggered when oil pressure drops to <= 180 kPa while the asset is running.",
		RecommendedAction:  "Execute immediate controlled shutdown to prevent main bearing or hydraulic pump seizure; inspect lines and relief valve.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "HYD-OIL",
		SAPNotifType:       "M2",
	},
	{
		ID:                 "BIJIH010",
		Title:              "Telemetry Duplicate Replay Burst",
		Category:           domain.CategoryIntegrity,
		Severity:           domain.SeverityMedium,
		Description:        "Triggered when 5 or more duplicate telemetry frames are dropped during stream ingestion.",
		RecommendedAction:  "Audit edge WAL checkpoint acknowledgement and field radio retry timers to stop duplicate replay bursts.",
		GeneratesWorkOrder: false,
		SAPDamageCode:      "OT-DUP",
		SAPNotifType:       "M3",
	},
	{
		ID:                 "BIJIH011",
		Title:              "Frozen PLC / Stuck-at-Constant Sensor Register",
		Category:           domain.CategoryIntegrity,
		Severity:           domain.SeverityMedium,
		Description:        "Triggered when >= 6 consecutive identical non-zero readings (diff < 1e-9) occur while running on any monitored analog sensor (vibration, SO2 off-gas, oil pressure, or furnace matte temperature).",
		RecommendedAction:  "Inspect PLC analog input card, accelerometer wiring, and OPC-UA polling scan loop for frozen register.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "OT-PLC",
		SAPNotifType:       "M1",
	},
	{
		ID:                 "BIJIH012",
		Title:              "Edge-to-HQ Clock Skew Drift",
		Category:           domain.CategoryIntegrity,
		Severity:           domain.SeverityLow,
		Description:        "Triggered when |received_at - timestamp| exceeds 120 seconds on live (non-buffered-replay) telemetry.",
		RecommendedAction:  "Verify NTP/PTP time synchronization between field edge nodes and site domain time server.",
		GeneratesWorkOrder: false,
		SAPDamageCode:      "OT-CLK",
		SAPNotifType:       "M3",
	},
	{
		ID:                 "BIJIH013",
		Title:              "Pit-to-Crusher Haulage Tonnage Variance",
		Category:           domain.CategoryReconciliation,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when pit dispatch tonnage and crusher belt-scale tonnage diverge by more than 3.50%.",
		RecommendedAction:  "Calibrate primary crusher belt scale and audit truck payload strut calibration and stockpile rehandle logs.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "REC-HAUL",
		SAPNotifType:       "M1",
	},
	{
		ID:                 "BIJIH014",
		Title:              "Copper Mass-Balance Closure Error",
		Category:           domain.CategoryReconciliation,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when unaccounted copper mass-balance closure error exceeds 2.50%.",
		RecommendedAction:  "Audit head, concentrate, and tailing automatic samplers, moisture assays, and thickener inventory hold-up.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "REC-CU",
		SAPNotifType:       "M1",
	},
	{
		ID:                 "BIJIH015",
		Title:              "Concentrator Copper Recovery Drop",
		Category:           domain.CategoryReconciliation,
		Severity:           domain.SeverityMedium,
		Description:        "Triggered when concentrator copper recovery drops below 84.00% or more than 3.00% below shift target.",
		RecommendedAction:  "Review flotation collector/frother dosage, grind P80 stability, and oxidized ore blend ratio.",
		GeneratesWorkOrder: false,
		SAPDamageCode:      "REC-REC",
		SAPNotifType:       "M3",
	},
	{
		ID:                 "BIJIH016",
		Title:              "Haul Fleet Specific Fuel Consumption Drift",
		Category:           domain.CategoryReconciliation,
		Severity:           domain.SeverityMedium,
		Description:        "Triggered when haul fleet specific fuel consumption drifts >= +18.0% above baseline.",
		RecommendedAction:  "Investigate haul road rolling resistance, shovel queue idling times, and engine injector/air-filter maintenance.",
		GeneratesWorkOrder: false,
		SAPDamageCode:      "EFF-FUEL",
		SAPNotifType:       "M3",
	},
	{
		ID:                 "BIJIH017",
		Title:              "Flash Smelting Furnace Matte Temperature Out-of-Band",
		Category:           domain.CategoryPredictive,
		Severity:           domain.SeverityCritical,
		Description:        "Triggered when double-flash smelting furnace matte temperature drops below 1180 C (freeze risk) or reaches >= 1310 C (refractory lining breach).",
		RecommendedAction:  "Adjust oxygen-enriched concentrate burner feed and lance cooling immediately; inspect furnace refractory thermocouples.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "SMELT-MAT",
		SAPNotifType:       "M2",
	},
	{
		ID:                 "BIJIH018",
		Title:              "Smelter Recovery, Solids Conservation, or Gold Balance Breach",
		Category:           domain.CategoryReconciliation,
		Severity:           domain.SeverityHigh,
		Description:        "Triggered when double-flash smelter cathode copper recovery falls below 95.50%, dry solids conservation error exceeds 2.00%, or gold (Au) closure error exceeds 3.00%.",
		RecommendedAction:  "Audit flash furnace slag copper losses, matte tapping weights, moisture belt scales, and precious-metals fire assays.",
		GeneratesWorkOrder: true,
		SAPDamageCode:      "REC-SMELT",
		SAPNotifType:       "M1",
	},
}

var catalogIndex = buildCatalogIndex()

func buildCatalogIndex() map[string]domain.RuleMeta {
	idx := make(map[string]domain.RuleMeta, len(catalog))
	for _, meta := range catalog {
		idx[meta.ID] = meta
	}
	return idx
}

// Catalog returns a copy of all 18 deterministic operational rules (BIJIH001-BIJIH018).
func Catalog() []domain.RuleMeta {
	out := make([]domain.RuleMeta, len(catalog))
	copy(out, catalog)
	return out
}

// Lookup returns rule metadata by rule ID (e.g. "BIJIH001").
func Lookup(ruleID string) (domain.RuleMeta, bool) {
	meta, ok := catalogIndex[ruleID]
	return meta, ok
}
