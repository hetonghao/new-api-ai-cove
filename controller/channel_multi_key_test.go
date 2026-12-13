package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiKeyEnableRestoresOnlyExhaustedChannels(t *testing.T) {
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousCache, previousRedis, previousSQLite := common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousType, previousLogType)
		common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled, common.SQLitePath = previousMaster, previousCache, previousRedis, previousSQLite
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.MemoryCacheEnabled, common.RedisEnabled = false, false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "channel.db")
	require.NoError(t, model.InitDB())
	database := model.DB
	sqlDB, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	model.LOG_DB = database
	common.SetLogDatabaseType(common.MainDatabaseType())
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}, &model.Log{}, &model.AuditLog{}))
	root := &model.User{Username: "multi-key-review-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, database.Create(root).Error)
	t.Cleanup(func() { require.NoError(t, database.Unscoped().Delete(root).Error) })
	versionQuery := "SELECT VERSION()"
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, database.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database=%s version=%s", common.MainDatabaseType(), version)

	t.Run("manage settings and enable the channel without resetting its disabled keys", func(t *testing.T) {
		channel := &model.Channel{Name: t.Name(), Type: 1, Key: "alpha\nbeta\ngamma", Status: common.ChannelStatusManuallyDisabled, Models: "test-model", Group: "default",
			ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModeWeighted, MultiKeySize: 3, MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled, 1: common.ChannelStatusAutoDisabled}}}
		require.NoError(t, channel.Insert())
		t.Cleanup(func() { require.NoError(t, channel.Delete()) })
		requestKeys := func(request MultiKeyManageRequest, wantSuccess bool) MultiKeyStatusResponse {
			t.Helper()
			request.ChannelId = channel.Id
			body, err := common.Marshal(request)
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Set("id", root.Id)
			c.Set("role", common.RoleRootUser)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/multi_key/manage", bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			ManageMultiKeys(c)
			var response struct {
				Success bool                   `json:"success"`
				Data    MultiKeyStatusResponse `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.Equal(t, wantSuccess, response.Success, recorder.Body.String())
			return response.Data
		}
		manage := func(request MultiKeyManageRequest) MultiKeyStatusResponse {
			t.Helper()
			return requestKeys(request, true)
		}
		list := MultiKeyManageRequest{Action: "get_key_status"}
		key := manage(list).Keys[2]
		assert.NotContains(t, key.KeyPreview, "gamma")
		policy := model.ChannelKeyPolicy{Name: "primary", Weight: 70, Priority: 10, SkipAutoDisable: true}
		manage(MultiKeyManageRequest{Action: "update_key_policy", KeyIndex: &key.Index, KeyRef: key.KeyRef, Policy: &policy})
		manage(MultiKeyManageRequest{Action: "update_key_retries", Retries: common.GetPointer(2)})
		require.True(t, model.UpdateChannelStatus(channel.Id, "", common.ChannelStatusEnabled, "manual operation"))
		result := manage(list)
		assert.Equal(t, 2, result.Retries)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, result.Keys[0].Status)
		assert.Equal(t, common.ChannelStatusAutoDisabled, result.Keys[1].Status)
		assert.Equal(t, policy, result.Keys[2].Policy)
		require.NotNil(t, result.AutoKeyWeight)
		assert.False(t, *result.AutoKeyWeight)
		manage(MultiKeyManageRequest{Action: "update_key_field", KeyIndex: &key.Index, KeyRef: key.KeyRef, Priority: common.GetPointer(0)})
		manage(MultiKeyManageRequest{Action: "update_key_field", KeyIndex: &key.Index, KeyRef: key.KeyRef, Weight: common.GetPointer(35)})
		manage(MultiKeyManageRequest{Action: "update_auto_key_weight", AutoKeyWeight: common.GetPointer(true)})
		policy.Priority, policy.Weight = 0, 35
		updated := manage(list)
		require.NotNil(t, updated.AutoKeyWeight)
		assert.True(t, *updated.AutoKeyWeight)
		assert.Equal(t, policy, updated.Keys[2].Policy)
		assert.Zero(t, updated.Keys[2].RenewalMultiplier)
		assert.Equal(t, 2, updated.Retries)
		requestKeys(MultiKeyManageRequest{Action: "update_key_field", KeyIndex: &key.Index, KeyRef: key.KeyRef, Weight: common.GetPointer(0)}, false)
		requestKeys(MultiKeyManageRequest{Action: "update_key_field", KeyIndex: &key.Index, KeyRef: "stale", Priority: common.GetPointer(9)}, false)
		until := time.Now().Add(time.Hour)
		model.SetKeyRenewals(map[string]model.KeyRenewal{key.KeyRef: {At: until, FreshUntil: until}})
		t.Cleanup(func() { model.SetKeyRenewals(nil) })
		manage(MultiKeyManageRequest{Action: "delete_key", KeyIndex: common.GetPointer(0)})
		shifted := manage(list).Keys[1]
		assert.Equal(t, key.KeyRef, shifted.KeyRef)
		assert.Equal(t, policy, shifted.Policy)
		assert.Equal(t, 30, shifted.RenewalMultiplier)
		model.SetKeyRenewals(map[string]model.KeyRenewal{key.KeyRef: {At: until, FreshUntil: until, BalanceFreshUntil: until, LimitUSD: 100}})
		assert.True(t, manage(list).Keys[1].BalanceExhausted)
		manage(MultiKeyManageRequest{Action: "update_auto_key_weight", AutoKeyWeight: common.GetPointer(false)})
		manual := manage(list).Keys[1]
		assert.Zero(t, manual.RenewalMultiplier)
		assert.Equal(t, 35, manual.Policy.Weight)
	})

	for _, cacheEnabled := range []bool{false, true} {
		for _, action := range []string{"enable_key", "enable_all_keys"} {
			for _, tc := range []struct {
				name           string
				initialStatus  int
				autoExhaust    bool
				manualOverride string
				wantStatus     int
			}{
				{name: "key exhaustion restores", initialStatus: common.ChannelStatusEnabled, wantStatus: common.ChannelStatusEnabled},
				{name: "manual disable is preserved", initialStatus: common.ChannelStatusManuallyDisabled, wantStatus: common.ChannelStatusManuallyDisabled},
				{name: "manual disable after exhaustion is preserved", initialStatus: common.ChannelStatusEnabled, manualOverride: "status", wantStatus: common.ChannelStatusManuallyDisabled},
				{name: "tag disable after exhaustion is preserved", initialStatus: common.ChannelStatusEnabled, manualOverride: "tag", wantStatus: common.ChannelStatusManuallyDisabled},
				{name: "auto key exhaustion restores", initialStatus: common.ChannelStatusEnabled, autoExhaust: true, wantStatus: common.ChannelStatusEnabled},
				{name: "auto disable for another reason is preserved", initialStatus: common.ChannelStatusAutoDisabled, wantStatus: common.ChannelStatusAutoDisabled},
				{name: "manual disable after auto exhaustion is preserved", initialStatus: common.ChannelStatusEnabled, autoExhaust: true, manualOverride: "status", wantStatus: common.ChannelStatusManuallyDisabled},
				{name: "tag disable after auto exhaustion is preserved", initialStatus: common.ChannelStatusEnabled, autoExhaust: true, manualOverride: "tag", wantStatus: common.ChannelStatusManuallyDisabled},
			} {
				t.Run(fmt.Sprintf("cache=%t/%s/%s", cacheEnabled, action, tc.name), func(t *testing.T) {
					common.MemoryCacheEnabled = cacheEnabled
					tag := t.Name()
					channel := &model.Channel{Name: t.Name(), Type: 1, Key: "key-one\nkey-two", Status: tc.initialStatus, Models: "test-model", Group: "default", Tag: &tag,
						ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{1: common.ChannelStatusManuallyDisabled}},
					}
					require.NoError(t, channel.Insert())
					t.Cleanup(func() {
						require.NoError(t, channel.Delete())
						model.InitChannelCache()
					})
					operations := []string{"disable_key", action}
					if tc.autoExhaust {
						// Key two is already disabled, so a request failure on key
						// one disables the whole channel automatically.
						model.InitChannelCache()
						require.True(t, model.UpdateChannelStatus(channel.Id, "key-one", common.ChannelStatusAutoDisabled, "provider rejected key"))
						exhausted, err := model.GetChannelById(channel.Id, true)
						require.NoError(t, err)
						require.Equal(t, common.ChannelStatusAutoDisabled, exhausted.Status)
						operations = []string{action}
					}
					for _, operation := range operations {
						if operation == action {
							if tc.manualOverride == "status" {
								model.UpdateChannelStatus(channel.Id, "", common.ChannelStatusManuallyDisabled, "manual operation")
							} else if tc.manualOverride == "tag" {
								require.NoError(t, model.DisableChannelByTag(tag))
							}
						}
						payload, err := common.Marshal(MultiKeyManageRequest{ChannelId: channel.Id, Action: operation, KeyIndex: common.GetPointer(0)})
						require.NoError(t, err)
						recorder := httptest.NewRecorder()
						c, _ := gin.CreateTestContext(recorder)
						c.Set("id", root.Id)
						c.Set("role", common.RoleRootUser)
						c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/multi_key", bytes.NewReader(payload))
						c.Request.Header.Set("Content-Type", "application/json")
						ManageMultiKeys(c)
						var result struct {
							Success bool `json:"success"`
						}
						require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
						require.True(t, result.Success, recorder.Body.String())
					}
					loaded, err := model.GetChannelById(channel.Id, true)
					require.NoError(t, err)
					assert.Equal(t, tc.wantStatus, loaded.Status)
					if tc.wantStatus == common.ChannelStatusEnabled {
						assert.Equal(t, "", loaded.GetOtherInfo()["status_reason"])
					}
					assert.NotContains(t, loaded.ChannelInfo.MultiKeyStatusList, 0)
					assert.NotContains(t, loaded.ChannelInfo.MultiKeyDisabledReason, 0)
					assert.NotContains(t, loaded.ChannelInfo.MultiKeyDisabledTime, 0)
					var ability model.Ability
					require.NoError(t, database.Where("channel_id = ?", channel.Id).First(&ability).Error)
					assert.Equal(t, tc.wantStatus == common.ChannelStatusEnabled, ability.Enabled)
				})
			}
		}
	}
}
