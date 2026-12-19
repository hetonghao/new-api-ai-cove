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
	deviMonUnverifiedRevenue    = "revenue_observation_window_unverified"
	// Weekly points written from here on are weighted by subscription tier (1/2/5).
	deviMonWeeklyBasisEquivalent = model.DeviMonEquivalentBasis
)

type deviMonSettlementObservation struct {
	Key             string   `json:"key"`
	DevinCredential string   `json:"devin_credential,omitempty"`
	FullPool        bool     `json:"full_pool,omitempty"`
	DevinOnlyPool   string   `json:"devin_only_pool,omitempty"`
	ObservedAtUS    int64    `json:"at_us,omitempty"`
	PlanType        string   `json:"plan_type,omitempty"`
	UsedPercent     *float64 `json:"used,omitempty"`
	WindowEnd       int64    `json:"window_end,omitempty"`
	CreditBalance   string   `json:"credit,omitempty"`
	DevinDisabled   *bool    `json:"devin_disabled,omitempty"`
}

type deviMonSettlementAccount struct {
	Closing       deviMonSettlementObservation
	BeforeReset   *deviMonSettlementObservation
	CardApplied   bool
	CardAttemptAt int64
	ManualCards   []model.DeviMonCardObservation
}

func (account DeviMonAccount) settlementObservation(key, credential string) deviMonSettlementObservation {
	reading := deviMonSettlementObservation{Key: key, DevinCredential: credential, ObservedAtUS: account.quotaObservedAtUS,
		PlanType: strings.ToLower(strings.TrimSpace(account.PlanType)), DevinDisabled: account.DevinDisabled}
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

func finishScheduledDeviMon(ctx context.Context, task *model.SystemTask, runnerID string, snapshot *DeviMonSnapshot, collectionErr error, finishedAt int64) error {
	row := model.DeviMonSettlement{TaskID: task.TaskID, Issues: []string{}, WeeklyBasis: deviMonWeeklyBasisEquivalent}
	var accounts []deviMonSettlementAccount
	if collectionErr != nil {
		row.EndAt = finishedAt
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
	readings := make([]deviMonSettlementObservation, 0, len(accounts))
	for _, account := range accounts {
		reading := account.Closing
		reading.FullPool = row.PoolMatched
		reading.DevinOnlyPool = snapshot.settlementDevinOnlyPool
		readings = append(readings, reading)
	}
	row.Observations, err = common.Marshal(readings)
	if err != nil {
		return err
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
		if err := loadDeviMonManualCards(ctx, baseline, accounts); err != nil {
			return err
		}
		switch {
		case row.EndAt-previous.EndAt > int64(model.DeviMonMaxRevenueWindow/time.Second):
			row.Issues = append(row.Issues, "revenue_window_too_wide")
		case !row.ConsumeLogEnabled || !previous.ConsumeLogEnabled:
			row.Issues = append(row.Issues, "consume_log_unavailable")
		default:
			logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			quota, charges, unconfirmed, err := model.GetDeviMonRevenueQuota(logCtx, previous.EndAt, row.EndAt)
			cancel()
			if err != nil {
				logger.LogWarn(ctx, common.LogText("Devin channel revenue unavailable: %v", err))
				row.Issues = append(row.Issues, "revenue_unavailable")
			} else {
				row.RevenueQuota = &quota
				row.RevenueChargeEntries = &charges
				if unconfirmed {
					row.Issues = append(row.Issues, model.DeviMonUnconfirmedGPTSettlement)
				}
				if row.QuotaPerUSD == nil || previous.QuotaPerUSD == nil || *row.QuotaPerUSD != *previous.QuotaPerUSD {
					row.Issues = append(row.Issues, "quota_per_usd_unavailable_or_changed")
				} else if usd := float64(quota) / *row.QuotaPerUSD; !math.IsInf(usd, 0) {
					row.RevenueUSD = &usd
					row.Issues = append(row.Issues, model.DeviMonGPTRevenueScope)
				}
			}
		}
	}
	settleDeviMonUsage(&row, baseline, accounts)
	if previous != nil && row.RevenueUSD != nil {
		estimateDeviMonInterval(ctx, &row, baseline, readings)
	}
	return model.FinishDeviMonCollection(ctx, task.TaskID, runnerID, snapshot, &row, collectionErr)
}

func loadDeviMonManualCards(ctx context.Context, previous []deviMonSettlementObservation, accounts []deviMonSettlementAccount) error {
	fromUS, toUS := int64(math.MaxInt64), int64(0)
	for _, reading := range previous {
		if reading.ObservedAtUS > 0 {
			fromUS = min(fromUS, reading.ObservedAtUS)
		}
	}
	for _, account := range accounts {
		toUS = max(toUS, account.Closing.ObservedAtUS)
		if account.BeforeReset != nil {
			toUS = max(toUS, account.BeforeReset.ObservedAtUS)
		}
	}
	if fromUS >= toUS || toUS-fromUS > model.DeviMonMaxRevenueWindow.Microseconds() {
		return nil
	}
	rows, err := model.GetDeviMonCardObservations(ctx, fromUS-(4*deviMonRequestTimeout).Microseconds(), toUS)
	if err != nil {
		return err
	}
	byAccount := make(map[string][]model.DeviMonCardObservation)
	for _, observation := range rows {
		byAccount[observation.AccountKey] = append(byAccount[observation.AccountKey], observation)
	}
	for i := range accounts {
		accounts[i].ManualCards = byAccount[accounts[i].Closing.Key]
	}
	return nil
}

func settleDeviMonUsage(row *model.DeviMonSettlement, previous []deviMonSettlementObservation, current []deviMonSettlementAccount) {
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
	cardResetSeen, rolloverSeen, creditIncrease := false, false, false
	tierUnverified := false
	previousHadUnpaired := false
	for _, reading := range previous {
		if reading.DevinOnlyPool != "" {
			previousHadUnpaired = true
			break
		}
	}
	sameAccounts := len(keys) == len(oldKeys) && oldKeys[""] == 0 && keys[""] == 0
	for _, account := range current {
		reading := account.Closing
		if reading.Key == "" || keys[reading.Key] != 1 {
			sameAccounts = false
			continue
		}
		if reading.UsedPercent != nil {
			row.BalanceObservedAt = max(row.BalanceObservedAt, reading.ObservedAtUS/1e6)
			if tier, ok := deviMonPlanTier(reading.PlanType); ok {
				remainingWeekly += (100 - *reading.UsedPercent) * tier.Weight
				weeklyBalanceCount++
			}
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
			if deviMonNewAccountStartedInInterval(reading, *row.StartAt, row.EndAt, previousHadUnpaired) {
				if weight, tierKnown := deviMonWeeklyWeight(reading.PlanType, reading.PlanType); tierKnown {
					weeklySpent += *reading.UsedPercent * weight
					knownWeekly = true
					row.WeeklyComparableAccounts++
				} else {
					tierUnverified = true
				}
			}
			continue
		}
		prior := old[reading.Key]
		before := reading
		if account.BeforeReset != nil {
			before = *account.BeforeReset
		}
		weekly := deviMonWeeklyWithManualCards(prior, before, account.CardAttemptAt, account.ManualCards, account.BeforeReset == nil)
		if account.BeforeReset != nil {
			// A card reset changes the account's window, so exclude this account's
			// weekly points for the interval while still recording billed revenue.
			weekly.cardReset = weekly.cardReset || account.CardApplied
			weekly.complete = false
		}
		used, matched, increased := deviMonCreditChange(prior, before)
		if account.BeforeReset != nil {
			after, afterMatched, afterIncreased := deviMonCreditChange(before, reading)
			used = used.Add(after)
			matched = matched && afterMatched
			increased = increased || afterIncreased
		}
		cardResetSeen = cardResetSeen || weekly.cardReset
		rolloverSeen = rolloverSeen || weekly.rollover
		creditIncrease = creditIncrease || increased
		weight, tierKnown := deviMonWeeklyWeight(prior.PlanType, reading.PlanType)
		// An account this interval cannot measure is skipped instead of voiding
		// the whole interval; the accounts that could be measured still settle.
		if reading.DevinCredential == "" || !weekly.complete || !matched {
			continue
		}
		// Credit is an absolute balance, so an account whose tier is unknown
		// or changed still settles its credit; only its weekly points, which
		// have no weight, are left out.
		if tierKnown {
			weeklySpent += weekly.points * weight
			knownWeekly = true
			row.WeeklyComparableAccounts++
		} else {
			tierUnverified = true
		}
		creditSpent = creditSpent.Add(used)
		knownCredit = true
		row.CreditComparableAccounts++
	}
	if weeklyBalanceCount > 0 {
		row.WeeklyRemainingPoints = &remainingWeekly
	}
	if creditBalanceCount > 0 {
		value := remainingCredit.InexactFloat64()
		row.CreditRemaining = &value
	}
	if weeklyBalanceCount == 0 || weeklyBalanceCount < row.EligibleAccounts {
		row.Issues = append(row.Issues, "weekly_balance_incomplete")
	}
	if creditBalanceCount == 0 || creditBalanceCount < row.EligibleAccounts {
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
	if cardResetSeen {
		row.Issues = append(row.Issues, "weekly_card_reset")
	}
	if rolloverSeen {
		row.Issues = append(row.Issues, "weekly_window_rolled_over")
	}
	if creditIncrease {
		row.Issues = append(row.Issues, "credit_balance_increased")
	}
	if tierUnverified {
		row.Issues = append(row.Issues, "weekly_tier_unverified")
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
	if weeklySpent > 0 && creditSpent.IsPositive() {
		row.Issues = append(row.Issues, "mixed_resource_use")
	} else if weeklyComplete && creditComplete && weeklySpent == 0 && creditSpent.IsZero() {
		row.Issues = append(row.Issues, "no_observed_usage")
	}
}

type deviMonWeeklyUsage struct {
	points    float64
	complete  bool
	rollover  bool
	cardReset bool
}

func deviMonNewAccountStartedInInterval(reading deviMonSettlementObservation, startAt, endAt int64, previousHadUnpaired bool) bool {
	if previousHadUnpaired || reading.DevinCredential == "" || reading.UsedPercent == nil || reading.ObservedAtUS <= 0 || reading.WindowEnd <= reading.ObservedAtUS/1e6 {
		return false
	}
	windowStart := reading.WindowEnd - deviMonWeeklySeconds
	return windowStart >= startAt && windowStart <= endAt && windowStart <= reading.ObservedAtUS/1e6
}

func deviMonWeeklyWithManualCards(prior, next deviMonSettlementObservation, lastAttempt int64, cards []model.DeviMonCardObservation, checkUnknownReset bool) deviMonWeeklyUsage {
	if prior.ObservedAtUS <= 0 || next.ObservedAtUS <= prior.ObservedAtUS {
		return deviMonWeeklyUsage{}
	}
	anchor := prior
	usage := deviMonWeeklyUsage{complete: true}
	matchedLastAttempt := false
	for _, card := range cards {
		if card.AttemptedAtUS > next.ObservedAtUS {
			break
		}
		if card.AttemptedAtUS/1e6 == lastAttempt {
			matchedLastAttempt = true
		}
		if card.Rejected || (card.AfterObservedAtUS > 0 && card.AfterObservedAtUS <= prior.ObservedAtUS) {
			continue
		}
		beganBeforeBaseline := card.AttemptedAtUS <= prior.ObservedAtUS
		if beganBeforeBaseline && card.AfterUsedPercent != nil && !deviMonSameWeeklyWindow(card.AfterWindowEnd, card.BeforeWindowEnd) &&
			deviMonSameWeeklyWindow(prior.WindowEnd, card.AfterWindowEnd) {
			continue
		}
		// A card reset occurred in this interval: skip this account's weekly
		// points instead of counting expired allowance as usage.
		usage.cardReset = true
		usage.complete = false
		return usage
	}
	unknownReset := checkUnknownReset && !matchedLastAttempt && lastAttempt > prior.ObservedAtUS/1e6 && lastAttempt <= next.ObservedAtUS/1e6
	delta, comparable, rollover := deviMonWeeklyChange(anchor, next, unknownReset)
	usage.points += delta
	usage.complete = usage.complete && comparable
	usage.rollover = usage.rollover || rollover
	return usage
}

const deviMonWeeklyClockSkewSeconds = 1

func deviMonSameWeeklyWindow(first, second int64) bool {
	return first > 0 && second > 0 && first-second <= deviMonWeeklyClockSkewSeconds && second-first <= deviMonWeeklyClockSkewSeconds
}

func deviMonWeeklyChange(prior, next deviMonSettlementObservation, cardAttempt bool) (points float64, complete, rollover bool) {
	if cardAttempt || prior.ObservedAtUS <= 0 || next.ObservedAtUS <= prior.ObservedAtUS || prior.UsedPercent == nil || next.UsedPercent == nil ||
		prior.WindowEnd <= prior.ObservedAtUS/1e6 || next.WindowEnd <= next.ObservedAtUS/1e6 {
		return 0, false, false
	}
	if deviMonSameWeeklyWindow(prior.WindowEnd, next.WindowEnd) {
		if *next.UsedPercent >= *prior.UsedPercent {
			return *next.UsedPercent - *prior.UsedPercent, true, false
		}
		return 0, false, false
	}
	oldWindowStart := prior.WindowEnd - deviMonWeeklySeconds
	newWindowStart := next.WindowEnd - deviMonWeeklySeconds
	if prior.ObservedAtUS/1e6 < oldWindowStart-deviMonWeeklyClockSkewSeconds ||
		next.ObservedAtUS/1e6 < prior.WindowEnd || newWindowStart > next.ObservedAtUS/1e6 ||
		newWindowStart < prior.WindowEnd-deviMonWeeklyClockSkewSeconds || newWindowStart-prior.WindowEnd >= deviMonWeeklySeconds {
		return 0, false, false
	}
	// A natural weekly rollover invalidates this account's delta for the
	// interval: skip its weekly points instead of counting expired allowance.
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
