package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestModelQualityAPIRejectsMalformedBodiesAndFilters(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body string
		handler                  gin.HandlerFunc
	}{
		{"trailing object", "POST", "/cases", `{} {}`, CreateQualityCase},
		{"oversize", "POST", "/cases", `{"name":"` + strings.Repeat("x", qualityCaseBodyLimit) + `"}`, CreateQualityCase},
		{"bad version", "GET", "/cases/1/samples?version=oops&channel_id=7", "", GetQualitySamples},
		{"missing export channel", "GET", "/cases/1/export", "", GetQualityExport},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			route := "/cases"
			if tc.handler != nil && strings.Contains(tc.path, "/samples") {
				route = "/cases/:id/samples"
			}
			if strings.Contains(tc.path, "/export") {
				route = "/cases/:id/export"
			}
			router.Handle(tc.method, route, tc.handler)
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			var response map[string]any
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			assert.Equal(t, false, response["success"])
		})
	}
}

func setupQualityQueueTest(t *testing.T, targets []int, samples int) (*model.ModelQualityRun, time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	old := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = old; require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.ModelQualitySettings{}, &model.ModelQualityCase{}, &model.ModelQualityRevision{}, &model.ModelQualityRun{}, &model.ModelQualitySample{}, &model.ModelQualityArtifact{}, &model.ModelQualityBudget{}, &model.Channel{}, &model.SystemTask{}, &model.SystemTaskLock{}))
	now := time.Now()
	settings := model.DefaultQualitySettings()
	settings.Enabled, settings.TokenIDs = true, []int{1}
	settingsJSON, err := common.Marshal(settings)
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.ModelQualitySettings{ID: 1, Version: 1, Config: string(settingsJSON)}).Error)
	cfg := model.QualityConfig{Model: "gpt-6-astra", OutputType: "text", Mode: "channel", Protocol: "responses", TokenID: 1, ChannelIDs: targets, Prompt: "test fixture", MaxOutputTokens: 100, SamplesPerTarget: samples, TimeoutSeconds: 10, DailyLimit: 20}
	cfgJSON, fingerprint, err := model.QualityConfigFingerprint(cfg)
	require.NoError(t, err)
	c := model.ModelQualityCase{Name: "fixture", Enabled: true, Version: 1, EditVersion: 1, CreatedAt: now.UnixMilli()}
	require.NoError(t, db.Create(&c).Error)
	require.NoError(t, db.Create(&model.ModelQualityRevision{CaseID: c.ID, Version: 1, ConfigJSON: cfgJSON, Fingerprint: fingerprint}).Error)
	require.NoError(t, db.Create(&model.SystemTask{TaskID: "executor", Type: model.ModelQualityExecuteTask, Status: model.SystemTaskStatusRunning, LockedBy: "runner"}).Error)
	require.NoError(t, db.Create(&model.SystemTaskLock{TaskID: "executor", Type: model.ModelQualityExecuteTask, LockedBy: "runner", LockedUntil: now.Add(time.Hour).Unix()}).Error)
	run, _, err := model.CreateQualityRun(c.ID, model.QualityRunRequest{}, 1, "fixture", "manual", 0, now)
	require.NoError(t, err)
	return run, now
}

func TestModelQualityScheduleTaskReportsProgress(t *testing.T) {
	for _, tc := range []struct {
		name             string
		cancelled        bool
		retentionFailure bool
		pendingFailure   bool
		status           model.SystemTaskStatus
		progress         service.SystemTaskProgress
	}{
		{name: "completed", status: model.SystemTaskStatusSucceeded, progress: service.SystemTaskProgress{Total: 3, Processed: 3, Progress: 100}},
		{name: "cancelled", cancelled: true, status: model.SystemTaskStatusFailed, progress: service.SystemTaskProgress{Total: 3}},
		{name: "retention failed after scheduling", retentionFailure: true, status: model.SystemTaskStatusFailed, progress: service.SystemTaskProgress{Total: 3, Processed: 1, Progress: 33}},
		{name: "pending lookup failed after cleanup", pendingFailure: true, status: model.SystemTaskStatusFailed, progress: service.SystemTaskProgress{Total: 3, Processed: 2, Progress: 66}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupQualityQueueTest(t, []int{7}, 1)
			if tc.retentionFailure {
				settings, version, err := model.GetQualitySettings()
				require.NoError(t, err)
				settings.RetentionEnabled = true
				require.NoError(t, model.SaveQualitySettings(settings, version, time.Now()))
				require.NoError(t, model.DB.Migrator().DropTable(&model.ModelQualityArtifact{}))
			}
			if tc.pendingFailure {
				require.NoError(t, model.DB.Migrator().DropTable(&model.ModelQualitySample{}))
			}
			task, err := model.CreateSystemTask(model.ModelQualityScheduleTask, nil, nil)
			require.NoError(t, err)
			claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "schedule-runner", time.Now().Add(time.Minute).Unix())
			require.NoError(t, err)
			require.True(t, ok)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelled {
				cancel()
			}

			modelQualityScheduleHandler{}.Run(ctx, claimed, "schedule-runner")
			stored, err := model.GetSystemTaskByTaskID(task.TaskID)
			require.NoError(t, err)
			require.Equal(t, tc.status, stored.Status)
			var progress service.SystemTaskProgress
			require.NoError(t, stored.DecodeState(&progress))
			assert.Equal(t, tc.progress, progress)
		})
	}
}

func TestModelQualityScheduleTaskIntervalIsOneMinute(t *testing.T) {
	assert.Equal(t, time.Minute, (modelQualityScheduleHandler{}).Interval())
}

func TestModelQualityQueueLimitsConcurrentChannelsAndPersistsResults(t *testing.T) {
	run, _ := setupQualityQueueTest(t, []int{7, 8}, 2)
	var mu sync.Mutex
	active, maximum, overlap := 0, 0, false
	channelActive := map[int]int{}
	secondStarted := make(chan struct{})
	var once sync.Once
	execute := func(ctx context.Context, _ model.QualityConfig, target int) model.QualityResult {
		mu.Lock()
		active++
		maximum = max(maximum, active)
		channelActive[target]++
		if channelActive[target] > 1 {
			overlap = true
		}
		if active == 2 {
			once.Do(func() { close(secondStarted) })
		}
		mu.Unlock()
		select {
		case <-secondStarted:
		case <-ctx.Done():
		}
		mu.Lock()
		active--
		channelActive[target]--
		mu.Unlock()
		return model.QualityResult{Status: "succeeded", RequestSuccess: true, Text: []byte("fixture")}
	}
	require.NoError(t, runModelQualityQueue(context.Background(), "executor", execute))
	assert.Equal(t, 2, maximum)
	assert.False(t, overlap)
	stored, samples, err := model.GetQualityRun(run.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", stored.Status)
	require.Len(t, samples, 4)
	for _, s := range samples {
		assert.Equal(t, "succeeded", s.Status)
		assert.Equal(t, s.TargetChannelID, s.ChannelID)
		_, err := model.GetQualityArtifact(s.ID)
		require.NoError(t, err)
	}
}

func TestModelQualityQueueCancellationDoesNotReplayInFlight(t *testing.T) {
	run, _ := setupQualityQueueTest(t, []int{7}, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	execute := func(ctx context.Context, _ model.QualityConfig, _ int) model.QualityResult {
		calls++
		cancel()
		<-ctx.Done()
		return model.QualityResult{Status: "cancelled", ErrorCode: "cancelled"}
	}
	require.ErrorIs(t, runModelQualityQueue(ctx, "executor", execute), context.Canceled)
	assert.Equal(t, 1, calls)
	_, samples, err := model.GetQualityRun(run.ID)
	require.NoError(t, err)
	assert.Equal(t, "interrupted", samples[0].Status)
	assert.Equal(t, "pending", samples[1].Status)
}

func callQualityHandler(t *testing.T, role int, handler gin.HandlerFunc, path string) map[string]any {
	t.Helper()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", role)
		c.Next()
	})
	router.GET("/probe", handler)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", path, nil))
	var response struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	return response.Data
}

func TestModelQualityCapabilitiesRespectPublicPanel(t *testing.T) {
	setupQualityQueueTest(t, []int{7}, 1)
	setPublicPanel := func(on bool) {
		settings, version, err := model.GetQualitySettings()
		require.NoError(t, err)
		settings.PublicPanel = on
		require.NoError(t, model.SaveQualitySettings(settings, version, time.Now()))
	}

	// Common user, panel off: no view access, no channel/token inventory.
	setPublicPanel(false)
	data := callQualityHandler(t, common.RoleCommonUser, GetQualityCapabilities, "/probe")
	assert.Equal(t, false, data["can_view"])
	assert.Equal(t, false, data["can_operate"])
	assert.Equal(t, false, data["can_view_channels"])

	// Common user, panel on: panel visible, inventory still hidden.
	setPublicPanel(true)
	data = callQualityHandler(t, common.RoleCommonUser, GetQualityCapabilities, "/probe")
	assert.Equal(t, true, data["can_view"])
	assert.Equal(t, false, data["can_operate"])
	assert.Equal(t, false, data["can_view_channels"])
	assert.Empty(t, data["channels"])
	assert.Empty(t, data["tokens"])

	// Root always sees everything.
	data = callQualityHandler(t, common.RoleRootUser, GetQualityCapabilities, "/probe")
	assert.Equal(t, true, data["can_view"])
	assert.Equal(t, true, data["can_operate"])
	assert.Equal(t, true, data["can_view_channels"])
}

func TestModelQualityCasesRedactChannelInternalsForPublicViewers(t *testing.T) {
	setupQualityQueueTest(t, []int{7, 8}, 1)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 7)
		c.Set("role", common.RoleCommonUser)
		c.Next()
	})
	router.GET("/cases", GetQualityCases)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/cases", nil))
	var response struct {
		Success bool `json:"success"`
		Data    []struct {
			Config struct {
				TokenID    int   `json:"token_id"`
				ChannelIDs []int `json:"channel_ids"`
			} `json:"config"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Len(t, response.Data, 1)
	assert.Equal(t, 0, response.Data[0].Config.TokenID)
	assert.Empty(t, response.Data[0].Config.ChannelIDs)
}

func TestModelQualityAdminOnlyVisibility(t *testing.T) {
	run, now := setupQualityQueueTest(t, []int{7}, 1)
	require.NoError(t, model.DB.Model(&model.ModelQualityCase{}).Where("id = ?", run.CaseID).Update("admin_only", true).Error)
	var revision model.ModelQualityRevision
	require.NoError(t, model.DB.Where("case_id = ?", run.CaseID).First(&revision).Error)
	publicCase := model.ModelQualityCase{Name: "public case", Enabled: true, Version: 1, EditVersion: 1}
	require.NoError(t, model.DB.Create(&publicCase).Error)
	revision.ID, revision.CaseID = 0, publicCase.ID
	require.NoError(t, model.DB.Create(&revision).Error)
	_, restrictedSamples, err := model.GetQualityRun(run.ID)
	require.NoError(t, err)
	require.Len(t, restrictedSamples, 1)
	publicSample := model.ModelQualitySample{CaseID: publicCase.ID, RunID: "public-run", Version: 1, Ordinal: 1, Status: "succeeded", CreatedAt: now.UnixMilli(), StartedAt: now.UnixMilli()}
	require.NoError(t, model.DB.Create(&publicSample).Error)
	for _, sampleID := range []int64{restrictedSamples[0].ID, publicSample.ID} {
		require.NoError(t, model.DB.Create(&model.ModelQualityArtifact{SampleID: sampleID, Text: []byte("fixture")}).Error)
	}

	role := common.RoleCommonUser
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("id", 7); c.Set("role", role); c.Next() })
	router.GET("/cases", GetQualityCases)
	router.GET("/cases/:id/dashboard", GetQualityDashboard)
	router.GET("/cases/:id/samples", GetQualitySamples)
	router.GET("/samples/:id/artifact", GetQualityArtifact)
	router.GET("/artifacts", GetQualityArtifacts)
	request := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		return recorder
	}

	for _, tc := range []struct {
		name       string
		role       int
		restricted bool
	}{
		{"ordinary user cannot access", common.RoleCommonUser, true},
		{"sales user cannot access", common.RoleSalesUser, true},
		{"administrator can access", common.RoleAdminUser, false},
		{"root can access", common.RoleRootUser, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role = tc.role
			batch := request(fmt.Sprintf("/artifacts?ids=%d,%d,%d,999999", restrictedSamples[0].ID, publicSample.ID, publicSample.ID))
			require.Equal(t, http.StatusOK, batch.Code)
			assert.Equal(t, "private, no-store", batch.Header().Get("Cache-Control"))
			var result struct {
				Data []struct {
					SampleID int64  `json:"sample_id"`
					Text     string `json:"text"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(batch.Body.Bytes(), &result))
			var ids []int64
			for _, item := range result.Data {
				ids = append(ids, item.SampleID)
				assert.Equal(t, "fixture", item.Text)
			}
			expected := []int64{publicSample.ID}
			if !tc.restricted {
				expected = append(expected, restrictedSamples[0].ID)
			}
			assert.ElementsMatch(t, expected, ids)
			list := request("/cases")
			require.Equal(t, http.StatusOK, list.Code)
			assert.Contains(t, list.Body.String(), "public case")
			if tc.restricted {
				assert.NotContains(t, list.Body.String(), `"name":"fixture"`)
			} else {
				assert.Contains(t, list.Body.String(), `"name":"fixture"`)
			}
			for _, endpoint := range []struct{ private, public string }{
				{fmt.Sprintf("/cases/%d/dashboard?channel_id=-2", run.CaseID), fmt.Sprintf("/cases/%d/dashboard?channel_id=-2", publicCase.ID)},
				{fmt.Sprintf("/cases/%d/samples", run.CaseID), fmt.Sprintf("/cases/%d/samples", publicCase.ID)},
				{fmt.Sprintf("/samples/%d/artifact", restrictedSamples[0].ID), fmt.Sprintf("/samples/%d/artifact", publicSample.ID)},
			} {
				assert.Equal(t, http.StatusOK, request(endpoint.public).Code, endpoint.public)
				want := http.StatusOK
				if tc.restricted {
					want = http.StatusNotFound
				}
				assert.Equal(t, want, request(endpoint.private).Code, endpoint.private)
			}
		})
	}

	role = common.RoleCommonUser
	require.NoError(t, model.DB.Model(&model.ModelQualityCase{}).Where("id = ?", run.CaseID).Update("admin_only", false).Error)
	assert.Contains(t, request("/cases").Body.String(), `"name":"fixture"`)
	assert.Equal(t, http.StatusOK, request(fmt.Sprintf("/samples/%d/artifact", restrictedSamples[0].ID)).Code)
}

func TestQualityArtifactBatchRejectsInvalidIDs(t *testing.T) {
	router := gin.New()
	router.GET("/artifacts", GetQualityArtifacts)
	for _, ids := range []string{"", "1,", "1,0", "-1", "x", strings.Repeat("1,", 24) + "2"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/artifacts?ids="+ids, nil))
		assert.Equal(t, http.StatusBadRequest, w.Code, ids)
		assert.Contains(t, w.Body.String(), `"message_key":"Invalid parameters"`, ids)
	}
}
