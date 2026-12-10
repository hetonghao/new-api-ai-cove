package model

import (
	"testing"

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
		})
	}
}
