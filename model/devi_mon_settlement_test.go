package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestDeviMonSettlementDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			ctx := t.Context()
			require.NoError(t, db.AutoMigrate(&SystemTaskLock{}))
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&DeviMonSettlement{}, &SystemTaskLock{}))
			})
			for _, upgrade := range []bool{false, true} {
				if upgrade {
					require.NoError(t, db.Migrator().DropTable(&DeviMonSettlement{}))
					_, err := CreateSystemTask(SystemTaskTypeDevinMonitor, nil, nil)
					require.NoError(t, err)
				}
				for range 2 {
					require.NoError(t, db.AutoMigrate(&DeviMonSettlement{}))
				}
				latest, err := GetLatestDeviMonSettlement(ctx)
				require.NoError(t, err)
				require.Nil(t, latest)
			}
			task, err := GetActiveSystemTask(SystemTaskTypeDevinMonitor)
			require.NoError(t, err)
			require.NotNil(t, task)
			now := common.GetTimestamp()
			claimed, ok, err := ClaimSystemTask(task.ID, task.Type, "collector", now+60)
			require.NoError(t, err)
			require.True(t, ok)
			require.NotNil(t, claimed)
			remaining := 80.0
			row := &DeviMonSettlement{TaskID: task.TaskID, EndAt: now, Status: "baseline", Issues: []string{}, Observations: []byte(`[]`),
				BalanceObservedAt: now - 1, WeeklyRemainingPoints: &remaining}
			require.ErrorIs(t, FinishDeviMonCollection(ctx, task.TaskID, "stale-runner", []int{}, row, nil), ErrSystemTaskLockLost)
			rows, total, err := ListDeviMonSettlements(ctx, 0, 10)
			require.NoError(t, err)
			require.Zero(t, total)
			require.Empty(t, rows)
			require.NoError(t, FinishDeviMonCollection(ctx, task.TaskID, "collector", []int{}, row, nil))
			require.ErrorIs(t, FinishDeviMonCollection(ctx, task.TaskID, "collector", []int{}, row, nil), ErrSystemTaskLockLost)
			stored, err := GetSystemTaskByTaskID(task.TaskID)
			require.NoError(t, err)
			require.Equal(t, SystemTaskStatusSucceeded, stored.Status)
			require.Equal(t, "[]", stored.Result)
			rows, total, err = ListDeviMonSettlements(ctx, 0, 10)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, rows, 1)
			require.Equal(t, task.TaskID, rows[0].TaskID)
			require.Nil(t, rows[0].StartAt)
			require.Nil(t, rows[0].WeeklyUsedPoints)
			require.Empty(t, rows[0].Observations)
			latest, err := GetLatestDeviMonSettlement(ctx)
			require.NoError(t, err)
			require.Equal(t, "[]", string(latest.Observations))
			next, err := CreateSystemTask(SystemTaskTypeDevinMonitor, nil, nil)
			require.NoError(t, err)
			_, ok, err = ClaimSystemTask(next.ID, next.Type, "collector", now+60)
			require.NoError(t, err)
			require.True(t, ok)
			duplicate := DeviMonSettlement{TaskID: next.TaskID, StartAt: &now, EndAt: now, Status: "unavailable", Issues: []string{"collection_failed"}}
			upstreamErr := errors.New("inventory failed")
			require.Error(t, FinishDeviMonCollection(ctx, next.TaskID, "collector", nil, &duplicate, upstreamErr))
			stored, err = GetSystemTaskByTaskID(next.TaskID)
			require.NoError(t, err)
			require.Equal(t, SystemTaskStatusRunning, stored.Status)
			duplicate.EndAt++
			require.NoError(t, FinishDeviMonCollection(ctx, next.TaskID, "collector", nil, &duplicate, upstreamErr))
			stored, err = GetSystemTaskByTaskID(next.TaskID)
			require.NoError(t, err)
			require.Equal(t, SystemTaskStatusFailed, stored.Status)
			require.Equal(t, "inventory failed", stored.Error)
			require.Empty(t, stored.Result)
			latest, err = GetLatestDeviMonSettlement(ctx)
			require.NoError(t, err)
			require.Equal(t, next.TaskID, latest.TaskID)
			require.Equal(t, []string{"collection_failed"}, latest.Issues)
			observed, err := GetLastObservedDeviMonBalance(ctx, latest.EndAt)
			require.NoError(t, err)
			require.NotNil(t, observed)
			require.Equal(t, now-1, observed.BalanceObservedAt)
			require.Equal(t, 80.0, *observed.WeeklyRemainingPoints)
			bounds := DeviMonSettlementRange{StartAt: now - 60, EndAt: now}
			latest, err = bounds.Latest(ctx)
			require.NoError(t, err)
			require.NotNil(t, latest)
			assert.Equal(t, task.TaskID, latest.TaskID)
			rows, total, err = bounds.List(ctx, 0, 1)
			require.NoError(t, err)
			assert.EqualValues(t, 1, total)
			require.Len(t, rows, 1)
			assert.Equal(t, task.TaskID, rows[0].TaskID)
			bounds = DeviMonSettlementRange{StartAt: now, EndAt: now + 1}
			rows, err = bounds.Intervals(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			assert.Equal(t, next.TaskID, rows[0].TaskID)
		})
	}
}

func TestDeviMonRevenueUsesSeparateLogDatabaseAndHalfOpenInterval(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			oldLogDB := LOG_DB
			logDB, err := gorm.Open(db.Dialector, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "devin_billing_test_"}})
			require.NoError(t, err)
			conn, err := logDB.DB()
			require.NoError(t, err)
			conn.SetMaxOpenConns(1)
			LOG_DB = logDB
			t.Cleanup(func() {
				LOG_DB = oldLogDB
				require.NoError(t, logDB.Migrator().DropTable(&Log{}))
				require.NoError(t, conn.Close())
			})
			require.NoError(t, LOG_DB.AutoMigrate(&Log{}))
			start := time.Now().Add(-time.Hour).Unix()
			end := start + 1800
			other := NewLogOther()
			other.SetAdmin("cpa_devin_settlement_unconfirmed", true)
			require.NoError(t, LOG_DB.Create(&[]Log{
				{ChannelId: 37, Type: LogTypeConsume, ModelName: "gpt-6", CreatedAt: start - 1, Quota: 9000},
				{ChannelId: 37, Type: LogTypeConsume, ModelName: "GPT-6", CreatedAt: start, Quota: 5000},
				{ChannelId: 37, Type: LogTypeRefund, ModelName: "gPt-6", CreatedAt: start + 10, Quota: 500},
				{ChannelId: 37, Type: LogTypeError, ModelName: "gpt-6", CreatedAt: start + 10, Quota: 1000},
				{ChannelId: 20, Type: LogTypeConsume, ModelName: "gpt-6", CreatedAt: end - 1, Quota: 8000},
				{ChannelId: 37, Type: LogTypeConsume, ModelName: "gpt-6", CreatedAt: end - 1, Quota: 1000},
				{ChannelId: 37, Type: LogTypeConsume, ModelName: "gpt-6", CreatedAt: end, Quota: 9000},
				{ChannelId: 37, Type: LogTypeConsume, ModelName: "swe-2-flash", CreatedAt: start + 20, Quota: 5000, Other: other.JSONString()},
				{ChannelId: 37, Type: LogTypeRefund, ModelName: "swe-2-flash", CreatedAt: start + 20, Quota: 1000},
				{ChannelId: 37, Type: LogTypeConsume, ModelName: "codex-auto-review", CreatedAt: start + 20, Quota: 1500},
			}).Error)
			quota, charges, unconfirmed, err := GetDeviMonRevenueQuota(t.Context(), start, end)
			require.NoError(t, err)
			require.EqualValues(t, 5500, quota)
			require.EqualValues(t, 2, charges)
			require.False(t, unconfirmed)
			var entries []DeviMonBilledEntry
			covered, err := ScanDeviMonBilledEntries(t.Context(), start, end, func(entry DeviMonBilledEntry) bool {
				entries = append(entries, entry)
				return true
			})
			require.NoError(t, err)
			require.True(t, covered)
			require.Len(t, entries, 3)
			for _, entry := range entries {
				require.GreaterOrEqual(t, entry.CreatedAt, start)
				require.Less(t, entry.CreatedAt, end)
			}

			require.NoError(t, LOG_DB.Create(&Log{ChannelId: 37, Type: LogTypeConsume, ModelName: "GPT-6", CreatedAt: end, Other: other.JSONString()}).Error)
			quota, charges, unconfirmed, err = GetDeviMonRevenueQuota(t.Context(), end, end+60)
			require.NoError(t, err)
			require.EqualValues(t, 9000, quota)
			require.EqualValues(t, 2, charges)
			require.True(t, unconfirmed)
			creditUsed, weeklyZero, net, unconfirmedNet, quotaPerUSD := 2.0, 0.0, 5.5, 9.0, 1000.0
			intervals := []DeviMonSettlement{
				{StartAt: &start, EndAt: end, QuotaPerUSD: &quotaPerUSD, legacyRevenue: &deviMonRevenueTotals{quota: 11000, charges: 4}, WeeklyUsedPoints: &weeklyZero, CreditUsed: &creditUsed, ReceiptScope: "historical"},
				{StartAt: &end, EndAt: end + 60, RevenueUSD: &unconfirmedNet, WeeklyUsedPoints: &weeklyZero, CreditUsed: &creditUsed},
			}
			applyDeviMonCreditEstimates(t.Context(), intervals)
			require.Equal(t, &net, intervals[0].CreditRevenueUSD)
			require.NotNil(t, intervals[0].CreditUSDPerUnit)
			require.Equal(t, 2.75, *intervals[0].CreditUSDPerUnit)
			require.Equal(t, &unconfirmedNet, intervals[1].RevenueUSD)
			require.Nil(t, intervals[1].CreditUSDPerUnit)
			require.Contains(t, intervals[1].Issues, DeviMonIncompleteAttribution)

			// Mixed or unknown-weekly intervals must never attribute total revenue to Credit.
			weeklyUsed := 5.0
			mixed := []DeviMonSettlement{
				{StartAt: &start, EndAt: end, RevenueUSD: &net, WeeklyUsedPoints: &weeklyUsed, CreditUsed: &creditUsed},
				{StartAt: &start, EndAt: end, RevenueUSD: &net, CreditUsed: &creditUsed},
			}
			applyDeviMonCreditEstimates(t.Context(), mixed)
			require.Nil(t, mixed[0].CreditRevenueUSD)
			require.Nil(t, mixed[0].CreditUSDPerUnit)
			require.Nil(t, mixed[1].CreditRevenueUSD)
			require.Nil(t, mixed[1].CreditUSDPerUnit)
		})
	}
}

func TestDeviMonManualCardObservationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			ctx := t.Context()
			require.NoError(t, db.AutoMigrate(&DeviMonResetPolicy{}))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&DeviMonCardObservation{}, &DeviMonResetPolicy{})) })
			require.NoError(t, SetDeviMonResetPolicy(ctx, "fixture-card-account", DeviMonUseCardOnExhaustion,
				&DeviMonCardQuota{ObservedAtUS: 1790 * 1e6, UsedPercent: 10}))
			for range 2 {
				require.NoError(t, db.AutoMigrate(&DeviMonCardObservation{}))
			}
			before, after := 100.0, 0.0
			row := DeviMonCardObservation{AccountKey: "fixture-card-account", AttemptedAtUS: 1800 * 1e6,
				BeforeObservedAtUS: 1799 * 1e6, BeforeWindowEnd: 2000, BeforeUsedPercent: &before}
			claimed, err := ClaimObservedDeviMonReset(ctx, &row, row.BeforeObservedAtUS)
			require.NoError(t, err)
			require.True(t, claimed)
			claimed, err = ClaimObservedDeviMonReset(ctx, &row, row.BeforeObservedAtUS)
			require.NoError(t, err)
			require.False(t, claimed)
			row.AfterObservedAtUS, row.AfterWindowEnd, row.AfterUsedPercent = 1801*1e6, 3000, &after
			require.NoError(t, FinishDeviMonCardObservation(ctx, &row))
			observed, err := GetDeviMonCardObservations(ctx, 1799*1e6, 1802*1e6)
			require.NoError(t, err)
			require.Equal(t, []DeviMonCardObservation{row}, observed)
		})
	}
}

// priorDeviMonSettlement is the settlement table as the previous release
// created it, before the weekly points carried a basis.
type priorDeviMonSettlement struct {
	TaskID                       string `gorm:"type:varchar(64);primaryKey"`
	StartAt                      *int64
	EndAt                        int64  `gorm:"uniqueIndex"`
	Status                       string `gorm:"type:varchar(16)"`
	WeeklyUsedPoints             *float64
	CreditUsed                   *float64
	RevenueUSD                   *float64
	PairedRevenueUSD             *float64
	RevenueQuota                 *int64
	RevenueChargeEntries         *int64
	QuotaPerUSD                  *float64
	AttributableWeeklyRevenueUSD *float64
	USDPerWeeklyPoint            *float64
	CreditUSDPerUnit             *float64
	WeeklyPriceSource            string `gorm:"type:varchar(24)"`
	CreditPriceSource            string `gorm:"type:varchar(24)"`
	EligibleAccounts             int
	WeeklyComparableAccounts     int
	CreditComparableAccounts     int
	WeeklyRemainingPoints        *float64
	CreditRemaining              *float64
	BalanceObservedAt            int64
	Issues                       []string `gorm:"serializer:json;type:text"`
	Observations                 []byte
	CredentialSnapshot           []byte
	ReceiptScope                 string `gorm:"type:varchar(64)"`
}

// The basis column has to arrive on a table that already holds rows, on every
// database the gateway supports, and those rows must keep reading as the older
// basis instead of failing the scan.
func TestDeviMonSettlementWeeklyBasisUpgradeDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			ctx := t.Context()
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&DeviMonSettlement{}))
			})
			old := db.Table(db.NamingStrategy.TableName("DeviMonSettlement"))
			require.NoError(t, old.AutoMigrate(&priorDeviMonSettlement{}))
			used, remaining := 12.0, 88.0
			require.NoError(t, old.Create(&priorDeviMonSettlement{
				TaskID: "prior", EndAt: 100, Status: "settled",
				WeeklyUsedPoints: &used, WeeklyRemainingPoints: &remaining,
				BalanceObservedAt: 99, Issues: []string{}, Observations: []byte(`[]`),
			}).Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&DeviMonSettlement{}))
			}
			rows, total, err := ListDeviMonSettlements(ctx, 0, 10)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, rows, 1)
			require.Equal(t, "prior", rows[0].TaskID)
			require.Empty(t, rows[0].WeeklyBasis)
			observed, err := GetLastObservedDeviMonBalance(ctx, 200)
			require.NoError(t, err)
			require.NotNil(t, observed)
			require.Empty(t, observed.WeeklyBasis)
			require.Equal(t, 88.0, *observed.WeeklyRemainingPoints)
		})
	}
}

func TestDeviMonLegacyEquivalentBasisScalesOnReadWithoutMutatingDB(t *testing.T) {
	db := useSystemTaskMatrixDB(t, "sqlite")
	ctx := t.Context()
	t.Cleanup(func() {
		require.NoError(t, db.Migrator().DropTable(&DeviMonSettlement{}))
	})
	require.NoError(t, db.AutoMigrate(&DeviMonSettlement{}))
	used, remaining, revenue, price := 6890.0, 2000.0, 3490.0, 0.506531
	start := int64(100)
	require.NoError(t, db.Create(&DeviMonSettlement{
		TaskID: "legacy-equiv", StartAt: &start, EndAt: 200, Status: "complete",
		WeeklyBasis: DeviMonLegacyEquivalentBasis, WeeklyUsedPoints: &used,
		WeeklyRemainingPoints: &remaining, BalanceObservedAt: 199,
		RevenueUSD: &revenue, PairedRevenueUSD: &revenue, USDPerWeeklyPoint: &price,
		WeeklyPriceSource: "channel_observed", Issues: []string{DeviMonGPTRevenueScope},
	}).Error)
	rows, total, err := ListDeviMonSettlements(ctx, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, DeviMonEquivalentBasis, rows[0].WeeklyBasis)
	require.InDelta(t, 689.0, *rows[0].WeeklyUsedPoints, 1e-9)
	require.InDelta(t, 200.0, *rows[0].WeeklyRemainingPoints, 1e-9)
	require.InDelta(t, 5.06531, *rows[0].USDPerWeeklyPoint, 1e-9)
	require.InDelta(t, 689.0, rows[0].WeeklyEstimate.Used, 1e-9)
	// Raw DB row remains untouched.
	var storedBasis string
	var storedUsed float64
	require.NoError(t, db.Model(&DeviMonSettlement{}).Where("task_id = ?", "legacy-equiv").Pluck("weekly_basis", &storedBasis).Error)
	require.NoError(t, db.Model(&DeviMonSettlement{}).Where("task_id = ?", "legacy-equiv").Pluck("weekly_used_points", &storedUsed).Error)
	require.Equal(t, DeviMonLegacyEquivalentBasis, storedBasis)
	require.Equal(t, 6890.0, storedUsed)
}
