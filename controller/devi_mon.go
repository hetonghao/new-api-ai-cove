package controller

import (
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const deviMonMaxRequestSize = 4 << 10

// GetDeviMonSnapshot returns the last Devin monitor collection. It never
// triggers an upstream probe, so opening the page cannot consume quota.
func GetDeviMonSnapshot(c *gin.Context) {
	state, err := service.GetDeviMonState()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to load devin monitor state: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load the Devin monitor"))
		return
	}
	common.ApiSuccess(c, state)
}

func GetDeviMonSettlementSummary(c *gin.Context) {
	var window service.DeviMonSettlementWindow
	if err := c.ShouldBindQuery(&window); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	summary, err := service.GetDeviMonSettlementSummary(c.Request.Context(), window, time.Now())
	if errors.Is(err, service.ErrDeviMonSettlementWindow) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to load Devin settlement summary: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to query statistics"))
		return
	}
	common.ApiSuccess(c, summary)
}

func GetDeviMonSettlementHistory(c *gin.Context) {
	page := common.GetPageQuery(c)
	var window service.DeviMonSettlementWindow
	if c.ShouldBindQuery(&window) != nil || page.Page < 1 || page.PageSize < 1 || page.Page > math.MaxInt/page.PageSize {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	bounds, err := window.Bounds(time.Now())
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	rows, total, err := bounds.List(c.Request.Context(), page.GetStartIdx(), page.GetPageSize())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to load Devin settlement history: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to query statistics"))
		return
	}
	page.SetTotal(int(total))
	page.SetItems(rows)
	common.ApiSuccess(c, page)
}

func GetDeviMonAccountWeeklyHistory(c *gin.Context) {
	var window service.DeviMonSettlementWindow
	if err := c.ShouldBindQuery(&window); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	history, err := service.GetDeviMonAccountWeeklyHistory(c.Request.Context(), window, time.Now())
	if errors.Is(err, service.ErrDeviMonSettlementWindow) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to load Devin account weekly history: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to query statistics"))
		return
	}
	common.ApiSuccess(c, history)
}

// A manual request only queues work. Closing the page cannot cancel the job.
func RunDeviMonCollection(c *gin.Context) {
	if service.DeviMonKey() == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Set CPA_MANAGEMENT_KEY before collecting"))
		return
	}
	if _, _, err := service.EnqueueSystemTask(model.SystemTaskTypeDevinMonitor, nil); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("devin monitor collection failed: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not collect the Devin monitor data"))
		return
	}
	GetDeviMonSnapshot(c)
}

func RefreshDeviMonAccount(c *gin.Context) {
	var body struct {
		Email string `json:"email"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil || strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid email address"))
		return
	}
	if service.DeviMonKey() == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Set CPA_MANAGEMENT_KEY before collecting"))
		return
	}
	if err := service.RefreshDeviMonAccount(c.Request.Context(), body.Email); err != nil {
		if errors.Is(err, service.ErrDeviMonAccountMissing) {
			common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Account no longer in the monitor inventory"))
			return
		}
		if errors.Is(err, service.ErrDeviMonChatGPTQuota) {
			common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Devin quota updated, but ChatGPT quota could not be refreshed"))
			return
		}
		if errors.Is(err, service.ErrDeviMonDevinQuota) {
			common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Devin quota could not be refreshed"))
			return
		}
		if errors.Is(err, service.ErrDeviMonAmbiguousAccount) {
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Multiple ChatGPT accounts match this email"))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: account refresh failed: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Refresh failed. Showing the last successful snapshot."))
		return
	}
	common.ApiSuccess(c, nil)
}

func SetDeviMonAccountAutoReset(c *gin.Context) {
	var body struct {
		Email             string                         `json:"email"`
		ResetKey          string                         `json:"reset_key"`
		Enabled           *bool                          `json:"enabled"`
		ExhaustionAction  *model.DeviMonExhaustionAction `json:"exhaustion_action"`
		EnableAfterReset  *bool                          `json:"enable_after_reset"`
		QuotaWasAvailable bool                           `json:"quota_was_available"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 || (body.Enabled != nil && body.ExhaustionAction != nil) || (body.ExhaustionAction != nil && !body.ExhaustionAction.Valid()) || len(body.ResetKey) != 64 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid monitor configuration"))
		return
	}
	if _, err := hex.DecodeString(body.ResetKey); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid monitor configuration"))
		return
	}
	var action model.DeviMonExhaustionAction
	if body.ExhaustionAction != nil {
		action = *body.ExhaustionAction
	} else if body.Enabled != nil { // Pre-existing clients send the use-card flag.
		action = model.DeviMonDisableOnExhaustion
		if *body.Enabled {
			action = model.DeviMonUseCardOnExhaustion
		}
	}
	result, err := service.SetDeviMonAccountPolicy(c.Request.Context(), service.DeviMonPolicyChange{
		Email: body.Email, ResetKey: body.ResetKey, ExhaustionAction: action,
		EnableAfterReset: body.EnableAfterReset, QuotaWasAvailable: body.QuotaWasAvailable,
	})
	if err != nil {
		if errors.Is(err, service.ErrDeviMonWeeklyQuotaUnavailable) {
			common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Refresh this account before enabling auto reset"))
			return
		}
		if errors.Is(err, model.ErrDeviMonInvalidPolicy) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid monitor configuration"))
			return
		}
		if errors.Is(err, service.ErrDeviMonAccountMissing) {
			common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Account no longer in the monitor inventory"))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not save auto reset: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not save monitor configuration"))
		return
	}
	common.ApiSuccess(c, result)
}

func ConfirmDeviMonAccountReset(c *gin.Context) {
	var body struct {
		Email   string `json:"email"`
		OfferID string `json:"offer_id"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 || uuid.Validate(body.OfferID) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid reset card confirmation"))
		return
	}
	account, err := service.ConfirmDeviMonAccountReset(c.Request.Context(), body.Email, body.OfferID)
	if err != nil {
		if errors.Is(err, service.ErrDeviMonResetOfferChanged) {
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("The reset offer has changed. Refresh the account before trying again."))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: reset card confirmation failed: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not confirm the reset. Refresh the account to check its usage."))
		return
	}
	common.ApiSuccess(c, account)
}

func GetDeviMonSettingsHandler(c *gin.Context) {
	common.ApiSuccess(c, operation_setting.GetDeviMonSettings())
}

func SetDeviMonSettingsHandler(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid monitor configuration"))
		return
	}
	settings, err := operation_setting.GetDeviMonSettings().ParseUpdate(string(body))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	encoded, err := common.Marshal(settings)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not save monitor configuration"))
		return
	}
	if err := model.UpdateOptionsBulk(map[string]string{operation_setting.DeviMonOptionKey: string(encoded)}); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to save devin monitor configuration: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not save monitor configuration"))
		return
	}
	common.ApiSuccess(c, settings)
}

// SetDeviMonDevinStatus mirrors cpa-pro-1's enable/disable toggle. It changes
// the Devin credential itself, independently of the reading channel.
func SetDeviMonDevinStatus(c *gin.Context) {
	var body struct {
		Email    string `json:"email"`
		Disabled *bool  `json:"disabled"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 || body.Disabled == nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	if err := service.SetDeviMonDevinDisabled(c.Request.Context(), body.Email, *body.Disabled); err != nil {
		if errors.Is(err, service.ErrDeviMonDevinAccountMissing) {
			common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Account no longer in the Devin inventory"))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not change the Devin status: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not change the Devin status"))
		return
	}
	common.ApiSuccess(c, nil)
}

// Shared between monitors on this node; reading CPA's inventory never probes quota.
func GetDeviMonDevinInventory(c *gin.Context) {
	data, err := service.GetDeviMonLiveInventory(c.Request.Context())
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not load Devin request history"))
		return
	}
	common.ApiSuccess(c, data)
}

func SetDeviMonRouting(c *gin.Context) {
	var body struct {
		Email string `json:"email"`
		Field string `json:"field"`
		Value *int64 `json:"value"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil || strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 || body.Value == nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid Devin routing value"))
		return
	}
	err := service.SetDeviMonRouting(c.Request.Context(), body.Email, body.Field, *body.Value)
	switch {
	case errors.Is(err, service.ErrDeviMonInvalidRouting):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid Devin routing value"))
	case errors.Is(err, service.ErrDeviMonDevinAccountMissing):
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Account no longer in the Devin inventory"))
	case err != nil:
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not update Devin routing"))
	default:
		common.ApiSuccess(c, nil)
	}
}

// --- OpenAI balance credentials -------------------------------------------

// GetDeviMonOpenAIAccounts lists which accounts have an OpenAI admin key and
// the credit granted per cycle. The key itself is never returned.
func GetDeviMonOpenAIAccounts(c *gin.Context) {
	views, err := service.GetDeviMonOpenAIAccountViews(c.Request.Context())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not list OpenAI accounts: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not load the account channels"))
		return
	}
	common.ApiSuccess(c, views)
}

func GetDeviMonChannelKeys(c *gin.Context) {
	channelID, err := strconv.Atoi(c.DefaultQuery("channel_id", "0"))
	if err != nil || channelID < 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	keys, err := service.GetDeviMonChannelKeys(c.Request.Context(), channelID)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not load the account channels"))
		return
	}
	common.ApiSuccess(c, keys)
}

// SetDeviMonOpenAIAccount stores one account's OpenAI admin key after OpenAI
// accepts it. The key is a credential: it is never echoed back, including in
// errors.
func SetDeviMonOpenAIAccount(c *gin.Context) {
	var body struct {
		Email       string                      `json:"email"`
		AdminKey    string                      `json:"admin_key"`
		ChannelLink *service.DeviMonChannelLink `json:"channel_link"`
		LimitUSD    *float64                    `json:"limit_usd"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 || body.LimitUSD == nil ||
		len(body.AdminKey) > 512 || math.IsNaN(*body.LimitUSD) || math.IsInf(*body.LimitUSD, 0) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid monitor configuration"))
		return
	}
	if err := service.SaveDeviMonOpenAILink(c.Request.Context(), body.Email, body.AdminKey, *body.LimitUSD, body.ChannelLink); err != nil {
		switch {
		case errors.Is(err, service.ErrDeviMonChannelKeyMissing), errors.Is(err, service.ErrDeviMonOpenAIKeyRejected), errors.Is(err, service.ErrDeviMonOpenAIKeyScope),
			errors.Is(err, service.ErrDeviMonOpenAIOrganizationMismatch), errors.Is(err, service.ErrDeviMonOpenAIInvalidLimit):
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(err.Error()))
		default:
			logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not store the OpenAI admin key: %v", err))
			common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not verify the OpenAI admin key"))
		}
		return
	}
	model.BumpSyncTopic(model.SyncTopicKeyRenewals)
	common.ApiSuccess(c, nil)
}

// DeleteDeviMonOpenAIAccount removes the stored key, so the row stops showing
// a balance on the next collection.
func DeleteDeviMonOpenAIAccount(c *gin.Context) {
	var body struct {
		Email string `json:"email"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	if err := service.DeviMonForgetOpenAIAccount(c.Request.Context(), body.Email); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not remove the OpenAI admin key: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not remove the OpenAI admin key"))
		return
	}
	model.BumpSyncTopic(model.SyncTopicKeyRenewals)
	common.ApiSuccess(c, nil)
}

// --- ChatGPT session channel ---------------------------------------------

// The pasted /api/auth/session payload is a credential, so it is capped and
// never echoed back in an error message.
const deviMonSessionMaxSize = 256 << 10

// SetDeviMonAccountProxy stores one account's own egress proxy.
func SetDeviMonAccountProxy(c *gin.Context) {
	var body struct {
		Email    string `json:"email"`
		ProxyURL string `json:"proxy_url"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 || len(body.ProxyURL) > 512 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	if err := service.SetDeviMonAccountProxy(c.Request.Context(), body.Email, body.ProxyURL); err != nil {
		if errors.Is(err, service.ErrDeviMonChatGPTAccountMissing) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Save a ChatGPT session before setting a proxy"))
			return
		}
		if errors.Is(err, service.ErrDeviMonInvalidProxy) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(err.Error()))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not save the account proxy: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not save the proxy address"))
		return
	}
	common.ApiSuccess(c, nil)
}

// SaveDeviMonChatGPTSession stores a session pasted from an already signed-in
// browser. The token is verified against ChatGPT before it is written. The
// devin_email query names the Devin account the operator was editing, so a
// session whose own mailbox differs is bound to that account instead of
// leaving the row orphaned.
func SaveDeviMonChatGPTSession(c *gin.Context) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonSessionMaxSize))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Could not read the session JSON"))
		return
	}
	devinEmail := strings.TrimSpace(c.Query("devin_email"))
	if len(devinEmail) > 254 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	account, err := service.DeviMonSaveSession(c.Request.Context(), raw, devinEmail)
	if err != nil {
		if errors.Is(err, service.ErrDeviMonInvalidSession) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(err.Error()))
			return
		}
		if errors.Is(err, service.ErrDeviMonDevinAlreadyBound) {
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Another stored ChatGPT session already serves that Devin account"))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not store the ChatGPT session: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not verify the ChatGPT session"))
		return
	}
	common.ApiSuccess(c, gin.H{"email": account.Email, "account_id": account.AccountID, "devin_email": account.DevinEmail})
}

// DeleteDeviMonAccount removes one row whose Devin account CPA no longer
// lists. It never touches CPA, so the Devin credential has to be gone first.
func DeleteDeviMonAccount(c *gin.Context) {
	var body struct {
		Email      string `json:"email"`
		DevinEmail string `json:"devin_email"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 ||
		strings.TrimSpace(body.DevinEmail) == "" || len(body.DevinEmail) > 254 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	if err := service.DeleteDeviMonAccount(c.Request.Context(), body.Email, body.DevinEmail); err != nil {
		switch {
		case errors.Is(err, service.ErrDeviMonDevinStillPresent):
			common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("The Devin account is still in CPA"))
		case errors.Is(err, service.ErrDeviMonAccountMissing):
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		default:
			logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not remove the account: %v", err))
			common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not remove the account"))
		}
		return
	}
	model.BumpSyncTopic(model.SyncTopicKeyRenewals)
	common.ApiSuccess(c, nil)
}

func SetDeviMonAccountRemark(c *gin.Context) {
	var body struct {
		Email string `json:"email"`
		model.DeviMonNoteUpdate
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 ||
		(body.Remark == nil && body.DevinCard == nil && body.ChatGPTCard == nil) ||
		(body.Remark != nil && common.Validate.Var(*body.Remark, "max=255") != nil) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	for _, card := range []*string{body.DevinCard, body.ChatGPTCard} {
		if card != nil && (strings.ContainsAny(*card, "\r\n") || common.Validate.Var(*card, "max=255") != nil) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
	}
	if err := model.UpdateDeviMonAccountNotes(c.Request.Context(), body.Email, body.DeviMonNoteUpdate); err != nil {
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to save"))
		return
	}
	common.ApiSuccess(c, nil)
}

func GetDeviMonAccounts(c *gin.Context) {
	accounts, err := service.GetDeviMonChatGPTAccounts(c.Request.Context())
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not list sign-ins: %v", err))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Could not load the account channels"))
		return
	}
	common.ApiSuccess(c, accounts)
}

// SetDeviMonAccountChannel switches one account between the CPA inventory and
// the gateway-stored ChatGPT sign-in.
func SetDeviMonAccountChannel(c *gin.Context) {
	var body struct {
		Email   string `json:"email"`
		Channel string `json:"channel"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	if err := service.SetDeviMonAccountChannel(c.Request.Context(), body.Email, body.Channel); err != nil {
		if errors.Is(err, service.ErrDeviMonChatGPTAccountMissing) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Sign in to ChatGPT before selecting that channel"))
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not switch account channel: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not change the subscription channel"))
		return
	}
	common.ApiSuccess(c, nil)
}

// ForgetDeviMonChatGPTAccount removes the stored sign-in.
func ForgetDeviMonChatGPTAccount(c *gin.Context) {
	var body struct {
		Email string `json:"email"`
	}
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, deviMonMaxRequestSize), &body); err != nil ||
		strings.TrimSpace(body.Email) == "" || len(body.Email) > 254 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid account"))
		return
	}
	if err := service.ForgetDeviMonChatGPTAccount(c.Request.Context(), body.Email); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("devin monitor: could not forget sign-in: %v", err))
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Could not remove the ChatGPT sign-in"))
		return
	}
	common.ApiSuccess(c, nil)
}
