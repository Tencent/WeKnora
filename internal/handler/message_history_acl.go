package handler

import (
	"context"
	"slices"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/types"
)

const unavailableHistoryAnswer = "This answer is unavailable because its document access could not be verified."

func (h *MessageHandler) filterHistoryDocuments(ctx context.Context, messages []*types.Message) []*types.Message {
	if !documentaclnative.HistorySourcesRequired(h.historyDocumentAccess) {
		return messages
	}
	out := make([]*types.Message, len(messages))
	for i, message := range messages {
		out[i] = message
		if message == nil {
			continue
		}
		switch message.Role {
		case "assistant", "system":
			if !h.historyAnswerAllowed(ctx, message.ExecutionContext.DocumentProvenance) {
				content := unavailableHistoryAnswer
				if message.RunState == types.MessageRunStateAwaitingInput {
					content += " Send a new message to continue."
				}
				// A redacted projection must not advertise a resumable run
				// without its prompt, or trigger automatic SSE replay.
				out[i] = &types.Message{
					ID: message.ID, SessionID: message.SessionID, RequestID: message.RequestID,
					Role: message.Role, Content: content, IsCompleted: true,
					CreatedAt: message.CreatedAt, UpdatedAt: message.UpdatedAt,
				}
			}
		case "user":
			if len(message.MentionedItems) == 0 && len(message.Images) == 0 {
				continue
			}
			filtered := *message
			if len(message.MentionedItems) > 0 {
				visible := make(types.MentionedItems, 0, len(message.MentionedItems))
				for _, item := range message.MentionedItems {
					if item.Type != "file" || h.historyDocumentAllowed(ctx, item.KBID, item.ID) {
						visible = append(visible, item)
					}
				}
				filtered.MentionedItems = visible
			}
			if len(message.Images) > 0 {
				// Stored captions have no document provenance. Keep the image itself.
				filtered.Images = slices.Clone(message.Images)
				for i := range filtered.Images {
					filtered.Images[i].Caption = ""
				}
			}
			out[i] = &filtered
		}
	}
	return out
}

func (h *MessageHandler) historyAnswerAllowed(ctx context.Context, proof *types.MessageDocumentProvenance) bool {
	return documentaclnative.HistoryDocumentsAllowed(ctx, proof, h.historyDocumentAccess)
}

func (h *MessageHandler) historyDocumentAllowed(ctx context.Context, kbID, docID string) bool {
	if h.historyDocumentAccess == nil || kbID == "" || docID == "" {
		return false
	}
	allowed, err := h.historyDocumentAccess.Check(ctx, kbID, docID)
	return err == nil && allowed
}
