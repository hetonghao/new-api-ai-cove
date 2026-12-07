package controller

import (
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpstreamSubscriptionListReturnsGlobalWeights(t *testing.T) {
	s := setupSubscriptionControllerTest(t)
	require.NoError(t, s.db.AutoMigrate(&model.Channel{}))
	now := time.Now().UTC()
	reset := now.Add(29*time.Hour + 42*time.Minute)
	for index, used := range []float64{20, 98} {
		id := 981 + index
		channel := model.Channel{Id: id, Key: "fixture", Name: "Fixture", Status: common.ChannelStatusEnabled}
		require.NoError(t, s.db.Create(&channel).Error)
		quota, err := common.Marshal(model.SubscriptionQuota{Tier: "go", Windows: []model.SubscriptionQuotaWindow{{
			Key: "weekly", Status: "ok", UsedPercent: &used, LimitCredits: "1000", ResetsAt: &reset,
		}}})
		require.NoError(t, err)
		require.NoError(t, s.db.Create(&model.UpstreamSubscription{
			ChannelID: id, Platform: model.SubscriptionPlatformOpenDesign, CredentialEncrypted: "fixture",
			QuotaJSON: string(quota), LastSuccessAt: now.Unix(), RefreshIntervalMinutes: 10,
		}).Error)
	}
	response := s.request(t, http.MethodGet, "", nil, s.bundle.AccessToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Data []model.UpstreamSubscriptionResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
	weights := make(map[int]float64)
	for _, subscription := range body.Data {
		require.NotNil(t, subscription.GlobalWeight)
		require.NotNil(t, subscription.GlobalWeight.Value)
		weights[subscription.ChannelID] = *subscription.GlobalWeight.Value
	}
	require.Equal(t, map[int]float64{981: 23, 982: 22}, weights)
	require.NotContains(t, response.Body.String(), "credential_encrypted")
}

func TestCodingPlanScopeSettingSurvivesLegacyRequest(t *testing.T) {
	s := setupSubscriptionControllerTest(t)
	require.NoError(t, s.db.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
	response := s.request(t, http.MethodPut, "/scheduling", gin.H{"enabled": true, "group_scoped": true}, s.bundle.AccessToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	response = s.request(t, http.MethodPut, "/scheduling", gin.H{"enabled": false}, s.bundle.AccessToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Data struct {
			Enabled     bool `json:"enabled"`
			GroupScoped bool `json:"group_scoped"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
	require.False(t, body.Data.Enabled)
	require.True(t, body.Data.GroupScoped)
}
