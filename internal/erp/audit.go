package erp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/AriesDjae/bijih/internal/domain"
)

// GenesisHash is the canonical previous hash value for the first audit entry (seq 1).
const GenesisHash = "GENESIS"

// ComputeEntryHash computes the deterministic SHA-256 hex digest of an AuditEntry,
// binding Seq, UTC RFC3339Nano Timestamp, length-delimited Actor/Action/TargetID/Detail,
// and PrevHash to prevent field-boundary collision attacks.
func ComputeEntryHash(e domain.AuditEntry) string {
	h := sha256.New()
	ts := e.Timestamp.UTC().Format(time.RFC3339Nano)
	writeField := func(s string) {
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(s), s)
	}
	_, _ = fmt.Fprintf(h, "%d\x00%s\x00", e.Seq, ts)
	writeField(e.Actor)
	writeField(e.Action)
	writeField(e.TargetID)
	writeField(e.Detail)
	writeField(e.PrevHash)
	return hex.EncodeToString(h.Sum(nil))
}

// VerifyAuditChain validates sequential numbering (1..N), genesis anchor ("GENESIS"),
// PrevHash linkage, and recomputed SHA-256 digest integrity across all audit entries.
func VerifyAuditChain(entries []domain.AuditEntry) (bool, error) {
	expectedPrev := GenesisHash
	for i, e := range entries {
		expectedSeq := uint64(i + 1)
		if e.Seq != expectedSeq {
			return false, fmt.Errorf("audit chain broken at index %d: seq=%d, expected %d", i, e.Seq, expectedSeq)
		}
		if e.PrevHash != expectedPrev {
			return false, fmt.Errorf("audit chain broken at seq %d: prev_hash=%q, expected %q", e.Seq, e.PrevHash, expectedPrev)
		}
		expectedHash := ComputeEntryHash(e)
		if e.Hash != expectedHash {
			return false, fmt.Errorf("audit chain hash mismatch at seq %d: got %q, expected %q", e.Seq, e.Hash, expectedHash)
		}
		expectedPrev = e.Hash
	}
	return true, nil
}

// TamperTestResult summarizes a non-destructive audit hash-chain tamper verification.
type TamperTestResult struct {
	OriginalValid   bool   `json:"original_valid"`
	TamperedSeq     uint64 `json:"tampered_seq"`
	TamperedDetail  string `json:"tampered_detail"`
	DetectedBroken  bool   `json:"detected_broken"`
	VerificationErr string `json:"verification_err"`
}

// SimulateTamperCheck clones entries (never mutating the input slice), verifies the original
// chain, appends " [TAMPERED]" to entry 0's Detail without recomputing hashes, and verifies
// the clone to prove tamper detection catches unauthorized modifications.
func SimulateTamperCheck(entries []domain.AuditEntry) TamperTestResult {
	origValid, origErr := VerifyAuditChain(entries)
	res := TamperTestResult{
		OriginalValid: origValid,
	}
	if len(entries) == 0 {
		if origErr != nil {
			res.VerificationErr = origErr.Error()
		}
		return res
	}
	cloned := slices.Clone(entries)
	cloned[0].Detail += " [TAMPERED]"
	res.TamperedSeq = cloned[0].Seq
	res.TamperedDetail = cloned[0].Detail
	valid, err := VerifyAuditChain(cloned)
	res.DetectedBroken = !valid
	if err != nil {
		res.VerificationErr = err.Error()
	}
	return res
}
