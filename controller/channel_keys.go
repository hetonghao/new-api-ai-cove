package controller

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Load a private copy and pin the requested credential before entering the
// ordinary test path. Never hold channel locks across the network request.
func testSelectedChannelKey(c *gin.Context, req MultiKeyManageRequest) {
	ch, err := model.GetChannelById(req.ChannelId, true)
	if err != nil || req.KeyRef == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	native := ch.ChannelInfo.IsMultiKey
	switch {
	case native:
		if err := req.checkKey(ch); err != nil {
			common.ApiError(c, err)
			return
		}
		ch.Key = ch.GetKeys()[*req.KeyIndex]
		ch.Keys = nil
		ch.ChannelInfo = model.ChannelInfo{}
	case ch.KeyParentID == ch.Id:
		members, e := model.ChannelKeyRows(ch.Id)
		if e != nil {
			common.ApiError(c, e)
			return
		}
		ch, err = model.ChannelKeyAt(members, req.KeyIndex, req.KeyRef)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	default:
		common.ApiErrorT(c, "This channel is not in multi-key mode")
		return
	}
	if ch.Status == common.ChannelStatusSevereDisabled {
		common.ApiErrorT(c, "Quarantined")
		return
	}
	user, err := resolveChannelTestUserID(c)
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	recordManageAudit(c, "channel.multi_key_manage", map[string]any{"id": ch.Id, "action": req.Action, "key_index": req.KeyIndex})
	start := time.Now()
	result := testChannel(c.Request.Context(), ch, user, req.Model, req.EndpointType, req.Stream, false)
	if result.localErr != nil || result.newAPIError != nil {
		common.ApiErrorT(c, "Channel test failed")
		return
	}
	ms := max(1, time.Since(start).Milliseconds())
	if native {
		if err := model.RecordKeyTest(ch.Id, req.KeyRef, int(ms)); err != nil {
			common.ApiError(c, err)
			return
		}
	} else {
		ch.UpdateResponseTime(ms)
	}
	common.ApiSuccess(c, gin.H{"response_time": ms})
}

func validSingleChannelKey(channelType int, key, previous string) bool {
	return key != "" && len(key) <= 64<<10 && !strings.ContainsAny(key, "\r\n") && !strings.HasPrefix(key, "[") && service.CheckSubmittedPluginCredentials(channelType, "", key, previous) == nil
}

func appendChannelKey(c *gin.Context, channel *model.Channel, req MultiKeyManageRequest) {
	key, name := strings.TrimSpace(req.Key), strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(name) > 64 || (channel.Type != constant.ChannelTypeAdvancedCustom && channel.Type != constant.ChannelTypeOpenAI) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if !validSingleChannelKey(channel.Type, key, "") {
		common.ApiErrorT(c, "Invalid or duplicate key")
		return
	}
	var err error
	switch {
	case channel.KeyParentID == channel.Id:
		proxy := ""
		if req.Proxy != nil {
			proxy = strings.TrimSpace(*req.Proxy)
		}
		if _, e := common.ParseProxyURLStrict(proxy); e != nil || name == "" {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		err = model.AddChannelKey(channel.Id, key, name, proxy)
	case channel.ChannelInfo.IsMultiKey:
		err = saveManagedKeyStatus(channel.Id, func(stored *model.Channel) error {
			keys := stored.GetKeys()
			if !stored.ChannelInfo.IsMultiKey || stored.Type != channel.Type || slices.Contains(keys, key) {
				return common.NewMessage("Invalid or duplicate key")
			}
			stored.ReplaceKeys(strings.Join(append(keys, key), "\n"))
			if name != "" {
				if stored.ChannelInfo.KeyPolicies == nil {
					stored.ChannelInfo.KeyPolicies = map[int]model.ChannelKeyPolicy{}
				}
				stored.ChannelInfo.KeyPolicies[len(keys)] = model.ChannelKeyPolicy{Name: name, Weight: 1}
			}
			restoreMultiKeyChannelIfAvailable(stored)
			return nil
		})
	default:
		common.ApiErrorT(c, "This channel is not in multi-key mode")
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "channel.multi_key_manage", map[string]any{"id": channel.Id, "action": req.Action})
	model.InitChannelCache()
	common.ApiSuccess(c, nil)
}

func listMultiKeyChannels(c *gin.Context, order model.ChannelSortOptions, status, kind int) {
	page := common.GetPageQuery(c)
	query := model.ChannelKeyViewQuery(c.Query("keyword"), c.Query("group"), c.Query("model"), status)
	var counts []struct {
		Type  int
		Count int
	}
	if err := query.Session(&gorm.Session{}).Select("type, count(*) as count").Group("type").Find(&counts).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	typeCounts := map[int]int{}
	total := 0
	for _, row := range counts {
		typeCounts[row.Type] = row.Count
		if kind < 0 || row.Type == kind {
			total += row.Count
		}
	}
	if kind >= 0 {
		query = query.Where("type = ?", kind)
	}
	var rows []*model.Channel
	if err := order.ApplyKeyView(query).Limit(page.GetPageSize()).Offset(page.GetStartIdx()).Omit("key").Find(&rows).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	for _, row := range rows {
		clearChannelInfo(row)
	}
	if err := model.SummarizeChannelKeys(rows); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "total": total, "type_counts": typeCounts, "page": page.GetPage(), "page_size": page.GetPageSize()})
}

func manageChannelKeys(c *gin.Context, channel *model.Channel, req MultiKeyManageRequest) {
	if req.Action == "merge_keys" {
		if err := model.MergeChannelKeys(channel.Id, req.ChannelIDs, req.Name); err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		model.BumpSyncTopic(model.SyncTopicChannels)
		recordManageAudit(c, "channel.multi_key_manage", map[string]any{"id": channel.Id, "action": req.Action, "ids": req.ChannelIDs})
		common.ApiSuccess(c, nil)
		return
	}
	if channel.KeyParentID != channel.Id {
		common.ApiErrorT(c, "Invalid channel ID")
		return
	}
	if req.Action != "get_key_status" {
		if err := changeStoredKey(channel.Id, req); err != nil {
			common.ApiError(c, err)
			return
		}
		recordManageAudit(c, "channel.multi_key_manage", map[string]any{"action": req.Action, "id": channel.Id, "key_index": req.KeyIndex})
		model.InitChannelCache()
		common.ApiSuccess(c, nil)
		return
	}
	members, err := model.ChannelKeyRows(channel.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	markAuditLogged(c)
	keys := make([]KeyStatus, 0, len(members))
	for i, ch := range members {
		info := ch.GetOtherInfo()
		reason, _ := info["status_reason"].(string)
		disabledAt, _ := info["status_time"].(float64)
		if ch.Status == common.ChannelStatusEnabled || ch.Status == common.ChannelStatusManuallyDisabled {
			reason = ""
			disabledAt = 0
		}
		keys = append(keys, KeyStatus{
			ChannelID: ch.Id, HasProxy: ch.GetSetting().Proxy != "", Index: i, Status: ch.Status,
			KeyRef: ch.KeyRef(ch.Key), KeyPreview: "••••", UsedQuota: ch.UsedQuota,
			TestTime: ch.TestTime, ResponseTime: ch.ResponseTime, DisabledTime: int64(disabledAt), Reason: reason,
			Policy: model.ChannelKeyPolicy{Name: ch.Name, Priority: int(ch.GetPriority()), Weight: ch.GetWeight(), SkipAutoDisable: !ch.GetAutoBan()},
		})
	}
	writeKeyStatus(c, req, keys, MultiKeyStatusResponse{Mode: constant.MultiKeyModeWeighted})
}

func writeKeyStatus(c *gin.Context, req MultiKeyManageRequest, keys []KeyStatus, result MultiKeyStatusResponse) {
	matched := keys[:0]
	for _, k := range keys {
		switch k.Status {
		case common.ChannelStatusEnabled:
			result.EnabledCount++
		case common.ChannelStatusManuallyDisabled:
			result.ManualDisabledCount++
		case common.ChannelStatusAutoDisabled:
			result.AutoDisabledCount++
		}
		if req.Status == nil || *req.Status == k.Status {
			matched = append(matched, k)
		}
	}
	result.Total = len(matched)
	result.PageSize = req.PageSize
	if result.PageSize <= 0 {
		result.PageSize = 50
	}
	result.TotalPages = max(1, (result.Total-1)/result.PageSize+1)
	result.Page = max(1, min(result.TotalPages, req.Page))
	start := (result.Page - 1) * result.PageSize
	result.Keys = matched[start:min(start+result.PageSize, result.Total)]
	common.ApiSuccess(c, result)
}

func changeStoredKey(parentID int, req MultiKeyManageRequest) error {
	switch req.Action {
	case "split_keys":
		return model.SplitChannelKeys(parentID)
	case "enable_key", "disable_key", "enable_all_keys", "disable_all_keys", "pause_keys", "resume_keys":
		disabled, err := model.SetChannelKeysStatus(parentID, req.Action, req.KeyIndex, req.KeyRef)
		if err == nil && len(disabled) > 0 {
			closeActiveChannelWebSockets(disabled)
		}
		return err
	case "update_key_policy", "update_key_field":
		var oldProxy string
		err := model.EditChannelKey(parentID, req.KeyIndex, req.KeyRef, func(ch *model.Channel) error {
			priority, weight := int(ch.GetPriority()), ch.GetWeight()
			switch {
			case req.Action == "update_key_policy" && req.Policy != nil:
				if req.Key != "" {
					key := strings.TrimSpace(req.Key)
					if !validSingleChannelKey(ch.Type, key, ch.Key) {
						return common.NewMessage("Invalid parameters")
					}
					ch.Key = key
				}
				priority, weight = req.Policy.Priority, req.Policy.Weight
				ch.Name = strings.TrimSpace(req.Policy.Name)
				if ch.Name == "" || utf8.RuneCountInString(ch.Name) > 128 {
					return common.NewMessage("Invalid parameters")
				}
				enabled := 1
				if req.Policy.SkipAutoDisable {
					enabled = 0
				}
				ch.AutoBan = &enabled
				if req.Proxy != nil {
					settings := ch.GetSetting()
					oldProxy = settings.Proxy
					settings.Proxy = strings.TrimSpace(*req.Proxy)
					if _, err := common.ParseProxyURLStrict(settings.Proxy); err != nil {
						return common.NewMessage("Invalid parameters")
					}
					ch.SetSetting(settings)
				}
			case req.Action == "update_key_field" && req.Priority != nil && req.Weight == nil:
				priority = *req.Priority
			case req.Action == "update_key_field" && req.Weight != nil && req.Priority == nil:
				weight = *req.Weight
			default:
				return common.NewMessage("Invalid parameters")
			}
			if priority < -999 || priority > 10000 || weight < 0 || weight > 10000 {
				return common.NewMessage("Invalid parameters")
			}
			ch.Priority = common.GetPointer(int64(priority))
			ch.Weight = common.GetPointer(uint(weight))
			return nil
		})
		if err == nil && oldProxy != "" {
			service.InvalidateProxyClient(oldProxy)
		}
		return err
	default:
		return common.NewMessage("Unsupported operation")
	}
}
