package session

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const clientTurnPrefix = "miko-turn-"

const (
	clientTurnLease = 30 * time.Second
	clientTurnRenew = 8 * time.Second
)

func validClientTurnID(value string) bool {
	raw, ok := strings.CutPrefix(value, clientTurnPrefix)
	if !ok || len(raw) != 36 {
		return false
	}
	parsed, err := uuid.Parse(raw)
	return err == nil && parsed.Version() == 4 && parsed.Variant() == uuid.RFC4122 && parsed.String() == raw
}

func (h *Handler) failClientTurn(ctx context.Context, message *types.Message) {
	message.RunState = types.MessageRunStateFailed
	message.IsCompleted = true
	if err := h.messageService.UpdateMessage(context.WithoutCancel(ctx), message); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"session_id": message.SessionID, "message_id": message.ID})
	}
}

// The worker owns this heartbeat independently of the HTTP client that sent
// the question. Reading or replaying a stream never renews the lease.
func (h *Handler) keepClientTurn(ctx context.Context, sessionID, messageID string, leaseLost func()) func() {
	ctx, stop := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(clientTurnRenew)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now().UTC()
				ok, err := h.messageService.RenewClientTurn(ctx, sessionID, messageID, now, now.Add(clientTurnLease))
				if err != nil {
					logger.Warnf(ctx, "renew client turn %s: %v", messageID, err)
					continue
				}
				if !ok {
					// Completion or suspension can clear the lease just as
					// the timer fires. Leave their stream finalization alone.
					msg, err := h.messageService.GetMessage(ctx, sessionID, messageID)
					if err == nil && msg != nil &&
						(msg.RunState == types.MessageRunStateFailed || !msg.IsCompleted && msg.RunState == "") {
						leaseLost()
					}
					return
				}
			}
		}
	}()
	return stop
}

func isLeasedClientTurn(message *types.Message) bool {
	return message.ClientTurnLeaseUntil != nil && !message.IsCompleted && message.RunState == ""
}

func (h *Handler) finishRecoveredClientStream(ctx context.Context, c *gin.Context, message *types.Message) bool {
	now := time.Now().UTC()
	if isLeasedClientTurn(message) && !message.ClientTurnLeaseUntil.After(now) {
		if h.promptBroker != nil {
			suspension, err := h.promptBroker.Suspensions().Get(ctx, message.ID)
			if err != nil || suspension != nil {
				// The prompt reaper owns this run if an approval or choice
				// snapshot was saved before the generation worker exited.
				return false
			}
		}
		expired, err := h.messageService.ExpireClientTurn(ctx, message.SessionID, message.ID, now)
		if err != nil {
			logger.Warnf(ctx, "expire client turn %s: %v", message.ID, err)
			return false
		}
		if expired {
			message.IsCompleted = true
			message.RunState = types.MessageRunStateFailed
			if err := h.streamManager.ClearLiveRun(ctx, message.SessionID, message.ID); err != nil {
				logger.Warnf(ctx, "clear expired client turn %s: %v", message.ID, err)
			}
		}
	}
	switch {
	case message.IsCompleted && message.RunState == types.MessageRunStateFailed:
		c.SSEvent("message", gin.H{
			"response_type": types.ResponseTypeError,
			"content":       "原任务已中断，可查看记录后重试。",
			"done":          true,
		})
	case message.IsCompleted && message.RunState == types.MessageRunStateStopped:
		c.SSEvent("message", gin.H{"response_type": "stop", "done": true})
	case message.IsCompleted || message.RunState == types.MessageRunStateAwaitingInput:
		c.SSEvent("message", gin.H{
			"response_type": types.ResponseTypeComplete,
			"data":          gin.H{"suspended": message.RunState == types.MessageRunStateAwaitingInput},
			"done":          true,
		})
	default:
		return false
	}
	c.Writer.Flush()
	return true
}

func (h *Handler) GetClientTurn(c *gin.Context) {
	ctx := c.Request.Context()
	id, turn := c.Param("id"), c.Param("turn_id")
	if !validClientTurnID(turn) {
		c.Error(errors.NewBadRequestError("invalid client turn ID"))
		return
	}
	if _, err := h.sessionService.GetOwnedSession(ctx, id); err != nil {
		c.Error(errors.NewNotFoundError("Session not found"))
		return
	}
	assistant, err := h.messageService.FindClientTurn(ctx, id, turn)
	if err != nil {
		c.Error(errors.NewServiceUnavailableError("暂时无法查询原任务"))
		return
	}
	receipt := gin.H{"turn_id": turn, "status": "missing"}
	if assistant != "" {
		receipt["assistant_message_id"] = assistant
		receipt["status"] = "accepted"
	}
	c.JSON(http.StatusOK, receipt)
}
