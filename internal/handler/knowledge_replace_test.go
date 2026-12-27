package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type replaceFileHandlerKnowledge struct {
	interfaces.KnowledgeService
	knowledge     *types.Knowledge
	replaceResult *types.Knowledge
	replaceErr    error
	calls         int
	gotID         string
	gotFileName   string
	gotMetadata   map[string]string
}

func (s *replaceFileHandlerKnowledge) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return s.knowledge, nil
}

func (s *replaceFileHandlerKnowledge) ReplaceKnowledgeFile(
	_ context.Context,
	knowledgeID string,
	_ *multipart.FileHeader,
	customFileName string,
	metadata map[string]string,
) (*types.Knowledge, error) {
	s.calls++
	s.gotID = knowledgeID
	s.gotFileName = customFileName
	s.gotMetadata = metadata
	if s.replaceErr != nil {
		return s.replaceResult, s.replaceErr
	}
	if s.replaceResult != nil {
		return s.replaceResult, nil
	}
	return s.knowledge, nil
}

func replaceFileRequest(t *testing.T, path, filename, customName, metadata string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write([]byte("new payload"))
	require.NoError(t, err)
	if customName != "" {
		require.NoError(t, writer.WriteField("fileName", customName))
	}
	if metadata != "" {
		require.NoError(t, writer.WriteField("metadata", metadata))
	}
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestReplaceKnowledgeFileForwardsMultipartFields(t *testing.T) {
	existing := &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Type: "file",
		FileName: "old.md", FilePath: "local://7/knowledge/doc/old.md",
	}
	kg := &replaceFileHandlerKnowledge{
		knowledge: existing,
		replaceResult: &types.Knowledge{
			ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Type: "file",
			FileName: "renamed.md", ParseStatus: types.ParseStatusPending,
		},
	}
	h := &KnowledgeHandler{kgService: kg}
	r := documentHandlerRouter()
	r.POST("/knowledge/:id/replace-file", h.ReplaceKnowledgeFile)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, replaceFileRequest(t, "/knowledge/doc/replace-file", "new.md", "renamed.md", `{"source":"test"}`))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, kg.calls)
	require.Equal(t, "doc", kg.gotID)
	require.Equal(t, "renamed.md", kg.gotFileName)
	require.Equal(t, map[string]string{"source": "test"}, kg.gotMetadata)
	require.Contains(t, w.Body.String(), `"success":true`)
}

func TestReplaceKnowledgeFileReturnsDuplicateConflict(t *testing.T) {
	existing := &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Type: "file",
		FileName: "same.md", FilePath: "local://7/knowledge/doc/same.md",
	}
	kg := &replaceFileHandlerKnowledge{
		knowledge:     existing,
		replaceResult: existing,
		replaceErr:    types.NewDuplicateFileError(existing),
	}
	h := &KnowledgeHandler{kgService: kg}
	r := documentHandlerRouter()
	r.POST("/knowledge/:id/replace-file", h.ReplaceKnowledgeFile)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, replaceFileRequest(t, "/knowledge/doc/replace-file", "same.md", "", ""))

	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, "duplicate_file", body["code"])
	require.Equal(t, "doc", body["data"].(map[string]any)["id"])
}

func TestReplaceKnowledgeFileRejectsDocumentOutsideScopedKB(t *testing.T) {
	kg := &replaceFileHandlerKnowledge{
		knowledge: &types.Knowledge{
			ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Type: "file",
			FilePath: "local://7/knowledge/doc/old.md",
		},
	}
	h := &KnowledgeHandler{kgService: kg}
	r := documentHandlerRouter()
	r.POST("/knowledge-bases/:id/knowledge/:knowledge_id/replace-file", h.ReplaceKnowledgeFile)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, replaceFileRequest(
		t, "/knowledge-bases/other/knowledge/doc/replace-file", "new.md", "", "",
	))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Zero(t, kg.calls)
}
