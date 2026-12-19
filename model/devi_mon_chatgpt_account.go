package model

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/QuantumNous/new-api/common"
)

// A Devin monitor account reads its subscription data from one of two channels:
// the Codex credential inventory inside CPA, or a ChatGPT web session stored
// here. The row is also the switch: deleting it returns the account to CPA.
const (
	DeviMonChannelCPA     = "cpa"
	DeviMonChannelChatGPT = "chatgpt"
)

var ErrDeviMonChatGPTAccountMissing = errors.New("the ChatGPT session is not stored")

// DeviMonChatGPTAccount holds one ChatGPT web session. The session cookie is the
// credential: it is exchanged for an access token on demand, so an expired
// access token costs a call, not a new sign-in. Every secret column is stored
// encrypted and never leaves the gateway.
type DeviMonChatGPTAccount struct {
	Email        string `gorm:"type:varchar(254);primaryKey"`
	AccountID    string `gorm:"type:varchar(64);not null;default:''"`
	Channel      string `gorm:"type:varchar(16);not null;default:'chatgpt'"`
	SessionToken string `gorm:"type:text"`
	AccessToken  string `gorm:"type:text"`
	// DevinEmail binds this session to a Devin account whose mailbox differs
	// from the session's own. Empty means the two are paired by email, which
	// is what every account that was never rebound looks like.
	DevinEmail string `gorm:"type:varchar(254);not null;default:'';index"`
	// ProxyURL is this account's own egress. Empty means direct, which is what
	// the production hosts do; a per-account value keeps one account behind a
	// different exit without moving every account.
	ProxyURL  string `gorm:"type:varchar(512);not null;default:''"`
	ExpiresAt int64  `gorm:"not null;default:0"`
	CreatedAt int64  `gorm:"not null;default:0"`
	UpdatedAt int64  `gorm:"not null;default:0"`
}

func DeviMonChatGPTEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func GetDeviMonChatGPTAccounts(ctx context.Context) (map[string]DeviMonChatGPTAccount, error) {
	var rows []DeviMonChatGPTAccount
	if err := DB.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	accounts := make(map[string]DeviMonChatGPTAccount, len(rows))
	for _, row := range rows {
		accounts[DeviMonChatGPTEmail(row.Email)] = row
	}
	return accounts, nil
}

func GetDeviMonChatGPTAccount(ctx context.Context, email string) (DeviMonChatGPTAccount, error) {
	var row DeviMonChatGPTAccount
	err := DB.WithContext(ctx).Where("email = ?", DeviMonChatGPTEmail(email)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DeviMonChatGPTAccount{}, ErrDeviMonChatGPTAccountMissing
	}
	return row, err
}

func SaveDeviMonChatGPTAccount(ctx context.Context, row *DeviMonChatGPTAccount) error {
	row.Email = DeviMonChatGPTEmail(row.Email)
	row.DevinEmail = DeviMonChatGPTEmail(row.DevinEmail)
	columns := []string{"account_id", "channel", "session_token", "access_token", "expires_at", "updated_at"}
	// A paste without a target keeps whatever the row was already bound to:
	// saving the same session from another row must not silently unpair it.
	if row.DevinEmail != "" {
		columns = append(columns, "devin_email")
	}
	// Keep the old Devin lookup for a retained proxy only until a new
	// session replaces it. Proxy edits are independent of session writes.
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		target := row.DevinEmail
		if target == "" {
			target = row.Email
		}
		if err := tx.Model(&DeviMonChatGPTAccount{}).
			Where("access_token = ? AND (devin_email = ? OR email = ?)", "", target, row.Email).
			Update("devin_email", "").Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "email"}},
			DoUpdates: clause.AssignmentColumns(columns),
		}).Create(row).Error
	})
}

// UpdateDeviMonChatGPTSession writes back a renewed session cookie and the
// access token it produced.
func UpdateDeviMonChatGPTSession(ctx context.Context, email, sessionToken, accessToken, accountID string, expiresAt int64) error {
	updates := map[string]any{
		"session_token": sessionToken, "access_token": accessToken,
		"expires_at": expiresAt, "updated_at": common.GetTimestamp(),
	}
	if accountID != "" {
		updates["account_id"] = accountID
	}
	return DB.WithContext(ctx).Model(&DeviMonChatGPTAccount{}).
		Where("email = ? AND access_token <> ?", DeviMonChatGPTEmail(email), "").
		Updates(updates).Error
}

// SetDeviMonChatGPTProxy stores this account's egress proxy. It is separate
// from the channel switch: either channel may need a different exit.
func SetDeviMonChatGPTProxy(ctx context.Context, email, proxyURL string) (bool, error) {
	result := DB.WithContext(ctx).Model(&DeviMonChatGPTAccount{}).
		Where("email = ?", DeviMonChatGPTEmail(email)).
		Updates(map[string]any{"proxy_url": strings.TrimSpace(proxyURL), "updated_at": common.GetTimestamp()})
	return result.RowsAffected == 1, result.Error
}

// SetDeviMonChatGPTChannel only moves the switch. The session stays, so
// switching back does not require pasting it again.
func SetDeviMonChatGPTChannel(ctx context.Context, email, channel string) (bool, error) {
	query := DB.WithContext(ctx).Model(&DeviMonChatGPTAccount{}).Where("email = ?", DeviMonChatGPTEmail(email))
	if channel == DeviMonChannelChatGPT {
		query = query.Where("access_token <> ?", "")
	}
	result := query.Updates(map[string]any{"channel": channel, "updated_at": common.GetTimestamp()})
	return result.RowsAffected == 1, result.Error
}

func DeleteDeviMonChatGPTAccount(ctx context.Context, email string) error {
	return DB.WithContext(ctx).Where("email = ?", DeviMonChatGPTEmail(email)).
		Delete(&DeviMonChatGPTAccount{}).Error
}

// ForgetDeviMonChatGPTSession keeps account settings only when a proxy is configured.
func ForgetDeviMonChatGPTSession(ctx context.Context, email string) error {
	email = DeviMonChatGPTEmail(email)
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("email = ? AND proxy_url = ?", email, "").Delete(&DeviMonChatGPTAccount{}).Error; err != nil {
			return err
		}
		return tx.Model(&DeviMonChatGPTAccount{}).Where("email = ?", email).Updates(map[string]any{
			"account_id": "", "channel": DeviMonChannelCPA,
			"session_token": "", "access_token": "",
			"expires_at": 0, "updated_at": common.GetTimestamp(),
		}).Error
	})
}
