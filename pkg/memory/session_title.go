package memory

import "crypto/rand"

// BeginSessionTitle claims the first persisted turn under the session lock.
// A fresh request ID separates identical prompts across clears and recreations.
func (s *JSONLStore) BeginSessionTitle(key, preview string, generate bool) (string, bool, error) {
	lock := s.sessionLock(key)
	lock.Lock()
	defer lock.Unlock()
	meta, err := s.readMeta(key)
	if err != nil || meta.MessageCount != 1 || meta.ForkedFrom != "" || meta.Title != "" || preview == "" {
		return "", false, err
	}
	meta.Title = preview
	if generate {
		meta.TitleRequest = rand.Text()
	}
	if err := s.writeMeta(key, meta); err != nil {
		return "", false, err
	}
	return meta.TitleRequest, true, nil
}

// FinishSessionTitle preserves message counts, recency and concurrent writes.
// Empty model output leaves the preview in place.
func (s *JSONLStore) FinishSessionTitle(key, request, title string) (bool, error) {
	lock := s.sessionLock(key)
	lock.Lock()
	defer lock.Unlock()
	meta, err := s.readMeta(key)
	if err != nil || request == "" || meta.TitleRequest != request {
		return false, err
	}
	meta.TitleRequest = ""
	changed := title != "" && meta.Title != title
	if changed {
		meta.Title = title
	}
	return changed, s.writeMeta(key, meta)
}
