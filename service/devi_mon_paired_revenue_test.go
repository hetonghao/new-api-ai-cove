package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/cpareceipt"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testDeviMonFinalFundingControlsBillingAttribution(t *testing.T) {
	const userID, tokenID, wallet, reserved = 47, 49, 10_000_000, 1_000_000
	t.Setenv("CPA_DEVIN_ATTRIBUTION_KEY", strings.Repeat("61", 32))
	key := cpareceipt.Key()
	digest := cpareceipt.CredentialDigest(key, "0011223344556677")
	for _, tc := range []struct {
		name          string
		quota         int
		fundFailed    bool
		batch         bool
		wantPairedUSD float64
	}{
		{name: "final debit succeeded", quota: 3_500_000, wantPairedUSD: 7},
		{name: "only pre-consume succeeded", quota: 3_500_000, fundFailed: true},
		{name: "zero log quota with failed refund", fundFailed: true},
		{name: "wallet adjustment only queued", quota: 3_500_000, batch: true},
		{name: "fully prepaid with batch enabled", quota: reserved, batch: true, wantPairedUSD: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			seedToken(t, tokenID, userID, "settlement-fixture", wallet)
			seedChannel(t, model.DeviMonRevenueChannel)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			upstream := httptest.NewRequest(http.MethodPost, cpareceipt.TrustedOrigin+"/v1/responses", nil)
			challenge := cpareceipt.NewChallenge(upstream, key, time.Now())
			require.NotNil(t, challenge)
			parts := strings.Split(upstream.Header.Get(cpareceipt.AuthorizationHeader), ".")
			require.Len(t, parts, 4)
			mac := hmac.New(sha256.New, []byte(key))
			_, _ = mac.Write([]byte(strings.Join([]string{"ai-cove-cpa-receipt-v1", "response", "cpa-pro-1:8319", "/v1/responses", parts[2], digest}, "\x00")))
			challenge.Observe(parts[0] + "." + digest + "." + hex.EncodeToString(mac.Sum(nil)))
			require.Equal(t, digest, challenge.Digest())
			info := &relaycommon.RelayInfo{
				UserId: userID, TokenId: tokenID, TokenKey: "settlement-fixture", ForcePreConsume: true,
				UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}, OriginModelName: "settlement-fixture",
				ChannelMeta: &relaycommon.ChannelMeta{ChannelId: model.DeviMonRevenueChannel}, CPAReceipt: challenge,
				StartTime: time.Now(), PriceData: types.PriceData{ModelRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
			}
			require.Nil(t, PreConsumeBilling(ctx, reserved, info))
			require.Equal(t, reserved, info.Billing.GetPreConsumedQuota())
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
			var logs []model.Log
			require.NoError(t, logDB.Where("user_id = ?", userID).Find(&logs).Error)
			require.Len(t, logs, 1)
			log := logs[0]
			require.Equal(t, model.LogTypeConsume, log.Type)
			require.Equal(t, tc.quota, log.Quota)
			remaining, err := model.GetUserQuota(userID, true)
			require.NoError(t, err)
			charged := tc.quota
			unconfirmed := tc.wantPairedUSD == 0
			if unconfirmed {
				charged = reserved
			}
			require.Equal(t, wallet-charged, remaining)
			var metadata struct {
				Admin map[string]any `json:"admin_info"`
			}
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &metadata))
			if unconfirmed {
				require.NotContains(t, metadata.Admin, cpareceipt.LogField)
				require.Equal(t, true, metadata.Admin["cpa_devin_settlement_unconfirmed"])
			} else {
				require.Equal(t, digest, metadata.Admin[cpareceipt.LogField])
			}

			start, end := log.CreatedAt-60, log.CreatedAt+1
			ledgerQuota, _, err := model.GetDeviMonRevenueQuota(t.Context(), start, end)
			require.NoError(t, err)
			require.EqualValues(t, tc.quota, ledgerQuota)
			credentials, err := common.Marshal([]deviMonSettlementCredential{{Digest: digest, AccountKey: "account"}})
			require.NoError(t, err)
			previous := model.DeviMonSettlement{EndAt: start, PoolMatched: true, CredentialSnapshot: credentials, ReceiptScope: cpareceipt.Scope(key)}
			row := model.DeviMonSettlement{StartAt: &start, EndAt: end, PoolMatched: true, CredentialSnapshot: credentials,
				ReceiptScope: previous.ReceiptScope, RevenueUSD: ptrFloat(float64(ledgerQuota) / 500000), QuotaPerUSD: ptrFloat(500000)}
			prior := deviMonSettlementObservation{Key: "account", DevinCredential: "paired", ObservedAtUS: start * 1e6,
				WindowEnd: end + 3600, UsedPercent: ptrFloat(10), CreditBalance: "20"}
			next := prior
			next.ObservedAtUS, next.UsedPercent = end*1e6, ptrFloat(15)
			oldReads := []deviMonSettlementObservation{prior}
			paired, issue := pairedDeviMonRevenue(t.Context(), &row, &previous, oldReads, []deviMonSettlementObservation{next})
			row.PairedRevenueUSD = paired
			settleDeviMonUsage(&row, true, oldReads, []deviMonSettlementAccount{{Closing: next}})
			if unconfirmed {
				require.Equal(t, model.DeviMonIncompleteAttribution, issue)
				require.Nil(t, paired)
				require.Nil(t, row.USDPerWeeklyPoint)
				summary := summarizeDeviMonSettlements("24h", start, end, &row, []model.DeviMonSettlement{row})
				require.Nil(t, summary.WeeklyCapacityUSD)
			} else {
				require.Empty(t, issue)
				require.Equal(t, ptrFloat(tc.wantPairedUSD), paired)
				require.Equal(t, ptrFloat(tc.wantPairedUSD/5), row.USDPerWeeklyPoint)
			}
		})
	}
}

func TestDeviMonPairPriceUsesReceiptedSevenDollarsOutOfTen(t *testing.T) {
	for _, name := range []string{"known", "unmarked zero", "closing second still open", "old", "unknown refund", "unknown transport", "index collision", "key changed", "boundary second"} {
		t.Run(name, func(t *testing.T) {
			truncate(t)
			ctx := t.Context()
			at := time.Now().Add(-3 * time.Hour).Truncate(time.Hour)
			start, end := at.Unix(), at.Add(time.Hour).Unix()
			a, b := strings.Repeat("01", 32), strings.Repeat("02", 32)
			credentials := []deviMonSettlementCredential{{Digest: a, AccountKey: "account-a"}, {Digest: b}}
			encoded, err := common.Marshal(credentials)
			require.NoError(t, err)
			previous := model.DeviMonSettlement{EndAt: start, PoolMatched: true, CredentialSnapshot: encoded, ReceiptScope: "same-pool"}
			row := model.DeviMonSettlement{StartAt: &start, EndAt: end, PoolMatched: true, CredentialSnapshot: encoded,
				ReceiptScope: "same-pool", RevenueUSD: ptrFloat(10), QuotaPerUSD: ptrFloat(500000)}
			prior := deviMonSettlementObservation{Key: "account-a", DevinCredential: "paired", ObservedAtUS: start * 1e6,
				UsedPercent: ptrFloat(10), WindowEnd: end + 3600, CreditBalance: "20"}
			next := prior
			next.ObservedAtUS, next.UsedPercent = end*1e6, ptrFloat(15)
			bill := func(digest string, quota, kind int, created int64) {
				t.Helper()
				other := model.NewLogOther()
				if digest != "" {
					other.SetAdmin(cpareceipt.LogField, digest)
				}
				require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: model.DeviMonRevenueChannel, CreatedAt: created,
					Quota: quota, Type: kind, Other: other.JSONString()}).Error)
			}
			switch name {
			case "unmarked zero":
				bill("", 0, model.LogTypeConsume, start+200)
			case "old":
				a = ""
			case "unknown transport":
				b = ""
			case "unknown refund":
				bill("", 500000, model.LogTypeRefund, start+200)
			case "index collision":
				credentials[1].Digest = a
				row.CredentialSnapshot, err = common.Marshal(credentials)
				require.NoError(t, err)
			case "key changed":
				row.ReceiptScope = "other-key"
			case "boundary second":
				prior.ObservedAtUS = (start+100)*1e6 + 500
			}
			bill(a, 3500000, model.LogTypeConsume, start+100)
			bill(b, 1500000, model.LogTypeConsume, start+110)
			gross, _, err := model.GetDeviMonRevenueQuota(ctx, start, end)
			require.NoError(t, err)
			row.RevenueUSD = ptrFloat(float64(gross) / 500000)
			if name == "closing second still open" {
				closed := time.Now()
				next.ObservedAtUS, row.EndAt = closed.UnixMicro(), closed.Unix()
				prior.WindowEnd, next.WindowEnd = row.EndAt+3600, row.EndAt+3600
			}
			oldReads, newReads := []deviMonSettlementObservation{prior}, []deviMonSettlementObservation{next}
			paired, issue := pairedDeviMonRevenue(ctx, &row, &previous, oldReads, newReads)
			row.PairedRevenueUSD = paired
			settleDeviMonUsage(&row, true, oldReads, []deviMonSettlementAccount{{Closing: next}})
			if name == "unknown refund" {
				require.Equal(t, 9.0, *row.RevenueUSD)
			} else {
				require.Equal(t, 10.0, *row.RevenueUSD)
			}
			require.Equal(t, 5.0, *row.WeeklyUsedPoints)
			if name == "known" || name == "unmarked zero" || name == "closing second still open" {
				require.Empty(t, issue)
				require.Equal(t, ptrFloat(7), paired)
				require.Equal(t, ptrFloat(1.4), row.USDPerWeeklyPoint, "issues: %v", row.Issues)
			} else {
				require.NotEmpty(t, issue)
				require.Nil(t, paired)
				require.Nil(t, row.USDPerWeeklyPoint)
			}
		})
	}
}
