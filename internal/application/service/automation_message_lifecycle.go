package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// Allocation and finalization share the run row's write fence. A failed
// message write cannot leave either an unbound placeholder or a terminal run
// that the lease reaper will never visit again.
func (s *AutomationService) allocateAutomationMessages(ctx context.Context, run *types.AutomationRun,
	sessionID, query string,
) (*types.Message, *types.Message, error) {
	var current types.AutomationRun
	var user, answer *types.Message
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		fenced := tx.Model(&types.AutomationRun{}).
			Where("id = ? AND status = ? AND owner = ?", run.ID, types.AutomationRunRunning, s.instance).
			UpdateColumn("owner", s.instance)
		if fenced.Error != nil {
			return fenced.Error
		}
		if fenced.RowsAffected == 0 {
			return errors.New("the run was taken over")
		}
		if err := tx.Where("id = ?", run.ID).Take(&current).Error; err != nil {
			return err
		}
		if current.Resume || current.SessionID != "" ||
			current.UserMessageID != "" || current.AssistantMessageID != "" {
			return errors.New("the run already allocated its conversation turn")
		}
		automation, _, err := loadAutomationMessageScope(tx, &current, sessionID)
		if err != nil {
			return err
		}
		if automation.DeletedAt.Valid {
			return errors.New("the automation was deleted")
		}
		now := s.now()
		user = &types.Message{
			SessionID: sessionID, RequestID: current.ID, Role: "user", Content: query,
			IsCompleted: true, CreatedAt: now, Channel: types.ChannelWeb,
		}
		answer = &types.Message{
			SessionID: sessionID, RequestID: current.ID, Role: "assistant",
			CreatedAt: now, Channel: types.ChannelWeb,
		}
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		if err := tx.Create(answer).Error; err != nil {
			return err
		}
		bound := tx.Model(&types.AutomationRun{}).
			Where("id = ? AND status = ? AND owner = ?", current.ID, types.AutomationRunRunning, s.instance).
			Updates(map[string]any{
				"session_id": sessionID, "user_message_id": user.ID, "assistant_message_id": answer.ID,
			})
		if bound.Error != nil {
			return bound.Error
		}
		if bound.RowsAffected == 0 {
			return errors.New("the run was taken over")
		}
		current.SessionID, current.UserMessageID, current.AssistantMessageID = sessionID, user.ID, answer.ID
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	*run = current
	return user, answer, nil
}

func loadAutomationMessageScope(tx *gorm.DB, run *types.AutomationRun,
	sessionID string,
) (*types.Automation, *types.Session, error) {
	var automation types.Automation
	if err := tx.Unscoped().Select("id", "tenant_id", "owner_user_id", "deleted_at").
		Where("id = ? AND tenant_id = ?", run.AutomationID, run.TenantID).Take(&automation).Error; err != nil {
		return nil, nil, err
	}
	var session types.Session
	if err := tx.Where("id = ? AND tenant_id = ? AND user_id = ?", sessionID, run.TenantID,
		automation.OwnerUserID).Take(&session).Error; err != nil {
		return nil, nil, err
	}
	return &automation, &session, nil
}

func automationClosesMessage(status string) bool {
	return status == types.AutomationRunFailed || status == types.AutomationRunCancelled ||
		status == types.AutomationRunNeedsAttention
}

// Extra execution fields join the same winning transition as message closure.
// Failed CAS and rolled-back writes have no externally visible finalizer work.
func (s *AutomationService) finishRunWithUpdates(ctx context.Context, run *types.AutomationRun,
	from []string, status, reason string, narrow func(*gorm.DB) *gorm.DB, extra map[string]any,
) (bool, error) {
	ctx = context.WithoutCancel(ctx)
	now := s.now()
	updates := map[string]any{}
	for key, value := range extra {
		updates[key] = value
	}
	updates["status"], updates["error"], updates["finished_at"] = status, reason, now
	updates["updated_at"], updates["lease_until"] = now, nil
	var current types.AutomationRun
	var answer *types.Message
	won := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&types.AutomationRun{}).Where("id = ? AND status IN ?", run.ID, from)
		if narrow != nil {
			query = narrow(query)
		}
		changed := query.Updates(updates)
		if changed.Error != nil || changed.RowsAffected == 0 {
			return changed.Error
		}
		won = true
		if err := tx.Where("id = ?", run.ID).Take(&current).Error; err != nil {
			return err
		}
		if automationClosesMessage(status) {
			var err error
			answer, err = s.closeAutomationAnswer(tx, &current, reason, now)
			return err
		}
		return nil
	})
	if err != nil || !won {
		return false, err
	}
	*run = current
	var stopErr error
	if automationClosesMessage(status) {
		stopErr = s.stopRunDelegation(ctx, &current)
	}
	if answer != nil {
		s.publishAutomationCompletion(ctx, &current, answer)
	}
	s.settle(ctx, &current)
	return true, stopErr
}

func (s *AutomationService) closeAutomationAnswer(tx *gorm.DB, run *types.AutomationRun,
	reason string, now time.Time,
) (*types.Message, error) {
	if run.SessionID == "" || run.AssistantMessageID == "" {
		return nil, nil
	}
	if _, _, err := loadAutomationMessageScope(tx, run, run.SessionID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var message types.Message
	fields := []string{"id", "session_id", "content", "is_completed", "run_state"}
	scoped := func() *gorm.DB {
		return tx.Model(&types.Message{}).Where("id = ? AND session_id = ? AND request_id = ? AND role = ?",
			run.AssistantMessageID, run.SessionID, run.ID, "assistant")
	}
	if err := scoped().Select(fields).Take(&message).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	// SuspendedRunService owns closed-step/reference repair for approvals.
	if message.RunState == types.MessageRunStateAwaitingInput {
		return nil, nil
	}
	if !message.IsCompleted {
		if reason == "" {
			reason = "The run was interrupted."
		}
		result := scoped().Where("is_completed = ? AND (run_state IS NULL OR run_state <> ?)", false,
			types.MessageRunStateAwaitingInput).Updates(map[string]any{
			"is_completed": true, "run_state": "", "updated_at": now,
			"content": gorm.Expr("CASE WHEN content IS NULL OR content = '' THEN ? ELSE content END", reason),
		})
		if result.Error != nil {
			return nil, result.Error
		}
		if err := scoped().Select(fields).Take(&message).Error; err != nil {
			return nil, err
		}
	}
	if !message.IsCompleted || message.RunState == types.MessageRunStateAwaitingInput {
		return nil, nil
	}
	return &message, nil
}

// SQL is authoritative. Stream recovery is bounded best effort after commit;
// failures never replay the agent or claim a cross-system atomic guarantee.
func (s *AutomationService) publishAutomationCompletion(ctx context.Context, run *types.AutomationRun,
	answer *types.Message,
) {
	if s.streams == nil {
		return
	}
	// A failed notification must not retain this completed run's live marker.
	// Cleanup gets its own budget even when a stream read exhausted the first.
	defer func() {
		clearCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.streams.ClearLiveRun(clearCtx, run.SessionID, answer.ID); err != nil {
			s.automationStreamFailure(clearCtx, run.ID, "clear live marker", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	events, _, err := s.streams.GetEvents(ctx, run.SessionID, answer.ID, 0)
	if err != nil {
		s.automationStreamFailure(ctx, run.ID, "read", err)
		return
	}
	ready := !run.Resume || run.PendingPromptID == ""
	complete := false
	for _, evt := range events {
		if !ready && automationResumeEvent(evt, run.PendingPromptID) {
			ready = true
			complete = false
		}
		if ready && evt.Type == types.ResponseTypeComplete {
			complete = true
		}
	}
	if !ready {
		if err := s.streams.ResetEvents(ctx, run.SessionID, answer.ID); err != nil {
			s.automationStreamFailure(ctx, run.ID, "reset old segment", err)
			return
		}
	}
	if !complete {
		err := s.streams.AppendEvent(ctx, run.SessionID, answer.ID, interfaces.StreamEvent{
			ID:   fmt.Sprintf("automation-terminal-%s-%s", run.ID, run.PendingPromptID),
			Type: types.ResponseTypeComplete, Done: true, Timestamp: s.now(),
			Data: map[string]interface{}{"final_content": answer.Content},
		})
		if err != nil {
			s.automationStreamFailure(ctx, run.ID, "append completion", err)
			return
		}
	}
}

func automationResumeEvent(evt interfaces.StreamEvent, promptID string) bool {
	switch evt.Type {
	case types.ResponseTypeAgentQuery:
		return evt.Data["resume_pending_id"] == promptID
	case types.ResponseTypeRunResumed:
		return evt.Data["pending_id"] == promptID
	}
	return false
}

func (*AutomationService) automationStreamFailure(ctx context.Context, runID, operation string, err error) {
	logger.Warnf(ctx, "Automation run %s committed; stream %s failed: %v", runID, operation, err)
}
