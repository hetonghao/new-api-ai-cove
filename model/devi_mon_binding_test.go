package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// The binding column and the removal marker have to converge on a fresh
// install and on a repeated startup, on every database the gateway supports.
func TestDeviMonBindingAndRemovalDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&DeviMonChatGPTAccount{}, &DeviMonRemoval{}))
			}
			ctx := context.Background()
			t.Cleanup(func() {
				require.NoError(t, db.Where("1 = 1").Delete(&DeviMonChatGPTAccount{}).Error)
				require.NoError(t, db.Where("1 = 1").Delete(&DeviMonRemoval{}).Error)
			})

			require.NoError(t, SaveDeviMonChatGPTAccount(ctx, &DeviMonChatGPTAccount{
				Email: " Session@Example.com ", AccountID: "acct", Channel: DeviMonChannelChatGPT,
				SessionToken: "cipher-one", AccessToken: "cipher-access", DevinEmail: " Devin@Example.com ",
			}))
			saved, err := GetDeviMonChatGPTAccount(ctx, "session@example.com")
			require.NoError(t, err)
			require.Equal(t, "devin@example.com", saved.DevinEmail)

			// A paste without a target must not silently unpair the row.
			require.NoError(t, SaveDeviMonChatGPTAccount(ctx, &DeviMonChatGPTAccount{
				Email: "session@example.com", AccountID: "acct", Channel: DeviMonChannelChatGPT,
				SessionToken: "cipher-two", AccessToken: "cipher-access",
			}))
			saved, err = GetDeviMonChatGPTAccount(ctx, "session@example.com")
			require.NoError(t, err)
			require.Equal(t, "devin@example.com", saved.DevinEmail)
			require.Equal(t, "cipher-two", saved.SessionToken)

			// A new target replaces the old one.
			require.NoError(t, SaveDeviMonChatGPTAccount(ctx, &DeviMonChatGPTAccount{
				Email: "session@example.com", AccountID: "acct", Channel: DeviMonChannelChatGPT,
				SessionToken: "cipher-two", AccessToken: "cipher-access", DevinEmail: "other@example.com",
			}))
			saved, err = GetDeviMonChatGPTAccount(ctx, "session@example.com")
			require.NoError(t, err)
			require.Equal(t, "other@example.com", saved.DevinEmail)

			require.NoError(t, SaveDeviMonRemoval(ctx, " Row@Example.com ", 120))
			removals, err := GetDeviMonRemovals(ctx)
			require.NoError(t, err)
			require.Len(t, removals, 1)
			require.EqualValues(t, 120, removals["row@example.com"].SnapshotStartedAtUS)

			require.NoError(t, SaveDeviMonRemoval(ctx, "row@example.com", 480))
			removals, err = GetDeviMonRemovals(ctx)
			require.NoError(t, err)
			require.Len(t, removals, 1)
			require.EqualValues(t, 480, removals["row@example.com"].SnapshotStartedAtUS)

			require.NoError(t, DeleteDeviMonRemovalsBefore(ctx, 500))
			removals, err = GetDeviMonRemovals(ctx)
			require.NoError(t, err)
			require.Empty(t, removals)

			// Restoring an account drops only the markers of the mailboxes it
			// serves again, and an empty list deletes nothing.
			require.NoError(t, SaveDeviMonRemoval(ctx, " Row@Example.com ", 120))
			require.NoError(t, SaveDeviMonRemoval(ctx, "other@example.com", 120))
			require.NoError(t, DeleteDeviMonRemovals(ctx, "ROW@example.com", "  "))
			removals, err = GetDeviMonRemovals(ctx)
			require.NoError(t, err)
			require.Len(t, removals, 1)
			require.Contains(t, removals, "other@example.com")

			require.NoError(t, DeleteDeviMonRemovals(ctx))
			removals, err = GetDeviMonRemovals(ctx)
			require.NoError(t, err)
			require.Len(t, removals, 1)
		})
	}
}
