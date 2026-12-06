package model

import (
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
			row := &DeviMonSettlement{TaskID: task.TaskID, EndAt: now, Status: "baseline", Issues: []string{}, Observations: []byte(`[]`)}
			require.ErrorIs(t, FinishDeviMonCollection(ctx, task.TaskID, "stale-runner", []int{}, row), ErrSystemTaskLockLost)
			rows, total, err := ListDeviMonSettlements(ctx, 0, 10)
			require.NoError(t, err)
			require.Zero(t, total)
			require.Empty(t, rows)
			require.NoError(t, FinishDeviMonCollection(ctx, task.TaskID, "collector", []int{}, row))
			require.ErrorIs(t, FinishDeviMonCollection(ctx, task.TaskID, "collector", []int{}, row), ErrSystemTaskLockLost)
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
			duplicate := DeviMonSettlement{TaskID: next.TaskID, EndAt: now, Status: "baseline"}
			require.Error(t, FinishDeviMonCollection(ctx, next.TaskID, "collector", []int{}, &duplicate))
			stored, err = GetSystemTaskByTaskID(next.TaskID)
			require.NoError(t, err)
			require.Equal(t, SystemTaskStatusRunning, stored.Status)
			duplicate.EndAt++
			require.NoError(t, FinishDeviMonCollection(ctx, next.TaskID, "collector", []int{}, &duplicate))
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
		})
	}
}
