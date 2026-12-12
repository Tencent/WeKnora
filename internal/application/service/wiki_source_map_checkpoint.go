package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
)

func noteWikiSourceMapFailure(ctx context.Context, stage string, err error) {
	reason := "map_preparation_failed"
	switch {
	case errors.Is(err, repository.ErrWikiCheckpointUnavailable):
		reason = "checkpoint_unavailable"
	case errors.Is(err, repository.ErrWikiCheckpointConflict):
		reason = "checkpoint_conflict"
	case errors.Is(err, repository.ErrWikiMCPInputsChanged):
		reason = "source_inputs_changed"
	case errors.Is(err, repository.ErrWikiMCPUnverified):
		reason = "unverified_inputs"
	case errors.Is(err, physicalcall.ErrRecoveryBudgetExhausted):
		reason = "budget_exhausted"
	case errors.Is(err, physicalcall.ErrOutcomeUnknown):
		reason = "model_result_unresolved"
	case errors.Is(err, context.Canceled):
		reason = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "deadline_exceeded"
	default:
		var sqlError interface{ SQLState() string }
		if errors.As(err, &sqlError) {
			code := sqlError.SQLState()
			valid := len(code) == 5
			for _, c := range code {
				valid = valid && (c >= '0' && c <= '9' || c >= 'A' && c <= 'Z')
			}
			if valid {
				reason = "sqlstate_" + code
			}
		}
	}
	physicalcall.NoteSourceRecoveryFailure(ctx, stage, reason, err)
}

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
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		if payload.RecoveryPlanID == "" {
			return "", nil
		}
		noteWikiSourceMapFailure(ctx, "map_repository", repository.ErrWikiCheckpointUnavailable)
		return "", repository.ErrWikiCheckpointUnavailable
	}
	fingerprint, ok := resolvedWikiCheckpointModel(model)
	if !ok {
		if payload.RecoveryPlanID == "" {
			return "", nil
		}
		noteWikiSourceMapFailure(ctx, "map_model_identity", repository.ErrWikiCheckpointUnavailable)
		return "", repository.ErrWikiCheckpointUnavailable
	}
	namespace, sourceVersion := "wiki-source-map-v1", ""
	if payload.RecoveryPlanID != "" {
		var metadata physicalcall.Metadata
		physicalcall.ApplySourceRecovery(ctx, &metadata)
		if metadata.RecoveryPlanID != payload.RecoveryPlanID || metadata.RecoveryKnowledgeID != op.KnowledgeID ||
			len(metadata.RecoverySourceVersion) != 64 {
			noteWikiSourceMapFailure(ctx, "map_plan_identity", repository.ErrWikiMCPInputsChanged)
			return "", repository.ErrWikiMCPInputsChanged
		}
		sourceVersion = metadata.RecoverySourceVersion
	} else {
		// A deadline/worker handoff need not increment fail_count. Bind the
		// complete Map plan to the same original operation and verified source
		// content, then restore its actual transitive receipt on every use.
		if op.dbID <= 0 || !repository.WikiSourceMapStorageAvailable(pages.repo) {
			return "", nil
		}
		tenant, kb, _, proved := repository.WikiModelCheckpointScope(ctx)
		if !proved {
			return "", nil
		}
		if tenant != payload.TenantID || kb != payload.KnowledgeBaseID {
			return "", repository.ErrWikiMCPInputsChanged
		}
		_, content, valid := repository.WikiPhysicalSourceFingerprints(ctx, []string{op.KnowledgeID})
		if !valid {
			return "", repository.ErrWikiMCPInputsChanged
		}
		namespace, sourceVersion = "wiki-ordinary-source-map-v1", content
	}
	manual, err := repository.WikiSourceManualIntent(ctx, pages.repo)
	if err != nil {
		noteWikiSourceMapFailure(ctx, "map_manual_intent", err)
		return "", err
	}
	return physicalDigest([]any{
		namespace, payload.TenantID, payload.KnowledgeBaseID, op.KnowledgeID, op.dbID, op.Attempt,
		sourceVersion, fingerprint, manual, types.ResolveLanguageName(ctx, op.Language),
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
