package chatpipeline

import (
	"context"
	"errors"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/types"
)

type modelDocumentChecker interface {
	Check(context.Context, string, string) (bool, error)
}

var errModelDocumentAccess = errors.New("knowledge document access changed or could not be verified")

// NewEventManagerWithDocumentACL wires the same document checker as native
// content routes into model submission and SSE reference publication.
func NewEventManagerWithDocumentACL(documentACL *documentaclnative.ContentAccess) *EventManager {
	manager := NewEventManager()
	manager.documentACL = documentACL
	return manager
}

// CheckModelDocuments rechecks access to every document source before model submission.
func (e *EventManager) CheckModelDocuments(ctx context.Context, results []*types.SearchResult) error {
	return checkModelDocuments(ctx, results, e.documentACL)
}

// CheckAnswerDocuments rechecks the document inputs used by the current answer.
func (e *EventManager) CheckAnswerDocuments(ctx context.Context, chatManage *types.ChatManage) error {
	return checkAnswerDocuments(ctx, chatManage, e.documentACL)
}

func checkModelDocuments(ctx context.Context, results []*types.SearchResult, checker modelDocumentChecker) error {
	return visitModelDocuments(results, func(source types.ToolDocumentSource) error {
		if checker == nil {
			return errModelDocumentAccess
		}
		allowed, err := checker.Check(ctx, source.KnowledgeBaseID, source.KnowledgeID)
		if err != nil || !allowed {
			return errModelDocumentAccess
		}
		return nil
	})
}

func visitModelDocuments(results []*types.SearchResult, visit func(types.ToolDocumentSource) error) error {
	if len(results) == 0 {
		return nil
	}
	checked := make(map[types.ToolDocumentSource]struct{})
	visited := make(map[*types.SearchResult]struct{})
	pending := append([]*types.SearchResult(nil), results...)
	for len(pending) != 0 {
		result := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if result == nil {
			continue
		}
		if _, seen := visited[result]; seen {
			continue
		}
		visited[result] = struct{}{}
		pending = append(pending, result.CitationSources...)
		if result.KnowledgeBaseID == "" && result.MatchType == types.MatchTypeWebSearch &&
			result.ChunkType == string(types.ChunkTypeWebSearch) {
			continue
		}
		source := types.ToolDocumentSource{KnowledgeBaseID: result.KnowledgeBaseID, KnowledgeID: result.KnowledgeID}
		if source.KnowledgeBaseID == "" || source.KnowledgeID == "" {
			return errModelDocumentAccess
		}
		if _, seen := checked[source]; seen {
			continue
		}
		if err := visit(source); err != nil {
			return err
		}
		checked[source] = struct{}{}
	}
	return nil
}

// answerDocumentProvenance certifies the document set for a direct answer.
// Inputs whose own provenance is not known leave the answer unverified.
func answerDocumentProvenance(chatManage *types.ChatManage) *types.MessageDocumentProvenance {
	if chatManage.QuotedContext != "" ||
		len(chatManage.Attachments) != 0 || len(chatManage.Images) != 0 || chatManage.ImageDescription != "" ||
		chatManage.DataAnalysisEnabled || chatManage.DataAnalysisFailure != nil || chatManage.GraphResult != nil {
		return nil
	}
	proof := &types.MessageDocumentProvenance{
		Version: types.MessageDocumentSourceVersion,
		Sources: []types.ToolDocumentSource{},
	}
	collected := make(map[types.ToolDocumentSource]bool)
	record := func(source types.ToolDocumentSource) error {
		if source.KnowledgeBaseID == "" || source.KnowledgeID == "" {
			return errModelDocumentAccess
		}
		if !collected[source] {
			collected[source] = true
			proof.Sources = append(proof.Sources, source)
		}
		return nil
	}
	for _, source := range chatManage.MemoryDocumentSources {
		if err := record(source); err != nil {
			return nil
		}
	}
	for _, turn := range chatManage.History {
		prior := turn.DocumentProvenance
		if turn.HasUnverifiedInput || prior == nil || prior.Version != types.MessageDocumentSourceVersion ||
			prior.Sources == nil {
			return nil
		}
		for _, source := range prior.Sources {
			if err := record(source); err != nil {
				return nil
			}
		}
	}
	if err := visitModelDocuments(chatManage.MergeResult, record); err != nil {
		return nil
	}
	return proof
}

// HistorySourcesRequired reports whether history turns need a verified document source set.
func (e *EventManager) HistorySourcesRequired() bool {
	return e == nil || documentaclnative.HistorySourcesRequired(e.documentACL)
}

// HistoryDocumentsAllowed applies the same authorization as current retrieval
// to a source set saved with an earlier answer.
func (e *EventManager) HistoryDocumentsAllowed(ctx context.Context, proof *types.MessageDocumentProvenance) bool {
	return e != nil && documentaclnative.HistoryDocumentsAllowed(ctx, proof, e.documentACL)
}

func historyTurnAllowed(ctx context.Context, turn *types.History, checker modelDocumentChecker) bool {
	return turn != nil && (!documentaclnative.HistorySourcesRequired(checker) ||
		(!turn.HasUnverifiedInput && documentaclnative.HistoryDocumentsAllowed(ctx, turn.DocumentProvenance, checker)))
}

func filterAuthorizedHistory(
	ctx context.Context,
	history []*types.History,
	checker modelDocumentChecker,
) []*types.History {
	filtered := make([]*types.History, 0, len(history))
	for _, turn := range history {
		if historyTurnAllowed(ctx, turn, checker) {
			filtered = append(filtered, turn)
		}
	}
	return filtered
}

// CheckInputDocuments is used by model paths outside the main event chain.
func (e *EventManager) CheckInputDocuments(ctx context.Context, chatManage *types.ChatManage) error {
	var checker modelDocumentChecker
	if e != nil {
		checker = e.documentACL
	}
	return checkInputDocuments(ctx, chatManage, checker)
}

func checkInputDocuments(ctx context.Context, chatManage *types.ChatManage, checker modelDocumentChecker) error {
	if !documentaclnative.DocumentSourcesAllowed(ctx, chatManage.MemoryDocumentSources, checker) {
		return errModelDocumentAccess
	}
	return checkHistoryDocuments(ctx, chatManage.History, checker)
}

func checkHistoryDocuments(ctx context.Context, history []*types.History, checker modelDocumentChecker) error {
	for _, turn := range history {
		if !historyTurnAllowed(ctx, turn, checker) {
			return errModelDocumentAccess
		}
	}
	return nil
}

func checkAnswerDocuments(ctx context.Context, chatManage *types.ChatManage, checker modelDocumentChecker) error {
	if err := checkInputDocuments(ctx, chatManage, checker); err != nil {
		return err
	}
	if failure := chatManage.DataAnalysisFailure; failure != nil &&
		!documentaclnative.DocumentSourcesAllowed(ctx, []types.ToolDocumentSource{failure.DocumentSource}, checker) {
		return errModelDocumentAccess
	}
	return checkModelDocuments(ctx, chatManage.MergeResult, checker)
}

// hasDocumentBackedHistory treats unknown sources as potentially document-backed.
func hasDocumentBackedHistory(history []*types.History) bool {
	for _, turn := range history {
		if turn == nil || turn.DocumentProvenance == nil ||
			turn.DocumentProvenance.Version != types.MessageDocumentSourceVersion ||
			turn.DocumentProvenance.Sources == nil || len(turn.DocumentProvenance.Sources) > 0 {
			return true
		}
	}
	return false
}
