package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

func tenantPolicyErrorCapture() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if len(c.Errors) == 0 {
			return
		}
		if appErr, ok := c.Errors.Last().Err.(*apperrors.AppError); ok {
			c.JSON(appErr.HTTPCode, gin.H{"error": appErr})
		}
	}
}

type tenantPolicySettingService struct {
	interfaces.SystemSettingService
	enabled bool
}

func (s *tenantPolicySettingService) GetBool(context.Context, string, string, bool) bool {
	return s.enabled
}

func (s *tenantPolicySettingService) GetString(_ context.Context, _ string, _ string, def string) string {
	return def
}

func (s *tenantPolicySettingService) GetInt(_ context.Context, _ string, _ string, def int64) int64 {
	return def
}

type tenantPolicyUserService struct {
	interfaces.UserService
	user *types.User
}

func (s *tenantPolicyUserService) GetCurrentUser(context.Context) (*types.User, error) {
	return s.user, nil
}

func (s *tenantPolicyUserService) BuildLoginMemberships(context.Context, *types.User, *types.Tenant) []types.Membership {
	return []types.Membership{}
}

type tenantPolicyTenantService struct {
	interfaces.TenantService
	createCalls int
	created     types.Tenant
}

func (s *tenantPolicyTenantService) CreateTenant(_ context.Context, tenant *types.Tenant) (*types.Tenant, error) {
	s.createCalls++
	s.created = *tenant
	tenant.ID = 99
	return tenant, nil
}

type tenantPolicyMemberService struct {
	interfaces.TenantMemberService
	members     []*types.TenantMember
	owner       *types.TenantMember
	ensureCalls int
}

func (s *tenantPolicyMemberService) ListByUser(context.Context, string) ([]*types.TenantMember, error) {
	return s.members, nil
}

func (s *tenantPolicyMemberService) EnsureOwner(
	_ context.Context, userID string, tenantID uint64,
) (*types.TenantMember, error) {
	s.ensureCalls++
	s.owner = &types.TenantMember{UserID: userID, TenantID: tenantID, Role: types.TenantRoleOwner}
	s.members = append(s.members, s.owner)
	return s.owner, nil
}

func TestCreateTenantSystemAdminWhenSelfServiceDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name  string
		owned int
	}{
		{"creates_with_full_payload", 0},
		{"exempt_from_self_service_quota", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenants := &tenantPolicyTenantService{}
			members := &tenantPolicyMemberService{}
			for range tc.owned {
				members.members = append(members.members, &types.TenantMember{Role: types.TenantRoleOwner})
			}
			h := &TenantHandler{
				service: tenants,
				userService: &tenantPolicyUserService{user: &types.User{
					ID: "system-admin", TenantID: 1, IsSystemAdmin: true,
				}},
				memberService:    members,
				config:           &config.Config{Tenant: &config.TenantConfig{}},
				systemSettingSvc: &tenantPolicySettingService{enabled: false},
			}
			r := gin.New()
			r.Use(tenantPolicyErrorCapture())
			r.POST("/tenants", h.CreateTenant)
			w := httptest.NewRecorder()
			// System administrators use the catalog-management create path,
			// accepting the full Tenant payload like cross-tenant superusers.
			req := httptest.NewRequest(http.MethodPost, "/tenants", strings.NewReader(
				`{"id":123,"name":"admin-created","storage_quota":123,"status":"suspended"}`))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)

			if w.Code != http.StatusCreated {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if tenants.createCalls != 1 || members.ensureCalls != 1 {
				t.Fatalf("createCalls=%d ensureCalls=%d, want 1/1", tenants.createCalls, members.ensureCalls)
			}
			if tenants.created.Name != "admin-created" || tenants.created.ID != 0 ||
				tenants.created.StorageQuota != 123 || tenants.created.Status != "suspended" {
				t.Fatalf("system admin should use the catalog payload path: %+v", tenants.created)
			}
			if members.owner == nil || members.owner.UserID != "system-admin" ||
				members.owner.TenantID != 99 || members.owner.Role != types.TenantRoleOwner {
				t.Fatalf("unexpected owner membership: %+v", members.owner)
			}
		})
	}
}

func TestCreateTenantRejectsRegularUserWhenSelfServiceDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tenants := &tenantPolicyTenantService{}
	h := &TenantHandler{
		service:          tenants,
		userService:      &tenantPolicyUserService{user: &types.User{ID: "regular-user"}},
		config:           &config.Config{Tenant: &config.TenantConfig{}},
		systemSettingSvc: &tenantPolicySettingService{enabled: false},
	}
	r := gin.New()
	r.Use(tenantPolicyErrorCapture())
	r.POST("/tenants", h.CreateTenant)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/tenants", bytes.NewBufferString(`{"name":"blocked"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if tenants.createCalls != 0 {
		t.Fatalf("CreateTenant called %d times, want 0", tenants.createCalls)
	}
	if !strings.Contains(w.Body.String(), `"code":2005`) {
		t.Fatalf("response missing typed disabled code: %s", w.Body.String())
	}
}

func TestCreateTenantAllowsCrossTenantSuperuserWhenSelfServiceDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tenants := &tenantPolicyTenantService{}
	h := &TenantHandler{
		service: tenants,
		userService: &tenantPolicyUserService{user: &types.User{
			ID:                  "super-user",
			TenantID:            1,
			CanAccessAllTenants: true,
		}},
		config:           &config.Config{Tenant: &config.TenantConfig{}},
		systemSettingSvc: &tenantPolicySettingService{enabled: false},
	}
	r := gin.New()
	r.Use(errorCapture())
	r.POST("/tenants", h.CreateTenant)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/tenants", bytes.NewBufferString(`{"name":"admin-created"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if tenants.createCalls != 1 {
		t.Fatalf("CreateTenant called %d times, want 1", tenants.createCalls)
	}
}

func TestAuthMeProjectsTenantCreationCapability(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &AuthHandler{
		userService: &tenantPolicyUserService{user: &types.User{
			ID:       "tenantless-user",
			Username: "tenantless",
			Email:    "tenantless@example.com",
		}},
		configInfo:       &config.Config{Tenant: &config.TenantConfig{}},
		systemSettingSvc: &tenantPolicySettingService{enabled: false},
	}
	r := gin.New()
	r.GET("/auth/me", h.GetCurrentUser)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth/me", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"can_create_tenant":false`) {
		t.Fatalf("response missing capability: %s", w.Body.String())
	}
}

func TestAuthMeProjectsSystemAdminCreationCapabilityWhenSelfServiceDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &AuthHandler{
		userService: &tenantPolicyUserService{user: &types.User{
			ID:            "system-admin",
			Username:      "admin",
			Email:         "admin@example.com",
			IsSystemAdmin: true,
		}},
		configInfo:       &config.Config{Tenant: &config.TenantConfig{}},
		systemSettingSvc: &tenantPolicySettingService{enabled: false},
	}
	r := gin.New()
	r.GET("/auth/me", h.GetCurrentUser)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth/me", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"can_create_tenant":true`) {
		t.Fatalf("system admin should retain workspace creation capability: %s", body)
	}
	if !strings.Contains(body, `"can_access_all_tenants":false`) {
		t.Fatalf("system admin must not gain cross-tenant data access: %s", body)
	}
}
