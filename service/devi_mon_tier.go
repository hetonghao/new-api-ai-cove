package service

import "strings"

// deviMonTier is one ChatGPT subscription tier as the usage response reports
// it. The response only carries the tier name and a used percentage, so the
// weight is what says how much allowance one percentage point stands for.
type deviMonTier struct {
	Key    string
	Weight float64
}

// The plans the fleet runs on. The weight is the plan's multiplier:
// Pro 100 is 10, Pro 200 is 20 and Pro 500 is 50.
var deviMonTiers = map[string]deviMonTier{
	"prolite": {Key: "prolite", Weight: 10},
	"pro":     {Key: "pro", Weight: 20},
	"promax":  {Key: "promax", Weight: 50},
}

func deviMonPlanTier(planType string) (deviMonTier, bool) {
	tier, ok := deviMonTiers[strings.ToLower(strings.TrimSpace(planType))]
	return tier, ok
}

// deviMonWeeklyWeight weighs one account's weekly points. The points before
// and after an interval are shares of the same allowance only while the
// account stayed on one known tier, so an unknown or changed tier has no
// weight and the account is left out of the interval.
func deviMonWeeklyWeight(prior, closing string) (float64, bool) {
	tier, ok := deviMonPlanTier(closing)
	if !ok {
		return 0, false
	}
	if before, ok := deviMonPlanTier(prior); !ok || before.Key != tier.Key {
		return 0, false
	}
	return tier.Weight, true
}
