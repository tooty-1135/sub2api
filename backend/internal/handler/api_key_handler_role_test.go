package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyResponseForRoleHidesAdminFieldFromUsers(t *testing.T) {
	key := &service.APIKey{ID: 1, ShowUpstreamQuota: true}
	for role, visible := range map[string]bool{service.RoleAdmin: true, service.RoleUser: false, "": false} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/keys", nil)
		if role != "" {
			c.Set(string(middleware.ContextKeyUserRole), role)
		}
		require.Equal(t, visible, apiKeyResponseForRole(c, key).ShowUpstreamQuota != nil, role)
	}
}
