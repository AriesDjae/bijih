// Package spool implements a crash-safe, CRC32C-framed, store-and-forward edge
// write-ahead log (WAL) for remote mining and smelter OT telemetry.
package spool

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/AriesDjae/bijih/internal/domain"
)

const (
	// MaxFrameBytes enforces the maximum allowed JSON payload size per telemetry frame (1 MiB).
	MaxFrameBytes = 1 << 20

	frameHeaderBytes = 12
)

var (
	// ErrSpoolClosed is returned when operating on a closed Spool.
	ErrSpoolClosed = errors.New("spool is closed")
	// ErrFrameTooLarge is returned when an encoded telemetry frame exceeds MaxFrameBytes.
	ErrFrameTooLarge = errors.New("telemetry frame exceeds MaxFrameBytes")
	// ErrCorruptFrame is returned when a WAL frame fails magic, length, CRC32C, or JSON verification.
	ErrCorruptFrame = errors.New("corrupt spool frame")

	frameMagic  = [4]byte{'B', 'J', 'H', '1'}
	crc32cTable = crc32.MakeTable(crc32.Castagnoli)
)

// Options configures optional WAL durability and bounded deduplication behavior.
type Options struct {
	SyncOnAppend   bool
	MaxDedupWindow int // 0 = unlimited; >0 evicts oldest dedup keys FIFO ring
}

// Spool is a thread-safe, crash-recoverable WAL spool with idempotent deduplication.
type Spool struct {
	mu        sync.Mutex
	path      string
	file      *os.File
	opts      Options
	offset    int64
	seen      map[string]struct{}
	seenOrder []string
	seenHead  int
	stats     domain.IngestStats
	closed    bool
}

// Open opens or creates a WAL spool file at path with default options.
func Open(path string) (*Spool, domain.IngestStats, error) {
	return OpenWithOptions(path, Options{})
}

// OpenWithOptions opens or creates a WAL spool file at path, scans existing records to rebuild
// the deduplication index, and truncates any torn write or CRC32C-corrupted tail
// back to the last known valid frame boundary.
func OpenWithOptions(path string, opts Options) (*Spool, domain.IngestStats, error) {
	if strings.TrimSpace(path) == "" {
		return nil, domain.IngestStats{}, errors.New("spool path cannot be empty")
	}
	if strings.ContainsRune(path, '\x00') {
		return nil, domain.IngestStats{}, errors.New("spool path contains NUL byte")
	}
	cleanPath := filepath.Clean(path)
	if dir := filepath.Dir(cleanPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, domain.IngestStats{}, fmt.Errorf("create spool directory: %w", err)
		}
	}

	f, err := os.OpenFile(cleanPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, domain.IngestStats{}, fmt.Errorf("open spool file: %w", err)
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, domain.IngestStats{}, fmt.Errorf("stat spool file: %w", err)
	}

	s := &Spool{
		path: cleanPath,
		file: f,
		opts: opts,
		seen: make(map[string]struct{}),
	}

	fileSize := info.Size()
	var validOffset int64
	corruptTail := false

	var hdr [frameHeaderBytes]byte
	for validOffset < fileSize {
		remaining := fileSize - validOffset
		if remaining < frameHeaderBytes {
			corruptTail = true
			break
		}
		if _, err := f.ReadAt(hdr[:], validOffset); err != nil {
			corruptTail = true
			break
		}
		if !bytes.Equal(hdr[0:4], frameMagic[:]) {
			corruptTail = true
			break
		}

		payloadLen := binary.BigEndian.Uint32(hdr[4:8])
		expectedCRC := binary.BigEndian.Uint32(hdr[8:12])
		if payloadLen == 0 || payloadLen > MaxFrameBytes {
			corruptTail = true
			break
		}

		frameSize := int64(frameHeaderBytes) + int64(payloadLen)
		if frameSize > remaining {
			corruptTail = true
			break
		}

		payload := make([]byte, payloadLen)
		if _, err := f.ReadAt(payload, validOffset+frameHeaderBytes); err != nil {
			corruptTail = true
			break
		}
		if crc32.Checksum(payload, crc32cTable) != expectedCRC {
			corruptTail = true
			break
		}

		var frame domain.TelemetryFrame
		if err := json.Unmarshal(payload, &frame); err != nil {
			corruptTail = true
			break
		}
		if err := domain.ValidateFrame(frame); err != nil {
			corruptTail = true
			break
		}

		validOffset += frameSize
		s.stats.FramesRead++
		key := domain.DedupKey(frame.AssetID, frame.EventID)
		if _, exists := s.seen[key]; exists {
			s.recordDuplicateLocked(frame.AssetID)
		} else {
			s.recordSeenLocked(key)
			s.stats.FramesAccepted++
			if frame.BufferedReplay {
				s.stats.BufferedReplayed++
			}
		}
	}

	if corruptTail {
		s.stats.CorruptFramesTrunc++
		if err := f.Truncate(validOffset); err != nil {
			_ = f.Close()
			return nil, domain.IngestStats{}, fmt.Errorf("truncate corrupt spool tail: %w", err)
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return nil, domain.IngestStats{}, fmt.Errorf("sync truncated spool: %w", err)
		}
	}

	if _, err := f.Seek(validOffset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, domain.IngestStats{}, fmt.Errorf("seek spool to valid offset: %w", err)
	}
	s.offset = validOffset
	s.stats.WALBytes = validOffset

	return s, s.cloneStatsLocked(), nil
}

// Append validates and appends a single telemetry frame to the WAL.
// Duplicate (AssetID, EventID) keys are dropped idempotently and return (false, nil).
func (s *Spool) Append(f domain.TelemetryFrame) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, ErrSpoolClosed
	}
	accepted, err := s.appendLocked(f)
	if err != nil || !accepted {
		return accepted, err
	}
	if s.opts.SyncOnAppend {
		if err := s.file.Sync(); err != nil {
			return true, fmt.Errorf("sync spool record: %w", err)
		}
	}
	return true, nil
}

func (s *Spool) appendLocked(f domain.TelemetryFrame) (bool, error) {
	if err := domain.ValidateFrame(f); err != nil {
		return false, fmt.Errorf("validate frame: %w", err)
	}

	key := domain.DedupKey(f.AssetID, f.EventID)
	if _, exists := s.seen[key]; exists {
		s.stats.FramesRead++
		s.recordDuplicateLocked(f.AssetID)
		return false, nil
	}

	payload, err := json.Marshal(f)
	if err != nil {
		return false, fmt.Errorf("marshal frame: %w", err)
	}
	if len(payload) == 0 || len(payload) > MaxFrameBytes {
		return false, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, len(payload))
	}

	record := make([]byte, frameHeaderBytes+len(payload))
	copy(record[0:4], frameMagic[:])
	binary.BigEndian.PutUint32(record[4:8], uint32(len(payload)))
	binary.BigEndian.PutUint32(record[8:12], crc32.Checksum(payload, crc32cTable))
	copy(record[frameHeaderBytes:], payload)

	n, err := s.file.WriteAt(record, s.offset)
	if err != nil || n != len(record) {
		// Roll back any partial write so the WAL stays framed on valid boundaries.
		_ = s.file.Truncate(s.offset)
		if err != nil {
			return false, fmt.Errorf("write spool record: %w", err)
		}
		return false, io.ErrShortWrite
	}

	s.offset += int64(len(record))
	s.recordSeenLocked(key)
	s.stats.FramesRead++
	s.stats.FramesAccepted++
	if f.BufferedReplay {
		s.stats.BufferedReplayed++
	}
	s.stats.WALBytes = s.offset
	return true, nil
}

// AppendBatch appends all frames sequentially and calls Sync before returning
// the updated cumulative IngestStats.
func (s *Spool) AppendBatch(frames []domain.TelemetryFrame) (domain.IngestStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.cloneStatsLocked(), ErrSpoolClosed
	}

	for i, frame := range frames {
		if _, err := s.appendLocked(frame); err != nil {
			_ = s.file.Sync()
			return s.cloneStatsLocked(), fmt.Errorf("append frame %d: %w", i, err)
		}
	}
	if err := s.file.Sync(); err != nil {
		return s.cloneStatsLocked(), fmt.Errorf("sync spool batch: %w", err)
	}
	return s.cloneStatsLocked(), nil
}

// Replay reads every frame from offset 0 through the current valid WAL end,
// verifies magic bytes and CRC32C checksums, and invokes fn for each frame.
func (s *Spool) Replay(fn func(domain.TelemetryFrame) error) error {
	if fn == nil {
		return errors.New("replay callback cannot be nil")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrSpoolClosed
	}

	sr := io.NewSectionReader(s.file, 0, s.offset)
	r := bufio.NewReaderSize(sr, 64*1024)

	var hdr [frameHeaderBytes]byte
	var pos int64
	for pos < s.offset {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return fmt.Errorf("%w: truncated header at offset %d: %v", ErrCorruptFrame, pos, err)
		}
		if !bytes.Equal(hdr[0:4], frameMagic[:]) {
			return fmt.Errorf("%w: invalid magic at offset %d", ErrCorruptFrame, pos)
		}
		payloadLen := binary.BigEndian.Uint32(hdr[4:8])
		expectedCRC := binary.BigEndian.Uint32(hdr[8:12])
		if payloadLen == 0 || payloadLen > MaxFrameBytes {
			return fmt.Errorf("%w: invalid payload length %d at offset %d", ErrCorruptFrame, payloadLen, pos)
		}

		payload := make([]byte, payloadLen)
		if _, err := io.ReadFull(r, payload); err != nil {
			return fmt.Errorf("%w: truncated payload at offset %d: %v", ErrCorruptFrame, pos, err)
		}
		if crc32.Checksum(payload, crc32cTable) != expectedCRC {
			return fmt.Errorf("%w: crc32c mismatch at offset %d", ErrCorruptFrame, pos)
		}

		var frame domain.TelemetryFrame
		if err := json.Unmarshal(payload, &frame); err != nil {
			return fmt.Errorf("%w: unmarshal json at offset %d: %v", ErrCorruptFrame, pos, err)
		}
		if err := domain.ValidateFrame(frame); err != nil {
			return fmt.Errorf("%w: invalid frame at offset %d: %v", ErrCorruptFrame, pos, err)
		}

		pos += int64(frameHeaderBytes) + int64(payloadLen)
		if err := fn(frame); err != nil {
			return err
		}
	}
	return nil
}

// Sync flushes buffered WAL writes to stable storage.
func (s *Spool) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrSpoolClosed
	}
	return s.file.Sync()
}

// Close syncs and closes the underlying WAL file. Subsequent calls are no-ops.
func (s *Spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	syncErr := s.file.Sync()
	closeErr := s.file.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// Stats returns a point-in-time snapshot of spool ingest and recovery statistics.
func (s *Spool) Stats() domain.IngestStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cloneStatsLocked()
}

func (s *Spool) recordSeenLocked(key string) {
	if max := s.opts.MaxDedupWindow; max > 0 {
		if len(s.seenOrder) < max {
			s.seenOrder = append(s.seenOrder, key)
		} else {
			oldest := s.seenOrder[s.seenHead]
			delete(s.seen, oldest)
			s.seenOrder[s.seenHead] = key
			s.seenHead = (s.seenHead + 1) % max
		}
	}
	s.seen[key] = struct{}{}
}

func (s *Spool) recordDuplicateLocked(assetID string) {
	s.stats.DuplicatesDropped++
	if s.stats.DuplicatesByAsset == nil {
		s.stats.DuplicatesByAsset = make(map[string]int)
	}
	s.stats.DuplicatesByAsset[assetID]++
}

func (s *Spool) cloneStatsLocked() domain.IngestStats {
	out := s.stats
	if s.stats.DuplicatesByAsset != nil {
		out.DuplicatesByAsset = make(map[string]int, len(s.stats.DuplicatesByAsset))
		for k, v := range s.stats.DuplicatesByAsset {
			out.DuplicatesByAsset[k] = v
		}
	}
	return out
}

// ReadNDJSON decodes newline-delimited JSON telemetry frames from r using a
// bounded scanner (up to MaxFrameBytes per line), skipping blank lines.
func ReadNDJSON(r io.Reader) ([]domain.TelemetryFrame, error) {
	if r == nil {
		return nil, errors.New("ndjson reader cannot be nil")
	}
	scanner := bufio.NewScanner(r)
	// Allow up to MaxFrameBytes payload plus trailing CRLF before rejecting.
	scanner.Buffer(make([]byte, 0, 64*1024), MaxFrameBytes+2)

	var frames []domain.TelemetryFrame
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if len(line) > MaxFrameBytes {
			return nil, fmt.Errorf("ndjson line %d: %w (%d bytes)", lineNum, ErrFrameTooLarge, len(line))
		}
		var frame domain.TelemetryFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			return nil, fmt.Errorf("ndjson line %d: %w", lineNum, err)
		}
		if err := domain.ValidateFrame(frame); err != nil {
			return nil, fmt.Errorf("ndjson line %d: %w", lineNum, err)
		}
		frames = append(frames, frame)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan ndjson: %w", err)
	}
	return frames, nil
}

// WriteNDJSON validates and writes telemetry frames as newline-delimited JSON to w.
func WriteNDJSON(w io.Writer, frames []domain.TelemetryFrame) error {
	if w == nil {
		return errors.New("ndjson writer cannot be nil")
	}
	bw := bufio.NewWriterSize(w, 64*1024)
	for i, frame := range frames {
		if err := domain.ValidateFrame(frame); err != nil {
			return fmt.Errorf("ndjson frame %d: %w", i, err)
		}
		data, err := json.Marshal(frame)
		if err != nil {
			return fmt.Errorf("marshal ndjson frame %d: %w", i, err)
		}
		if len(data) == 0 || len(data) > MaxFrameBytes {
			return fmt.Errorf("ndjson frame %d: %w (%d bytes)", i, ErrFrameTooLarge, len(data))
		}
		if _, err := bw.Write(data); err != nil {
			return fmt.Errorf("write ndjson frame %d: %w", i, err)
		}
		if err := bw.WriteByte('\n'); err != nil {
			return fmt.Errorf("write ndjson newline %d: %w", i, err)
		}
	}
	return bw.Flush()
}
