package controller

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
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

// PublishRelayStreamActivity is a container-only, best-effort diagnostic.
// A missing or stale snapshot is treated as unknown by the release supervisor.
func PublishRelayStreamActivity() {
	for {
		_ = relayStreams.writeSnapshot("/dev/shm/new-api-streams", time.Now())
		time.Sleep(5 * time.Second)
	}
}
