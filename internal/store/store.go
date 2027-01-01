package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

const (
	maxRunIDLength = 80
	runsSubdir     = "runs"
	indexFileName  = "index.json"
)

var (
	// ErrNotFound is returned when a requested run does not exist in the store.
	ErrNotFound = errors.New("run not found")
	// ErrInvalidRunID is returned when a run ID fails path traversal or character validation.
	ErrInvalidRunID = errors.New("invalid run_id")
)

// RunSummary captures lightweight index metadata for listing persisted shift runs.
type RunSummary struct {
	RunID           string    `json:"run_id"`
	ShiftID         string    `json:"shift_id"`
	Scenario        string    `json:"scenario"`
	Seed            int64     `json:"seed"`
	CreatedAt       time.Time `json:"created_at"`
	HealthScore     int       `json:"health_score"`
	AlertCount      int       `json:"alert_count"`
	CriticalCount   int       `json:"critical_count"`
	WorkOrderCount  int       `json:"work_order_count"`
	AuditChainValid bool      `json:"audit_chain_valid"`
}

// Store provides crash-safe, thread-safe, cross-process locked file-backed persistence for ShiftRun snapshots.
type Store struct {
	mu        sync.RWMutex
	dir       string
	runsDir   string
	indexPath string
	lockPath  string
	index     map[string]RunSummary
}

// SanitizeRunID validates that id strictly matches [A-Za-z0-9._-]{1,80}, rejects
// path traversal patterns (., .., /, \), leading/trailing dots, and Windows reserved device names.
func SanitizeRunID(id string) (string, error) {
	if len(id) == 0 || len(id) > maxRunIDLength {
		return "", fmt.Errorf("%w: length must be 1..%d", ErrInvalidRunID, maxRunIDLength)
	}
	if id == "." || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("%w: path traversal characters rejected", ErrInvalidRunID)
	}
	if id[0] == '.' || id[len(id)-1] == '.' {
		return "", fmt.Errorf("%w: leading or trailing dot rejected", ErrInvalidRunID)
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		valid := (b >= 'A' && b <= 'Z') ||
			(b >= 'a' && b <= 'z') ||
			(b >= '0' && b <= '9') ||
			b == '.' || b == '_' || b == '-'
		if !valid {
			return "", fmt.Errorf("%w: disallowed character %q", ErrInvalidRunID, b)
		}
	}
	if isWindowsReservedName(id) {
		return "", fmt.Errorf("%w: reserved device name rejected", ErrInvalidRunID)
	}
	if filepath.Base(id) != id || filepath.Clean(id) != id {
		return "", fmt.Errorf("%w: non-canonical path", ErrInvalidRunID)
	}
	return id, nil
}

func isWindowsReservedName(id string) bool {
	base := id
	if idx := strings.IndexByte(base, '.'); idx >= 0 {
		base = base[:idx]
	}
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

// Open initializes or reopens a file-backed Store in dir, creating directories as needed
// and reconciling index.json against persisted run snapshots.
func Open(dir string) (*Store, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil, errors.New("store directory cannot be empty")
	}
	cleanDir := filepath.Clean(trimmed)
	runsDir := filepath.Join(cleanDir, runsSubdir)
	if err := os.MkdirAll(runsDir, 0o750); err != nil {
		return nil, fmt.Errorf("create store runs directory: %w", err)
	}

	st := &Store{
		dir:       cleanDir,
		runsDir:   runsDir,
		indexPath: filepath.Join(cleanDir, indexFileName),
		lockPath:  filepath.Join(cleanDir, lockFileName),
		index:     make(map[string]RunSummary),
	}

	release, err := acquireLock(st.lockPath, defaultLockTimeout)
	if err != nil {
		return nil, err
	}
	defer release()

	if err := st.loadAndReconcileIndex(); err != nil {
		return nil, err
	}
	return st, nil
}

// SaveRun atomically persists a ShiftRun snapshot and updates the store index.
func (s *Store) SaveRun(run domain.ShiftRun) error {
	safeID, err := SanitizeRunID(run.RunID)
	if err != nil {
		return err
	}
	run.RunID = safeID

	s.mu.Lock()
	defer s.mu.Unlock()

	release, err := acquireLock(s.lockPath, defaultLockTimeout)
	if err != nil {
		return err
	}
	defer release()

	if err := s.reloadIndexFromDiskLocked(); err != nil {
		return err
	}
	return s.saveRunLocked(run)
}

// DeleteRun removes a persisted ShiftRun snapshot and updates the store index.
func (s *Store) DeleteRun(runID string) error {
	safeID, err := SanitizeRunID(runID)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	release, err := acquireLock(s.lockPath, defaultLockTimeout)
	if err != nil {
		return err
	}
	defer release()

	if err := s.reloadIndexFromDiskLocked(); err != nil {
		return err
	}

	path, err := s.runFilePath(safeID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrNotFound, safeID)
		}
		return fmt.Errorf("delete run %s: %w", safeID, err)
	}

	delete(s.index, safeID)
	if err := s.persistIndexLocked(); err != nil {
		return fmt.Errorf("persist index: %w", err)
	}
	return nil
}

// GetRun loads a persisted ShiftRun snapshot by its validated run ID.
func (s *Store) GetRun(runID string) (domain.ShiftRun, error) {
	safeID, err := SanitizeRunID(runID)
	if err != nil {
		return domain.ShiftRun{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.readRunLocked(safeID)
}

// LatestRun returns the newest persisted ShiftRun ordered by CreatedAt descending,
// then RunID descending.
func (s *Store) LatestRun() (domain.ShiftRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	release, err := acquireLock(s.lockPath, defaultLockTimeout)
	if err != nil {
		return domain.ShiftRun{}, err
	}
	defer release()

	if err := s.reloadIndexFromDiskLocked(); err != nil {
		return domain.ShiftRun{}, err
	}

	summaries := s.sortedSummariesLocked()
	if len(summaries) == 0 {
		return domain.ShiftRun{}, ErrNotFound
	}
	return s.readRunLocked(summaries[0].RunID)
}

// ListRuns returns summaries of all stored runs sorted newest-first by CreatedAt, then RunID.
func (s *Store) ListRuns() ([]RunSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	release, err := acquireLock(s.lockPath, defaultLockTimeout)
	if err != nil {
		return nil, err
	}
	defer release()

	if err := s.reloadIndexFromDiskLocked(); err != nil {
		return nil, err
	}
	return s.sortedSummariesLocked(), nil
}

// UpdateRun performs an atomic read-modify-save cycle on a persisted ShiftRun under
// in-process and cross-process exclusive locks.
func (s *Store) UpdateRun(runID string, fn func(*domain.ShiftRun) error) (domain.ShiftRun, error) {
	safeID, err := SanitizeRunID(runID)
	if err != nil {
		return domain.ShiftRun{}, err
	}
	if fn == nil {
		return domain.ShiftRun{}, errors.New("update function cannot be nil")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	release, err := acquireLock(s.lockPath, defaultLockTimeout)
	if err != nil {
		return domain.ShiftRun{}, err
	}
	defer release()

	if err := s.reloadIndexFromDiskLocked(); err != nil {
		return domain.ShiftRun{}, err
	}

	run, err := s.readRunLocked(safeID)
	if err != nil {
		return domain.ShiftRun{}, err
	}
	if err := fn(&run); err != nil {
		return domain.ShiftRun{}, err
	}
	run.RunID = safeID

	if err := s.saveRunLocked(run); err != nil {
		return domain.ShiftRun{}, err
	}
	return run, nil
}

func (s *Store) runFilePath(safeID string) (string, error) {
	full := filepath.Join(s.runsDir, safeID+".json")
	rel, err := filepath.Rel(s.runsDir, full)
	if err != nil || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, `/\`) {
		return "", fmt.Errorf("%w: resolved path escapes runs directory", ErrInvalidRunID)
	}
	return full, nil
}

func (s *Store) readRunLocked(safeID string) (domain.ShiftRun, error) {
	path, err := s.runFilePath(safeID)
	if err != nil {
		return domain.ShiftRun{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.ShiftRun{}, fmt.Errorf("%w: %s", ErrNotFound, safeID)
		}
		return domain.ShiftRun{}, fmt.Errorf("read run %s: %w", safeID, err)
	}
	var run domain.ShiftRun
	if err := json.Unmarshal(raw, &run); err != nil {
		return domain.ShiftRun{}, fmt.Errorf("decode run %s: %w", safeID, err)
	}
	return run, nil
}

func (s *Store) saveRunLocked(run domain.ShiftRun) error {
	path, err := s.runFilePath(run.RunID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return fmt.Errorf("encode run %s: %w", run.RunID, err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o640); err != nil {
		return fmt.Errorf("write run %s: %w", run.RunID, err)
	}

	s.index[run.RunID] = summaryFromRun(run)
	if err := s.persistIndexLocked(); err != nil {
		return fmt.Errorf("persist index: %w", err)
	}
	return nil
}

func (s *Store) reloadIndexFromDiskLocked() error {
	raw, err := os.ReadFile(s.indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.index = make(map[string]RunSummary)
			return s.loadAndReconcileIndex()
		}
		return fmt.Errorf("read index: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		s.index = make(map[string]RunSummary)
		return s.loadAndReconcileIndex()
	}
	var loaded []RunSummary
	if err := json.Unmarshal(raw, &loaded); err != nil {
		s.index = make(map[string]RunSummary)
		return s.loadAndReconcileIndex()
	}
	fresh := make(map[string]RunSummary, len(loaded))
	for _, item := range loaded {
		if safeID, idErr := SanitizeRunID(item.RunID); idErr == nil {
			item.RunID = safeID
			fresh[safeID] = item
		}
	}
	s.index = fresh
	return nil
}

func (s *Store) loadAndReconcileIndex() error {
	dirty := false

	raw, err := os.ReadFile(s.indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			dirty = true
		} else {
			return fmt.Errorf("read index: %w", err)
		}
	} else if len(strings.TrimSpace(string(raw))) > 0 {
		var loaded []RunSummary
		if err := json.Unmarshal(raw, &loaded); err != nil {
			// Rebuild index from run files if index.json was corrupted.
			dirty = true
		} else {
			for _, item := range loaded {
				if safeID, idErr := SanitizeRunID(item.RunID); idErr == nil {
					item.RunID = safeID
					s.index[safeID] = item
				} else {
					dirty = true
				}
			}
		}
	}

	entries, err := os.ReadDir(s.runsDir)
	if err != nil {
		return fmt.Errorf("scan runs directory: %w", err)
	}

	onDisk := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		rawID := strings.TrimSuffix(name, ".json")
		safeID, idErr := SanitizeRunID(rawID)
		if idErr != nil {
			continue
		}
		onDisk[safeID] = struct{}{}
		if _, exists := s.index[safeID]; !exists {
			run, readErr := s.readRunLocked(safeID)
			if readErr != nil {
				return readErr
			}
			run.RunID = safeID
			s.index[safeID] = summaryFromRun(run)
			dirty = true
		}
	}

	for id := range s.index {
		if _, exists := onDisk[id]; !exists {
			delete(s.index, id)
			dirty = true
		}
	}

	if dirty {
		if err := s.persistIndexLocked(); err != nil {
			return fmt.Errorf("persist reconciled index: %w", err)
		}
	}
	return nil
}

func (s *Store) sortedSummariesLocked() []RunSummary {
	out := make([]RunSummary, 0, len(s.index))
	for _, item := range s.index {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].RunID > out[j].RunID
	})
	return out
}

func (s *Store) persistIndexLocked() error {
	summaries := s.sortedSummariesLocked()
	data, err := json.MarshalIndent(summaries, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(s.indexPath, data, 0o640)
}

func summaryFromRun(run domain.ShiftRun) RunSummary {
	crit := 0
	for _, a := range run.Alerts {
		if a.Severity == domain.SeverityCritical {
			crit++
		}
	}
	return RunSummary{
		RunID:           run.RunID,
		ShiftID:         run.ShiftID,
		Scenario:        run.Scenario,
		Seed:            run.Seed,
		CreatedAt:       run.CreatedAt,
		HealthScore:     run.HealthScore,
		AlertCount:      len(run.Alerts),
		CriticalCount:   crit,
		WorkOrderCount:  len(run.WorkOrders),
		AuditChainValid: run.AuditChainValid,
	}
}

// writeFileAtomic writes data to a temporary file in the same directory, syncs and closes it,
// and renames it over target with a Windows-safe replace fallback.
func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".bijih-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	_ = os.Chmod(tmpPath, perm)

	if err := os.Rename(tmpPath, target); err == nil {
		cleanupTmp = false
		return nil
	} else {
		// Windows-safe replace fallback if direct rename over an existing target fails.
		if _, statErr := os.Stat(target); statErr != nil {
			return fmt.Errorf("rename temp file to %s: %w", target, err)
		}
		backup := fmt.Sprintf("%s.bak-%d", target, time.Now().UnixNano())
		if bakErr := os.Rename(target, backup); bakErr == nil {
			if renErr := os.Rename(tmpPath, target); renErr == nil {
				cleanupTmp = false
				_ = os.Remove(backup)
				return nil
			} else {
				_ = os.Rename(backup, target)
				return fmt.Errorf("replace target %s: %w", target, renErr)
			}
		}
		if rmErr := os.Remove(target); rmErr == nil {
			if renErr := os.Rename(tmpPath, target); renErr == nil {
				cleanupTmp = false
				return nil
			} else {
				return fmt.Errorf("rename after remove %s: %w", target, renErr)
			}
		}
		return fmt.Errorf("rename temp file to %s: %w", target, err)
	}
}
