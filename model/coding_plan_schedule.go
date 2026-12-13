package model

import (
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	codingPlanSchedulingOption = "CodingPlanSchedulingEnabled"
	codingPlanGroupScopeOption = "CodingPlanSchedulingGroupScoped"
)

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
	quotas    map[int]codingPlanQuota
	blocked   map[int]bool
	channels  map[int]string
	globalIDs []int
}

var codingPlanScheduleReload sync.Mutex
var codingPlanScheduleCache atomic.Pointer[codingPlanSchedule]

func CodingPlanSchedulingEnabled() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[codingPlanSchedulingOption] == "true"
}

func CodingPlanSchedulingGroupScoped() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[codingPlanGroupScopeOption] == "true"
}

func SetCodingPlanSchedulingEnabled(enabled bool) error {
	return SetCodingPlanSchedulingSettings(enabled, nil)
}

func SetCodingPlanSchedulingSettings(enabled bool, groupScoped *bool) error {
	if enabled {
		if err := reloadCodingPlanSchedule(); err != nil {
			return err
		}
	}
	values := map[string]string{codingPlanSchedulingOption: strconv.FormatBool(enabled)}
	if groupScoped != nil {
		values[codingPlanGroupScopeOption] = strconv.FormatBool(*groupScoped)
	}
	return UpdateOptionsBulk(values)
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

// Keep half units until comparable accounts have been considered for a top-up.
func dynamicHalfWeights(base int, duration, remaining time.Duration) int {
	return int(2 * time.Duration(base) * duration / max(remaining, 24*time.Hour))
}

func (d codingPlanDecision) rounded(usageGap float64) codingPlanDecision {
	if d.halfWeights%2 != 0 && usageGap >= 20 {
		d.supplement = true
		d.halfWeights++
	}
	d.halfWeights -= d.halfWeights % 2
	return d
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
		return codingPlanDecision{halfWeights: dynamicHalfWeights(4, duration, remaining), reason: codingPlanAutomatic}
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
		var gap float64
		if used, exists := mostUsed[key]; exists && decision.halfWeights > 0 &&
			quota.window.ResetsAt.Sub(now) <= codingPlanWindowDuration(quota.window.Key)/5 {
			gap = used - *quota.window.UsedPercent
		}
		decisions[id] = decision.rounded(gap)
	}
	return decisions
}

func (s *codingPlanSchedule) routingDecisions(candidates []int, now time.Time) map[int]codingPlanDecision {
	if CodingPlanSchedulingGroupScoped() {
		return s.decisions(candidates, now)
	}
	return s.decisions(slices.Concat(s.globalIDs, candidates), now)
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
