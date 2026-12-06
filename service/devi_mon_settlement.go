package service

import (
	"context"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

const (
	deviMonChannelObservedPrice = "channel_observed"
	deviMonUnavailablePrice     = "unavailable"
	deviMonNoReadings           = "collection_no_readings"
)

type deviMonSettlementObservation struct {
	Key             string   `json:"key"`
	DevinCredential string   `json:"devin_credential,omitempty"`
	ObservedAtUS    int64    `json:"at_us,omitempty"`
	UsedPercent     *float64 `json:"used,omitempty"`
	WindowEnd       int64    `json:"window_end,omitempty"`
	CreditBalance   string   `json:"credit,omitempty"`
}

type deviMonSettlementAccount struct {
	Closing       deviMonSettlementObservation
	BeforeReset   *deviMonSettlementObservation
	CardApplied   bool
	CardAttemptAt int64
}

func (account DeviMonAccount) settlementObservation(key, credential string) deviMonSettlementObservation {
	reading := deviMonSettlementObservation{Key: key, DevinCredential: credential, ObservedAtUS: account.quotaObservedAtUS}
	if reading.ObservedAtUS == 0 {
		return reading
	}
	if account.verifiedWeekly && account.UsedPercent != nil && *account.UsedPercent >= 0 && !math.IsInf(*account.UsedPercent, 0) {
		used := min(*account.UsedPercent, 100)
		reading.UsedPercent = &used
		if account.ResetAt != nil {
			reading.WindowEnd = *account.ResetAt
		}
	}
	if !account.Unlimited {
		reading.CreditBalance = account.CreditBalance
	}
	return reading
}

func finishScheduledDeviMon(ctx context.Context, task *model.SystemTask, runnerID string, snapshot *DeviMonSnapshot, collectionErr error) error {
	row := model.DeviMonSettlement{TaskID: task.TaskID, Issues: []string{}}
	var accounts []deviMonSettlementAccount
	if collectionErr != nil {
		row.EndAt = time.Now().Unix()
		row.Issues = append(row.Issues, "collection_failed")
	} else {
		row.EndAt, row.PoolMatched = snapshot.CollectedAt, snapshot.settlementPoolComplete
		accounts = snapshot.settlementAccounts
	}
	previous, err := model.GetLatestDeviMonSettlement(ctx)
	if err != nil {
		return err
	}
	if previous != nil && row.EndAt <= previous.EndAt {
		return model.FinishDeviMonCollection(ctx, task.TaskID, runnerID, snapshot, nil, collectionErr)
	}
	common.OptionMapRWMutex.RLock()
	quotaPerUSD := common.QuotaPerUnit
	row.ConsumeLogEnabled = common.LogConsumeEnabled
	common.OptionMapRWMutex.RUnlock()
	if quotaPerUSD > 0 && !math.IsInf(quotaPerUSD, 0) {
		row.QuotaPerUSD = &quotaPerUSD
	}
	readings := make([]deviMonSettlementObservation, 0, len(accounts))
	for _, account := range accounts {
		readings = append(readings, account.Closing)
	}
	row.Observations, err = common.Marshal(readings)
	if err != nil {
		return err
	}
	if row.PoolMatched {
		channel, err := model.GetChannelById(model.DeviMonRevenueChannel, false)
		if err != nil {
			row.PoolMatched = false
		} else {
			upstream, upstreamErr := url.Parse(channel.GetBaseURL())
			management, managementErr := url.Parse(deviMonDevinBase)
			row.PoolMatched = upstreamErr == nil && managementErr == nil && upstream.Host != "" &&
				strings.EqualFold(upstream.Host, management.Host) && upstream.Scheme == management.Scheme
		}
	}
	var baseline []deviMonSettlementObservation
	if previous != nil {
		row.StartAt = &previous.EndAt
		if previous.BalanceObservedAt == 0 {
			row.Issues = append(row.Issues, "previous_collection_no_readings")
		}
		if err := common.Unmarshal(previous.Observations, &baseline); err != nil {
			return err
		}
		switch {
		case row.EndAt-previous.EndAt > int64(model.DeviMonMaxRevenueWindow/time.Second):
			row.Issues = append(row.Issues, "revenue_window_too_wide")
		case !row.ConsumeLogEnabled || !previous.ConsumeLogEnabled:
			row.Issues = append(row.Issues, "consume_log_unavailable")
		default:
			logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			quota, charges, err := model.GetDeviMonRevenueQuota(logCtx, previous.EndAt, row.EndAt)
			cancel()
			if err != nil {
				logger.LogWarn(ctx, common.LogText("Devin channel revenue unavailable: %v", err))
				row.Issues = append(row.Issues, "revenue_unavailable")
			} else {
				row.RevenueQuota = &quota
				row.RevenueChargeEntries = &charges
				if row.QuotaPerUSD == nil || previous.QuotaPerUSD == nil || *row.QuotaPerUSD != *previous.QuotaPerUSD {
					row.Issues = append(row.Issues, "quota_per_usd_unavailable_or_changed")
				} else if usd := float64(quota) / *row.QuotaPerUSD; !math.IsInf(usd, 0) {
					row.RevenueUSD = &usd
				}
			}
		}
	}
	settleDeviMonUsage(&row, previous != nil && previous.PoolMatched, baseline, accounts)
	return model.FinishDeviMonCollection(ctx, task.TaskID, runnerID, snapshot, &row, collectionErr)
}

func settleDeviMonUsage(row *model.DeviMonSettlement, previousPoolMatched bool, previous []deviMonSettlementObservation, current []deviMonSettlementAccount) {
	row.WeeklyPriceSource, row.CreditPriceSource = deviMonUnavailablePrice, deviMonUnavailablePrice
	old := make(map[string]deviMonSettlementObservation, len(previous))
	oldKeys, keys := make(map[string]int, len(previous)), make(map[string]int, len(current))
	for _, reading := range previous {
		old[reading.Key] = reading
		oldKeys[reading.Key]++
	}
	for _, account := range current {
		keys[account.Closing.Key]++
	}
	row.EligibleAccounts = len(keys)
	if keys[""] > 1 {
		row.EligibleAccounts += keys[""] - 1
	}
	remainingWeekly, weeklyBalanceCount, creditBalanceCount := 0.0, 0, 0
	remainingCredit, creditSpent := decimal.Zero, decimal.Zero
	weeklySpent := 0.0
	knownWeekly, knownCredit := false, false
	resetSeen, creditIncrease := false, false
	sameAccounts := len(keys) == len(oldKeys) && oldKeys[""] == 0 && keys[""] == 0
	for _, account := range current {
		reading := account.Closing
		if reading.Key == "" || keys[reading.Key] != 1 {
			sameAccounts = false
			row.PoolMatched = false
			continue
		}
		if reading.DevinCredential == "" {
			row.PoolMatched = false
		}
		if reading.UsedPercent != nil {
			remainingWeekly += 100 - *reading.UsedPercent
			weeklyBalanceCount++
			row.BalanceObservedAt = max(row.BalanceObservedAt, reading.ObservedAtUS/1e6)
		}
		if available, ok := deviMonCreditBalance(reading.CreditBalance); ok {
			remainingCredit = remainingCredit.Add(available)
			creditBalanceCount++
			row.BalanceObservedAt = max(row.BalanceObservedAt, reading.ObservedAtUS/1e6)
		}
		if row.StartAt == nil {
			continue
		}
		if oldKeys[reading.Key] != 1 {
			sameAccounts = false
			continue
		}
		prior := old[reading.Key]
		if prior.DevinCredential != reading.DevinCredential {
			previousPoolMatched = false
		}
		before := reading
		if account.BeforeReset != nil {
			before = *account.BeforeReset
		}
		manualReset := account.CardAttemptAt > prior.ObservedAtUS/1e6 && account.CardAttemptAt <= before.ObservedAtUS/1e6
		delta, complete, reset := deviMonWeeklyChange(prior, before, manualReset)
		if account.BeforeReset != nil {
			reset = true
			if account.CardApplied && before.UsedPercent != nil && reading.UsedPercent != nil &&
				reading.ObservedAtUS > before.ObservedAtUS && *reading.UsedPercent < *before.UsedPercent {
				delta += *reading.UsedPercent
			} else {
				complete = false
			}
		}
		weeklySpent += delta
		knownWeekly = knownWeekly || complete || delta > 0
		resetSeen = resetSeen || reset
		if complete {
			row.WeeklyComparableAccounts++
		}
		used, matched, increased := deviMonCreditChange(prior, before)
		if account.BeforeReset != nil {
			after, afterMatched, afterIncreased := deviMonCreditChange(before, reading)
			used = used.Add(after)
			matched = matched && afterMatched
			increased = increased || afterIncreased
		}
		creditSpent = creditSpent.Add(used)
		knownCredit = knownCredit || matched || used.IsPositive()
		creditIncrease = creditIncrease || increased
		if matched {
			row.CreditComparableAccounts++
		}
	}
	if weeklyBalanceCount != 0 && weeklyBalanceCount == row.EligibleAccounts {
		row.WeeklyRemainingPoints = &remainingWeekly
	}
	if creditBalanceCount != 0 && creditBalanceCount == row.EligibleAccounts {
		value := remainingCredit.InexactFloat64()
		row.CreditRemaining = &value
	}
	if row.WeeklyRemainingPoints == nil {
		row.Issues = append(row.Issues, "weekly_balance_incomplete")
	}
	if row.CreditRemaining == nil {
		row.Issues = append(row.Issues, "credit_balance_incomplete")
	}
	if row.BalanceObservedAt == 0 {
		row.Issues = append(row.Issues, deviMonNoReadings)
	}
	if row.StartAt == nil {
		row.Status = "baseline"
		if row.BalanceObservedAt == 0 {
			row.Status = "unavailable"
		}
		return
	}
	if knownWeekly {
		row.WeeklyUsedPoints = &weeklySpent
	}
	if knownCredit {
		value := creditSpent.InexactFloat64()
		row.CreditUsed = &value
		row.Issues = append(row.Issues, "credit_balance_delta_estimate")
	}
	if resetSeen {
		row.Issues = append(row.Issues, "weekly_reset_in_interval")
	}
	if creditIncrease {
		row.Issues = append(row.Issues, "credit_balance_increased")
	}
	if !sameAccounts {
		row.Issues = append(row.Issues, "account_inventory_changed_or_ambiguous")
	}
	weeklyComplete := sameAccounts && knownWeekly && row.WeeklyComparableAccounts == row.EligibleAccounts
	creditComplete := sameAccounts && knownCredit && row.CreditComparableAccounts == row.EligibleAccounts
	if !weeklyComplete {
		row.Issues = append(row.Issues, "weekly_coverage_incomplete")
	}
	if !creditComplete {
		row.Issues = append(row.Issues, "credit_coverage_incomplete")
	}
	switch {
	case weeklyComplete && creditComplete && row.RevenueUSD != nil:
		row.Status = "complete"
	case knownWeekly || knownCredit || row.RevenueUSD != nil || row.RevenueQuota != nil:
		row.Status = "partial"
	default:
		row.Status = "unavailable"
	}
	if !row.PoolMatched || !previousPoolMatched {
		row.Issues = append(row.Issues, "attribution_pool_unverified")
		return
	}
	if row.RevenueUSD == nil || !weeklyComplete || !creditComplete || resetSeen || creditIncrease {
		return
	}
	if *row.RevenueUSD < 0 {
		row.Issues = append(row.Issues, "negative_net_revenue")
		return
	}
	if row.RevenueChargeEntries != nil && *row.RevenueChargeEntries == 0 && (weeklySpent > 0 || creditSpent.IsPositive()) {
		row.Issues = append(row.Issues, "channel_activity_missing")
		return
	}
	switch {
	case weeklySpent > 0 && creditSpent.IsZero():
		if price := *row.RevenueUSD / weeklySpent; !math.IsInf(price, 0) {
			row.USDPerWeeklyPoint, row.WeeklyPriceSource = &price, deviMonChannelObservedPrice
		}
	case weeklySpent == 0 && creditSpent.IsPositive():
		if price := *row.RevenueUSD / *row.CreditUsed; !math.IsInf(price, 0) {
			row.CreditUSDPerUnit, row.CreditPriceSource = &price, deviMonChannelObservedPrice
		}
	case weeklySpent > 0 && creditSpent.IsPositive():
		row.Issues = append(row.Issues, "mixed_resource_use")
	default:
		row.Issues = append(row.Issues, "no_observed_usage")
	}
}

func deviMonWeeklyChange(prior, next deviMonSettlementObservation, cardAttempt bool) (points float64, complete, reset bool) {
	if prior.ObservedAtUS <= 0 || next.ObservedAtUS <= prior.ObservedAtUS || prior.UsedPercent == nil || next.UsedPercent == nil ||
		prior.WindowEnd <= prior.ObservedAtUS/1e6 || next.WindowEnd <= next.ObservedAtUS/1e6 {
		return 0, false, cardAttempt
	}
	if prior.WindowEnd == next.WindowEnd && !cardAttempt && *next.UsedPercent >= *prior.UsedPercent {
		return *next.UsedPercent - *prior.UsedPercent, true, false
	}
	newWindowStart := next.WindowEnd - deviMonWeeklySeconds
	windowRollover := newWindowStart >= prior.WindowEnd
	if next.WindowEnd != prior.WindowEnd && *next.UsedPercent < *prior.UsedPercent && windowRollover &&
		newWindowStart > prior.ObservedAtUS/1e6 && newWindowStart <= next.ObservedAtUS/1e6 {
		oldWindowExhausted := *prior.UsedPercent == 100 && next.ObservedAtUS-prior.ObservedAtUS < int64(deviMonWeeklySeconds)*1e6
		return *next.UsedPercent, oldWindowExhausted, true
	}
	return 0, false, true
}

func deviMonCreditBalance(value string) (decimal.Decimal, bool) {
	if value == "" || len(value) > 32 || strings.Trim(value, "0123456789.") != "" {
		return decimal.Zero, false
	}
	balance, err := decimal.NewFromString(value)
	return balance, err == nil
}

func deviMonCreditChange(prior, next deviMonSettlementObservation) (used decimal.Decimal, matched, increased bool) {
	if prior.ObservedAtUS <= 0 || next.ObservedAtUS <= prior.ObservedAtUS {
		return decimal.Zero, false, false
	}
	from, fromOK := deviMonCreditBalance(prior.CreditBalance)
	to, toOK := deviMonCreditBalance(next.CreditBalance)
	if !fromOK || !toOK {
		return decimal.Zero, false, false
	}
	if to.GreaterThan(from) {
		return decimal.Zero, false, true
	}
	return from.Sub(to), true, false
}
