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
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, " Devin@Example.com ", DeviMonNoteUpdate{Remark: new("first")}))
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, "devin@example.com", DeviMonNoteUpdate{Remark: new("  续费\n待确认  ")}))
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, "other@example.com", DeviMonNoteUpdate{Remark: new("independent")}))
			remarks, cards, err := GetDeviMonAccountNotes(ctx)
			require.NoError(t, err)
			assert.Empty(t, cards)
			assert.Equal(t, map[string]string{"devin@example.com": "续费\n待确认", "other@example.com": "independent"}, remarks)
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, "DEVIN@example.com", DeviMonNoteUpdate{Remark: new("  ")}))
			remarks, cards, err = GetDeviMonAccountNotes(ctx)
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
			type priorRemark struct {
				Email  string `gorm:"type:varchar(254);primaryKey"`
				Remark string `gorm:"type:varchar(255);not null"`
			}
			old := db.Table(db.NamingStrategy.TableName("DeviMonAccountRemark"))
			require.NoError(t, old.AutoMigrate(&priorRemark{}))
			require.NoError(t, old.Create(&priorRemark{Email: saved.DevinEmail, Remark: "after upgrade"}).Error)
			require.NoError(t, db.AutoMigrate(&DeviMonAccountRemark{}))
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, saved.DevinEmail, DeviMonNoteUpdate{DevinCard: new("  Team A "), ChatGPTCard: new("Team B")}))
			require.NoError(t, db.AutoMigrate(&DeviMonChatGPTAccount{}, &DeviMonRemoval{}, &DeviMonAccountRemark{}))
			reloaded, err := GetDeviMonChatGPTAccount(ctx, saved.Email)
			require.NoError(t, err)
			assert.Equal(t, saved, reloaded)
			remarks, cards, err = GetDeviMonAccountNotes(ctx)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{saved.DevinEmail: "after upgrade"}, remarks)
			assert.Equal(t, DeviMonAccountCards{DevinCard: "Team A", ChatGPTCard: "Team B"}, cards[saved.DevinEmail])
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, saved.DevinEmail, DeviMonNoteUpdate{Remark: new(""), DevinCard: new("")}))
			remarks, cards, err = GetDeviMonAccountNotes(ctx)
			require.NoError(t, err)
			assert.Empty(t, remarks)
			assert.Equal(t, DeviMonAccountCards{ChatGPTCard: "Team B"}, cards[saved.DevinEmail])
			require.NoError(t, UpdateDeviMonAccountNotes(ctx, saved.DevinEmail, DeviMonNoteUpdate{ChatGPTCard: new("")}))
			_, cards, err = GetDeviMonAccountNotes(ctx)
			require.NoError(t, err)
			assert.Empty(t, cards)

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
