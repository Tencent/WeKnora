package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type resolveVLMTestKnowledgeBaseService struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s resolveVLMTestKnowledgeBaseService) GetKnowledgeBaseByIDOnly(
	context.Context, string,
) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

type resolveVLMTestKnowledgeRepository struct {
	interfaces.KnowledgeRepository
	knowledge *types.Knowledge
}

func (r resolveVLMTestKnowledgeRepository) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return r.knowledge, nil
}

type resolveVLMTestModelService struct {
	interfaces.ModelService
	models map[string]vlm.VLM
	errors map[string]error
	calls  []string
}

func (s *resolveVLMTestModelService) GetVLMModel(_ context.Context, modelID string) (vlm.VLM, error) {
	s.calls = append(s.calls, modelID)
	return s.models[modelID], s.errors[modelID]
}

type resolveVLMTestModel struct{ id string }

func (m resolveVLMTestModel) Predict(context.Context, [][]byte, string) (string, error) {
	return "", nil
}

func (m resolveVLMTestModel) PredictWithOptions(
	context.Context, [][]byte, string, *vlm.PredictOptions,
) (string, error) {
	return "", nil
}

func (m resolveVLMTestModel) GetModelName() string { return m.id }
func (m resolveVLMTestModel) GetModelID() string   { return m.id }

func TestResolveVLMNeverReroutesExplicitDocumentModel(t *testing.T) {
	documentErr := errors.New("model not found")
	kbModel := resolveVLMTestModel{id: "kb-model"}
	modelService := &resolveVLMTestModelService{
		models: map[string]vlm.VLM{"kb-model": kbModel},
		errors: map[string]error{"document-model": documentErr},
	}
	kbConfig := types.VLMConfig{Enabled: true, ModelID: "kb-model", DescriptionLanguage: "en"}
	knowledge := &types.Knowledge{ID: "document-1"}
	if err := knowledge.SetProcessOverrides(&types.KnowledgeProcessOverrides{
		VLMConfig: &types.VLMConfigOverride{Enabled: new(true), ModelID: "document-model", DescriptionLanguage: "zh"},
	}); err != nil {
		t.Fatalf("set process overrides: %v", err)
	}
	svc := &ImageMultimodalService{
		kbService:     resolveVLMTestKnowledgeBaseService{kb: &types.KnowledgeBase{ID: "kb-1", VLMConfig: kbConfig}},
		knowledgeRepo: resolveVLMTestKnowledgeRepository{knowledge: knowledge},
		modelService:  modelService,
	}

	gotModel, gotConfig, err := svc.resolveVLM(context.Background(), "kb-1", "document-1")
	if !errors.Is(err, documentErr) || gotModel != nil {
		t.Fatalf("resolveVLM() = %v, %v, want the document error", gotModel, err)
	}
	if gotConfig.ModelID != "document-model" || gotConfig.DescriptionLanguage != "zh" {
		t.Fatalf("lost document config: %+v", gotConfig)
	}
	if want := []string{"document-model"}; !reflect.DeepEqual(modelService.calls, want) {
		t.Fatalf("GetVLMModel calls = %v, want %v", modelService.calls, want)
	}
}
