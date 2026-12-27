package service

import (
	"context"
	"errors"
	"sort"

	"github.com/QuantumNous/new-api/model"
)

// A stored ChatGPT session can serve a Devin account whose mailbox differs
// from the session's own, which is what a rebound account looks like. The
// binding is gateway configuration rather than a collected reading, so every
// read applies it: a session saved for a rebound account joins its Devin row
// immediately instead of waiting for the next collection.

var ErrDeviMonDevinAlreadyBound = errors.New("another stored ChatGPT session already serves that Devin account")

// deviMonFileBoundDevin is the Devin account a merged credential entry was
// explicitly bound to. Only gateway-stored sessions carry one.
func deviMonFileBoundDevin(file map[string]any) string {
	return model.DeviMonChatGPTEmail(deviMonString(file["devin_email"]))
}

// deviMonFileDevinEmail is the Devin account a credential entry pairs with:
// its binding when it has one, its own mailbox otherwise.
func deviMonFileDevinEmail(file map[string]any) string {
	if bound := deviMonFileBoundDevin(file); bound != "" {
		return bound
	}
	return model.DeviMonChatGPTEmail(deviMonString(file["email"]))
}

func deviMonSessionDevinEmail(row model.DeviMonChatGPTAccount) string {
	if devin := model.DeviMonChatGPTEmail(row.DevinEmail); devin != "" {
		return devin
	}
	return row.Email
}

// deviMonFileMatchesEmail reports whether a credential entry belongs to the row
// the operator addressed: by its own mailbox or by the Devin account it serves.
func deviMonFileMatchesEmail(file map[string]any, email string) bool {
	target := model.DeviMonChatGPTEmail(email)
	return model.DeviMonChatGPTEmail(deviMonString(file["email"])) == target || deviMonFileDevinEmail(file) == target
}

// deviMonDevinFor resolves the Devin account one credential entry pairs with.
func deviMonDevinFor(devins map[string]DeviMonDevin, file map[string]any) DeviMonDevin {
	if file == nil {
		return DeviMonDevin{}
	}
	return devins[deviMonFileDevinEmail(file)]
}

// devinKey is the Devin account this row belongs to, for the Devin-side
// operations that must never address the subscription mailbox.
func (account DeviMonAccount) devinKey() string {
	if account.DevinEmail != "" {
		return account.DevinEmail
	}
	return model.DeviMonChatGPTEmail(account.Email)
}

type deviMonBinding struct {
	session string
	devin   string
	row     model.DeviMonChatGPTAccount
}

// Include new same-mailbox sessions so their first refresh has a row to
// update even when neither provider was in the last collection.
func deviMonBindings(accounts []DeviMonAccount, owned map[string]model.DeviMonChatGPTAccount) []deviMonBinding {
	collected := make(map[string]bool, len(accounts))
	for _, account := range accounts {
		collected[model.DeviMonChatGPTEmail(account.Email)] = true
	}
	bindings := make([]deviMonBinding, 0, len(owned))
	for email, row := range owned {
		devin := deviMonSessionDevinEmail(row)
		if row.Channel != model.DeviMonChannelChatGPT || email == "" || (devin == email && collected[email]) {
			continue
		}
		bindings = append(bindings, deviMonBinding{session: row.Email, devin: devin, row: row})
	}
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].session < bindings[j].session })
	return bindings
}

// checkDeviMonDevinBinding refuses a target another stored session already
// serves. Two credentials claiming one Devin account would leave the account
// paired with neither, which is exactly the orphaned row this binding fixes.
func checkDeviMonDevinBinding(ctx context.Context, sessionEmail, target string) error {
	owned, err := model.GetDeviMonChatGPTAccounts(ctx)
	if err != nil {
		return err
	}
	for email, row := range owned {
		if row.AccessToken != "" && email != sessionEmail && deviMonSessionDevinEmail(row) == target {
			return ErrDeviMonDevinAlreadyBound
		}
	}
	return nil
}

// applyDeviMonBindings re-pairs the last collection with the bindings stored
// right now. It only reads gateway rows, so opening the page never probes an
// upstream account.
func applyDeviMonBindings(snapshot *DeviMonSnapshot, owned map[string]model.DeviMonChatGPTAccount) {
	if snapshot == nil || len(owned) == 0 {
		return
	}
	bindings := deviMonBindings(snapshot.Accounts, owned)
	if len(bindings) == 0 {
		return
	}
	bound := make(map[string]bool, len(bindings))
	for _, binding := range bindings {
		bound[binding.session] = true
	}
	for _, binding := range bindings {
		if index := deviMonAccountIndex(snapshot.Accounts, binding.session); index >= 0 &&
			model.DeviMonChatGPTEmail(snapshot.Accounts[index].DevinEmail) == binding.devin {
			// The collection already ran with this binding in place.
			continue
		}
		devin, paired := takeDeviMonDevin(snapshot, binding.devin, bound)
		index := deviMonAccountIndex(snapshot.Accounts, binding.session)
		account := DeviMonAccount{}
		if index >= 0 {
			account = snapshot.Accounts[index]
		} else {
			account = deviMonAccountFromSession(binding.row)
		}
		// The mailbox the row used to pair with keeps its Devin account; only
		// the subscription side moves to the bound session.
		if account.DevinDisabled != nil {
			snapshot.UnpairedDevin = append(snapshot.UnpairedDevin, deviMonDevinFromAccount(account))
		}
		account.DevinEmail = binding.devin
		account.DevinDisabled, account.DevinRouting, account.DevinRequests, account.DevinQuota = nil, nil, nil, nil
		if paired {
			account.DevinDisabled = &devin.Disabled
			account.DevinRouting = devin.Routing
			account.DevinRequests = devin.Requests
			account.DevinQuota = devin.Quota
		}
		if index >= 0 {
			snapshot.Accounts[index] = account
		} else {
			snapshot.Accounts = append(snapshot.Accounts, account)
		}
	}
	sortDeviMonAccounts(snapshot.Accounts)
	sort.Slice(snapshot.UnpairedDevin, func(i, j int) bool {
		return snapshot.UnpairedDevin[i].Email < snapshot.UnpairedDevin[j].Email
	})
}

func deviMonAccountIndex(accounts []DeviMonAccount, email string) int {
	target := model.DeviMonChatGPTEmail(email)
	for index, account := range accounts {
		if model.DeviMonChatGPTEmail(account.Email) == target {
			return index
		}
	}
	return -1
}

// takeDeviMonDevin removes the collected reading of one Devin account from
// wherever the last collection left it, so the bound row can adopt it.
func takeDeviMonDevin(snapshot *DeviMonSnapshot, email string, bound map[string]bool) (DeviMonDevin, bool) {
	target := model.DeviMonChatGPTEmail(email)
	for index, devin := range snapshot.UnpairedDevin {
		if model.DeviMonChatGPTEmail(devin.Email) == target {
			snapshot.UnpairedDevin = append(snapshot.UnpairedDevin[:index], snapshot.UnpairedDevin[index+1:]...)
			return devin, true
		}
	}
	// The CPA credential of the bound mailbox is shadowed by the binding, the
	// same way a stored session shadows the credential of its own mailbox.
	for index, account := range snapshot.Accounts {
		// A stored session keeps its own row: only the CPA credential of the
		// bound mailbox is shadowed by the binding.
		if model.DeviMonChatGPTEmail(account.Email) != target || bound[target] ||
			account.DevinDisabled == nil || account.Channel == model.DeviMonChannelChatGPT {
			continue
		}
		snapshot.Accounts = append(snapshot.Accounts[:index], snapshot.Accounts[index+1:]...)
		return deviMonDevinFromAccount(account), true
	}
	return DeviMonDevin{}, false
}

func deviMonDevinFromAccount(account DeviMonAccount) DeviMonDevin {
	devin := DeviMonDevin{
		Email:    account.Email,
		Routing:  account.DevinRouting,
		Requests: account.DevinRequests,
		Quota:    account.DevinQuota,
	}
	if account.DevinDisabled != nil {
		devin.Disabled = *account.DevinDisabled
	}
	return devin
}

// deviMonAccountFromSession is the row a stored session shows before any
// collection has read it: identity and channel, without a quota reading.
func deviMonAccountFromSession(row model.DeviMonChatGPTAccount) DeviMonAccount {
	_, resetKey := deviMonCodexIdentity(deviMonChatGPTFile(row))
	return DeviMonAccount{
		Email:      row.Email,
		Channel:    model.DeviMonChannelChatGPT,
		ResetKey:   resetKey,
		HistoryKey: resetKey,
		Cards:      []DeviMonCard{},
	}
}

// applyDeviMonRemovals hides the accounts an operator deleted from the
// collection they were deleted from. A marker written before the account was
// configured again describes a row that no longer exists, so it must not hide
// a row the gateway already serves with a stored session.
func applyDeviMonRemovals(snapshot *DeviMonSnapshot, removals map[string]model.DeviMonRemoval, owned map[string]model.DeviMonChatGPTAccount) {
	if snapshot == nil || len(removals) == 0 {
		return
	}
	since := deviMonSnapshotSince(snapshot)
	served := make(map[string]bool, len(owned)*2)
	for _, row := range owned {
		if row.AccessToken == "" {
			continue
		}
		served[model.DeviMonRemovalEmail(row.Email)] = true
		served[model.DeviMonRemovalEmail(deviMonSessionDevinEmail(row))] = true
	}
	hidden := func(email string) bool {
		key := model.DeviMonRemovalEmail(email)
		marker, ok := removals[key]
		return ok && marker.SnapshotStartedAtUS >= since && !served[key]
	}
	accounts := make([]DeviMonAccount, 0, len(snapshot.Accounts))
	for _, account := range snapshot.Accounts {
		if hidden(account.Email) || (account.DevinEmail != "" && hidden(account.DevinEmail)) {
			continue
		}
		accounts = append(accounts, account)
	}
	unpaired := make([]DeviMonDevin, 0, len(snapshot.UnpairedDevin))
	for _, devin := range snapshot.UnpairedDevin {
		if hidden(devin.Email) {
			continue
		}
		unpaired = append(unpaired, devin)
	}
	snapshot.Accounts, snapshot.UnpairedDevin = accounts, unpaired
}
