package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func upstreamQuotaTestAccount(sessionEnd *time.Time, util5h, util7d float64, reset7d time.Time) Account {
	return Account{
		Platform:         PlatformAnthropic,
		Type:             AccountTypeOAuth,
		SessionWindowEnd: sessionEnd,
		Extra: map[string]any{
			"session_window_utilization":   util5h,
			"passive_usage_7d_utilization": util7d,
			"passive_usage_7d_reset":       float64(reset7d.Unix()),
		},
	}
}

func TestSummarizeUpstreamQuotaAveragesAccounts(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	early, late := now.Add(time.Hour), now.Add(3*time.Hour)
	reset7d := now.Add(48 * time.Hour)

	exhausted := upstreamQuotaTestAccount(&late, 1.2, 0.5, reset7d.Add(time.Hour)) // 超过 100% 时封顶
	exhausted.Type = AccountTypeSetupToken

	windows := summarizeUpstreamQuota([]Account{
		upstreamQuotaTestAccount(&early, 0.2, 0.1, reset7d),
		exhausted,
		{Platform: PlatformAnthropic, Type: AccountTypeAPIKey, SessionWindowEnd: &early},
		{Platform: PlatformAnthropic, Type: AccountTypeOAuth}, // 从未采样，不计入平均
	}, now)

	require.Len(t, windows, 2)
	require.Equal(t, "5h", windows[0].Window)
	require.InDelta(t, 60, windows[0].UsedPercent, 0.001)
	require.True(t, early.Equal(*windows[0].ResetAt))
	require.True(t, early.Add(-5*time.Hour).Equal(*windows[0].WindowStart))
	require.Equal(t, "7d", windows[1].Window)
	require.InDelta(t, 30, windows[1].UsedPercent, 0.001)
	require.True(t, reset7d.Equal(*windows[1].ResetAt))
	require.True(t, reset7d.Add(-7*24*time.Hour).Equal(*windows[1].WindowStart))
}

func TestSummarizeUpstreamQuotaExpiredWindowsCountAsUnused(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	past := now.Add(-time.Minute)

	windows := summarizeUpstreamQuota([]Account{upstreamQuotaTestAccount(&past, 0.9, 0.9, past)}, now)

	require.Len(t, windows, 2)
	for _, w := range windows {
		require.Zero(t, w.UsedPercent)
		require.Nil(t, w.ResetAt)
		require.Nil(t, w.WindowStart)
	}
}

func TestSummarizeUpstreamQuotaWithoutSamples(t *testing.T) {
	require.Empty(t, summarizeUpstreamQuota(nil, time.Now()))
	require.Empty(t, summarizeUpstreamQuota([]Account{{Platform: PlatformAnthropic, Type: AccountTypeOAuth}}, time.Now()))
}

func TestAPIKeyAuthSnapshotKeepsShowUpstreamQuota(t *testing.T) {
	svc := &APIKeyService{}
	snapshot := svc.snapshotFromAPIKey(context.Background(), &APIKey{ID: 1, User: &User{ID: 2}, ShowUpstreamQuota: true})
	require.NotNil(t, snapshot)
	require.True(t, svc.snapshotToAPIKey("k", snapshot).ShowUpstreamQuota)
}

type upstreamQuotaAccountRepoStub struct {
	AccountRepository
	called         bool
	groupID        *int64
	includeGrouped bool
}

func (r *upstreamQuotaAccountRepoStub) ListModelAvailabilityCandidates(_ context.Context, groupID *int64, _ []string, includeGrouped bool) ([]Account, error) {
	r.called, r.groupID, r.includeGrouped = true, groupID, includeGrouped
	return nil, nil
}

func TestGetUpstreamQuotaWindowsMatchesSchedulingPool(t *testing.T) {
	groupID := int64(7)
	shared := &config.Config{RunMode: config.RunModeSimple}
	isolated := &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}}
	standard := &config.Config{RunMode: config.RunModeStandard}

	for _, tc := range []struct {
		name        string
		cfg         *config.Config
		groupID     *int64
		wantCalled  bool
		wantGroupID *int64
		wantGrouped bool
	}{
		{"standard uses key group", standard, &groupID, true, &groupID, false},
		{"standard without group", standard, nil, false, nil, false},
		{"simple shared pool ignores group", shared, &groupID, true, nil, true},
		{"simple shared pool without group", shared, nil, true, nil, true},
		{"simple isolated uses key group", isolated, &groupID, true, &groupID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &upstreamQuotaAccountRepoStub{}
			_, err := (&GatewayService{accountRepo: repo, cfg: tc.cfg}).GetUpstreamQuotaWindows(context.Background(), tc.groupID)
			require.NoError(t, err)
			require.Equal(t, tc.wantCalled, repo.called)
			require.Equal(t, tc.wantGroupID, repo.groupID)
			require.Equal(t, tc.wantGrouped, repo.includeGrouped)
		})
	}
}
