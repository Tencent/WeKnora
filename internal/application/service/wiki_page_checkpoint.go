package service

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
)

type (
	wikiCheckpointPageKey struct{}
	wikiCheckpointPage    struct {
		id, slug, etag, editSource string
		version                    int
		eligible                   bool
	}
)

func wikiPageRecoveryEnabled() bool {
	return os.Getenv("KNOWHUB_WIKI_PAGE_RECOVERY") == "1" && wikiPhysicalCallsEnabled()
}

func withWikiCheckpointPage(
	ctx context.Context,
	page *types.WikiPage,
	exists bool,
	updates []SlugUpdate,
) context.Context {
	if !wikiPageRecoveryEnabled() {
		return ctx
	}
	input := wikiCheckpointPage{
		id:         page.ID,
		slug:       page.Slug,
		etag:       page.BodyDependencyETag(),
		editSource: page.LastEditSource,
		version:    page.Version,
		eligible:   true,
	}
	if !exists {
		input.id = ""
		input.version = 0
		input.etag = physicalDigest([]any{"absent", page.TenantID, page.KnowledgeBaseID, page.Slug})
	}
	for _, update := range updates {
		if update.Type == "retract" || update.Type == "retractStale" {
			input.eligible = false
		}
	}
	ctx = repository.WithWikiRecoverySession(ctx)
	return context.WithValue(ctx, wikiCheckpointPageKey{}, input)
}

func resolvedWikiCheckpointModel(model chat.Chat) (string, bool) {
	switch m := model.(type) {
	case *legacyGuardedChat:
		return resolvedWikiCheckpointModel(m.inner)
	case *usageRecordingChat:
		return m.modelFingerprint, len(m.modelFingerprint) == 64
	default:
		return "", false
	}
}

// A cache hit must pass the original model-input checks and sanitization too.
// The final page write still performs its own complete live authorization fence.
func checkedWikiCheckpointMessages(
	ctx context.Context,
	model chat.Chat,
	messages []chat.Message,
	opts *chat.ChatOptions,
) ([]chat.Message, error) {
	if guarded, ok := model.(*legacyGuardedChat); ok {
		if err := guarded.checkInputs(ctx, messages, opts); err != nil {
			return nil, err
		}
		clean, err := sanitizeWikiGenerationMessages(ctx, messages)
		if err != nil {
			return nil, err
		}
		if exact, err := checkExactPersonalMessages(ctx, guarded.tenant, clean, opts); exact && err != nil {
			return nil, err
		}
		return clean, nil
	}
	if _, ok := model.(*usageRecordingChat); !ok {
		return nil, repository.ErrWikiCheckpointUnavailable
	}
	return messages, nil
}

func (s *wikiIngestService) beginWikiPageCheckpoint(
	ctx context.Context,
	model chat.Chat,
	template string,
	data map[string]string,
	messages []chat.Message,
	opts *chat.ChatOptions,
) (*repository.WikiCheckpointHandle, *repository.WikiCheckpointResult, error) {
	if !wikiPageRecoveryEnabled() ||
		(template != agent.WikiPageModifyUserPrompt && template != wikiDerivedRefreshPrompt) {
		return nil, nil, nil
	}
	page, ok := ctx.Value(wikiCheckpointPageKey{}).(wikiCheckpointPage)
	if !ok || !page.eligible {
		return nil, nil, nil
	}
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return nil, nil, repository.ErrWikiCheckpointUnavailable
	}
	metadata, ok := physicalcall.MetadataFromContext(ctx)
	if !ok || metadata.WikiPageSlug != page.slug {
		return nil, nil, repository.ErrWikiCheckpointConflict
	}
	fingerprint, ok := resolvedWikiCheckpointModel(model)
	if !ok {
		return nil, nil, repository.ErrWikiCheckpointUnavailable
	}
	fresh, err := s.modelService.GetModelByID(ctx, model.GetModelID())
	if err != nil || fresh == nil || fresh.DeletedAt.Valid {
		return nil, nil, repository.ErrWikiMCPInputsChanged
	}
	freshFingerprint := physicalModelFingerprint(fresh)
	if service, ok := s.modelService.(*modelService); ok {
		appID, appSecret := service.resolveWeKnoraCloudCredentials(ctx, &fresh.Parameters)
		freshFingerprint = physicalModelFingerprintWithCredentials(fresh, appID, appSecret)
	}
	if freshFingerprint != fingerprint {
		return nil, nil, repository.ErrWikiMCPInputsChanged
	}
	clean, err := checkedWikiCheckpointMessages(ctx, model, messages, opts)
	if err != nil {
		return nil, nil, err
	}
	contextData := make(map[string]string, len(data))
	for key, value := range data {
		switch key {
		case "ExistingContent", "PageTitle", "PageType", "PageAliases", "AvailableSlugs":
			// Completion acknowledgement binds the full committed page etag
			// instead. These fields may be produced by this very contribution
			// or its guarded postprocessing; feeding them back into its identity
			// would regenerate already applied work. This key NEVER restores
			// cached text: that path still binds the complete context, request
			// and original page snapshot below in WikiCheckpointInput.
		default:
			contextData[key] = value
		}
	}
	input := repository.WikiCheckpointInput{
		TenantID: metadata.TenantID, KnowledgeBaseID: metadata.KnowledgeBaseID, DocumentIDs: metadata.DocumentIDs,
		SourceRevision: metadata.SourceRevision, SourceContentHash: metadata.SourceContentHash,
		SourceSetFingerprint: metadata.SourceSetFingerprint,
		PageSlug:             page.slug, PageID: page.id, PageRevision: page.version,
		PageETag: page.etag, PageEditSource: page.editSource,
		ModelID: model.GetModelID(), ModelConfigFingerprint: fingerprint, PromptVersion: metadata.PromptVersion,
		ContextHash: metadata.ContextHash, RequestHash: physicalDigest([]any{clean, opts}),
	}
	input.ApplicationKey = repository.WikiCheckpointApplicationKey(input, contextData)
	completed, err := repository.WikiCheckpointAlreadyPersisted(ctx, pages.repo, input)
	if err != nil {
		return nil, nil, err
	}
	if completed {
		physicalcall.NoteSourceRecoveryReuse(ctx, "committed")
		return nil, nil, repository.ErrWikiCheckpointAlreadyPersisted
	}
	completed, err = repository.WikiCheckpointAcknowledgeCurrent(ctx, pages.repo, input, contextData)
	if err != nil {
		return nil, nil, err
	}
	if completed {
		physicalcall.NoteSourceRecoveryReuse(ctx, "committed")
		return nil, nil, repository.ErrWikiCheckpointAlreadyPersisted
	}
	return repository.BeginWikiCheckpoint(ctx, pages.repo, input)
}

func (s *wikiIngestService) saveWikiPageCheckpoint(
	ctx context.Context,
	handle *repository.WikiCheckpointHandle,
	result wikiTemplateResult,
) error {
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return repository.ErrWikiCheckpointUnavailable
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		err = repository.SaveWikiCheckpointResult(
			bounded, pages.repo, handle,
			repository.WikiCheckpointResult{Content: result.Content, FinishReason: result.FinishReason},
		)
		if err == nil || !errors.Is(err, repository.ErrWikiCheckpointUnavailable) {
			return err
		}
		select {
		case <-bounded.Done():
			return errors.Join(err, bounded.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	return err
}

func (s *wikiIngestService) failWikiPageCheckpoint(
	ctx context.Context,
	handle *repository.WikiCheckpointHandle,
	cause error,
) error {
	pages, ok := s.wikiService.(*wikiPageService)
	if !ok {
		return repository.ErrWikiCheckpointUnavailable
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return repository.FailWikiCheckpoint(bounded, pages.repo, handle, cause)
}

func wikiCheckpointAlreadyPersisted(err error) bool {
	return errors.Is(err, repository.ErrWikiCheckpointAlreadyPersisted)
}
