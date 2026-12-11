package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	deviMonResetAttemptGapSeconds = 120
	deviMonRecoveredUsedPercent   = 20
)

type DeviMonExhaustionAction string

const (
	DeviMonDisableOnExhaustion DeviMonExhaustionAction = "disable"
	DeviMonUseCardOnExhaustion DeviMonExhaustionAction = "use_card"
	DeviMonSilentOnExhaustion  DeviMonExhaustionAction = "silent"
)

var ErrDeviMonInvalidPolicy = errors.New("invalid Devin quota policy")

func (a DeviMonExhaustionAction) Valid() bool {
	return a == DeviMonDisableOnExhaustion || a == DeviMonUseCardOnExhaustion || a == DeviMonSilentOnExhaustion
}

type DeviMonResetPolicy struct {
	AccountKey             string `gorm:"type:varchar(64);primaryKey"`
	Enabled                bool   `gorm:"not null;default:false"`
	SilentOnExhaustion     bool   `gorm:"not null;default:false"`
	KeepDisabledAfterReset bool   `gorm:"not null;default:false"`
	PausedCredential       string `gorm:"type:varchar(64);not null;default:''"`
	PausedWindowEnd        int64  `gorm:"not null;default:0"`
	AttemptedWindowEnd     int64  `gorm:"not null;default:0"`
	AttemptedAt            int64  `gorm:"not null;default:0"`
	HoldExhaustedUsage     bool   `gorm:"not null;default:false"`
	WaitingForQuotaReset   bool   `gorm:"not null;default:false"`
	CardQuotaObservedAtUS  int64  `gorm:"not null;default:0"`
}

type DeviMonCardQuota struct {
	ObservedAtUS int64
	UsedPercent  float64
}

func (quota DeviMonCardQuota) recovered() bool {
	return quota.UsedPercent >= 0 && quota.UsedPercent < deviMonRecoveredUsedPercent
}

// Enabled is the original use-card flag; existing rows keep their policy.
func (p DeviMonResetPolicy) ExhaustionAction() DeviMonExhaustionAction {
	if p.SilentOnExhaustion {
		return DeviMonSilentOnExhaustion
	}
	if p.Enabled {
		return DeviMonUseCardOnExhaustion
	}
	return DeviMonDisableOnExhaustion
}

func (p DeviMonResetPolicy) WaitsForQuotaReset() bool {
	return p.WaitingForQuotaReset && p.ExhaustionAction() == DeviMonUseCardOnExhaustion
}

func SetDeviMonResetPolicy(ctx context.Context, accountKey string, action DeviMonExhaustionAction, quota *DeviMonCardQuota) error {
	if !action.Valid() {
		return ErrDeviMonInvalidPolicy
	}
	if action == DeviMonUseCardOnExhaustion {
		if quota == nil {
			return ErrDeviMonInvalidPolicy
		}
		_, err := EnableDeviMonUseCard(ctx, accountKey, *quota, nil)
		return err
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "account_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"enabled", "silent_on_exhaustion", "waiting_for_quota_reset"}),
	}).Create(&DeviMonResetPolicy{AccountKey: accountKey, SilentOnExhaustion: action == DeviMonSilentOnExhaustion}).Error
}

func EnableDeviMonUseCard(ctx context.Context, accountKey string, quota DeviMonCardQuota, onExhaustion func(*DeviMonResetPolicy) (*DeviMonAccountRefresh, error)) (DeviMonResetPolicy, error) {
	var policy DeviMonResetPolicy
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&DeviMonResetPolicy{AccountKey: accountKey}).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&policy, "account_key = ?", accountKey).Error; err != nil {
			return err
		}
		waiting := quota.UsedPercent >= 100
		var reading *DeviMonAccountRefresh
		if policy.ExhaustionAction() == DeviMonUseCardOnExhaustion {
			if !policy.WaitingForQuotaReset || quota.ObservedAtUS <= policy.CardQuotaObservedAtUS {
				return nil
			}
			waiting = !quota.recovered()
		} else if waiting && onExhaustion != nil {
			var err error
			reading, err = onExhaustion(&policy)
			if err != nil {
				return err
			}
		}
		updates := policy.recordCardQuota(waiting, max(policy.CardQuotaObservedAtUS, quota.ObservedAtUS))
		policy.Enabled, policy.SilentOnExhaustion = true, false
		updates["enabled"], updates["silent_on_exhaustion"] = true, false
		if reading != nil {
			updates["paused_credential"], updates["paused_window_end"] = policy.PausedCredential, policy.PausedWindowEnd
			if err := saveDeviMonAccountRefresh(tx, reading); err != nil {
				return err
			}
		}
		return tx.Model(&policy).Updates(updates).Error
	})
	return policy, err
}

func (p *DeviMonResetPolicy) recordCardQuota(waiting bool, observedAtUS int64) map[string]any {
	updates := map[string]any{"waiting_for_quota_reset": waiting, "card_quota_observed_at_us": observedAtUS}
	if p.WaitsForQuotaReset() && !waiting {
		// Verified recovery starts a new cycle even if the upstream date stayed the same.
		p.AttemptedWindowEnd, p.HoldExhaustedUsage = 0, false
		updates["attempted_window_end"], updates["hold_exhausted_usage"] = 0, false
	}
	p.WaitingForQuotaReset, p.CardQuotaObservedAtUS = waiting, observedAtUS
	return updates
}

// A marked account has a verified exhausted reading. Keep the newest sample
// while waiting, so a late refresh cannot unlock a newer exhausted reading.
func ObserveDeviMonCardQuota(ctx context.Context, policy DeviMonResetPolicy, quota DeviMonCardQuota) (DeviMonResetPolicy, error) {
	if !policy.WaitsForQuotaReset() || quota.ObservedAtUS <= policy.CardQuotaObservedAtUS {
		return policy, nil
	}
	updated := policy
	updates := updated.recordCardQuota(!quota.recovered(), quota.ObservedAtUS)
	result := DB.WithContext(ctx).Model(&DeviMonResetPolicy{}).
		Where("account_key = ? AND waiting_for_quota_reset = ? AND card_quota_observed_at_us < ?", policy.AccountKey, true, quota.ObservedAtUS).
		Updates(updates)
	if result.RowsAffected == 1 {
		return updated, result.Error
	}
	return policy, result.Error
}

func (p DeviMonResetPolicy) AllowsCardUse(windowEnd, observedAtUS int64) bool {
	return p.ExhaustionAction() == DeviMonUseCardOnExhaustion && !p.WaitingForQuotaReset &&
		p.CardQuotaObservedAtUS <= observedAtUS && p.AttemptedWindowEnd < windowEnd
}

func GetDeviMonResetPolicies(ctx context.Context) (map[string]DeviMonResetPolicy, error) {
	var rows []DeviMonResetPolicy
	if err := DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	policies := make(map[string]DeviMonResetPolicy, len(rows))
	for _, row := range rows {
		policies[row.AccountKey] = row
	}
	return policies, nil
}

func GetDeviMonResetPolicy(ctx context.Context, accountKey string) (DeviMonResetPolicy, error) {
	var policy DeviMonResetPolicy
	err := DB.WithContext(ctx).Where("account_key = ?", accountKey).Find(&policy).Error
	return policy, err
}

func DeleteDeviMonResetPolicy(ctx context.Context, accountKey string) error {
	return DB.WithContext(ctx).Where("account_key = ?", accountKey).
		Delete(&DeviMonResetPolicy{}).Error
}

func SetDeviMonResumeAfterReset(ctx context.Context, accountKey string, enable bool) error {
	fields := []string{"keep_disabled_after_reset"}
	if !enable {
		fields = append(fields, "paused_credential", "paused_window_end")
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "account_key"}}, DoUpdates: clause.AssignmentColumns(fields),
	}).Create(&DeviMonResetPolicy{AccountKey: accountKey, KeepDisabledAfterReset: !enable}).Error
}

// Serialize the decision with policy edits on either gateway. No quota or
// subscription probe runs under this lock; the CPA management call is bounded.
func UpdateDeviMonQuotaPause(ctx context.Context, key string, task *SystemTask, apply func(*DeviMonResetPolicy) error) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&DeviMonResetPolicy{AccountKey: key}).Error; err != nil {
			return err
		}
		var p DeviMonResetPolicy
		if err := lockForUpdate(tx).First(&p, "account_key = ?", key).Error; err != nil {
			return err
		}
		if task != nil {
			var count int64
			if err := tx.Model(&SystemTaskLock{}).Where("type = ? AND task_id = ? AND locked_by = ? AND locked_until >= ?", task.Type, task.TaskID, task.LockedBy, time.Now().Unix()).Count(&count).Error; err != nil || count == 0 {
				return err
			}
		}
		name, end := p.PausedCredential, p.PausedWindowEnd
		if err := apply(&p); err != nil {
			return err
		}
		if name == p.PausedCredential && end == p.PausedWindowEnd {
			return nil
		}
		return tx.Model(&p).Updates(map[string]any{"paused_credential": p.PausedCredential, "paused_window_end": p.PausedWindowEnd}).Error
	})
}

func ForgetDeviMonQuotaPause(ctx context.Context, credential string) error {
	return DB.WithContext(ctx).Model(&DeviMonResetPolicy{}).Where("paused_credential = ?", credential).Updates(map[string]any{"paused_credential": "", "paused_window_end": 0}).Error
}

// The claim is durable before the POST: another node must not spend a second
// card from the same reading even if the first response was lost.
func ClaimDeviMonReset(ctx context.Context, accountKey string, windowEnd, observedAtUS, now int64, task *SystemTask) (bool, error) {
	return claimDeviMonReset(DB.WithContext(ctx), accountKey, windowEnd, observedAtUS, now, task)
}

func claimDeviMonReset(db *gorm.DB, accountKey string, windowEnd, observedAtUS, now int64, task *SystemTask) (bool, error) {
	claim := db.Model(&DeviMonResetPolicy{}).
		Where("account_key = ? AND enabled = ? AND silent_on_exhaustion = ? AND attempted_window_end < ? AND attempted_at <= ?", accountKey, true, false, windowEnd, now-deviMonResetAttemptGapSeconds).
		Where("waiting_for_quota_reset = ? AND card_quota_observed_at_us <= ?", false, observedAtUS)
	if task != nil {
		lease := db.Model(&SystemTaskLock{}).Select("1").Where("type = ? AND task_id = ? AND locked_by = ? AND locked_until >= ?", task.Type, task.TaskID, task.LockedBy, now)
		claim = claim.Where("EXISTS (?)", lease)
	}
	result := claim.Updates(map[string]any{"attempted_window_end": windowEnd, "attempted_at": now, "hold_exhausted_usage": true})
	return result.RowsAffected == 1, result.Error
}

func ReleaseDeviMonUsageHold(ctx context.Context, accountKey string, windowEnd, attemptedAt int64) error {
	return DB.WithContext(ctx).Model(&DeviMonResetPolicy{}).
		Where("account_key = ? AND attempted_window_end = ? AND attempted_at = ?", accountKey, windowEnd, attemptedAt).
		Update("hold_exhausted_usage", false).Error
}
