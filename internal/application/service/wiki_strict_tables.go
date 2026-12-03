package service

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
)

// ResumeStrictTableReview resumes an explicitly reviewed block, never unknown model calls.
func (s *wikiPageService) ResumeStrictTableReview(
	ctx context.Context, kb string, expected time.Time, reviewID string,
) error {
	if !wikiPageRecoveryEnabled() {
		return errWikiStrictTableConfiguration
	}
	return repository.ResumeStrictWikiTableReview(ctx, s.repo, kb, expected, reviewID)
}
