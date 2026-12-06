package model

import (
	"time"

	"github.com/QuantumNous/new-api/common"
)

func readCodingPlanSchedule() (*codingPlanSchedule, error) {
	var subscriptions []UpstreamSubscription
	if err := DB.Select("channel_id", "platform", "refresh_interval_minutes", "quota_json",
		"last_success_at", "error_code", "subscription_period_end_at", "subscription_info_last_attempt_at").
		Where("channel_id > ?", 0).Find(&subscriptions).Error; err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		ids = append(ids, subscription.ChannelID)
	}
	channels := make(map[int]string, len(ids))
	if len(ids) > 0 {
		var enabled []Channel
		if err := DB.Select("id", "name").Where("id IN ? AND status = ?", ids, common.ChannelStatusEnabled).Find(&enabled).Error; err != nil {
			return nil, err
		}
		for _, channel := range enabled {
			channels[channel.Id] = channel.Name
		}
	}
	return buildCodingPlanSchedule(subscriptions, channels), nil
}

func buildCodingPlanSchedule(subscriptions []UpstreamSubscription, channels map[int]string) *codingPlanSchedule {
	schedule := &codingPlanSchedule{
		quotas:   make(map[int]codingPlanQuota, len(subscriptions)),
		blocked:  make(map[int]bool),
		channels: channels,
	}
	for _, subscription := range subscriptions {
		if subscription.ChannelID <= 0 {
			continue
		}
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
	for id := range schedule.quotas {
		if _, enabled := channels[id]; enabled {
			schedule.globalIDs = append(schedule.globalIDs, id)
		}
	}
	return schedule
}

type CodingPlanGlobalWeight struct {
	Value      *float64 `json:"value"`
	Reason     string   `json:"reason"`
	Supplement bool     `json:"supplement"`
	Enabled    bool     `json:"enabled"`
}

func CodingPlanGlobalWeights(subscriptions []UpstreamSubscription, now time.Time) map[int]CodingPlanGlobalWeight {
	channels := make(map[int]string, len(subscriptions))
	for _, subscription := range subscriptions {
		if subscription.Channel != nil && subscription.Channel.Status == common.ChannelStatusEnabled {
			channels[subscription.ChannelID] = subscription.Channel.Name
		}
	}
	schedule := buildCodingPlanSchedule(subscriptions, channels)
	decisions := schedule.decisions(schedule.globalIDs, now)
	weights := make(map[int]CodingPlanGlobalWeight, len(decisions))
	enabled := CodingPlanSchedulingEnabled()
	for id, decision := range decisions {
		var value *float64
		if decision.reason == codingPlanAutomatic || decision.reason == codingPlanExhausted || decision.reason == codingPlanIneligible {
			weight := float64(decision.halfWeights) / 2
			value = &weight
		}
		weights[id] = CodingPlanGlobalWeight{
			Value: value, Reason: decision.reason,
			Supplement: decision.supplement, Enabled: enabled,
		}
	}
	return weights
}
