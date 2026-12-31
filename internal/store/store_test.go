package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

func sampleRun(id string, created time.Time, score int, critCount int) domain.ShiftRun {
	alerts := make([]domain.Alert, 0, critCount+1)
	for i := 0; i < critCount; i++ {
		alerts = append(alerts, domain.Alert{
			ID:        fmt.Sprintf("ALR-%s-C%d", id, i),
			RuleID:    "BIJIH001",
			RuleTitle: "Operator Fatigue Microsleep",
			Category:  domain.CategorySafety,
			Severity:  domain.SeverityCritical,
			AssetID:   "HT-793-01",
			Zone:      domain.ZoneOpenPit,
			ShiftID:   "SHIFT-A",
			Timestamp: created,
			Message:   "Critical fatigue detected",
		})
	}
	alerts = append(alerts, domain.Alert{
		ID:        fmt.Sprintf("ALR-%s-M1", id),
		RuleID:    "BIJIH007",
		RuleTitle: "Coolant Elevated",
		Category:  domain.CategoryPredictive,
		Severity:  domain.SeverityMedium,
		AssetID:   "SAG-01",
		Zone:      domain.ZoneConcentrator,
		ShiftID:   "SHIFT-A",
		Timestamp: created,
		Message:   "Coolant trending warm",
	})
	return domain.ShiftRun{
		RunID:       id,
		ShiftID:     "SHIFT-2026-04-01-DAY",
		Scenario:    "nominal",
		Seed:        42,
		CreatedAt:   created.UTC(),
		HealthScore: score,
		Ingest: domain.IngestStats{
			FramesRead:        120,
			FramesAccepted:    115,
			DuplicatesDropped: 5,
			BufferedReplayed:  12,
			WALBytes:          16384,
		},
		Alerts: alerts,
		WorkOrders: []domain.WorkOrder{
			{
				ID:               "WO-001",
				IdempotencyKey:   "key-001",
				NotificationType: "M2",
				Priority:         1,
				Status:           domain.WorkOrderDraft,
				ShiftID:          "SHIFT-2026-04-01-DAY",
				AssetID:          "HT-793-01",
				RuleID:           "BIJIH001",
				Summary:          "Inspect fatigue monitor & operator readiness",
				CreatedAt:        created.UTC(),
				UpdatedAt:        created.UTC(),
			},
		},
		AuditChainValid: true,
	}
}

func TestSanitizeRunID(t *testing.T) {
	valid := []string{
		"run-001",
		"SHIFT_2026.04.01-A",
		"A",
		strings.Repeat("a", 80),
	}
	for _, id := range valid {
		got, err := SanitizeRunID(id)
		if err != nil {
			t.Errorf("SanitizeRunID(%q) unexpected error: %v", id, err)
		}
		if got != id {
			t.Errorf("SanitizeRunID(%q) = %q, want %q", id, got, id)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		"../evil",
		"..\\evil",
		"a/b",
		"a\\b",
		"run..01",
		"run 01",
		"run:01",
		"run;drop",
		"run\x00id",
		".hidden",
		"trailing.",
		"CON",
		"nul",
		"aux.1",
		"COM1",
		"lpt9.json",
		strings.Repeat("a", 81),
	}
	for _, id := range invalid {
		if _, err := SanitizeRunID(id); !errors.Is(err, ErrInvalidRunID) {
			t.Errorf("SanitizeRunID(%q) err = %v, want ErrInvalidRunID", id, err)
		}
	}
}

func TestStoreSaveGetListLatestUpdateAndReopen(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dir, err)
	}

	if _, err := st.LatestRun(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LatestRun on empty store = %v, want ErrNotFound", err)
	}
	emptyList, err := st.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns on empty store failed: %v", err)
	}
	if len(emptyList) != 0 {
		t.Fatalf("ListRuns len = %d, want 0", len(emptyList))
	}

	t1 := time.Date(2026, 4, 1, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 1, 16, 0, 0, 0, time.UTC)

	r1 := sampleRun("run-001", t1, 92, 0)
	r2a := sampleRun("run-002a", t2, 74, 1)
	r2b := sampleRun("run-002b", t2, 68, 2)

	for _, run := range []domain.ShiftRun{r1, r2a, r2b} {
		if err := st.SaveRun(run); err != nil {
			t.Fatalf("SaveRun(%s) failed: %v", run.RunID, err)
		}
	}

	// Verify GetRun roundtrip.
	got, err := st.GetRun("run-002a")
	if err != nil {
		t.Fatalf("GetRun(run-002a) failed: %v", err)
	}
	if got.RunID != r2a.RunID || got.HealthScore != r2a.HealthScore || len(got.Alerts) != len(r2a.Alerts) {
		t.Fatalf("GetRun mismatch: got %+v", got)
	}

	// Verify ListRuns ordering: newest CreatedAt first, then RunID descending.
	list, err := st.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns failed: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("ListRuns len = %d, want 3", len(list))
	}
	wantOrder := []string{"run-002b", "run-002a", "run-001"}
	for i, wantID := range wantOrder {
		if list[i].RunID != wantID {
			t.Errorf("ListRuns[%d].RunID = %q, want %q", i, list[i].RunID, wantID)
		}
	}
	if list[0].CriticalCount != 2 || list[0].AlertCount != 3 || list[0].WorkOrderCount != 1 || !list[0].AuditChainValid {
		t.Errorf("unexpected summary for run-002b: %+v", list[0])
	}

	// Verify LatestRun returns newest.
	latest, err := st.LatestRun()
	if err != nil {
		t.Fatalf("LatestRun failed: %v", err)
	}
	if latest.RunID != "run-002b" {
		t.Fatalf("LatestRun = %q, want run-002b", latest.RunID)
	}

	// Verify UpdateRun atomicity and persistence.
	updated, err := st.UpdateRun("run-002a", func(r *domain.ShiftRun) error {
		r.HealthScore = 88
		r.WorkOrders[0].Status = domain.WorkOrderApproved
		r.WorkOrders[0].ApprovedBy = "planner-1"
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateRun failed: %v", err)
	}
	if updated.HealthScore != 88 || updated.WorkOrders[0].Status != domain.WorkOrderApproved {
		t.Fatalf("UpdateRun returned unexpected state: %+v", updated)
	}

	// Verify failed UpdateRun does not mutate disk state.
	sentinelErr := errors.New("abort update")
	if _, err := st.UpdateRun("run-002a", func(r *domain.ShiftRun) error {
		r.HealthScore = 1
		return sentinelErr
	}); !errors.Is(err, sentinelErr) {
		t.Fatalf("UpdateRun expected sentinelErr, got %v", err)
	}
	afterAbort, err := st.GetRun("run-002a")
	if err != nil {
		t.Fatalf("GetRun after aborted update failed: %v", err)
	}
	if afterAbort.HealthScore != 88 {
		t.Fatalf("aborted UpdateRun mutated stored score to %d, want 88", afterAbort.HealthScore)
	}

	// Reopen persistence check.
	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	list2, err := st2.ListRuns()
	if err != nil {
		t.Fatalf("reopen ListRuns failed: %v", err)
	}
	if len(list2) != 3 || list2[1].HealthScore != 88 {
		t.Fatalf("reopen ListRuns mismatch: %+v", list2)
	}

	// Crash-recovery check: corrupt index.json and reopen; index must rebuild from runs/*.json.
	if err := os.WriteFile(filepath.Join(dir, indexFileName), []byte("{corrupt"), 0o640); err != nil {
		t.Fatalf("write corrupt index: %v", err)
	}
	st3, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen after corrupt index failed: %v", err)
	}
	list3, err := st3.ListRuns()
	if err != nil || len(list3) != 3 {
		t.Fatalf("rebuilt index mismatch: len=%d err=%v", len(list3), err)
	}
}

func TestStorePathTraversalRejection(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	badIDs := []string{"../evil", "a/b", `a\b`, "..", "foo..bar"}
	for _, id := range badIDs {
		r := sampleRun(id, time.Now().UTC(), 80, 0)
		if err := st.SaveRun(r); !errors.Is(err, ErrInvalidRunID) {
			t.Errorf("SaveRun(%q) = %v, want ErrInvalidRunID", id, err)
		}
		if _, err := st.GetRun(id); !errors.Is(err, ErrInvalidRunID) {
			t.Errorf("GetRun(%q) = %v, want ErrInvalidRunID", id, err)
		}
		if _, err := st.UpdateRun(id, func(*domain.ShiftRun) error { return nil }); !errors.Is(err, ErrInvalidRunID) {
			t.Errorf("UpdateRun(%q) = %v, want ErrInvalidRunID", id, err)
		}
	}
}

func TestStoreConcurrentReadWrite(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	baseTime := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	if err := st.SaveRun(sampleRun("shared-run", baseTime, 80, 0)); err != nil {
		t.Fatalf("initial SaveRun failed: %v", err)
	}

	const workers = 8
	const iters = 15
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				runID := fmt.Sprintf("worker-%d-iter-%d", workerID, i)
				if err := st.SaveRun(sampleRun(runID, baseTime.Add(time.Duration(i)*time.Second), 75+i%20, i%2)); err != nil {
					errCh <- fmt.Errorf("SaveRun(%s): %w", runID, err)
					return
				}
				if _, err := st.GetRun(runID); err != nil {
					errCh <- fmt.Errorf("GetRun(%s): %w", runID, err)
					return
				}
				if _, err := st.UpdateRun("shared-run", func(r *domain.ShiftRun) error {
					r.Ingest.FramesAccepted++
					return nil
				}); err != nil {
					errCh <- fmt.Errorf("UpdateRun(shared-run): %w", err)
					return
				}
				if _, err := st.ListRuns(); err != nil {
					errCh <- fmt.Errorf("ListRuns: %w", err)
					return
				}
				if _, err := st.LatestRun(); err != nil {
					errCh <- fmt.Errorf("LatestRun: %w", err)
					return
				}
			}
		}(w)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent store error: %v", err)
	}

	shared, err := st.GetRun("shared-run")
	if err != nil {
		t.Fatalf("GetRun(shared-run) failed: %v", err)
	}
	wantFrames := 115 + workers*iters
	if shared.Ingest.FramesAccepted != wantFrames {
		t.Fatalf("shared-run FramesAccepted = %d, want %d (lost update detected)", shared.Ingest.FramesAccepted, wantFrames)
	}
}
