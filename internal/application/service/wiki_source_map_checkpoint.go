package service

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
)

type wikiSavedSourceMap struct {
	Result  docIngestResult `json:"result"`
	Updates []SlugUpdate    `json:"updates"`
}

func (s *wikiIngestService) failWikiSourceRecoveryDocs(
	ctx context.Context,
	docs []*docIngestResult,
	code string,
	cause error,
) {
	cleanup, stop := wikiIngestCleanupContext(ctx)
	defer stop()
	for _, doc := range docs {
		if doc != nil {
			s.tracker().
				FailSpan(cleanup, doc.WikiSpan, code, "Source recovery unfinished; original work retained", cause)
		}
	}
}

func (s *wikiIngestService) wikiSourceMapKey(
	ctx context.Context,
	model chat.Chat,
	payload WikiIngestPayload,
	op WikiPendingOp,
	batch *WikiBatchContext,
) (string, error) {
	if payload.RecoveryPlanID == "" {
		return "", nil
	}
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return "", repository.ErrWikiCheckpointUnavailable
	}
	fingerprint, ok := resolvedWikiCheckpointModel(model)
	if !ok {
		return "", repository.ErrWikiCheckpointUnavailable
	}
	var metadata physicalcall.Metadata
	physicalcall.ApplySourceRecovery(ctx, &metadata)
	if metadata.RecoveryPlanID != payload.RecoveryPlanID || metadata.RecoveryKnowledgeID != op.KnowledgeID ||
		len(metadata.RecoverySourceVersion) != 64 {
		return "", repository.ErrWikiMCPInputsChanged
	}
	manual, err := repository.WikiSourceManualIntent(ctx, pages.repo)
	if err != nil {
		return "", err
	}
	return physicalDigest([]any{
		"wiki-source-map-v1", payload.TenantID, payload.KnowledgeBaseID, op.KnowledgeID, op.dbID, op.Attempt,
		metadata.RecoverySourceVersion, fingerprint, manual, types.ResolveLanguageName(ctx, op.Language),
		batch.ContentInstructions, batch.ExtractionInstructions, batch.ExtractionGranularity,
		agent.WikiSummaryPrompt, agent.WikiCandidateSlugPrompt,
		agent.WikiChunkCitationPrompt, agent.WikiKnowledgeExtractPrompt,
	}), nil
}

func (s *wikiIngestService) loadSourceMap(
	ctx context.Context,
	key string,
	op WikiPendingOp,
) (*docIngestResult, []SlugUpdate, bool, error) {
	if key == "" {
		return nil, nil, false, nil
	}
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return nil, nil, false, repository.ErrWikiCheckpointUnavailable
	}
	raw, found, err := repository.LoadWikiSourceMapCheckpoint(ctx, pages.repo, key)
	if err != nil || !found {
		return nil, nil, false, err
	}
	var saved wikiSavedSourceMap
	if json.Unmarshal(raw, &saved) != nil || saved.Result.KnowledgeID != op.KnowledgeID || len(saved.Updates) == 0 {
		return nil, nil, false, repository.ErrWikiCheckpointConflict
	}
	for _, update := range saved.Updates {
		if update.KnowledgeID != op.KnowledgeID || update.OperationID != op.dbID {
			return nil, nil, false, repository.ErrWikiCheckpointConflict
		}
	}
	saved.Result.WikiSpan = s.beginWikiSubspan(ctx, op.KnowledgeID, types.JSONMap{"reused_persisted_map_plan": true})
	physicalcall.NoteSourceRecoveryReuse(ctx, "map_plan")
	return &saved.Result, saved.Updates, true, nil
}

func (s *wikiIngestService) saveSourceMap(
	ctx context.Context,
	key string,
	result *docIngestResult,
	updates []SlugUpdate,
) error {
	if key == "" || result == nil {
		return nil
	}
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return repository.ErrWikiCheckpointUnavailable
	}
	raw, err := json.Marshal(wikiSavedSourceMap{Result: *result, Updates: updates})
	if err != nil {
		return err
	}
	return repository.SaveWikiSourceMapCheckpoint(ctx, pages.repo, key, raw)
}
