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
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupChannelManagementTest(t *testing.T) {
	t.Helper()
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
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.ChannelKeyMetric{}, &model.Ability{}, &model.User{}, &model.Log{}, &model.AuditLog{}))
}

func TestMultiKeyEnableRestoresOnlyExhaustedChannels(t *testing.T) {
	setupChannelManagementTest(t)
	database := model.DB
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

func TestChannelKeysKeepRoutingIdentities(t *testing.T) {
	for _, d := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(d.kind, func(t *testing.T) {
			if d.env != "" && os.Getenv(d.env) == "" {
				t.Skip("database not configured")
			}
			db := modelManagementDB(t, d.kind, os.Getenv(d.env))
			require.NoError(t, db.AutoMigrate(&model.UpstreamSubscription{}, &model.SystemTask{}, &model.ChannelKeyMetric{}))
			t.Run("native usage follows the credential across reordering", func(t *testing.T) {
				ch := model.Channel{Name: "native", Type: 1, Key: "one\ntwo", Group: "default", Models: "test-model", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2}}
				require.NoError(t, ch.Insert())
				t.Cleanup(func() { require.NoError(t, ch.Delete()) })
				was := common.LogConsumeEnabled
				common.LogConsumeEnabled = false
				t.Cleanup(func() { common.LogConsumeEnabled = was })
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
				common.SetContextKey(ctx, constant.ContextKeyChannelId, ch.Id)
				service.SetSelectedChannelKey(ctx, &ch, "two", 1)
				for _, amount := range []int{21, 14} {
					model.RecordConsumeLog(ctx, 1, model.RecordConsumeLogParams{ChannelId: ch.Id, Quota: amount})
				}
				require.NoError(t, model.RecordKeyTest(ch.Id, ch.KeyRef("two"), 320))
				_, err := model.UpdateChannelLocked(ch.Id, func(stored *model.Channel) error { stored.ReplaceKeys("two\none"); return nil })
				require.NoError(t, err)
				var resp struct {
					Success bool
					Data    MultiKeyStatusResponse
				}
				modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", gin.H{"channel_id": ch.Id, "action": "get_key_status"}, &resp)
				require.True(t, resp.Success)
				require.Len(t, resp.Data.Keys, 2)
				assert.Equal(t, int64(35), resp.Data.Keys[0].UsedQuota)
				assert.Zero(t, resp.Data.Keys[1].UsedQuota)
				assert.Equal(t, 320, resp.Data.Keys[0].ResponseTime)
			})
			a := &model.Channel{Name: "first", Type: constant.ChannelTypeAdvancedCustom, Key: "private-key-alpha", Models: "common,source", Group: "default", Priority: common.GetPointer(int64(22)), UsedQuota: 101, ModelMapping: common.GetPointer(`{"source":"upstream"}`)}
			b := &model.Channel{Name: "second", Type: a.Type, Key: "private-key-beta", Models: "common,old", Group: "default", Priority: a.Priority, UsedQuota: 23, Setting: common.GetPointer(`{"proxy":"http://127.0.0.1:8118"}`)}
			for _, ch := range []*model.Channel{a, b} {
				if ch == b {
					s := ch.GetSetting()
					s.ThinkingToContent = true
					ch.SetSetting(s)
					ch.Tag = common.GetPointer("preserve")
					ch.HeaderOverride = common.GetPointer(`{"x-test":"existing"}`)
				}
				ch.OtherSettings = `{"advanced_custom":{"advanced_routes":[{"incoming_path":"/v1/chat/completions","upstream_path":"/v1/chat/completions","converter":"none"}]}}`
				require.NoError(t, ch.Insert())
				require.NoError(t, db.Create(&model.UpstreamSubscription{ChannelID: ch.Id, Platform: model.SubscriptionPlatformOpenCode, Name: ch.Name}).Error)
			}
			manage := func(t *testing.T, input gin.H, ok bool) MultiKeyStatusResponse {
				t.Helper()
				input["channel_id"] = a.Id
				var resp struct {
					Success bool
					Data    MultiKeyStatusResponse
				}
				w := modelManagementRequest(t, ManageMultiKeys, http.MethodPost, "/api/channel/multi_key/manage", input, &resp)
				require.Equal(t, ok, resp.Success, w.Body.String())
				assert.NotContains(t, w.Body.String(), "private-key-")
				return resp.Data
			}
			manage(t, gin.H{"action": "merge_keys", "channel_ids": []int{a.Id, b.Id}, "name": "Combined"}, true)
			var listing struct {
				Success bool
				Data    struct {
					Total int
					Items []model.Channel
				}
			}
			modelManagementRequest(t, GetAllChannels, "GET", "/api/channel/?key_view=true&page_size=1", nil, &listing)
			require.True(t, listing.Success)
			require.Equal(t, 1, listing.Data.Total)
			require.Len(t, listing.Data.Items, 1)
			item := listing.Data.Items[0]
			assert.Equal(t, "Combined", item.Name)
			assert.Equal(t, int64(124), item.UsedQuota)
			assert.True(t, item.ChannelInfo.IsMultiKey)
			assert.Equal(t, 2, item.ChannelInfo.MultiKeySize)
			assert.Empty(t, item.Key)
			t.Run("pagination sorts the merged name, total balance and most recent test", func(t *testing.T) {
				other := &model.Channel{Name: "Delta", Key: "standalone", Models: "other", Type: a.Type, Group: "default", Balance: 1, TestTime: 100, ResponseTime: 200}
				require.NoError(t, other.Insert())
				t.Cleanup(func() { require.NoError(t, other.Delete()) })
				require.NoError(t, db.Model(b).Updates(map[string]any{"balance": 2, "test_time": 200, "response_time": 300}).Error)
				for _, order := range []string{"name&sort_order=asc", "balance&sort_order=desc", "test_time&sort_order=desc", "response_time&sort_order=desc"} {
					modelManagementRequest(t, GetAllChannels, "GET", "/api/channel/?key_view=true&page_size=1&sort_by="+order, nil, &listing)
					require.True(t, listing.Success)
					require.Len(t, listing.Data.Items, 1)
					assert.Equal(t, "Combined", listing.Data.Items[0].Name, order)
				}
			})
			keys := manage(t, gin.H{"action": "get_key_status"}, true)
			require.Len(t, keys.Keys, 2)
			assert.Equal(t, "second", keys.Keys[1].Policy.Name)
			for _, ch := range []*model.Channel{a, b} {
				saved, err := model.GetChannelById(ch.Id, true)
				require.NoError(t, err)
				assert.Equal(t, ch.Key, saved.Key)
				assert.Equal(t, ch.Name, saved.Name)
				assert.Equal(t, a.Models, saved.Models)
				assert.Equal(t, a.ModelMapping, saved.ModelMapping)
				assert.Equal(t, ch.GetSetting().Proxy, saved.GetSetting().Proxy)
				assert.False(t, saved.ChannelInfo.IsMultiKey)
			}
			subs, err := model.ListUpstreamSubscriptions()
			require.NoError(t, err)
			require.Len(t, subs, 2)
			assert.ElementsMatch(t, []int{a.Id, b.Id}, []int{subs[0].ChannelID, subs[1].ChannelID})
			for _, sub := range subs {
				fields, err := common.Marshal(sub.Response())
				require.NoError(t, err)
				assert.Contains(t, string(fields), `"multi_key_name":"Combined"`)
			}
			t.Run("append just one key without cloning quota or credentials", func(t *testing.T) {
				manage(t, gin.H{"action": "add_key", "name": "third", "key": "private-key-gamma", "proxy": "http://127.0.0.1:8778"}, true)
				manage(t, gin.H{"action": "add_key", "name": "duplicate", "key": a.Key}, false)
				manage(t, gin.H{"action": "add_key", "name": "multiple", "key": "one\ntwo"}, false)
				fresh := manage(t, gin.H{"action": "get_key_status"}, true)
				require.Len(t, fresh.Keys, 3)
				added := fresh.Keys[2]
				assert.Zero(t, added.UsedQuota)
				assert.Zero(t, added.TestTime)
				assert.Equal(t, "third", added.Policy.Name)
				ch, err := model.GetChannelById(added.ChannelID, true)
				require.NoError(t, err)
				assert.Equal(t, "private-key-gamma", ch.Key)
				assert.Equal(t, "http://127.0.0.1:8778", ch.GetSetting().Proxy)
				assert.Equal(t, a.Models, ch.Models)
				assert.Equal(t, a.ModelMapping, ch.ModelMapping)
				assert.Equal(t, common.ChannelStatusManuallyDisabled, ch.Status)
			})
			t.Run("only the targeted key changes and stale references fail closed", func(t *testing.T) {
				second := keys.Keys[1]
				manage(t, gin.H{"action": "disable_key", "key_index": 1, "key_ref": keys.Keys[0].KeyRef}, false)
				manage(t, gin.H{"action": "disable_key", "key_index": 1, "key_ref": second.KeyRef}, true)
				disabled := manage(t, gin.H{"action": "get_key_status", "status": 2}, true)
				require.Len(t, disabled.Keys, 2)
				assert.Equal(t, b.Id, disabled.Keys[0].ChannelID)
				assert.Equal(t, 1, disabled.EnabledCount)
				manage(t, gin.H{"action": "update_key_policy", "key_index": 1, "key_ref": second.KeyRef, "policy": gin.H{"name": "renamed", "priority": 21, "weight": 0}, "proxy": ""}, true)
				manage(t, gin.H{"action": "enable_key", "key_index": 1, "key_ref": second.KeyRef}, true)
				members := manage(t, gin.H{"action": "get_key_status"}, true)
				require.Len(t, members.Keys, 3)
				assert.Equal(t, "renamed", members.Keys[1].Policy.Name)
				assert.Equal(t, 21, members.Keys[1].Policy.Priority)
				assert.Equal(t, 0, members.Keys[1].Policy.Weight)
				assert.Equal(t, 2, members.EnabledCount)
				updated, err := model.GetChannelById(b.Id, true)
				require.NoError(t, err)
				assert.Empty(t, updated.GetSetting().Proxy)
				manage(t, gin.H{"action": "update_key_field", "key_index": 1, "key_ref": second.KeyRef, "priority": 22}, true)
				manage(t, gin.H{"action": "pause_keys"}, true)
				manage(t, gin.H{"action": "resume_keys"}, true)
				restored := manage(t, gin.H{"action": "get_key_status"}, true)
				assert.Equal(t, 2, restored.EnabledCount)
				assert.Equal(t, 2, restored.Keys[2].Status)
				third := restored.Keys[2]
				manage(t, gin.H{"action": "update_key_policy", "key_index": 2, "key_ref": third.KeyRef, "policy": third.Policy, "key": a.Key}, false)
				manage(t, gin.H{"action": "update_key_policy", "key_index": 2, "key_ref": third.KeyRef, "policy": third.Policy, "key": "rotated-private-value"}, true)
				manage(t, gin.H{"action": "enable_key", "key_index": 2, "key_ref": third.KeyRef}, false)
				changed := manage(t, gin.H{"action": "get_key_status"}, true)
				assert.Equal(t, third.ChannelID, changed.Keys[2].ChannelID)
				assert.NotEqual(t, third.KeyRef, changed.Keys[2].KeyRef)
			})
			t.Run("pausing excludes automatic recovery until previous key states are restored", func(t *testing.T) {
				require.True(t, model.UpdateChannelStatus(b.Id, b.Key, common.ChannelStatusAutoDisabled, "upstream unavailable"))
				manage(t, gin.H{"action": "pause_keys"}, true)
				paused := manage(t, gin.H{"action": "get_key_status"}, true)
				assert.Zero(t, paused.EnabledCount)
				assert.Zero(t, paused.AutoDisabledCount)
				manage(t, gin.H{"action": "resume_keys"}, true)
				restored := manage(t, gin.H{"action": "get_key_status"}, true)
				assert.Equal(t, 1, restored.EnabledCount)
				assert.Equal(t, 3, restored.Keys[1].Status)
				assert.Equal(t, "upstream unavailable", restored.Keys[1].Reason)
				assert.Equal(t, 2, restored.Keys[2].Status)
				manage(t, gin.H{"action": "enable_key", "key_index": 1, "key_ref": restored.Keys[1].KeyRef}, true)
			})
			t.Run("an exhausted subscription only removes its own merged key", func(t *testing.T) {
				now := time.Now()
				reset := now.Add(12 * time.Hour)
				for id, used := range map[int]float64{a.Id: 100, b.Id: 20} {
					q, err := common.Marshal(model.SubscriptionQuota{Windows: []model.SubscriptionQuotaWindow{{Key: "monthly", Status: "ok", UsedPercent: &used, ResetsAt: &reset}}})
					require.NoError(t, err)
					require.NoError(t, db.Model(&model.UpstreamSubscription{}).Where("channel_id = ?", id).Updates(map[string]any{"last_success_at": now.Unix(), "quota_json": string(q)}).Error)
				}
				require.NoError(t, model.SetCodingPlanSchedulingEnabled(true))
				t.Cleanup(func() { require.NoError(t, model.SetCodingPlanSchedulingEnabled(false)) })
				members, err := model.ChannelKeyRows(a.Id)
				require.NoError(t, err)
				revision, _ := model.ChannelKeyRevision(members)
				var updated struct{ Success bool }
				modelManagementRequest(t, UpdateChannel, http.MethodPut, "/api/channel/?key_view=true", gin.H{
					"id": a.Id, "key_revision": revision, "weight": 17, "priority": 28,
				}, &updated)
				require.True(t, updated.Success)
				preview, err := model.PreviewCodingPlanSchedule("default", "source", now)
				require.NoError(t, err)
				require.Len(t, preview.Rows, 2)
				assert.True(t, preview.Enabled)
				for _, row := range preview.Rows {
					assert.Equal(t, int64(28), row.Priority)
					assert.Equal(t, uint(17), row.ManualWeight)
				}
				assert.Equal(t, b.Id, preview.Rows[0].ChannelID)
				assert.Equal(t, 3.0, preview.Rows[0].AutomaticWeight)
				assert.Equal(t, a.Id, preview.Rows[1].ChannelID)
				assert.Equal(t, "exhausted", preview.Rows[1].Reason)
				for _, cached := range []bool{true, false} {
					common.MemoryCacheEnabled = cached
					model.InitChannelCache()
					selected, err := model.GetRandomSatisfiedChannelWithSelection("default", "source", 0, "", false, nil)
					require.NoError(t, err)
					require.NotNil(t, selected)
					assert.Equal(t, b.Id, selected.Id)
				}
			})
			for _, cached := range []bool{true, false} {
				common.MemoryCacheEnabled = cached
				model.InitChannelCache()
				pick, err := model.GetRandomSatisfiedChannelWithSelection("default", "source", 0, "", false, map[int]bool{a.Id: true})
				require.NoError(t, err)
				require.NotNil(t, pick)
				assert.Equal(t, b.Id, pick.Id)
				pick, err = model.GetRandomSatisfiedChannelWithSelection("default", "old", 0, "", false, nil)
				require.NoError(t, err)
				assert.Nil(t, pick)
			}
			t.Run("shared editing and splitting preserve the individual channel settings", func(t *testing.T) {
				var response struct{ Success bool }
				getRevision := func() string {
					t.Helper()
					w := httptest.NewRecorder()
					ctx, _ := gin.CreateTestContext(w)
					ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(a.Id)}}
					ctx.Request = httptest.NewRequest("GET", fmt.Sprintf("/api/channel/%d", a.Id), nil)
					GetChannel(ctx)
					var detail struct {
						Revision string   `json:"key_revision"`
						Mixed    []string `json:"mixed_fields"`
					}
					require.NoError(t, common.Unmarshal(w.Body.Bytes(), &detail))
					require.NotEmpty(t, detail.Revision)
					assert.Contains(t, detail.Mixed, "tag")
					assert.Contains(t, detail.Mixed, "header_override")
					return detail.Revision
				}
				old := getRevision()
				modelManagementRequest(t, UpdateChannel, "PUT", "/api/channel/?key_view=true", gin.H{"id": a.Id, "name": "Renamed", "key_revision": old}, &response)
				require.True(t, response.Success)
				modelManagementRequest(t, UpdateChannel, "PUT", "/api/channel/?key_view=true", gin.H{"id": a.Id, "name": "Stale", "key_revision": old}, &response)
				assert.False(t, response.Success)
				req := gin.H{"id": a.Id, "name": "Shared", "key_revision": getRevision(), "models": "updated", "model_mapping": `{"updated":"upstream"}`, "setting": `{"proxy":"http://127.0.0.1:9020","force_format":true}`}
				w := modelManagementRequest(t, UpdateChannel, "PUT", "/api/channel/?key_view=true", req, &response)
				require.True(t, response.Success, w.Body.String())
				fresh := manage(t, gin.H{"action": "get_key_status"}, true)
				require.Len(t, fresh.Keys, 3)
				for i, key := range fresh.Keys {
					ch, err := model.GetChannelById(key.ChannelID, true)
					require.NoError(t, err)
					assert.Equal(t, "updated", ch.Models)
					assert.Equal(t, req["model_mapping"], ch.GetModelMapping())
					assert.Equal(t, key.Policy.Name, ch.Name)
					assert.Equal(t, i == 2, ch.GetSetting().Proxy != "")
					if ch.Id == b.Id {
						assert.True(t, ch.GetSetting().ThinkingToContent)
						assert.Equal(t, "preserve", ch.GetTag())
						assert.Equal(t, b.HeaderOverride, ch.HeaderOverride)
					}
				}
				for _, keyword := range []string{"Shared", "renamed"} {
					var result struct {
						Success bool
						Data    struct {
							Items []model.Channel
							Total int
						}
					}
					modelManagementRequest(t, SearchChannels, "GET", "/api/channel/search?key_view=true&keyword="+keyword, nil, &result)
					require.True(t, result.Success)
					require.Equal(t, 1, result.Data.Total)
					require.Len(t, result.Data.Items, 1)
					assert.Equal(t, "Shared", result.Data.Items[0].Name)
					assert.Equal(t, 3, result.Data.Items[0].ChannelInfo.MultiKeySize)
				}
				assert.Error(t, (&model.Channel{Id: a.Id}).Delete())
				require.True(t, model.UpdateChannelStatus(b.Id, b.Key, common.ChannelStatusAutoDisabled, "restore after split"))
				manage(t, gin.H{"action": "pause_keys"}, true)
				manage(t, gin.H{"action": "split_keys"}, true)
				recovered, err := model.GetChannelById(b.Id, false)
				require.NoError(t, err)
				assert.Equal(t, common.ChannelStatusAutoDisabled, recovered.Status)
				assert.Equal(t, "restore after split", recovered.GetOtherInfo()["status_reason"])
				assert.NotContains(t, recovered.GetOtherInfo(), "paused_recovery")
				wasActive, err := model.GetChannelById(a.Id, false)
				require.NoError(t, err)
				assert.Equal(t, common.ChannelStatusManuallyDisabled, wasActive.Status)
				modelManagementRequest(t, GetAllChannels, "GET", "/api/channel/?key_view=true", nil, &listing)
				assert.Equal(t, 3, listing.Data.Total)
			})
		})
	}
}

func TestMergedChannelRoutingFields(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	first := &model.Channel{Type: 1, Name: "first", Key: "first-key", Group: "default", Models: "demo", Priority: common.GetPointer(int64(22)), Weight: common.GetPointer(uint(4))}
	second := &model.Channel{Type: 1, Name: "second", Key: "second-key", Group: "default", Models: "demo", Priority: common.GetPointer(int64(21)), Weight: common.GetPointer(uint(9)), Status: common.ChannelStatusManuallyDisabled}
	require.NoError(t, first.Insert())
	require.NoError(t, second.Insert())
	require.NoError(t, model.MergeChannelKeys(first.Id, []int{first.Id, second.Id}, "Combined"))
	original, err := model.ChannelKeyRows(first.Id)
	require.NoError(t, err)
	previousRevision, mixed := model.ChannelKeyRevision(original)
	assert.ElementsMatch(t, []string{"priority", "weight"}, mixed)
	update := func(field string, value any, success bool) {
		t.Helper()
		rows, err := model.ChannelKeyRows(first.Id)
		require.NoError(t, err)
		revision, _ := model.ChannelKeyRevision(rows)
		var response struct{ Success bool }
		w := modelManagementRequest(t, UpdateChannel, http.MethodPut, "/api/channel/?key_view=true", gin.H{"id": first.Id, "key_revision": revision, field: value}, &response)
		require.Equal(t, success, response.Success, w.Body.String())
	}
	check := func(ch *model.Channel, priority int64, weight int) {
		t.Helper()
		stored, err := model.GetChannelById(ch.Id, false)
		require.NoError(t, err)
		assert.Equal(t, priority, stored.GetPriority())
		assert.Equal(t, weight, stored.GetWeight())
		assert.Equal(t, ch.Status, stored.Status)
		var ability model.Ability
		require.NoError(t, db.Where("channel_id = ?", ch.Id).First(&ability).Error)
		require.NotNil(t, ability.Priority)
		assert.Equal(t, priority, *ability.Priority)
		assert.Equal(t, uint(weight), ability.Weight)
		assert.Equal(t, ch.Status == common.ChannelStatusEnabled, ability.Enabled)
	}
	update("priority", -1, true)
	var stale struct{ Success bool }
	modelManagementRequest(t, UpdateChannel, http.MethodPut, "/api/channel/?key_view=true", gin.H{
		"id": first.Id, "key_revision": previousRevision, "priority": 40,
	}, &stale)
	assert.False(t, stale.Success)
	check(first, -1, 4)
	check(second, -1, 9)
	var result struct{ Success bool }
	modelManagementRequest(t, ManageMultiKeys, http.MethodPost, "/api/channel/multi_key/manage", gin.H{
		"action": "update_key_field", "channel_id": first.Id, "key_index": 1, "key_ref": second.KeyRef(second.Key), "priority": 24,
	}, &result)
	require.True(t, result.Success)
	update("weight", 0, true)
	check(first, -1, 0)
	check(second, 24, 0)
	update("priority", -1000, false)
	update("weight", 10001, false)
	update("priority", nil, false)
	update("weight", nil, false)
	// Simulate the routing copy failing after the channels have been written.
	require.NoError(t, db.Exec("CREATE TRIGGER reject_weight BEFORE UPDATE OF weight ON abilities BEGIN SELECT RAISE(ABORT, 'test routing failure'); END").Error)
	update("weight", 99, false)
	check(first, -1, 0)
	check(second, 24, 0)
}

func TestAppendSingleNativeChannelKey(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	ch := model.Channel{Type: 1, Name: "OpenAI", Key: "one\ntwo", Models: "gpt-test", Group: "default", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModeWeighted, MultiKeySize: 2, MultiKeyStatusList: map[int]int{0: 2}}}
	require.NoError(t, ch.Insert())
	var response struct{ Success bool }
	request := gin.H{"channel_id": ch.Id, "action": "add_key", "key": "abc-synthetic-key-three", "name": "third"}
	w := modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", request, &response)
	require.True(t, response.Success, w.Body.String())
	assert.NotContains(t, w.Body.String(), "abc-synthetic-key-three")
	modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", request, &response)
	assert.False(t, response.Success)
	saved, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two", "abc-synthetic-key-three"}, saved.GetKeys())
	assert.Equal(t, "third", saved.KeyPolicy(2).Name)
	assert.Equal(t, 2, saved.ChannelInfo.MultiKeyStatusList[0])
	_, err = model.UpdateChannelLocked(ch.Id, func(stored *model.Channel) error {
		stored.ChannelInfo.MultiKeyStatusList[1] = common.ChannelStatusSevereDisabled
		return nil
	})
	require.NoError(t, err)
	modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", gin.H{"channel_id": ch.Id, "action": "enable_all_keys"}, &response)
	require.True(t, response.Success)
	saved, err = model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusSevereDisabled, saved.ChannelInfo.MultiKeyStatusList[1])
	assert.NotContains(t, saved.ChannelInfo.MultiKeyStatusList, 0)
}

func TestMultiKeyConnectionUsesExactKeyAndProxy(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.SystemTask{}, &model.ChannelKeyMetric{}))
	require.NoError(t, db.Create(&model.User{Role: common.RoleRootUser, Username: "test-key", Status: common.UserStatusEnabled, Group: "default"}).Error)
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":0.1,"gpt-4o":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	service.InitHttpClient()
	requests := make(chan string, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Model string }
		assert.NoError(t, common.DecodeJson(r.Body, &payload))
		requests <- r.Host + " " + r.Header.Get("Authorization") + " " + payload.Model
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chat-1","object":"chat.completion","model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(proxy.Close)
	ch := model.Channel{Type: 1, Name: "probe", Key: "one\ntwo", BaseURL: common.GetPointer("http://upstream.invalid"), Models: "gpt-4o-mini", Group: "default", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModePolling, MultiKeySize: 2}}
	setting := ch.GetSetting()
	setting.Proxy = proxy.URL
	ch.SetSetting(setting)
	require.NoError(t, ch.Insert())
	var resp struct {
		Success bool
		Data    MultiKeyStatusResponse
	}
	req := gin.H{"action": "test_key", "channel_id": ch.Id, "key_index": 1, "key_ref": ch.KeyRef("one")}
	modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", req, &resp)
	assert.False(t, resp.Success)
	assert.Empty(t, requests)
	req["key_ref"] = ch.KeyRef("two")
	w := modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", req, &resp)
	require.True(t, resp.Success, w.Body.String())
	require.Len(t, requests, 1)
	assert.Equal(t, "upstream.invalid Bearer two gpt-4o-mini", <-requests)
	req["model"] = "gpt-4o"
	modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", req, &resp)
	require.True(t, resp.Success)
	require.Len(t, requests, 1)
	assert.Equal(t, "upstream.invalid Bearer two gpt-4o", <-requests)
	modelManagementRequest(t, ManageMultiKeys, "POST", "/api/channel/multi_key/manage", gin.H{"channel_id": ch.Id, "action": "get_key_status"}, &resp)
	require.Len(t, resp.Data.Keys, 2)
	assert.Zero(t, resp.Data.Keys[0].TestTime)
	assert.Positive(t, resp.Data.Keys[1].TestTime)
	assert.Zero(t, resp.Data.Keys[1].UsedQuota)
}

func TestMultiKeyMutationRequiresSensitivePermission(t *testing.T) {
	db := modelManagementDB(t, "sqlite", "")
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}))
	ch := model.Channel{Type: 1, Name: "scoped", Key: "existing", Models: "test", Group: "default", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 1}}
	require.NoError(t, ch.Insert())
	for _, test := range []struct {
		role    int
		scopes  []string
		allowed bool
	}{{common.RoleCommonUser, nil, false}, {common.RoleRootUser, []string{"channel:operate"}, false}, {common.RoleRootUser, []string{"channel:operate", "channel:sensitive_write"}, true}} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 1)
		ctx.Set("role", test.role)
		if test.scopes != nil {
			ctx.Set("access_token_id", 3)
			ctx.Set("access_token_scopes", test.scopes)
		}
		payload, err := common.Marshal(gin.H{"channel_id": ch.Id, "action": "add_key", "key": "confidential-fixture"})
		require.NoError(t, err)
		ctx.Request = httptest.NewRequest("POST", "/api/channel/multi_key/manage", bytes.NewReader(payload))
		ManageMultiKeys(ctx)
		var result struct{ Success bool }
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
		assert.Equal(t, test.allowed, result.Success)
		assert.NotContains(t, rec.Body.String(), "confidential-fixture")
		if !test.allowed {
			saved, err := model.GetChannelById(ch.Id, true)
			require.NoError(t, err)
			assert.Equal(t, "existing", saved.Key)
		}
	}
}
