package operation_setting

import (
	"math"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
)

// DeviMonOptionKey stores the Devin monitor configuration as one JSON option.
const DeviMonOptionKey = "DeviMonSettings"

// DeviMonSettings holds the collection interval and the warning threshold shared by all accounts.
type DeviMonSettings struct {
	IntervalMinutes int     `json:"interval_minutes"`
	CardWarningDays float64 `json:"card_warning_days"`
}

var deviMonDefaults = DeviMonSettings{IntervalMinutes: 180, CardWarningDays: 3.5}
var deviMonSettings atomic.Pointer[DeviMonSettings]

func GetDeviMonSettings() DeviMonSettings {
	if settings := deviMonSettings.Load(); settings != nil {
		return *settings
	}
	return deviMonDefaults
}

func (settings DeviMonSettings) Validate() error {
	if settings.IntervalMinutes < 15 || settings.IntervalMinutes > 10080 {
		return common.NewMessage("Monitor interval must be between 15 and 10080 minutes")
	}
	if settings.CardWarningDays < 0 || math.IsNaN(settings.CardWarningDays) || math.IsInf(settings.CardWarningDays, 0) {
		return common.NewMessage("Enter a valid number of days, 0 or greater.")
	}
	return nil
}

func ParseDeviMonSettings(value string) (DeviMonSettings, error) {
	return deviMonDefaults.ParseUpdate(value)
}

func (current DeviMonSettings) ParseUpdate(value string) (DeviMonSettings, error) {
	fields := struct {
		IntervalMinutes *int    `json:"interval_minutes"`
		CardWarningDays float64 `json:"card_warning_days"`
	}{CardWarningDays: current.CardWarningDays}
	if err := common.UnmarshalJsonStr(value, &fields); err != nil || fields.IntervalMinutes == nil {
		return DeviMonSettings{}, common.NewMessage("Invalid monitor configuration")
	}
	settings := DeviMonSettings{IntervalMinutes: *fields.IntervalMinutes, CardWarningDays: fields.CardWarningDays}
	return settings, settings.Validate()
}

func SetDeviMonSettings(settings DeviMonSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	deviMonSettings.Store(&settings)
	return nil
}
