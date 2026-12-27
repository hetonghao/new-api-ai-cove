package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeviMonSettlementsRequireRootAndKeepSummaryIndependentOfPaging(t *testing.T) {
	db := setupTransportAckRouteTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserSession{}, &model.AuditLog{}, &model.DeviMonSettlement{}))
	engine := gin.New()
	registerDeviMonRoutes(engine.Group("/api"))
	request := func(endpoint, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/devin-monitor/settlements/"+endpoint, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}
	root := ""
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		name := "settlement-admin"
		if role == common.RoleRootUser {
			name = "settlement-root"
		}
		u := model.User{Username: name, AffCode: name, Password: "fixture", Role: role, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
		require.NoError(t, db.Create(&u).Error)
		session, err := service.CreateLoginSession(u.Id, "password", "127.0.0.1", "monitor-test")
		require.NoError(t, err)
		if role == common.RoleAdminUser {
			for _, endpoint := range []string{"summary", "history", "account-weekly"} {
				require.Equal(t, http.StatusUnauthorized, request(endpoint, "").Code)
				require.Equal(t, http.StatusForbidden, request(endpoint, session.AccessToken).Code)
			}
		} else {
			root = session.AccessToken
		}
	}
	summary := func(endpoint string) service.DeviMonSettlementSummary {
		t.Helper()
		res := request(endpoint, root)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var body struct {
			Success bool                             `json:"success"`
			Data    service.DeviMonSettlementSummary `json:"data"`
		}
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &body))
		require.True(t, body.Success)
		return body.Data
	}
	before := summary("summary")
	require.Nil(t, before.Latest)
	require.Nil(t, before.RevenueUSD)
	require.Equal(t, []string{"no_history"}, before.Issues)
	require.Equal(t, http.StatusBadRequest, request("summary?window=forever", root).Code)
	require.Equal(t, http.StatusBadRequest, request("account-weekly?window=forever", root).Code)
	require.Equal(t, http.StatusBadRequest, request("account-weekly?window=custom", root).Code)
	weeklyRes := request("account-weekly?window=24h", root)
	require.Equal(t, http.StatusOK, weeklyRes.Code, weeklyRes.Body.String())
	require.NotContains(t, weeklyRes.Body.String(), "observations")
	require.Equal(t, http.StatusBadRequest, request("history?p=-1", root).Code)
	for _, params := range []string{
		"window=custom", "window=custom&start_timestamp=1", "window=custom&end_timestamp=5",
		"window=custom&start_timestamp=abc&end_timestamp=5", "window=custom&start_timestamp=-1&end_timestamp=5",
		"window=custom&start_timestamp=5&end_timestamp=5", "window=custom&start_timestamp=6&end_timestamp=5",
		"window=7d&start_timestamp=1&end_timestamp=5", "start_timestamp=1&end_timestamp=5",
	} {
		for _, endpoint := range []string{"summary", "history"} {
			assert.Equal(t, http.StatusBadRequest, request(endpoint+"?"+params, root).Code, params)
		}
	}
	now := time.Now().Unix()
	olderStart, newStart := now-49*3600, now-60
	olderEnd, newEnd := now-48*3600, now-30
	olderRevenue, zero, remaining := 12.0, 0.0, 95.0
	require.NoError(t, db.Create(&[]model.DeviMonSettlement{
		{TaskID: "older", StartAt: &olderStart, EndAt: olderEnd, RevenueUSD: &olderRevenue, Status: "partial", BalanceObservedAt: olderEnd - 1, Issues: []string{model.DeviMonGPTRevenueScope}},
		{TaskID: "latest", StartAt: &newStart, EndAt: newEnd, RevenueUSD: &zero, Status: "complete",
			BalanceObservedAt: newEnd - 1, WeeklyRemainingPoints: &remaining, Observations: []byte("hidden"), Issues: []string{model.DeviMonGPTRevenueScope}},
	}).Error)
	daily := summary("summary")
	weekly := summary("summary?window=7d")
	require.Equal(t, "24h", daily.Window)
	require.Equal(t, "7d", weekly.Window)
	require.Equal(t, 0.0, *daily.RevenueUSD)
	require.Equal(t, 12.0, *weekly.RevenueUSD)
	require.Equal(t, 95.0, *daily.WeeklyRemainingPoints)
	require.Equal(t, daily.BalanceObservedAt, weekly.BalanceObservedAt)
	custom := fmt.Sprintf("window=custom&start_timestamp=%d&end_timestamp=%d", olderStart, olderEnd)
	historical := summary("summary?" + custom)
	assert.Equal(t, "custom", historical.Window)
	assert.Equal(t, olderStart, historical.WindowStartAt)
	assert.Equal(t, olderEnd, historical.WindowEndAt)
	assert.Equal(t, &olderRevenue, historical.RevenueUSD)
	require.Len(t, historical.Trend, 1)
	assert.Equal(t, olderEnd, historical.Trend[0].EndAt)
	require.NotNil(t, historical.Latest)
	assert.Equal(t, "older", historical.Latest.TaskID)
	assert.Nil(t, historical.WeeklyRemainingPoints)
	empty := fmt.Sprintf("window=custom&start_timestamp=%d&end_timestamp=%d", olderEnd, newStart)
	gap := summary("summary?" + empty)
	assert.Empty(t, gap.Trend)
	assert.Nil(t, gap.Latest)
	assert.Nil(t, gap.RevenueUSD)
	for _, test := range []struct {
		query, task string
		total       int
	}{
		{"?p=1&page_size=1", "latest", 2}, {"?p=2&page_size=1", "older", 2},
		{"?window=24h", "latest", 1}, {"?window=7d&p=2&page_size=1", "older", 2},
		{"?" + custom, "older", 1}, {"?" + empty, "", 0},
	} {
		res := request("history"+test.query, root)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var body struct {
			Data struct {
				Total int                       `json:"total"`
				Items []model.DeviMonSettlement `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &body))
		assert.Equal(t, test.total, body.Data.Total, test.query)
		if test.total == 0 {
			assert.Empty(t, body.Data.Items)
			continue
		}
		require.Len(t, body.Data.Items, 1)
		require.Equal(t, test.task, body.Data.Items[0].TaskID)
		require.NotContains(t, res.Body.String(), "observations")
	}
	require.Equal(t, weekly.RevenueUSD, summary("summary?window=7d").RevenueUSD)
}

func TestDeviMonAccountActionsRequireRootAndValidTarget(t *testing.T) {
	db := setupTransportAckRouteTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserSession{}, &model.AuditLog{}, &model.DeviMonAccountRemark{}))
	engine := gin.New()
	registerDeviMonRoutes(engine.Group("/api"))
	request := func(method, endpoint, token, body string) int {
		t.Helper()
		req := httptest.NewRequest(method, "/api/devin-monitor/accounts/"+endpoint, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w.Code
	}
	t.Setenv("CPA_MANAGEMENT_KEY", "")
	routes := map[string]string{
		"refresh":       http.MethodPost,
		"reset":         http.MethodPost,
		"auto-reset":    http.MethodPut,
		"devin-routing": http.MethodPut,
		"openai":        http.MethodPut,
		"remark":        http.MethodPut,
	}
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "openai/channel-keys", "", ""))
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "devin", "", ""))
	for endpoint, method := range routes {
		require.Equal(t, http.StatusUnauthorized, request(method, endpoint, "", `{"email":"ops@example.test"}`))
	}
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		name := "admin"
		if role == common.RoleRootUser {
			name = "root"
		}
		u := model.User{Username: name, AffCode: name, Password: "fixture", Role: role, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
		require.NoError(t, db.Create(&u).Error)
		session, err := service.CreateLoginSession(u.Id, "password", "127.0.0.1", "monitor-test")
		require.NoError(t, err)
		if role != common.RoleRootUser {
			require.Equal(t, http.StatusForbidden, request(http.MethodGet, "openai/channel-keys", session.AccessToken, ""))
			require.Equal(t, http.StatusForbidden, request(http.MethodGet, "devin", session.AccessToken, ""))
			for endpoint, method := range routes {
				require.Equal(t, http.StatusForbidden, request(method, endpoint, session.AccessToken, `{"email":"ops@example.test"}`))
			}
			continue
		}
		remark := `{"email":"ops@example.test","remark":"` + strings.Repeat("备", 255) + `"}`
		require.Equal(t, http.StatusOK, request(http.MethodPut, "remark", session.AccessToken, remark))
		for _, invalid := range []string{`{"email":"ops@example.test"}`, `{"email":"ops@example.test","remark":null}`, strings.Replace(remark, "备", "备注", 1)} {
			assert.Equal(t, http.StatusBadRequest, request(http.MethodPut, "remark", session.AccessToken, invalid))
		}
		require.Equal(t, http.StatusOK, request(http.MethodPut, "remark", session.AccessToken, `{"email":"ops@example.test","devin_card":" A ","chatgpt_card":"B"}`))
		assert.Equal(t, http.StatusBadRequest, request(http.MethodPut, "remark", session.AccessToken, `{"email":"ops@example.test","devin_card":"A\nB"}`))
		assert.Equal(t, http.StatusBadRequest, request(http.MethodPut, "remark", session.AccessToken, `{"email":"ops@example.test","chatgpt_card":"`+strings.Repeat("x", 256)+`"}`))
		remarks, cards, err := model.GetDeviMonAccountNotes(t.Context())
		require.NoError(t, err)
		assert.Equal(t, model.DeviMonAccountCards{DevinCard: "A", ChatGPTCard: "B"}, cards["ops@example.test"])
		assert.Equal(t, strings.Repeat("备", 255), remarks["ops@example.test"])
		assert.Equal(t, http.StatusOK, request(http.MethodPut, "remark", session.AccessToken, `{"email":"ops@example.test","remark":""}`))
		prefix := `{"email":"ops@example.test","reset_key":"` + strings.Repeat("a", 64) + `",`
		for _, fields := range []string{`"exhaustion_action":"typo"`, `"exhaustion_action":"silent","enabled":true`, `"exhaustion_action":"silent","enable_after_reset":true`} {
			require.Equal(t, http.StatusBadRequest, request(http.MethodPut, "auto-reset", session.AccessToken, prefix+fields+"}"))
		}
		for _, body := range []string{`{"email":"  "}`, "{}{}", strings.Repeat(" ", 4097)} {
			for endpoint, method := range routes {
				require.Equal(t, http.StatusBadRequest, request(method, endpoint, session.AccessToken, body))
			}
		}
	}
}
