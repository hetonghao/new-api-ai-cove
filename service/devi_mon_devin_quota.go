package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

var ErrDeviMonChatGPTQuota = errors.New("Devin quota updated, but ChatGPT quota could not be refreshed")
var ErrDeviMonDevinQuota = errors.New("Devin quota could not be refreshed")

// Only these quota observations may leave the CPA management boundary.
// Zero remaining is a valid reading; a missing percentage is unknown.
type DeviMonDevinQuota struct {
	DailyRemaining  *int  `json:"daily_remaining"`
	WeeklyRemaining *int  `json:"weekly_remaining"`
	DailyResetAt    int64 `json:"daily_reset_at,omitempty"`
	WeeklyResetAt   int64 `json:"weekly_reset_at,omitempty"`
	PlanEndsAt      int64 `json:"plan_ends_at,omitempty"`
	ObservedAtMS    int64 `json:"observed_at_ms,omitempty"`
	RefreshFailed   bool  `json:"refresh_failed,omitempty"`
}

func deviMonDevinQuota(file map[string]any) *DeviMonDevinQuota {
	observation, _ := file["quota"].(map[string]any)
	signals, _ := observation["signals"].(map[string]any)
	percent := func(key string) *int {
		s := strings.TrimSpace(strings.TrimSuffix(deviMonString(signals[key]), "%"))
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > 100 {
			return nil
		}
		return &n
	}
	seconds := func(key string) int64 {
		t, err := time.Parse(time.RFC3339, deviMonString(signals[key]))
		if err != nil {
			return 0
		}
		return max(0, t.Unix())
	}
	q := &DeviMonDevinQuota{
		DailyRemaining: percent("daily_quota_remaining_percent"), WeeklyRemaining: percent("weekly_quota_remaining_percent"),
		DailyResetAt: seconds("daily_quota_reset_at"), WeeklyResetAt: seconds("weekly_quota_reset_at"),
		PlanEndsAt: seconds("plan_end"),
	}
	if q.DailyRemaining == nil && q.WeeklyRemaining == nil && q.DailyResetAt == 0 && q.WeeklyResetAt == 0 && q.PlanEndsAt == 0 {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, deviMonString(observation["observed_at"])); err == nil {
		q.ObservedAtMS = max(0, t.UnixMilli())
	}
	return q
}

func refreshDeviMonDevinQuota(ctx context.Context, key string, devin DeviMonDevin) *DeviMonDevinQuota {
	last := DeviMonDevinQuota{}
	if devin.Quota != nil {
		last = *devin.Quota
	}
	last.RefreshFailed = true
	if devin.name == "" || devin.authIndex == "" {
		return &last
	}
	// The v8 route returns a management view, not the raw credential. Both
	// selectors come from the freshly resolved, unique same-email Devin entry.
	data, err := common.Marshal(map[string]string{"name": devin.name, "auth_index": devin.authIndex})
	if err != nil {
		return &last
	}
	// CPA's provider timeout is 30s. Leave room for its response and for the
	// other provider's result to be saved within the 45s manual refresh budget.
	ctx, cancel := context.WithTimeout(ctx, 32*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deviMonDevinBase+"/v8/management/credentials/refresh", bytes.NewReader(data))
	if err != nil {
		return &last
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	payload, err := deviMonDo(req)
	if err != nil || !deviMonBool(payload["ok"]) {
		return &last
	}
	file, _ := payload["auth"].(map[string]any)
	if deviMonString(file["provider"]) != "devin" || !strings.EqualFold(deviMonString(file["email"]), devin.Email) ||
		deviMonString(file["name"]) != devin.name || deviMonString(file["auth_index"]) != devin.authIndex {
		return &last
	}
	quota := deviMonDevinQuota(file)
	if quota == nil || quota.ObservedAtMS <= last.ObservedAtMS {
		return &last
	}
	invalidateDeviMonLiveInventory()
	return quota
}
