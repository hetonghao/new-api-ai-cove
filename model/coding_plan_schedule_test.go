package model

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodingPlanRoutingExcludesExhaustedChannelUntilQuotaRefresh(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}, &UpstreamSubscription{}))
	const channelID = 941
	preserveCodingPlanOption(t)
	t.Cleanup(func() { require.NoError(t, DB.Delete(&UpstreamSubscription{}, "channel_id = ?", channelID).Error) })

	insertWebSocketSelectionChannel(t, channelID, constant.ChannelTypeOpenAI, true)
	InitChannelCache()
	now := time.Now().UTC()
	previousReset := now.Add(-time.Minute)
	quota := SubscriptionQuota{Windows: []SubscriptionQuotaWindow{{
		Key: "monthly", Status: "ok", UsedPercent: common.GetPointer(100.0), ResetsAt: &previousReset,
	}}}
	encoded, err := common.Marshal(quota)
	require.NoError(t, err)
	require.NoError(t, DB.Create(&UpstreamSubscription{
		ChannelID: channelID, Platform: SubscriptionPlatformOpenCode,
		QuotaJSON: string(encoded), LastSuccessAt: now.Add(-30 * time.Minute).Unix(),
	}).Error)

	for _, enabled := range []bool{false, true} {
		require.NoError(t, SetCodingPlanSchedulingEnabled(enabled))
		for _, memoryCache := range []bool{true, false} {
			t.Run(fmt.Sprintf("enabled_%t/cache_%t", enabled, memoryCache), func(t *testing.T) {
				common.MemoryCacheEnabled = memoryCache
				channel, err := GetRandomSatisfiedChannelWithSelection("default", "gpt-5.4", 0, "/v1/responses", true, nil)
				require.NoError(t, err)
				if enabled {
					require.Nil(t, channel)
					return
				}
				require.NotNil(t, channel)
				require.Equal(t, channelID, channel.Id)
			})
		}
	}
	var subscription UpstreamSubscription
	require.NoError(t, DB.First(&subscription, "channel_id = ?", channelID).Error)
	reset := now.Add(3 * 24 * time.Hour)
	quota.Windows[0].UsedPercent, quota.Windows[0].ResetsAt = common.GetPointer(8.0), &reset
	require.NoError(t, FinishUpstreamSubscriptionRefresh(&subscription, &quota, "", 0))
	require.NoError(t, SyncCodingPlanSchedule())
	for _, memoryCache := range []bool{true, false} {
		common.MemoryCacheEnabled = memoryCache
		channel, err := GetRandomSatisfiedChannelWithSelection("default", "gpt-5.4", 0, "/v1/responses", true, nil)
		require.NoError(t, err)
		require.NotNil(t, channel)
		require.Equal(t, channelID, channel.Id)
	}
}

func preserveCodingPlanOption(t *testing.T) {
	t.Helper()
	const optionKey = "CodingPlanSchedulingEnabled"
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = make(map[string]string)
	maps.Copy(common.OptionMap, previousOptions)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		require.NoError(t, DB.Where(map[string]any{"key": []string{optionKey, codingPlanGroupScopeOption}}).Delete(&Option{}).Error)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})

}

func TestCodingPlanRoutingIncludesZeroWeightSubscriptionWithManualPeers(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}, &UpstreamSubscription{}))
	preserveCodingPlanOption(t)
	const automaticID, manualID = 951, 952
	insertWebSocketSelectionChannel(t, automaticID, constant.ChannelTypeOpenAI, true)
	insertWebSocketSelectionChannel(t, manualID, constant.ChannelTypeOpenAI, true)
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", automaticID).Update("weight", 0).Error)
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", manualID).Update("weight", 1).Error)
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", automaticID).Update("weight", 0).Error)
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", manualID).Update("weight", 1).Error)
	InitChannelCache()
	now := time.Now().UTC()
	reset := now.Add(24 * time.Hour)
	encoded, err := common.Marshal(SubscriptionQuota{Windows: []SubscriptionQuotaWindow{{
		Key: "weekly", Status: "ok", UsedPercent: common.GetPointer(20.0), ResetsAt: &reset,
	}}})
	require.NoError(t, err)
	row := UpstreamSubscription{ChannelID: automaticID, Platform: SubscriptionPlatformOpenDesign, QuotaJSON: string(encoded), LastSuccessAt: now.Unix()}
	require.NoError(t, DB.Create(&row).Error)
	t.Cleanup(func() { require.NoError(t, DB.Delete(&row).Error) })
	require.NoError(t, SetCodingPlanSchedulingEnabled(true))
	for _, memoryCache := range []bool{true, false} {
		t.Run(fmt.Sprintf("cache_%t", memoryCache), func(t *testing.T) {
			common.MemoryCacheEnabled = memoryCache
			picked := make(map[int]bool)
			for range 100 {
				channel, err := GetRandomSatisfiedChannelWithSelection("default", "gpt-5.4", 0, "/v1/responses", true, nil)
				require.NoError(t, err)
				require.NotNil(t, channel)
				picked[channel.Id] = true
				if len(picked) == 2 {
					break
				}
			}
			require.Equal(t, map[int]bool{automaticID: true, manualID: true}, picked)
		})
	}
}

func TestCodingPlanPreviewSupplementsOnlyComparableAccountsInTheirPriority(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &UpstreamSubscription{}))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&Channel{}, &Ability{}, &UpstreamSubscription{})) })
			verifyCodingPlanPreviewWeights(t)
		})
	}
}

func TestCodingPlanPreviewUsesAllSubscriptionsForGlobalTopUp(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &Option{}, &UpstreamSubscription{}))
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&Channel{}, &Ability{}, &Option{}, &UpstreamSubscription{}))
			})
			verifyCodingPlanGlobalTopUp(t)
		})
	}
}

func verifyCodingPlanGlobalTopUp(t *testing.T) {
	t.Helper()
	preserveCodingPlanOption(t)
	common.OptionMapRWMutex.Lock()
	delete(common.OptionMap, codingPlanGroupScopeOption)
	common.OptionMapRWMutex.Unlock()
	ids := []int{971, 972, 973}
	t.Cleanup(func() {
		require.NoError(t, DB.Where("channel_id IN ?", ids).Delete(&UpstreamSubscription{}).Error)
	})
	now := time.Now().UTC()
	reset := now.Add(29*time.Hour + 42*time.Minute)
	for index, used := range []float64{20, 70, 98} {
		id := ids[index]
		insertWebSocketSelectionChannel(t, id, constant.ChannelTypeOpenAI, false)
		require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", id).Update("priority", 22).Error)
		quota := SubscriptionQuota{Tier: "go", Windows: []SubscriptionQuotaWindow{{
			Key: "weekly", Status: "ok", UsedPercent: &used, LimitCredits: "1000", ResetsAt: &reset,
		}}}
		encoded, err := common.Marshal(quota)
		require.NoError(t, err)
		require.NoError(t, DB.Create(&UpstreamSubscription{
			ChannelID: id, Platform: SubscriptionPlatformOpenDesign, QuotaJSON: string(encoded), LastSuccessAt: now.Unix(),
		}).Error)
	}
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", ids[2]).Update("group", "other").Error)
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", ids[2]).Update("group", "other").Error)

	t.Run("global comparison includes another group", func(t *testing.T) {
		preview, err := PreviewCodingPlanSchedule("default", "gpt-5.4", now)
		require.NoError(t, err)
		weights := make(map[int]float64)
		for _, row := range preview.Rows {
			weights[row.ChannelID] = row.AutomaticWeight
		}
		require.Equal(t, map[int]float64{971: 23, 972: 23}, weights)
		schedule, err := readCodingPlanSchedule()
		require.NoError(t, err)
		require.Equal(t, 46, schedule.routingDecisions(ids[:2], now)[972].halfWeights)
	})
	t.Run("group comparison keeps the global list weight", func(t *testing.T) {
		common.OptionMapRWMutex.Lock()
		common.OptionMap[codingPlanGroupScopeOption] = "true"
		common.OptionMapRWMutex.Unlock()
		preview, err := PreviewCodingPlanSchedule("default", "gpt-5.4", now)
		require.NoError(t, err)
		weights := make(map[int]float64)
		for _, row := range preview.Rows {
			weights[row.ChannelID] = row.AutomaticWeight
		}
		require.Equal(t, map[int]float64{971: 23, 972: 22}, weights)
		schedule, err := readCodingPlanSchedule()
		require.NoError(t, err)
		require.Equal(t, 44, schedule.routingDecisions(ids[:2], now)[972].halfWeights)
		subscriptions, err := ListUpstreamSubscriptions()
		require.NoError(t, err)
		global := CodingPlanGlobalWeights(subscriptions, now)
		require.NotNil(t, global[972].Value)
		require.Equal(t, 23.0, *global[972].Value)
	})
	t.Run("disabled channels do not affect global top-up", func(t *testing.T) {
		require.NoError(t, DB.Model(&Channel{}).Where("id = ?", ids[2]).Update("status", 2).Error)
		subscriptions, err := ListUpstreamSubscriptions()
		require.NoError(t, err)
		global := CodingPlanGlobalWeights(subscriptions, now)
		require.NotNil(t, global[972].Value)
		require.Equal(t, 22.0, *global[972].Value)
	})
}

func TestCodingPlanGroupScopePersistsAcrossLegacyToggle(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}, &UpstreamSubscription{}))
	preserveCodingPlanOption(t)
	scoped := true
	require.NoError(t, SetCodingPlanSchedulingSettings(true, &scoped))
	require.True(t, CodingPlanSchedulingGroupScoped())
	require.NoError(t, SetCodingPlanSchedulingEnabled(false))
	require.True(t, CodingPlanSchedulingGroupScoped())
	var option Option
	require.NoError(t, DB.First(&option, &Option{Key: codingPlanGroupScopeOption}).Error)
	require.Equal(t, "true", option.Value)
}

func TestDeletingSubscriptionPublishesCodingPlanSync(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&UpstreamSubscription{}, &SystemTask{}))
	subscription := UpstreamSubscription{ChannelID: 974, Platform: SubscriptionPlatformOpenDesign, CredentialEncrypted: "fixture"}
	require.NoError(t, DB.Create(&subscription).Error)
	taskType := SyncTaskType(SyncTopicCodingPlan)
	before, err := GetLatestSystemTaskIDs([]string{taskType})
	require.NoError(t, err)
	require.NoError(t, DeleteUpstreamSubscription(subscription.ID))
	after, err := GetLatestSystemTaskIDs([]string{taskType})
	require.NoError(t, err)
	require.Greater(t, after[taskType], before[taskType])
}

func verifyCodingPlanPreviewWeights(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = make(map[string]string)
	maps.Copy(common.OptionMap, previous)
	common.OptionMap[codingPlanGroupScopeOption] = "true"
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
	now := time.Now().UTC()
	accounts := []struct {
		id             int
		priority       int64
		platform       string
		window         string
		reset          time.Duration
		used           float64
		want           float64
		wantSupplement bool
	}{
		{951, 22, SubscriptionPlatformOpenDesign, "weekly", 20 * time.Hour, 98, 28, false},
		{952, 22, SubscriptionPlatformOpenDesign, "weekly", 29*time.Hour + 42*time.Minute, 20, 23, true},
		{953, 22, SubscriptionPlatformOpenDesign, "weekly", 117*time.Hour + 56*time.Minute, 10, 5, false},
		{954, 21, SubscriptionPlatformOpenDesign, "weekly", 29*time.Hour + 42*time.Minute, 3, 22, false},
		{955, 22, SubscriptionPlatformOpenCode, "monthly", 10 * time.Hour, 3, 3, false},
		{956, 22, SubscriptionPlatformOpenDesign, "weekly", 24 * time.Hour, 20, 28, false},
		{957, 22, SubscriptionPlatformOpenDesign, "weekly", 151*time.Hour + 8*time.Minute, 1, 4, false},
		{958, 22, SubscriptionPlatformOpenDesign, "weekly", 200 * time.Hour, 1, 3, false},
	}
	for _, account := range accounts {
		insertWebSocketSelectionChannel(t, account.id, constant.ChannelTypeOpenAI, false)
		require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", account.id).Update("priority", account.priority).Error)
		reset := now.Add(account.reset)
		encoded, err := common.Marshal(SubscriptionQuota{Tier: "go", Windows: []SubscriptionQuotaWindow{{
			Key: account.window, Status: "ok", UsedPercent: &account.used, LimitCredits: "1000", ResetsAt: &reset,
		}}})
		require.NoError(t, err)
		require.NoError(t, DB.Create(&UpstreamSubscription{
			ChannelID: account.id, Platform: account.platform, QuotaJSON: string(encoded), LastSuccessAt: now.Unix(),
		}).Error)
	}
	preview, err := PreviewCodingPlanSchedule("default", "gpt-5.4", now)
	require.NoError(t, err)
	rows := make(map[int]CodingPlanSchedulePreviewRow)
	for _, row := range preview.Rows {
		rows[row.ChannelID] = row
	}
	for _, account := range accounts {
		row, ok := rows[account.id]
		require.True(t, ok, "channel %d", account.id)
		assert.Equal(t, account.want, row.AutomaticWeight, "channel %d", account.id)
		assert.Equal(t, account.wantSupplement, row.Supplement, "channel %d", account.id)
	}
}
