package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// One account's weekly allowance reading at one collection. UsedPercent is the
// share of weekly allowance already consumed (0-100), matching the monitor row.
type DeviMonAccountWeeklyPoint struct {
	UsedPercent *float64 `json:"used_percent"`
	WindowEnd   int64    `json:"window_end,omitempty"`
	Disabled    *bool    `json:"disabled,omitempty"`
}

type DeviMonAccountWeeklySeries struct {
	Key      string                              `json:"key"`
	Email    string                              `json:"email,omitempty"`
	Remark   string                              `json:"remark,omitempty"`
	Label    string                              `json:"label"`
	PlanType string                              `json:"plan_type,omitempty"`
	Current  bool                                `json:"current"`
	Points   map[int64]DeviMonAccountWeeklyPoint `json:"points"`
}

type DeviMonAccountWeeklyHistory struct {
	Collections []int64                      `json:"collections"`
	Accounts    []DeviMonAccountWeeklySeries `json:"accounts"`
}

// GetDeviMonAccountWeeklyHistory reads stored closing observations for every
// collection in the window. It never calls CPA, and never persists or exposes
// observations beyond the normalized weekly percentage.
func GetDeviMonAccountWeeklyHistory(ctx context.Context, window DeviMonSettlementWindow, now time.Time) (DeviMonAccountWeeklyHistory, error) {
	bounds, err := window.Bounds(now)
	if err != nil {
		return DeviMonAccountWeeklyHistory{}, err
	}
	rows, err := bounds.IntervalsWithObservations(ctx)
	if err != nil {
		return DeviMonAccountWeeklyHistory{}, err
	}
	result := DeviMonAccountWeeklyHistory{
		Collections: make([]int64, 0, len(rows)),
		Accounts:    []DeviMonAccountWeeklySeries{},
	}
	if len(rows) == 0 {
		return result, nil
	}

	remarks, _, err := model.GetDeviMonAccountNotes(ctx)
	if err != nil {
		return result, err
	}
	emailsByKey := map[string]string{}
	planByKey := map[string]string{}
	if state, stateErr := GetDeviMonState(); stateErr == nil && state.Snapshot != nil {
		for _, account := range state.Snapshot.Accounts {
			key := account.HistoryKey
			if key == "" {
				key = account.ResetKey
			}
			if key == "" {
				continue
			}
			email := model.DeviMonChatGPTEmail(account.DevinEmail)
			if email == "" {
				email = model.DeviMonChatGPTEmail(account.Email)
			}
			emailsByKey[key] = email
			planByKey[key] = account.PlanType
		}
	}

	byKey := map[string]*DeviMonAccountWeeklySeries{}
	planByObserved := map[string]string{}
	for _, row := range rows {
		result.Collections = append(result.Collections, row.EndAt)
		if len(row.Observations) == 0 {
			continue
		}
		var readings []deviMonSettlementObservation
		if common.Unmarshal(row.Observations, &readings) != nil {
			continue
		}
		counts := map[string]int{}
		ids := make([]string, len(readings))
		for i, reading := range readings {
			id := reading.Key
			if id == "" {
				id = "cred:" + reading.DevinCredential
			}
			ids[i] = id
			if id != "cred:" {
				counts[id]++
			}
		}
		for i, reading := range readings {
			id := ids[i]
			// Two credentials that claim the same account carry no single
			// trustworthy percentage for that collection.
			if id == "cred:" || counts[id] != 1 {
				continue
			}
			series, ok := byKey[id]
			if !ok {
				series = &DeviMonAccountWeeklySeries{
					Key:    id,
					Points: map[int64]DeviMonAccountWeeklyPoint{},
				}
				byKey[id] = series
			}
			series.Points[row.EndAt] = DeviMonAccountWeeklyPoint{
				UsedPercent: reading.UsedPercent,
				WindowEnd:   reading.WindowEnd,
				Disabled:    reading.DevinDisabled,
			}
			if reading.PlanType != "" {
				planByObserved[id] = reading.PlanType
			}
		}
	}

	for id, series := range byKey {
		hasValue := false
		for _, point := range series.Points {
			if point.UsedPercent != nil {
				hasValue = true
				break
			}
		}
		// A series with no verified weekly reading in the whole window is not
		// a weekly-percentage series and would only add an empty legend row.
		if !hasValue {
			continue
		}
		email := emailsByKey[id]
		if _, current := emailsByKey[id]; current {
			series.Current = true
		}
		series.Email = email
		series.Remark = remarks[email]
		series.PlanType = planByKey[id]
		if series.PlanType == "" {
			series.PlanType = planByObserved[id]
		}
		name := email
		if name == "" {
			name = shortWeeklySeriesKey(id)
		}
		series.Label = name
		if series.Remark != "" {
			series.Label = series.Remark + " · " + name
		}
		result.Accounts = append(result.Accounts, *series)
	}
	sort.Slice(result.Accounts, func(i, j int) bool {
		a, b := result.Accounts[i], result.Accounts[j]
		if a.Current != b.Current {
			return a.Current
		}
		aName, bName := a.Email, b.Email
		if aName == "" {
			aName = a.Label
		}
		if bName == "" {
			bName = b.Label
		}
		if aName != bName {
			return strings.ToLower(aName) < strings.ToLower(bName)
		}
		return a.Key < b.Key
	})
	return result, nil
}

func shortWeeklySeriesKey(key string) string {
	key = strings.TrimPrefix(key, "cred:")
	if len(key) > 8 {
		return key[:8]
	}
	return key
}
