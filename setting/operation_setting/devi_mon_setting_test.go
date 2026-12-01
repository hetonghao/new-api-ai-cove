package operation_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestParseDeviMonSettingsWarningDays(t *testing.T) {
	for _, tc := range []struct {
		name, stored, want string
	}{
		{"legacy interval", `{"interval_minutes":60}`, `{"interval_minutes":60,"card_warning_days":3.5}`},
		{"fractional threshold", `{"interval_minutes":60,"card_warning_days":2.25}`, `{"interval_minutes":60,"card_warning_days":2.25}`},
		{"disabled warning", `{"interval_minutes":60,"card_warning_days":0}`, `{"interval_minutes":60,"card_warning_days":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings, err := ParseDeviMonSettings(tc.stored)
			require.NoError(t, err)
			encoded, err := common.Marshal(settings)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(encoded))
		})
	}
}

func TestParseDeviMonSettingsRejectsNegativeWarningDays(t *testing.T) {
	_, err := ParseDeviMonSettings(`{"interval_minutes":60,"card_warning_days":-0.5}`)
	require.Error(t, err)
}

func TestDeviMonSettingsIntervalOnlyUpdateKeepsWarningDays(t *testing.T) {
	current := DeviMonSettings{IntervalMinutes: 60, CardWarningDays: 2.25}
	saved, err := current.ParseUpdate(`{"interval_minutes":30}`)
	require.NoError(t, err)
	require.Equal(t, DeviMonSettings{IntervalMinutes: 30, CardWarningDays: 2.25}, saved)
}
