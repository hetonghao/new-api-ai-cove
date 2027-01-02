package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var ErrDeviMonChannelKeyMissing = errors.New("The channel key changed. Reload the list.")

type DeviMonChannelLink struct {
	KeyRef string `json:"key_ref"`
}

func SyncDeviMonKeyRenewals(ctx context.Context) error {
	rows, err := model.GetDeviMonOpenAIAccounts(ctx)
	if err != nil || len(rows) == 0 {
		model.SetKeyRenewals(nil)
		return err
	}
	state, err := GetDeviMonState()
	if err != nil || state.Snapshot == nil {
		model.SetKeyRenewals(nil)
		return err
	}
	renewals := make(map[string]model.KeyRenewal, len(rows))
	freshFor := 2 * time.Duration(state.IntervalMinutes) * time.Minute
	for _, account := range state.Snapshot.Accounts {
		row := rows[model.DeviMonOpenAIEmail(account.Email)]
		if row.ChannelKeyRef == nil || *row.ChannelKeyRef == "" {
			continue
		}
		ref := *row.ChannelKeyRef
		if _, duplicate := renewals[ref]; duplicate {
			renewals[ref] = model.KeyRenewal{}
			continue
		}
		observed := account.ObservedAtUS
		if observed == 0 {
			observed = deviMonSnapshotSince(state.Snapshot)
		}
		renewAt, err := deviMonOpenAITime(account.RenewAt)
		if err != nil || account.Error != "" {
			renewals[ref] = model.KeyRenewal{}
			continue
		}
		renewal := model.KeyRenewal{At: renewAt, FreshUntil: time.UnixMicro(observed).Add(freshFor)}
		if balance := linkedAPIBalance(row, account.APIBalance); balance != nil && balance.CycleEndAt == renewAt.Unix() {
			renewal.LimitUSD = balance.LimitUSD
			renewal.RemainingUSD = balance.RemainingUSD
			renewal.BalanceFreshUntil = time.UnixMilli(balance.ObservedAtMS).Add(freshFor)
		}
		renewals[ref] = renewal
	}
	model.SetKeyRenewals(renewals)
	return nil
}

type DeviMonChannelKey struct {
	ChannelID    int      `json:"channel_id"`
	ChannelName  string   `json:"channel_name"`
	Index        int      `json:"index"`
	Name         string   `json:"name"`
	KeyRef       string   `json:"key_ref"`
	Disabled     bool     `json:"disabled"`
	BoundEmail   string   `json:"bound_email,omitempty"`
	PlanType     string   `json:"plan_type,omitempty"`
	RenewAt      int64    `json:"renew_at,omitempty"`
	RemainingUSD *float64 `json:"remaining_usd,omitempty"`
	LimitUSD     *float64 `json:"limit_usd,omitempty"`
	SpentUSD     *float64 `json:"spent_usd,omitempty"`
	ObservedAtMS int64    `json:"observed_at_ms,omitempty"`
}

func validateDeviMonKeyRef(ctx context.Context, ref string) error {
	prefix, _, ok := strings.Cut(ref, ":")
	id, err := strconv.Atoi(prefix)
	if !ok || err != nil || id <= 0 || len(ref) > 96 {
		return ErrDeviMonChannelKeyMissing
	}
	channels, err := model.DeviMonOpenAIChannels(ctx, id)
	if err != nil {
		return err
	}
	if len(channels) == 1 && channels[0].IsOfficialOpenAI() {
		for _, key := range channels[0].GetKeys() {
			if key != "" && channels[0].KeyRef(key) == ref {
				return nil
			}
		}
	}
	return ErrDeviMonChannelKeyMissing
}

func deviMonBalanceSource(row model.DeviMonOpenAIAccount) string {
	if row.ChannelKeyRef == nil {
		return ""
	}
	return common.GenerateHMAC("devin-balance\x00" + row.Email + "\x00" + *row.ChannelKeyRef + "\x00" + row.AdminKey)
}

func linkedAPIBalance(row model.DeviMonOpenAIAccount, balance *DeviMonAPIBalance) *DeviMonAPIBalance {
	if row.AdminKey == "" || balance == nil || balance.SourceID != deviMonBalanceSource(row) || balance.LimitUSD != row.LimitUSD {
		return nil
	}
	return balance
}

func GetDeviMonChannelKeys(ctx context.Context, channelID int) ([]DeviMonChannelKey, error) {
	channels, err := model.DeviMonOpenAIChannels(ctx, channelID)
	if err != nil {
		return nil, err
	}
	rows, err := model.GetDeviMonOpenAIAccounts(ctx)
	if err != nil {
		return nil, err
	}
	bindings := make(map[string]model.DeviMonOpenAIAccount)
	for _, row := range rows {
		if row.ChannelKeyRef != nil {
			bindings[*row.ChannelKeyRef] = row
		}
	}
	accounts := make(map[string]*DeviMonAccount)
	if len(bindings) > 0 {
		state, err := GetDeviMonState()
		if err != nil && channelID > 0 {
			return nil, err
		}
		if err == nil && state.Snapshot != nil {
			for i := range state.Snapshot.Accounts {
				account := &state.Snapshot.Accounts[i]
				accounts[model.DeviMonOpenAIEmail(account.Email)] = account
			}
		}
	}
	options := []DeviMonChannelKey{}
	for i := range channels {
		channel := &channels[i]
		if !channel.IsOfficialOpenAI() {
			continue
		}
		for index, key := range channel.GetKeys() {
			if key == "" {
				continue
			}
			status, set := channel.ChannelInfo.MultiKeyStatusList[index]
			item := DeviMonChannelKey{ChannelID: channel.Id, ChannelName: channel.Name, KeyRef: channel.KeyRef(key), Index: index,
				Name: channel.KeyPolicy(index).Name, Disabled: set && status != common.ChannelStatusEnabled}
			if row, ok := bindings[item.KeyRef]; ok {
				item.BoundEmail = row.Email
				if account := accounts[row.Email]; account != nil {
					item.PlanType = account.PlanType
					if renewal, err := deviMonOpenAITime(account.RenewAt); err == nil {
						item.RenewAt = renewal.Unix()
					}
					if balance := linkedAPIBalance(row, account.APIBalance); balance != nil {
						item.LimitUSD, item.SpentUSD = &balance.LimitUSD, &balance.SpentUSD
						item.RemainingUSD, item.ObservedAtMS = &balance.RemainingUSD, balance.ObservedAtMS
					}
				}
			}
			options = append(options, item)
		}
	}
	return options, nil
}
