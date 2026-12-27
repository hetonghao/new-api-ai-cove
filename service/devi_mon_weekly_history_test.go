package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupDeviMonWeeklyHistoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.DeviMonSettlement{},
		&model.DeviMonAccountRemark{},
		&model.SystemTask{},
		&model.DeviMonChatGPTAccount{},
		&model.DeviMonAccountRefresh{},
		&model.DeviMonRemoval{},
		&model.DeviMonResetPolicy{},
	))
	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = prevDB })
	t.Setenv("CPA_MANAGEMENT_KEY", "")
	return db
}

func ptrText(value string) *string { return &value }

func TestGetDeviMonAccountWeeklyHistoryReadsObservationsWithoutInventingSamples(t *testing.T) {
	db := setupDeviMonWeeklyHistoryDB(t)

	require.NoError(t, model.UpdateDeviMonAccountNotes(context.Background(), "beta@example.test", model.DeviMonNoteUpdate{
		Remark: ptrText("Secondary"),
	}))
	end := time.Now().Unix() - 60
	usedA1, usedA2, usedB, usedC, usedU, dupOne, dupTwo := 12.5, 0.0, 40.0, 7.0, 33.0, 25.0, 65.0
	points := [][]deviMonSettlementObservation{
		{
			{Key: "key-a", UsedPercent: &usedA1, PlanType: "pro"},
			{Key: "", DevinCredential: "cred-orphan", UsedPercent: &usedC, PlanType: "prolite"},
			{Key: "key-unpaired", UsedPercent: &usedU, PlanType: "pro"},
			{Key: "key-dup", UsedPercent: &dupOne, PlanType: "pro"},
			{Key: "key-dup", UsedPercent: &dupTwo, PlanType: "pro"},
		},
		{
			{Key: "key-a", UsedPercent: &usedA2, PlanType: "pro"},
			{Key: "key-unpaired", UsedPercent: &usedU, PlanType: "pro"},
			{Key: "key-b", UsedPercent: &usedB, PlanType: "promax"},
			{Key: "key-none", UsedPercent: nil},
		},
	}
	for i, readings := range points {
		raw, err := common.Marshal(readings)
		require.NoError(t, err)
		e := end - int64((1-i)*3600)
		require.NoError(t, db.Create(&model.DeviMonSettlement{
			TaskID: "task-weekly-" + string(rune('0'+i)), EndAt: e, Observations: raw, Issues: []string{},
		}).Error)
	}

	// The latest successful collection names the accounts and plan tiers; the
	// stored observations themselves never carry email addresses.
	snapshot := DeviMonSnapshot{
		Accounts: []DeviMonAccount{
			{Email: "alpha@example.test", ResetKey: "key-a", HistoryKey: "key-a", PlanType: "pro"},
			{Email: "Beta@example.test", DevinEmail: "beta@example.test", ResetKey: "key-b", HistoryKey: "key-b", PlanType: "promax"},
			{Email: "unpaired@example.test", HistoryKey: "key-unpaired", PlanType: "pro"},
		},
	}
	result, err := common.Marshal(&snapshot)
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.SystemTask{
		TaskID: "task-latest", Type: model.SystemTaskTypeDevinMonitor,
		Status: model.SystemTaskStatusSucceeded, Result: string(result),
	}).Error)

	history, err := GetDeviMonAccountWeeklyHistory(context.Background(), DeviMonSettlementWindow{Window: "24h"}, time.Now())
	require.NoError(t, err)
	require.Len(t, history.Collections, 2)
	// Two credentials claiming the same account are ambiguous and leave no series;
	// a key with no verified reading in the window is omitted too.
	require.Len(t, history.Accounts, 4)

	byKey := map[string]DeviMonAccountWeeklySeries{}
	for _, series := range history.Accounts {
		byKey[series.Key] = series
	}
	require.NotContains(t, byKey, "key-dup")
	require.Equal(t, "unpaired@example.test", byKey["key-unpaired"].Email)
	require.True(t, byKey["key-unpaired"].Current)
	require.NotNil(t, byKey["key-a"].Points[history.Collections[0]].UsedPercent)
	require.InDelta(t, 12.5, *byKey["key-a"].Points[history.Collections[0]].UsedPercent, 1e-9)
	require.InDelta(t, 0, *byKey["key-a"].Points[history.Collections[1]].UsedPercent, 1e-9)
	// Account missing in the second collection keeps an absent sample, not zero.
	_, hasSecond := byKey["cred:cred-orphan"].Points[history.Collections[1]]
	require.False(t, hasSecond)
	// Unread weekly allowance leaves no series at all.
	require.NotContains(t, byKey, "key-none")

	// Names, remarks, current status and tiers come from the live snapshot.
	require.Equal(t, "alpha@example.test", byKey["key-a"].Email)
	require.Equal(t, "alpha@example.test", byKey["key-a"].Label)
	require.Equal(t, "pro", byKey["key-a"].PlanType)
	require.True(t, byKey["key-a"].Current)
	require.Equal(t, "beta@example.test", byKey["key-b"].Email)
	require.Equal(t, "Secondary", byKey["key-b"].Remark)
	require.Equal(t, "Secondary · beta@example.test", byKey["key-b"].Label)
	require.Equal(t, "promax", byKey["key-b"].PlanType)
	require.True(t, byKey["key-b"].Current)
	require.False(t, byKey["cred:cred-orphan"].Current)
	require.NotEmpty(t, byKey["cred:cred-orphan"].Label)

	// Current accounts sort first: alpha before beta.
	require.Equal(t, "key-a", history.Accounts[0].Key)
	require.Equal(t, "key-b", history.Accounts[1].Key)
}

func TestGetDeviMonAccountWeeklyHistoryRejectsInvalidWindow(t *testing.T) {
	setupDeviMonWeeklyHistoryDB(t)
	start, end := int64(10), int64(10)
	_, err := GetDeviMonAccountWeeklyHistory(context.Background(), DeviMonSettlementWindow{Window: "custom", Start: &start, End: &end}, time.Now())
	require.ErrorIs(t, err, ErrDeviMonSettlementWindow)
	_, err = GetDeviMonAccountWeeklyHistory(context.Background(), DeviMonSettlementWindow{Window: "forever"}, time.Now())
	require.ErrorIs(t, err, ErrDeviMonSettlementWindow)
}
