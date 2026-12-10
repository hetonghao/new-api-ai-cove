package model

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/QuantumNous/new-api/common"
)

var ErrDeviMonOpenAIAccountMissing = errors.New("the OpenAI admin key is not stored")

// DeviMonOpenAIAccount binds one monitor account to the OpenAI organization
// whose spend it reports. The admin key is a credential: it is stored
// encrypted and never leaves the gateway. LimitUSD is the credit granted per
// ChatGPT subscription cycle, so the displayed balance is limit minus the
// spend measured since that cycle started.
type DeviMonOpenAIAccount struct {
	Email     string  `gorm:"type:varchar(254);primaryKey"`
	AdminKey  string  `gorm:"type:text"`
	LimitUSD  float64 `gorm:"not null;default:0"`
	CreatedAt int64   `gorm:"not null;default:0"`
	UpdatedAt int64   `gorm:"not null;default:0"`
}

func DeviMonOpenAIEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func GetDeviMonOpenAIAccounts(ctx context.Context) (map[string]DeviMonOpenAIAccount, error) {
	var rows []DeviMonOpenAIAccount
	if err := DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	accounts := make(map[string]DeviMonOpenAIAccount, len(rows))
	for _, row := range rows {
		accounts[DeviMonOpenAIEmail(row.Email)] = row
	}
	return accounts, nil
}

func GetDeviMonOpenAIAccount(ctx context.Context, email string) (DeviMonOpenAIAccount, error) {
	var row DeviMonOpenAIAccount
	err := DB.WithContext(ctx).Where("email = ?", DeviMonOpenAIEmail(email)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DeviMonOpenAIAccount{}, ErrDeviMonOpenAIAccountMissing
	}
	return row, err
}

func SaveDeviMonOpenAIAccount(ctx context.Context, row *DeviMonOpenAIAccount) error {
	row.Email = DeviMonOpenAIEmail(row.Email)
	now := common.GetTimestamp()
	if row.CreatedAt == 0 {
		row.CreatedAt = now
	}
	row.UpdatedAt = now
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "email"}},
		DoUpdates: clause.AssignmentColumns([]string{"admin_key", "limit_usd", "updated_at"}),
	}).Create(row).Error
}

func DeleteDeviMonOpenAIAccount(ctx context.Context, email string) error {
	return DB.WithContext(ctx).Where("email = ?", DeviMonOpenAIEmail(email)).
		Delete(&DeviMonOpenAIAccount{}).Error
}
