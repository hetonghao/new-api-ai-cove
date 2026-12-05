package model

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type CodingPlanSchedulePreview struct {
	Enabled bool                           `json:"enabled"`
	Groups  map[string][]string            `json:"groups"`
	Group   string                         `json:"group"`
	Model   string                         `json:"model"`
	Rows    []CodingPlanSchedulePreviewRow `json:"rows"`
}

type CodingPlanSchedulePreviewRow struct {
	ChannelID       int        `json:"channel_id"`
	ChannelName     string     `json:"channel_name"`
	Priority        int64      `json:"priority"`
	ManualWeight    uint       `json:"manual_weight"`
	AutomaticWeight float64    `json:"automatic_weight"`
	Window          string     `json:"window"`
	ResetsAt        *time.Time `json:"resets_at"`
	Remaining       *float64   `json:"remaining_percent"`
	Reason          string     `json:"reason"`
	Supplement      bool       `json:"supplement"`
}

func PreviewCodingPlanSchedule(group, model string, now time.Time) (CodingPlanSchedulePreview, error) {
	preview := CodingPlanSchedulePreview{
		Enabled: CodingPlanSchedulingEnabled(), Groups: make(map[string][]string), Rows: []CodingPlanSchedulePreviewRow{},
	}
	schedule, err := readCodingPlanSchedule()
	if err != nil || len(schedule.quotas) == 0 {
		return preview, err
	}
	ids := slices.Collect(maps.Keys(schedule.quotas))
	var channels []Channel
	if err := DB.Select("id", "name").Where("id IN ? AND status = ?", ids, common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
		return preview, err
	}
	names := make(map[int]string, len(channels))
	for _, channel := range channels {
		names[channel.Id] = channel.Name
	}
	if len(names) == 0 {
		return preview, nil
	}
	var abilities []Ability
	if err := DB.Where("channel_id IN ? AND enabled = ?", slices.Collect(maps.Keys(names)), true).Find(&abilities).Error; err != nil {
		return preview, err
	}
	for _, ability := range abilities {
		preview.Groups[ability.Group] = append(preview.Groups[ability.Group], ability.Model)
	}
	for name, models := range preview.Groups {
		slices.Sort(models)
		preview.Groups[name] = slices.Compact(models)
	}
	if len(preview.Groups) == 0 {
		return preview, nil
	}
	if len(preview.Groups[group]) == 0 {
		group = slices.Sorted(maps.Keys(preview.Groups))[0]
	}
	if models := preview.Groups[group]; !slices.Contains(models, model) {
		model = models[0]
	}
	preview.Group, preview.Model = group, model
	pool := make(map[int64][]int)
	for _, ability := range abilities {
		if ability.Group != group || ability.Model != model {
			continue
		}
		var priority int64
		if ability.Priority != nil {
			priority = *ability.Priority
		}
		id := ability.ChannelId
		pool[priority] = append(pool[priority], id)
		quota := schedule.quotas[id]
		row := CodingPlanSchedulePreviewRow{
			ChannelID: id, ChannelName: names[id], Priority: priority, ManualWeight: ability.Weight,
			Window: quota.window.Key, ResetsAt: quota.window.ResetsAt,
		}
		if quota.window.UsedPercent != nil {
			remaining := max(0, 100-*quota.window.UsedPercent)
			row.Remaining = &remaining
		}
		preview.Rows = append(preview.Rows, row)
	}
	decisions := make(map[int]codingPlanDecision, len(preview.Rows))
	for _, candidates := range pool {
		maps.Copy(decisions, schedule.decisions(candidates, now))
	}
	for i := range preview.Rows {
		row := &preview.Rows[i]
		decision := decisions[row.ChannelID]
		row.AutomaticWeight = float64(decision.halfWeights) / 2
		row.Reason, row.Supplement = decision.reason, decision.supplement
	}
	slices.SortFunc(preview.Rows, func(a, b CodingPlanSchedulePreviewRow) int {
		return cmp.Or(cmp.Compare(b.Priority, a.Priority), cmp.Compare(b.AutomaticWeight, a.AutomaticWeight), cmp.Compare(a.ChannelID, b.ChannelID))
	})
	return preview, nil
}
