package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"slices"
)

// Receipts outlive a channel and its retry timer. Only bounded fingerprints
// are copied on metadata writes, even for very long client IDs.
const recentRequestLimit = 256

func requestFingerprint(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}

// RequestSeen is a read-only transport preflight. The execution boundary
// independently claims the ID under the session lock.
func (s *JSONLStore) RequestSeen(ctx context.Context, key, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	var retained bool
	meta, err := s.pages.withIndex(ctx, s.dir, key, func(idx *journalIndex, _ *os.File) error {
		retained = slices.Contains(idx.inputIDs, id)
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return retained || slices.Contains(meta.RecentRequests, requestFingerprint(id)), err
}

// ClaimRequest returns true only for a newly admitted input. A process crash
// after the claim cannot establish whether an external tool ran. Treat the
// request as consumed until the user explicitly submits a new request ID.
func (s *JSONLStore) ClaimRequest(ctx context.Context, key, id string) (bool, error) {
	if id == "" {
		return true, nil
	}
	seen, err := s.RequestSeen(ctx, key, id)
	if err != nil || seen {
		return false, err
	}
	lock := s.sessionLock(key)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	meta, err := s.readMeta(key)
	if err != nil {
		return false, err
	}
	fingerprint := requestFingerprint(id)
	if slices.Contains(meta.RecentRequests, fingerprint) {
		return false, nil
	}
	meta.RecentRequests = append(meta.RecentRequests, fingerprint)
	if n := len(meta.RecentRequests); n > recentRequestLimit {
		meta.RecentRequests = meta.RecentRequests[n-recentRequestLimit:]
	}
	if err := s.writeMeta(key, meta); err != nil {
		return false, err
	}
	return true, nil
}
