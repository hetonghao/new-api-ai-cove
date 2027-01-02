package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// The balance is not an OpenAI field: it is the account's own cycle credit
// minus the spend billed since the current ChatGPT subscription cycle began.
//
// OpenAI bills costs per whole UTC day and drops a day whose bucket ends after
// the requested end_time, so a cycle that starts or ends mid-day cannot be read
// directly. The usage endpoint trims to the exact second, so the boundary days
// are scaled by the share of that day's tokens that falls inside the cycle.
const (
	deviMonOpenAIDefaultLimitUSD = 200
	deviMonOpenAIMaxLimitUSD     = 1_000_000
	deviMonOpenAIRequestTimeout  = 30 * time.Second
	deviMonOpenAIMaxResponseSize = 8 << 20
	deviMonOpenAIDay             = 24 * time.Hour
	deviMonOpenAIMemberPageSize  = 100
	deviMonOpenAIMaxPages        = 8
)

// Variable so tests can serve the organization API locally.
var deviMonOpenAIBase = "https://api.openai.com/v1"

// deviMonOpenAIAccess is one account's organization API identity and client.
type deviMonOpenAIAccess struct {
	adminKey string
	client   *http.Client
}

var (
	// ErrDeviMonOpenAIOrganizationMismatch stops a key from another organization
	// being bound to this mailbox, which would report someone else's spend.
	ErrDeviMonOpenAIOrganizationMismatch = errors.New("this admin key belongs to another organization")
	ErrDeviMonOpenAIKeyRejected          = errors.New("OpenAI rejected this admin key")
	ErrDeviMonOpenAIKeyScope             = errors.New("this admin key cannot read organization usage")
	ErrDeviMonOpenAIInvalidLimit         = errors.New("the cycle credit must be a positive USD amount")
	// ErrDeviMonOpenAIWindowTooWide marks a cycle whose daily buckets do not
	// fit one page; reporting a partial spend would understate it.
	ErrDeviMonOpenAIWindowTooWide = errors.New("the subscription cycle is longer than one page of daily costs")
)

// DeviMonAPIBalance is one account's OpenAI spend inside the current ChatGPT
// subscription cycle. RemainingUSD turns negative when the cycle overspends.
type DeviMonAPIBalance struct {
	SourceID     string  `json:"source_id,omitempty"`
	LimitUSD     float64 `json:"limit_usd"`
	SpentUSD     float64 `json:"spent_usd"`
	RemainingUSD float64 `json:"remaining_usd"`
	CycleStartAt int64   `json:"cycle_start_at"`
	CycleEndAt   int64   `json:"cycle_end_at"`
	ObservedAtMS int64   `json:"observed_at_ms"`
	// UnattributedUSD is billed spend on a boundary day that could not be split
	// between the two cycles. It is excluded from SpentUSD and reported so the
	// operator can see what the balance leaves out.
	UnattributedUSD float64                `json:"unattributed_usd,omitempty"`
	Daily           []DeviMonAPIDailySpend `json:"daily,omitempty"`
	Composition     []DeviMonAPICostShare  `json:"composition,omitempty"`
	Models          []DeviMonAPIModelUsage `json:"models,omitempty"`
}

type DeviMonAPIDailySpend struct {
	Date      string  `json:"date"`
	AmountUSD float64 `json:"amount_usd"`
}

// Category is one of cache_writes, cached_input, output, input or other; the
// console translates it.
type DeviMonAPICostShare struct {
	Category  string  `json:"category"`
	AmountUSD float64 `json:"amount_usd"`
}

type DeviMonAPIModelUsage struct {
	Model        string `json:"model"`
	Requests     int64  `json:"requests"`
	InputTokens  int64  `json:"input_tokens"`
	CachedTokens int64  `json:"cached_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

// DeviMonOpenAIAccountView is what the settings dialog shows. The key itself
// never leaves the gateway.
type DeviMonOpenAIAccountView struct {
	ChannelLink *DeviMonChannelLink `json:"channel_link,omitempty"`
	Email       string              `json:"email"`
	Configured  bool                `json:"configured"`
	LimitUSD    float64             `json:"limit_usd"`
}

func GetDeviMonOpenAIAccountViews(ctx context.Context) ([]DeviMonOpenAIAccountView, error) {
	rows, err := model.GetDeviMonOpenAIAccounts(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]DeviMonOpenAIAccountView, 0, len(rows))
	for email, row := range rows {
		view := DeviMonOpenAIAccountView{Email: email, Configured: row.AdminKey != "", LimitUSD: row.LimitUSD}
		if row.ChannelKeyRef != nil {
			view.ChannelLink = &DeviMonChannelLink{KeyRef: *row.ChannelKeyRef}
		}
		views = append(views, view)
	}
	slices.SortFunc(views, func(a, b DeviMonOpenAIAccountView) int { return cmp.Compare(a.Email, b.Email) })
	return views, nil
}

// DeviMonSaveOpenAIAccount verifies the key before storing it, so a rejected
// key, a key without usage access or a key from another organization fails now
// instead of silently reporting another account's spend later.
func DeviMonSaveOpenAIAccount(ctx context.Context, email, adminKey string, limitUSD float64) error {
	return SaveDeviMonOpenAILink(ctx, email, adminKey, limitUSD, nil)
}

func SaveDeviMonOpenAILink(ctx context.Context, email, adminKey string, limitUSD float64, link *DeviMonChannelLink) error {
	if limitUSD <= 0 || limitUSD > deviMonOpenAIMaxLimitUSD {
		return ErrDeviMonOpenAIInvalidLimit
	}
	adminKey = strings.TrimSpace(adminKey)
	var ref *string
	if link != nil && link.KeyRef != "" {
		if err := validateDeviMonKeyRef(ctx, link.KeyRef); err != nil {
			return err
		}
		ref = &link.KeyRef
	}
	if adminKey == "" {
		// An empty key keeps the stored one: the cycle credit is configurable
		// on its own and must not force the operator to paste the credential
		// again.
		row, err := model.GetDeviMonOpenAIAccount(ctx, email)
		if errors.Is(err, model.ErrDeviMonOpenAIAccountMissing) || (err == nil && row.AdminKey == "") {
			return ErrDeviMonOpenAIKeyRejected
		}
		if err != nil {
			return err
		}
		row.LimitUSD = limitUSD
		if link != nil {
			row.ChannelKeyRef = ref
		}
		return model.SaveDeviMonOpenAIAccount(ctx, &row)
	}
	proxyURL, err := deviMonStoredProxy(ctx, email)
	if err != nil {
		return err
	}
	client, err := deviMonProxyClient(proxyURL)
	if err != nil {
		return err
	}
	access := deviMonOpenAIAccess{adminKey: adminKey, client: client}
	var organization struct {
		ID string `json:"id"`
	}
	if err := deviMonOpenAICall(ctx, access, "/organization", nil, &organization); err != nil {
		return err
	}
	var probe struct {
		Object string `json:"object"`
	}
	if err := deviMonOpenAICall(ctx, access, "/organization/costs", url.Values{
		"start_time":   {strconv.FormatInt(time.Now().AddDate(0, 0, -1).Unix(), 10)},
		"bucket_width": {"1d"},
		"limit":        {"1"},
	}, &probe); err != nil {
		return err
	}
	var members struct {
		Data    []deviMonOpenAIMember `json:"data"`
		HasMore bool                  `json:"has_more"`
	}
	if err := deviMonOpenAICall(ctx, access, "/organization/users", url.Values{
		"limit": {strconv.Itoa(deviMonOpenAIMemberPageSize)},
	}, &members); err != nil {
		return err
	}
	// Only a complete member list can prove the key belongs to another
	// organization; a truncated page must not reject a valid key.
	complete := !members.HasMore && len(members.Data) < deviMonOpenAIMemberPageSize
	matched := slices.ContainsFunc(members.Data, func(member deviMonOpenAIMember) bool {
		return strings.EqualFold(strings.TrimSpace(member.Email), strings.TrimSpace(email))
	})
	if complete && !matched {
		return ErrDeviMonOpenAIOrganizationMismatch
	}
	encrypted, err := common.EncryptCredential(adminKey)
	if err != nil {
		return err
	}
	row := model.DeviMonOpenAIAccount{Email: email, AdminKey: encrypted, ChannelKeyRef: ref, LimitUSD: limitUSD}
	return model.SaveDeviMonOpenAIAccount(ctx, &row)
}

// deviMonOpenAIMember is one row of the organization member list.
type deviMonOpenAIMember struct {
	Email string `json:"email"`
}

// DeviMonForgetOpenAIAccount drops the stored key, so the row stops showing a
// balance on the next collection.
func DeviMonForgetOpenAIAccount(ctx context.Context, email string) error {
	return model.DeleteDeviMonOpenAIAccount(ctx, email)
}

// deviMonOpenAIDayCost is one UTC day's billed spend, split by cost category.
type deviMonOpenAIDayCost struct {
	amount float64
	shares map[string]float64
}

// readDeviMonOpenAIBalance returns nil when the account has no admin key, so
// an unconfigured row keeps its current layout.
func readDeviMonOpenAIBalance(ctx context.Context, email, renewAt, renewStart string, now time.Time) (*DeviMonAPIBalance, error) {
	row, err := model.GetDeviMonOpenAIAccount(ctx, email)
	if errors.Is(err, model.ErrDeviMonOpenAIAccountMissing) || (err == nil && row.AdminKey == "") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	adminKey, err := common.DecryptCredential(row.AdminKey)
	if err != nil {
		return nil, errors.New("the stored OpenAI admin key cannot be read")
	}
	proxyURL, err := deviMonStoredProxy(ctx, email)
	if err != nil {
		return nil, err
	}
	client, err := deviMonProxyClient(proxyURL)
	if err != nil {
		return nil, err
	}
	access := deviMonOpenAIAccess{adminKey: adminKey, client: client}
	start, end, ok := deviMonOpenAICycle(renewAt, renewStart)
	if !ok {
		return nil, errors.New("the ChatGPT subscription dates are unavailable")
	}
	limit := row.LimitUSD
	if limit <= 0 {
		limit = deviMonOpenAIDefaultLimitUSD
	}
	balance := &DeviMonAPIBalance{LimitUSD: limit, CycleStartAt: start.Unix(), CycleEndAt: end.Unix(), ObservedAtMS: now.UnixMilli()}
	balance.SourceID = deviMonBalanceSource(row)
	until := now
	if end.Before(until) {
		until = end
	}
	if !until.After(start) {
		return balance, nil
	}

	firstDay := start.UTC().Truncate(deviMonOpenAIDay)
	costs, err := deviMonOpenAICosts(ctx, access, firstDay, deviMonOpenAICeilDay(until))
	if err != nil {
		return nil, err
	}
	factors, unsplittable, err := deviMonOpenAIDayFactors(ctx, access, start, until, end.Before(now), costs)
	if err != nil {
		return nil, err
	}
	composition := map[string]float64{}
	for day, cost := range costs {
		factor, trimmed := factors[day]
		if !trimmed {
			factor = 1
		}
		amount := cost.amount * factor
		if amount <= 0 {
			continue
		}
		balance.SpentUSD += amount
		balance.Daily = append(balance.Daily, DeviMonAPIDailySpend{Date: day.Format("2006-01-02"), AmountUSD: amount})
		for category, share := range cost.shares {
			composition[category] += share * factor
		}
	}
	// A boundary day whose tokens cannot be split is not charged to this
	// cycle, but its spend is still reported so the balance never hides it.
	for _, day := range unsplittable {
		if cost, ok := costs[day]; ok {
			balance.UnattributedUSD += cost.amount
		}
	}
	slices.SortFunc(balance.Daily, func(a, b DeviMonAPIDailySpend) int { return cmp.Compare(a.Date, b.Date) })
	for category, amount := range composition {
		if amount > 0 {
			balance.Composition = append(balance.Composition, DeviMonAPICostShare{Category: category, AmountUSD: amount})
		}
	}
	slices.SortFunc(balance.Composition, func(a, b DeviMonAPICostShare) int { return cmp.Compare(b.AmountUSD, a.AmountUSD) })
	balance.RemainingUSD = limit - balance.SpentUSD
	// The breakdown is informational: a failed usage read must not hide a
	// balance that was already computed from billed costs.
	if usage, err := deviMonOpenAIModelUsage(ctx, access, firstDay, deviMonOpenAICeilDay(until)); err == nil {
		balance.Models = deviMonOpenAIAggregateModels(usage, factors)
	}
	return balance, nil
}

// deviMonOpenAICycle resolves the window from the ChatGPT subscription dates.
// The id_token start claim is only a sign-in snapshot, so a claim older than
// the month before the renewal is ignored: a renewed subscription must never
// inherit the previous cycle's spend.
func deviMonOpenAICycle(renewAt, renewStart string) (start, end time.Time, ok bool) {
	end, err := deviMonOpenAITime(renewAt)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	start = end.AddDate(0, -1, 0)
	if claimed, err := deviMonOpenAITime(renewStart); err == nil && claimed.After(start) && !claimed.After(end) {
		start = claimed
	}
	return start, end, true
}

func deviMonOpenAITime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, errors.New("empty time")
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.Unix(seconds, 0).UTC(), nil
	}
	return time.Parse(time.RFC3339, value)
}

// deviMonOpenAICeilDay is the day boundary at or after t. Costs drop a day
// whose bucket ends after the requested end_time, so the current day is only
// returned when the request reaches the next boundary.
func deviMonOpenAICeilDay(t time.Time) time.Time {
	utc := t.UTC()
	day := utc.Truncate(deviMonOpenAIDay)
	if utc.Equal(day) {
		return day
	}
	return day.Add(deviMonOpenAIDay)
}

// deviMonOpenAIDayFactors scales the two boundary days to the part of the day
// inside the cycle. The end day only needs it when the cycle already ended;
// an open cycle is measured up to now, which is all the day bucket holds.
func deviMonOpenAIDayFactors(ctx context.Context, access deviMonOpenAIAccess, start, until time.Time, ended bool, costs map[time.Time]*deviMonOpenAIDayCost) (map[time.Time]float64, []time.Time, error) {
	firstDay := start.UTC().Truncate(deviMonOpenAIDay)
	lastDay := until.UTC().Truncate(deviMonOpenAIDay)
	factors := map[time.Time]float64{}
	var unsplittable []time.Time
	split := func(day, from, to time.Time) error {
		share, splittable, err := deviMonOpenAIDayShare(ctx, access, day, from, to)
		if err != nil {
			return err
		}
		factors[day] = share
		if !splittable {
			unsplittable = append(unsplittable, day)
		}
		return nil
	}
	if firstDay.Equal(lastDay) {
		if start.Equal(firstDay) && until.Equal(lastDay.Add(deviMonOpenAIDay)) {
			return factors, nil, nil
		}
		if !deviMonOpenAIDayBilled(costs, firstDay) {
			return factors, nil, nil
		}
		if err := split(firstDay, start, until); err != nil {
			return nil, nil, err
		}
		return factors, unsplittable, nil
	}
	if !start.Equal(firstDay) && deviMonOpenAIDayBilled(costs, firstDay) {
		if err := split(firstDay, start, firstDay.Add(deviMonOpenAIDay)); err != nil {
			return nil, nil, err
		}
	}
	if ended && !until.Equal(lastDay) && deviMonOpenAIDayBilled(costs, lastDay) {
		if err := split(lastDay, lastDay, until); err != nil {
			return nil, nil, err
		}
	}
	return factors, unsplittable, nil
}

// A day without billed spend needs no split, so it costs no upstream call.
func deviMonOpenAIDayBilled(costs map[time.Time]*deviMonOpenAIDayCost, day time.Time) bool {
	cost, ok := costs[day]
	return ok && cost.amount > 0
}

// deviMonOpenAIDayShare is how much of a UTC day's tokens falls inside
// [from, until). A day without usage tokens cannot be split at all, so it
// reports splittable=false and the caller keeps that day's spend out of the
// cycle instead of charging it to a cycle it may not belong to.
func deviMonOpenAIDayShare(ctx context.Context, access deviMonOpenAIAccess, day, from, until time.Time) (float64, bool, error) {
	whole, err := deviMonOpenAIHourlyTokens(ctx, access, day, day.Add(deviMonOpenAIDay))
	if err != nil {
		return 0, false, err
	}
	if whole <= 0 {
		return 0, false, nil
	}
	inside, err := deviMonOpenAIHourlyTokens(ctx, access, from, until)
	if err != nil {
		return 0, false, err
	}
	return math.Min(math.Max(inside/whole, 0), 1), true, nil
}

func deviMonOpenAIHourlyTokens(ctx context.Context, access deviMonOpenAIAccess, from, until time.Time) (float64, error) {
	buckets, err := deviMonOpenAIUsage(ctx, access, from, until, "1h", "")
	if err != nil {
		return 0, err
	}
	total := 0.0
	for _, bucket := range buckets {
		for _, result := range bucket.Results {
			total += float64(result.InputTokens + result.OutputTokens)
		}
	}
	return total, nil
}

// deviMonOpenAICosts reads the billed spend per whole UTC day, split by the
// line item categories the console shows.
type deviMonOpenAICostBucket struct {
	StartTime int64 `json:"start_time"`
	Results   []struct {
		LineItem string `json:"line_item"`
		Amount   struct {
			Value float64 `json:"value"`
		} `json:"amount"`
	} `json:"results"`
}

func deviMonOpenAICosts(ctx context.Context, access deviMonOpenAIAccess, from, endTime time.Time) (map[time.Time]*deviMonOpenAIDayCost, error) {
	days := map[time.Time]*deviMonOpenAIDayCost{}
	cursor := ""
	for range deviMonOpenAIMaxPages {
		query := url.Values{
			"start_time":   {strconv.FormatInt(from.Unix(), 10)},
			"end_time":     {strconv.FormatInt(endTime.Unix(), 10)},
			"bucket_width": {"1d"},
			"limit":        {"31"},
			"group_by":     {"line_item"},
		}
		if cursor != "" {
			query.Set("page", cursor)
		}
		var page struct {
			Data     []deviMonOpenAICostBucket `json:"data"`
			HasMore  bool                      `json:"has_more"`
			NextPage string                    `json:"next_page"`
		}
		if err := deviMonOpenAICall(ctx, access, "/organization/costs", query, &page); err != nil {
			return nil, err
		}
		for _, bucket := range page.Data {
			day := time.Unix(bucket.StartTime, 0).UTC().Truncate(deviMonOpenAIDay)
			cost := days[day]
			if cost == nil {
				cost = &deviMonOpenAIDayCost{shares: map[string]float64{}}
				days[day] = cost
			}
			for _, result := range bucket.Results {
				cost.amount += result.Amount.Value
				cost.shares[deviMonOpenAICostCategory(result.LineItem)] += result.Amount.Value
			}
		}
		if !page.HasMore {
			return days, nil
		}
		// A truncated window would understate the spend, so a page that cannot
		// be continued fails the read instead of reporting a partial total.
		if page.NextPage == "" {
			return nil, ErrDeviMonOpenAIWindowTooWide
		}
		cursor = page.NextPage
	}
	return nil, ErrDeviMonOpenAIWindowTooWide
}

func deviMonOpenAICostCategory(lineItem string) string {
	item := strings.ToLower(lineItem)
	switch {
	case strings.Contains(item, "cache write"):
		return "cache_writes"
	case strings.Contains(item, "cached input"):
		return "cached_input"
	case strings.Contains(item, "output"):
		return "output"
	case strings.Contains(item, "input"):
		return "input"
	}
	return "other"
}

type deviMonOpenAIUsageBucket struct {
	StartTime int64 `json:"start_time"`
	Results   []struct {
		Model             string `json:"model"`
		NumModelRequests  int64  `json:"num_model_requests"`
		InputTokens       int64  `json:"input_tokens"`
		InputCachedTokens int64  `json:"input_cached_tokens"`
		OutputTokens      int64  `json:"output_tokens"`
	} `json:"results"`
}

func deviMonOpenAIUsage(ctx context.Context, access deviMonOpenAIAccess, from, until time.Time, bucketWidth, groupBy string) ([]deviMonOpenAIUsageBucket, error) {
	buckets := []deviMonOpenAIUsageBucket{}
	cursor := ""
	for range deviMonOpenAIMaxPages {
		query := url.Values{
			"start_time":   {strconv.FormatInt(from.Unix(), 10)},
			"end_time":     {strconv.FormatInt(until.Unix(), 10)},
			"bucket_width": {bucketWidth},
		}
		if bucketWidth == "1h" {
			query.Set("limit", "24")
		} else {
			query.Set("limit", "31")
		}
		if groupBy != "" {
			query.Set("group_by", groupBy)
		}
		if cursor != "" {
			query.Set("page", cursor)
		}
		var page struct {
			Data     []deviMonOpenAIUsageBucket `json:"data"`
			HasMore  bool                       `json:"has_more"`
			NextPage string                     `json:"next_page"`
		}
		if err := deviMonOpenAICall(ctx, access, "/organization/usage/completions", query, &page); err != nil {
			return nil, err
		}
		buckets = append(buckets, page.Data...)
		if !page.HasMore {
			return buckets, nil
		}
		if page.NextPage == "" {
			return nil, ErrDeviMonOpenAIWindowTooWide
		}
		cursor = page.NextPage
	}
	return nil, ErrDeviMonOpenAIWindowTooWide
}

// deviMonOpenAIModelUsage reads per-model token usage per whole day, so the
// same boundary factors keep the breakdown consistent with the counted spend.
func deviMonOpenAIModelUsage(ctx context.Context, access deviMonOpenAIAccess, from, endTime time.Time) (map[time.Time]map[string]DeviMonAPIModelUsage, error) {
	buckets, err := deviMonOpenAIUsage(ctx, access, from, endTime, "1d", "model")
	if err != nil {
		return nil, err
	}
	days := make(map[time.Time]map[string]DeviMonAPIModelUsage, len(buckets))
	for _, bucket := range buckets {
		day := time.Unix(bucket.StartTime, 0).UTC().Truncate(deviMonOpenAIDay)
		models := days[day]
		if models == nil {
			models = map[string]DeviMonAPIModelUsage{}
			days[day] = models
		}
		for _, result := range bucket.Results {
			usage := models[result.Model]
			usage.Model = result.Model
			usage.Requests += result.NumModelRequests
			usage.InputTokens += result.InputTokens
			usage.CachedTokens += result.InputCachedTokens
			usage.OutputTokens += result.OutputTokens
			models[result.Model] = usage
		}
	}
	return days, nil
}

func deviMonOpenAIAggregateModels(days map[time.Time]map[string]DeviMonAPIModelUsage, factors map[time.Time]float64) []DeviMonAPIModelUsage {
	totals := map[string]DeviMonAPIModelUsage{}
	for day, models := range days {
		factor, trimmed := factors[day]
		if !trimmed {
			factor = 1
		}
		for name, usage := range models {
			total := totals[name]
			total.Model = name
			total.Requests += int64(math.Round(float64(usage.Requests) * factor))
			total.InputTokens += int64(math.Round(float64(usage.InputTokens) * factor))
			total.CachedTokens += int64(math.Round(float64(usage.CachedTokens) * factor))
			total.OutputTokens += int64(math.Round(float64(usage.OutputTokens) * factor))
			totals[name] = total
		}
	}
	list := make([]DeviMonAPIModelUsage, 0, len(totals))
	for _, usage := range totals {
		if usage.Requests > 0 || usage.InputTokens > 0 || usage.OutputTokens > 0 {
			list = append(list, usage)
		}
	}
	slices.SortFunc(list, func(a, b DeviMonAPIModelUsage) int { return cmp.Compare(b.InputTokens, a.InputTokens) })
	return list
}

func deviMonOpenAICall(ctx context.Context, access deviMonOpenAIAccess, path string, query url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, deviMonOpenAIRequestTimeout)
	defer cancel()
	target := deviMonOpenAIBase + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return errors.New("request failed")
	}
	request.Header.Set("Authorization", "Bearer "+access.adminKey)
	request.Header.Set("Accept", "application/json")
	response, err := access.client.Do(request)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, deviMonOpenAIMaxResponseSize))
	if err != nil {
		return errors.New("read response failed")
	}
	if response.StatusCode != http.StatusOK {
		switch response.StatusCode {
		case http.StatusUnauthorized:
			return ErrDeviMonOpenAIKeyRejected
		case http.StatusForbidden:
			return ErrDeviMonOpenAIKeyScope
		}
		return fmt.Errorf("OpenAI returned HTTP %d", response.StatusCode)
	}
	if err := common.Unmarshal(raw, out); err != nil {
		return errors.New("unreadable response")
	}
	return nil
}
