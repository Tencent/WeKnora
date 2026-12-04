package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"github.com/hibiken/asynq"
)

var errWikiStrictTableConfiguration = errors.New(
	"strict Wiki tables require durable physical-call and page recovery protection",
)

func (s *wikiIngestService) wikiBlocked(ctx context.Context, kb string) error {
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return nil
	}
	block, err := repository.ReadWikiProcessingBlock(ctx, pages.repo, kb)
	if err != nil {
		return err
	}
	if block != nil && block.Reason == "strict_table_review_required" {
		return fmt.Errorf("strict Wiki table review required; operations retained: %w", asynq.SkipRetry)
	}
	if block != nil && block.Reason == "strict_table_configuration_required" {
		if !wikiPageRecoveryEnabled() {
			return fmt.Errorf("%w: %w", errWikiStrictTableConfiguration, asynq.SkipRetry)
		}
		return nil
	}
	if block != nil && block.Reason != "" && block.DependencyFingerprint != "" &&
		repository.WikiBlockDependencyRecoveryEnabled() {
		unchanged, probeErr := repository.WikiProcessingBlockUnchanged(ctx, pages.repo, kb, block)
		if probeErr != nil {
			return probeErr
		}
		if unchanged {
			return fmt.Errorf(
				"wiki %s; dependencies unchanged; durable operations retained: %w",
				block.Reason,
				asynq.SkipRetry,
			)
		}
	}
	if block != nil && block.Reason != "" && time.Now().Before(block.RetryAfter) {
		return fmt.Errorf("wiki %s; durable operations retained: %w", block.Reason, asynq.SkipRetry)
	}
	return nil
}

func (s *wikiIngestService) recordWikiBlock(ctx context.Context, payload WikiIngestPayload, result *error) {
	if *result == nil || errors.Is(*result, asynq.SkipRetry) {
		return
	}
	reason := ""
	switch {
	case errors.Is(*result, tableguard.ErrChanged), errors.Is(*result, tableguard.ErrUnsupported):
		reason = "strict_table_review_required"
	case errors.Is(*result, errWikiStrictTableConfiguration):
		reason = "strict_table_configuration_required"
	case errors.Is(*result, types.ErrLegacySourceRestricted),
		errors.Is(*result, types.ErrPrivateKnowledgeBase), errors.Is(*result, types.ErrExactDocumentScope):
		reason = "source_verification_required"
	case errors.Is(*result, repository.ErrWikiMCPUnverified):
		reason = "verified_regeneration_required"
	default:
		return
	}
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return
	}
	cleanup, cancel := wikiIngestCleanupContext(ctx)
	defer cancel()
	var writeErr error
	if reason == "strict_table_review_required" {
		writeErr = repository.RecordStrictWikiTableReview(
			cleanup, pages.repo, payload.TenantID, payload.KnowledgeBaseID, *result,
		)
	} else {
		writeErr = repository.WriteWikiProcessingBlock(
			cleanup, pages.repo, payload.TenantID, payload.KnowledgeBaseID, reason,
		)
	}
	if writeErr != nil {
		*result = errors.Join(*result, fmt.Errorf("persist wiki block: %w", writeErr))
		return
	}
	// Asynq archives this trigger with its original identity and error. The SQL
	// operations remain pending; housekeeping can recheck authority after cooldown.
	*result = errors.Join(*result, asynq.SkipRetry)
}

func (s *wikiIngestService) clearWikiBlock(ctx context.Context, payload WikiIngestPayload) error {
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return nil
	}
	block, err := repository.ReadWikiProcessingBlock(ctx, pages.repo, payload.KnowledgeBaseID)
	if err != nil || block == nil || block.Reason == "" {
		return err
	}
	if block.Reason == "strict_table_review_required" {
		return nil
	}
	return repository.WriteWikiProcessingBlock(ctx, pages.repo, payload.TenantID, payload.KnowledgeBaseID, "")
}
