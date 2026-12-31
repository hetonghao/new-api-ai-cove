package controller

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

func runResponsesWebSocketSession(baseCtx *gin.Context, clientConn *websocket.Conn, clientCodec *responsesWebSocketPrivateCodec, observability *responsesWebSocketObservability) error {
	baseCtx.Set(responsesWebSocketObservabilityKey, observability)
	connectionStarted := time.Now()
	var clientWriteBudget helper.StreamWriteBudget
	sessionCtx, cancel := context.WithCancel(baseCtx.Request.Context())
	defer cancel()
	var (
		upstreamConn      *websocket.Conn
		upstreamFrames    <-chan responsesWebSocketFrame
		pinnedCtx         *gin.Context
		pinnedChannel     *model.Channel
		sessionModel      string
		active            *responsesWebSocketRequestState
		endStream         func()
		activePayload     []byte
		logicalAttempts   int
		attemptedChannels map[int]bool
		capacityEvidence  string
		cleanupReason     = responsesWebSocketCleanupSessionClosed
	)
	var pluginWriteErr error
	startPluginReply := func(s *responsesWebSocketRequestState) {
		s.pluginReply = requestplugin.ResponsesSocket(s.ctx, s.info, func(data []byte) {
			if pluginWriteErr == nil {
				pluginWriteErr = writeResponsesWebSocketClientMessage(clientConn, clientCodec, websocket.TextMessage, data, &clientWriteBudget)
			}
		})
	}
	defer func() {
		if endStream != nil {
			endStream()
		}
		if active != nil && cleanupReason == responsesWebSocketCleanupClientDisconnected {
			observability.markFailure(responsesWebSocketFailureCode(cleanupReason))
		}
		cleanupResponsesWebSocketSession(&active, &upstreamConn, cleanupReason)
		observability.markCleanup()
		observability.log(baseCtx, "cleanup")
	}()

	drainState := responsesWebSocketDrain.Load()
	drainCh := drainState.notify
	drainReason := responsesWebSocketDrainReason
	if drainState.draining.Load() {
		_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
		return nil
	}

	// A disabled or deleted pinned channel drains this session the same way a
	// release does: the active response finishes, then the client gets 1012 so
	// Turbo reconnects transparently instead of surfacing a hard failure.
	channelDrain := newResponsesWebSocketChannelDrain()
	channelDraining := false
	defer channelDrain.bind(nil)

	clientFrames := startResponsesWebSocketReader(clientConn, sessionCtx.Done(), clientCodec, observability, false)

	for {
		// A cancelled deploy can reopen a busy session. A disabled channel
		// still closes after its last response, independent of the deploy.
		if current := responsesWebSocketDrain.Load(); current != drainState && !channelDraining {
			drainState = current
			drainCh = current.notify
		}
		// End a completed turn before waiting for the next message. A retry
		// that replaces active keeps the original start time.
		if active == nil && endStream != nil {
			endStream()
			endStream = nil
		}
		select {
		case <-drainCh:
			if !channelDraining && drainState != responsesWebSocketDrain.Load() {
				continue
			}
			drainCh = nil
			if active == nil {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}
		case reason := <-channelDrain.notify:
			channelDraining = true
			drainReason = reason
			if active == nil {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}
		case frame, ok := <-clientFrames:
			draining := channelDraining || responsesWebSocketDrain.Load().draining.Load()
			if !ok {
				cleanupReason = responsesWebSocketCleanupClientDisconnected
				return nil
			}
			if draining && active == nil {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}
			if frame.controlType == websocket.PongMessage {
				if err := writeResponsesWebSocketControl(clientConn, websocket.PongMessage, frame.payload); err != nil {
					cleanupReason = responsesWebSocketCleanupClientDisconnected
					return err
				}
				continue
			}
			if frame.err != nil {
				if isResponsesWebSocketClientDisconnectError(frame.err) {
					cleanupReason = responsesWebSocketCleanupClientDisconnected
				}
				var protocolErr *responsesWebSocketPrivateProtocolError
				if errors.As(frame.err, &protocolErr) {
					_ = writeResponsesWebSocketClose(clientConn, protocolErr.CloseCode(), protocolErr.Error())
				}
				propagateResponsesWebSocketClose(upstreamConn, frame.err)
				if isNormalResponsesWebSocketClose(frame.err) {
					return nil
				}
				return frame.err
			}
			if frame.messageType != websocket.TextMessage {
				apiErr := types.NewErrorWithStatusCode(errors.New("Responses WebSocket 仅接受 JSON 文本事件"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
				_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, apiErr)
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseUnsupportedData, apiErr.Error())
				return apiErr
			}

			eventType, err := responsesWebSocketEventType(frame.payload)
			if err != nil {
				apiErr := types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
				_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, apiErr)
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInvalidFramePayloadData, apiErr.Error())
				return apiErr
			}
			if responsesWebSocketDrain.Load().shouldRejectNewResponse(active, eventType) {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}
			if draining && (active == nil || eventType != "response.cancel") {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}

			if eventType == "response.create" {
				if active != nil {
					apiErr := types.NewErrorWithStatusCode(errors.New("上一条 response.create 尚未结束，不支持并发创建"), types.ErrorCodeInvalidRequest, http.StatusConflict, types.ErrOptionWithSkipRetry())
					if err := writeResponsesWebSocketError(clientConn, clientCodec, active.ctx, apiErr); err != nil {
						cleanupReason = responsesWebSocketCleanupClientDisconnected
						return err
					}
					continue
				}

				// The upstream pins model, channel, and response state per connection.
				// A stateless model switch can rebuild before submission; a stateful one
				// must ask Codex to resend the complete context.
				explicitModel := strings.TrimSpace(gjson.GetBytes(frame.payload, "model").String())
				previousResponseID := strings.TrimSpace(gjson.GetBytes(frame.payload, "previous_response_id").String())
				if upstreamConn != nil && explicitModel != "" && explicitModel != sessionModel {
					if previousResponseID != "" {
						if err := writeResponsesWebSocketStateMissing(clientConn, clientCodec, baseCtx); err != nil {
							cleanupReason = responsesWebSocketCleanupClientDisconnected
							return err
						}
						continue
					}
					_ = upstreamConn.Close()
					upstreamConn = nil
					upstreamFrames = nil
					pinnedCtx = nil
					pinnedChannel = nil
					channelDrain.bind(nil)
					sessionModel = ""
				}
				observability.acceptResponseCreate()
				endStream = relayStreams.start(time.Now())
				activePayload = append(activePayload[:0], frame.payload...)
				logicalAttempts = 0
				attemptedChannels = make(map[int]bool)
				capacityEvidence = ""

				var outgoing []byte
				var state *responsesWebSocketRequestState
				turnBase := baseCtx
				if upstreamConn != nil {
					turnBase = pinnedCtx
				}
				turn := turnBase.Copy()
				service.ClearChannelAffinityFailedKeys(turn)
				turn.Set(common.TurboWireZstdKey, frame.zstd)
				if upstreamConn == nil {
					var connectMs int64
					state, outgoing, upstreamConn, pinnedChannel, connectMs, err = prepareFirstResponsesWebSocketRequest(turn, frame.payload, connectionStarted)
					if err == nil {
						observability.upstreamDial(common.GetContextKeyString(state.ctx, common.ResponsesWebSocketUpstreamTraceKey))
						pinnedCtx = state.ctx
						sessionModel = state.info.OriginModelName
						channelDrain.bind(pinnedChannel)
						common.SetContextKey(state.ctx, constant.ContextKeyWebSocketUpstreamConnectMs, connectMs)
					}
				} else {
					state, outgoing, err = preparePinnedResponsesWebSocketRequest(turn, frame.payload, sessionModel, pinnedChannel)
				}
				if err != nil {
					observability.markFailure("response_create_prepare_failed")
					apiErr := asResponsesWebSocketAPIError(err)
					errorCtx := baseCtx
					if state != nil && state.ctx != nil {
						errorCtx = state.ctx
					}
					_ = writeResponsesWebSocketError(clientConn, clientCodec, errorCtx, apiErr)
					if apiErr.GetErrorCode() == types.ErrorCodeRequestRejected || apiErr.GetErrorCode() == types.ErrorCodeRequestPluginFailed {
						continue
					}
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseTryAgainLater, service.PublicRelayError(errorCtx, apiErr).Error())
					return err
				}

				if clientCodec != nil && common.TurboImageDecision(state.ctx) != "" {
					receipt, _ := common.Marshal(map[string]string{"type": "ai_cove.image_receipt", "request_id": state.ctx.GetString(common.RequestIdKey)})
					if err := writeResponsesWebSocketClientMessage(clientConn, clientCodec, websocket.TextMessage, receipt, &clientWriteBudget); err != nil {
						failPreparedResponsesWebSocketRequest(state, pinnedChannel, types.NewError(err, types.ErrorCodeDoRequestFailed))
						return err
					}
				}
				active = state
				logicalAttempts = state.logicalAttempts
				for _, rawChannelID := range state.ctx.GetStringSlice("use_channel") {
					if channelID, parseErr := strconv.Atoi(rawChannelID); parseErr == nil {
						attemptedChannels[channelID] = true
					}
				}
				if err := writeResponsesWebSocketMessage(upstreamConn, websocket.TextMessage, outgoing); err != nil {
					common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, "upstream write failed")
					failResponsesWebSocketRequest(active, pinnedChannel, "upstream write failed")
					active = nil
					_ = writeResponsesWebSocketError(clientConn, clientCodec, state.ctx, types.NewError(err, types.ErrorCodeDoRequestFailed))
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, "upstream write failed")
					return err
				}
				observability.commitUpstreamRequest()
				startPluginReply(state)

				if upstreamFrames == nil {
					upstreamFrames = startResponsesWebSocketReader(upstreamConn, sessionCtx.Done(), nil, observability, true)
				}
				continue
			}

			if upstreamConn == nil {
				apiErr := types.NewErrorWithStatusCode(errors.New("首个 WebSocket 事件必须是 response.create"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
				_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, apiErr)
				_ = writeResponsesWebSocketClose(clientConn, websocket.ClosePolicyViolation, apiErr.Error())
				return apiErr
			}
			if active == nil {
				apiErr := types.NewErrorWithStatusCode(errors.New("当前没有活动的 response.create，请先创建响应"), types.ErrorCodeInvalidRequest, http.StatusConflict, types.ErrOptionWithSkipRetry())
				if err := writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, apiErr); err != nil {
					return err
				}
				continue
			}
			if eventType == "response.cancel" {
				active.cancelRequested = true
			}
			active.replayDisallowed = true
			if err := writeResponsesWebSocketMessage(upstreamConn, websocket.TextMessage, frame.payload); err != nil {
				if active != nil {
					common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, responsesWebSocketCleanupUpstreamWriteFailed)
				}
				cleanupReason = responsesWebSocketCleanupUpstreamWriteFailed
				return err
			}

		case frame, ok := <-upstreamFrames:
			// Admission may change while this goroutine is waiting in select.
			draining := channelDraining || responsesWebSocketDrain.Load().draining.Load()
			if !ok {
				cleanupReason = responsesWebSocketCleanupUpstreamDisconnected
				return errors.New("upstream websocket closed")
			}
			observability.upstreamQueue.dequeue(len(frame.payload))
			if draining && active == nil {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}
			if frame.controlType == websocket.PongMessage {
				if err := writeResponsesWebSocketControl(upstreamConn, websocket.PongMessage, frame.payload); err != nil {
					cleanupReason = responsesWebSocketCleanupUpstreamWriteFailed
					return err
				}
				continue
			}
			if frame.err != nil {
				if active == nil {
					observability.markFailure("upstream_disconnected")
					propagateResponsesWebSocketClose(clientConn, frame.err)
					return nil
				}
				if draining {
					common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, drainReason)
					failPreparedResponsesWebSocketRequest(active, pinnedChannel, nil)
					refundResponsesWebSocketBillingIfPending(baseCtx, active.info.Billing)
					active = nil
					activePayload = nil
					logicalAttempts = 0
					attemptedChannels = nil
					capacityEvidence = ""
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
					return nil
				}
				capacityCode, capacityRejected := responsesWebSocketCapacityCode(frame.err)
				if capacityRejected {
					capacityEvidence = mergeResponsesWebSocketCapacityCode(capacityEvidence, capacityCode)
				}
				preOutputSwitchErr := responsesWebSocketPreOutputSwitchError(frame.err, capacityRejected, capacityCode)
				canSwitchPreOutput := preOutputSwitchErr != nil &&
					responsesWebSocketCanSwitchPreOutput(active, activePayload, draining, logicalAttempts, sessionCtx.Err(), baseCtx.Request.Context().Err()) &&
					(capacityRejected || service.ShouldRetryRelayError(active.ctx, preOutputSwitchErr, common.RetryTimes-logicalAttempts+1))
				var retryParam *service.RetryParam
				excludedRetryChannels := map[int]bool(nil)
				if canSwitchPreOutput {
					excludedRetryChannels = make(map[int]bool, len(attemptedChannels)+1)
					for channelID := range attemptedChannels {
						excludedRetryChannels[channelID] = true
					}
					if pinnedChannel != nil {
						excludedRetryChannels[pinnedChannel.Id] = true
					}
					retryParam = &service.RetryParam{
						Ctx:                active.ctx,
						TokenGroup:         active.info.TokenGroup,
						ModelName:          active.info.OriginModelName,
						RequestPath:        baseCtx.Request.URL.Path,
						RequireWebSockets:  true,
						ExcludedChannelIDs: excludedRetryChannels,
						TriedChannelIDs:    make(map[int]bool, len(attemptedChannels)),
						Retry:              common.GetPointer(logicalAttempts),
					}
					for channelID := range attemptedChannels {
						retryParam.TriedChannelIDs[channelID] = true
					}
					if pinnedChannel != nil {
						retryParam.RecordChannel(pinnedChannel)
					}
					if !capacityRejected {
						nextChannel, _, nextErr := service.CacheGetRandomSatisfiedChannel(retryParam)
						if nextChannel == nil || nextErr != nil {
							canSwitchPreOutput = false
						}
					}
				}
				if canSwitchPreOutput {
					recordErr := preOutputSwitchErr
					if !capacityRejected {
						common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, "upstream disconnected")
						recordErr = types.NewError(errors.New("upstream disconnected"), types.ErrorCodeDoRequestFailed)
					}
					recordResponsesWebSocketRetryFailure(active, pinnedChannel, recordErr)
					if pinnedChannel != nil {
						service.RecordChannelAffinityKeyFailure(active.ctx, pinnedChannel.Id)
					}
					oldState := active
					oldPayload := append([]byte(nil), activePayload...)
					oldAttempts := logicalAttempts
					oldBilling := oldState.info.Billing
					oldRateLimit := oldState.rateLimit
					_ = upstreamConn.Close()
					upstreamConn = nil
					upstreamFrames = nil
					retryCtx := baseCtx.Copy()
					service.CopyChannelAffinityForRetry(retryCtx, oldState.ctx)
					retryCtx.Set(common.TurboWireZstdKey, oldState.ctx.GetBool(common.TurboWireZstdKey))
					retryState, retryOutgoing, retryConn, retryChannel, connectMs, retryErr := prepareFirstResponsesWebSocketRequestWithBilling(retryCtx, oldPayload, connectionStarted, oldBilling, oldRateLimit, oldState.info, retryParam, excludedRetryChannels, oldAttempts, oldState.ctx.GetStringSlice("use_channel"), false)
					if retryErr == nil {
						active = retryState
						logicalAttempts = retryState.logicalAttempts
						pinnedCtx = retryState.ctx
						pinnedChannel = retryChannel
						channelDrain.bind(pinnedChannel)
						for _, rawChannelID := range retryState.ctx.GetStringSlice("use_channel") {
							if channelID, parseErr := strconv.Atoi(rawChannelID); parseErr == nil {
								attemptedChannels[channelID] = true
							}
						}
						sessionModel = retryState.info.OriginModelName
						upstreamConn = retryConn
						observability.upstreamDial(common.GetContextKeyString(retryState.ctx, common.ResponsesWebSocketUpstreamTraceKey))
						common.SetContextKey(retryState.ctx, constant.ContextKeyWebSocketUpstreamConnectMs, connectMs)
						if err := writeResponsesWebSocketMessage(upstreamConn, websocket.TextMessage, retryOutgoing); err != nil {
							common.SetContextKey(retryState.ctx, constant.ContextKeyWebSocketCloseReason, "upstream write failed")
							failResponsesWebSocketRequest(retryState, retryChannel, "upstream write failed")
							refundResponsesWebSocketBillingIfPending(baseCtx, oldBilling)
							active = nil
							activePayload = nil
							logicalAttempts = 0
							attemptedChannels = nil
							clientErr, closeReason := responsesWebSocketPreOutputSwitchClientError(capacityEvidence, nil)
							_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, clientErr)
							_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInternalServerErr, closeReason)
							return err
						}
						observability.commitUpstreamRequest()
						common.CleanupBodyStorage(oldState.ctx)
						startPluginReply(retryState)
						upstreamFrames = startResponsesWebSocketReader(upstreamConn, sessionCtx.Done(), nil, observability, true)
						continue
					}

					active = nil
					activePayload = nil
					logicalAttempts = 0
					attemptedChannels = nil
					refundResponsesWebSocketBillingIfPending(baseCtx, oldBilling)
					finalErr, closeReason := responsesWebSocketPreOutputSwitchClientError(capacityEvidence, retryErr)
					_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, finalErr)
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInternalServerErr, closeReason)
					return finalErr
				}
				if capacityRejected && !active.cancelRequested {
					capacityErr := newResponsesWebSocketCapacityError(capacityCode)
					common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, "capacity rejected")
					failPreparedResponsesWebSocketRequest(active, pinnedChannel, capacityErr)
					active = nil
					activePayload = nil
					logicalAttempts = 0
					attemptedChannels = nil
					capacityEvidence = ""
					_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, capacityErr)
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInternalServerErr, "upstream capacity rejected")
					return frame.err
				}
				observability.markFailure("upstream_disconnected")
				common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, "upstream disconnected")
				finalCapacityCode := ""
				if !active.applicationOutputSeen && !active.cancelRequested {
					finalCapacityCode = capacityEvidence
				}
				failResponsesWebSocketRequest(active, responsesWebSocketFailureChannel(pinnedChannel, frame.err), "upstream disconnected")
				active = nil
				activePayload = nil
				logicalAttempts = 0
				attemptedChannels = nil
				capacityEvidence = ""
				if finalCapacityCode != "" {
					capacityErr := newResponsesWebSocketCapacityError(finalCapacityCode)
					_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, capacityErr)
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInternalServerErr, "upstream capacity rejected")
					return frame.err
				}
				if !isNormalResponsesWebSocketClose(frame.err) {
					fallbackErr := types.NewError(errors.New("upstream websocket disconnected"), types.ErrorCodeDoRequestFailed)
					finalErr := responsesWebSocketCapacityFallbackError(finalCapacityCode, fallbackErr)
					_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, finalErr)
				}
				propagateResponsesWebSocketClose(clientConn, frame.err)
				if isNormalResponsesWebSocketClose(frame.err) {
					return nil
				}
				return frame.err
			}

			terminal := false
			terminalActive := false
			var usage *dto.Usage
			if active != nil && active.logicalAttempts > 1 && responsesWebSocketEventIsPreOutputState(frame.payload) {
				// A retry attempt has already established upstream response state;
				// only the first attempt may use a later capacity sideband to retry.
				active.replayDisallowed = true
			}
			if active != nil && capacityEvidence != "" && responsesWebSocketTerminalErrorEvent(frame.payload) &&
				!active.applicationOutputSeen && !active.cancelRequested && !responsesWebSocketEventHasApplicationOutput(frame.payload) {
				capacityErr := newResponsesWebSocketCapacityError(capacityEvidence)
				common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, "capacity rejected")
				failPreparedResponsesWebSocketRequest(active, pinnedChannel, capacityErr)
				active = nil
				activePayload = nil
				logicalAttempts = 0
				attemptedChannels = nil
				capacityEvidence = ""
				_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, capacityErr)
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInternalServerErr, "upstream capacity rejected")
				return nil
			}
			framesToForward := []responsesWebSocketFrame{{messageType: frame.messageType, payload: frame.payload}}
			if active != nil {
				if responsesWebSocketEventAllowsCapacityRetry(frame.payload) && !active.applicationOutputSeen &&
					len(active.pendingFrames) < responsesWebSocketPendingFrameMax &&
					active.pendingBytes+len(frame.payload) <= responsesWebSocketPendingBytesMax {
					active.pendingFrames = append(active.pendingFrames, framesToForward[0])
					active.pendingBytes += len(frame.payload)
					framesToForward = nil
				} else {
					active.applicationOutputSeen = true
					framesToForward = append(append([]responsesWebSocketFrame(nil), active.pendingFrames...), framesToForward...)
					active.pendingFrames = nil
					active.pendingBytes = 0
				}
				if active.info.IsFirstResponsePending() && responsesWebSocketEventHasApplicationOutput(frame.payload) {
					active.info.SetFirstResponseTime()
					common.SetContextKey(active.ctx, constant.ContextKeyWebSocketFirstOutputMs, active.info.FirstResponseTime.Sub(active.info.StartTime).Milliseconds())
				}
				var observeErr error
				terminal, usage, observeErr = active.tracker.Observe(frame.payload)
				terminalActive = terminal
				if observeErr != nil {
					common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCloseReason, "invalid upstream event")
					failResponsesWebSocketRequest(active, pinnedChannel, "invalid upstream event")
					active = nil
					_ = writeResponsesWebSocketError(clientConn, clientCodec, baseCtx, types.NewError(observeErr, types.ErrorCodeBadResponseBody))
					_ = writeResponsesWebSocketClose(clientConn, websocket.CloseInvalidFramePayloadData, "invalid upstream event")
					return observeErr
				}
			}
			if active != nil && active.pluginReply != nil {
				var terminalPayload []byte
				for i, f := range framesToForward {
					if id := gjson.GetBytes(f.payload, "response.id").String(); id != "" {
						active.pluginResponseID = id
					}
					if terminal && i == len(framesToForward)-1 {
						terminalPayload = active.pluginReply.Terminal(f.payload)
					} else {
						active.pluginReply.Event(f.payload)
					}
				}
				if pluginWriteErr != nil {
					cleanupReason = responsesWebSocketCleanupClientDisconnected
					return pluginWriteErr
				}
				framesToForward = nil
				if stop := active.pluginReply.Stopped(); stop != nil {
					if terminal {
						clientErr := stop.ToOpenAIError()
						clientErr.Message = common.MessageWithRequestId(clientErr.Message, active.ctx.GetString(common.RequestIdKey))
						terminalPayload, _ = common.Marshal(gin.H{"type": "error", "status": stop.StatusCode, "error": clientErr, "response_id": active.pluginResponseID})
					} else if !active.cancelRequested {
						active.cancelRequested = true
						body, _ := common.Marshal(gin.H{"type": "response.cancel", "response_id": active.pluginResponseID})
						if err := writeResponsesWebSocketMessage(upstreamConn, websocket.TextMessage, body); err != nil {
							return err
						}
					}
				}
				if terminalPayload != nil {
					framesToForward = []responsesWebSocketFrame{{messageType: websocket.TextMessage, payload: terminalPayload}}
				}
			}
			if terminal && active != nil {
				observability.markTerminal()
				common.SetContextKey(active.ctx, constant.ContextKeyWebSocketCompleteMs, time.Since(active.info.StartTime).Milliseconds())
				requestplugin.Report(active.ctx, types.RelayFormatOpenAIResponses, active.info, nil, active.pluginReply.Stopped())
				common.CleanupBodyStorage(active.ctx)
				relay.ConsumeResponsesQuota(active.ctx, active.info, usage)
				if active.tracker.Succeeded() {
					active.rateLimit.RecordSuccess()
				}
				if pinnedChannel != nil {
					service.RecordChannelAffinity(active.ctx, pinnedChannel.Id)
				}
				active = nil
				activePayload = nil
				logicalAttempts = 0
				attemptedChannels = nil
				capacityEvidence = ""
			}
			for _, frameToForward := range framesToForward {
				if err := writeResponsesWebSocketClientMessage(clientConn, clientCodec, frameToForward.messageType, frameToForward.payload, &clientWriteBudget); err != nil {
					cleanupReason = responsesWebSocketCleanupClientDisconnected
					return err
				}
			}
			if terminalActive && (channelDraining || responsesWebSocketDrain.Load().draining.Load()) {
				_ = writeResponsesWebSocketClose(clientConn, websocket.CloseServiceRestart, drainReason)
				return nil
			}
		}
	}
}

func responsesWebSocketCanSwitchPreOutput(active *responsesWebSocketRequestState, payload []byte, draining bool, logicalAttempts int, sessionErr, requestErr error) bool {
	return active != nil &&
		!draining &&
		!active.applicationOutputSeen &&
		!active.cancelRequested &&
		!active.replayDisallowed &&
		strings.TrimSpace(gjson.GetBytes(payload, "previous_response_id").String()) == "" &&
		!responsesWebSocketHasSpecificChannel(active.ctx) &&
		logicalAttempts <= common.RetryTimes &&
		sessionErr == nil &&
		requestErr == nil
}

func responsesWebSocketPreOutputSwitchError(err error, capacityRejected bool, capacityCode string) *types.NewAPIError {
	if capacityRejected {
		return newResponsesWebSocketCapacityError(capacityCode)
	}
	if err == nil || isNormalResponsesWebSocketClose(err) {
		return nil
	}
	return types.NewError(errors.New("upstream websocket disconnected"), types.ErrorCodeDoRequestFailed)
}

func responsesWebSocketPreOutputSwitchClientError(capacityEvidence string, retryErr error) (*types.NewAPIError, string) {
	if capacityEvidence != "" {
		var retryAPIError *types.NewAPIError
		if retryErr != nil {
			retryAPIError = asResponsesWebSocketAPIError(retryErr)
		}
		return responsesWebSocketCapacityFallbackError(capacityEvidence, retryAPIError), "upstream capacity rejected"
	}
	if retryErr != nil {
		retryAPIError := asResponsesWebSocketAPIError(retryErr)
		if responsesWebSocketIsClientRequestError(retryAPIError) {
			return retryAPIError, retryAPIError.Error()
		}
	}
	return types.NewError(errors.New("upstream websocket disconnected"), types.ErrorCodeDoRequestFailed), "upstream websocket disconnected"
}
