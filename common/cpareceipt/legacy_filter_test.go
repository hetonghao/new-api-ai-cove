package cpareceipt

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLegacyCPAJSONFilterRetainsBusinessFields(t *testing.T) {
	body := `
{"id":"fixture","unknown":9007199254740993,"_ai_cove_billing_receipt":"legacy","\u005fai_cove_billing_receipt":"duplicate"}`
	clean, err := io.ReadAll(&JSONBody{ReadCloser: io.NopCloser(strings.NewReader(body))})
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"fixture","unknown":9007199254740993}`, string(clean))
	require.Contains(t, string(clean), "9007199254740993")
	require.NotContains(t, string(clean), Field)
	require.NotContains(t, string(clean), "duplicate")
}
