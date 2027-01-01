package spool

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

func makeTestFrame(assetID, eventID string, seq uint64, buffered bool) domain.TelemetryFrame {
	ts := time.Date(2026, 12, 31, 0, int(seq%60), 0, 0, time.UTC)
	return domain.TelemetryFrame{
		EventID:         eventID,
		Sequence:        seq,
		AssetID:         assetID,
		AssetKind:       domain.AssetHaulTruck,
		Zone:            domain.ZoneOpenPit,
		ShiftID:         "SHIFT-TEST-01",
		Timestamp:       ts,
		ReceivedAt:      ts.Add(2 * time.Second),
		BufferedReplay:  buffered,
		Running:         true,
		PayloadTonnes:   domain.Float64Ptr(215.5),
		SpeedKmh:        domain.Float64Ptr(21.4),
		GradePct:        domain.Float64Ptr(-2.5),
		CoolantTempC:    domain.Float64Ptr(86.2),
		OilPressureKPa:  domain.Float64Ptr(405.0),
		VibrationRMSMmS: domain.Float64Ptr(2.65),
		Microsleep:      domain.BoolPtr(false),
	}
}

func TestRoundtripAppendReopenReplay(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "sub", "edge.wal")
	sp, openStats, err := Open(walPath)
	if err != nil {
		t.Fatalf("Open new spool: %v", err)
	}
	if !reflect.DeepEqual(openStats, domain.IngestStats{}) {
		t.Fatalf("expected zero stats on new spool, got %+v", openStats)
	}

	frames := []domain.TelemetryFrame{
		makeTestFrame("HT-793-01", "evt-1", 1, false),
		makeTestFrame("HT-793-02", "evt-2", 2, true),
		makeTestFrame("ML-SAG-01", "evt-3", 3, false),
	}

	batchStats, err := sp.AppendBatch(frames)
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	if batchStats.FramesRead != 3 || batchStats.FramesAccepted != 3 ||
		batchStats.DuplicatesDropped != 0 || batchStats.BufferedReplayed != 1 ||
		batchStats.CorruptFramesTrunc != 0 || batchStats.WALBytes <= 0 {
		t.Fatalf("unexpected batch stats: %+v", batchStats)
	}

	if err := sp.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if err := sp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Closing a second time must be a safe no-op.
	if err := sp.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	// Reopen and verify recovered stats and full frame fidelity.
	sp2, reopenStats, err := Open(walPath)
	if err != nil {
		t.Fatalf("reopen spool: %v", err)
	}
	defer func() { _ = sp2.Close() }()

	if !reflect.DeepEqual(reopenStats, batchStats) {
		t.Fatalf("reopen stats mismatch: got %+v, want %+v", reopenStats, batchStats)
	}
	if !reflect.DeepEqual(sp2.Stats(), reopenStats) {
		t.Fatalf("Stats() mismatch: got %+v, want %+v", sp2.Stats(), reopenStats)
	}

	var replayed []domain.TelemetryFrame
	if err := sp2.Replay(func(f domain.TelemetryFrame) error {
		replayed = append(replayed, f)
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if !reflect.DeepEqual(replayed, frames) {
		t.Fatalf("replayed frames mismatch:\ngot:  %+v\nwant: %+v", replayed, frames)
	}
}

func TestIdempotentDeduplication(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "dedup.wal")
	sp, _, err := Open(walPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	f1 := makeTestFrame("HT-793-06", "evt-dup-1", 1, true)
	f2 := makeTestFrame("HT-793-06", "evt-dup-2", 2, false)
	// Same EventID on a different AssetID must NOT collide because key is AssetID::EventID.
	f3 := makeTestFrame("HT-793-01", "evt-dup-1", 1, false)

	accepted, err := sp.Append(f1)
	if err != nil || !accepted {
		t.Fatalf("first Append f1: accepted=%v err=%v", accepted, err)
	}
	accepted, err = sp.Append(f1)
	if err != nil || accepted {
		t.Fatalf("duplicate Append f1: accepted=%v err=%v", accepted, err)
	}

	stats, err := sp.AppendBatch([]domain.TelemetryFrame{f2, f1, f3, f2})
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	if stats.FramesRead != 6 || stats.FramesAccepted != 3 || stats.DuplicatesDropped != 3 || stats.BufferedReplayed != 1 {
		t.Fatalf("unexpected dedup stats: %+v", stats)
	}
	if err := sp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopen and verify dedup index was rebuilt from disk.
	sp2, _, err := Open(walPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = sp2.Close() }()

	accepted, err = sp2.Append(f1)
	if err != nil || accepted {
		t.Fatalf("post-reopen duplicate f1: accepted=%v err=%v", accepted, err)
	}
	if s := sp2.Stats(); s.DuplicatesDropped != 1 || s.FramesAccepted != 3 {
		t.Fatalf("unexpected post-reopen stats: %+v", s)
	}

	var count int
	if err := sp2.Replay(func(domain.TelemetryFrame) error {
		count++
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 unique replayed frames, got %d", count)
	}
}

func TestTornWriteTailTruncation(t *testing.T) {
	tests := []struct {
		name      string
		appendBad func(t *testing.T, f *os.File)
	}{
		{
			name: "torn_header_bytes",
			appendBad: func(t *testing.T, f *os.File) {
				t.Helper()
				if _, err := f.Write([]byte{'B', 'J', 'H', '1', 0x00}); err != nil {
					t.Fatalf("write torn header: %v", err)
				}
			},
		},
		{
			name: "torn_payload_bytes",
			appendBad: func(t *testing.T, f *os.File) {
				t.Helper()
				var hdr [frameHeaderBytes]byte
				copy(hdr[0:4], frameMagic[:])
				binary.BigEndian.PutUint32(hdr[4:8], 256)
				binary.BigEndian.PutUint32(hdr[8:12], 0xDEADBEEF)
				if _, err := f.Write(hdr[:]); err != nil {
					t.Fatalf("write header: %v", err)
				}
				if _, err := f.Write([]byte(`{"event_id":"partial"`)); err != nil {
					t.Fatalf("write partial payload: %v", err)
				}
			},
		},
		{
			name: "invalid_magic_at_tail",
			appendBad: func(t *testing.T, f *os.File) {
				t.Helper()
				if _, err := f.Write([]byte("XXXX00001111garbage")); err != nil {
					t.Fatalf("write bad magic: %v", err)
				}
			},
		},
		{
			name: "oversized_length_header_at_tail",
			appendBad: func(t *testing.T, f *os.File) {
				t.Helper()
				var hdr [frameHeaderBytes]byte
				copy(hdr[0:4], frameMagic[:])
				binary.BigEndian.PutUint32(hdr[4:8], MaxFrameBytes+1)
				binary.BigEndian.PutUint32(hdr[8:12], 0x12345678)
				if _, err := f.Write(hdr[:]); err != nil {
					t.Fatalf("write oversized header: %v", err)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			walPath := filepath.Join(t.TempDir(), tc.name+".wal")
			sp, _, err := Open(walPath)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			initial := []domain.TelemetryFrame{
				makeTestFrame("HT-793-01", "evt-1", 1, false),
				makeTestFrame("HT-793-01", "evt-2", 2, false),
				makeTestFrame("HT-793-01", "evt-3", 3, false),
			}
			validStats, err := sp.AppendBatch(initial)
			if err != nil {
				t.Fatalf("AppendBatch: %v", err)
			}
			if err := sp.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			raw, err := os.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				t.Fatalf("open raw wal: %v", err)
			}
			tc.appendBad(t, raw)
			if err := raw.Close(); err != nil {
				t.Fatalf("close raw wal: %v", err)
			}

			sp2, recStats, err := Open(walPath)
			if err != nil {
				t.Fatalf("reopen after torn write: %v", err)
			}
			if recStats.CorruptFramesTrunc != 1 {
				t.Fatalf("expected CorruptFramesTrunc=1, got %+v", recStats)
			}
			if recStats.FramesAccepted != 3 || recStats.WALBytes != validStats.WALBytes {
				t.Fatalf("unexpected recovered stats: got %+v, want WALBytes=%d", recStats, validStats.WALBytes)
			}

			info, err := os.Stat(walPath)
			if err != nil {
				t.Fatalf("stat truncated wal: %v", err)
			}
			if info.Size() != validStats.WALBytes {
				t.Fatalf("file not truncated: size=%d want=%d", info.Size(), validStats.WALBytes)
			}

			// Verify spool accepts fresh frames cleanly after truncation.
			f4 := makeTestFrame("HT-793-01", "evt-4", 4, false)
			accepted, err := sp2.Append(f4)
			if err != nil || !accepted {
				t.Fatalf("Append after recovery: accepted=%v err=%v", accepted, err)
			}
			if err := sp2.Close(); err != nil {
				t.Fatalf("Close after recovery: %v", err)
			}

			sp3, cleanStats, err := Open(walPath)
			if err != nil {
				t.Fatalf("third Open: %v", err)
			}
			defer func() { _ = sp3.Close() }()
			if cleanStats.CorruptFramesTrunc != 0 || cleanStats.FramesAccepted != 4 {
				t.Fatalf("expected clean 4 frames on third open, got %+v", cleanStats)
			}
		})
	}
}

func TestBitFlipCRCCorruptionRecovery(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "bitflip.wal")
	sp, _, err := Open(walPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	f1 := makeTestFrame("HT-793-01", "evt-1", 1, false)
	f2 := makeTestFrame("HT-793-02", "evt-2", 2, false)
	f3 := makeTestFrame("HT-793-03", "evt-3", 3, false)
	f4 := makeTestFrame("HT-793-04", "evt-4", 4, false)

	if _, err := sp.Append(f1); err != nil {
		t.Fatalf("Append f1: %v", err)
	}
	if _, err := sp.Append(f2); err != nil {
		t.Fatalf("Append f2: %v", err)
	}
	offsetAfterTwo := sp.Stats().WALBytes

	if _, err := sp.AppendBatch([]domain.TelemetryFrame{f3, f4}); err != nil {
		t.Fatalf("AppendBatch f3,f4: %v", err)
	}
	if err := sp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Flip a single bit inside frame 3's JSON payload.
	data, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	flipPos := offsetAfterTwo + frameHeaderBytes + 8
	data[flipPos] ^= 0x01
	if err := os.WriteFile(walPath, data, 0o600); err != nil {
		t.Fatalf("WriteFile bitflip: %v", err)
	}

	sp2, recStats, err := Open(walPath)
	if err != nil {
		t.Fatalf("reopen after bitflip: %v", err)
	}
	defer func() { _ = sp2.Close() }()

	if recStats.CorruptFramesTrunc != 1 || recStats.FramesAccepted != 2 || recStats.WALBytes != offsetAfterTwo {
		t.Fatalf("unexpected recovery stats: got %+v, want WALBytes=%d", recStats, offsetAfterTwo)
	}

	var got []string
	if err := sp2.Replay(func(f domain.TelemetryFrame) error {
		got = append(got, f.EventID)
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"evt-1", "evt-2"}) {
		t.Fatalf("unexpected replayed IDs after CRC recovery: %v", got)
	}

	// Also verify Replay catches silent on-disk bit-flip occurring after Open.
	raw, err := os.OpenFile(walPath, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	var b [1]byte
	if _, err := raw.ReadAt(b[:], frameHeaderBytes+4); err != nil {
		_ = raw.Close()
		t.Fatalf("ReadAt: %v", err)
	}
	b[0] ^= 0x80
	if _, err := raw.WriteAt(b[:], frameHeaderBytes+4); err != nil {
		_ = raw.Close()
		t.Fatalf("WriteAt: %v", err)
	}
	_ = raw.Close()

	err = sp2.Replay(func(domain.TelemetryFrame) error { return nil })
	if !errors.Is(err, ErrCorruptFrame) {
		t.Fatalf("expected ErrCorruptFrame on corrupted live Replay, got: %v", err)
	}
}

func TestConcurrentAppendSafety(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "concurrent.wal")
	sp, _, err := Open(walPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const workers = 8
	const perWorker = 25
	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			assetID := fmt.Sprintf("HT-793-%02d", workerID+1)
			for i := 0; i < perWorker; i++ {
				frame := makeTestFrame(assetID, fmt.Sprintf("evt-%d-%d", workerID, i), uint64(i+1), i%3 == 0)
				if _, err := sp.Append(frame); err != nil {
					errCh <- err
					return
				}
				// Re-submit duplicate concurrently.
				if _, err := sp.Append(frame); err != nil {
					errCh <- err
					return
				}
				_ = sp.Stats()
			}
		}(w)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent Append error: %v", err)
	}

	stats := sp.Stats()
	wantUnique := workers * perWorker
	if stats.FramesAccepted != wantUnique || stats.DuplicatesDropped != wantUnique || stats.FramesRead != wantUnique*2 {
		t.Fatalf("unexpected concurrent stats: %+v", stats)
	}
	if err := sp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	sp2, reopenStats, err := Open(walPath)
	if err != nil {
		t.Fatalf("reopen concurrent wal: %v", err)
	}
	defer func() { _ = sp2.Close() }()

	if reopenStats.FramesAccepted != wantUnique || reopenStats.CorruptFramesTrunc != 0 {
		t.Fatalf("unexpected reopen stats: %+v", reopenStats)
	}

	var replayedCount int
	if err := sp2.Replay(func(domain.TelemetryFrame) error {
		replayedCount++
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if replayedCount != wantUnique {
		t.Fatalf("replayed %d frames, want %d", replayedCount, wantUnique)
	}
}

func TestNDJSONRoundtripAndBounds(t *testing.T) {
	frames := []domain.TelemetryFrame{
		makeTestFrame("HT-793-01", "evt-a", 1, false),
		makeTestFrame("ML-SAG-01", "evt-b", 2, true),
	}

	var buf bytes.Buffer
	if err := WriteNDJSON(&buf, frames); err != nil {
		t.Fatalf("WriteNDJSON: %v", err)
	}

	// Inject blank lines and CRLF to verify blank-line skipping.
	withBlanks := "\n  \r\n" + buf.String() + "\n\t \n"
	got, err := ReadNDJSON(strings.NewReader(withBlanks))
	if err != nil {
		t.Fatalf("ReadNDJSON: %v", err)
	}
	if !reflect.DeepEqual(got, frames) {
		t.Fatalf("NDJSON roundtrip mismatch:\ngot:  %+v\nwant: %+v", got, frames)
	}

	// Oversized line exceeding MaxFrameBytes must fail.
	oversizedLine := fmt.Sprintf(`{"event_id":"%s","asset_id":"HT-793-01","shift_id":"S1","timestamp":"2026-12-31T00:00:00Z","received_at":"2026-12-31T00:00:01Z"}`+"\n",
		strings.Repeat("A", MaxFrameBytes+64))
	if _, err := ReadNDJSON(strings.NewReader(oversizedLine)); err == nil {
		t.Fatal("expected error for oversized NDJSON line, got nil")
	}

	// Invalid telemetry frame in NDJSON must fail.
	invalidLine := `{"event_id":"","asset_id":"HT-793-01","shift_id":"S1","timestamp":"2026-12-31T00:00:00Z","received_at":"2026-12-31T00:00:01Z"}` + "\n"
	if _, err := ReadNDJSON(strings.NewReader(invalidLine)); err == nil {
		t.Fatal("expected validation error for NDJSON line missing event_id, got nil")
	}

	// Nil reader / writer rejected cleanly.
	if _, err := ReadNDJSON(nil); err == nil {
		t.Fatal("expected error for nil reader")
	}
	if err := WriteNDJSON(nil, frames); err == nil {
		t.Fatal("expected error for nil writer")
	}
}

func TestOversizedInvalidAndClosedRejection(t *testing.T) {
	if _, _, err := Open(""); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, _, err := Open("bad\x00path.wal"); err == nil {
		t.Fatal("expected error for NUL byte in path")
	}

	walPath := filepath.Join(t.TempDir(), "reject.wal")
	sp, _, err := Open(walPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Missing required fields.
	badFrame := makeTestFrame("HT-793-01", "", 1, false)
	if accepted, err := sp.Append(badFrame); err == nil || accepted {
		t.Fatalf("expected error for missing event_id, got accepted=%v err=%v", accepted, err)
	}

	// NaN float field.
	nanFrame := makeTestFrame("HT-793-01", "evt-nan", 1, false)
	nanFrame.CoolantTempC = domain.Float64Ptr(math.NaN())
	if accepted, err := sp.Append(nanFrame); err == nil || accepted {
		t.Fatalf("expected error for NaN sensor, got accepted=%v err=%v", accepted, err)
	}

	// Oversized frame exceeding MaxFrameBytes.
	hugeFrame := makeTestFrame("HT-793-01", strings.Repeat("X", MaxFrameBytes), 1, false)
	if accepted, err := sp.Append(hugeFrame); !errors.Is(err, ErrFrameTooLarge) || accepted {
		t.Fatalf("expected ErrFrameTooLarge, got accepted=%v err=%v", accepted, err)
	}
	if err := WriteNDJSON(&bytes.Buffer{}, []domain.TelemetryFrame{hugeFrame}); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected WriteNDJSON ErrFrameTooLarge, got: %v", err)
	}

	// Nil Replay callback rejected.
	if err := sp.Replay(nil); err == nil {
		t.Fatal("expected error for nil Replay callback")
	}

	// Confirm WAL stayed clean (0 bytes) after all rejections.
	if st := sp.Stats(); st.WALBytes != 0 || st.FramesAccepted != 0 {
		t.Fatalf("expected untouched WAL after rejections, got %+v", st)
	}

	if err := sp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Operations on closed spool return ErrSpoolClosed.
	valid := makeTestFrame("HT-793-01", "evt-closed", 1, false)
	if _, err := sp.Append(valid); !errors.Is(err, ErrSpoolClosed) {
		t.Fatalf("expected ErrSpoolClosed on Append, got %v", err)
	}
	if _, err := sp.AppendBatch([]domain.TelemetryFrame{valid}); !errors.Is(err, ErrSpoolClosed) {
		t.Fatalf("expected ErrSpoolClosed on AppendBatch, got %v", err)
	}
	if err := sp.Sync(); !errors.Is(err, ErrSpoolClosed) {
		t.Fatalf("expected ErrSpoolClosed on Sync, got %v", err)
	}
	if err := sp.Replay(func(domain.TelemetryFrame) error { return nil }); !errors.Is(err, ErrSpoolClosed) {
		t.Fatalf("expected ErrSpoolClosed on Replay, got %v", err)
	}
}

func TestOpenWithOptionsDedupByAssetAndBoundedWindow(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "bounded.wal")
	sp, _, err := OpenWithOptions(walPath, Options{
		SyncOnAppend:   true,
		MaxDedupWindow: 2,
	})
	if err != nil {
		t.Fatalf("OpenWithOptions: %v", err)
	}

	f1 := makeTestFrame("HT-793-01", "evt-1", 1, false)
	f2 := makeTestFrame("HT-793-02", "evt-2", 2, false)
	f3 := makeTestFrame("HT-793-03", "evt-3", 3, false)

	if ok, err := sp.Append(f1); err != nil || !ok {
		t.Fatalf("append f1: ok=%v err=%v", ok, err)
	}
	if ok, err := sp.Append(f2); err != nil || !ok {
		t.Fatalf("append f2: ok=%v err=%v", ok, err)
	}
	// Duplicate within window dropped and attributed per asset.
	if ok, err := sp.Append(f1); err != nil || ok {
		t.Fatalf("dup f1 should be dropped: ok=%v err=%v", ok, err)
	}
	// Pushing f3 evicts f1 from FIFO dedup ring (window=2 now holds f2, f3).
	if ok, err := sp.Append(f3); err != nil || !ok {
		t.Fatalf("append f3: ok=%v err=%v", ok, err)
	}
	if ok, err := sp.Append(f2); err != nil || ok {
		t.Fatalf("dup f2 should still be dropped: ok=%v err=%v", ok, err)
	}
	if ok, err := sp.Append(f1); err != nil || !ok {
		t.Fatalf("evicted f1 should be re-accepted after FIFO eviction: ok=%v err=%v", ok, err)
	}

	st := sp.Stats()
	if st.DuplicatesDropped != 2 || st.DuplicatesByAsset["HT-793-01"] != 1 || st.DuplicatesByAsset["HT-793-02"] != 1 {
		t.Fatalf("unexpected DuplicatesByAsset stats: %+v", st)
	}
	// Deep-copy guard: mutating returned map must not alter spool internal state.
	st.DuplicatesByAsset["HT-793-01"] = 999
	if sp.Stats().DuplicatesByAsset["HT-793-01"] != 1 {
		t.Fatalf("Stats() returned aliased DuplicatesByAsset map")
	}
	if err := sp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopen with unlimited dedup window: counts duplicates already on disk per asset.
	sp2, reopenStats, err := OpenWithOptions(walPath, Options{})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = sp2.Close() }()
	if reopenStats.DuplicatesDropped != 1 || reopenStats.DuplicatesByAsset["HT-793-01"] != 1 {
		t.Fatalf("expected reopen duplicate attribution for re-appended f1, got %+v", reopenStats)
	}
}

func TestCSVParseAndTemplates(t *testing.T) {
	csvBytes := SampleCSVTemplate()
	csvFrames, err := ParseCSV(bytes.NewReader(csvBytes))
	if err != nil {
		t.Fatalf("ParseCSV(SampleCSVTemplate): %v", err)
	}
	if len(csvFrames) != 16 {
		t.Fatalf("SampleCSVTemplate rows = %d, want 16", len(csvFrames))
	}

	ndjsonBytes := SampleNDJSONTemplate()
	ndjsonFrames, err := ReadNDJSON(bytes.NewReader(ndjsonBytes))
	if err != nil {
		t.Fatalf("ReadNDJSON(SampleNDJSONTemplate): %v", err)
	}
	if len(ndjsonFrames) != 16 {
		t.Fatalf("SampleNDJSONTemplate lines = %d, want 16", len(ndjsonFrames))
	}

	// Minimal header with BOM, omitted optional defaults, empty numeric cells stay nil.
	minimal := "\xef\xbb\xbfasset_id,timestamp,coolant_temp_c\nHT-793-03,2026-12-31T01:00:00Z,91.5\nHT-793-03,2026-12-31T01:01:00Z,\n"
	parsed, err := ParseCSV(strings.NewReader(minimal))
	if err != nil {
		t.Fatalf("ParseCSV minimal: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("minimal len = %d, want 2", len(parsed))
	}
	if parsed[0].EventID == "" || parsed[0].ShiftID != "UPLOAD-SHIFT" || !parsed[0].Running {
		t.Fatalf("defaults not populated: %+v", parsed[0])
	}
	if !parsed[0].ReceivedAt.Equal(parsed[0].Timestamp.Add(2 * time.Second)) {
		t.Fatalf("received_at = %v, want +2s", parsed[0].ReceivedAt)
	}
	if parsed[0].CoolantTempC == nil || *parsed[0].CoolantTempC != 91.5 {
		t.Fatalf("coolant_temp_c = %v, want 91.5", parsed[0].CoolantTempC)
	}
	if parsed[1].CoolantTempC != nil || parsed[1].PayloadTonnes != nil {
		t.Fatalf("empty optional cells should stay nil: %+v", parsed[1])
	}
	// Deterministic event_id generation.
	parsedAgain, _ := ParseCSV(strings.NewReader(minimal))
	if parsed[0].EventID != parsedAgain[0].EventID {
		t.Fatalf("event_id not deterministic: %s vs %s", parsed[0].EventID, parsedAgain[0].EventID)
	}

	// Rejection cases: missing asset_id, missing timestamp, NaN/Inf, >50,000 rows.
	if _, err := ParseCSV(strings.NewReader("timestamp\n2026-12-31T01:00:00Z\n")); err == nil {
		t.Fatal("expected error when asset_id column missing")
	}
	if _, err := ParseCSV(strings.NewReader("asset_id\nHT-793-01\n")); err == nil {
		t.Fatal("expected error when timestamp column missing")
	}
	if _, err := ParseCSV(strings.NewReader("asset_id,timestamp,coolant_temp_c\nHT-793-01,2026-12-31T01:00:00Z,NaN\n")); err == nil {
		t.Fatal("expected error for NaN coolant_temp_c")
	}
	if _, err := ParseCSV(strings.NewReader("asset_id,timestamp,coolant_temp_c\nHT-793-01,2026-12-31T01:00:00Z,+Inf\n")); err == nil {
		t.Fatal("expected error for +Inf coolant_temp_c")
	}
	if _, err := ParseCSV(nil); err == nil {
		t.Fatal("expected error for nil CSV reader")
	}

	var bigCSV strings.Builder
	bigCSV.WriteString("asset_id,timestamp\n")
	row := "HT-793-01,2026-12-31T01:00:00Z\n"
	for i := 0; i < 50_001; i++ {
		bigCSV.WriteString(row)
	}
	if _, err := ParseCSV(strings.NewReader(bigCSV.String())); err == nil {
		t.Fatal("expected error for CSV exceeding 50,000 rows")
	}
}
