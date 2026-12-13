package model

import (
	"context"
	"strings"

	"gorm.io/gorm/clause"
)

type DeviMonAccountRemark struct {
	Email               string `gorm:"type:varchar(254);primaryKey"`
	Remark              string `gorm:"type:varchar(255);not null"`
	DeviMonAccountCards `gorm:"embedded"`
}

type DeviMonAccountCards struct {
	DevinCard   string `json:"devin_card" gorm:"type:varchar(255);not null;default:''"`
	ChatGPTCard string `json:"chatgpt_card" gorm:"column:chatgpt_card;type:varchar(255);not null;default:''"`
}

type DeviMonNoteUpdate struct {
	Remark      *string `json:"remark"`
	DevinCard   *string `json:"devin_card"`
	ChatGPTCard *string `json:"chatgpt_card"`
}

// Only update edited fields. Older clients send just the remark.
func UpdateDeviMonAccountNotes(ctx context.Context, email string, update DeviMonNoteUpdate) error {
	row := DeviMonAccountRemark{Email: DeviMonChatGPTEmail(email)}
	var columns []string
	if update.Remark != nil {
		row.Remark = strings.TrimSpace(*update.Remark)
		columns = append(columns, "remark")
	}
	if update.DevinCard != nil {
		row.DevinCard = strings.TrimSpace(*update.DevinCard)
		columns = append(columns, "devin_card")
	}
	if update.ChatGPTCard != nil {
		row.ChatGPTCard = strings.TrimSpace(*update.ChatGPTCard)
		columns = append(columns, "chatgpt_card")
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "email"}},
		DoUpdates: clause.AssignmentColumns(columns),
	}).Create(&row).Error
}

func DeleteDeviMonAccountNotes(ctx context.Context, email string) error {
	return DB.WithContext(ctx).Where("email = ?", DeviMonChatGPTEmail(email)).Delete(&DeviMonAccountRemark{}).Error
}

func GetDeviMonAccountNotes(ctx context.Context) (map[string]string, map[string]DeviMonAccountCards, error) {
	var rows []DeviMonAccountRemark
	if err := DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	remarks := make(map[string]string, len(rows))
	cards := make(map[string]DeviMonAccountCards)
	for _, row := range rows {
		if row.Remark != "" {
			remarks[row.Email] = row.Remark
		}
		if row.DevinCard != "" || row.ChatGPTCard != "" {
			cards[row.Email] = row.DeviMonAccountCards
		}
	}
	return remarks, cards, nil
}
