package controller

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func GetCodingPlanSchedule(c *gin.Context) {
	preview, err := model.PreviewCodingPlanSchedule(c.Query("group"), c.Query("model"), time.Now())
	if err != nil {
		subscriptionRequestError(c, http.StatusInternalServerError, "Failed to load Coding Plan scheduling")
		return
	}
	c.Header("Cache-Control", "no-store")
	common.ApiSuccess(c, preview)
}

func SetCodingPlanSchedule(c *gin.Context) {
	var request struct {
		Enabled     *bool `json:"enabled"`
		GroupScoped *bool `json:"group_scoped"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.Enabled == nil {
		subscriptionRequestError(c, http.StatusBadRequest, "Invalid Coding Plan scheduling setting")
		return
	}
	if err := model.SetCodingPlanSchedulingSettings(*request.Enabled, request.GroupScoped); err != nil {
		subscriptionRequestError(c, http.StatusInternalServerError, "Failed to save Coding Plan scheduling")
		return
	}
	c.Header("Cache-Control", "no-store")
	common.ApiSuccess(c, gin.H{"enabled": *request.Enabled, "group_scoped": model.CodingPlanSchedulingGroupScoped()})
}
