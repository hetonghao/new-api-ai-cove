package model

import (
	"context"
	"strings"

	"gorm.io/gorm/clause"
)

type DeviMonAccountRemark struct {
	Email  string `gorm:"type:varchar(254);primaryKey"`
	Remark string `gorm:"type:varchar(255);not null"`
}

func SetDeviMonAccountRemark(ctx context.Context, email, remark string) error {
	row := DeviMonAccountRemark{Email: DeviMonChatGPTEmail(email), Remark: strings.TrimSpace(remark)}
	db := DB.WithContext(ctx)
	if row.Remark == "" {
		return db.Where("email = ?", row.Email).Delete(&DeviMonAccountRemark{}).Error
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "email"}},
		DoUpdates: clause.AssignmentColumns([]string{"remark"}),
	}).Create(&row).Error
}

func GetDeviMonAccountRemarks(ctx context.Context) (map[string]string, error) {
	var rows []DeviMonAccountRemark
	if err := DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	remarks := make(map[string]string, len(rows))
	for _, row := range rows {
		remarks[row.Email] = row.Remark
	}
	return remarks, nil
}
