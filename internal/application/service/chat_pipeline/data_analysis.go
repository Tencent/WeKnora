package chatpipeline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
)

type PluginDataAnalysis struct {
	documentACL          modelDocumentChecker
	modelService         interfaces.ModelService
	knowledgeBaseService interfaces.KnowledgeBaseService
	knowledgeService     interfaces.KnowledgeService
	fileService          interfaces.FileService
	chunkRepo            interfaces.ChunkRepository
	tenantService        interfaces.TenantService
	db                   *sql.DB
	storageResolver      interfaces.StorageBackendResolver
}

func NewPluginDataAnalysis(
	eventManager *EventManager,
	modelService interfaces.ModelService,
	knowledgeBaseService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	fileService interfaces.FileService,
	chunkRepo interfaces.ChunkRepository,
	tenantService interfaces.TenantService,
	db *sql.DB,
	storageResolver interfaces.StorageBackendResolver,
) *PluginDataAnalysis {
	p := &PluginDataAnalysis{
		documentACL:          eventManager.documentACL,
		modelService:         modelService,
		knowledgeBaseService: knowledgeBaseService,
		knowledgeService:     knowledgeService,
		fileService:          fileService,
		chunkRepo:            chunkRepo,
		tenantService:        tenantService,
		db:                   db,
		storageResolver:      storageResolver,
	}
	eventManager.Register(p)
	return p
}

func (p *PluginDataAnalysis) ActivationEvents() []types.EventType {
	return []types.EventType{types.DATA_ANALYSIS}
}

func (p *PluginDataAnalysis) OnEvent(
	ctx context.Context,
	eventType types.EventType,
	chatManage *types.ChatManage,
	next func() *PluginError,
) *PluginError {
	if !chatManage.NeedsRetrieval() {
		return next()
	}
	// 1. Check if there are any CSV/Excel files in MergeResult
	var dataFiles []*types.SearchResult
	for _, result := range chatManage.MergeResult {
		if isDataFile(result.KnowledgeFilename) {
			dataFiles = append(dataFiles, result)
		}
	}

	// Filter out table column and table summary chunks from MergeResult
	chatManage.MergeResult = filterOutTableChunks(chatManage.MergeResult)

	if len(dataFiles) == 0 {
		return next()
	}

	// 2. Ask LLM if data analysis is needed
	// We only process the first data file for now to avoid complexity
	targetFile := dataFiles[0]
	source := types.ToolDocumentSource{
		KnowledgeID: targetFile.KnowledgeID, KnowledgeBaseID: targetFile.KnowledgeBaseID,
	}
	checkAccess := func() error { return checkModelDocuments(ctx, []*types.SearchResult{targetFile}, p.documentACL) }
	if err := checkAccess(); err != nil {
		return ErrModelCall.WithError(err)
	}

	// Get Knowledge details to get file path
	knowledge, err := p.knowledgeService.GetKnowledgeByID(ctx, targetFile.KnowledgeID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get knowledge %s: %v", targetFile.KnowledgeID, err)
		return next()
	}

	if knowledge == nil || knowledge.ID != source.KnowledgeID || knowledge.KnowledgeBaseID != source.KnowledgeBaseID {
		return ErrModelCall.WithError(errModelDocumentAccess)
	}

	// Initialize DataAnalysisTool
	tool := tools.NewDataAnalysisTool(
		p.knowledgeBaseService, p.knowledgeService, p.tenantService,
		p.fileService, p.db, chatManage.SessionID, p.storageResolver,
	)
	defer tool.Cleanup(ctx)

	// Load data into DuckDB
	schema, err := tool.LoadFromKnowledge(ctx, knowledge)
	if err != nil {
		if accessErr := checkAccess(); accessErr != nil {
			return ErrModelCall.WithError(accessErr)
		}
		logger.Errorf(ctx, "Failed to get data schema: %v", err)
		chatManage.DataAnalysisFailure = &types.DataAnalysisFailure{
			FileName:       knowledge.FileName,
			DocumentSource: source,
			Reason:         "failed to load tabular file for SQL analysis",
		}
		return next()
	}

	chatModel, err := p.modelService.GetChatModel(chatManage.ChatModelContext(ctx), chatManage.ChatModelID)
	if err != nil {
		return ErrGetChatModel.WithError(err)
	}

	toolResult, err := runDataAnalysis(ctx, chatModel, tool, knowledge.ID, chatManage.Query, schema, checkAccess)
	if errors.Is(err, errModelDocumentAccess) {
		return ErrModelCall.WithError(err)
	}
	if err != nil {
		// The analysis is optional for the answer, so the pipeline continues,
		// but a failed plan is a real signal (bad SQL contract, model drift,
		// broken data file) and must not disappear into a debug log. Record the
		// failure for the answer prompt so the model does not silently fall back
		// to hand-calculating aggregates from partial text excerpts (#5627).
		pipelineWarn(ctx, "DataAnalysis", "analysis_failed", map[string]interface{}{
			"knowledge_id": knowledge.ID,
			"error":        err.Error(),
		})
		chatManage.DataAnalysisFailure = &types.DataAnalysisFailure{
			FileName:       knowledge.FileName,
			DocumentSource: source,
			Reason:         "SQL query planning or execution failed",
		}
		return next()
	}
	if toolResult == nil {
		pipelineInfo(ctx, "DataAnalysis", "not_needed", map[string]interface{}{
			"knowledge_id": knowledge.ID,
		})
		return next()
	}

	// 5. Store result
	// Create a new SearchResult for the analysis output
	analysisResult := &types.SearchResult{
		ID:                      "analysis_" + knowledge.ID,
		Content:                 toolResult.Output,
		Score:                   1.0,
		MatchType:               types.MatchTypeDataAnalysis,
		KnowledgeID:             knowledge.ID,
		KnowledgeBaseID:         knowledge.KnowledgeBaseID,
		KnowledgeTitle:          knowledge.Title,
		KnowledgeFilename:       knowledge.FileName,
		KnowledgeDescription:    knowledge.Description,
		KnowledgeCustomMetadata: knowledge.CustomMetadataText(),
	}

	chatManage.MergeResult = append(chatManage.MergeResult, analysisResult)

	return next()
}

// dataAnalysisPlan is the structured decision the planning model returns. The
// document is chosen by the pipeline, never by the model, so the plan carries
// only whether analysis is needed and the SQL to run against the fixed
// tools.DataAnalysisTableName table.
type dataAnalysisPlan struct {
	NeedsAnalysis bool   `json:"needs_analysis" jsonschema:"true when answering the question requires statistics, aggregation or filtering over the table"` //nolint:lll // jsonschema tag
	SQL           string `json:"sql" jsonschema:"DuckDB SELECT over the table named dataset when needs_analysis is true; empty otherwise"`                  //nolint:lll // jsonschema tag
}

// dataAnalysisExecutor is the slice of DataAnalysisTool the planner needs.
type dataAnalysisExecutor interface {
	Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error)
}

const dataAnalysisPlanPromptTemplate = `User Question: %s

The user's question may be answerable from a single CSV/Excel document that is loaded into DuckDB.
Its rows are exposed as the table %q. This is the only table; never reference any other table name.

Table Schema:
%s

Determine if the user's question requires data analysis (e.g., statistics, aggregation, filtering) on this table.
If YES, set needs_analysis to true and write one read-only DuckDB SELECT against the table %q
in the sql field. If NO, set needs_analysis to false and leave the sql field empty.

Return your response in the specified JSON format.`

const dataAnalysisRepairPromptTemplate = `The SQL you generated was rejected:

SQL: %s
Error: %s

Fix the query. The table is named %q and column names must match the schema exactly
(quote identifiers with double quotes). Return the corrected plan in the same JSON format;
set needs_analysis to false if the question cannot be answered from this table.`

// runDataAnalysis asks the model for a plan, runs it, and gives the model one
// chance to repair a rejected query. It returns (nil, nil) when the model
// decides no analysis is needed, and an error when the analysis was attempted
// and could not be completed, so callers can distinguish "not needed" from
// "failed" instead of treating both as silence.
func runDataAnalysis(
	ctx context.Context,
	chatModel chat.Chat,
	executor dataAnalysisExecutor,
	knowledgeID string,
	query string,
	schema *tools.TableSchema,
	checkAccess func() error,
) (*types.ToolResult, error) {
	formatSchema := utils.GenerateSchema[dataAnalysisPlan]()
	modelCtx := types.WithLLMCallMetadata(ctx, "data_analysis_plan", "")
	messages := []chat.Message{{
		Role: "user",
		Content: fmt.Sprintf(dataAnalysisPlanPromptTemplate,
			query, tools.DataAnalysisTableName, schema.Description(), tools.DataAnalysisTableName),
	}}
	opts := &chat.ChatOptions{Temperature: 0.1, Format: formatSchema}

	const maxAttempts = 2
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := checkAccess(); err != nil {
			return nil, err
		}
		response, err := chatModel.Chat(modelCtx, messages, opts)
		if accessErr := checkAccess(); accessErr != nil {
			return nil, accessErr
		}
		if err != nil {
			return nil, fmt.Errorf("plan generation failed: %w", err)
		}
		plan, err := parseDataAnalysisPlan(response.Content)
		if err != nil {
			return nil, fmt.Errorf("plan is not valid JSON: %w", err)
		}
		if !plan.NeedsAnalysis || strings.TrimSpace(plan.SQL) == "" {
			return nil, nil
		}

		args, err := json.Marshal(tools.DataAnalysisInput{KnowledgeID: knowledgeID, SQL: plan.SQL})
		if err != nil {
			return nil, fmt.Errorf("failed to encode tool arguments: %w", err)
		}
		result, execErr := executor.Execute(ctx, args)
		if accessErr := checkAccess(); accessErr != nil {
			return nil, accessErr
		}
		if execErr == nil && result != nil && result.Success {
			return result, nil
		}
		errText := ""
		switch {
		case result != nil && result.Error != "":
			errText = result.Error
		case execErr != nil:
			errText = execErr.Error()
		default:
			errText = "tool returned no result"
		}
		lastErr = fmt.Errorf("attempt %d: sql=%q: %s", attempt, plan.SQL, errText)
		logger.Warnf(ctx, "[DataAnalysis] %v", lastErr)
		messages = append(messages,
			chat.Message{Role: "assistant", Content: response.Content},
			chat.Message{Role: "user", Content: fmt.Sprintf(
				dataAnalysisRepairPromptTemplate, plan.SQL, errText, tools.DataAnalysisTableName,
			)},
		)
	}
	return nil, lastErr
}

// parseDataAnalysisPlan decodes the model's structured answer, tolerating a
// Markdown code fence or surrounding prose around the JSON object.
func parseDataAnalysisPlan(content string) (*dataAnalysisPlan, error) {
	// A plan always carries needs_analysis. Scan every balanced object and take
	// the first one with that field, so a prose aside ("[table 1]") or a JSON
	// example in the preamble is not mistaken for the answer.
	rest := content
	for {
		index := strings.IndexByte(rest, '{')
		if index < 0 {
			break
		}
		if candidate := common.ExtractBalancedJSON(rest[index:]); candidate != "" {
			var envelope map[string]json.RawMessage
			if json.Unmarshal([]byte(candidate), &envelope) == nil {
				if _, ok := envelope["needs_analysis"]; ok {
					var plan dataAnalysisPlan
					if err := json.Unmarshal([]byte(candidate), &plan); err == nil {
						return &plan, nil
					}
				}
			}
		}
		rest = rest[index+1:]
	}

	// No plan-shaped object: keep the shared parser's answer for an empty
	// object (an explicit "no analysis") and report failure otherwise.
	var plan dataAnalysisPlan
	if err := common.ParseLLMJsonResponse(content, &plan); err == nil {
		return &plan, nil
	}
	return nil, fmt.Errorf("data analysis plan did not contain a JSON object")
}

func isDataFile(filename string) bool {
	lower := strings.ToLower(filename)
	return strings.HasSuffix(lower, ".csv") || strings.HasSuffix(lower, ".xlsx") || strings.HasSuffix(lower, ".xls")
}

// filterOutTableChunks filters out table column and table summary chunks from search results
func filterOutTableChunks(results []*types.SearchResult) []*types.SearchResult {
	filtered := make([]*types.SearchResult, 0, len(results))
	filterList := []string{string(types.ChunkTypeTableColumn), string(types.ChunkTypeTableSummary)}
	for _, result := range results {
		if slices.Contains(filterList, result.ChunkType) {
			continue
		}
		filtered = append(filtered, result)
	}
	return filtered
}
