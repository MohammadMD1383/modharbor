package store

import "time"

// WatchRecord is what the last update check for an instance reported. It lets
// a scheduled, one-shot check tell "new since last time" from "still pending",
// so a notification fires once per change rather than on every run.
type WatchRecord struct {
	InstanceID string `json:"instanceId"`
	// Signature fingerprints the set of available updates.
	Signature string `json:"signature"`
	// Updates holds one stable key per available update, so the next check can
	// tell which entries are new.
	Updates   []string  `json:"updates,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	// ChangedAt is when Signature last changed.
	ChangedAt time.Time `json:"changedAt,omitempty"`
}

// Watch returns the last check recorded for the instance at path.
func (s *Store) Watch(path string) (WatchRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.doc.Watches[path]
	return r, ok
}

// PutWatch records a completed check for the instance at path.
func (s *Store) PutWatch(path string, rec WatchRecord) {
	if path == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doc.Watches == nil {
		s.doc.Watches = map[string]WatchRecord{}
	}
	s.doc.Watches[path] = rec
	s.dirty = true
}
