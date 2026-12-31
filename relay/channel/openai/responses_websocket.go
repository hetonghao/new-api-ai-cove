package openai

import (
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
)

// Each response.create has its own accumulator even when a connection is reused.
type ResponsesWebSocketUsageTracker struct {
	info      *relaycommon.RelayInfo
	usage     *service.ResponsesUsageAccumulator
	done      bool
	succeeded bool
}

func NewResponsesWebSocketUsageTracker(info *relaycommon.RelayInfo) *ResponsesWebSocketUsageTracker {
	info.StreamStatus = relaycommon.NewStreamStatus()
	info.StreamStatus.RequireTerminal()
	return &ResponsesWebSocketUsageTracker{info: info, usage: service.NewResponsesUsageAccumulator(info)}
}

func (t *ResponsesWebSocketUsageTracker) Observe(payload []byte) (bool, *dto.Usage, error) {
	if t.done {
		return false, nil, nil
	}
	var event dto.ResponsesStreamResponse
	if err := common.Unmarshal(payload, &event); err != nil {
		return false, nil, err
	}
	t.usage.Observe(&event, payload)
	if !event.IsTerminal() && event.Type != "error" && event.Type != "response.error" {
		return false, nil, nil
	}
	t.done = true
	t.succeeded = t.info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted)
	t.info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	return true, t.usage.Finish(), nil
}

func (t *ResponsesWebSocketUsageTracker) Succeeded() bool {
	return t != nil && t.done && t.succeeded
}
