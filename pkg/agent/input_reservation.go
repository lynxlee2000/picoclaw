package agent

import (
	"context"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/commands"
)

// An identified input occupies one slot from transport acceptance through
// dispatch. A stop removes its reservation under the same lock used to transfer
// it into the worker queue. A late delivery cannot recreate a withdrawn input.
type inputReservation struct {
	owner  *sessionScheduler
	view   *runtimeView
	target *messageRoute
	key    string
	dest   inputDestination
	id     string
}

func (al *AgentLoop) reserveInput(msg bus.InboundMessage) (bus.InboundReservation, error) {
	if msg.Context.Interaction == nil {
		if name, ok := commands.CommandName(msg.Content); ok && name == "stop" {
			if msg.Receipt != nil {
				msg.Receipt.Control = "stop"
			}
			return nil, nil
		}
		// Approval replies are consumed before enqueue, even when the model
		// is blocked on the decision and all input slots are occupied.
		if reply := al.parseExecApprovalReply(msg); reply != nil {
			if msg.Receipt != nil {
				msg.Receipt.Control = "approval_reply"
			}
			return reply, nil
		}
	}
	ctx, release, err := al.requests.enter(context.Background())
	if err != nil {
		return nil, err
	}
	defer release()
	view := runtimeFrom(ctx)
	target := view.resolve(msg)
	if target == nil {
		return nil, nil
	}
	s := &al.scheduler
	r := &inputReservation{
		owner: s, view: view, target: target, key: target.allocation.SessionKey,
		dest: inputDestination{msg.Channel, msg.ChatID}, id: msg.Context.UserRecordID,
	}
	// Card actions have their own completion receipt.
	if msg.Context.Interaction != nil {
		r.id = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrSessionBusy
	}
	slot := s.slotLocked(r.key)
	if slot.blocksInput() || slot.full() {
		return nil, ErrSessionBusy
	}
	if slot.incoming == nil {
		slot.incoming = make(map[*inputReservation]struct{})
	}
	slot.incoming[r] = struct{}{}
	return r, nil
}

// A hot reload can replace the registry while an input is in transit.
// Only reuse the resolved route on the same live runtime view. The scheduler
// rejects a changed session key when taking the reservation.
func routeForInput(view *runtimeView, msg bus.InboundMessage) *messageRoute {
	if r, ok := msg.Reservation.(*inputReservation); ok && r.view == view {
		return r.target
	}
	return view.resolve(msg)
}

func (r *inputReservation) takeLocked(s *sessionScheduler, key string) bool {
	if r.owner != s || r.key != key {
		return false
	}
	slot := s.sessions[key]
	if slot == nil {
		return false
	}
	if _, ok := slot.incoming[r]; !ok {
		return false
	}
	delete(slot.incoming, r)
	return true
}

// Release covers failed publications, control messages and rejected routes.
func (r *inputReservation) Release() {
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.takeLocked(s, r.key) {
		s.pruneLocked(r.key, s.sessions[r.key])
	}
}
