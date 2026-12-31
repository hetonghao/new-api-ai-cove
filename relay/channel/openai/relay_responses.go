package openai

import (
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

// Only a fully decoded response can establish a terminal status. A response
// may carry both a cancellation status and a typed upstream error.
func decodeResponsesResponse(info *relaycommon.RelayInfo, statusCode int, body []byte) (*dto.OpenAIResponsesResponse, *types.NewAPIError) {
	var response dto.OpenAIResponsesResponse
	if err := common.Unmarshal(body, &response); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if upstream := response.GetOpenAIError(); upstream != nil && upstream.Type != "" {
		return &response, types.WithOpenAIError(*upstream, statusCode)
	}
	service.ObserveResponsesJSON(info, &response, body)
	return &response, nil
}

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	responsesResponse, apiErr := decodeResponsesResponse(info, resp.StatusCode, responseBody)
	if apiErr != nil {
		return nil, apiErr
	}
	responseBody = rewriteSGLangResponsesCreatedAt(info, responseBody, "created_at", responsesResponse.CreatedAt)

	// 写入新的 response body
	service.IOCopyBytesGracefully(c, resp, responseBody)

	if relaycommon.IsDeepSeekReasoningRelay(info, info.OriginModelName) {
		relaycommon.SaveDeepSeekHistory(c, responsesResponse.ID, responsesResponse.Output)
	}

	return info.Generation.Usage, nil
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid response or response body"))
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	accumulator := service.NewResponsesUsageAccumulator(info)
	captureDeepSeek := relaycommon.IsDeepSeekReasoningRelay(info, info.OriginModelName)
	var lastSequence *int
	var writeFailed bool

	retryErr, _, _ := scanResponsesStream(c, resp, info, func(data string, sr *helper.StreamResult) {

		// 检查当前数据是否包含 completed 状态和 usage 信息
		streamResponse, err := accumulator.Decode(data)
		if err != nil {
			logger.LogError(c, common.LogText("failed to unmarshal stream response: %s", err.Error()))
			sr.Error(err)
			return
		}
		if streamResponse.Response != nil {
			data = string(rewriteSGLangResponsesCreatedAt(info, []byte(data), "response.created_at", streamResponse.Response.CreatedAt))
		}
		if captureDeepSeek && streamResponse.Response != nil &&
			(streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") {
			relaycommon.SaveDeepSeekHistory(c, streamResponse.Response.ID, streamResponse.Response.Output)
		}
		if err := helper.ResponseChunkData(c, *streamResponse, data); err != nil {
			writeFailed = true
			sr.Stop(err)
			return
		}
		if streamResponse.SequenceNumber != nil {
			lastSequence = streamResponse.SequenceNumber
		}
		if (streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") &&
			streamResponse.Response != nil && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
			sr.Done()
		}
	})

	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	info.StreamStatus.RequireTerminal()
	if retryErr != nil {
		return nil, retryErr
	}
	if !writeFailed && c.Request.Context().Err() == nil && info.StreamStatus.ResponseOutcome() == "" {
		switch info.StreamStatus.EndReason {
		case relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonTimeout,
			relaycommon.StreamEndReasonEOF, relaycommon.StreamEndReasonDone, relaycommon.StreamEndReasonPanic:
			if err := writeResponsesInterruption(c, lastSequence); err != nil {
				logger.LogError(c, common.LogText("failed to send stream interruption event: %s", err.Error()))
			}
		}
	}
	return accumulator.Finish(), nil
}

// 仅通知下游，保留上游的结束原因和已统计用量，避免重放已输出的内容。
func writeResponsesInterruption(c *gin.Context, lastSequence *int) error {
	event := dto.ResponsesStreamResponse{
		Type: "error", Code: "stream_interrupted",
		Message: "The response stream ended before completion.",
	}
	if id := c.GetString(common.RequestIdKey); id != "" {
		event.Message = common.MessageWithRequestId(event.Message, id)
	}
	if lastSequence != nil {
		event.SequenceNumber = common.GetPointer(*lastSequence + 1)
	}
	data, err := common.Marshal(event)
	if err != nil {
		return err
	}
	return helper.ResponseChunkData(c, event, string(data))
}

func rewriteSGLangResponsesCreatedAt(info *relaycommon.RelayInfo, payload []byte, path string, createdAt dto.IntValue) []byte {
	if info.GetChannelType() != constant.ChannelTypeSGLang {
		return payload
	}
	if !ojson.GetBytes(payload, path).Exists() {
		return payload
	}
	patched, err := ojson.SetBytes(payload, path, int(createdAt))
	if err != nil {
		return payload
	}
	return patched
}
