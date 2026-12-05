package evolution

import (
	"context"
	"errors"
	"fmt"
)

var (
	ErrDraftBusy     = errors.New("a draft operation is in progress")
	ErrDraftNotFound = errors.New("draft not found")
	ErrDraftClosed   = errors.New("draft already decided")
)

func (rt *Runtime) ListDrafts(workspace string) ([]SkillDraft, error) {
	drafts, err := rt.storeForWorkspace(workspace).LoadDrafts()
	if err != nil {
		return nil, err
	}
	result := make([]SkillDraft, 0, len(drafts))
	for _, draft := range drafts {
		if draft.WorkspaceID == workspace {
			result = append(result, draft)
		}
	}
	return result, nil
}

func (rt *Runtime) ApplyDraftByID(ctx context.Context, workspace, id string) (SkillDraft, error) {
	return rt.decideDraft(ctx, workspace, id, true)
}

func (rt *Runtime) DismissDraftByID(ctx context.Context, workspace, id string) (SkillDraft, error) {
	return rt.decideDraft(ctx, workspace, id, false)
}

func (rt *Runtime) decideDraft(ctx context.Context, workspace, id string, apply bool) (SkillDraft, error) {
	if !rt.draftMu.TryLock() {
		return SkillDraft{}, ErrDraftBusy
	}
	defer rt.draftMu.Unlock()
	if err := ctx.Err(); err != nil {
		return SkillDraft{}, err
	}
	drafts, err := rt.ListDrafts(workspace)
	if err != nil {
		return SkillDraft{}, err
	}
	store := rt.storeForWorkspace(workspace)
	for _, draft := range drafts {
		if draft.ID != id {
			continue
		}
		if apply {
			if draft.Status != DraftStatusCandidate {
				return SkillDraft{}, ErrDraftClosed
			}
			applier := rt.applierForWorkspace(workspace)
			if applier == nil {
				return SkillDraft{}, fmt.Errorf("draft applier is unavailable")
			}
			return rt.applyCandidateDraft(ctx, workspace, store, applier, draft, "review-"+id)
		}
		if draft.Status == DraftStatusDismissed || draft.Status == DraftStatusAccepted {
			return SkillDraft{}, ErrDraftClosed
		}
		now := rt.now()
		draft.Status, draft.UpdatedAt = DraftStatusDismissed, &now
		return draft, store.SaveDrafts([]SkillDraft{draft})
	}
	return SkillDraft{}, ErrDraftNotFound
}
