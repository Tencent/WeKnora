package chatpipeline

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProgressLocaleRepro5264(t *testing.T) {
	t.Setenv("WEKNORA_LANGUAGE", "en-US")

	type expectedMessages struct {
		queryUnderstood string
		found           string
		candidatesOnly  string
		nothingFound    string
	}

	simplifiedChinese := expectedMessages{
		"已完成问题理解",
		"检索到 3 条相关内容",
		"命中 3 条候选，相关性不足，未用于回答",
		"未检索到相关内容",
	}
	english := expectedMessages{
		"Query understood",
		"Found 3 result(s)",
		"Matched 3 candidate(s), none relevant enough to use",
		"No matching content found",
	}
	tests := []struct {
		name   string
		locale string
		want   expectedMessages
	}{
		{name: "Simplified Chinese", locale: "zh-CN", want: simplifiedChinese},
		{name: "English", locale: "en-US", want: english},
		{name: "Traditional Chinese", locale: "zh-TW", want: expectedMessages{
			"已完成問題理解",
			"檢索到 3 條相關內容",
			"命中 3 條候選，相關性不足，未用於回答",
			"未檢索到相關內容",
		}},
		{name: "Japanese", locale: "ja-JP", want: expectedMessages{
			"クエリを理解しました",
			"3件の結果が見つかりました",
			"3件の候補が見つかりましたが、関連性が不十分なため回答には使用しませんでした",
			"一致するコンテンツが見つかりません",
		}},
		{name: "Korean", locale: "ko-KR", want: expectedMessages{
			"질문 이해 완료",
			"관련 결과 3개를 찾았습니다",
			"후보 3개를 찾았지만 관련성이 부족해 답변에 사용하지 않았습니다",
			"일치하는 내용을 찾을 수 없습니다",
		}},
		{name: "Russian", locale: "ru-RU", want: expectedMessages{
			"Запрос понят",
			"Найдено результатов: 3",
			"Найдено кандидатов: 3, ни один не подошёл по релевантности",
			"Совпадения не найдены",
		}},
		{name: "Deployment default", want: english},
		{name: "Unsupported locale", locale: "fr-FR", want: simplifiedChinese},
	}

	results := []*types.SearchResult{{ID: "r1"}, {ID: "r2"}, {ID: "r3"}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.locale != "" {
				ctx = context.WithValue(ctx, types.LanguageContextKey, tt.locale)
			}

			t.Run("query_understand", func(t *testing.T) {
				bus := &recordingEventBus{}
				cm := &types.ChatManage{
					PipelineRequest: types.PipelineRequest{SessionID: "sess-1", EnableRewrite: true},
					PipelineContext: types.PipelineContext{EventBus: bus},
				}

				start := time.Now()
				progress := BeginQueryUnderstandProgress(ctx, cm)
				require.NotNil(t, progress)
				EndQueryUnderstandProgress(ctx, cm, progress, start, nil)

				result := recordedProgressResult(t, bus)
				assert.Equal(t, "query_understand", result.ToolName)
				assert.Equal(t, tt.want.queryUnderstood, result.Output)
			})

			scenarios := []struct {
				name           string
				state          types.PipelineState
				stageErr       *PluginError
				wantOutput     string
				wantCount      int
				wantCandidates int
			}{
				{
					name: "results found", state: types.PipelineState{MergeResult: results},
					wantOutput: tt.want.found, wantCount: 3,
				},
				{
					name: "candidates filtered out", state: types.PipelineState{SearchResult: results},
					stageErr: ErrSearchNothing, wantOutput: tt.want.candidatesOnly, wantCandidates: 3,
				},
				{
					name: "no results", stageErr: ErrSearchNothing, wantOutput: tt.want.nothingFound,
				},
			}
			for _, scenario := range scenarios {
				t.Run(scenario.name, func(t *testing.T) {
					bus := &recordingEventBus{}
					cm := &types.ChatManage{
						PipelineRequest: types.PipelineRequest{SessionID: "sess-1"},
						PipelineContext: types.PipelineContext{EventBus: bus},
						PipelineState:   scenario.state,
					}

					start := time.Now()
					progress := BeginRetrievalProgress(ctx, cm)
					require.NotNil(t, progress)
					EndRetrievalProgress(ctx, cm, progress, start, scenario.stageErr)

					result := recordedProgressResult(t, bus)
					assert.Equal(t, "knowledge_search", result.ToolName)
					assert.Equal(t, scenario.wantOutput, result.Output)
					assert.Equal(t, scenario.wantCount, result.Data["count"])
					assert.Equal(t, scenario.wantCount, result.Data["doc_count"])
					assert.Equal(t, 0, result.Data["web_count"])
					assert.Equal(t, scenario.wantCandidates, result.Data["candidate_count"])
				})
			}
		})
	}
}

func recordedProgressResult(t *testing.T, bus *recordingEventBus) event.AgentToolResultData {
	t.Helper()
	require.Len(t, bus.events, 2)
	require.Equal(t, types.EventType(event.EventAgentToolResult), bus.events[1].Type)
	result, ok := bus.events[1].Data.(event.AgentToolResultData)
	require.True(t, ok)
	require.True(t, result.Success)
	return result
}
