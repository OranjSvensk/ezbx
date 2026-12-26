// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// queueEnv is a gateway limited to one model request at a time, in front
// of an engine that holds every POST until the test releases it.
type queueEnv struct {
	g       *Gateway
	srv     *httptest.Server
	logs    *syncBuffer
	active  atomic.Int32
	most    atomic.Int32
	posts   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func newQueueEnv(t *testing.T, limit int) *queueEnv {
	t.Helper()
	env := &queueEnv{logs: &syncBuffer{}, started: make(chan struct{}, 8), release: make(chan struct{})}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.Method != http.MethodPost {
			io.WriteString(w, `{"object":"list","data":[{"id":"big-model"}]}`)
			return
		}
		env.posts.Add(1)
		n := env.active.Add(1)
		defer env.active.Add(-1)
		for {
			m := env.most.Load()
			if n <= m || env.most.CompareAndSwap(m, n) {
				break
			}
		}
		env.started <- struct{}{}
		select {
		case <-env.release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`)
	}))
	t.Cleanup(engine.Close)
	g, err := New(Config{Upstream: engine.URL, EngineID: "openai", Log: env.logs, MaxModelRequests: limit})
	if err != nil {
		t.Fatal(err)
	}
	env.g = g
	env.srv = httptest.NewServer(g)
	t.Cleanup(env.srv.Close)
	return env
}

func (env *queueEnv) post(ctx context.Context, path string) (*http.Response, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, env.srv.URL+path, strings.NewReader(`{"model":"big-model"}`))
	return http.DefaultClient.Do(req)
}

// waitUntil polls until cond holds, for requests whose effect lands on
// another goroutine (a request waiting, a log line written).
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("timed out waiting for " + what)
}

func (env *queueEnv) entries(t *testing.T) []entry {
	t.Helper()
	var out []entry
	for _, l := range strings.Split(strings.TrimSpace(env.logs.String()), "\n") {
		if l == "" {
			continue
		}
		var e entry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("log line is not JSON: %q", l)
		}
		out = append(out, e)
	}
	return out
}

func TestQueuedRequests(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/v1/chat/completions", true},
		{http.MethodPost, "/v1/responses", true},
		{http.MethodPost, "/v1/messages", true},
		{http.MethodPost, "/v1/embeddings", true},
		{http.MethodPost, "/v1/messages/count_tokens", false},
		{http.MethodGet, "/v1/models", false},
		{http.MethodHead, "/v1/models", false},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		if got := queued(r); got != c.want {
			t.Errorf("%s %s: queued %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

func TestQueueLimitIsChecked(t *testing.T) {
	for _, n := range []int{-1, MaxModelRequestsLimit + 1} {
		if _, err := New(Config{Upstream: "http://127.0.0.1:18080", MaxModelRequests: n}); err == nil {
			t.Errorf("%d was accepted", n)
		}
	}
	for _, n := range []int{0, 1, MaxModelRequestsLimit} {
		g, err := New(Config{Upstream: "http://127.0.0.1:18080", MaxModelRequests: n})
		if err != nil {
			t.Errorf("%d: %v", n, err)
			continue
		}
		if (g.queue == nil) != (n == 0) {
			t.Errorf("%d: queue %v", n, g.queue)
		}
		if n > 0 && cap(g.queue.slots) != n {
			t.Errorf("%d: %d slots", n, cap(g.queue.slots))
		}
	}
}

func TestQueueWaitingLimit(t *testing.T) {
	q := newQueue(1)
	q.slots <- struct{}{} // the only slot is taken
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q.waiting.Store(maxWaiting - 1)
	if full, err := q.acquire(ctx); full || err == nil {
		t.Errorf("with room for one more waiting: full %v, err %v", full, err)
	}
	q.waiting.Store(maxWaiting)
	if full, err := q.acquire(ctx); !full || err != nil {
		t.Errorf("with no room: full %v, err %v", full, err)
	}
	if q.waiting.Load() != maxWaiting {
		t.Errorf("waiting count changed to %d", q.waiting.Load())
	}
	q.release()
	q.waiting.Store(0)
	if full, err := q.acquire(ctx); full || err != nil {
		t.Errorf("a free slot: full %v, err %v", full, err)
	}
}

func TestOneModelRequestAtATime(t *testing.T) {
	env := newQueueEnv(t, 1)
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range status {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp, err := env.post(context.Background(), "/v1/chat/completions")
			if err != nil {
				t.Error(err)
				return
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			status[i] = resp.StatusCode
		}(i)
		if i == 0 {
			<-env.started
		}
	}
	waitUntil(t, "the second request to wait", func() bool { return env.g.queue.waiting.Load() == 1 })
	// While the slot is taken, the model list still passes.
	resp, err := http.Get(env.srv.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("model list while the queue was full: %d", resp.StatusCode)
	}
	time.Sleep(50 * time.Millisecond)
	if env.posts.Load() != 1 {
		t.Fatalf("the engine had %d requests while one slot was taken", env.posts.Load())
	}
	close(env.release)
	wg.Wait()
	if status[0] != 200 || status[1] != 200 {
		t.Errorf("statuses %v", status)
	}
	if env.most.Load() != 1 {
		t.Errorf("the engine had %d requests at once", env.most.Load())
	}
	waitUntil(t, "three log lines", func() bool { return len(env.entries(t)) == 3 })
	waited := 0
	for _, e := range env.entries(t) {
		if e.Path == "/v1/models" && e.QueueMs != 0 {
			t.Errorf("the model list waited: %+v", e)
		}
		if e.Path == "/v1/chat/completions" && e.QueueMs >= 50 {
			waited++
		}
	}
	if waited != 1 {
		t.Errorf("want one request logged with queue_ms of at least 50:\n%s", env.logs.String())
	}
	if env.g.queue.waiting.Load() != 0 || len(env.g.queue.slots) != 0 {
		t.Errorf("queue not empty afterwards: %d waiting, %d slots taken", env.g.queue.waiting.Load(), len(env.g.queue.slots))
	}
}

func TestFullQueueAnswersBusy(t *testing.T) {
	env := newQueueEnv(t, 1)
	defer close(env.release)
	go func() {
		if resp, err := env.post(context.Background(), "/v1/chat/completions"); err == nil {
			resp.Body.Close()
		}
	}()
	<-env.started
	env.g.queue.waiting.Store(maxWaiting) // as if 64 others were waiting
	resp, err := env.post(context.Background(), "/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" || !strings.Contains(string(body), "gateway_busy") {
		t.Errorf("%d %q %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	if got := env.g.queue.waiting.Load(); got != maxWaiting {
		t.Errorf("a refused request changed the waiting count to %d", got)
	}
	env.g.queue.waiting.Store(0)
}

func TestLeavingWhileWaitingFreesNothing(t *testing.T) {
	env := newQueueEnv(t, 1)
	go func() {
		if resp, err := env.post(context.Background(), "/v1/chat/completions"); err == nil {
			resp.Body.Close()
		}
	}()
	<-env.started
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := env.post(ctx, "/v1/chat/completions"); err == nil {
			resp.Body.Close()
		}
	}()
	waitUntil(t, "the second request to wait", func() bool { return env.g.queue.waiting.Load() == 1 })
	cancel()
	<-done
	waitUntil(t, "the waiting request to leave", func() bool { return env.g.queue.waiting.Load() == 0 })
	waitUntil(t, "its log line", func() bool { return len(env.entries(t)) == 1 })
	if e := env.entries(t)[0]; e.Status != 499 || e.End != "client_gone" || e.QueueMs < 0 {
		t.Errorf("%+v", e)
	}
	if len(env.g.queue.slots) != 1 {
		t.Errorf("the slot count changed to %d", len(env.g.queue.slots))
	}
	// The first request still holds the only slot; a third gets it after.
	close(env.release)
	resp, err := env.post(context.Background(), "/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || env.posts.Load() != 2 {
		t.Errorf("third request: %d, engine saw %d", resp.StatusCode, env.posts.Load())
	}
}

func TestAirgapEndsQueuedRequests(t *testing.T) {
	env := newQueueEnv(t, 1)
	defer close(env.release)
	go func() {
		if resp, err := env.post(context.Background(), "/v1/chat/completions"); err == nil {
			resp.Body.Close()
		}
	}()
	<-env.started
	type result struct {
		status int
		body   string
	}
	got := make(chan result, 1)
	go func() {
		resp, err := env.post(context.Background(), "/v1/chat/completions")
		if err != nil {
			got <- result{body: err.Error()}
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		got <- result{resp.StatusCode, string(b)}
	}()
	waitUntil(t, "the second request to wait", func() bool { return env.g.queue.waiting.Load() == 1 })
	if n := env.g.setAirgap(true); n != 2 {
		t.Errorf("airgap ended %d requests, want the running one and the waiting one", n)
	}
	r := <-got
	if r.status != http.StatusForbidden || !strings.Contains(r.body, reasonAirgap) {
		t.Errorf("%d %s", r.status, r.body)
	}
	waitUntil(t, "two log lines", func() bool { return len(env.entries(t)) == 2 })
	for _, e := range env.entries(t) {
		if e.Closed != "network_tightened" {
			t.Errorf("%+v", e)
		}
	}
	if env.posts.Load() != 1 {
		t.Errorf("the waiting request reached the engine")
	}
}
