package controlapi

import (
	"crypto/rand"
	"errors"
	"net/http"
	"slices"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
)

var errApply = errors.New("could not queue configuration")

type configApplication struct {
	previous, committed config.ConfigSnapshot
	status              protocol.ApplyStatus
	restoring           bool
	onApplied           func()
}

func (s *server) operationStatus(w http.ResponseWriter, r *http.Request) {
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	id := r.PathValue("id")
	if c.pending != nil && c.pending.status.ID == id {
		respond(w, 200, c.pending.status)
		return
	}
	for _, status := range c.results {
		if status.ID == id {
			respond(w, 200, status)
			return
		}
	}
	problem(w, 404, "operation_not_found")
}

// The caller holds config.mu. Keep previous secrets only until the Gateway
// acknowledges the exact revision or a conditional restore completes.
func (s *server) commitCandidate(cfg *config.Config, before config.ConfigSnapshot) error {
	return s.commitCandidateWithHook(cfg, before, nil)
}

func (s *server) commitCandidateWithHook(cfg *config.Config, before config.ConfigSnapshot, onApplied func()) error {
	c := &s.config
	if c.pending != nil {
		return errApply
	}
	if c.missing {
		before.Data = nil
	}
	pair, err := config.CommitConfig(c.path, cfg, &before)
	if err != nil {
		return err
	}
	cfg.Revision = config.SnapshotVersion(pair.Data)
	if _, _, err = c.snapshot(); err != nil {
		return err
	}
	if c.offline {
		if onApplied != nil {
			onApplied()
		}
		return nil
	}
	pending := &configApplication{
		previous:  before,
		committed: pair,
		status: protocol.ApplyStatus{
			ID: rand.Text(), Status: "applying", Target: cfg.Revision, Persisted: cfg.Revision, Applied: c.applied,
		},
		onApplied: onApplied,
	}
	c.pending = pending
	if err = s.queueReload(); err != nil {
		s.rollbackLocked(false)
		return errors.Join(errApply, err)
	}
	// Embedders without a reload loop supply a synchronous TriggerReload.
	if !s.options.TrackReload {
		s.finishedLocked("applied", cfg.Revision, "")
		if onApplied != nil {
			onApplied()
		}
	}
	return nil
}

func (s *server) finishedLocked(state string, applied uint64, code string) {
	c := &s.config
	status := c.pending.status
	status.Status = state
	status.Error = code
	status.Applied = applied
	status.Persisted = c.version
	c.applied = applied
	c.pending = nil
	c.results = append(c.results, status)
	if len(c.results) > 64 {
		c.results = slices.Clone(c.results[len(c.results)-64:])
	}
	if s.options.Agent != nil {
		s.publish(events.KindControlConfigUpdated, map[string]any{"etag": c.etag, "version": c.version, "operation": status, "needs_model": s.needsModel()})
	}
}

func (s *server) rollbackLocked(reload bool) {
	c := &s.config
	p := c.pending
	err := config.RestoreConfig(c.path, p.committed, p.previous)
	_, _, readErr := c.snapshot()
	if err != nil || readErr != nil {
		s.finishedLocked("failed", c.applied, "recovery_conflict")
		return
	}
	if reload {
		p.restoring = true
		p.status.Status = "restoring"
		p.status.Persisted = c.version
		if s.queueReload() == nil {
			return
		}
		s.finishedLocked("failed", c.applied, "restore_reload_failed")
		return
	}
	s.finishedLocked("rolled_back", c.applied, "reload_not_queued")
}

func (s *server) reloadFinished(rev uint64, err error) {
	var onApplied func()
	c := &s.config
	c.mu.Lock()
	if c.pending == nil {
		if err == nil && rev > c.applied {
			c.applied = rev
		}
		c.mu.Unlock()
		return
	}
	if rev != c.pending.status.Persisted {
		if rev > c.pending.status.Persisted {
			_, _, _ = c.snapshot()
			s.finishedLocked("failed", c.applied, "superseded")
		}
		c.mu.Unlock()
		return
	}
	if c.pending.restoring {
		if err != nil {
			s.finishedLocked("failed", c.applied, "restore_reload_failed")
		} else {
			s.finishedLocked("rolled_back", rev, "reload_failed")
		}
		c.mu.Unlock()
		return
	}
	if err != nil {
		s.rollbackLocked(true)
		c.mu.Unlock()
		return
	}
	onApplied = c.pending.onApplied
	s.finishedLocked("applied", rev, "")
	c.mu.Unlock()
	if onApplied != nil {
		onApplied()
	}
}
