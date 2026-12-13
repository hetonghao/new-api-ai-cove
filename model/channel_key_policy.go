package model

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

type KeyRenewal struct {
	At                time.Time
	FreshUntil        time.Time
	LimitUSD          float64
	RemainingUSD      float64
	BalanceFreshUntil time.Time
}

type KeyRenewalSchedule struct {
	byRef map[string]KeyRenewal
}

var keyRenewals atomic.Pointer[KeyRenewalSchedule]

func SetKeyRenewals(renewals map[string]KeyRenewal) {
	keyRenewals.Store(&KeyRenewalSchedule{byRef: renewals})
}

func (channel *Channel) IsOfficialOpenAI() bool {
	if channel.Type != constant.ChannelTypeOpenAI {
		return false
	}
	base := strings.TrimRight(strings.TrimSpace(channel.GetBaseURL()), "/")
	return base == "" || base == "https://api.openai.com" || base == "https://api.openai.com/v1"
}

func (channel *Channel) KeyRenewalSchedule() *KeyRenewalSchedule {
	if !channel.ChannelInfo.AutoKeyWeight || channel.ChannelInfo.MultiKeyMode != constant.MultiKeyModeWeighted || !channel.IsOfficialOpenAI() {
		return nil
	}
	return keyRenewals.Load()
}

func (r KeyRenewal) valid(now time.Time) bool {
	return r.At.After(now) && !now.After(r.FreshUntil)
}

func (r KeyRenewal) hasBalance(now time.Time) bool {
	return r.LimitUSD > 0 && !now.After(r.BalanceFreshUntil)
}

func (r KeyRenewal) exhausted(now time.Time) bool {
	return r.RemainingUSD <= 0 && r.valid(now) && r.hasBalance(now)
}

type KeyWeight struct {
	Multiplier int
	Exhausted  bool
}

func (channel *Channel) KeyWeights(keys []string, now time.Time) map[int]KeyWeight {
	schedule := channel.KeyRenewalSchedule()
	if schedule == nil || len(schedule.byRef) == 0 {
		return nil
	}
	type group struct {
		priority int
		limit    float64
	}
	const cycle = 30 * 24 * time.Hour
	leastRemaining := make(map[group]float64)
	type candidate struct {
		group        group
		remainingUSD float64
		decision     codingPlanDecision
	}
	comparable := make(map[int]candidate)
	weights := make(map[int]KeyWeight)
	for i, key := range keys {
		if status, set := channel.ChannelInfo.MultiKeyStatusList[i]; set && status != common.ChannelStatusEnabled {
			continue
		}
		r := schedule.byRef[channel.KeyRef(key)]
		if !r.valid(now) {
			continue
		}
		if r.exhausted(now) {
			weights[i] = KeyWeight{Exhausted: true}
			continue
		}
		remaining := r.At.Sub(now)
		half := dynamicHalfWeights(1, cycle, remaining)
		weights[i] = KeyWeight{Multiplier: max(1, half/2)}
		if remaining > cycle/5 || !r.hasBalance(now) {
			continue
		}
		g := group{channel.KeyPolicy(i).Priority, r.LimitUSD}
		if low, ok := leastRemaining[g]; !ok || r.RemainingUSD < low {
			leastRemaining[g] = r.RemainingUSD
		}
		if half%2 != 0 {
			comparable[i] = candidate{g, r.RemainingUSD, codingPlanDecision{halfWeights: half}}
		}
	}
	for i, c := range comparable {
		gap := (c.remainingUSD - leastRemaining[c.group]) * 100 / c.group.limit
		weights[i] = KeyWeight{Multiplier: c.decision.rounded(gap).halfWeights / 2}
	}
	return weights
}

func (channel *Channel) KeyBalancesExhausted() bool {
	schedule := channel.KeyRenewalSchedule()
	if !channel.ChannelInfo.IsMultiKey || schedule == nil || len(schedule.byRef) == 0 {
		return false
	}
	lock := GetChannelPollingLock(channel.Id)
	lock.Lock()
	defer lock.Unlock()
	now := time.Now()
	exhausted := false
	for i, key := range channel.GetKeys() {
		if status, set := channel.ChannelInfo.MultiKeyStatusList[i]; set && status != common.ChannelStatusEnabled {
			continue
		}
		r := schedule.byRef[channel.KeyRef(key)]
		if !r.exhausted(now) {
			return false
		}
		exhausted = true
	}
	return exhausted
}

type ChannelKeyPolicy struct {
	Name            string `json:"name"`
	Priority        int    `json:"priority"`
	Weight          int    `json:"weight"`
	SkipAutoDisable bool   `json:"skip_auto_disable"`
}

func (channel *Channel) KeyPolicy(index int) ChannelKeyPolicy {
	p := channel.ChannelInfo.KeyPolicies[index]
	if p.Weight <= 0 {
		p.Weight = 1
	}
	return p
}

func (channel *Channel) canAutoDisableKey(key string) bool {
	if !channel.ChannelInfo.IsMultiKey || key == "" {
		return true
	}
	i := slices.Index(channel.GetKeys(), key)
	status, set := channel.ChannelInfo.MultiKeyStatusList[i]
	return i >= 0 && !channel.KeyPolicy(i).SkipAutoDisable && (!set || status == common.ChannelStatusEnabled)
}

func remapKeyValues[T any](values map[int]T, original []int) map[int]T {
	if len(values) == 0 {
		return nil
	}
	next := make(map[int]T)
	for i, old := range original {
		if value, exists := values[old]; exists {
			next[i] = value
		}
	}
	return next
}

func (channel *Channel) ReplaceKeys(next string) {
	previous := channel.GetKeys()
	channel.Key, channel.Keys = next, nil
	info := &channel.ChannelInfo
	if !info.IsMultiKey {
		return
	}
	indices := make(map[string][]int, len(previous))
	for i, key := range previous {
		indices[key] = append(indices[key], i)
	}
	keys := channel.GetKeys()
	original := make([]int, len(keys))
	for i, key := range keys {
		original[i] = -1
		if matches := indices[key]; len(matches) > 0 {
			original[i], indices[key] = matches[0], matches[1:]
		}
	}
	info.MultiKeySize = len(keys)
	info.KeyPolicies = remapKeyValues(info.KeyPolicies, original)
	info.MultiKeyStatusList = remapKeyValues(info.MultiKeyStatusList, original)
	info.MultiKeyDisabledReason = remapKeyValues(info.MultiKeyDisabledReason, original)
	info.MultiKeyDisabledTime = remapKeyValues(info.MultiKeyDisabledTime, original)
}

// A reference identifies a credential even when a list is reordered. It grants no access to the key.
func (channel *Channel) KeyRef(key string) string {
	id := strconv.Itoa(channel.Id)
	return id + ":" + common.GenerateHMAC("channel-key\x00"+id+"\x00"+key)
}

// Weighted rendezvous gives a sticky first choice for a session. On a retry,
// sample uniformly from the highest remaining tier, independent of weight.
func (channel *Channel) selectPriorityKey(keys []string, candidates []int, seed string, first bool) int {
	best, priority, bestScore := -1, math.MinInt, math.Inf(1)
	weights := channel.KeyWeights(keys, time.Now())
	for _, index := range candidates {
		policy := channel.KeyPolicy(index)
		if policy.Priority < priority || weights[index].Exhausted {
			continue
		}
		u := rand.Float64()
		if first && seed != "" {
			digest := sha256.Sum256([]byte(seed + "\x00" + strconv.Itoa(channel.Id) + "\x00" + keys[index]))
			u = float64(binary.BigEndian.Uint64(digest[:8])>>11) / (1 << 53)
		}
		score := -math.Log1p(-u)
		if first {
			score /= float64(policy.Weight) * float64(max(1, weights[index].Multiplier))
		}
		if policy.Priority > priority || score < bestScore {
			best, priority, bestScore = index, policy.Priority, score
		}
	}
	return best
}

func (channel *Channel) SelectUntriedKey(seed string, failed map[[32]byte]struct{}) (string, int, bool) {
	lock := GetChannelPollingLock(channel.Id)
	lock.Lock()
	defer lock.Unlock()
	keys := channel.GetKeys()
	available := make([]int, 0, len(keys))
	for i, key := range keys {
		if status, ok := channel.ChannelInfo.MultiKeyStatusList[i]; ok && status != common.ChannelStatusEnabled {
			continue
		}
		if _, used := failed[sha256.Sum256([]byte(key))]; !used {
			available = append(available, i)
		}
	}
	i := channel.selectPriorityKey(keys, available, seed, len(failed) == 0)
	if i < 0 {
		return "", 0, false
	}
	return keys[i], i, true
}
