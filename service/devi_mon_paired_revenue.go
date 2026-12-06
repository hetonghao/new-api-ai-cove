package service

import (
	"context"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/cpareceipt"
	"github.com/QuantumNous/new-api/model"
)

const deviMonIncompleteAttribution = model.DeviMonIncompleteAttribution

type deviMonSettlementCredential struct {
	Digest     string `json:"digest"`
	AccountKey string `json:"account_key,omitempty"`
}

func pairedDeviMonRevenue(ctx context.Context, row, previous *model.DeviMonSettlement, oldReads, newReads []deviMonSettlementObservation) (*float64, string) {
	if row.ReceiptScope == "" || row.ReceiptScope != previous.ReceiptScope || row.RevenueUSD == nil || row.QuotaPerUSD == nil || *row.QuotaPerUSD <= 0 ||
		!row.PoolMatched || !previous.PoolMatched {
		return nil, deviMonIncompleteAttribution
	}
	var priorCredentials, nextCredentials []deviMonSettlementCredential
	if common.Unmarshal(previous.CredentialSnapshot, &priorCredentials) != nil || common.Unmarshal(row.CredentialSnapshot, &nextCredentials) != nil {
		return nil, deviMonIncompleteAttribution
	}
	priorPool, nextPool := deviMonCredentialIndex(priorCredentials), deviMonCredentialIndex(nextCredentials)
	if len(priorPool) == 0 || len(priorPool) != len(nextPool) {
		return nil, deviMonIncompleteAttribution
	}
	for digest, account := range priorPool {
		if next, ok := nextPool[digest]; !ok || next != account {
			return nil, deviMonIncompleteAttribution
		}
	}
	type observationWindow struct{ start, end int64 }
	readings := make(map[string]int64, len(oldReads))
	for _, reading := range oldReads {
		if reading.Key == "" || reading.ObservedAtUS <= 0 || readings[reading.Key] != 0 {
			return nil, deviMonIncompleteAttribution
		}
		readings[reading.Key] = reading.ObservedAtUS
	}
	windows := make(map[string]observationWindow, len(newReads))
	outerStart, outerEnd := *row.StartAt, row.EndAt
	for _, reading := range newReads {
		start := readings[reading.Key]
		if start <= 0 || reading.ObservedAtUS <= start || windows[reading.Key].end != 0 {
			return nil, deviMonIncompleteAttribution
		}
		windows[reading.Key] = observationWindow{start, reading.ObservedAtUS}
		outerStart = min(outerStart, start/1e6)
		outerEnd = max(outerEnd, (reading.ObservedAtUS+999999)/1e6)
	}
	if len(windows) != len(readings) || outerEnd-outerStart > int64(model.DeviMonMaxRevenueWindow/time.Second) {
		return nil, deviMonUnverifiedRevenue
	}
	if delay := time.Until(time.Unix(outerEnd, 0)); delay > 0 {
		if delay > time.Second {
			return nil, deviMonUnverifiedRevenue
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, deviMonUnverifiedRevenue
		}
	}
	var quota int64
	issue := deviMonIncompleteAttribution
	logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	covered, err := model.ScanDeviMonBilledEntries(logCtx, outerStart, outerEnd, func(entry model.DeviMonBilledEntry) bool {
		if entry.Type != model.LogTypeConsume {
			return entry.Quota == 0
		}
		var other struct {
			Admin struct {
				Digest                string `json:"cpa_devin_credential_digest"`
				SettlementUnconfirmed bool   `json:"cpa_devin_settlement_unconfirmed"`
			} `json:"admin_info"`
		}
		if entry.Other != "" && common.UnmarshalJsonStr(entry.Other, &other) != nil {
			return false
		}
		if other.Admin.SettlementUnconfirmed || entry.Quota < 0 {
			return false
		}
		if entry.Quota == 0 {
			return true
		}
		account, known := nextPool[other.Admin.Digest]
		if !known {
			return false
		}
		if account == "" {
			return true
		}
		window, known := windows[account]
		if !known {
			return false
		}
		start, end := entry.CreatedAt*1e6, (entry.CreatedAt+1)*1e6
		if end <= window.start || start >= window.end {
			return true
		}
		if start < window.start || end > window.end {
			issue = deviMonUnverifiedRevenue
			return false
		}
		if quota > math.MaxInt64-entry.Quota {
			return false
		}
		quota += entry.Quota
		return true
	})
	if err != nil || !covered {
		return nil, issue
	}
	usd := float64(quota) / *row.QuotaPerUSD
	if math.IsInf(usd, 0) || math.IsNaN(usd) {
		return nil, deviMonIncompleteAttribution
	}
	return &usd, ""
}

func deviMonCredentialIndex(credentials []deviMonSettlementCredential) map[string]string {
	pool := make(map[string]string, len(credentials))
	accounts := make(map[string]bool, len(credentials))
	for _, credential := range credentials {
		if !cpareceipt.ValidDigest(credential.Digest) || accounts[credential.AccountKey] {
			return nil
		}
		if _, duplicate := pool[credential.Digest]; duplicate {
			return nil
		}
		pool[credential.Digest] = credential.AccountKey
		if credential.AccountKey != "" {
			accounts[credential.AccountKey] = true
		}
	}
	return pool
}
