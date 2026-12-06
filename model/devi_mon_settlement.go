package model

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	DeviMonRevenueChannel        = 37
	DeviMonMaxRevenueWindow      = 8 * 24 * time.Hour
	DeviMonIncompleteAttribution = "billing_attribution_incomplete"
)

type DeviMonSettlement struct {
	TaskID                       string   `json:"task_id" gorm:"type:varchar(64);primaryKey"`
	StartAt                      *int64   `json:"start_at"`
	EndAt                        int64    `json:"end_at" gorm:"uniqueIndex"`
	Status                       string   `json:"status" gorm:"type:varchar(16)"`
	WeeklyUsedPoints             *float64 `json:"weekly_used_points"`
	CreditUsed                   *float64 `json:"credit_used"`
	RevenueUSD                   *float64 `json:"revenue_usd"`
	PairedRevenueUSD             *float64 `json:"paired_revenue_usd"`
	RevenueQuota                 *int64   `json:"revenue_quota"`
	RevenueChargeEntries         *int64   `json:"revenue_charge_entries"`
	QuotaPerUSD                  *float64 `json:"quota_per_usd"`
	AttributableWeeklyRevenueUSD *float64 `json:"attributable_weekly_revenue_usd"`
	USDPerWeeklyPoint            *float64 `json:"usd_per_weekly_point"`
	CreditUSDPerUnit             *float64 `json:"credit_usd_per_unit"`
	WeeklyPriceSource            string   `json:"weekly_price_source" gorm:"type:varchar(24)"`
	CreditPriceSource            string   `json:"credit_price_source" gorm:"type:varchar(24)"`
	EligibleAccounts             int      `json:"eligible_accounts"`
	WeeklyComparableAccounts     int      `json:"weekly_comparable_accounts"`
	CreditComparableAccounts     int      `json:"credit_comparable_accounts"`
	WeeklyRemainingPoints        *float64 `json:"weekly_remaining_points"`
	CreditRemaining              *float64 `json:"credit_remaining"`
	BalanceObservedAt            int64    `json:"balance_observed_at"`
	Issues                       []string `json:"issues" gorm:"serializer:json;type:text"`
	PoolMatched                  bool     `json:"-"`
	ConsumeLogEnabled            bool     `json:"-"`
	Observations                 []byte   `json:"-"`
	CredentialSnapshot           []byte   `json:"-"`
	ReceiptScope                 string   `json:"-" gorm:"type:varchar(64)"`
}

func (row *DeviMonSettlement) AfterFind(_ *gorm.DB) error {
	if row.PairedRevenueUSD == nil && (row.USDPerWeeklyPoint != nil || row.CreditUSDPerUnit != nil) {
		row.USDPerWeeklyPoint, row.CreditUSDPerUnit = nil, nil
		row.WeeklyPriceSource, row.CreditPriceSource = "unavailable", "unavailable"
		row.Issues = append(row.Issues, DeviMonIncompleteAttribution)
	}
	return nil
}

func GetLatestDeviMonSettlement(ctx context.Context) (*DeviMonSettlement, error) {
	var row DeviMonSettlement
	result := DB.WithContext(ctx).Order("end_at DESC").Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &row, nil
}

func GetLastObservedDeviMonBalance(ctx context.Context, before int64) (*DeviMonSettlement, error) {
	var row DeviMonSettlement
	result := DB.WithContext(ctx).Select("balance_observed_at", "weekly_remaining_points", "credit_remaining").
		Where("end_at < ? AND balance_observed_at > 0", before).Order("end_at DESC").Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &row, nil
}

func ListDeviMonSettlements(ctx context.Context, offset, limit int) ([]DeviMonSettlement, int64, error) {
	query := DB.WithContext(ctx).Model(&DeviMonSettlement{})
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []DeviMonSettlement{}
	err := query.Omit("observations", "credential_snapshot").Order("end_at DESC").Offset(max(0, offset)).Limit(min(100, max(1, limit))).Find(&rows).Error
	return rows, total, err
}

func GetDeviMonSettlementWindow(ctx context.Context, from, to int64) ([]DeviMonSettlement, error) {
	var rows []DeviMonSettlement
	err := DB.WithContext(ctx).Omit("observations", "credential_snapshot").Where("end_at > ? AND end_at <= ?", from, to).
		Order("end_at").Find(&rows).Error
	return rows, err
}

func FinishDeviMonCollection(ctx context.Context, taskID, runnerID string, snapshot any, settlement *DeviMonSettlement, collectionErr error) error {
	status, errorMessage := SystemTaskStatusSucceeded, ""
	if collectionErr != nil {
		status, errorMessage, snapshot = SystemTaskStatusFailed, collectionErr.Error(), nil
	}
	if settlement == nil {
		return finishSystemTask(DB.WithContext(ctx), taskID, runnerID, status, snapshot, errorMessage)
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := finishSystemTask(tx, taskID, runnerID, status, snapshot, errorMessage); err != nil {
			return err
		}
		return tx.Create(settlement).Error
	})
}

func GetDeviMonRevenueQuota(ctx context.Context, start, end int64) (quota, charges int64, err error) {
	query, err := deviMonRevenueQuery(ctx, start, end)
	if err != nil {
		return 0, 0, err
	}
	err = query.Select("COALESCE(SUM(CASE WHEN type = ? THEN -quota ELSE quota END), 0) AS net_quota, "+
		"COALESCE(SUM(CASE WHEN type = ? THEN 1 ELSE 0 END), 0) AS charge_entries", LogTypeRefund, LogTypeConsume).Row().Scan(&quota, &charges)
	return quota, charges, err
}

type DeviMonBilledEntry struct {
	CreatedAt int64
	Quota     int64
	Type      int
	Other     string
}

func ScanDeviMonBilledEntries(ctx context.Context, start, end int64, visit func(DeviMonBilledEntry) bool) (bool, error) {
	query, err := deviMonRevenueQuery(ctx, start, end)
	if err != nil {
		return false, err
	}
	rows, err := query.Select("created_at", "quota", "type", "other").Rows()
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry DeviMonBilledEntry
		if err := rows.Scan(&entry.CreatedAt, &entry.Quota, &entry.Type, &entry.Other); err != nil {
			return false, err
		}
		if !visit(entry) {
			return false, nil
		}
	}
	return rows.Err() == nil, rows.Err()
}

func deviMonRevenueQuery(ctx context.Context, start, end int64) (*gorm.DB, error) {
	if start <= 0 || end <= start || end-start > int64(DeviMonMaxRevenueWindow/time.Second) {
		return nil, errors.New("invalid Devin revenue interval")
	}
	if LOG_DB == nil {
		return nil, errors.New("log database unavailable")
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		if days := clickHouseLogTTLDays(); days > 0 && start < time.Now().UTC().AddDate(0, 0, -days).Unix() {
			return nil, errors.New("Devin revenue interval precedes log retention")
		}
	}
	return LOG_DB.WithContext(ctx).Model(&Log{}).
		Where("created_at >= ? AND created_at < ? AND channel_id = ? AND type IN ?",
			start, end, DeviMonRevenueChannel, []int{LogTypeConsume, LogTypeRefund}), nil
}
