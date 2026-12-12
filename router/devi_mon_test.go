package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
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
			for _, endpoint := range []string{"summary", "history"} {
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
	require.Equal(t, http.StatusBadRequest, request("history?p=-1", root).Code)
	now := time.Now().Unix()
	olderStart, newStart := now-49*3600, now-60
	olderEnd, newEnd := now-48*3600, now-30
	olderRevenue, zero, remaining := 12.0, 0.0, 95.0
	require.NoError(t, db.Create(&[]model.DeviMonSettlement{
		{TaskID: "older", StartAt: &olderStart, EndAt: olderEnd, RevenueUSD: &olderRevenue, Status: "partial", Issues: []string{model.DeviMonGPTRevenueScope}},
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
	for _, test := range []struct{ query, task string }{{"?p=1&page_size=1", "latest"}, {"?p=2&page_size=1", "older"}} {
		res := request("history"+test.query, root)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var body struct {
			Data struct {
				Total int                       `json:"total"`
				Items []model.DeviMonSettlement `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &body))
		require.Equal(t, 2, body.Data.Total)
		require.Len(t, body.Data.Items, 1)
		require.Equal(t, test.task, body.Data.Items[0].TaskID)
		require.NotContains(t, res.Body.String(), "observations")
	}
	require.Equal(t, weekly.RevenueUSD, summary("summary?window=7d").RevenueUSD)
}

func TestDeviMonAccountActionsRequireRootAndValidTarget(t *testing.T) {
	db := setupTransportAckRouteTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserSession{}, &model.AuditLog{}))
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
	routes := map[string]string{"refresh": http.MethodPost, "reset": http.MethodPost, "auto-reset": http.MethodPut, "devin-routing": http.MethodPut}
	routes["openai"] = http.MethodPut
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
