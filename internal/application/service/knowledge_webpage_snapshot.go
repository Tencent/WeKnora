package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

const webpageSnapshotMaxBytes = 256 * 1024

func (s *knowledgeService) saveKnowledgeWebpageSnapshot(ctx context.Context, knowledge *types.Knowledge, markdown string) error {
	markdown = strings.TrimSpace(markdown)
	if markdown == "" || s.currentAttemptSuperseded(ctx, knowledge.ID) {
		return nil
	}
	truncated := len(markdown) > webpageSnapshotMaxBytes
	if truncated {
		end := webpageSnapshotMaxBytes
		for !utf8.RuneStart(markdown[end]) {
			end--
		}
		markdown = markdown[:end]
	}
	return s.repo.SaveKnowledgeWebpageSnapshot(ctx, knowledge, &types.KnowledgeWebpageSnapshot{
		KnowledgeID: knowledge.ID,
		SourceURL:   knowledge.Source,
		Attempt:     attemptFromCtx(ctx),
		Markdown:    markdown,
		CapturedAt:  time.Now().UTC(),
		Truncated:   truncated,
	})
}

func (s *knowledgeService) GetKnowledgeWebpageSnapshot(
	ctx context.Context, knowledge *types.Knowledge,
) (*types.KnowledgeWebpageSnapshot, error) {
	return s.repo.GetKnowledgeWebpageSnapshot(ctx, knowledge)
}
