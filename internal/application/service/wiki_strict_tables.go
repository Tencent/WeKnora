package service

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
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

// ReadStrictTableReview reads only exact retained metadata, with current source checks.
func (s *wikiPageService) ReadStrictTableReview(
	ctx context.Context, kb string, expected time.Time, reviewID, cursor string,
) (*types.WikiStrictReviewView, error) {
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return repository.ReadStrictWikiTableReview(bounded, s.repo, kb, expected, reviewID, cursor)
}
