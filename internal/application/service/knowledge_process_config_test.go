package service

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func processConfigBoolPtr(v bool) *bool {
	return &v
}

func testKBWithGraphEnabled(enabled bool) *types.KnowledgeBase {
	return &types.KnowledgeBase{
		IndexingStrategy: types.IndexingStrategy{GraphEnabled: enabled},
		ExtractConfig:    &types.ExtractConfig{Enabled: enabled},
	}
}

func TestResolveProcessConfig_OverridesChunkSize(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 512, ChunkOverlap: 50},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{ChunkSize: 2048},
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.Equal(t, 2048, eff.ChunkingConfig.ChunkSize)
	require.Equal(t, 50, eff.ChunkingConfig.ChunkOverlap)
}

func TestUploadChunkSizeBounds(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{ID: "kb", ChunkingConfig: types.ChunkingConfig{ChunkSize: 768}}
	for _, tc := range []struct{ size, want int }{
		{-1, 0}, {0, 768}, {1, 0}, {99, 0}, {100, 100}, {10000, 10000}, {10001, 0},
	} {
		t.Run(strconv.Itoa(tc.size), func(t *testing.T) {
			repo := &createKnowledgeFileRepoStub{}
			files := &createKnowledgeFileServiceStub{}
			tasks := &createKnowledgeTaskEnqueuerStub{}
			svc := &knowledgeService{
				repo: repo, fileSvc: files, task: tasks, kbService: &createKnowledgeFileKBServiceStub{kb: kb},
			}
			overrides := &types.KnowledgeProcessOverrides{ChunkingConfig: &types.ChunkingConfigOverride{
				ChunkSize: tc.size,
			}}
			ctx := newCreateKnowledgeFileContext()
			doc, err := svc.CreateKnowledgeFromFile(ctx, kb.ID, newMultipartFileHeader(t, "说明.txt", "正文"),
				nil, nil, "", nil, "", overrides)
			if tc.want == 0 {
				requireChunkSizeError(t, err)
				require.Zero(t, files.saveCalls)
				require.Zero(t, repo.createCalls)
				require.Zero(t, tasks.calls)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, tasks.calls)
			stored, err := doc.ProcessOverrides()
			require.NoError(t, err)
			require.Equal(t, tc.want, ResolveProcessConfig(kb, stored).ChunkingConfig.ChunkSize)
		})
	}
}

func requireChunkSizeError(t *testing.T, err error) {
	t.Helper()
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, werrors.ErrBadRequest, appErr.Code)
	require.Contains(t, appErr.Message, "chunk_size")
}

func TestInvalidChunkSizeRejectedBeforeSavingOverrides(t *testing.T) {
	t.Parallel()
	kb := &types.KnowledgeBase{}
	doc := &types.Knowledge{}
	overrides := &types.KnowledgeProcessOverrides{ChunkingConfig: &types.ChunkingConfigOverride{
		ChunkSize: 1,
	}}
	_, err := ApplyKnowledgeProcessOverrides(t.Context(), kb, doc, overrides, nil, nil)
	requireChunkSizeError(t, err)
	require.Empty(t, doc.Metadata)
	requireChunkSizeError(t, ValidateProcessOverrides(t.Context(), kb, overrides, []string{"txt"}))
}

func TestKnowledgeBaseChunkSizeBounds(t *testing.T) {
	t.Parallel()
	repo := newFakeKBRepo()
	svc := &knowledgeBaseService{repo: repo}
	ctx := ctxWithTenant(1)
	_, err := svc.CreateKnowledgeBase(ctx, &types.KnowledgeBase{ChunkingConfig: types.ChunkingConfig{ChunkSize: 1}})
	requireChunkSizeError(t, err)
	require.Empty(t, repo.rows)

	kb, err := svc.CreateKnowledgeBase(ctx, &types.KnowledgeBase{
		Name: "手册", ChunkingConfig: types.ChunkingConfig{ChunkSize: 100},
	})
	require.NoError(t, err)
	cfg := &types.KnowledgeBaseConfig{ChunkingConfig: types.ChunkingConfig{ChunkSize: 10001}}
	_, err = svc.UpdateKnowledgeBase(ctx, kb.ID, "改名", "", cfg, nil)
	requireChunkSizeError(t, err)
	require.Equal(t, "手册", repo.rows[kb.ID].Name)
	require.Equal(t, 100, repo.rows[kb.ID].ChunkingConfig.ChunkSize)
}

func TestStoredChunkSizeBoundsAtIngestion(t *testing.T) {
	t.Parallel()

	// A PATCH to an unrelated field carries forward the old chunk_size.
	repo := newFakeKBRepo()
	svc := &knowledgeBaseService{repo: repo}
	legacy := types.ChunkingConfig{ChunkSize: 1}
	repo.rows["kb"] = &types.KnowledgeBase{ID: "kb", TenantID: 1, ChunkingConfig: legacy}
	kb, err := svc.UpdateKnowledgeBase(ctxWithTenant(1), "kb", "改名", "", &types.KnowledgeBaseConfig{
		ChunkingConfig: legacy,
	}, nil)
	require.NoError(t, err)
	eff, err := ApplyKnowledgeProcessOverrides(t.Context(), kb, &types.Knowledge{}, &types.KnowledgeProcessOverrides{
		SummaryEnabled: processConfigBoolPtr(false),
	}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 100, buildSplitterConfigFromChunking(eff.ChunkingConfig, 0).ChunkSize)
	require.Equal(t, 1, kb.ChunkingConfig.ChunkSize)

	stored := &types.KnowledgeProcessOverrides{ChunkingConfig: &types.ChunkingConfigOverride{
		ChunkSize: 10001,
	}}
	resolved := ResolveProcessConfig(kb, stored)
	require.Equal(t, 10000, buildSplitterConfigFromChunking(resolved.ChunkingConfig, 0).ChunkSize)
}

func TestResolveProcessConfig_OverrideTogglesParentChild(t *testing.T) {
	t.Parallel()

	// KB has parent-child on; override snapshot turns it off.
	kbOn := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 512, EnableParentChild: true},
	}
	effOff := ResolveProcessConfig(kbOn, &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{
			ChunkSize: 512, EnableParentChild: processConfigBoolPtr(false),
		},
	})
	require.False(t, effOff.ChunkingConfig.EnableParentChild)

	// KB has parent-child off; override snapshot turns it on.
	kbOff := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 512, EnableParentChild: false},
	}
	effOn := ResolveProcessConfig(kbOff, &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{
			ChunkSize: 512, EnableParentChild: processConfigBoolPtr(true),
		},
	})
	require.True(t, effOn.ChunkingConfig.EnableParentChild)
}

// The attribute-observed pipeline switch follows the knowledge base until a
// single upload overrides it, either way. The default is off: a knowledge base
// that never heard of attribute observation keeps describing and OCR-ing every
// image exactly as it did before the pipeline existed.
func TestResolveProcessConfig_ImageAttrsOverride(t *testing.T) {
	t.Parallel()

	kbOff := &types.KnowledgeBase{}
	kbOn := &types.KnowledgeBase{}
	kbOn.ImageProcessingConfig.ImageAttrsEnabled = true

	require.False(t, ResolveProcessConfig(kbOff, nil).ImageAttrsEnabled,
		"attribute observation must be off for a knowledge base that never enabled it")
	require.True(t, ResolveProcessConfig(kbOn, nil).ImageAttrsEnabled,
		"the knowledge base's switch must survive a nil override")

	require.True(t, ResolveProcessConfig(kbOff, &types.KnowledgeProcessOverrides{
		ImageAttrsEnabled: processConfigBoolPtr(true),
	}).ImageAttrsEnabled, "a single upload must be able to turn attribute observation on")

	require.False(t, ResolveProcessConfig(kbOn, &types.KnowledgeProcessOverrides{
		ImageAttrsEnabled: processConfigBoolPtr(false),
	}).ImageAttrsEnabled, "a single upload must be able to turn attribute observation off")
}

func TestResolveProcessConfig_GraphDisabled(t *testing.T) {
	t.Parallel()

	kb := testKBWithGraphEnabled(true)
	overrides := &types.KnowledgeProcessOverrides{GraphEnabled: processConfigBoolPtr(false)}
	eff := ResolveProcessConfig(kb, overrides)
	require.False(t, eff.GraphEnabled)
}

func TestResolveProcessConfig_GraphRequiresExtractEnabled(t *testing.T) {
	t.Parallel()

	kb := testKBWithGraphEnabled(true)
	overrides := &types.KnowledgeProcessOverrides{
		GraphEnabled:  processConfigBoolPtr(true),
		ExtractConfig: &types.ExtractConfigOverride{Enabled: new(false)},
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.False(t, eff.ExtractConfig.Enabled)
	require.False(t, eff.GraphEnabled)
}

func TestResolveProcessConfig_NilOverridesUsesKBDefaults(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 512, ChunkOverlap: 50},
		VLMConfig:      types.VLMConfig{Enabled: true, ModelID: "vlm-1"},
		ASRConfig:      types.ASRConfig{Enabled: true, ModelID: "asr-1"},
		QuestionGenerationConfig: &types.QuestionGenerationConfig{
			Enabled:       true,
			QuestionCount: 3,
		},
		IndexingStrategy: types.IndexingStrategy{GraphEnabled: true},
		ExtractConfig:    &types.ExtractConfig{Enabled: true, Tags: []string{"tag-a"}},
	}

	eff := ResolveProcessConfig(kb, nil)

	require.Equal(t, 512, eff.ChunkingConfig.ChunkSize)
	require.Equal(t, 50, eff.ChunkingConfig.ChunkOverlap)
	require.True(t, eff.EnableMultimodel)
	require.Equal(t, "vlm-1", eff.VLMConfig.ModelID)
	require.Equal(t, "asr-1", eff.ASRConfig.ModelID)
	require.True(t, eff.QuestionGenerationConfig.Enabled)
	require.Equal(t, 3, eff.QuestionGenerationConfig.QuestionCount)
	require.True(t, eff.GraphEnabled)
	require.True(t, eff.ExtractConfig.Enabled)
	require.Equal(t, []string{"tag-a"}, eff.ExtractConfig.Tags)
}

func TestBuildSplitterConfigFromChunking_UsesEffectiveChunkingConfig(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 512, ChunkOverlap: 50, Strategy: "token"},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{
			ChunkSize: 1500, Strategy: "character", ChunkOverlap: new(120),
		},
	}
	eff := ResolveProcessConfig(kb, overrides)
	cfg := buildSplitterConfigFromChunking(eff.ChunkingConfig, 0)

	require.Equal(t, 1500, cfg.ChunkSize)
	require.Equal(t, 120, cfg.ChunkOverlap)
	require.Equal(t, "character", cfg.Strategy)
}

func TestEffectiveChunkingConfig_ResolveParserEngineFromOverrides(t *testing.T) {
	t.Parallel()

	xlsxFirstRowAsHeader := true
	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{
			ParserEngineRules: []types.ParserEngineRule{
				{FileTypes: []string{"pdf"}, Engine: "builtin"},
			},
		},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ParserEngineRules: []types.ParserEngineRule{
			{FileTypes: []string{"pdf"}, Engine: "mineru"},
			{
				FileTypes:            []string{"xlsx", "xls"},
				Engine:               "builtin",
				XLSXFirstRowAsHeader: &xlsxFirstRowAsHeader,
			},
		},
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.Equal(t, "mineru", eff.ChunkingConfig.ResolveParserEngine("pdf"))
	xlsxRule := eff.ChunkingConfig.ResolveParserEngineRule("xlsx")
	require.NotNil(t, xlsxRule)
	require.Equal(t, "builtin", xlsxRule.Engine)
	require.Equal(t, &xlsxFirstRowAsHeader, xlsxRule.XLSXFirstRowAsHeader)
}

func TestApplyParserRuleOverrides_XLSXFirstRowAsHeader(t *testing.T) {
	t.Parallel()

	for _, enabled := range []bool{true, false} {
		enabled := enabled
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			config := types.ChunkingConfig{
				ParserEngineRules: []types.ParserEngineRule{{
					FileTypes:            []string{"xlsx", "xls"},
					Engine:               "builtin",
					XLSXFirstRowAsHeader: &enabled,
				}},
			}
			overrides := map[string]string{"tenant_option": "preserved"}

			applyParserRuleOverrides(overrides, config, "xlsx")

			require.Equal(t, strconv.FormatBool(enabled), overrides[xlsxFirstRowAsHeaderOverride])
			require.Equal(t, "preserved", overrides["tenant_option"])
			custom := map[string]string{xlsxFirstRowAsHeaderOverride: strconv.FormatBool(!enabled)}
			resolved, err := documentParserOptions(overrides, custom, config, "xlsx")
			require.NoError(t, err)
			require.Equal(t, custom[xlsxFirstRowAsHeaderOverride], resolved[xlsxFirstRowAsHeaderOverride])
		})
	}
}

func TestApplyParserRuleOverrides_XLSFileType(t *testing.T) {
	t.Parallel()

	enabled := true
	config := types.ChunkingConfig{
		ParserEngineRules: []types.ParserEngineRule{{
			FileTypes:            []string{"xlsx", "xls"},
			Engine:               "builtin",
			XLSXFirstRowAsHeader: &enabled,
		}},
	}
	overrides := map[string]string{}

	applyParserRuleOverrides(overrides, config, "xls")

	require.Equal(t, "true", overrides[xlsxFirstRowAsHeaderOverride])
}

func TestApplyParserRuleOverrides_NormalizesFileTypeCase(t *testing.T) {
	t.Parallel()

	enabled := true
	config := types.ChunkingConfig{
		ParserEngineRules: []types.ParserEngineRule{{
			FileTypes:            []string{"xlsx"},
			Engine:               "builtin",
			XLSXFirstRowAsHeader: &enabled,
		}},
	}
	overrides := map[string]string{}

	applyParserRuleOverrides(overrides, config, ".XLSX")

	require.Equal(t, "true", overrides[xlsxFirstRowAsHeaderOverride])
}

func TestApplyParserRuleOverrides_SkipsNonBuiltinEngine(t *testing.T) {
	t.Parallel()

	enabled := true
	config := types.ChunkingConfig{
		ParserEngineRules: []types.ParserEngineRule{{
			FileTypes:            []string{"xlsx"},
			Engine:               "markitdown",
			XLSXFirstRowAsHeader: &enabled,
		}},
	}
	overrides := map[string]string{}

	applyParserRuleOverrides(overrides, config, "xlsx")

	require.NotContains(t, overrides, xlsxFirstRowAsHeaderOverride)
}

func TestResolveProcessConfig_ParserEngineRulesReplaced(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{
			ParserEngineRules: []types.ParserEngineRule{
				{FileTypes: []string{"pdf"}, Engine: "builtin"},
			},
		},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ParserEngineRules: []types.ParserEngineRule{
			{FileTypes: []string{"docx"}, Engine: "custom"},
		},
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.Len(t, eff.ChunkingConfig.ParserEngineRules, 1)
	require.Equal(t, []string{"docx"}, eff.ChunkingConfig.ParserEngineRules[0].FileTypes)
	require.Equal(t, "custom", eff.ChunkingConfig.ParserEngineRules[0].Engine)
}

func TestProcessParserRuleOverridesSurvivePersistence(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{ChunkingConfig: types.ChunkingConfig{
		ParserEngineRules: []types.ParserEngineRule{
			{FileTypes: []string{"pdf"}, Engine: "kb-pdf-parser"},
			{FileTypes: []string{"pptx"}, Engine: "kb-pptx-parser"},
		},
	}}
	for _, tc := range []struct {
		name     string
		request  string
		pdf      string
		pptx     string
		ruleJSON string
	}{
		{
			name: "omitted inherits knowledge base", request: `{"summary_enabled":false}`,
			pdf: "kb-pdf-parser", pptx: "kb-pptx-parser",
		},
		{
			name: "null inherits knowledge base", request: `{"parser_engine_rules":null}`,
			pdf: "kb-pdf-parser", pptx: "kb-pptx-parser",
		},
		{
			name: "empty clears all knowledge base rules", request: `{"parser_engine_rules":[]}`,
			pdf: types.DefaultParserEngine("pdf"), pptx: types.DefaultParserEngine("pptx"),
			ruleJSON: `"parser_engine_rules":[]`,
		},
		{
			name:    "nonempty replaces knowledge base rules",
			request: `{"parser_engine_rules":[{"file_types":[".PDF"],"engine":"selected"}]}`,
			pdf:     "selected", pptx: types.DefaultParserEngine("pptx"),
			ruleJSON: `"parser_engine_rules":[{`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var overrides types.KnowledgeProcessOverrides
			require.NoError(t, json.Unmarshal([]byte(tc.request), &overrides))

			knowledge := &types.Knowledge{}
			initial, err := ApplyKnowledgeProcessOverrides(
				context.Background(), kb, knowledge, &overrides, []string{"pdf", "pptx"}, nil,
			)
			require.NoError(t, err)
			meta := string(knowledge.Metadata)
			if tc.ruleJSON == "" {
				assert.NotContains(t, meta, `"parser_engine_rules"`)
			} else {
				assert.Contains(t, meta, tc.ruleJSON)
			}

			stored, err := knowledge.ProcessOverrides()
			require.NoError(t, err)
			reloaded := ResolveProcessConfig(kb, stored)
			for _, config := range []types.EffectiveProcessConfig{initial, reloaded} {
				assert.Equal(t, tc.pdf, config.ChunkingConfig.ResolveParserEngine("pdf"))
				assert.Equal(t, tc.pptx, config.ChunkingConfig.ResolveParserEngine("pptx"))
			}
			assert.Equal(t, "kb-pdf-parser", kb.ChunkingConfig.ResolveParserEngine("pdf"))
		})
	}
}

func TestResolveProcessConfig_EnableMultimodelOverride(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vlm-1"},
	}
	overrides := &types.KnowledgeProcessOverrides{
		EnableMultimodel: processConfigBoolPtr(false),
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.False(t, eff.EnableMultimodel)
}

func TestResolveProcessConfig_ExtractConfigFieldMerge(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ExtractConfig: &types.ExtractConfig{
			Enabled: true,
			Text:    "base text",
			Tags:    []string{"base-tag"},
		},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ExtractConfig: &types.ExtractConfigOverride{
			Enabled: new(true),
			Tags:    []string{"override-tag"},
		},
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.True(t, eff.ExtractConfig.Enabled)
	require.Equal(t, "base text", eff.ExtractConfig.Text)
	require.Equal(t, []string{"override-tag"}, eff.ExtractConfig.Tags)
}

func TestResolveProcessConfig_PreservesKnowledgeBasePromptInstructions(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{TableMetadataInstructions: "table context"},
		VLMConfig: types.VLMConfig{
			Enabled: true, ModelID: "vlm-1", DescriptionLanguage: "English", CustomInstructions: "read labels",
		},
		QuestionGenerationConfig: &types.QuestionGenerationConfig{
			Enabled: true, QuestionCount: 3, CustomInstructions: "customer questions",
		},
		ExtractConfig: &types.ExtractConfig{Enabled: true, CustomInstructions: "contract entities"},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ChunkingConfig:           &types.ChunkingConfigOverride{ChunkSize: 256},
		VLMConfig:                &types.VLMConfigOverride{Enabled: new(true), ModelID: "vlm-2"},
		QuestionGenerationConfig: &types.QuestionGenerationConfigOverride{Enabled: new(true), QuestionCount: 5},
		ExtractConfig:            &types.ExtractConfigOverride{Enabled: new(true)},
	}

	eff := ResolveProcessConfig(kb, overrides)
	require.Equal(t, "table context", eff.ChunkingConfig.TableMetadataInstructions)
	require.Equal(t, "English", eff.VLMConfig.DescriptionLanguage)
	require.Equal(t, "read labels", eff.VLMConfig.CustomInstructions)
	require.Equal(t, "customer questions", eff.QuestionGenerationConfig.CustomInstructions)
	require.Equal(t, "contract entities", eff.ExtractConfig.CustomInstructions)
}

func TestValidateProcessOverrides_RejectsOversizedInstructions(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{}
	overrides := &types.KnowledgeProcessOverrides{
		VLMConfig: &types.VLMConfigOverride{
			CustomInstructions: strings.Repeat("x", types.MaxCustomPromptInstructionsLength+1),
		},
	}
	err := ValidateProcessOverrides(context.Background(), kb, overrides, []string{"txt"})
	require.Error(t, err)
	var badReq *werrors.AppError
	require.ErrorAs(t, err, &badReq)
}

func TestValidateProcessOverrides_NilOverrides(t *testing.T) {
	t.Parallel()

	err := ValidateProcessOverrides(context.Background(), &types.KnowledgeBase{}, nil, []string{"png"})
	require.NoError(t, err)
}

func TestValidateProcessOverrides_ImageRequiresVLM(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{Enabled: false},
	}
	err := ValidateProcessOverrides(context.Background(), kb, &types.KnowledgeProcessOverrides{}, []string{"png"})
	require.Error(t, err)
	var badReq *werrors.AppError
	require.ErrorAs(t, err, &badReq)
}

func TestValidateProcessOverrides_ImageWithEffectiveVLM(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{Enabled: false},
	}
	overrides := &types.KnowledgeProcessOverrides{
		VLMConfig: &types.VLMConfigOverride{Enabled: new(true), ModelID: "vlm-1"},
	}
	err := ValidateProcessOverrides(context.Background(), kb, overrides, []string{"jpg"})
	require.NoError(t, err)
}

func TestValidateProcessOverrides_AudioRequiresASR(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ASRConfig: types.ASRConfig{Enabled: false},
	}
	err := ValidateProcessOverrides(context.Background(), kb, &types.KnowledgeProcessOverrides{}, []string{"mp3"})
	require.Error(t, err)
}

func TestValidateProcessOverrides_AudioWithEffectiveASR(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ASRConfig: types.ASRConfig{Enabled: false},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ASRConfig: &types.ASRConfigOverride{Enabled: new(true), ModelID: "asr-1"},
	}
	err := ValidateProcessOverrides(context.Background(), kb, overrides, []string{"wav"})
	require.NoError(t, err)
}

func TestValidateProcessOverrides_NonMediaFileTypes(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{}
	err := ValidateProcessOverrides(context.Background(), kb, &types.KnowledgeProcessOverrides{}, []string{"pdf", "txt"})
	require.NoError(t, err)
}

func TestValidateProcessOverrides_ImageAllowsStorageFallback(t *testing.T) {
	t.Parallel()

	ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{
		StorageEngineConfig: &types.StorageEngineConfig{
			COS: &types.COSEngineConfig{SecretID: "id"},
		},
	})
	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vlm-1"},
	}
	kb.SetStorageProvider("cos")

	err := ValidateProcessOverrides(ctx, kb, &types.KnowledgeProcessOverrides{}, []string{"png"})
	require.NoError(t, err)
}

func TestResolveFileImportProcessConfig_ImageRequiresVLM(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{Enabled: false},
	}
	_, err := resolveFileImportProcessConfig(context.Background(), kb, "png", nil)
	require.Error(t, err)
	var badReq *werrors.AppError
	require.ErrorAs(t, err, &badReq)
}

func TestResolveFileImportProcessConfig_AudioRequiresASR(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ASRConfig: types.ASRConfig{Enabled: false},
	}
	_, err := resolveFileImportProcessConfig(context.Background(), kb, "mp3", nil)
	require.Error(t, err)
}

// The regression behind #2447: spreadsheets must clear the shared import gate
// even when the caller sends no per-import overrides.
func TestResolveFileImportProcessConfig_SpreadsheetAllowedWithoutOverrides(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{ChunkingConfig: types.ChunkingConfig{ChunkSize: 512}}
	for _, ext := range []string{"xlsx", "xls", "csv"} {
		eff, err := resolveFileImportProcessConfig(context.Background(), kb, ext, nil)
		require.NoErrorf(t, err, "ext=%s", ext)
		require.Equal(t, 512, eff.ChunkingConfig.ChunkSize)
	}
}

func TestResolveFileImportProcessConfig_RejectsUnsupportedAndUndeterminable(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{}
	for _, ext := range []string{"exe", "mp4", "", unknownFileType} {
		_, err := resolveFileImportProcessConfig(context.Background(), kb, ext, nil)
		require.Errorf(t, err, "ext=%s should be rejected", ext)
	}
}

// ApplyKnowledgeProcessOverrides stays scoped to overrides: import-time file
// type gating belongs to resolveFileImportProcessConfig, so callers that pass
// no overrides (reparse, connector sync) keep their existing behaviour.
func TestApplyKnowledgeProcessOverrides_NoOverridesSkipsImportGate(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		VLMConfig: types.VLMConfig{Enabled: false},
	}
	knowledge := &types.Knowledge{}
	_, err := ApplyKnowledgeProcessOverrides(context.Background(), kb, knowledge, nil, []string{"png"}, nil)
	require.NoError(t, err)
}

func TestMergeParserEngineOverrides(t *testing.T) {
	tenant := map[string]string{
		"mineru_endpoint":       "https://trusted.example",
		"mineru_server_api_key": "fixture",
		"pdf_force_scanned":     "false",
	}
	merged, err := MergeParserEngineOverrides(tenant, map[string]string{
		"pdf_force_scanned": "true", "xlsx_percent_as_text": "true",
	})
	require.NoError(t, err)
	require.Equal(t, "true", merged["pdf_force_scanned"])
	require.Equal(t, "false", tenant["pdf_force_scanned"])
	require.Equal(t, "fixture", merged["mineru_server_api_key"])
	require.Equal(t, "https://trusted.example", merged["mineru_endpoint"])
	empty, err := MergeParserEngineOverrides(nil, nil)
	require.NoError(t, err)
	require.NotNil(t, empty)
	for _, key := range []string{
		"mineru_endpoint", "mineru_vlm_server_url", "paddleocr_vl_cloud_base_url",
		"paddleocr_vl_cloud_token", "odl_hybrid_url", "future_endpoint",
	} {
		t.Run(key, func(t *testing.T) {
			o := &types.KnowledgeProcessOverrides{
				ParserEngineOverrides: map[string]string{key: "https://other.example"},
			}
			kb := &types.KnowledgeBase{}
			require.Error(t, ValidateProcessOverrides(context.Background(), kb, o, nil))
			_, err := resolveFileImportProcessConfig(context.Background(), kb, "pdf", o)
			require.Error(t, err)
			_, err = ApplyKnowledgeProcessOverrides(context.Background(), kb, &types.Knowledge{}, o, nil, nil)
			require.Error(t, err)
			got, err := MergeParserEngineOverrides(tenant, o.ParserEngineOverrides)
			require.Error(t, err)
			require.Nil(t, got)
		})
	}
}

func TestBuildParentChildConfigs_PropagatesStrategy(t *testing.T) {
	t.Parallel()

	base := chunker.SplitterConfig{
		ChunkSize:    1000,
		ChunkOverlap: 100,
		Separators:   []string{"\n\n", "\n"},
		Strategy:     chunker.StrategyAuto,
	}
	cc := types.ChunkingConfig{
		EnableParentChild: true,
		ParentChunkSize:   4096,
		ChildChunkSize:    512,
	}

	parent, child := buildParentChildConfigs(cc, base)

	require.Equal(t, chunker.StrategyAuto, parent.Strategy,
		"parent splitting must honour the configured strategy; empty resolves to the legacy tier")
	require.Equal(t, chunker.StrategyAuto, child.Strategy,
		"child splitting must honour the configured strategy; empty resolves to the legacy tier")
	require.Equal(t, 4096, parent.ChunkSize)
	require.Equal(t, 512, child.ChunkSize)
	require.Equal(t, base.ChunkOverlap, parent.ChunkOverlap)
	require.Equal(t, 512/5, child.ChunkOverlap)
	require.Equal(t, base.Separators, parent.Separators)
	require.Equal(t, base.Separators, child.Separators)
}

// A knowledge base can override the OCR action wholesale, and a single upload
// can override it again on top of what the knowledge base already decided. The
// built-in action table is complete, so a knowledge base that only flips one
// condition stays a small configuration.
//
// The table is the attribute conditions and nothing else: the clause for an
// image whose attributes were not observed is the scheduling pipeline's own
// setting, so it is put and read through ImagePipelineParams.
func TestResolveProcessConfig_ImageActionsOverride(t *testing.T) {
	t.Parallel()

	kbActions := &types.ImageActionsConfig{
		OCR: types.ImageOCRAction{
			On: []types.ImageAttrCondition{
				{Prop: "contain.text", Is: "not_none"},
			},
		},
	}
	kb := &types.KnowledgeBase{
		ImageProcessingConfig: types.ImageProcessingConfig{
			ImageAttrsEnabled: true,
			ImageActions:      kbActions,
		},
	}

	// nil override: the knowledge base's custom action wins.
	eff := ResolveProcessConfig(kb, nil)
	require.True(t, eff.ImageAttrsEnabled)
	require.Equal(t, kbActions.OCR.On, eff.ImageActions.OCR.On,
		"the knowledge base's action must override the built-in default")

	// An upload override rewrites the OCR action wholesale.
	eff = ResolveProcessConfig(kb, &types.KnowledgeProcessOverrides{
		ImageActions: &types.ImageActionsConfig{
			OCR: types.ImageOCRAction{
				On: []types.ImageAttrCondition{{Prop: "contain.text", Is: "block"}},
			},
		},
	})
	require.Len(t, eff.ImageActions.OCR.On, 1,
		"the upload's OCR.On replaces the knowledge base's list")

	// The settings that live in the pipeline slot are read from that slot, and
	// the upload's params replace the knowledge base's wholesale — so the value
	// the run will read is the upload's, through the same lookup the run uses.
	smartOCR := types.ImagePipelineSmartOCR
	eff = ResolveProcessConfig(kb, &types.KnowledgeProcessOverrides{
		ImagePipelineID: &smartOCR,
		ImagePipelineParams: map[string]any{
			"smartocr.ocr_on_unobserved": false,
		},
	})
	require.Equal(t, map[string]any{"smartocr.ocr_on_unobserved": false}, eff.ImagePipelineParams)
	got, ok := types.ImagePipelineParam(eff.ImagePipelineParams, string(eff.ImagePipelineID), "ocr_on_unobserved")
	require.True(t, ok, "the upload's clause must be readable from the slot that will run")
	require.Equal(t, false, got)
	// The attribute table is untouched by a params override: they are different
	// containers, and one must not be able to speak for the other.
	require.Equal(t, kbActions.OCR.On, eff.ImageActions.OCR.On)

	// With neither a KB config nor an override, the resolved action is the
	// complete built-in default.
	eff = ResolveProcessConfig(&types.KnowledgeBase{}, nil)
	require.Equal(t, types.DefaultImageActions(), eff.ImageActions,
		"the resolved action table must stay complete with no input")
	require.False(t, eff.ImageAttrsEnabled)
}

func TestResolveProcessConfig_SummaryEnabled(t *testing.T) {
	kb := &types.KnowledgeBase{}
	require.True(t, ResolveProcessConfig(kb, nil).SummaryEnabled)
	for _, tc := range []struct {
		name  string
		value *bool
		want  bool
	}{
		{"omitted", nil, true},
		{"enabled", processConfigBoolPtr(true), true},
		{"disabled", processConfigBoolPtr(false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			knowledge := &types.Knowledge{}
			_, err := ApplyKnowledgeProcessOverrides(context.Background(), kb, knowledge,
				&types.KnowledgeProcessOverrides{SummaryEnabled: tc.value}, nil, nil)
			require.NoError(t, err)
			overrides, err := knowledge.ProcessOverrides()
			require.NoError(t, err)
			require.Equal(t, tc.want, ResolveProcessConfig(kb, overrides).SummaryEnabled)
		})
	}
}

func TestBuildSplitterConfigFromChunking_PreservesWikiOnlyZeroOverlap(t *testing.T) {
	t.Parallel()

	// Mirrors frontend WIKI_ONLY_CHUNKING_PRESET (chunkSize 2048, chunkOverlap 0).
	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 2048, ChunkOverlap: 0},
	}
	eff := ResolveProcessConfig(kb, nil)
	cfg := buildSplitterConfigFromChunking(eff.ChunkingConfig, 0)

	require.Equal(t, 2048, cfg.ChunkSize)
	require.Equal(t, 0, cfg.ChunkOverlap)
}

func TestResolveProcessConfig_UploadStrategyDisablesInheritedMarker(t *testing.T) {
	t.Parallel()

	// KB is configured for pre-chunked documents; an upload that selects a
	// regular strategy must clear the inherited marker (otherwise the
	// chunker-side legacy migration would silently re-activate it).
	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{
			Strategy:            chunker.StrategyCustomSeparator,
			CustomSeparator:     "======",
			CustomSeparatorOnly: true,
			ChunkSize:           512,
		},
	}
	overrides := &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{Strategy: "heading"},
	}
	eff := ResolveProcessConfig(kb, overrides)
	require.Equal(t, "heading", eff.ChunkingConfig.Strategy)
	require.Empty(t, eff.ChunkingConfig.CustomSeparator)
	require.False(t, eff.ChunkingConfig.CustomSeparatorOnly)
}

func TestResolveProcessConfig_UploadReselectsCustomSeparatorStrategy(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{
			Strategy:            chunker.StrategyCustomSeparator,
			CustomSeparator:     "======",
			CustomSeparatorOnly: true,
		},
	}

	// Re-selecting the strategy without a marker inherits the KB marker and
	// can steer the mode flag (e.g. switch marker-only off).
	eff := ResolveProcessConfig(kb, &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{Strategy: chunker.StrategyCustomSeparator},
	})
	require.Equal(t, "======", eff.ChunkingConfig.CustomSeparator)
	require.False(t, eff.ChunkingConfig.CustomSeparatorOnly)

	// Providing a marker replaces the inherited one and carries its flag.
	eff = ResolveProcessConfig(kb, &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{
			Strategy:            chunker.StrategyCustomSeparator,
			CustomSeparator:     "<|chunk|>",
			CustomSeparatorOnly: true,
		},
	})
	require.Equal(t, "<|chunk|>", eff.ChunkingConfig.CustomSeparator)
	require.True(t, eff.ChunkingConfig.CustomSeparatorOnly)
}

func TestResolveProcessConfig_UploadEnablesMarkerViaStrategy(t *testing.T) {
	t.Parallel()

	// An upload on a plain KB turns on the pre-chunked mode by selecting the
	// strategy and providing the marker.
	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{Strategy: "auto"},
	}
	eff := ResolveProcessConfig(kb, &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{
			Strategy:            chunker.StrategyCustomSeparator,
			CustomSeparator:     "====",
			CustomSeparatorOnly: true,
		},
	})
	require.Equal(t, chunker.StrategyCustomSeparator, eff.ChunkingConfig.Strategy)
	require.Equal(t, "====", eff.ChunkingConfig.CustomSeparator)
	require.True(t, eff.ChunkingConfig.CustomSeparatorOnly)
}

// Production budget regression: a marker-only segment larger than ChunkSize
// but under it must still be capped by the embedding model's declared
// per-input character limit, or the embedding batch layer rejects the
// document. Mirrors the review scenario: 1,500-char segment, ChunkSize
// 2000, embedding limit 1024.
func TestBuildSplitterConfigFromChunking_WiresEmbeddingCharLimit(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{
			ChunkSize:           2000,
			ChunkOverlap:        0,
			Strategy:            chunker.StrategyCustomSeparator,
			CustomSeparator:     "======",
			CustomSeparatorOnly: true,
		},
	}
	eff := ResolveProcessConfig(kb, nil)
	cfg := buildSplitterConfigFromChunking(eff.ChunkingConfig, 1024)
	require.Equal(t, 1024, cfg.EmbeddingCharLimit)

	seg := strings.Repeat("段", 1500)
	text := seg + "\n======\n尾。"
	chunks := chunker.Split(text, cfg)
	require.Greater(t, len(chunks), 1, "1500-rune segment must be split under the 1024-char embedding limit")
	for _, c := range chunks {
		require.LessOrEqual(t, runeLen(c.Content), 1024-256,
			"chunk %d exceeds the embedding budget minus the title/context reserve", c.Seq)
	}
}

func runeLen(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

func TestDocumentTokenLimitSurvivesProcessConfigRoundTrip(t *testing.T) {
	t.Parallel()

	kb := &types.KnowledgeBase{
		ChunkingConfig: types.ChunkingConfig{ChunkSize: 512, TokenLimit: 128},
	}
	tests := []struct {
		name    string
		request string
		want    int
	}{
		{"omitted", `{"process_config":{"chunking_config":{"chunk_size":640}}}`, 128},
		{"null", `{"process_config":{"chunking_config":{"chunk_size":640,"token_limit":null}}}`, 128},
		{"disabled", `{"process_config":{"chunking_config":{"chunk_size":640,"token_limit":0}}}`, 0},
		{"positive", `{"process_config":{"chunking_config":{"chunk_size":640,"token_limit":64}}}`, 64},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var request types.KnowledgeListReparsePayload
			require.NoError(t, json.Unmarshal([]byte(tc.request), &request))
			effective := ResolveProcessConfig(kb, request.ProcessConfig)
			assert.Equal(t, tc.want, effective.ChunkingConfig.TokenLimit, "decoded request")

			taskJSON, err := json.Marshal(request)
			require.NoError(t, err)
			var task types.KnowledgeListReparsePayload
			require.NoError(t, json.Unmarshal(taskJSON, &task))

			var knowledge types.Knowledge
			require.NoError(t, knowledge.SetProcessOverrides(task.ProcessConfig))
			stored, err := knowledge.ProcessOverrides()
			require.NoError(t, err)
			effective = ResolveProcessConfig(kb, stored)
			splitter := buildSplitterConfigFromChunking(effective.ChunkingConfig, 0)
			assert.Equal(t, tc.want, splitter.TokenLimit, "after queued payload and metadata")
			assert.Equal(t, 640, splitter.ChunkSize, "other chunking overrides still apply")
		})
	}
}

func TestSparseDocumentSettingsFollowUnrelatedKBChanges(t *testing.T) {
	const data = `{"chunking_config":{"enable_parent_child":false,"chunk_overlap":0,"languages":[]},
	"vlm_config":{"custom_instructions":"保留原文"},"asr_config":{"language":"zh"},
	"question_generation_config":{"question_count":5},"extract_config":{"tags":["设备"]}}`
	var overrides types.KnowledgeProcessOverrides
	require.NoError(t, json.Unmarshal([]byte(data), &overrides))
	doc := &types.Knowledge{}
	require.NoError(t, doc.SetProcessOverrides(&overrides))
	require.JSONEq(t, `{"process_overrides":`+data+`}`, string(doc.Metadata))
	o, err := doc.ProcessOverrides()
	require.NoError(t, err)
	kb := testKBWithGraphEnabled(true)
	kb.ChunkingConfig = types.ChunkingConfig{
		ChunkSize: 960, ChunkOverlap: 20, EnableParentChild: true, Languages: []string{"en"},
	}
	kb.VLMConfig = types.VLMConfig{Enabled: true, ModelID: "new-vision"}
	kb.ASRConfig = types.ASRConfig{Enabled: true, ModelID: "new-speech"}
	kb.QuestionGenerationConfig = &types.QuestionGenerationConfig{Enabled: true, ModelID: "new-chat"}
	eff := ResolveProcessConfig(kb, o)
	require.Equal(t, 960, eff.ChunkingConfig.ChunkSize)
	require.Zero(t, eff.ChunkingConfig.ChunkOverlap)
	require.False(t, eff.ChunkingConfig.EnableParentChild)
	require.Empty(t, eff.ChunkingConfig.Languages)
	require.True(t, eff.EnableMultimodel)
	require.Equal(t, "new-vision", eff.VLMConfig.ModelID)
	require.Equal(t, "保留原文", eff.VLMConfig.CustomInstructions)
	require.True(t, eff.ASRConfig.Enabled)
	require.Equal(t, "new-speech", eff.ASRConfig.ModelID)
	require.Equal(t, "zh", eff.ASRConfig.Language)
	require.True(t, eff.QuestionGenerationConfig.Enabled)
	require.Equal(t, "new-chat", eff.QuestionGenerationConfig.ModelID)
	require.Equal(t, 5, eff.QuestionGenerationConfig.QuestionCount)
	require.True(t, eff.GraphEnabled)
	require.Equal(t, []string{"设备"}, eff.ExtractConfig.Tags)
	kb.VLMConfig.Enabled = false
	require.False(t, ResolveProcessConfig(kb, o).EnableMultimodel)
}
