package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUsageUnrestrictedIncludesWeeklyWindowStart(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)

	weeklyWindowStart := time.Date(2026, time.July, 13, 0, 30, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	c.Set(string(middleware.ContextKeySubscription), &service.UserSubscription{
		WeeklyWindowStart: &weeklyWindowStart,
	})

	handler := &GatewayHandler{}
	handler.usageUnrestricted(
		c,
		context.Background(),
		&service.APIKey{Group: &service.Group{
			Name:             "Weekly plan",
			SubscriptionType: service.SubscriptionTypeSubscription,
		}},
		middleware.AuthSubject{},
		nil,
		nil,
		nil,
	)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Subscription struct {
			WeeklyWindowStart *time.Time `json:"weekly_window_start"`
		} `json:"subscription"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.NotNil(t, response.Subscription.WeeklyWindowStart)
	require.True(t, weeklyWindowStart.Equal(*response.Subscription.WeeklyWindowStart))
}

type upstreamQuotaUsageResponse struct {
	RateLimits []struct {
		Window    string     `json:"window"`
		Limit     float64    `json:"limit"`
		Used      float64    `json:"used"`
		Remaining float64    `json:"remaining"`
		ResetAt   *time.Time `json:"reset_at"`
		Unit      string     `json:"unit"`
		Source    string     `json:"source"`
	} `json:"rate_limits"`
}

func TestUsageUpstreamQuotaFollowsKeySwitch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(7)
	sessionEnd := time.Now().Add(2 * time.Hour)
	handler := newGatewayModelsHandlerForTest(&gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{
		groupID: {{
			ID: 987654, Name: "secret-account", Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth,
			SessionWindowEnd: &sessionEnd,
			Extra: map[string]any{
				"email_address":                "owner@example.com",
				"session_window_utilization":   0.425,
				"passive_usage_7d_utilization": 0.18,
				"passive_usage_7d_reset":       float64(time.Now().Add(24 * time.Hour).Unix()),
			},
		}},
	}})

	for _, mode := range []string{"quota_limited", "unrestricted"} {
		for _, enabled := range []bool{true, false} {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
			key := &service.APIKey{
				GroupID:           &groupID,
				Group:             &service.Group{ID: groupID, SubscriptionType: service.SubscriptionTypeSubscription},
				ShowUpstreamQuota: enabled,
			}
			if mode == "quota_limited" {
				handler.usageQuotaLimited(c, context.Background(), key, nil, nil, nil)
			} else {
				handler.usageUnrestricted(c, context.Background(), key, middleware.AuthSubject{}, nil, nil, nil)
			}

			require.Equal(t, http.StatusOK, recorder.Code)
			body := recorder.Body.String()
			if !enabled {
				require.NotContains(t, body, "rate_limits", mode)
				continue
			}
			for _, secret := range []string{"secret-account", "987654", "owner@example.com"} {
				require.NotContains(t, body, secret, mode)
			}
			var got upstreamQuotaUsageResponse
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
			require.Len(t, got.RateLimits, 2, mode)
			require.Equal(t, "5h", got.RateLimits[0].Window)
			require.Equal(t, 100.0, got.RateLimits[0].Limit)
			require.InDelta(t, 42.5, got.RateLimits[0].Used, 0.001)
			require.InDelta(t, 57.5, got.RateLimits[0].Remaining, 0.001)
			require.NotNil(t, got.RateLimits[0].ResetAt)
			require.Equal(t, "percent", got.RateLimits[0].Unit)
			require.Equal(t, "upstream", got.RateLimits[0].Source)
			require.Equal(t, "7d", got.RateLimits[1].Window)
		}
	}
}

func TestAppendUpstreamRateLimitsKeepsKeyLimitsFirst(t *testing.T) {
	groupID := int64(7)
	sessionEnd := time.Now().Add(time.Hour)
	handler := newGatewayModelsHandlerForTest(&gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{
		groupID: {{Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, SessionWindowEnd: &sessionEnd}},
	}})
	own := gin.H{"window": "5h", "limit": 10.0}
	resp := gin.H{"rate_limits": []gin.H{own}}

	handler.appendUpstreamRateLimits(context.Background(), &service.APIKey{GroupID: &groupID, ShowUpstreamQuota: true}, resp)

	limits := resp["rate_limits"].([]gin.H)
	require.Len(t, limits, 2)
	require.Equal(t, own, limits[0])
	require.Equal(t, "upstream", limits[1]["source"])
}
