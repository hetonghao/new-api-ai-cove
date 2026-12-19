package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var ErrDeviMonAccountMissing = errors.New("account no longer in the monitor inventory")
var ErrDeviMonAmbiguousAccount = errors.New("Multiple ChatGPT accounts match this email")

type deviMonReading struct {
	Account  *DeviMonAccount `json:"account,omitempty"`
	Unpaired *DeviMonDevin   `json:"unpaired,omitempty"`
	// Devin is a cpa-pro-1 credential flip. It carries no quota, so applying it
	// never replaces the collection's reading of the Codex side.
	Devin *DeviMonDevin `json:"devin,omitempty"`
}

// Only inventory discovery is shared with the full job. Never wait for other
// accounts or allow the client to supply an upstream URL or credential index.
func RefreshDeviMonAccount(ctx context.Context, email string) error {
	key := DeviMonKey()
	if key == "" {
		return errors.New("CPA_MANAGEMENT_KEY is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, deviMonRequestTimeout)
	defer cancel()
	started := time.Now().UnixMicro()
	email = strings.ToLower(strings.TrimSpace(email))
	files, devins, _, err := deviMonInventory(ctx, key)
	if err != nil {
		return err
	}
	reading := deviMonReading{}
	for _, file := range files {
		if !deviMonFileMatchesEmail(file, email) {
			continue
		}
		if uniqueDeviMonCodexAccount(files, email) == nil {
			return ErrDeviMonAmbiguousAccount
		}
		devin := deviMonDevinFor(devins, file)
		account, candidate := collectDeviMonAccount(ctx, key, file, devin)
		policy, err := account.observeQuotaPolicy(ctx)
		if err != nil {
			return err
		}
		if account.Error != "" {
			// CPA has already stored its independent observation. Keep the last
			// successful ChatGPT reading instead of saving this incomplete one.
			if account.DevinQuota != nil && !account.DevinQuota.RefreshFailed {
				return ErrDeviMonChatGPTQuota
			}
			return errors.New(account.Error)
		}
		if account.ResetKey != "" {
			if candidate != nil && policy.AllowsCardUse(candidate.WindowEnd, account.ObservedAtUS) {
				account.ResetOffer = candidate.offerForPolicy(policy)
			}
			if err := reconcileDeviMonAvailability(ctx, key, &account, devin, policy, nil); err != nil {
				return err
			}
		}
		started = account.ObservedAtUS
		reading.Account = &account
		// The reading belongs to the subscription side, which is what the row
		// is keyed by even when the operator addressed the Devin account.
		email = model.DeviMonChatGPTEmail(deviMonString(file["email"]))
		break
	}
	if reading.Account == nil {
		devin, ok := devins[email]
		if !ok {
			return ErrDeviMonAccountMissing
		}
		devin.Quota = refreshDeviMonDevinQuota(ctx, key, devin)
		reading.Unpaired = &devin
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := saveDeviMonReading(ctx, email, started, reading); err != nil {
		return err
	}
	if reading.Unpaired != nil && reading.Unpaired.Quota.RefreshFailed {
		return ErrDeviMonDevinQuota
	}
	return nil
}

func saveDeviMonReading(ctx context.Context, email string, started int64, reading deviMonReading) error {
	row, err := encodeDeviMonReading(email, started, reading)
	if err != nil {
		return err
	}
	if err := model.SaveDeviMonAccountRefresh(ctx, row); err != nil {
		return err
	}
	if reading.Account != nil {
		model.BumpSyncTopic(model.SyncTopicKeyRenewals)
	}
	return nil
}

// saveDeviMonDevinFlip preserves any newer Account or Unpaired reading stored
// under the same mailbox so flipping a Devin credential never drops its quota.
func saveDeviMonDevinFlip(ctx context.Context, email string, started int64, devin DeviMonDevin) error {
	reading := deviMonReading{Devin: &devin}
	existing, err := model.GetDeviMonAccountRefresh(ctx, email)
	if err != nil {
		return err
	}
	if existing != nil && existing.StartedAtUS < started {
		var prior deviMonReading
		if err := common.UnmarshalJsonStr(existing.Data, &prior); err != nil {
			return err
		}
		reading.Account = prior.Account
		reading.Unpaired = prior.Unpaired
	}
	row, err := encodeDeviMonReading(email, started, reading)
	if err != nil {
		return err
	}
	return model.SaveDeviMonAccountRefresh(ctx, row)
}

func deviMonReadingAccountAt(saved *model.DeviMonAccountRefresh, reading *deviMonReading) int64 {
	if reading.Account != nil && reading.Account.ObservedAtUS != 0 {
		return reading.Account.ObservedAtUS
	}
	return saved.StartedAtUS
}

func encodeDeviMonReading(email string, started int64, reading deviMonReading) (*model.DeviMonAccountRefresh, error) {
	raw, err := common.Marshal(reading)
	if err != nil {
		return nil, err
	}
	return &model.DeviMonAccountRefresh{Email: strings.ToLower(strings.TrimSpace(email)), StartedAtUS: started, Data: string(raw)}, nil
}

// Only update members of the last complete inventory. A removed credential
// must not reappear just because it has an old manual reading on another node.
// deviMonSnapshotSince is the moment the displayed collection started, which
// every reading applied on top of it has to be newer than.
func deviMonSnapshotSince(snapshot *DeviMonSnapshot) int64 {
	if snapshot.StartedAtUS != 0 {
		return snapshot.StartedAtUS
	}
	return snapshot.CollectedAt * 1_000_000
}

func applyDeviMonRefreshes(snapshot *DeviMonSnapshot) error {
	since := deviMonSnapshotSince(snapshot)
	rows, err := model.GetDeviMonRefreshesSince(since)
	if err != nil || len(rows) == 0 {
		return err
	}
	byEmail := make(map[string]model.DeviMonAccountRefresh, len(rows))
	for _, row := range rows {
		byEmail[row.Email] = row
	}
	// A quota reading only wins against the account it re-read. A Devin-only
	// flip says nothing about quota, so it only has to be newer than the
	// inventory the collection read at its start; comparing it against the
	// account's own read time would silently drop a flip that landed mid-run.
	load := func(email string) (*model.DeviMonAccountRefresh, *deviMonReading, error) {
		saved, ok := byEmail[strings.ToLower(email)]
		if !ok {
			return nil, nil, nil
		}
		var reading deviMonReading
		if err := common.UnmarshalJsonStr(saved.Data, &reading); err != nil {
			return nil, nil, err
		}
		return &saved, &reading, nil
	}
	accounts := make([]DeviMonAccount, 0, len(snapshot.Accounts))
	unpaired := make([]DeviMonDevin, 0, len(snapshot.UnpairedDevin))
	for _, acc := range snapshot.Accounts {
		saved, reading, err := load(acc.Email)
		if err != nil {
			return err
		}
		row := acc
		if saved != nil {
			switch {
			case reading.Account == nil && reading.Unpaired == nil && reading.Devin == nil:
				return errors.New("empty Devin monitor account reading")
			case reading.Unpaired != nil && reading.Account == nil && saved.StartedAtUS >= since:
				next := *reading.Unpaired
				if reading.Devin != nil {
					next.Disabled = reading.Devin.Disabled
					next.Routing = reading.Devin.Routing
				}
				unpaired = append(unpaired, next)
				continue
			case reading.Account != nil && deviMonReadingAccountAt(saved, reading) >= acc.ObservedAtUS:
				row = *reading.Account
			}
			if reading.Devin != nil && saved.StartedAtUS >= since {
				row.DevinDisabled = &reading.Devin.Disabled
				row.DevinRouting = reading.Devin.Routing
			}
		}
		if err := applyDeviMonDevinReading(&row, load, since); err != nil {
			return err
		}
		accounts = append(accounts, row)
	}
	for _, devin := range snapshot.UnpairedDevin {
		saved, reading, err := load(devin.Email)
		if err != nil {
			return err
		}
		switch {
		case saved == nil || saved.StartedAtUS < since:
			unpaired = append(unpaired, devin)
		case reading.Account == nil && reading.Unpaired == nil && reading.Devin == nil:
			return errors.New("empty Devin monitor account reading")
		case reading.Account != nil:
			row := *reading.Account
			if reading.Devin != nil {
				row.DevinDisabled = &reading.Devin.Disabled
				row.DevinRouting = reading.Devin.Routing
			}
			accounts = append(accounts, row)
		case reading.Unpaired != nil:
			next := *reading.Unpaired
			if reading.Devin != nil {
				next.Disabled = reading.Devin.Disabled
				next.Routing = reading.Devin.Routing
			}
			unpaired = append(unpaired, next)
		case reading.Devin != nil:
			devin.Disabled = reading.Devin.Disabled
			devin.Routing = reading.Devin.Routing
			unpaired = append(unpaired, devin)
		}
	}
	snapshot.Accounts, snapshot.UnpairedDevin = accounts, unpaired
	return nil
}

// applyDeviMonDevinReading overlays a Devin-side reading onto a row whose
// Devin account is not its subscription mailbox. A bound row keeps its
// subscription reading under the session email, so the Devin flip or quota
// reading stored under the Devin account would otherwise be dropped.
func applyDeviMonDevinReading(row *DeviMonAccount, load func(string) (*model.DeviMonAccountRefresh, *deviMonReading, error), since int64) error {
	if row.DevinEmail == "" || model.DeviMonChatGPTEmail(row.DevinEmail) == model.DeviMonChatGPTEmail(row.Email) {
		return nil
	}
	saved, reading, err := load(row.DevinEmail)
	if err != nil || saved == nil || saved.StartedAtUS < since {
		return err
	}
	if reading.Unpaired != nil {
		row.DevinDisabled = &reading.Unpaired.Disabled
		row.DevinRouting = reading.Unpaired.Routing
		row.DevinRequests = reading.Unpaired.Requests
		row.DevinQuota = reading.Unpaired.Quota
	}
	if reading.Devin != nil {
		row.DevinDisabled = &reading.Devin.Disabled
		row.DevinRouting = reading.Devin.Routing
	}
	return nil
}
