package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testDeviMonFinalFundingControlsBillingAttribution(t *testing.T) {
	const userID, tokenID, wallet, reserved = 47, 49, 10_000_000, 1_000_000
	const tokenKey = "settlement-fixture"
	for _, tc := range []struct {
		name          string
		quota         int
		fundFailed    bool
		batch         bool
		wantPairedUSD float64
	}{
		{name: "final debit succeeded", quota: 3_500_000, wantPairedUSD: 7},
		{name: "only pre-consume succeeded", quota: 3_500_000, fundFailed: true},
		{name: "zero expected quota with failed refund", fundFailed: true},
		{name: "Redis batch accepts a wallet adjustment", quota: 3_500_000, batch: true, wantPairedUSD: 7},
		{name: "Redis batch accepts an exact reservation", quota: reserved, batch: true, wantPairedUSD: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.batch {
				addr := os.Getenv("TEST_DEVIN_REDIS_ADDR")
				if addr == "" {
					t.Skip("TEST_DEVIN_REDIS_ADDR must point to a disposable local Redis server")
				}
				host, _, err := net.SplitHostPort(addr)
				require.NoError(t, err)
				require.True(t, net.ParseIP(host).IsLoopback())
				client := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
				t.Cleanup(func() { require.NoError(t, client.Close()) })
				require.NoError(t, client.Ping(t.Context()).Err())
				keys := []string{fmt.Sprintf("user:%d", userID), "token:" + common.GenerateHMAC(tokenKey)}
				count, err := client.Exists(t.Context(), keys...).Result()
				require.NoError(t, err)
				require.Zero(t, count, "Redis fixture keys must be empty")
				oldEnabled, oldClient := common.RedisEnabled, common.RDB
				common.RedisEnabled, common.RDB = true, client
				t.Cleanup(func() {
					common.RedisEnabled, common.RDB = oldEnabled, oldClient
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					require.NoError(t, client.Del(ctx, keys...).Err())
				})
			}
			oldBatch := common.BatchUpdateEnabled
			common.BatchUpdateEnabled = tc.batch
			t.Cleanup(func() { common.BatchUpdateEnabled = oldBatch })
			modelDB, logDB := model.DB, model.LOG_DB
			t.Cleanup(func() {
				require.NoError(t, logDB.Where("user_id = ?", userID).Delete(&model.Log{}).Error)
				require.NoError(t, modelDB.Unscoped().Delete(&model.Token{}, tokenID).Error)
				require.NoError(t, modelDB.Unscoped().Delete(&model.User{}, userID).Error)
				require.NoError(t, modelDB.Unscoped().Delete(&model.Channel{}, model.DeviMonRevenueChannel).Error)
			})
			seedUser(t, userID, wallet)
			seedToken(t, tokenID, userID, tokenKey, wallet)
			seedChannel(t, model.DeviMonRevenueChannel)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{
				UserId: userID, TokenId: tokenID, TokenKey: tokenKey, ForcePreConsume: true,
				UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, OriginModelName: "gpt-settlement-fixture",
				ChannelMeta: &relaycommon.ChannelMeta{ChannelId: model.DeviMonRevenueChannel},
				StartTime:   time.Now(), PriceData: types.PriceData{ModelRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
			}
			require.Nil(t, PreConsumeBilling(ctx, reserved, info))
			require.Equal(t, reserved, info.Billing.GetPreConsumedQuota())
			if tc.batch {
				quota, err := model.GetUserQuota(userID, false)
				require.NoError(t, err)
				require.Equal(t, wallet-reserved, quota)
			}
			if tc.fundFailed {
				updates := model.DB.Callback().Update()
				const failure = "test_devin_wallet_adjustment_failure"
				require.NoError(t, updates.Before("gorm:update").Register(failure, func(tx *gorm.DB) {
					values, _ := tx.Statement.Dest.(map[string]any)
					if _, adjustsWallet := values["quota"]; tx.Statement.Table == "users" && adjustsWallet {
						_ = tx.AddError(errors.New("wallet settlement unavailable"))
					}
				}))
				t.Cleanup(func() { require.NoError(t, updates.Remove(failure)) })
			}
			PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: tc.quota, TotalTokens: tc.quota}, nil)
			if tc.batch {
				require.Eventually(t, func() bool {
					quota, err := model.GetUserQuota(userID, false)
					token, tokenErr := model.GetTokenByKey(tokenKey, false)
					return err == nil && quota == wallet-tc.quota && tokenErr == nil && token.RemainQuota == wallet-tc.quota
				}, 3*time.Second, 10*time.Millisecond)
			}
			var logs []model.Log
			require.NoError(t, logDB.Where("user_id = ?", userID).Find(&logs).Error)
			require.Len(t, logs, 1)
			log := logs[0]
			require.Equal(t, model.LogTypeConsume, log.Type)
			charged := tc.quota
			if tc.fundFailed {
				charged = reserved
			}
			require.Equal(t, charged, log.Quota)
			remaining, err := model.GetUserQuota(userID, true)
			require.NoError(t, err)
			wantWallet := wallet - tc.quota
			if tc.batch {
				wantWallet = wallet
			} else if tc.fundFailed {
				wantWallet = wallet - reserved
			}
			require.Equal(t, wantWallet, remaining)
			var metadata struct {
				Admin map[string]any `json:"admin_info"`
			}
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &metadata))
			require.NotContains(t, metadata.Admin, "cpa_devin_credential_digest")
			if tc.fundFailed {
				require.Equal(t, true, metadata.Admin["cpa_devin_settlement_unconfirmed"])
				failure, ok := metadata.Admin["settlement_failure"].(map[string]any)
				require.True(t, ok)
				require.EqualValues(t, tc.quota, failure["expected_quota"])
				require.EqualValues(t, reserved, failure["pre_consumed_quota"])
				require.Equal(t, false, failure["commit_unknown"])
			} else {
				require.NotContains(t, metadata.Admin, "cpa_devin_settlement_unconfirmed")
			}

			start, end := log.CreatedAt-60, log.CreatedAt+1
			ledgerQuota, _, unconfirmed, err := model.GetDeviMonRevenueQuota(t.Context(), start, end)
			require.NoError(t, err)
			require.EqualValues(t, charged, ledgerQuota)
			require.Equal(t, tc.fundFailed, unconfirmed)
			row := model.DeviMonSettlement{StartAt: &start, EndAt: end, PoolMatched: true,
				RevenueUSD: ptrFloat(float64(ledgerQuota) / 500000), RevenueQuota: &ledgerQuota}
			prior := deviMonSettlementObservation{FullPool: true, Key: "account", DevinCredential: "paired", ObservedAtUS: start * 1e6, PlanType: "pro",
				WindowEnd: end + 3600, UsedPercent: ptrFloat(10), CreditBalance: "20"}
			next := prior
			next.ObservedAtUS, next.UsedPercent = end*1e6, ptrFloat(15)
			oldReads := []deviMonSettlementObservation{prior}
			settleDeviMonUsage(&row, oldReads, []deviMonSettlementAccount{{Closing: next}})
			estimateDeviMonInterval(t.Context(), &row, oldReads, []deviMonSettlementObservation{next})
			if tc.fundFailed {
				require.Contains(t, row.Issues, model.DeviMonIncompleteAttribution)
				require.Nil(t, row.PairedRevenueUSD)
				require.Nil(t, row.USDPerWeeklyPoint)
			} else {
				require.Equal(t, ptrFloat(tc.wantPairedUSD), row.PairedRevenueUSD)
				require.Equal(t, ptrFloat(tc.wantPairedUSD/10), row.USDPerWeeklyPoint)
			}
		})
	}
}
