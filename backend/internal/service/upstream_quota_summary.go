package service

import (
	"context"
	"math"
	"time"
)

// UpstreamQuotaWindow 是一个分组内上游订阅账号在某个窗口的额度汇总。
// 只含匿名聚合值，不携带任何账号标识，可以返回给 API Key 持有者。
type UpstreamQuotaWindow struct {
	Window      string     // "5h" 或 "7d"
	UsedPercent float64    // 各账号使用率的平均值，0-100
	WindowStart *time.Time // 由 ResetAt 反推；无重置时间时为 nil
	ResetAt     *time.Time // 各账号中最早的重置时间
}

// GetUpstreamQuotaWindows 汇总该 Key 可用的 Anthropic OAuth / Setup Token 账号的 5h、7d 额度。
// 账号范围与调度一致：通常为 Key 所在分组；简易模式共享账号池时忽略分组，取全部账号。
// 只读取网关转发时记录的被动采样数据，不会请求上游。
func (s *GatewayService) GetUpstreamQuotaWindows(ctx context.Context, groupID *int64) ([]UpstreamQuotaWindow, error) {
	sharedPool := s.cfg.UsesSharedSimpleModePool()
	if sharedPool {
		groupID = nil
	} else if groupID == nil {
		return nil, nil
	}
	// 这里必须忽略限流等临时状态：额度耗尽的账号会被标记为限流，
	// 若沿用调度查询将其排除，汇总会在额度最紧张时反而显示充足。
	accounts, err := s.accountRepo.ListModelAvailabilityCandidates(ctx, groupID, []string{PlatformAnthropic}, sharedPool)
	if err != nil {
		return nil, err
	}
	return summarizeUpstreamQuota(accounts, time.Now()), nil
}

func summarizeUpstreamQuota(accounts []Account, now time.Time) []UpstreamQuotaWindow {
	fiveHour := upstreamQuotaAccumulator{window: "5h", duration: 5 * time.Hour}
	sevenDay := upstreamQuotaAccumulator{window: "7d", duration: 7 * 24 * time.Hour}
	usageService := &AccountUsageService{} // estimateSetupTokenUsage 不依赖任何服务状态

	for i := range accounts {
		account := &accounts[i]
		if !supportsAnthropicPassiveUsage(account) {
			continue
		}
		// 没有窗口记录表示从未采样，使用率未知，不能当作 0 计入平均。
		if account.SessionWindowEnd != nil {
			fiveHour.add(usageService.estimateSetupTokenUsage(account).FiveHour, now)
		}
		sevenDay.add(buildPassiveUsageWindow(account.Extra, "passive_usage_7d_utilization", "passive_usage_7d_reset"), now)
	}

	out := make([]UpstreamQuotaWindow, 0, 2)
	for _, acc := range []*upstreamQuotaAccumulator{&fiveHour, &sevenDay} {
		if acc.count > 0 {
			out = append(out, acc.result())
		}
	}
	return out
}

type upstreamQuotaAccumulator struct {
	window   string
	duration time.Duration
	total    float64
	count    int
	resetAt  *time.Time
}

func (a *upstreamQuotaAccumulator) add(progress *UsageProgress, now time.Time) {
	if progress == nil {
		return
	}
	a.count++
	if progress.ResetsAt != nil && !now.Before(*progress.ResetsAt) {
		return // 窗口已过期，额度已重置，按 0 计入
	}
	a.total += math.Min(100, math.Max(0, progress.Utilization))
	if progress.ResetsAt != nil && (a.resetAt == nil || progress.ResetsAt.Before(*a.resetAt)) {
		a.resetAt = progress.ResetsAt
	}
}

func (a *upstreamQuotaAccumulator) result() UpstreamQuotaWindow {
	out := UpstreamQuotaWindow{
		Window:      a.window,
		UsedPercent: math.Round(a.total/float64(a.count)*100) / 100,
		ResetAt:     a.resetAt,
	}
	if a.resetAt != nil {
		start := a.resetAt.Add(-a.duration)
		out.WindowStart = &start
	}
	return out
}
