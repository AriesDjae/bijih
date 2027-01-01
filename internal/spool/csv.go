package spool

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

const (
	maxCSVRows     = 50_000
	defaultShiftID = "UPLOAD-SHIFT"
)

var csvColumns = []string{
	"event_id", "sequence", "asset_id", "asset_kind", "zone", "shift_id",
	"timestamp", "received_at", "running", "payload_tonnes", "speed_kmh",
	"grade_pct", "fuel_rate_lph", "haul_distance_km", "tire_tkph",
	"fatigue_score", "microsleep", "coolant_temp_c", "oil_pressure_kpa",
	"vibration_rms_mms", "throughput_tph", "power_mw", "matte_temp_c",
	"so2_offgas_ppm",
}

// ParseCSV decodes header-driven telemetry CSV rows into validated TelemetryFrames.
// Empty optional numeric or boolean cells stay nil. Missing event_id, received_at,
// shift_id, or running receive deterministic defaults; missing asset_id/timestamp,
// non-finite floats, or >50,000 rows are rejected.
func ParseCSV(r io.Reader) ([]domain.TelemetryFrame, error) {
	if r == nil {
		return nil, errors.New("csv reader cannot be nil")
	}
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	header, err := cr.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("csv input is empty")
		}
		return nil, fmt.Errorf("read csv header: %w", err)
	}
	colIdx := make(map[string]int, len(header))
	for i, raw := range header {
		name := strings.TrimSpace(raw)
		if i == 0 {
			name = strings.TrimPrefix(name, "\xef\xbb\xbf")
		}
		name = strings.ToLower(name)
		if name != "" {
			colIdx[name] = i
		}
	}
	if _, ok := colIdx["asset_id"]; !ok {
		return nil, errors.New("csv header missing required column asset_id")
	}
	if _, ok := colIdx["timestamp"]; !ok {
		return nil, errors.New("csv header missing required column timestamp")
	}

	cell := func(row []string, name string) string {
		idx, ok := colIdx[name]
		if !ok || idx >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[idx])
	}

	var frames []domain.TelemetryFrame
	dataRow := 0
	for {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read csv row %d: %w", dataRow+1, err)
		}
		if isBlankCSVRow(row) {
			continue
		}
		dataRow++
		if dataRow > maxCSVRows {
			return nil, fmt.Errorf("csv exceeds maximum %d rows", maxCSVRows)
		}

		assetID := cell(row, "asset_id")
		if assetID == "" {
			return nil, fmt.Errorf("csv row %d: missing asset_id", dataRow)
		}
		tsRaw := cell(row, "timestamp")
		ts, err := parseCSVTimestamp(tsRaw)
		if err != nil {
			return nil, fmt.Errorf("csv row %d: invalid timestamp %q: %w", dataRow, tsRaw, err)
		}

		rx := ts.Add(2 * time.Second)
		if rxRaw := cell(row, "received_at"); rxRaw != "" {
			rx, err = parseCSVTimestamp(rxRaw)
			if err != nil {
				return nil, fmt.Errorf("csv row %d: invalid received_at %q: %w", dataRow, rxRaw, err)
			}
		}

		seq := uint64(dataRow)
		if seqRaw := cell(row, "sequence"); seqRaw != "" {
			parsedSeq, err := strconv.ParseUint(seqRaw, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("csv row %d: invalid sequence %q: %w", dataRow, seqRaw, err)
			}
			seq = parsedSeq
		}

		shiftID := cell(row, "shift_id")
		if shiftID == "" {
			shiftID = defaultShiftID
		}
		eventID := cell(row, "event_id")
		if eventID == "" {
			eventID = domain.DeterministicID("csv", shiftID, assetID, ts.UTC().Format(time.RFC3339Nano), strconv.Itoa(dataRow))
		}

		running := true
		if runRaw := cell(row, "running"); runRaw != "" {
			b, err := strconv.ParseBool(runRaw)
			if err != nil {
				return nil, fmt.Errorf("csv row %d: invalid running %q: %w", dataRow, runRaw, err)
			}
			running = b
		}

		f := domain.TelemetryFrame{
			EventID:    eventID,
			Sequence:   seq,
			AssetID:    assetID,
			AssetKind:  domain.AssetKind(cell(row, "asset_kind")),
			Zone:       domain.SiteZone(cell(row, "zone")),
			ShiftID:    shiftID,
			Timestamp:  ts,
			ReceivedAt: rx,
			Running:    running,
		}

		optFloats := []struct {
			name string
			dst  **float64
		}{
			{"payload_tonnes", &f.PayloadTonnes},
			{"speed_kmh", &f.SpeedKmh},
			{"grade_pct", &f.GradePct},
			{"fuel_rate_lph", &f.FuelRateLph},
			{"haul_distance_km", &f.HaulDistanceKm},
			{"tire_tkph", &f.TireTKPH},
			{"fatigue_score", &f.FatigueScore},
			{"coolant_temp_c", &f.CoolantTempC},
			{"oil_pressure_kpa", &f.OilPressureKPa},
			{"vibration_rms_mms", &f.VibrationRMSMmS},
			{"throughput_tph", &f.ThroughputTph},
			{"power_mw", &f.PowerMW},
			{"matte_temp_c", &f.MatteTempC},
			{"so2_offgas_ppm", &f.SO2OffGasPPM},
		}
		for _, field := range optFloats {
			raw := cell(row, field.name)
			if raw == "" {
				continue
			}
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("csv row %d: invalid %s %q", dataRow, field.name, raw)
			}
			*field.dst = domain.Float64Ptr(v)
		}

		if msRaw := cell(row, "microsleep"); msRaw != "" {
			b, err := strconv.ParseBool(msRaw)
			if err != nil {
				return nil, fmt.Errorf("csv row %d: invalid microsleep %q: %w", dataRow, msRaw, err)
			}
			f.Microsleep = domain.BoolPtr(b)
		}

		if err := domain.ValidateFrame(f); err != nil {
			return nil, fmt.Errorf("csv row %d: %w", dataRow, err)
		}
		frames = append(frames, f)
	}
	return frames, nil
}

// SampleCSVTemplate returns a 16-row editable CSV sample featuring a coolant spike
// on HT-793-03 and an off-gas SO2 spike on SM-OG-01 that round-trips cleanly through ParseCSV.
func SampleCSVTemplate() []byte {
	frames := sampleTemplateFrames()
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write(csvColumns)
	for _, f := range frames {
		_ = cw.Write([]string{
			f.EventID,
			strconv.FormatUint(f.Sequence, 10),
			f.AssetID,
			string(f.AssetKind),
			string(f.Zone),
			f.ShiftID,
			f.Timestamp.UTC().Format(time.RFC3339),
			f.ReceivedAt.UTC().Format(time.RFC3339),
			strconv.FormatBool(f.Running),
			fmtOptFloat(f.PayloadTonnes),
			fmtOptFloat(f.SpeedKmh),
			fmtOptFloat(f.GradePct),
			fmtOptFloat(f.FuelRateLph),
			fmtOptFloat(f.HaulDistanceKm),
			fmtOptFloat(f.TireTKPH),
			fmtOptFloat(f.FatigueScore),
			fmtOptBool(f.Microsleep),
			fmtOptFloat(f.CoolantTempC),
			fmtOptFloat(f.OilPressureKPa),
			fmtOptFloat(f.VibrationRMSMmS),
			fmtOptFloat(f.ThroughputTph),
			fmtOptFloat(f.PowerMW),
			fmtOptFloat(f.MatteTempC),
			fmtOptFloat(f.SO2OffGasPPM),
		})
	}
	cw.Flush()
	return buf.Bytes()
}

// SampleNDJSONTemplate returns a 16-line editable NDJSON sample matching SampleCSVTemplate.
func SampleNDJSONTemplate() []byte {
	var buf bytes.Buffer
	_ = WriteNDJSON(&buf, sampleTemplateFrames())
	return buf.Bytes()
}

func sampleTemplateFrames() []domain.TelemetryFrame {
	base := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	const shiftID = "SAMPLE-UPLOAD-01"
	frames := make([]domain.TelemetryFrame, 0, 16)

	coolants := []float64{86.2, 89.4, 93.8, 99.5, 104.2, 108.6, 112.5, 96.1}
	for i, temp := range coolants {
		ts := base.Add(time.Duration(i) * time.Minute)
		frames = append(frames, domain.TelemetryFrame{
			EventID:         fmt.Sprintf("sample-ht03-%02d", i+1),
			Sequence:        uint64(i + 1),
			AssetID:         "HT-793-03",
			AssetKind:       domain.AssetHaulTruck,
			Zone:            domain.ZoneOpenPit,
			ShiftID:         shiftID,
			Timestamp:       ts,
			ReceivedAt:      ts.Add(2 * time.Second),
			Running:         true,
			PayloadTonnes:   domain.Float64Ptr(210.0 + float64(i)*1.2),
			SpeedKmh:        domain.Float64Ptr(21.5 - float64(i)*0.4),
			GradePct:        domain.Float64Ptr(3.2),
			FuelRateLph:     domain.Float64Ptr(145.0 + float64(i)*1.8),
			HaulDistanceKm:  domain.Float64Ptr(4.4),
			TireTKPH:        domain.Float64Ptr(875.0 + float64(i)*12.0),
			FatigueScore:    domain.Float64Ptr(31.0),
			Microsleep:      domain.BoolPtr(false),
			CoolantTempC:    domain.Float64Ptr(temp),
			OilPressureKPa:  domain.Float64Ptr(408.0 - float64(i)*4.5),
			VibrationRMSMmS: domain.Float64Ptr(2.4 + float64(i)*0.18),
		})
	}

	so2Readings := []float64{72.0, 96.5, 168.0, 274.0, 320.0, 118.0}
	for i, so2 := range so2Readings {
		ts := base.Add(time.Duration(i) * time.Minute)
		frames = append(frames, domain.TelemetryFrame{
			EventID:         fmt.Sprintf("sample-smog01-%02d", i+1),
			Sequence:        uint64(i + 1),
			AssetID:         "SM-OG-01",
			AssetKind:       domain.AssetOffGasPlant,
			Zone:            domain.ZoneSmelter,
			ShiftID:         shiftID,
			Timestamp:       ts,
			ReceivedAt:      ts.Add(2 * time.Second),
			Running:         true,
			PowerMW:         domain.Float64Ptr(6.4 + float64(i)*0.08),
			SO2OffGasPPM:    domain.Float64Ptr(so2),
			VibrationRMSMmS: domain.Float64Ptr(1.9 + float64(i)*0.09),
		})
	}

	for i := 0; i < 2; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		frames = append(frames, domain.TelemetryFrame{
			EventID:         fmt.Sprintf("sample-sag01-%02d", i+1),
			Sequence:        uint64(i + 1),
			AssetID:         "ML-SAG-01",
			AssetKind:       domain.AssetSAGMill,
			Zone:            domain.ZoneConcentrator,
			ShiftID:         shiftID,
			Timestamp:       ts,
			ReceivedAt:      ts.Add(2 * time.Second),
			Running:         true,
			ThroughputTph:   domain.Float64Ptr(2000.0 + float64(i)*25.0),
			PowerMW:         domain.Float64Ptr(25.0 + float64(i)*0.3),
			OilPressureKPa:  domain.Float64Ptr(422.0 - float64(i)*3.0),
			VibrationRMSMmS: domain.Float64Ptr(2.6 + float64(i)*0.11),
		})
	}
	return frames
}

func isBlankCSVRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func parseCSVTimestamp(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	if t, err := time.Parse("2006-01-02 15:04:05", raw); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, errors.New("expected RFC3339 timestamp")
}

func fmtOptFloat(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

func fmtOptBool(p *bool) string {
	if p == nil {
		return ""
	}
	return strconv.FormatBool(*p)
}
