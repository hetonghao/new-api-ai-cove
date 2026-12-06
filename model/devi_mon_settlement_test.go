package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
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
			require.NoError(t, LOG_DB.Create(&[]Log{
				{ChannelId: 37, Type: LogTypeConsume, CreatedAt: start - 1, Quota: 9000},
				{ChannelId: 37, Type: LogTypeConsume, CreatedAt: start, Quota: 5000},
				{ChannelId: 37, Type: LogTypeRefund, CreatedAt: start + 10, Quota: 500},
				{ChannelId: 37, Type: LogTypeError, CreatedAt: start + 10, Quota: 1000},
				{ChannelId: 20, Type: LogTypeConsume, CreatedAt: end - 1, Quota: 8000},
				{ChannelId: 37, Type: LogTypeConsume, CreatedAt: end - 1, Quota: 1000},
				{ChannelId: 37, Type: LogTypeConsume, CreatedAt: end, Quota: 9000},
			}).Error)
			quota, charges, err := GetDeviMonRevenueQuota(t.Context(), start, end)
			require.NoError(t, err)
			require.EqualValues(t, 5500, quota)
			require.EqualValues(t, 2, charges)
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
