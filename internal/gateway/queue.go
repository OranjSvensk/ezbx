// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"net/http"
	"sync/atomic"
)

// MaxModelRequestsLimit is the largest number of model requests the
// gateway can be told to run at once.
const MaxModelRequestsLimit = 64

// maxWaiting is how many model requests may wait for a turn. Past it the
// gateway answers 503 at once rather than holding more connections open.
const maxWaiting = 64

// queue lets at most a fixed number of model requests reach the engine at
// once. The rest wait their turn in arrival order (a freed slot goes to
// the longest-waiting sender on the channel) until a slot frees, the
// client leaves, or a change to airgap ends them. A nil queue lets
// everything through.
type queue struct {
	slots   chan struct{}
	waiting atomic.Int32
}

func newQueue(n int) *queue {
	if n <= 0 {
		return nil
	}
	return &queue{slots: make(chan struct{}, n)}
}

// queued reports whether a request waits for a turn: every POST except
// token counting, which is answered locally or is cheap for the engine.
// Model lists pass straight through.
func queued(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path != "/v1/messages/count_tokens"
}

// acquire waits for a slot. It reports full when too many requests are
// already waiting, and otherwise ctx's error when the wait ended without a
// slot. The caller calls release after a nil, nil result.
func (q *queue) acquire(ctx context.Context) (full bool, err error) {
	select {
	case q.slots <- struct{}{}:
		return false, nil
	default:
	}
	if q.waiting.Add(1) > maxWaiting {
		q.waiting.Add(-1)
		return true, nil
	}
	defer q.waiting.Add(-1)
	select {
	case q.slots <- struct{}{}:
		return false, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (q *queue) release() { <-q.slots }
