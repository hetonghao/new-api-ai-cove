package service

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/model"
)

var ErrDeviMonDevinStillPresent = errors.New("the Devin account is still in CPA")

// Removing an account is only offered once CPA no longer lists its Devin
// credential, so the operation never touches CPA. It drops what the gateway
// holds for the row and hides it from the collection it was deleted from. A
// temporary removal stays visible until the operator confirms it.
func DeleteDeviMonAccount(ctx context.Context, email, devinEmail string) error {
	email, devinEmail = model.DeviMonChatGPTEmail(email), model.DeviMonChatGPTEmail(devinEmail)
	if devinEmail == "" {
		return ErrDeviMonAccountMissing
	}
	if DeviMonKey() == "" {
		return errors.New("CPA_MANAGEMENT_KEY is not configured")
	}
	devins, err := ListDeviMonDevin(ctx)
	if err != nil {
		return err
	}
	if _, ok := devins[devinEmail]; ok {
		return ErrDeviMonDevinStillPresent
	}
	state, err := GetDeviMonState()
	if err != nil {
		return err
	}
	var since int64
	if state.Snapshot != nil {
		since = deviMonSnapshotSince(state.Snapshot)
	}
	owned, err := model.GetDeviMonChatGPTAccounts(ctx)
	if err != nil {
		return err
	}
	emails := []string{email}
	keys := make([]string, 0, 2)
	for key, row := range owned {
		if key != email && deviMonSessionDevinEmail(row) != devinEmail {
			continue
		}
		emails = append(emails, key)
		if _, resetKey := deviMonCodexIdentity(deviMonChatGPTFile(row)); resetKey != "" {
			keys = append(keys, resetKey)
		}
	}
	if state.Snapshot != nil {
		for _, account := range state.Snapshot.Accounts {
			if model.DeviMonChatGPTEmail(account.Email) != email && model.DeviMonChatGPTEmail(account.DevinEmail) != devinEmail {
				continue
			}
			if account.ResetKey != "" {
				keys = append(keys, account.ResetKey)
			}
		}
	}
	for _, key := range emails {
		if err := model.DeleteDeviMonChatGPTAccount(ctx, key); err != nil {
			return err
		}
		if err := model.DeleteDeviMonOpenAIAccount(ctx, key); err != nil {
			return err
		}
		if err := model.DeleteDeviMonAccountRefresh(ctx, key); err != nil {
			return err
		}
	}
	if err := model.DeleteDeviMonAccountRefresh(ctx, devinEmail); err != nil {
		return err
	}
	if err := model.SetDeviMonAccountRemark(ctx, devinEmail, ""); err != nil {
		return err
	}
	for _, key := range keys {
		if err := model.DeleteDeviMonResetPolicy(ctx, key); err != nil {
			return err
		}
	}
	for _, key := range append(emails, devinEmail) {
		if err := model.SaveDeviMonRemoval(ctx, key, since); err != nil {
			return err
		}
	}
	return nil
}
