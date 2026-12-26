// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testBoard(t *testing.T, upstream *httptest.Server, log io.Writer) (*Board, *httptest.Server) {
	t.Helper()
	g, err := New(Config{Airgap: true, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	g.setAirgap(false)
	b, err := NewBoard(g, upstream.URL+"/mcp", "fixture-board-key")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(upstream.URL)
	b.addr = u.Host
	s := httptest.NewServer(b)
	t.Cleanup(s.Close)
	return b, s
}

func TestBoardFixedEndpoint(t *testing.T) {
	requests := make(chan string, 10)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() {
			t.Error("missing upstream authority")
		}
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-For") != "" {
			t.Error("unexpected upstream path or headers")
		}
		if auth := r.Header.Values("Authorization"); len(auth) != 1 || auth[0] != "Bearer fixture-board-key" {
			t.Error("board did not receive exactly its own credential")
		}
		requests <- r.Method
		if r.Method == http.MethodPost && r.Header.Get("Mcp-Method") != "tools/call" {
			t.Error("missing MCP routing header")
		}
		w.Header().Set("Mcp-Session-Id", "fixture-session")
		w.Header().Set("Set-Cookie", "fixture-cookie")
		_, _ = w.Write([]byte("fixture-payload"))
	}))
	defer upstream.Close()
	_, s := testBoard(t, upstream, nil)
	for _, tc := range []struct {
		method, path, header, value string
		body                        io.Reader
		status                      int
	}{
		{"GET", "/wrong", "", "", nil, 404},
		{"GET", "/mcp?", "", "", nil, 404},
		{"GET", "/%6dcp", "", "", nil, 404},
		{"GET", "/mcp", "Origin", "null", nil, 400},
		{"GET", "/mcp", "Connection", "keep-alive, upgrade", nil, 400},
		{"DELETE", "/mcp", "", "", strings.NewReader("no body"), 400},
		{"HEAD", "/mcp", "", "", nil, 405},
		{"POST", "/mcp", "", "", io.LimitReader(zeroReader{}, boardRequestLimit+1), 413},
		{"POST", "/mcp", "Mcp-Method", "tools/call", strings.NewReader("{}"), 200},
		{"GET", "/mcp", "", "", nil, 200},
		{"DELETE", "/mcp", "", "", nil, 200},
	} {
		req, err := http.NewRequest(tc.method, s.URL+tc.path, tc.body)
		if err != nil {
			t.Fatal(err)
		}
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		req.Header.Add("Authorization", "Bearer forged-1")
		req.Header.Add("Authorization", "Bearer forged-2")
		req.Header.Set("Cookie", "fixture-cookie")
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Errorf("%s %s: HTTP %d, want %d", tc.method, tc.path, resp.StatusCode, tc.status)
		}
		if tc.status == 200 {
			if got := <-requests; got != tc.method {
				t.Errorf("upstream got %s, want %s", got, tc.method)
			}
			if resp.Header.Get("Mcp-Session-Id") != "fixture-session" || resp.Header.Get("Set-Cookie") != "" || string(body) != "fixture-payload" {
				t.Error("board reply lost its MCP metadata or exposed a cookie")
			}
		}
	}
	if len(requests) != 0 {
		t.Error("a refused request reached the upstream")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestBoardRefusesRedirectsAndOversizedReplies(t *testing.T) {
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect was followed")
	}))
	defer next.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, next.URL, http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.CopyN(w, zeroReader{}, boardReplyLimit+1)
	}))
	defer upstream.Close()
	_, s := testBoard(t, upstream, nil)
	for _, method := range []string{"GET", "POST"} {
		req, _ := http.NewRequest(method, s.URL+"/mcp", nil)
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("Location") != "" {
			t.Errorf("%s got HTTP %d with Location %q", method, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestBoardStreamStopsInAirgap(t *testing.T) {
	done := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: fixture\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		done <- struct{}{}
	}))
	defer upstream.Close()
	b, s := testBoard(t, upstream, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", s.URL+"/mcp", nil)
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	chunk := make([]byte, len("data: fixture\n\n"))
	if _, err := io.ReadFull(resp.Body, chunk); err != nil || string(chunk) != "data: fixture\n\n" {
		t.Fatalf("SSE did not arrive before upstream closed: %q %v", chunk, err)
	}
	b.g.setAirgap(true)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("airgap did not cancel the upstream stream")
	}
	blockedReq, _ := http.NewRequestWithContext(ctx, "GET", s.URL+"/mcp", nil)
	blocked, err := s.Client().Do(blockedReq)
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Body.Close()
	if blocked.StatusCode != http.StatusForbidden {
		t.Fatalf("airgap refusal used HTTP %d", blocked.StatusCode)
	}
	data, _ := io.ReadAll(blocked.Body)
	if !bytes.Contains(data, []byte(reasonAirgap)) {
		t.Errorf("airgap refusal was HTTP %d: %s", blocked.StatusCode, data)
	}
}

func TestBoardUsesLoopbackHTTPAuthority(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, r.Host)
	}))
	defer upstream.Close()
	actual, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(Config{Airgap: true})
	if err != nil {
		t.Fatal(err)
	}
	g.setAirgap(false)
	for _, tc := range []struct {
		host, dial, authority string
	}{
		{"localhost", "host.docker.internal", "localhost"},
		{"host.docker.internal", "host.docker.internal", "127.0.0.1"},
		{"HOST.DOCKER.INTERNAL", "host.docker.internal", "127.0.0.1"},
		{"172.20.1.4", "172.20.1.4", "127.0.0.1"},
	} {
		b, err := NewBoard(g, "http://"+net.JoinHostPort(tc.host, actual.Port())+"/mcp", "fixture-board-key")
		if err != nil {
			t.Fatal(err)
		}
		if want := net.JoinHostPort(tc.dial, actual.Port()); b.addr != want {
			t.Errorf("%s dial target = %q, want %q", tc.host, b.addr, want)
		}
		b.addr = actual.Host
		req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
		req.Host = "gateway:8001"
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		if want := net.JoinHostPort(tc.authority, actual.Port()); rec.Code != 200 || rec.Body.String() != want {
			t.Errorf("%s returned HTTP %d with authority %q, want %q", tc.host, rec.Code, rec.Body.String(), want)
		}
	}
}

func TestBoardListenAddress(t *testing.T) {
	addrs := []net.Addr{&net.IPNet{IP: net.ParseIP("172.20.1.4").To4(), Mask: net.CIDRMask(24, 32)}}
	if addr, err := BoardListenAddr("172.20.1.0/24", addrs); err != nil || addr != "172.20.1.4:8001" {
		t.Fatalf("board listen address = %q, %v", addr, err)
	}
	for _, tc := range []string{"172.20.2.0/24", "0.0.0.0/0"} {
		if _, err := BoardListenAddr(tc, addrs); err == nil {
			t.Errorf("accepted subnet %q instead of failing closed", tc)
		}
	}
	if _, err := BoardListenAddr("172.20.1.0/24", append(addrs, addrs...)); err == nil {
		t.Error("accepted an ambiguous subnet")
	}
}
