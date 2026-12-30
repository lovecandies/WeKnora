package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type folderMoveCall struct {
	kbID       string
	ids        []string
	folderPath string
}

type folderStubKnowledgeService struct {
	interfaces.KnowledgeService
	docs       map[string]*types.Knowledge
	lastFilter types.KnowledgeListFilter
	listCalls  int
	moves      []folderMoveCall
	created    int
	updates    int
}

func (s *folderStubKnowledgeService) GetKnowledgeByIDOnly(
	_ context.Context, id string,
) (*types.Knowledge, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return doc, nil
}

func (s *folderStubKnowledgeService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, kbID string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	s.lastFilter = filter
	s.listCalls++
	rows := []*types.Knowledge{}
	for _, doc := range s.docs {
		if doc.KnowledgeBaseID != kbID {
			continue
		}
		if filter.Keyword != "" && !strings.Contains(strings.ToLower(doc.Title), strings.ToLower(filter.Keyword)) {
			continue
		}
		switch filter.FolderScope {
		case types.FolderScopeExact:
			if doc.FolderPath != filter.FolderPath {
				continue
			}
		case types.FolderScopeSubtree:
			if filter.FolderPath != "" && doc.FolderPath != filter.FolderPath &&
				!strings.HasPrefix(doc.FolderPath, filter.FolderPath+"/") {
				continue
			}
		}
		rows = append(rows, doc)
	}
	slices.SortFunc(rows, func(a, b *types.Knowledge) int { return strings.Compare(a.ID, b.ID) })
	return types.NewPageResult(int64(len(rows)), page, rows), nil
}

func (s *folderStubKnowledgeService) MoveKnowledgeToFolder(
	_ context.Context, kbID string, ids []string, folderPath string,
) (int64, error) {
	s.moves = append(s.moves, folderMoveCall{
		kbID: kbID, ids: append([]string(nil), ids...), folderPath: folderPath,
	})
	var affected int64
	for _, id := range ids {
		if doc, ok := s.docs[id]; ok && doc.KnowledgeBaseID == kbID {
			doc.FolderPath = types.NormalizeKnowledgeFolderPath(folderPath)
			affected++
		}
	}
	return affected, nil
}

func (s *folderStubKnowledgeService) CreateKnowledgeFromManual(
	_ context.Context, kbID string, payload *types.ManualKnowledgePayload, _ string,
) (*types.Knowledge, error) {
	s.created++
	doc := &types.Knowledge{
		ID: "doc-new", TenantID: 1, KnowledgeBaseID: kbID, Title: payload.Title,
		Type: types.KnowledgeTypeManual, FileType: types.KnowledgeTypeManual,
	}
	s.docs[doc.ID] = doc
	return doc, nil
}

func (s *folderStubKnowledgeService) UpdateManualKnowledge(
	_ context.Context, knowledgeID string, payload *types.ManualKnowledgePayload,
) (*types.Knowledge, error) {
	s.updates++
	doc, ok := s.docs[knowledgeID]
	if !ok {
		return nil, errors.New("not found")
	}
	doc.Title = payload.Title
	return doc, nil
}

func newDocumentFolderFixture(t *testing.T) (*folderStubKnowledgeService, *gin.Engine) {
	t.Helper()
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 1}
	docs := map[string]*types.Knowledge{
		"doc-root":    {ID: "doc-root", TenantID: 1, KnowledgeBaseID: kb.ID, Title: "Root"},
		"doc-docs":    {ID: "doc-docs", TenantID: 1, KnowledgeBaseID: kb.ID, Title: "Docs", FolderPath: "docs"},
		"doc-1":       {ID: "doc-1", TenantID: 1, KnowledgeBaseID: kb.ID, Title: "Spec", FolderPath: "docs/spec"},
		"doc-archive": {ID: "doc-archive", TenantID: 1, KnowledgeBaseID: kb.ID, Title: "Archive", FolderPath: "archive"},
	}
	stub := &folderStubKnowledgeService{docs: docs}
	chunkRepo := &mcpReadChunkRepo{chunks: []*types.Chunk{{
		ID: "chunk-1", TenantID: 1, KnowledgeID: "doc-1", KnowledgeBaseID: kb.ID,
		ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "spec content",
	}}}
	srv := NewServer(
		&stubKBService{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}},
		stub,
		&mcpReadChunkService{repo: chunkRepo},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	ep := &types.MCPEndpoint{
		ID: "ep-1", TenantID: 1, Enabled: true, KnowledgeBaseIDs: types.StringArray{kb.ID},
		Tools: types.StringArray{
			types.MCPEndpointToolListDocuments, types.MCPEndpointToolReadDocument,
			types.MCPEndpointToolAddDocument, types.MCPEndpointToolUpdateDocument,
			types.MCPEndpointToolMoveDocument,
		},
	}
	r := gin.New()
	r.POST("/mcp/:endpoint_id", func(c *gin.Context) {
		c.Request = c.Request.WithContext(mcpCallContext(1, ep))
		c.Next()
	}, gin.WrapH(srv.Handler()))
	return stub, r
}

func callMCPDocumentTool(
	t *testing.T, r *gin.Engine, name string, args map[string]any,
) (map[string]any, bool, string) {
	t.Helper()
	resp := rpc(t, r, "tools/call", map[string]any{"name": name, "arguments": args})
	raw, err := json.Marshal(resp["result"])
	require.NoError(t, err)
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent map[string]any `json:"structuredContent"`
	}
	require.NoError(t, json.Unmarshal(raw, &result))
	text := ""
	if len(result.Content) > 0 {
		text = result.Content[0].Text
	}
	return result.StructuredContent, result.IsError, text
}

func resultDocuments(t *testing.T, structured map[string]any) []map[string]any {
	t.Helper()
	raw, err := json.Marshal(structured["documents"])
	require.NoError(t, err)
	var docs []map[string]any
	require.NoError(t, json.Unmarshal(raw, &docs))
	return docs
}

func TestMCPListDocumentsFolderFilter(t *testing.T) {
	stub, r := newDocumentFolderFixture(t)

	structured, isErr, text := callMCPDocumentTool(t, r, types.MCPEndpointToolListDocuments, map[string]any{
		"knowledge_base_id": "kb-1",
	})
	require.False(t, isErr, text)
	require.Equal(t, types.FolderScopeAny, stub.lastFilter.FolderScope)
	require.Len(t, resultDocuments(t, structured), 4, "omitted folder_path keeps the flat whole-base listing")

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolListDocuments, map[string]any{
		"knowledge_base_id": "kb-1", "folder_path": "",
	})
	require.False(t, isErr, text)
	require.Equal(t, types.FolderScopeExact, stub.lastFilter.FolderScope)
	require.Equal(t, "", stub.lastFilter.FolderPath)
	docs := resultDocuments(t, structured)
	require.Len(t, docs, 1)
	require.Equal(t, "doc-root", docs[0]["id"])
	_, hasFolder := docs[0]["folder_path"]
	require.False(t, hasFolder, "root documents keep the old response shape")

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolListDocuments, map[string]any{
		"knowledge_base_id": "kb-1", "folder_path": " docs ",
	})
	require.False(t, isErr, text)
	require.Equal(t, types.FolderScopeExact, stub.lastFilter.FolderScope)
	require.Equal(t, "docs", stub.lastFilter.FolderPath)
	docs = resultDocuments(t, structured)
	require.Len(t, docs, 1)
	require.Equal(t, "doc-docs", docs[0]["id"])
	require.Equal(t, "docs", docs[0]["folder_path"])

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolListDocuments, map[string]any{
		"knowledge_base_id": "kb-1", "folder_path": "docs", "folder_recursive": true,
	})
	require.False(t, isErr, text)
	require.Equal(t, types.FolderScopeSubtree, stub.lastFilter.FolderScope)
	docs = resultDocuments(t, structured)
	require.Len(t, docs, 2)
	require.Equal(t, "doc-1", docs[0]["id"])
	require.Equal(t, "doc-docs", docs[1]["id"])
	require.Equal(t, "docs/spec", docs[0]["folder_path"])

	_, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolListDocuments, map[string]any{
		"knowledge_base_id": "kb-1", "folder_path": 12,
	})
	require.True(t, isErr)
	require.Contains(t, text, "folder_path must be a string")
}

func TestMCPReadDocumentReturnsFolderPath(t *testing.T) {
	_, r := newDocumentFolderFixture(t)
	structured, isErr, text := callMCPDocumentTool(t, r, types.MCPEndpointToolReadDocument, map[string]any{
		"knowledge_id": "doc-1",
	})
	require.False(t, isErr, text)
	doc, ok := structured["document"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "docs/spec", doc["folder_path"])
}

func TestMCPAddDocumentFolderPath(t *testing.T) {
	stub, r := newDocumentFolderFixture(t)

	structured, isErr, text := callMCPDocumentTool(t, r, types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1", "title": "Probe", "content": "# Probe", "folder_path": " a//b/ ",
	})
	require.False(t, isErr, text)
	require.Len(t, stub.moves, 1)
	require.Equal(t, "kb-1", stub.moves[0].kbID)
	require.Equal(t, []string{"doc-new"}, stub.moves[0].ids)
	require.Equal(t, "a/b", stub.moves[0].folderPath)
	doc := structured["document"].(map[string]any)
	require.Equal(t, "a/b", doc["folder_path"])

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1", "title": "Plain", "content": "# Plain",
	})
	require.False(t, isErr, text)
	require.Len(t, stub.moves, 1, "omitted folder_path must not move the new document")
	_, hasFolder := structured["document"].(map[string]any)["folder_path"]
	require.False(t, hasFolder)

	_, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1", "title": "Bad", "content": "# Bad", "folder_path": "a\x01b",
	})
	require.True(t, isErr)
	require.Contains(t, text, "folder_path contains invalid characters")
	require.Len(t, stub.moves, 1, "an invalid folder_path must be rejected before creating the document")
	require.Equal(t, 2, stub.created)
}

func TestMCPUpdateDocumentFolderPath(t *testing.T) {
	stub, r := newDocumentFolderFixture(t)

	structured, isErr, text := callMCPDocumentTool(t, r, types.MCPEndpointToolUpdateDocument, map[string]any{
		"knowledge_id": "doc-docs", "content": "# Updated",
	})
	require.False(t, isErr, text)
	require.Empty(t, stub.moves, "omitted folder_path must leave the folder unchanged")
	doc := structured["document"].(map[string]any)
	require.Equal(t, "docs", doc["folder_path"])

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolUpdateDocument, map[string]any{
		"knowledge_id": "doc-docs", "content": "# Updated", "folder_path": "archive/2026",
	})
	require.False(t, isErr, text)
	require.Len(t, stub.moves, 1)
	require.Equal(t, "archive/2026", stub.moves[0].folderPath)
	doc = structured["document"].(map[string]any)
	require.Equal(t, "archive/2026", doc["folder_path"])

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolUpdateDocument, map[string]any{
		"knowledge_id": "doc-docs", "content": "# Updated", "folder_path": "",
	})
	require.False(t, isErr, text)
	require.Len(t, stub.moves, 2)
	require.Equal(t, "", stub.moves[1].folderPath, "an explicit empty folder_path moves the document to the root")
	_, hasFolder := structured["document"].(map[string]any)["folder_path"]
	require.False(t, hasFolder)
}

func TestMCPMoveDocument(t *testing.T) {
	stub, r := newDocumentFolderFixture(t)

	structured, isErr, text := callMCPDocumentTool(t, r, types.MCPEndpointToolMoveDocument, map[string]any{
		"knowledge_id": "doc-root", "folder_path": "docs/spec",
	})
	require.False(t, isErr, text)
	require.Len(t, stub.moves, 1)
	require.Equal(t, "kb-1", stub.moves[0].kbID)
	require.Equal(t, []string{"doc-root"}, stub.moves[0].ids)
	require.Equal(t, "docs/spec", stub.moves[0].folderPath)
	require.Zero(t, stub.updates, "moving must not rewrite or re-index the document")
	doc := structured["document"].(map[string]any)
	require.Equal(t, "docs/spec", doc["folder_path"])
	require.Contains(t, structured["note"], "not re-parsed")

	structured, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolMoveDocument, map[string]any{
		"knowledge_id": "doc-root",
	})
	require.False(t, isErr, text)
	require.Len(t, stub.moves, 2)
	require.Equal(t, "", stub.moves[1].folderPath, "omitted folder_path moves the document to the root")
	_, hasFolder := structured["document"].(map[string]any)["folder_path"]
	require.False(t, hasFolder)

	_, isErr, text = callMCPDocumentTool(t, r, types.MCPEndpointToolMoveDocument, map[string]any{
		"knowledge_id": "doc-missing", "folder_path": "docs",
	})
	require.True(t, isErr)
	require.Contains(t, text, "was not found")
}

func TestMCPDocumentFolderToolSchemas(t *testing.T) {
	cases := []struct {
		tool     string
		schema   map[string]any
		required []string
	}{
		{types.MCPEndpointToolAddDocument, addDocumentTool().InputSchema.Properties,
			[]string{"knowledge_base_id", "title"}},
		{types.MCPEndpointToolUpdateDocument, updateDocumentTool().InputSchema.Properties,
			[]string{"knowledge_id", "content"}},
		{types.MCPEndpointToolListDocuments, listDocumentsTool().InputSchema.Properties,
			[]string{"knowledge_base_id"}},
		{types.MCPEndpointToolMoveDocument, moveDocumentTool().InputSchema.Properties,
			[]string{"knowledge_id"}},
	}
	for _, tc := range cases {
		if _, ok := tc.schema["folder_path"]; !ok {
			t.Fatalf("%s must expose folder_path", tc.tool)
		}
	}
	if _, ok := listDocumentsTool().InputSchema.Properties["folder_recursive"]; !ok {
		t.Fatal("list_documents must expose folder_recursive")
	}
	for _, tc := range []struct {
		tool     string
		required []string
	}{
		{types.MCPEndpointToolAddDocument, addDocumentTool().InputSchema.Required},
		{types.MCPEndpointToolUpdateDocument, updateDocumentTool().InputSchema.Required},
		{types.MCPEndpointToolListDocuments, listDocumentsTool().InputSchema.Required},
		{types.MCPEndpointToolMoveDocument, moveDocumentTool().InputSchema.Required},
	} {
		if slices.Contains(tc.required, "folder_path") {
			t.Fatalf("%s must keep folder_path optional", tc.tool)
		}
		if slices.Contains(tc.required, "folder_recursive") {
			t.Fatalf("%s must keep folder_recursive optional", tc.tool)
		}
	}
	if !slices.Contains(moveDocumentTool().InputSchema.Required, "knowledge_id") {
		t.Fatal("move_document must require knowledge_id")
	}
}
