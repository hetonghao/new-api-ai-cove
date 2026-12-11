package model

import (
	"context"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

// A removal hides one account from the collection it was deleted from. A newer
// collection that still sees the account is honest evidence that it came back,
// so the marker only applies to the snapshot it was written for.
type DeviMonRemoval struct {
	Email               string `gorm:"type:varchar(254);primaryKey"`
	SnapshotStartedAtUS int64  `gorm:"not null;default:0"`
	CreatedAt           int64  `gorm:"not null;default:0"`
}

func DeviMonRemovalEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func SaveDeviMonRemoval(ctx context.Context, email string, snapshotStartedAtUS int64) error {
	row := DeviMonRemoval{
		Email:               DeviMonRemovalEmail(email),
		SnapshotStartedAtUS: snapshotStartedAtUS,
		CreatedAt:           common.GetTimestamp(),
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "email"}},
		DoUpdates: clause.AssignmentColumns([]string{"snapshot_started_at_us", "created_at"}),
	}).Create(&row).Error
}

func GetDeviMonRemovals(ctx context.Context) (map[string]DeviMonRemoval, error) {
	var rows []DeviMonRemoval
	if err := DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	removals := make(map[string]DeviMonRemoval, len(rows))
	for _, row := range rows {
		removals[row.Email] = row
	}
	return removals, nil
}

// A collection that started after the marker replaces the snapshot it was
// written for, so the marker no longer describes anything the list shows.
func DeleteDeviMonRemovalsBefore(ctx context.Context, snapshotStartedAtUS int64) error {
	return DB.WithContext(ctx).Where("snapshot_started_at_us < ?", snapshotStartedAtUS).
		Delete(&DeviMonRemoval{}).Error
}
