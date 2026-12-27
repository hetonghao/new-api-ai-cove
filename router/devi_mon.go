package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerDeviMonRoutes(apiRouter *gin.RouterGroup) {
	routes := apiRouter.Group("/devin-monitor", middleware.DisableCache(), middleware.RootAuth())
	routes.GET("", controller.GetDeviMonSnapshot)
	routes.GET("/settlements/summary", controller.GetDeviMonSettlementSummary)
	routes.GET("/settlements/history", controller.GetDeviMonSettlementHistory)
	routes.GET("/settlements/account-weekly", controller.GetDeviMonAccountWeeklyHistory)
	routes.GET("/accounts", controller.GetDeviMonAccounts)
	routes.PUT("/accounts/remark", controller.SetDeviMonAccountRemark)
	routes.GET("/accounts/devin", controller.GetDeviMonDevinInventory)
	routes.PUT("/accounts/devin-routing", middleware.UserCriticalRateLimit("devin-account-routing"), controller.SetDeviMonRouting)
	routes.PUT("/accounts/channel", controller.SetDeviMonAccountChannel)
	routes.POST("/accounts/chatgpt/session", middleware.UserCriticalRateLimit("devin-chatgpt-session"), controller.SaveDeviMonChatGPTSession)
	routes.DELETE("/accounts/chatgpt", controller.ForgetDeviMonChatGPTAccount)
	routes.DELETE("/accounts", middleware.UserCriticalRateLimit("devin-account-remove"), controller.DeleteDeviMonAccount)
	routes.PUT("/accounts/devin-status", middleware.UserCriticalRateLimit("devin-account-status"), controller.SetDeviMonDevinStatus)
	routes.PUT("/accounts/proxy", controller.SetDeviMonAccountProxy)
	routes.GET("/accounts/openai", controller.GetDeviMonOpenAIAccounts)
	routes.GET("/accounts/openai/channel-keys", controller.GetDeviMonChannelKeys)
	routes.PUT("/accounts/openai", middleware.UserCriticalRateLimit("devin-openai-key"), controller.SetDeviMonOpenAIAccount)
	routes.DELETE("/accounts/openai", controller.DeleteDeviMonOpenAIAccount)
	routes.POST("/collect", controller.RunDeviMonCollection)
	routes.POST("/accounts/refresh", middleware.UserCriticalRateLimit("devin-account-refresh"), controller.RefreshDeviMonAccount)
	routes.PUT("/accounts/auto-reset", controller.SetDeviMonAccountAutoReset)
	routes.POST("/accounts/reset", middleware.UserCriticalRateLimit("devin-account-reset"), controller.ConfirmDeviMonAccountReset)
	routes.GET("/config", controller.GetDeviMonSettingsHandler)
	routes.PUT("/config", controller.SetDeviMonSettingsHandler)
}
