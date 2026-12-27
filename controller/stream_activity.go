package controller

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// One entry per logical stream, including its pre-output retries. Keep no
// request identity, payload, channel, or user information.
var relayStreams streamActivity

type streamActivity struct {
	mu     sync.Mutex
	active map[*time.Time]struct{}
}

func (a *streamActivity) start(started time.Time) func() {
	a.mu.Lock()
	if a.active == nil {
		a.active = make(map[*time.Time]struct{})
	}
	a.active[&started] = struct{}{}
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		delete(a.active, &started)
		a.mu.Unlock()
	}
}

func (a *streamActivity) snapshot(now time.Time) (int, int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var oldest time.Duration
	for started := range a.active {
		oldest = max(oldest, now.Sub(*started))
	}
	return len(a.active), int64(oldest / time.Second)
}

func (a *streamActivity) writeSnapshot(path string, now time.Time) error {
	count, oldest := a.snapshot(now)
	f, err := os.CreateTemp(filepath.Dir(path), ".new-api-streams-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = fmt.Fprintf(f, "%d %d %d\n", now.Unix(), count, oldest)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// The node guard requests a one-shot check from inside the container. Use the
// app's actual connections, without an HTTP endpoint, credentials or inference.
func publishReleaseReadiness(directory string) {
	if os.Remove(filepath.Join(directory, "new-api-probe")) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := "unavailable\n"
	if model.DB != nil && common.RedisEnabled && common.RDB != nil {
		db, err := model.DB.DB()
		if err == nil && db.PingContext(ctx) == nil && common.RDB.Ping(ctx).Err() == nil {
			result = "ready\n"
		}
	}
	_ = os.WriteFile(filepath.Join(directory, "new-api-readiness"), []byte(result), 0o600)
}

// PublishRelayStreamActivity keeps the aggregate private to this container.
func PublishRelayStreamActivity() {
	for {
		_ = relayStreams.writeSnapshot("/dev/shm/new-api-streams", time.Now())
		for range 10 {
			publishReleaseReadiness("/dev/shm")
			time.Sleep(500 * time.Millisecond)
		}
	}
}
