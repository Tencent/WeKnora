package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

func wikiPhysicalCallsEnabled() bool { return os.Getenv("KNOWHUB_WIKI_PHYSICAL_CALLS") == "1" }

func physicalDigest(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func physicalModelFingerprint(model *types.Model) string { return physicalDigest(model) }

func withWikiPhysicalOperation(ctx context.Context, purpose, kb string, stable, documents []string) context.Context {
	if !wikiPhysicalCallsEnabled() {
		return ctx
	}
	usage, ok := types.ModelUsageMetadataFromContext(ctx)
	if !ok {
		return ctx
	}
	metadata := physicalcall.Metadata{
		TenantID: usage.TenantID, LogicalOperationID: usage.EventKey,
		KnowledgeBaseID: kb, DocumentIDs: append([]string(nil), documents...),
	}
	metadata.TaskID, _ = asynq.GetTaskID(ctx)
	metadata.SourceRevision, metadata.SourceContentHash, _ = repository.WikiPhysicalSourceFingerprints(ctx, documents)
	if purpose == "page_modify" && len(stable) >= 2 {
		metadata.WikiPageSlug, metadata.WikiPageID = stable[0], stable[1]
	}
	return physicalcall.WithScope(ctx, nil, metadata)
}

func withWikiPhysicalPrompt(ctx context.Context, template string, data map[string]string) context.Context {
	metadata, ok := physicalcall.MetadataFromContext(ctx)
	if !ok {
		return ctx
	}
	metadata.PromptVersion = physicalDigest(template)
	if template == agent.WikiPageModifyUserPrompt {
		metadata.PromptVersion = physicalDigest([]string{agent.WikiPageModifySystemPrompt, template})
	}
	// Data includes source/page context and instructions, but only its canonical
	// hash crosses the ledger boundary. Raw content never enters ledger fields.
	metadata.ContextHash = physicalDigest(data)
	return physicalcall.WithScope(ctx, nil, metadata)
}
