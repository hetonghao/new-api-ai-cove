package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The binding column and the removal marker have to converge on a fresh
// install and on a repeated startup, on every database the gateway supports.
func TestDeviMonBindingAndRemovalDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := useSystemTaskMatrixDB(t, dialect)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&DeviMonChatGPTAccount{}, &DeviMonRemoval{}, &DeviMonAccountRemark{}))
			}
			ctx := context.Background()
			t.Cleanup(func() {
				require.NoError(t, db.Where("1 = 1").Delete(&DeviMonChatGPTAccount{}).Error)
				require.NoError(t, db.Where("1 = 1").Delete(&DeviMonRemoval{}).Error)
				require.NoError(t, db.Migrator().DropTable(&DeviMonAccountRemark{}))
			})
			require.NoError(t, SetDeviMonAccountRemark(ctx, " Devin@Example.com ", "first"))
			require.NoError(t, SetDeviMonAccountRemark(ctx, "devin@example.com", "  续费\n待确认  "))
			require.NoError(t, SetDeviMonAccountRemark(ctx, "other@example.com", "independent"))
			remarks, err := GetDeviMonAccountRemarks(ctx)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"devin@example.com": "续费\n待确认", "other@example.com": "independent"}, remarks)
			require.NoError(t, SetDeviMonAccountRemark(ctx, "DEVIN@example.com", "  "))
			remarks, err = GetDeviMonAccountRemarks(ctx)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"other@example.com": "independent"}, remarks)

			require.NoError(t, SaveDeviMonChatGPTAccount(ctx, &DeviMonChatGPTAccount{
				Email: " Session@Example.com ", AccountID: "acct", Channel: DeviMonChannelChatGPT,
				SessionToken: "cipher-one", AccessToken: "cipher-access", DevinEmail: " Devin@Example.com ",
			}))
			saved, err := GetDeviMonChatGPTAccount(ctx, "session@example.com")
			require.NoError(t, err)
			require.Equal(t, "devin@example.com", saved.DevinEmail)

			require.NoError(t, db.Migrator().DropTable(&DeviMonAccountRemark{}))
			require.NoError(t, db.AutoMigrate(&DeviMonChatGPTAccount{}, &DeviMonRemoval{}, &DeviMonAccountRemark{}))
			require.NoError(t, SetDeviMonAccountRemark(ctx, saved.DevinEmail, "after upgrade"))
			require.NoError(t, db.AutoMigrate(&DeviMonChatGPTAccount{}, &DeviMonRemoval{}, &DeviMonAccountRemark{}))
			reloaded, err := GetDeviMonChatGPTAccount(ctx, saved.Email)
			require.NoError(t, err)
			assert.Equal(t, saved, reloaded)
			remarks, err = GetDeviMonAccountRemarks(ctx)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{saved.DevinEmail: "after upgrade"}, remarks)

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
