package service

import (
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/cpareceipt"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestDeviMonPairPriceUsesReceiptedSevenDollarsOutOfTen(t *testing.T) {
	for _, name := range []string{"known", "closing second still open", "old", "unknown refund", "unknown transport", "index collision", "key changed", "boundary second"} {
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
			if name == "known" || name == "closing second still open" {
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
