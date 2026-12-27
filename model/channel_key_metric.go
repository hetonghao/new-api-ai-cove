package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A key's position can change. Keep measurements with the same non-secret
// reference used for the OpenAI balance link, independently of channel_info.
type ChannelKeyMetric struct {
	KeyRef       string `gorm:"type:varchar(96);primaryKey"`
	ChannelID    int    `gorm:"index;not null"`
	UsedQuota    int64  `gorm:"bigint;not null;default:0"`
	ResponseTime int
	TestTime     int64
}

func recordKeyUsage(channelID int, key string, quota int) error {
	if key == "" || quota == 0 {
		return nil
	}
	ch := Channel{Id: channelID}
	metric := ChannelKeyMetric{ChannelID: channelID, KeyRef: ch.KeyRef(key), UsedQuota: int64(quota)}
	return DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key_ref"}}, DoUpdates: clause.Assignments(map[string]any{
		"used_quota": gorm.Expr("? + ?", clause.Column{Table: clause.CurrentTable, Name: "used_quota"}, quota),
	})}).Create(&metric).Error
}

func RecordKeyTest(channelID int, ref string, ms int) error {
	metric := ChannelKeyMetric{KeyRef: ref, ChannelID: channelID, ResponseTime: ms, TestTime: common.GetTimestamp()}
	return DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key_ref"}}, DoUpdates: clause.AssignmentColumns([]string{"response_time", "test_time"})}).Create(&metric).Error
}

func ChannelKeyMetrics(channelID int) (map[string]ChannelKeyMetric, error) {
	var rows []ChannelKeyMetric
	if err := DB.Where("channel_id = ?", channelID).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[string]ChannelKeyMetric, len(rows))
	for _, row := range rows {
		result[row.KeyRef] = row
	}
	return result, nil
}
