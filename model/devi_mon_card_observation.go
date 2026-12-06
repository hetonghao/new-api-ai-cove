package model

import (
	"context"

	"gorm.io/gorm"
)

type DeviMonCardObservation struct {
	AccountKey         string `gorm:"type:varchar(64);primaryKey"`
	AttemptedAtUS      int64  `gorm:"primaryKey;autoIncrement:false;index"`
	BeforeObservedAtUS int64
	BeforeWindowEnd    int64
	BeforeUsedPercent  *float64
	AfterObservedAtUS  int64
	AfterWindowEnd     int64
	AfterUsedPercent   *float64
	Rejected           bool
}

func ClaimObservedDeviMonReset(ctx context.Context, observation *DeviMonCardObservation, observedAtUS int64) (bool, error) {
	var claimed bool
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		claimed, err = claimDeviMonReset(tx, observation.AccountKey, observation.BeforeWindowEnd, observedAtUS, observation.AttemptedAtUS/1e6, nil)
		if err != nil || !claimed {
			return err
		}
		return tx.Create(observation).Error
	})
	return err == nil && claimed, err
}

func FinishDeviMonCardObservation(ctx context.Context, observation *DeviMonCardObservation) error {
	return DB.WithContext(ctx).Model(observation).Select("AfterObservedAtUS", "AfterWindowEnd", "AfterUsedPercent", "Rejected").Updates(observation).Error
}

func GetDeviMonCardObservations(ctx context.Context, fromUS, toUS int64) ([]DeviMonCardObservation, error) {
	var rows []DeviMonCardObservation
	err := DB.WithContext(ctx).Where("attempted_at_us >= ? AND attempted_at_us <= ?", fromUS, toUS).Order("attempted_at_us").Find(&rows).Error
	return rows, err
}
