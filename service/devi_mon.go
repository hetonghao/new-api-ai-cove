package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// The Devin monitor reads two CPA instances through their management API.
// cpa-pro-2 holds the Codex accounts and cpa-pro-1 holds the Devin accounts;
// both are plain hostnames already resolvable from the new-api container.
const (
	deviMonInterruptedRetryDelay = time.Minute
	deviMonRequestTimeout        = 45 * time.Second
	deviMonMaxResponseSize       = 1 << 20
)

// Read targets stay variable so tests can serve them locally.
var (
	deviMonUsageURL     = "https://chatgpt.com/backend-api/wham/usage"
	deviMonCardsURL     = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"
	deviMonSubscribeURL = "https://chatgpt.com/backend-api/subscriptions"
)

// Collection targets stay variable so tests can point them at a local server.
// The account gap is deliberately wide: every probe costs a real upstream call.
var (
	deviMonCodexBase     = "http://cpa-pro:8318"
	deviMonDevinBase     = "http://cpa-pro-1:8319"
	deviMonAccountGapMin = 10 * time.Second
	deviMonAccountGapMax = 60 * time.Second
)

// DeviMonCard is one unused Codex rate-limit reset credit.
type DeviMonCard struct {
	ExpiresAt string `json:"expires_at"`
}

// DeviMonAccount is one Codex account with its weekly allowance, credits and
// reset cards, paired with the configuration of the same-email Devin account.
type DeviMonAccount struct {
	ObservedAtUS int64  `json:"observed_at_us,omitempty"`
	Email        string `json:"email"`
	// DevinEmail is the Devin account this row belongs to. It differs from
	// Email only when a stored session was bound to a rebound account, and it
	// is empty when the row has no Devin account at all.
	DevinEmail           string                        `json:"devin_email"`
	UsedPercent          *float64                      `json:"used_percent"`
	ResetAt              *int64                        `json:"reset_at"`
	PlanType             string                        `json:"plan_type"`
	CreditBalance        string                        `json:"credit_balance"`
	Unlimited            bool                          `json:"unlimited"`
	Cards                []DeviMonCard                 `json:"cards"`
	RenewAt              string                        `json:"renew_at"`
	RenewSource          string                        `json:"renew_source"`
	RenewStart           string                        `json:"renew_start,omitempty"`
	APIBalance           *DeviMonAPIBalance            `json:"api_balance,omitempty"`
	DevinDisabled        *bool                         `json:"devin_disabled"`
	DevinRequests        *DeviMonRequests              `json:"devin_requests,omitempty"`
	DevinQuota           *DeviMonDevinQuota            `json:"devin_quota,omitempty"`
	DevinRouting         *DeviMonRouting               `json:"devin_routing,omitempty"`
	Channel              string                        `json:"channel"`
	Error                string                        `json:"error"`
	ResetKey             string                        `json:"reset_key,omitempty"`
	ExhaustionAction     model.DeviMonExhaustionAction `json:"exhaustion_action,omitempty"`
	AutoReset            bool                          `json:"auto_reset,omitempty"`
	AutoEnableAfterReset bool                          `json:"auto_enable_after_reset"`
	WaitingForQuotaReset bool                          `json:"waiting_for_quota_reset,omitempty"`
	verifiedWeekly       bool
	quotaObservedAtUS    int64
	ResetOffer           *DeviMonResetOffer  `json:"reset_offer,omitempty"`
	ResetOutcome         DeviMonResetOutcome `json:"reset_outcome,omitempty"`
}

// DeviMonRouting holds CPA account overrides. A nil field means no override;
// a nil routing object means these settings were not collected.
type DeviMonRouting struct {
	Priority *int64 `json:"priority"`
	Weight   *int64 `json:"weight"`
}

// DeviMonDevin contains the configuration read from the Devin inventory.
type DeviMonDevin struct {
	name      string
	authIndex string
	Requests  *DeviMonRequests   `json:"requests,omitempty"`
	Quota     *DeviMonDevinQuota `json:"devin_quota,omitempty"`
	Email     string             `json:"email"`
	Disabled  bool               `json:"disabled"`
	Routing   *DeviMonRouting    `json:"devin_routing,omitempty"`
}

// DeviMonSnapshot is the last completed collection.
type DeviMonSnapshot struct {
	StartedAtUS             int64            `json:"started_at_us,omitempty"`
	CollectedAt             int64            `json:"collected_at"`
	DurationMS              int64            `json:"duration_ms"`
	IntervalMinutes         int              `json:"interval_minutes"`
	Accounts                []DeviMonAccount `json:"accounts"`
	UnpairedDevin           []DeviMonDevin   `json:"unpaired_devin"`
	Errors                  []string         `json:"errors"`
	settlementPoolComplete  bool
	settlementDevinOnlyPool string
	settlementAccounts      []deviMonSettlementAccount
}

// DeviMonKey returns the management key shared by both CPA instances.
func DeviMonKey() string {
	return strings.TrimSpace(common.GetEnvOrDefaultString("CPA_MANAGEMENT_KEY", ""))
}

type deviMonTask struct{}

func (deviMonTask) Type() string  { return model.SystemTaskTypeDevinMonitor }
func (deviMonTask) Enabled() bool { return DeviMonKey() != "" }
func (deviMonTask) Interval() time.Duration {
	return time.Duration(operation_setting.GetDeviMonSettings().IntervalMinutes) * time.Minute
}

type deviMonTaskPayload struct {
	AutoReset bool   `json:"auto_reset,omitempty"`
	RetryOf   string `json:"retry_of,omitempty"`
}

func (deviMonTask) NewPayload() any { return deviMonTaskPayload{AutoReset: true} }

// Intervals that divide the day, and whole hours/days, follow a local clock grid.
// Anchor on a local Monday so a seven-day interval also has a stable weekday.
func nextDeviMonCollection(finished time.Time, interval time.Duration) time.Time {
	if (24*time.Hour)%interval != 0 && interval%time.Hour != 0 {
		return finished.Add(interval)
	}
	const monday = 4 * 24 * 60 * 60 // 1970-01-05, in local wall-clock seconds
	period := int64(interval / time.Second)
	for next := finished.Truncate(time.Minute).Add(time.Minute); ; {
		_, offset := next.Zone()
		wait := (monday - next.Unix() - int64(offset)) % period
		if wait < 0 {
			wait += period
		}
		slot := next.Add(time.Duration(wait) * time.Second)
		// A clock change before the slot can remove or repeat it. Re-evaluate
		// from the transition with the new offset rather than invent a local time.
		_, end := next.ZoneBounds()
		if end.IsZero() || !end.After(next) || slot.Before(end) {
			return slot
		}
		next = end
	}
}

func (deviMonTask) nextScheduledRun(latest *model.SystemTask, interval time.Duration) (int64, any) {
	if latest.Status == model.SystemTaskStatusFailed && latest.Error == model.SystemTaskLeaseExpiredMessage {
		var payload deviMonTaskPayload
		if latest.DecodePayload(&payload) == nil && payload.RetryOf == "" {
			payload.RetryOf = latest.TaskID
			return latest.UpdatedAt + int64(deviMonInterruptedRetryDelay/time.Second), payload
		}
	}
	return nextDeviMonCollection(time.Unix(latest.UpdatedAt, 0), interval).Unix(), nil
}

func init() { RegisterSystemTaskHandler(deviMonTask{}) }

func (deviMonTask) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	var payload deviMonTaskPayload
	if err := task.DecodePayload(&payload); err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	snapshot, collectionErr := collectDeviMon(ctx, task, payload.AutoReset)
	if collectionErr != nil && !payload.AutoReset {
		failSystemTask(task, runnerID, collectionErr)
		return
	}
	if payload.AutoReset {
		if ctx.Err() != nil {
			logSystemTaskLockError(ctx, task, ctx.Err())
			return
		}
		finishedAt := time.Now().Unix()
		if err := persistScheduledDeviMon(ctx, task, runnerID, snapshot, collectionErr, finishedAt); err != nil {
			logSystemTaskLockError(ctx, task, err)
			return
		}
		if collectionErr != nil {
			logger.LogWarn(ctx, common.LogText("system task %s failed: %v", task.TaskID, collectionErr))
			return
		}
	} else if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, snapshot, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
		return
	}
	if err := model.DeleteDeviMonRefreshesBefore(snapshot.StartedAtUS); err != nil {
		logger.LogWarn(ctx, common.LogText("devin monitor: could not prune old account refreshes: %v", err))
	}
	if err := model.DeleteDeviMonRemovalsBefore(context.WithoutCancel(ctx), snapshot.StartedAtUS); err != nil {
		logger.LogWarn(ctx, common.LogText("devin monitor: could not prune old account removals: %v", err))
	}
	model.BumpSyncTopic(model.SyncTopicKeyRenewals)
}

func persistScheduledDeviMon(ctx context.Context, task *model.SystemTask, runnerID string, snapshot *DeviMonSnapshot, collectionErr error, finishedAt int64) error {
	for attempt := 0; ; attempt++ {
		err := finishScheduledDeviMon(ctx, task, runnerID, snapshot, collectionErr, finishedAt)
		if err == nil || errors.Is(err, model.ErrSystemTaskLockLost) || attempt == 2 {
			return err
		}
		pause := time.NewTimer(time.Duration(attempt+1) * 100 * time.Millisecond)
		select {
		case <-pause.C:
		case <-ctx.Done():
			pause.Stop()
			return ctx.Err()
		}
	}
}

type DeviMonState struct {
	AccountCards    map[string]model.DeviMonAccountCards `json:"account_cards,omitempty"`
	AccountRemarks  map[string]string                    `json:"account_remarks,omitempty"`
	IntervalMinutes int                                  `json:"interval_minutes"`
	CardWarningDays float64                              `json:"card_warning_days"`
	Snapshot        *DeviMonSnapshot                     `json:"snapshot"`
	Collecting      bool                                 `json:"collecting"`
	NextRunAt       int64                                `json:"next_run_at"`
	Configured      bool                                 `json:"configured"`
	LastError       string                               `json:"last_error,omitempty"`
}

// The primary writes task results; every gateway reads them. The scheduler
// and this view use the same clock slots and interruption recovery policy.
func GetDeviMonState() (DeviMonState, error) {
	handler := deviMonTask{}
	settings := operation_setting.GetDeviMonSettings()
	interval := time.Duration(settings.IntervalMinutes) * time.Minute
	state := DeviMonState{
		Configured:      handler.Enabled(),
		IntervalMinutes: settings.IntervalMinutes,
		CardWarningDays: settings.CardWarningDays,
	}
	var err error
	state.AccountRemarks, state.AccountCards, err = model.GetDeviMonAccountNotes(context.Background())
	if err != nil {
		return state, err
	}
	latest, err := model.GetLatestSystemTask(handler.Type())
	if err != nil || latest == nil {
		return state, err
	}
	state.Collecting = latest.Status == model.SystemTaskStatusPending || latest.Status == model.SystemTaskStatusRunning
	if state.Configured && !state.Collecting {
		state.NextRunAt, _ = handler.nextScheduledRun(latest, interval)
	}
	state.LastError = latest.Error
	if latest.Status != model.SystemTaskStatusSucceeded {
		latest, err = model.GetLatestSuccessfulDeviMonTask(latest.ID)
		if err != nil || latest == nil {
			return state, err
		}
	}
	if err := common.UnmarshalJsonStr(latest.Result, &state.Snapshot); err != nil || state.Snapshot == nil {
		return state, err
	}
	owned, err := model.GetDeviMonChatGPTAccounts(context.Background())
	if err != nil {
		return state, err
	}
	applyDeviMonBindings(state.Snapshot, owned)
	if err := applyDeviMonRefreshes(state.Snapshot); err != nil {
		return state, err
	}
	removals, err := model.GetDeviMonRemovals(context.Background())
	if err != nil {
		return state, err
	}
	applyDeviMonRemovals(state.Snapshot, removals, owned)
	policies, err := model.GetDeviMonResetPolicies(context.Background())
	if err != nil {
		return state, err
	}
	now := common.GetTimestamp()
	for i := range state.Snapshot.Accounts {
		account := &state.Snapshot.Accounts[i]
		policy := policies[account.ResetKey]
		account.setQuotaPolicy(policy)
		if account.ResetAt != nil && *account.ResetAt <= now {
			account.ResetOffer = nil
		}
		if policy.HoldExhaustedUsage && account.exhaustedInOldWindow(policy.AttemptedWindowEnd) {
			account.UsedPercent, account.ResetAt = nil, nil
			account.ResetOutcome = deviMonResetUnverified
		}
	}
	return state, nil
}

// Accounts are spaced apart. Within one pair the two independent providers
// can be read concurrently, without running ahead to the next mailbox.
func collectDeviMon(ctx context.Context, task *model.SystemTask, autoUseCard bool) (*DeviMonSnapshot, error) {
	key := DeviMonKey()
	if key == "" {
		return nil, errors.New("CPA_MANAGEMENT_KEY is not configured")
	}
	started := time.Now()
	snapshot := &DeviMonSnapshot{
		StartedAtUS:     started.UnixMicro(),
		IntervalMinutes: operation_setting.GetDeviMonSettings().IntervalMinutes,
		Accounts:        []DeviMonAccount{},
		UnpairedDevin:   []DeviMonDevin{},
		Errors:          []string{},
	}

	codexAccounts, devinByEmail, completePool, err := deviMonInventory(ctx, key)
	if err != nil {
		return nil, err
	}
	// Pair from both complete credential lists, independently of quota probes.
	paired := make(map[string]int, len(codexAccounts))
	for _, file := range codexAccounts {
		paired[deviMonFileDevinEmail(file)]++
	}
	for email, devin := range devinByEmail {
		if paired[email] == 0 {
			snapshot.UnpairedDevin = append(snapshot.UnpairedDevin, devin)
		}
	}
	settle := autoUseCard && task != nil
	if settle {
		snapshot.settlementPoolComplete = completePool
		if completePool && len(snapshot.UnpairedDevin) > 0 {
			seen := make(map[string]bool, len(devinByEmail))
			devinOnly := make([]string, 0, len(snapshot.UnpairedDevin))
			for email, devin := range devinByEmail {
				identity := devin.pauseID()
				if devin.name == "" || devin.authIndex == "" || seen[identity] {
					snapshot.settlementPoolComplete = false
					break
				}
				seen[identity] = true
				if paired[email] == 0 {
					devinOnly = append(devinOnly, identity+email)
				}
			}
			if snapshot.settlementPoolComplete {
				slices.Sort(devinOnly)
				snapshot.settlementDevinOnlyPool = fmt.Sprintf("%x", common.Sha256Raw([]byte(strings.Join(devinOnly, "\x00"))))
			}
		}
		snapshot.settlementAccounts = make([]deviMonSettlementAccount, 0, len(codexAccounts))
	}
	type deviMonCollectedAccount struct {
		file      map[string]any
		devin     DeviMonDevin
		paired    bool
		account   DeviMonAccount
		candidate *deviMonResetCandidate
	}
	collected := make([]deviMonCollectedAccount, 0, len(codexAccounts))
	for i, file := range codexAccounts {
		if i > 0 {
			if err := waitDeviMonAccountGap(ctx); err != nil {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		devinKey := deviMonFileDevinEmail(file)
		devin := devinByEmail[devinKey]
		if paired[devinKey] != 1 {
			devin = DeviMonDevin{}
		}
		account, candidate := collectDeviMonAccount(ctx, key, file, devin)
		collected = append(collected, deviMonCollectedAccount{file: file, devin: devin, paired: paired[devinKey] == 1, account: account, candidate: candidate})
	}
	sort.Slice(snapshot.UnpairedDevin, func(i, j int) bool {
		return snapshot.UnpairedDevin[i].Email < snapshot.UnpairedDevin[j].Email
	})
	for i := range snapshot.UnpairedDevin {
		if len(codexAccounts) > 0 || i > 0 {
			if err := waitDeviMonAccountGap(ctx); err != nil {
				return nil, err
			}
		}
		devin := &snapshot.UnpairedDevin[i]
		devin.Quota = refreshDeviMonDevinQuota(ctx, key, *devin)
	}
	type deviMonRetryTarget struct {
		account  *deviMonCollectedAccount
		unpaired *DeviMonDevin
	}
	var retries []deviMonRetryTarget
	for i := range collected {
		entry := &collected[i]
		if entry.account.Error != "" || (entry.account.DevinQuota != nil && entry.account.DevinQuota.RefreshFailed && entry.devin.name != "" && entry.devin.authIndex != "") {
			retries = append(retries, deviMonRetryTarget{account: entry})
		}
	}
	for i := range snapshot.UnpairedDevin {
		devin := &snapshot.UnpairedDevin[i]
		if devin.Quota != nil && devin.Quota.RefreshFailed && devin.name != "" && devin.authIndex != "" {
			retries = append(retries, deviMonRetryTarget{unpaired: devin})
		}
	}
	// A failed account is retried once after every account finished its first
	// read, so a transient upstream failure does not leave the row incomplete
	// for a whole collection interval.
	for _, target := range retries {
		if err := waitDeviMonAccountGap(ctx); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if target.unpaired != nil {
			target.unpaired.Quota = refreshDeviMonDevinQuota(ctx, key, *target.unpaired)
			continue
		}
		entry := target.account
		if entry.account.Error == "" {
			entry.account.DevinQuota = refreshDeviMonDevinQuota(ctx, key, entry.devin)
			continue
		}
		previousQuota := entry.account.DevinQuota
		if previousQuota != nil && !previousQuota.RefreshFailed {
			entry.account, entry.candidate = readDeviMonCodexAccount(ctx, key, entry.file, entry.devin)
			entry.account.DevinQuota = previousQuota
			continue
		}
		entry.account, entry.candidate = collectDeviMonAccount(ctx, key, entry.file, entry.devin)
	}
	for i := range collected {
		entry := collected[i]
		file, devin, account, candidate := entry.file, entry.devin, entry.account, entry.candidate
		accountKey := account.ResetKey
		var settlement deviMonSettlementAccount
		var devinCredential string
		if settle && devin.name != "" && devin.authIndex != "" {
			devinCredential = devin.pauseID()
		}
		if !entry.paired {
			account.ResetKey = ""
		}
		policy, err := account.observeQuotaPolicy(ctx)
		if err != nil {
			return nil, err
		}
		if candidate != nil && policy.AllowsCardUse(candidate.WindowEnd, account.ObservedAtUS) {
			if settle {
				before := account.settlementObservation(accountKey, devinCredential)
				attempted, err := redeemDeviMonCard(ctx, key, file, &account, candidate, devin, task)
				if attempted && account.ResetOutcome != deviMonResetRejected {
					settlement.BeforeReset = &before
					settlement.CardApplied = account.ResetOutcome == deviMonResetApplied
				}
				if err != nil {
					logger.LogWarn(ctx, common.LogText("devin monitor: could not record reset for %s: %v", account.Email, err))
				}
			} else {
				account.ResetOffer = candidate.offerForPolicy(policy)
			}
		}
		if account.ResetOutcome == "" {
			if err := reconcileDeviMonAvailability(ctx, key, &account, devin, policy, task); err != nil {
				snapshot.Errors = append(snapshot.Errors, account.Email+": "+errDeviMonDevinStatusFailed.Error())
			}
		}
		if settle {
			settlement.Closing = account.settlementObservation(accountKey, devinCredential)
			settlement.CardAttemptAt = policy.AttemptedAt
			snapshot.settlementAccounts = append(snapshot.settlementAccounts, settlement)
		}
		snapshot.Accounts = append(snapshot.Accounts, account)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sortDeviMonAccounts(snapshot.Accounts)

	snapshot.DurationMS = time.Since(started).Milliseconds()
	snapshot.CollectedAt = time.Now().Unix()
	return snapshot, nil
}

func deviMonInventory(ctx context.Context, key string) ([]map[string]any, map[string]DeviMonDevin, bool, error) {
	codexFiles, codexComplete, err := deviMonAuthFiles(ctx, key, deviMonCodexBase)
	if err != nil {
		return nil, nil, false, fmt.Errorf("cpa-pro-2: %w", err)
	}
	devinFiles, devinComplete, err := deviMonAuthFiles(ctx, key, deviMonDevinBase)
	if err != nil {
		return nil, nil, false, fmt.Errorf("cpa-pro-1: %w", err)
	}

	// Accounts stored on the gateway join the CPA inventory and are read
	// through their own channel; a CPA credential with the same email is
	// shadowed so the switch never shows the same mailbox twice.
	owned, err := model.GetDeviMonChatGPTAccounts(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	codexAccounts := deviMonMergeOwnedAccounts(filterDeviMonProvider(codexFiles, "codex"), owned)
	devins := deviMonDevinInventory(devinFiles)
	return codexAccounts, devins, codexComplete && devinComplete && len(devinFiles) == len(devins), nil
}

// deviMonNextGap returns the pause before the next account, in [min, max).
// A non-positive span makes the pause constant instead of panicking.
func deviMonNextGap() time.Duration {
	span := deviMonAccountGapMax - deviMonAccountGapMin
	if span <= 0 {
		return max(deviMonAccountGapMin, 0)
	}
	return deviMonAccountGapMin + time.Duration(rand.Int64N(int64(span)))
}

// sortDeviMonAccounts orders by weekly reset time, earliest first; accounts
// without a reset time come last. Email breaks ties across inventory refreshes.
func sortDeviMonAccounts(accounts []DeviMonAccount) {
	sort.SliceStable(accounts, func(i, j int) bool {
		left, right := accounts[i].ResetAt, accounts[j].ResetAt
		if left != nil && right != nil && *left != *right {
			return *left < *right
		}
		if (left == nil) != (right == nil) {
			return left != nil
		}
		return accounts[i].Email < accounts[j].Email
	})
}

func waitDeviMonAccountGap(ctx context.Context) error {
	if gap := deviMonNextGap(); gap > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(gap):
		}
	}
	return ctx.Err()
}

func collectDeviMonAccount(ctx context.Context, key string, file map[string]any, devin DeviMonDevin) (DeviMonAccount, *deviMonResetCandidate) {
	if devin.Email == "" {
		return readDeviMonCodexAccount(ctx, key, file, devin)
	}
	quota := make(chan *DeviMonDevinQuota, 1)
	go func() { quota <- refreshDeviMonDevinQuota(ctx, key, devin) }()
	account, candidate := readDeviMonCodexAccount(ctx, key, file, devin)
	account.DevinQuota = <-quota
	return account, candidate
}

func readDeviMonCodexAccount(ctx context.Context, key string, file map[string]any, devin DeviMonDevin) (DeviMonAccount, *deviMonResetCandidate) {
	email := strings.TrimSpace(deviMonString(file["email"]))
	accountID, accountKey := deviMonCodexIdentity(file)
	account := DeviMonAccount{
		Email:        email,
		ResetKey:     accountKey,
		ObservedAtUS: time.Now().UnixMicro(),
		Channel:      deviMonFileChannel(file),
	}
	if devin.Email != "" {
		account.DevinEmail = deviMonFileDevinEmail(file)
		account.DevinDisabled = &devin.Disabled
		account.DevinRouting = devin.Routing
		account.DevinRequests = devin.Requests
		account.DevinQuota = devin.Quota
	} else if bound := deviMonFileBoundDevin(file); bound != "" {
		// A bound account whose Devin credential is gone still says which
		// Devin account the row belongs to, so the list can offer to remove it.
		account.DevinEmail = bound
	}
	if account.Channel != model.DeviMonChannelChatGPT && deviMonString(file["auth_index"]) == "" {
		account.Cards = []DeviMonCard{}
		account.Error = "credential has no auth index"
		return account, nil
	}
	candidate := readDeviMonAllowance(ctx, key, file, accountID, &account, false)
	if deviMonBool(file["disabled"]) {
		candidate = nil
	}
	var renewalErr error
	account.RenewAt, account.RenewSource, account.RenewStart, renewalErr = deviMonRenewal(ctx, key, file)
	if renewalErr != nil && account.Error == "" {
		account.Error = "subscription: " + renewalErr.Error()
	}
	// A failed balance read must not discard the quota reading that already
	// succeeded; the row keeps its previous balance and the reason is logged.
	if balance, err := readDeviMonOpenAIBalance(ctx, account.Email, account.RenewAt, account.RenewStart, time.Now()); err != nil {
		logger.LogWarn(ctx, common.LogText("devin monitor: could not read the OpenAI balance for %s: %v", account.Email, err))
	} else {
		account.APIBalance = balance
	}
	return account, candidate
}

// DeviMonFileChannel reports which channel reads this credential entry.
func deviMonFileChannel(file map[string]any) string {
	if deviMonString(file["channel"]) == model.DeviMonChannelChatGPT {
		return model.DeviMonChannelChatGPT
	}
	return model.DeviMonChannelCPA
}

// deviMonMergeOwnedAccounts appends the gateway-stored sign-ins to the CPA
// inventory, dropping a CPA credential whose mailbox is served by the switch.
func deviMonMergeOwnedAccounts(codexAccounts []map[string]any, owned map[string]model.DeviMonChatGPTAccount) []map[string]any {
	if len(owned) == 0 {
		return codexAccounts
	}
	// A binding declares which Devin account a stored session serves, so the
	// CPA credential of that mailbox is shadowed the same way the session's
	// own mailbox is.
	shadowed := make(map[string]bool, len(owned))
	for email, row := range owned {
		if row.Channel != model.DeviMonChannelChatGPT {
			continue
		}
		shadowed[email] = true
		if devin := model.DeviMonChatGPTEmail(row.DevinEmail); devin != "" && devin != email {
			shadowed[devin] = true
		}
	}
	merged := make([]map[string]any, 0, len(codexAccounts)+len(owned))
	for _, file := range codexAccounts {
		email := strings.ToLower(strings.TrimSpace(deviMonString(file["email"])))
		if shadowed[email] {
			continue
		}
		merged = append(merged, file)
	}
	for _, row := range owned {
		if row.Channel != model.DeviMonChannelChatGPT {
			continue
		}
		merged = append(merged, deviMonChatGPTFile(row))
	}
	// A stable order keeps snapshots diffable across runs.
	sort.SliceStable(merged, func(i, j int) bool {
		return deviMonString(merged[i]["email"]) < deviMonString(merged[j]["email"])
	})
	return merged
}

func readDeviMonAllowance(ctx context.Context, key string, file map[string]any, accountID string, account *DeviMonAccount, verifyReset bool) *deviMonResetCandidate {
	account.Cards = []DeviMonCard{}
	var headers map[string]string
	if accountID != "" {
		headers = map[string]string{"ChatGPT-Account-Id": accountID}
	}
	usageCtx := ctx
	if verifyReset {
		var cancel context.CancelFunc
		usageCtx, cancel = context.WithTimeout(ctx, deviMonRequestTimeout/2)
		defer cancel()
	}
	readDeviMonUsage(usageCtx, key, file, headers, account)
	if verifyReset && (!account.verifiedWeekly || account.ResetAt == nil || *account.ResetAt <= 0) {
		account.UsedPercent, account.ResetAt = nil, nil
	}
	cards, err := deviMonCredentialCall(ctx, key, file, deviMonCardsURL, headers)
	if err != nil {
		if account.Error == "" {
			account.Error = "reset cards: " + err.Error()
		}
		return nil
	}
	list, _ := cards["credits"].([]any)
	var earliest time.Time
	var creditID, expiry string
	now := time.Now()
	canReset := !verifyReset && account.verifiedWeekly && account.ResetKey != "" && account.UsedPercent != nil &&
		*account.UsedPercent >= 100 && account.ResetAt != nil && *account.ResetAt > now.Unix()
	for _, entry := range list {
		card, ok := entry.(map[string]any)
		if !ok || deviMonString(card["status"]) != "available" {
			continue
		}
		expiresAt := deviMonString(card["expires_at"])
		account.Cards = append(account.Cards, DeviMonCard{ExpiresAt: expiresAt})
		if !canReset {
			continue
		}
		id := deviMonString(card["id"])
		when, err := time.Parse(time.RFC3339, expiresAt)
		if id != "" && err == nil && when.After(now) &&
			(earliest.IsZero() || when.Before(earliest) || (when.Equal(earliest) && id < creditID)) {
			earliest, creditID, expiry = when, id, expiresAt
		}
	}
	if creditID == "" {
		return nil
	}
	return deviMonResetCandidateFor(*account, accountID, creditID, expiry)
}

func readDeviMonUsage(ctx context.Context, key string, file map[string]any, headers map[string]string, account *DeviMonAccount) {
	account.UsedPercent, account.ResetAt = nil, nil
	account.verifiedWeekly = false
	account.quotaObservedAtUS = 0
	account.Error = ""
	usage, err := deviMonCredentialCall(ctx, key, file, deviMonUsageURL, headers)
	if err != nil {
		account.Error = err.Error()
		return
	}
	accountID, reportedID := headers["ChatGPT-Account-Id"], deviMonString(usage["account_id"])
	if accountID != "" && reportedID != "" && reportedID != accountID {
		account.Error = "Codex usage account mismatch"
		return
	}
	account.verifiedWeekly = applyDeviMonUsage(account, usage)
	account.quotaObservedAtUS = time.Now().UnixMicro()
}

func applyDeviMonUsage(account *DeviMonAccount, usage map[string]any) bool {
	account.PlanType = deviMonString(usage["plan_type"])
	credits, _ := usage["credits"].(map[string]any)
	account.CreditBalance = deviMonString(credits["balance"])
	account.Unlimited = deviMonBool(credits["unlimited"])

	rateLimit, _ := usage["rate_limit"].(map[string]any)
	primary, _ := rateLimit["primary_window"].(map[string]any)
	secondary, _ := rateLimit["secondary_window"].(map[string]any)
	window := primary
	primarySeconds, primaryKnown := deviMonInt(primary["limit_window_seconds"])
	secondarySeconds, _ := deviMonInt(secondary["limit_window_seconds"])
	weekly := primarySeconds == deviMonWeeklySeconds || secondarySeconds == deviMonWeeklySeconds
	if primarySeconds != deviMonWeeklySeconds && secondarySeconds == deviMonWeeklySeconds {
		window = secondary
	} else if primaryKnown && !weekly {
		return false
	}
	if used, ok := deviMonFloat(window["used_percent"]); ok {
		account.UsedPercent = &used
	}
	if resetAt, ok := deviMonInt(window["reset_at"]); ok {
		account.ResetAt = &resetAt
	}
	return weekly
}

// deviMonRenewal prefers the live subscription endpoint because the id_token
// claim is only a snapshot taken at sign-in and never reflects a renewal. The
// start of the current cycle has no live source, so it comes from the same
// id_token claim CPA exposes next to the until date.
func deviMonRenewal(ctx context.Context, key string, file map[string]any) (string, string, string, error) {
	var requestErr error
	idToken, _ := file["id_token"].(map[string]any)
	accountID := deviMonString(idToken["chatgpt_account_id"])
	start := deviMonClaimText(idToken["chatgpt_subscription_active_start"])
	if accountID != "" {
		body, err := deviMonCredentialCall(ctx, key, file,
			deviMonSubscribeURL+"?account_id="+accountID, map[string]string{"Chatgpt-Account-Id": accountID})
		if err == nil {
			if until := deviMonString(body["active_until"]); until != "" {
				return until, "live", start, nil
			}
		}
		requestErr = err
	}
	if snapshot := deviMonString(idToken["chatgpt_subscription_active_until"]); snapshot != "" {
		return snapshot, "id_token", start, nil
	}
	return "", "", start, requestErr
}

func deviMonAuthFiles(ctx context.Context, key string, base string) ([]map[string]any, bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v0/management/auth-files", nil)
	if err != nil {
		return nil, false, err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	payload, err := deviMonDo(request)
	if err != nil {
		return nil, false, err
	}
	files, ok := payload["files"].([]any)
	if !ok {
		return nil, false, errors.New("unexpected credential list")
	}
	_, paginated := payload["page"]
	complete := len(files) > 0 && !paginated && !deviMonBool(payload["has_more"])
	result := make([]map[string]any, 0, len(files))
	for _, entry := range files {
		file, ok := entry.(map[string]any)
		if !ok {
			complete = false
			continue
		}
		if deviMonString(file["provider"]) == "" || deviMonString(file["auth_index"]) == "" {
			complete = false
		}
		result = append(result, file)
	}
	return result, complete, nil
}

// deviMonAPICall asks CPA to run one upstream request with a credential token.
func deviMonAPICall(ctx context.Context, key string, base string, authIndex string, target string, extra map[string]string) (map[string]any, error) {
	return deviMonProxyCall(ctx, key, base, authIndex, http.MethodGet, target, extra, nil)
}

// deviMonCredentialCall routes one read through the channel that owns the
// credential: CPA proxies it, or the gateway calls ChatGPT itself.
func deviMonCredentialCall(ctx context.Context, key string, file map[string]any, target string, extra map[string]string) (map[string]any, error) {
	return deviMonCredentialRequest(ctx, key, file, http.MethodGet, target, extra, nil)
}

// deviMonCredentialRequest is the channel dispatch behind every monitor
// request, including the reset-card consume POST.
func deviMonCredentialRequest(ctx context.Context, key string, file map[string]any, method, target string, extra map[string]string, data []byte) (map[string]any, error) {
	if deviMonFileChannel(file) != model.DeviMonChannelChatGPT {
		return deviMonProxyCall(ctx, key, deviMonCodexBase, deviMonString(file["auth_index"]), method, target, extra, data)
	}
	row, err := model.GetDeviMonChatGPTAccount(ctx, deviMonString(file["email"]))
	if err != nil {
		return nil, err
	}
	client, err := deviMonChatGPTClient(DeviMonProxyURL(row))
	if err != nil {
		return nil, err
	}
	accessToken, err := deviMonSessionAccess(ctx, row)
	if err != nil {
		return nil, err
	}
	header := deviMonChatGPTHeaders(accessToken, row.AccountID)
	for name, value := range extra {
		header[name] = value
	}
	payload, _, err := deviMonChatGPTCall(ctx, client, method, target, data, header)
	return payload, err
}

func deviMonProxyCall(ctx context.Context, key, base, authIndex, method, target string, extra map[string]string, data []byte) (map[string]any, error) {
	header := map[string]string{"Authorization": "Bearer $TOKEN$"}
	for name, value := range extra {
		header[name] = value
	}
	call := map[string]any{"auth_index": authIndex, "method": method, "url": target, "header": header}
	if data != nil {
		header["Content-Type"] = "application/json"
		call["data"] = string(data)
	}
	body, err := common.Marshal(call)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v0/management/api-call", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	payload, err := deviMonDo(request)
	if err != nil {
		return nil, err
	}
	if status, ok := deviMonInt(payload["status_code"]); !ok || status != http.StatusOK {
		return nil, errors.New("upstream returned status " + strconv.FormatInt(deviMonIntOr(payload["status_code"]), 10))
	}
	text := deviMonString(payload["body"])
	var result map[string]any
	if err := common.UnmarshalJsonStr(text, &result); err != nil {
		return nil, errors.New("upstream returned an unreadable body")
	}
	return result, nil
}

func deviMonDo(request *http.Request) (map[string]any, error) {
	client := http.Client{Timeout: deviMonRequestTimeout}
	if shared := GetHttpClient(); shared != nil {
		client = *shared
		client.Timeout = deviMonRequestTimeout
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("request failed")
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			logger.LogWarn(context.Background(), common.LogText("devin monitor: close response body failed: %v", err))
		}
	}()
	description := "HTTP " + strconv.Itoa(response.StatusCode)
	if response.StatusCode != http.StatusOK {
		return nil, errors.New(description)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, deviMonMaxResponseSize))
	if err != nil {
		return nil, errors.New("read response failed")
	}
	var payload map[string]any
	if err := common.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("unreadable response")
	}
	return payload, nil
}

func filterDeviMonProvider(files []map[string]any, provider string) []map[string]any {
	result := make([]map[string]any, 0, len(files))
	for _, file := range files {
		if deviMonString(file["provider"]) == provider {
			result = append(result, file)
		}
	}
	return result
}

func deviMonString(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

// A JWT date claim reaches the gateway as an ISO string or a Unix number, so
// both shapes are handed on as text for the reader to parse.
func deviMonClaimText(value any) string {
	if text := deviMonString(value); text != "" {
		return text
	}
	if seconds, ok := deviMonInt(value); ok {
		return strconv.FormatInt(seconds, 10)
	}
	return ""
}

func deviMonBool(value any) bool {
	flag, _ := value.(bool)
	return flag
}

func deviMonFloat(value any) (float64, bool) {
	number, ok := value.(float64)
	return number, ok
}

func deviMonInt(value any) (int64, bool) {
	number, ok := value.(float64)
	return int64(number), ok
}

func deviMonOptionalInt(value any) *int64 {
	n, ok := deviMonInt(value)
	if !ok {
		return nil
	}
	return &n
}

func deviMonIntOr(value any) int64 {
	number, _ := deviMonInt(value)
	return number
}
