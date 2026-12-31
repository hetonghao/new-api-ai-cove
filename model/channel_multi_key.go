package model

import (
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

// Revision covers shared configuration and membership. Per-key proxies,
// credentials and frequently changing usage counters are excluded.
func ChannelKeyRevision(keys []*Channel) (string, []string) {
	rows := make([]map[string]any, 0, len(keys))
	var mixed []string
	for _, ch := range keys {
		setting := ch.GetSetting()
		setting.Proxy = ""
		row := map[string]any{"base_url": ch.BaseURL, "models": ch.Models, "model_mapping": ch.ModelMapping, "group": ch.Group,
			"priority": ch.GetPriority(), "weight": ch.GetWeight(),
			"setting": setting, "settings": ch.OtherSettings, "header_override": ch.HeaderOverride, "param_override": ch.ParamOverride,
			"openai_organization": ch.OpenAIOrganization, "tag": ch.Tag, "other": ch.Other, "status_code_mapping": ch.StatusCodeMapping, "test_model": ch.TestModel}
		if len(rows) > 0 {
			for k, v := range row {
				if !reflect.DeepEqual(v, rows[0][k]) && !slices.Contains(mixed, k) {
					mixed = append(mixed, k)
				}
			}
		}
		row["id"], row["name"], row["parent"] = ch.Id, ch.MultiKeyName, ch.KeyParentID
		rows = append(rows, row)
	}
	slices.Sort(mixed)
	data, _ := common.Marshal(rows)
	return common.GenerateHMAC("multi-key-config:" + string(data)), mixed
}

// A merged channel is a management view. Each key still has one routable
// channel, including the key whose channel supplies the shared settings.
func MergeChannelKeys(parentID int, ids []int, name string) error {
	name = strings.TrimSpace(name)
	if parentID <= 0 || len(ids) < 2 || len(ids) > 500 || name == "" || utf8.RuneCountInString(name) > 128 {
		return common.NewMessage("Invalid parameters")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var channels []*Channel
		if err := lockForUpdate(tx).Where("id IN ?", ids).Order("id").Find(&channels).Error; err != nil {
			return err
		}
		var source *Channel
		for _, ch := range channels {
			if ch.Id == parentID {
				source = ch
			}
		}
		if source == nil || len(channels) != len(ids) || (source.Type != constant.ChannelTypeAdvancedCustom && source.Type != constant.ChannelTypeOpenAI) {
			return common.NewMessage("Invalid parameters")
		}
		seen := make(map[string]bool, len(channels))
		for _, ch := range channels {
			if ch.Type != source.Type || strings.TrimRight(ch.GetBaseURL(), "/") != strings.TrimRight(source.GetBaseURL(), "/") || ch.KeyParentID != 0 || ch.ChannelInfo.IsMultiKey || strings.TrimSpace(ch.Key) == "" || seen[ch.Key] || len(ch.GetKeys()) != 1 {
				return common.NewMessage("Select single-key channels with distinct keys from the same upstream")
			}
			seen[ch.Key] = true
		}
		for _, ch := range channels {
			ch.KeyParentID = source.Id
			ch.MultiKeyName = name
			ch.Models, ch.ModelMapping, ch.TestModel = source.Models, source.ModelMapping, source.TestModel
			result := tx.Model(ch).Where("key_parent_id = 0").Select("key_parent_id", "multi_key_name", "models", "model_mapping", "test_model").Updates(ch)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrChannelKeyChanged
			}
			if err := ch.UpdateAbilities(tx); err != nil {
				return err
			}
		}
		return nil
	})
}

func ChannelKeyRows(parentID int) ([]*Channel, error) {
	var rows []*Channel
	err := DB.Where("key_parent_id = ? AND key_parent_id > 0", parentID).Order("id").Find(&rows).Error
	return rows, err
}

// Fold before applying limit, offset and type counts. Searching for a child
// must still open the complete list of keys, not just the matching key.
func ChannelKeyViewQuery(keyword, group, model string, status int) *gorm.DB {
	const id = "CASE WHEN key_parent_id > 0 THEN key_parent_id ELSE id END"
	q := DB.Model(&Channel{})
	if keyword != "" || group != "" || model != "" {
		matches := filterChannels(ApplyChannelGroupFilter(DB.Model(&Channel{}), group), keyword, model, false, true)
		q = q.Where("id IN (?)", matches.Select(id))
	} else {
		q = q.Where("key_parent_id = 0 OR key_parent_id = id")
	}
	if status >= 0 {
		enabled := DB.Model(&Channel{}).Select(id).Where("status = ?", common.ChannelStatusEnabled)
		if status == common.ChannelStatusEnabled {
			q = q.Where("id IN (?)", enabled)
		} else {
			q = q.Where("id NOT IN (?)", enabled)
		}
	}
	return q
}

func SummarizeChannelKeys(rows []*Channel) error {
	byID := make(map[int]*Channel)
	ids := make([]int, 0)
	for _, ch := range rows {
		if ch.KeyParentID == 0 {
			continue
		}
		ids = append(ids, ch.Id)
		byID[ch.Id] = ch
		ch.Name = ch.MultiKeyName
		ch.UsedQuota, ch.ResponseTime, ch.TestTime, ch.Balance = 0, 0, 0, 0
		ch.ChannelInfo = ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModeWeighted, MultiKeyStatusList: map[int]int{}}
	}
	if len(ids) == 0 {
		return nil
	}
	var members []Channel
	if err := DB.Select("key_parent_id", "status", "used_quota", "response_time", "test_time", "balance").Where("key_parent_id IN ?", ids).Order("id").Find(&members).Error; err != nil {
		return err
	}
	for _, member := range members {
		ch := byID[member.KeyParentID]
		if member.Status == common.ChannelStatusEnabled {
			ch.Status = member.Status
		} else {
			ch.ChannelInfo.MultiKeyStatusList[ch.ChannelInfo.MultiKeySize] = member.Status
		}
		ch.ChannelInfo.MultiKeySize++
		ch.UsedQuota += member.UsedQuota
		ch.Balance += member.Balance
		if member.TestTime > ch.TestTime {
			ch.TestTime, ch.ResponseTime = member.TestTime, member.ResponseTime
		}
	}
	return nil
}

func changeChannelKeys(parentID int, change func(*gorm.DB, *Channel, []*Channel) error) error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		var keys []*Channel
		if err := lockForUpdate(tx).Where("key_parent_id = ? AND key_parent_id > 0", parentID).Order("id").Find(&keys).Error; err != nil {
			return err
		}
		for _, ch := range keys {
			if ch.Id == parentID {
				return change(tx, ch, keys)
			}
		}
		return ErrChannelKeyChanged
	})
	if err == nil {
		BumpSyncTopic(SyncTopicChannels)
	}
	return err
}

func AddChannelKey(parentID int, key, name, proxy string) error {
	return changeChannelKeys(parentID, func(tx *gorm.DB, source *Channel, keys []*Channel) error {
		for _, ch := range keys {
			if key == ch.Key {
				return common.NewMessage("Invalid or duplicate key")
			}
		}
		ch := *source
		ch.Id, ch.ChannelInfo, ch.Keys = 0, ChannelInfo{}, nil
		ch.Name, ch.Key, ch.Status = name, key, common.ChannelStatusManuallyDisabled
		ch.CreatedTime, ch.TestTime, ch.ResponseTime = common.GetTimestamp(), 0, 0
		ch.OtherInfo, ch.Remark, ch.UsedQuota, ch.Balance, ch.BalanceUpdatedTime = "", nil, 0, 0, 0
		settings := ch.GetSetting()
		settings.Proxy = proxy
		ch.SetSetting(settings)
		if err := ch.ValidateSettings(); err != nil {
			return err
		}
		if err := tx.Create(&ch).Error; err != nil {
			return err
		}
		return ch.AddAbilities(tx)
	})
}

// Operate on the exact credential that was listed. An index alone could
// identify a different account after a concurrent edit.
func ChannelKeyAt(keys []*Channel, index *int, ref string) (*Channel, error) {
	if index == nil || *index < 0 || *index >= len(keys) || ref == "" {
		return nil, common.NewMessage("Invalid parameters")
	}
	ch := keys[*index]
	if ch.KeyRef(ch.Key) != ref {
		return nil, common.NewMessage("The channel key changed. Reload the list.")
	}
	return ch, nil
}

func EditChannelKey(parentID int, index *int, ref string, edit func(*Channel) error) error {
	return changeChannelKeys(parentID, func(tx *gorm.DB, _ *Channel, keys []*Channel) error {
		ch, err := ChannelKeyAt(keys, index, ref)
		if err != nil {
			return err
		}
		originalKey := ch.Key
		if err := edit(ch); err != nil {
			return err
		}
		columns := []string{"name", "priority", "weight", "auto_ban", "setting"}
		if ch.Key != originalKey {
			for _, other := range keys {
				if other.Id != ch.Id && other.Key == ch.Key {
					return common.NewMessage("Invalid or duplicate key")
				}
			}
			ch.ResponseTime, ch.TestTime = 0, 0
			columns = append(columns, "key", "response_time", "test_time")
		}
		if err := tx.Model(ch).Select(columns).Updates(ch).Error; err != nil {
			return err
		}
		return ch.UpdateAbilities(tx)
	})
}

func SetChannelKeysStatus(parentID int, action string, index *int, ref string) ([]int, error) {
	var disabled []int
	err := changeChannelKeys(parentID, func(tx *gorm.DB, _ *Channel, keys []*Channel) error {
		if action == "enable_key" || action == "disable_key" {
			ch, err := ChannelKeyAt(keys, index, ref)
			if err != nil {
				return err
			}
			keys = []*Channel{ch}
		}
		for _, ch := range keys {
			info := ch.GetOtherInfo()
			if ch.Status == common.ChannelStatusSevereDisabled {
				if action == "enable_key" || action == "disable_key" {
					return common.NewMessage("Invalid parameters")
				}
				continue
			}
			at := any(common.GetTimestamp())
			switch action {
			case "pause_keys":
				if ch.Status == common.ChannelStatusAutoDisabled {
					info["paused_recovery"] = map[string]any{"reason": info["status_reason"], "time": info["status_time"]}
				} else if ch.Status != common.ChannelStatusEnabled {
					continue
				}
				ch.Status = common.ChannelStatusManuallyDisabled
				info["status_reason"] = "multi_key_paused"
			case "resume_keys":
				if ch.Status != common.ChannelStatusManuallyDisabled || info["status_reason"] != "multi_key_paused" {
					continue
				}
				ch.Status = common.ChannelStatusEnabled
				info["status_reason"] = ""
				if previous, ok := info["paused_recovery"].(map[string]any); ok {
					ch.Status = common.ChannelStatusAutoDisabled
					info["status_reason"], at = previous["reason"], previous["time"]
				}
			case "enable_key", "enable_all_keys":
				ch.Status = common.ChannelStatusEnabled
				info["status_reason"] = ""
			case "disable_key", "disable_all_keys":
				ch.Status = common.ChannelStatusManuallyDisabled
				info["status_reason"] = "manual operation"
			default:
				return common.NewMessage("Unsupported operation")
			}
			if ch.Status != common.ChannelStatusEnabled {
				disabled = append(disabled, ch.Id)
			}
			if action != "pause_keys" {
				delete(info, "paused_recovery")
			}
			info["status_time"] = at
			ch.SetOtherInfo(info)
			if err := tx.Model(ch).Select("status", "other_info").Updates(ch).Error; err != nil {
				return err
			}
			if err := tx.Model(&Ability{}).Where("channel_id = ?", ch.Id).Update("enabled", ch.Status == common.ChannelStatusEnabled).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return disabled, err
}

func SplitChannelKeys(parentID int) error {
	return changeChannelKeys(parentID, func(tx *gorm.DB, _ *Channel, keys []*Channel) error {
		for _, ch := range keys {
			info := ch.GetOtherInfo()
			if info["status_reason"] == "multi_key_paused" && ch.Status == common.ChannelStatusManuallyDisabled {
				info["status_reason"] = "manual operation"
				if previous, ok := info["paused_recovery"].(map[string]any); ok {
					ch.Status = common.ChannelStatusAutoDisabled
					info["status_reason"], info["status_time"] = previous["reason"], previous["time"]
				}
			}
			delete(info, "paused_recovery")
			ch.SetOtherInfo(info)
			if err := tx.Model(ch).Updates(map[string]any{"key_parent_id": 0, "multi_key_name": "", "status": ch.Status, "other_info": ch.OtherInfo}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// The form serializes each settings object as a whole. Compare its typed
// fields with the original source to preserve other members' overrides.
func applySharedSettingChanges[T dto.ChannelSettings | dto.ChannelOtherSettings](source, edited, member T) T {
	before, after := reflect.ValueOf(source), reflect.ValueOf(edited)
	result := reflect.ValueOf(&member).Elem()
	for i := range result.NumField() {
		if result.Field(i).CanSet() && !reflect.DeepEqual(before.Field(i).Interface(), after.Field(i).Interface()) {
			result.Field(i).Set(after.Field(i))
		}
	}
	return member
}

// Only explicitly edited routing fields apply to every key. Credentials,
// proxies, status, subscriptions and accounting stay with their own channel.
func UpdateMultiKeyChannel(parentID int, patch *Channel, fields map[string]any) error {
	return changeChannelKeys(parentID, func(tx *gorm.DB, parent *Channel, keys []*Channel) error {
		version, _ := ChannelKeyRevision(keys)
		if version == "" || fields["key_revision"] != version {
			return common.NewMessage("The channel key changed. Reload the list.")
		}
		if patch.Type != 0 && patch.Type != parent.Type || patch.Key != "" {
			return common.NewMessage("Invalid parameters")
		}
		routing := make(map[string]any, 2)
		if _, ok := fields["priority"]; ok {
			if patch.Priority == nil || *patch.Priority < -999 || *patch.Priority > 10000 {
				return common.NewMessage("Invalid parameters")
			}
			routing["priority"] = *patch.Priority
		}
		if _, ok := fields["weight"]; ok {
			if patch.Weight == nil || *patch.Weight > 10000 {
				return common.NewMessage("Invalid parameters")
			}
			routing["weight"] = *patch.Weight
		}
		if _, ok := fields["name"]; ok {
			name := strings.TrimSpace(patch.Name)
			if name == "" || utf8.RuneCountInString(name) > 128 {
				return common.NewMessage("Invalid parameters")
			}
			if err := tx.Model(&Channel{}).Where("key_parent_id = ?", parent.Id).Update("multi_key_name", name).Error; err != nil {
				return err
			}
		}
		source := *parent
		for _, ch := range keys {
			updates := make([]string, 0, len(fields))
			for field := range fields {
				switch field {
				case "models":
					ch.Models = patch.Models
				case "model_mapping":
					ch.ModelMapping = patch.ModelMapping
				case "test_model":
					ch.TestModel = patch.TestModel
				case "group":
					ch.Group = patch.Group
				case "base_url":
					ch.BaseURL = patch.BaseURL
				case "header_override":
					ch.HeaderOverride = patch.HeaderOverride
				case "param_override":
					ch.ParamOverride = patch.ParamOverride
				case "status_code_mapping":
					ch.StatusCodeMapping = patch.StatusCodeMapping
				case "openai_organization":
					ch.OpenAIOrganization = patch.OpenAIOrganization
					field = "open_ai_organization"
				case "tag":
					ch.Tag = patch.Tag
				case "other":
					ch.Other = patch.Other
				case "settings":
					ch.SetOtherSettings(applySharedSettingChanges(source.GetOtherSettings(), patch.GetOtherSettings(), ch.GetOtherSettings()))
				case "setting":
					local := ch.GetSetting()
					settings := applySharedSettingChanges(source.GetSetting(), patch.GetSetting(), local)
					settings.Proxy = local.Proxy
					ch.SetSetting(settings)
				default:
					continue
				}
				updates = append(updates, field)
			}
			if len(updates) == 0 {
				continue
			}
			if err := ch.ValidateSettings(); err != nil {
				return err
			}
			if err := tx.Model(ch).Select(updates).Updates(ch).Error; err != nil {
				return err
			}
			if err := ch.UpdateAbilities(tx); err != nil {
				return err
			}
		}
		if len(routing) == 0 {
			return nil
		}
		// Shared model edits above can recreate abilities. Update both copies
		// of the routing fields last, including disabled keys and zero weights.
		ids := make([]int, len(keys))
		for i, ch := range keys {
			ids[i] = ch.Id
		}
		if err := tx.Model(&Channel{}).Where("id IN ?", ids).Updates(routing).Error; err != nil {
			return err
		}
		return tx.Model(&Ability{}).Where("channel_id IN ?", ids).Updates(routing).Error
	})
}

// Discovery only owns model-list fields. It must not propagate unrelated
// provider settings, nor write credentials used to probe the upstream.
func SaveMultiKeyDiscovery(channel *Channel, originalModels string, settings dto.ChannelOtherSettings, modelsChanged bool) error {
	return changeChannelKeys(channel.KeyParentID, func(tx *gorm.DB, parent *Channel, keys []*Channel) error {
		if parent.Id != channel.Id || parent.Models != originalModels || parent.OtherSettings != channel.OtherSettings {
			return ErrChannelKeyChanged
		}
		for _, key := range keys {
			options := key.GetOtherSettings()
			options.UpstreamModelUpdateLastCheckTime = settings.UpstreamModelUpdateLastCheckTime
			options.UpstreamModelUpdateLastDetectedModels = settings.UpstreamModelUpdateLastDetectedModels
			options.UpstreamModelUpdateLastRemovedModels = settings.UpstreamModelUpdateLastRemovedModels
			options.UpstreamModelUpdateIgnoredModels = settings.UpstreamModelUpdateIgnoredModels
			key.SetOtherSettings(options)
			updates := map[string]any{"settings": key.OtherSettings}
			if modelsChanged {
				key.Models = channel.Models
				updates["models"] = key.Models
			}
			if err := tx.Model(key).Updates(updates).Error; err != nil {
				return err
			}
			if modelsChanged {
				if err := key.UpdateAbilities(tx); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
