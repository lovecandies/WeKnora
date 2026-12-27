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

func TestResolveImageModelsRoutesCaptionAndOCRSeparately(t *testing.T) {
	baseModel := resolveVLMTestModel{id: "base-model"}
	captionModel := resolveVLMTestModel{id: "caption-model"}
	ocrModel := resolveVLMTestModel{id: "ocr-model"}
	modelService := &resolveVLMTestModelService{
		models: map[string]vlm.VLM{
			"base-model":    baseModel,
			"caption-model": captionModel,
			"ocr-model":     ocrModel,
		},
	}
	kbConfig := types.VLMConfig{
		Enabled:        true,
		ModelID:        "base-model",
		CaptionModelID: "caption-model",
		OCRModelID:     "ocr-model",
	}
	svc := &ImageMultimodalService{
		kbService: resolveVLMTestKnowledgeBaseService{
			kb: &types.KnowledgeBase{ID: "kb-1", VLMConfig: kbConfig},
		},
		modelService: modelService,
	}

	gotCaption, gotOCR, gotConfig, err := svc.resolveImageModels(context.Background(), "kb-1", "")
	if err != nil {
		t.Fatalf("resolveImageModels() error = %v", err)
	}
	if gotCaption.GetModelID() != "caption-model" {
		t.Fatalf("caption model = %q, want caption-model", gotCaption.GetModelID())
	}
	if gotOCR.GetModelID() != "ocr-model" {
		t.Fatalf("ocr model = %q, want ocr-model", gotOCR.GetModelID())
	}
	if gotConfig.CaptionModelID != "caption-model" || gotConfig.OCRModelID != "ocr-model" {
		t.Fatalf("lost task model config: %+v", gotConfig)
	}
	if want := []string{"base-model", "caption-model", "ocr-model"}; !reflect.DeepEqual(modelService.calls, want) {
		t.Fatalf("GetVLMModel calls = %v, want %v", modelService.calls, want)
	}
}

func TestResolveImageModelsFallsBackToBaseModel(t *testing.T) {
	baseModel := resolveVLMTestModel{id: "base-model"}
	modelService := &resolveVLMTestModelService{
		models: map[string]vlm.VLM{"base-model": baseModel},
	}
	svc := &ImageMultimodalService{
		kbService: resolveVLMTestKnowledgeBaseService{
			kb: &types.KnowledgeBase{
				ID:        "kb-1",
				VLMConfig: types.VLMConfig{Enabled: true, ModelID: "base-model"},
			},
		},
		modelService: modelService,
	}

	gotCaption, gotOCR, _, err := svc.resolveImageModels(context.Background(), "kb-1", "")
	if err != nil {
		t.Fatalf("resolveImageModels() error = %v", err)
	}
	if gotCaption.GetModelID() != "base-model" || gotOCR.GetModelID() != "base-model" {
		t.Fatalf("fallback models = %q / %q, want base-model", gotCaption.GetModelID(), gotOCR.GetModelID())
	}
	if want := []string{"base-model"}; !reflect.DeepEqual(modelService.calls, want) {
		t.Fatalf("GetVLMModel calls = %v, want %v", modelService.calls, want)
	}
}

func TestResolveImageModelsUsesDocumentOverrides(t *testing.T) {
	baseModel := resolveVLMTestModel{id: "base-model"}
	captionModel := resolveVLMTestModel{id: "doc-caption"}
	ocrModel := resolveVLMTestModel{id: "doc-ocr"}
	modelService := &resolveVLMTestModelService{
		models: map[string]vlm.VLM{
			"base-model":  baseModel,
			"doc-caption": captionModel,
			"doc-ocr":     ocrModel,
		},
	}
	knowledge := &types.Knowledge{ID: "document-1"}
	docCaption := "doc-caption"
	docOCR := "doc-ocr"
	if err := knowledge.SetProcessOverrides(&types.KnowledgeProcessOverrides{
		VLMConfig: &types.VLMConfigOverride{
			CaptionModelID: &docCaption,
			OCRModelID:     &docOCR,
		},
	}); err != nil {
		t.Fatalf("set process overrides: %v", err)
	}
	svc := &ImageMultimodalService{
		kbService: resolveVLMTestKnowledgeBaseService{
			kb: &types.KnowledgeBase{
				ID:        "kb-1",
				VLMConfig: types.VLMConfig{Enabled: true, ModelID: "base-model"},
			},
		},
		knowledgeRepo: resolveVLMTestKnowledgeRepository{knowledge: knowledge},
		modelService:  modelService,
	}

	gotCaption, gotOCR, gotConfig, err := svc.resolveImageModels(context.Background(), "kb-1", "document-1")
	if err != nil {
		t.Fatalf("resolveImageModels() error = %v", err)
	}
	if gotCaption.GetModelID() != "doc-caption" || gotOCR.GetModelID() != "doc-ocr" {
		t.Fatalf("override models = %q / %q, want doc-caption / doc-ocr",
			gotCaption.GetModelID(), gotOCR.GetModelID())
	}
	if gotConfig.CaptionModelID != "doc-caption" || gotConfig.OCRModelID != "doc-ocr" {
		t.Fatalf("lost override config: %+v", gotConfig)
	}
	if want := []string{"base-model", "doc-caption", "doc-ocr"}; !reflect.DeepEqual(modelService.calls, want) {
		t.Fatalf("GetVLMModel calls = %v, want %v", modelService.calls, want)
	}
}

func TestResolveImageModelsAllowsDocumentOverrideClear(t *testing.T) {
	baseModel := resolveVLMTestModel{id: "base-model"}
	modelService := &resolveVLMTestModelService{
		models: map[string]vlm.VLM{"base-model": baseModel},
	}
	knowledge := &types.Knowledge{ID: "document-1"}
	clear := ""
	if err := knowledge.SetProcessOverrides(&types.KnowledgeProcessOverrides{
		VLMConfig: &types.VLMConfigOverride{
			CaptionModelID: &clear,
			OCRModelID:     &clear,
		},
	}); err != nil {
		t.Fatalf("set process overrides: %v", err)
	}
	svc := &ImageMultimodalService{
		kbService: resolveVLMTestKnowledgeBaseService{
			kb: &types.KnowledgeBase{
				ID: "kb-1",
				VLMConfig: types.VLMConfig{
					Enabled:        true,
					ModelID:        "base-model",
					OCRModelID:     "kb-ocr",
					CaptionModelID: "kb-caption",
				},
			},
		},
		knowledgeRepo: resolveVLMTestKnowledgeRepository{knowledge: knowledge},
		modelService:  modelService,
	}

	gotCaption, gotOCR, gotConfig, err := svc.resolveImageModels(context.Background(), "kb-1", "document-1")
	if err != nil {
		t.Fatalf("resolveImageModels() error = %v", err)
	}
	if gotCaption.GetModelID() != "base-model" || gotOCR.GetModelID() != "base-model" {
		t.Fatalf("cleared override models = %q / %q, want base-model",
			gotCaption.GetModelID(), gotOCR.GetModelID())
	}
	if gotConfig.OCRModelID != "" || gotConfig.CaptionModelID != "" {
		t.Fatalf("cleared override config = %+v, want empty task models", gotConfig)
	}
	if want := []string{"base-model"}; !reflect.DeepEqual(modelService.calls, want) {
		t.Fatalf("GetVLMModel calls = %v, want %v", modelService.calls, want)
	}
}
