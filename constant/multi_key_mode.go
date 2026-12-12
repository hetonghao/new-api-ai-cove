package constant

type MultiKeyMode string

const (
	MultiKeyModeWeighted MultiKeyMode = "weighted"
	MultiKeyModeRandom   MultiKeyMode = "random"  // 随机
	MultiKeyModePolling  MultiKeyMode = "polling" // 轮询
)
