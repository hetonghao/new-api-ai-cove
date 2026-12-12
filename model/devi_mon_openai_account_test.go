package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeviMonOpenAIAccountDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			// A fresh install and a repeated startup both have to converge.
			for range 2 {
				require.NoError(t, db.AutoMigrate(&DeviMonOpenAIAccount{}))
			}
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&DeviMonOpenAIAccount{})) })
			ctx := t.Context()

			require.NoError(t, SaveDeviMonOpenAIAccount(ctx, &DeviMonOpenAIAccount{Email: " Owner@Example.com ", AdminKey: "cipher-one", LimitUSD: 200}))
			saved, err := GetDeviMonOpenAIAccount(ctx, "owner@example.com")
			require.NoError(t, err)
			require.Equal(t, "cipher-one", saved.AdminKey)
			require.Equal(t, 200.0, saved.LimitUSD)

			// Saving again updates the same mailbox instead of adding a row.
			require.NoError(t, SaveDeviMonOpenAIAccount(ctx, &DeviMonOpenAIAccount{Email: "OWNER@example.com", AdminKey: "cipher-two", LimitUSD: 150.5}))
			rows, err := GetDeviMonOpenAIAccounts(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, "cipher-two", rows["owner@example.com"].AdminKey)
			require.Equal(t, 150.5, rows["owner@example.com"].LimitUSD)

			require.NoError(t, DeleteDeviMonOpenAIAccount(ctx, "Owner@Example.com"))
			_, err = GetDeviMonOpenAIAccount(ctx, "owner@example.com")
			require.ErrorIs(t, err, ErrDeviMonOpenAIAccountMissing)

			type priorAccount struct {
				Email     string  `gorm:"type:varchar(254);primaryKey"`
				AdminKey  string  `gorm:"type:text"`
				LimitUSD  float64 `gorm:"not null;default:0"`
				CreatedAt int64   `gorm:"not null;default:0"`
				UpdatedAt int64   `gorm:"not null;default:0"`
			}
			require.NoError(t, db.Migrator().DropTable(&DeviMonOpenAIAccount{}))
			if dialect == "postgres" {
				pool, err := db.DB()
				require.NoError(t, err)
				pool.SetMaxIdleConns(0)
				pool.SetMaxIdleConns(1)
			}
			table := db.NamingStrategy.TableName("DeviMonOpenAIAccount")
			require.NoError(t, db.Table(table).AutoMigrate(&priorAccount{}))
			require.NoError(t, db.Table(table).Create(&priorAccount{Email: "legacy@example.com", AdminKey: "cipher", LimitUSD: 200}).Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&DeviMonOpenAIAccount{}))
			}
			legacy, err := GetDeviMonOpenAIAccount(ctx, "legacy@example.com")
			require.NoError(t, err)
			assert.Equal(t, "cipher", legacy.AdminKey)
			assert.Nil(t, legacy.ChannelKeyRef)
			ref := "8:fake-reference"
			legacy.ChannelKeyRef = &ref
			require.NoError(t, SaveDeviMonOpenAIAccount(ctx, &legacy))
			refs, err := DeviMonLinkedKeyRefs(ctx)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"legacy@example.com": ref}, refs)
			require.Error(t, SaveDeviMonOpenAIAccount(ctx, &DeviMonOpenAIAccount{Email: "other@example.com", ChannelKeyRef: &ref}))
			rows, err = GetDeviMonOpenAIAccounts(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			assert.Equal(t, "cipher", rows[legacy.Email].AdminKey)
		})
	}
}
