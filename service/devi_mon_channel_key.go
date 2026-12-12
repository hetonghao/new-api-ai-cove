package service

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var ErrDeviMonChannelKeyMissing = errors.New("The channel key changed. Reload the list.")

type DeviMonChannelLink struct {
	KeyRef        string `json:"key_ref"`
	UseChannelKey bool   `json:"use_channel_key"`
}

type DeviMonChannelKey struct {
	ChannelID    int      `json:"channel_id"`
	ChannelName  string   `json:"channel_name"`
	Index        int      `json:"index"`
	Name         string   `json:"name"`
	KeyRef       string   `json:"key_ref"`
	Disabled     bool     `json:"disabled"`
	BoundEmail   string   `json:"bound_email,omitempty"`
	RemainingUSD *float64 `json:"remaining_usd,omitempty"`
	ObservedAtMS int64    `json:"observed_at_ms,omitempty"`
}

func isOfficialOpenAIChannel(channel *model.Channel) bool {
	base := strings.TrimRight(strings.TrimSpace(channel.GetBaseURL()), "/")
	return base == "" || base == "https://api.openai.com" || base == "https://api.openai.com/v1"
}

func resolveDeviMonKey(ctx context.Context, ref string) (string, error) {
	prefix, _, ok := strings.Cut(ref, ":")
	id, err := strconv.Atoi(prefix)
	if !ok || err != nil || id <= 0 || len(ref) > 96 {
		return "", ErrDeviMonChannelKeyMissing
	}
	channels, err := model.DeviMonOpenAIChannels(ctx, id)
	if err != nil {
		return "", err
	}
	if len(channels) == 1 && isOfficialOpenAIChannel(&channels[0]) {
		for _, key := range channels[0].GetKeys() {
			if key != "" && channels[0].KeyRef(key) == ref {
				return key, nil
			}
		}
	}
	return "", ErrDeviMonChannelKeyMissing
}

func deviMonBalanceSource(row model.DeviMonOpenAIAccount) string {
	if row.ChannelKeyRef == nil {
		return ""
	}
	return common.GenerateHMAC("devin-balance\x00" + row.Email + "\x00" + *row.ChannelKeyRef + "\x00" + row.AdminKey)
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
	balances := make(map[string]*DeviMonAPIBalance)
	if len(bindings) > 0 {
		state, err := GetDeviMonState()
		if err != nil && channelID > 0 {
			return nil, err
		}
		if err == nil && state.Snapshot != nil {
			for _, account := range state.Snapshot.Accounts {
				balances[model.DeviMonOpenAIEmail(account.Email)] = account.APIBalance
			}
		}
	}
	options := []DeviMonChannelKey{}
	for i := range channels {
		channel := &channels[i]
		if !isOfficialOpenAIChannel(channel) {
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
				balance := balances[row.Email]
				if balance != nil && balance.SourceID == deviMonBalanceSource(row) && balance.LimitUSD == row.LimitUSD {
					item.RemainingUSD, item.ObservedAtMS = &balance.RemainingUSD, balance.ObservedAtMS
				}
			}
			options = append(options, item)
		}
	}
	return options, nil
}
