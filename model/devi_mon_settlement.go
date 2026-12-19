package model

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	DeviMonRevenueChannel            = 37
	DeviMonMaxRevenueWindow          = 8 * 24 * time.Hour
	DeviMonIncompleteAttribution     = "billing_attribution_incomplete"
	DeviMonGPTRevenueScope           = "gpt_revenue_scope"
	DeviMonUnconfirmedGPTSettlement  = "gpt_settlement_unconfirmed"
	DeviMonLegacyEquivalentBasis     = "equivalent"
	DeviMonEquivalentBasis           = "equivalent_v2"
	deviMonSettlementFailureLogField = "cpa_devin_settlement_unconfirmed"
)

const (
	deviMonGPTModelCondition  = "LOWER(model_name) LIKE ?"
	deviMonGPTModelPattern    = "gpt-%"
	deviMonNetQuotaSQL        = "CASE WHEN type = ? THEN -quota ELSE quota END"
	deviMonChargeCountSQL     = "CASE WHEN type = ? THEN 1 ELSE 0 END"
	deviMonRevenueAggregation = "COALESCE(SUM(" + deviMonNetQuotaSQL + "), 0) AS net_quota, " +
		"COALESCE(SUM(" + deviMonChargeCountSQL + "), 0) AS charge_entries"
)

type deviMonRevenueTotals struct{ quota, charges int64 }

type DeviMonEstimateSample struct {
	RevenueUSD float64 `json:"revenue_usd"`
	Used       float64 `json:"used"`
}

type DeviMonSettlement struct {
	TaskID           string   `json:"task_id" gorm:"type:varchar(64);primaryKey"`
	StartAt          *int64   `json:"start_at"`
	EndAt            int64    `json:"end_at" gorm:"uniqueIndex"`
	Status           string   `json:"status" gorm:"type:varchar(16)"`
	WeeklyUsedPoints *float64 `json:"weekly_used_points"`
	// WeeklyBasis names how the weekly points were measured. Rows written
	// before tiers were weighed carry no basis.
	WeeklyBasis                  string                 `json:"weekly_basis" gorm:"type:varchar(16)"`
	CreditUsed                   *float64               `json:"credit_used"`
	RevenueUSD                   *float64               `json:"revenue_usd"`
	PairedRevenueUSD             *float64               `json:"paired_revenue_usd"`
	RevenueQuota                 *int64                 `json:"revenue_quota"`
	RevenueChargeEntries         *int64                 `json:"revenue_charge_entries"`
	QuotaPerUSD                  *float64               `json:"quota_per_usd"`
	AttributableWeeklyRevenueUSD *float64               `json:"attributable_weekly_revenue_usd"`
	USDPerWeeklyPoint            *float64               `json:"usd_per_weekly_point"`
	CreditUSDPerUnit             *float64               `json:"credit_usd_per_unit"`
	WeeklyEstimate               *DeviMonEstimateSample `json:"weekly_estimate,omitempty" gorm:"-"`
	CreditEstimate               *DeviMonEstimateSample `json:"credit_estimate,omitempty" gorm:"-"`
	CreditRevenueUSD             *float64               `json:"-" gorm:"-"`
	WeeklyPriceSource            string                 `json:"weekly_price_source" gorm:"type:varchar(24)"`
	CreditPriceSource            string                 `json:"credit_price_source" gorm:"type:varchar(24)"`
	EligibleAccounts             int                    `json:"eligible_accounts"`
	WeeklyComparableAccounts     int                    `json:"weekly_comparable_accounts"`
	CreditComparableAccounts     int                    `json:"credit_comparable_accounts"`
	WeeklyRemainingPoints        *float64               `json:"weekly_remaining_points"`
	CreditRemaining              *float64               `json:"credit_remaining"`
	BalanceObservedAt            int64                  `json:"balance_observed_at"`
	Issues                       []string               `json:"issues" gorm:"serializer:json;type:text"`
	PoolMatched                  bool                   `json:"-"`
	ConsumeLogEnabled            bool                   `json:"-"`
	Observations                 []byte                 `json:"-"`
	CredentialSnapshot           []byte                 `json:"-"`
	ReceiptScope                 string                 `json:"-" gorm:"type:varchar(64)"`
	legacyRevenue                *deviMonRevenueTotals
	unconfirmedSettlement        bool
}

func (row *DeviMonSettlement) AfterFind(_ *gorm.DB) error {
	row.CreditUSDPerUnit, row.CreditPriceSource = nil, "unavailable"
	if index := slices.Index(row.Issues, DeviMonGPTRevenueScope); index >= 0 {
		row.Issues = slices.Delete(row.Issues, index, index+1)
	} else {
		if row.RevenueUSD != nil && row.QuotaPerUSD != nil && *row.QuotaPerUSD > 0 && row.RevenueQuota != nil && row.RevenueChargeEntries != nil {
			row.legacyRevenue = &deviMonRevenueTotals{quota: *row.RevenueQuota, charges: *row.RevenueChargeEntries}
		}
		row.RevenueUSD, row.PairedRevenueUSD, row.AttributableWeeklyRevenueUSD = nil, nil, nil
		row.RevenueQuota, row.RevenueChargeEntries = nil, nil
	}
	if index := slices.Index(row.Issues, DeviMonUnconfirmedGPTSettlement); index >= 0 {
		row.unconfirmedSettlement = true
		row.Issues = slices.Delete(row.Issues, index, index+1)
		if !slices.Contains(row.Issues, DeviMonIncompleteAttribution) {
			row.Issues = append(row.Issues, DeviMonIncompleteAttribution)
		}
		row.PairedRevenueUSD, row.AttributableWeeklyRevenueUSD = nil, nil
		row.USDPerWeeklyPoint, row.WeeklyPriceSource = nil, "unavailable"
	}
	if row.WeeklyBasis == DeviMonLegacyEquivalentBasis {
		if row.WeeklyUsedPoints != nil {
			v := *row.WeeklyUsedPoints / 10
			row.WeeklyUsedPoints = &v
		}
		if row.WeeklyRemainingPoints != nil {
			v := *row.WeeklyRemainingPoints / 10
			row.WeeklyRemainingPoints = &v
		}
		if row.USDPerWeeklyPoint != nil {
			v := *row.USDPerWeeklyPoint * 10
			row.USDPerWeeklyPoint = &v
		}
		row.WeeklyBasis = DeviMonEquivalentBasis
	}
	if row.PairedRevenueUSD == nil {
		if row.USDPerWeeklyPoint != nil {
			row.Issues = append(row.Issues, DeviMonIncompleteAttribution)
		}
		row.USDPerWeeklyPoint, row.WeeklyPriceSource = nil, "unavailable"
		return nil
	}
	if row.USDPerWeeklyPoint != nil && row.WeeklyUsedPoints != nil && *row.WeeklyUsedPoints > 0 {
		row.WeeklyEstimate = &DeviMonEstimateSample{RevenueUSD: *row.PairedRevenueUSD, Used: *row.WeeklyUsedPoints}
	}
	return nil
}

// Settlements are indexed by the collection that closed each interval.
// The zero value selects the entire history.
type DeviMonSettlementRange struct {
	StartAt, EndAt int64
}

func (r DeviMonSettlementRange) query(ctx context.Context) *gorm.DB {
	query := DB.WithContext(ctx).Model(&DeviMonSettlement{})
	if r.EndAt != 0 {
		query = query.Where("end_at > ? AND end_at <= ?", r.StartAt, r.EndAt)
	}
	return query
}

func GetLatestDeviMonSettlement(ctx context.Context) (*DeviMonSettlement, error) {
	return DeviMonSettlementRange{}.Latest(ctx)
}

func (r DeviMonSettlementRange) Latest(ctx context.Context) (*DeviMonSettlement, error) {
	var rows []DeviMonSettlement
	result := r.query(ctx).Order("end_at DESC").Limit(1).Find(&rows)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	applyDeviMonCreditEstimates(ctx, rows)
	return &rows[0], nil
}

func GetLastObservedDeviMonBalance(ctx context.Context, before int64) (*DeviMonSettlement, error) {
	var row DeviMonSettlement
	result := DB.WithContext(ctx).Select("balance_observed_at", "weekly_remaining_points", "credit_remaining", "weekly_basis").
		Where("end_at < ? AND balance_observed_at > 0", before).Order("end_at DESC").Limit(1).Find(&row)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &row, nil
}

func ListDeviMonSettlements(ctx context.Context, offset, limit int) ([]DeviMonSettlement, int64, error) {
	return DeviMonSettlementRange{}.List(ctx, offset, limit)
}

func (r DeviMonSettlementRange) List(ctx context.Context, offset, limit int) ([]DeviMonSettlement, int64, error) {
	query := r.query(ctx)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []DeviMonSettlement{}
	err := query.Omit("observations", "credential_snapshot").Order("end_at DESC").Offset(max(0, offset)).Limit(min(100, max(1, limit))).Find(&rows).Error
	if err == nil {
		applyDeviMonCreditEstimates(ctx, rows)
	}
	return rows, total, err
}

func (r DeviMonSettlementRange) Intervals(ctx context.Context) ([]DeviMonSettlement, error) {
	var rows []DeviMonSettlement
	err := r.query(ctx).Omit("observations", "credential_snapshot").Order("end_at").Find(&rows).Error
	if err == nil {
		applyDeviMonCreditEstimates(ctx, rows)
	}
	return rows, err
}

func (r DeviMonSettlementRange) IntervalsWithObservations(ctx context.Context) ([]DeviMonSettlement, error) {
	var rows []DeviMonSettlement
	err := r.query(ctx).Omit("credential_snapshot").Order("end_at").Find(&rows).Error
	if err == nil {
		applyDeviMonCreditEstimates(ctx, rows)
	}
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

func GetDeviMonRevenueQuota(ctx context.Context, start, end int64) (quota, charges int64, unconfirmed bool, err error) {
	query, err := deviMonRevenueQuery(ctx, start, end)
	if err != nil {
		return 0, 0, false, err
	}
	condition, pattern, err := buildLogLikeCondition("other", `%"`+deviMonSettlementFailureLogField+`":true%`)
	if err != nil {
		return 0, 0, false, err
	}
	var hasFailure int
	err = query.Select(deviMonRevenueAggregation+", COALESCE(MAX(CASE WHEN type = ? AND "+condition+" THEN 1 ELSE 0 END), 0)",
		LogTypeRefund, LogTypeConsume, LogTypeConsume, pattern).Row().Scan(&quota, &charges, &hasFailure)
	return quota, charges, hasFailure != 0, err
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
	query, err := deviMonChannelLedgerQuery(ctx, start, end)
	if err != nil {
		return nil, err
	}
	return query.Where(deviMonGPTModelCondition, deviMonGPTModelPattern), nil
}

func deviMonChannelLedgerQuery(ctx context.Context, start, end int64) (*gorm.DB, error) {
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
