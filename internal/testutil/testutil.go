// Package testutil provides shared deterministic helpers for backend unit tests.
package testutil

import (
	"math/rand/v2"
	"testing"
	"time"
)

// Payload returns n deterministic pseudo-random bytes derived from seed.
func Payload(n int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

// WaitTask polls fetch every 10ms for up to 30s until a task reaches a
// terminal status, failing tb if the final status differs from wantStatus or
// the timeout elapses.
func WaitTask[T any](tb testing.TB, id, wantStatus string, fetch func() (task T, status, errMsg string, err error)) T {
	tb.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		task, status, errMsg, err := fetch()
		if err != nil {
			tb.Fatalf("get task %s: %v", id, err)
		}
		switch status {
		case "succeeded", "failed", "cancelled": //nolint:misspell // Matches store.TaskStatusCancelled.
			if status != wantStatus {
				tb.Fatalf("task %s ended %s, want %s: %s", id, status, wantStatus, errMsg)
			}
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	tb.Fatalf("task %s did not finish", id)
	var zero T
	return zero
}
