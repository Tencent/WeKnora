package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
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

func physicalModelFingerprint(model *types.Model) string {
	if model == nil {
		return ""
	}
	return physicalModelFingerprintWithCredentials(model, model.Parameters.AppID, model.Parameters.AppSecret)
}

// Bind the effective protocol/catalog/endpoint as well as the database row.
// Deployment-level defaults can change without a model-row update. Credentials
// participate only in this one-way digest; they never become ledger metadata.
func physicalModelFingerprintWithCredentials(model *types.Model, appID, appSecret string) string {
	if model == nil {
		return ""
	}
	resolved, err := chat.Resolve(chat.ConfigFromModel(model, appID, appSecret))
	if err != nil || resolved == nil || resolved.Vendor == nil {
		return ""
	}
	endpoint, err := resolved.Endpoint(
		types.ModelTypeKnowledgeQA,
		modelruntime.Connection{
			ModelID:     model.ID,
			Credentials: api.Credentials{APIKey: model.Parameters.APIKey, AppID: appID, AppSecret: appSecret},
			Headers:     model.Parameters.CustomHeaders,
			Extra:       model.Parameters.ExtraConfig,
		},
	)
	if err != nil {
		return ""
	}
	effectiveKey := model.Parameters.APIKey
	if effectiveKey == "" {
		effectiveKey = resolved.Vendor.DefaultAPIKey
	}
	return physicalDigest([]any{
		"wiki-effective-model-v2", model, appID, appSecret, effectiveKey,
		resolved.Vendor.ID, resolved.Vendor.AuthStyleFor(resolved.API), resolved.Spec, resolved.API,
		resolved.RemoteModel, resolved.ThinkingLevels, resolved.OpenAICompletions, resolved.OpenAIResponses,
		resolved.AnthropicMessages, resolved.GoogleGenerativeAI,
		endpoint.BaseURL, endpoint.URL, endpoint.Query, endpoint.Model, endpoint.Headers,
	})
}

func withWikiPhysicalOperation(
	ctx context.Context,
	purpose, kb string,
	stable, documents []string,
) context.Context {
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
	physicalcall.ApplySourceRecovery(ctx, &metadata)
	metadata.TaskID, _ = asynq.GetTaskID(ctx)
	metadata.SourceRevision, metadata.SourceContentHash, _ = repository.WikiPhysicalSourceFingerprints(
		ctx,
		documents,
	)
	if revision, content, ok := repository.WikiPhysicalSourceFingerprints(ctx, nil); ok {
		metadata.SourceSetFingerprint = physicalDigest([]string{revision, content})
	}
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
