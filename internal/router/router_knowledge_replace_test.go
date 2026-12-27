package router

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func (s *reparseRouteKnowledge) ReplaceKnowledgeFile(
	ctx context.Context,
	id string,
	_ *multipart.FileHeader,
	_ string,
	_ map[string]string,
) (*types.Knowledge, error) {
	return s.GetKnowledgeByIDOnly(ctx, id)
}

func replaceRouteRequest(t *testing.T, path string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "replacement.md")
	require.NoError(t, err)
	_, err = part.Write([]byte("replacement"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestKnowledgeReplaceFileRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		role       types.TenantRole
		status     int
	}{
		{name: "canonical", path: "/knowledge/doc/replace-file", status: http.StatusOK},
		{name: "scoped", path: "/knowledge-bases/kb/knowledge/doc/replace-file", status: http.StatusOK},
		{name: "scoped wrong kb", path: "/knowledge-bases/kb/knowledge/foreign/replace-file", status: http.StatusBadRequest},
		{
			name:   "viewer forbidden",
			path:   "/knowledge-bases/kb/knowledge/doc/replace-file",
			role:   types.TenantRoleViewer,
			status: http.StatusForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			enabled := true
			cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
			kg, kb, queue := &reparseRouteKnowledge{}, &reparseRouteKB{}, &reparseRouteQueue{}
			h := handler.NewKnowledgeHandler(cfg, kg, kb, nil, nil, nil, nil, nil, queue, nil, nil)
			kbHandler := handler.NewKnowledgeBaseHandler(cfg, kb, kg, nil, nil, queue, nil, nil, nil, nil, nil)
			guards := newRBACGuards(cfg, kbHandler, nil, h, nil, nil, kb, kg, nil, nil, nil)
			role := tc.role
			if role == "" {
				role = types.TenantRoleContributor
			}
			r := gin.New()
			r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
				ctx := types.WithCaller(c.Request.Context(), types.Caller{TenantID: 7, UserID: "user", Role: role})
				c.Request = c.Request.WithContext(types.WithExecutionTenant(ctx, 7))
				c.Set(types.TenantIDContextKey.String(), uint64(7))
				c.Next()
			})
			v1 := r.Group("/api/v1", guards.apiKeyAuthorizer.Middleware())
			RegisterKnowledgeRoutes(v1, h, guards)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, replaceRouteRequest(t, "/api/v1"+tc.path))
			require.Equal(t, tc.status, w.Code, "body=%s", w.Body.String())
		})
	}
}
