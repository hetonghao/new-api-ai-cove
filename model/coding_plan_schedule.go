package model

import (
	"maps"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const codingPlanSchedulingOption = "CodingPlanSchedulingEnabled"

const (
	codingPlanAutomatic  = "automatic"
	codingPlanManual     = "manual"
	codingPlanExhausted  = "exhausted"
	codingPlanIneligible = "ineligible"
)

type codingPlanQuota struct {
	reason     string
	window     SubscriptionQuotaWindow
	freshUntil time.Time
	comparison codingPlanComparison
}

type codingPlanComparison struct {
	platform string
	tier     string
	limit    string
}

type codingPlanDecision struct {
	halfWeights int
	reason      string
	supplement  bool
}

type codingPlanSchedule struct {
	quotas  map[int]codingPlanQuota
	blocked map[int]bool
}

var codingPlanScheduleReload sync.Mutex
var codingPlanScheduleCache atomic.Pointer[codingPlanSchedule]

func CodingPlanSchedulingEnabled() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[codingPlanSchedulingOption] == "true"
}

func SetCodingPlanSchedulingEnabled(enabled bool) error {
	if enabled {
		if err := reloadCodingPlanSchedule(); err != nil {
			return err
		}
	}
	return UpdateOptionsBulk(map[string]string{codingPlanSchedulingOption: strconv.FormatBool(enabled)})
}

func SyncCodingPlanSchedule() error {
	if !CodingPlanSchedulingEnabled() {
		return nil
	}
	return reloadCodingPlanSchedule()
}

func reloadCodingPlanSchedule() error {
	codingPlanScheduleReload.Lock()
	defer codingPlanScheduleReload.Unlock()
	schedule, err := readCodingPlanSchedule()
	if err != nil {
		return err
	}
	codingPlanScheduleCache.Store(schedule)
	return nil
}

func readCodingPlanSchedule() (*codingPlanSchedule, error) {
	var subscriptions []UpstreamSubscription
	if err := DB.Select("channel_id", "platform", "refresh_interval_minutes", "quota_json",
		"last_success_at", "error_code", "subscription_period_end_at", "subscription_info_last_attempt_at").
		Where("channel_id > ?", 0).Find(&subscriptions).Error; err != nil {
		return nil, err
	}
	schedule := &codingPlanSchedule{
		quotas:  make(map[int]codingPlanQuota, len(subscriptions)),
		blocked: make(map[int]bool),
	}
	for _, subscription := range subscriptions {
		if _, duplicate := schedule.quotas[subscription.ChannelID]; duplicate {
			schedule.quotas[subscription.ChannelID] = codingPlanQuota{reason: codingPlanManual}
			delete(schedule.blocked, subscription.ChannelID)
			continue
		}
		quota := codingPlanQuotaSnapshot(subscription)
		schedule.quotas[subscription.ChannelID] = quota
		if quota.reason == codingPlanExhausted || quota.reason == codingPlanIneligible {
			schedule.blocked[subscription.ChannelID] = true
		}
	}
	return schedule, nil
}

func codingPlanQuotaSnapshot(subscription UpstreamSubscription) codingPlanQuota {
	response := subscription.Response()
	result := codingPlanQuota{reason: codingPlanManual}
	if response.Quota == nil || subscription.LastSuccessAt <= 0 {
		return result
	}
	quota := response.Quota
	if quota.Eligible != nil && !*quota.Eligible {
		result.reason = codingPlanIneligible
	}
	for _, window := range quota.Windows {
		if codingPlanWindowDuration(window.Key) > codingPlanWindowDuration(result.window.Key) {
			result.window = window
		}
		if (window.UsedPercent != nil && *window.UsedPercent >= 100) ||
			(window.Status == "ok" && window.RemainingCredits == "0") ||
			(subscription.Platform == SubscriptionPlatformOpenCode && window.Status != "ok" && window.Status != "") {
			result.reason = codingPlanExhausted
		}
	}
	if result.reason != codingPlanManual || response.ErrorCode != "" {
		return result
	}
	monthlyRequired := subscription.Platform == SubscriptionPlatformOpenCode || subscription.Platform == SubscriptionPlatformCommandCode
	if monthlyRequired && result.window.Key != "monthly" {
		return result
	}
	if result.window.Status != "ok" || result.window.UsedPercent == nil || result.window.ResetsAt == nil {
		return result
	}
	result.reason = codingPlanAutomatic
	result.freshUntil = time.Unix(subscription.LastSuccessAt, 0).Add(2 * subscription.RefreshInterval())
	limit := result.window.LimitCredits
	if monthlyLimit := quota.Monthly.limit(); subscription.Platform == SubscriptionPlatformCommandCode && monthlyLimit > 0 {
		limit = strconv.FormatFloat(monthlyLimit, 'g', -1, 64)
	}
	if limit != "" || subscription.Platform == SubscriptionPlatformOpenCode {
		result.comparison = codingPlanComparison{platform: subscription.Platform, tier: quota.Tier, limit: limit}
	}
	return result
}

func codingPlanWindowDuration(key string) time.Duration {
	switch key {
	case "rolling":
		return 5 * time.Hour
	case "weekly":
		return 7 * 24 * time.Hour
	case "monthly":
		return 30 * 24 * time.Hour
	default:
		return 0
	}
}

func (q codingPlanQuota) decision(now time.Time) codingPlanDecision {
	if q.reason != codingPlanAutomatic {
		return codingPlanDecision{reason: q.reason}
	}
	remaining := q.window.ResetsAt.Sub(now)
	if remaining <= 0 || now.After(q.freshUntil) {
		return codingPlanDecision{reason: codingPlanManual}
	}
	duration := codingPlanWindowDuration(q.window.Key)
	base := 1
	switch q.window.Key {
	case "rolling":
		base = 7
	case "weekly":
		base = 4
	}
	decision := codingPlanDecision{halfWeights: base * 2, reason: codingPlanAutomatic}
	if remaining <= duration/2 {
		decision.halfWeights += 2
	}
	if remaining <= duration/5 {
		decision.halfWeights += 2
	}
	return decision
}

func (s *codingPlanSchedule) decisions(candidates []int, now time.Time) map[int]codingPlanDecision {
	type comparisonGroup struct {
		window string
		quota  codingPlanComparison
	}
	mostUsed := make(map[comparisonGroup]float64)
	decisions := make(map[int]codingPlanDecision, len(candidates))
	for _, id := range candidates {
		quota := s.quotas[id]
		decision := quota.decision(now)
		decisions[id] = decision
		if decision.halfWeights == 0 || quota.comparison.platform == "" ||
			quota.window.ResetsAt.Sub(now) > codingPlanWindowDuration(quota.window.Key)/5 {
			continue
		}
		key := comparisonGroup{window: quota.window.Key, quota: quota.comparison}
		mostUsed[key] = max(mostUsed[key], *quota.window.UsedPercent)
	}
	for id, decision := range decisions {
		quota := s.quotas[id]
		key := comparisonGroup{window: quota.window.Key, quota: quota.comparison}
		if used, exists := mostUsed[key]; exists && decision.halfWeights > 0 &&
			quota.window.ResetsAt.Sub(now) <= codingPlanWindowDuration(quota.window.Key)/5 && used-*quota.window.UsedPercent >= 20 {
			decision.halfWeights++
			decision.supplement = true
			decisions[id] = decision
		}
	}
	return decisions
}

func currentCodingPlanSchedule() *codingPlanSchedule {
	schedule := codingPlanScheduleCache.Load()
	if schedule == nil || !CodingPlanSchedulingEnabled() {
		return nil
	}
	return schedule
}

func CodingPlanChannelBlocked(channelID int) bool {
	schedule := currentCodingPlanSchedule()
	return schedule != nil && schedule.blocked[channelID]
}

func (s *codingPlanSchedule) excludeBlocked(excluded map[int]bool) map[int]bool {
	if s == nil || len(s.blocked) == 0 {
		return excluded
	}
	result := make(map[int]bool, len(excluded)+len(s.blocked))
	maps.Copy(result, excluded)
	maps.Copy(result, s.blocked)
	return result
}
