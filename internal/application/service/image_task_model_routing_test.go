package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
)

type recordingTaskVLM struct {
	id    string
	calls *[]string
}

func (m recordingTaskVLM) Predict(context.Context, [][]byte, string) (string, error) {
	return "ok", nil
}

func (m recordingTaskVLM) PredictWithOptions(
	context.Context, [][]byte, string, *vlm.PredictOptions,
) (string, error) {
	*m.calls = append(*m.calls, m.id)
	return "ok", nil
}

func (m recordingTaskVLM) GetModelName() string { return m.id }
func (m recordingTaskVLM) GetModelID() string   { return m.id }

func TestRunContextRoutesCaptionAndOCRToDedicatedModels(t *testing.T) {
	var calls []string
	base := recordingTaskVLM{id: "base", calls: &calls}
	caption := recordingTaskVLM{id: "caption", calls: &calls}
	ocr := recordingTaskVLM{id: "ocr", calls: &calls}
	rc := &runContext{
		model:        base,
		captionModel: caption,
		ocrModel:     ocr,
		imageBytes:   []byte("image"),
		out:          types.JSONMap{},
	}

	_, err := rc.predictCaption(context.Background(), "describe", "image_caption")
	require.NoError(t, err)
	_, err = rc.predictOCR(context.Background(), "transcribe")
	require.NoError(t, err)

	require.Equal(t, []string{"caption", "ocr"}, calls)
}

func TestRunContextFallsBackToBaseModelForImageTasks(t *testing.T) {
	var calls []string
	base := recordingTaskVLM{id: "base", calls: &calls}
	rc := &runContext{
		model:      base,
		imageBytes: []byte("image"),
		out:        types.JSONMap{},
	}

	_, err := rc.predictCaption(context.Background(), "describe", "image_caption")
	require.NoError(t, err)
	_, err = rc.predictOCR(context.Background(), "transcribe")
	require.NoError(t, err)

	require.Equal(t, []string{"base", "base"}, calls)
}
