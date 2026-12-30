package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/mark3labs/mcp-go/mcp"
)

// optionalStringArg returns a string argument together with whether the caller
// supplied it. Optional folder arguments use presence semantics: an explicitly
// empty folder_path means the knowledge base root and must stay distinguishable
// from an omitted argument.
func optionalStringArg(req mcp.CallToolRequest, key string) (string, bool, error) {
	raw, supplied := req.GetArguments()[key]
	if !supplied {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, fmt.Errorf("%s must be a string", key)
	}
	return value, true, nil
}

// normalizeFolderPathArg canonicalizes a client-supplied folder path with the
// same validation the upload and move paths apply, since the value ends up
// rendered as sidebar tree labels. An empty path means the knowledge base root.
func normalizeFolderPathArg(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	safe, valid := secutils.ValidateInput(trimmed)
	if !valid {
		return "", fmt.Errorf("folder_path contains invalid characters")
	}
	return types.NormalizeKnowledgeFolderPath(safe), nil
}

func addDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolAddDocument,
		mcp.WithDescription("Add a document to a knowledge base from Markdown text or from a URL. Text documents "+
			"are stored as editable Markdown pages; URLs are fetched and parsed asynchronously. Returns the new "+
			"document id."),
		mcp.WithString("knowledge_base_id", mcp.Required(), mcp.Description("Knowledge base id or exact name")),
		mcp.WithString("title", mcp.Required(), mcp.Description("Document title")),
		mcp.WithString("content", mcp.Description("Markdown content; required unless url is given")),
		mcp.WithString("url", mcp.Description("Web page or file URL to import instead of content")),
		mcp.WithBoolean("publish", mcp.Description("For text documents: publish immediately (default true) or keep "+
			"as draft")),
		mcp.WithString("folder_path", mcp.Description("Optional folder path relative to the knowledge base root, "+
			"e.g. \"docs/spec\"; intermediate folders are created on demand. Omit or pass an empty string for "+
			"the root")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func updateDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolUpdateDocument,
		mcp.WithDescription("Replace the content (and optionally the title) of a Markdown document created from "+
			"text. The document is re-indexed asynchronously."),
		mcp.WithString("knowledge_id", mcp.Required(), mcp.Description("Document id")),
		mcp.WithString("content", mcp.Required(), mcp.Description("New Markdown content")),
		mcp.WithString("title", mcp.Description("New title; keeps the current title when omitted")),
		mcp.WithBoolean("publish", mcp.Description("Publish (default true) or keep as draft")),
		mcp.WithString("folder_path", mcp.Description("Optional folder path relative to the knowledge base root; "+
			"when supplied the document is moved there (an empty string moves it to the root). Omit to keep "+
			"the current folder")),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func moveDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolMoveDocument,
		mcp.WithDescription("Move a document to a folder inside its knowledge base, or back to the root when "+
			"folder_path is empty. Folders are derived from paths, so a new path is created on demand. Only the "+
			"folder classification changes; the document is not re-parsed and its index is unaffected."),
		mcp.WithString("knowledge_id", mcp.Required(), mcp.Description("Document id")),
		mcp.WithString("folder_path", mcp.Description("Folder path relative to the knowledge base root, e.g. "+
			"\"docs/spec\"; omit or pass an empty string to move the document to the root")),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func deleteDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolDeleteDocument,
		mcp.WithDescription("Permanently delete a document and its index data from its knowledge base."),
		mcp.WithString("knowledge_id", mcp.Required(), mcp.Description("Document id")),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func manualStatus(publish bool) string {
	if publish {
		return types.ManualKnowledgeStatusPublish
	}
	return types.ManualKnowledgeStatusDraft
}

func (s *Server) handleAddDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	selector, err := req.RequireString("knowledge_base_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_base_id is required"), nil
	}
	title := strings.TrimSpace(req.GetString("title", ""))
	if title == "" {
		return mcp.NewToolResultError("title is required"), nil
	}
	content := req.GetString("content", "")
	url := strings.TrimSpace(req.GetString("url", ""))
	if strings.TrimSpace(content) == "" && url == "" {
		return mcp.NewToolResultError("either content or url is required"), nil
	}
	rawFolderPath, _, err := optionalStringArg(req, "folder_path")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	folderPath, err := normalizeFolderPathArg(rawFolderPath)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	kbs, err := s.selectKnowledgeBases(ctx, ep, []string{selector})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	kb := kbs[0]
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err := access.RequireKBWrite(ctx, kb); err != nil {
		return mcp.NewToolResultError("this endpoint is not allowed to write to knowledge base " + kb.ID), nil
	}

	var created *types.Knowledge
	if url != "" {
		created, err = s.knowledgeService.CreateKnowledgeFromURL(
			ctx, kb.ID, url, "", "", nil, title, nil, askChannel, nil,
		)
	} else {
		created, err = s.knowledgeService.CreateKnowledgeFromManual(ctx, kb.ID, &types.ManualKnowledgePayload{
			Title:   title,
			Content: content,
			Status:  manualStatus(req.GetBool("publish", true)),
			Channel: askChannel,
		}, askChannel)
	}
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to add document", err), nil
	}
	if folderPath != "" {
		if _, err := s.knowledgeService.MoveKnowledgeToFolder(ctx, kb.ID, []string{created.ID}, folderPath); err != nil {
			return mcp.NewToolResultErrorFromErr("failed to file document under folder", err), nil
		}
		created.FolderPath = folderPath
	}
	return jsonResult(map[string]any{
		"knowledge_base_id": kb.ID,
		"document":          summarizeKnowledge(created),
		"note": "Indexing runs asynchronously; the document becomes searchable once parse_status is " +
			"completed.",
	})
}

func (s *Server) handleUpdateDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	knowledgeID, err := req.RequireString("knowledge_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_id is required"), nil
	}
	content := req.GetString("content", "")
	if strings.TrimSpace(content) == "" {
		return mcp.NewToolResultError("content is required"), nil
	}
	rawFolderPath, folderSupplied, err := optionalStringArg(req, "folder_path")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	var folderPath string
	if folderSupplied {
		folderPath, err = normalizeFolderPathArg(rawFolderPath)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	existing, kb, err := s.knowledgeInScope(ctx, ep, knowledgeID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	title := strings.TrimSpace(req.GetString("title", ""))
	if title == "" {
		title = existing.Title
	}
	updated, err := s.knowledgeService.UpdateManualKnowledge(ctx, existing.ID, &types.ManualKnowledgePayload{
		Title:   title,
		Content: content,
		Status:  manualStatus(req.GetBool("publish", true)),
		Channel: askChannel,
	})
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to update document", err), nil
	}
	if folderSupplied {
		if _, err := s.knowledgeService.MoveKnowledgeToFolder(ctx, kb.ID, []string{updated.ID}, folderPath); err != nil {
			return mcp.NewToolResultErrorFromErr("failed to move document to folder", err), nil
		}
		updated.FolderPath = folderPath
	}
	return jsonResult(map[string]any{
		"document": summarizeKnowledge(updated),
		"note":     "Re-indexing runs asynchronously.",
	})
}

func (s *Server) handleMoveDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	knowledgeID, err := req.RequireString("knowledge_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_id is required"), nil
	}
	rawFolderPath, _, err := optionalStringArg(req, "folder_path")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	folderPath, err := normalizeFolderPathArg(rawFolderPath)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	existing, kb, err := s.knowledgeInScope(ctx, ep, knowledgeID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if _, err := s.knowledgeService.MoveKnowledgeToFolder(ctx, kb.ID, []string{existing.ID}, folderPath); err != nil {
		return mcp.NewToolResultErrorFromErr("failed to move document", err), nil
	}
	existing.FolderPath = folderPath
	return jsonResult(map[string]any{
		"document": summarizeKnowledge(existing),
		"note":     "Only the folder classification changed; the document was not re-parsed.",
	})
}

func (s *Server) handleDeleteDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	knowledgeID, err := req.RequireString("knowledge_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_id is required"), nil
	}
	existing, kb, err := s.knowledgeInScope(ctx, ep, knowledgeID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err := s.knowledgeService.DeleteKnowledge(ctx, existing.ID); err != nil {
		return mcp.NewToolResultErrorFromErr("failed to delete document", err), nil
	}
	return jsonResult(map[string]any{
		"deleted":      true,
		"knowledge_id": existing.ID,
		"title":        existing.Title,
	})
}
