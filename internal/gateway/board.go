// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

const (
	boardRequestLimit = 1 << 20
	boardReplyLimit   = 4 << 20
	boardDialTimeout  = 5 * time.Second
	boardReplyTimeout = time.Minute
	boardIdleTimeout  = 5 * time.Minute
)

// Board serves one fixed MCP endpoint. It shares the model route's airgap
// gate so entering airgap closes both routes and cancels their active calls.
type Board struct {
	ListenAddress string
	g             *Gateway
	target        *url.URL
	token         string
	addr          string
	authority     string
	transport     *http.Transport
	mu            sync.Mutex
	calls         int
	streams       int
}

func NewBoard(g *Gateway, rawURL, token string) (*Board, error) {
	target, err := config.BoardURL(rawURL)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("the board route needs a token")
	}
	host := target.Hostname()
	lowerHost := strings.ToLower(host)
	useHostAlias := false
	switch lowerHost {
	case "127.0.0.1", "localhost", "::1":
		host = "host.docker.internal"
	case "host.docker.internal":
		host = "host.docker.internal"
		useHostAlias = true
	}
	port := target.Port()
	if port == "" {
		port = "80"
		if target.Scheme == "https" {
			port = "443"
		}
	}
	// Connect to the configured host address. The MCP handler sees a loopback
	// authority so its Host check also works when native Linux dials a bridge.
	authority := target.Host
	if useHostAlias || host != "host.docker.internal" {
		authority = net.JoinHostPort("127.0.0.1", port)
	}
	b := &Board{g: g, target: target, token: token, addr: net.JoinHostPort(host, port), authority: authority}
	b.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: boardDialTimeout}).DialContext(ctx, "tcp", b.addr)
		},
		DisableCompression:     true,
		MaxConnsPerHost:        8,
		MaxIdleConnsPerHost:    8,
		IdleConnTimeout:        time.Minute,
		TLSHandshakeTimeout:    boardDialTimeout,
		ResponseHeaderTimeout:  boardReplyTimeout,
		MaxResponseHeaderBytes: 32 << 10,
	}
	return b, nil
}

// BoardListenAddr returns the address assigned on the box's isolated
// subnet. Never fall back to a wildcard or the gateway's outside interface.
// Selecting by subnet also works when Docker assigns a new IP at restart.
func BoardListenAddr(subnet string, addrs []net.Addr) (string, error) {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 || prefix.Addr().IsLoopback() {
		return "", errors.New("invalid inside subnet for the board listener")
	}
	var addr netip.Addr
	for _, a := range addrs {
		in, err := netip.ParsePrefix(a.String())
		if err != nil || !prefix.Contains(in.Addr()) {
			continue
		}
		if addr.IsValid() {
			return "", errors.New("multiple gateway addresses on the board listener's subnet")
		}
		addr = in.Addr()
	}
	if !addr.IsValid() {
		return "", errors.New("the gateway has no address on the board listener's subnet")
	}
	return net.JoinHostPort(addr.String(), config.BoardPort), nil
}

func (b *Board) Path() string { return b.target.Path }

// Probe checks the direct connection from the gateway without sending
// credentials, starting an MCP session or invoking a tool.
func (b *Board) Probe(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	info := &reqInfo{cancel: cancel}
	if !b.g.track(info) {
		return errors.New(reasonAirgap)
	}
	defer b.g.untrack(info)
	dialer := &net.Dialer{Timeout: boardDialTimeout}
	var conn net.Conn
	var err error
	if b.target.Scheme == "https" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: b.target.Hostname()}}).DialContext(ctx, "tcp", b.addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", b.addr)
	}
	if err == nil {
		conn.Close()
	}
	return err
}

func (b *Board) reserve(limit *int, max int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if *limit >= max {
		return false
	}
	(*limit)++
	return true
}

func (b *Board) release(limit *int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	(*limit)--
}

func (b *Board) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	method := r.Method
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodDelete:
	default:
		method = "other"
	}
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	e := entry{Time: start.UTC().Format(time.RFC3339Nano), ID: newID(), Route: "board", Method: method}
	defer func() {
		e.Status, e.Ms = rec.status, time.Since(start).Milliseconds()
		b.g.log.write(e)
	}()
	fail := func(status int, reason, message string) {
		e.Reason = reason
		writeError(rec, status, reason, message)
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	info := &reqInfo{cancel: cancel}
	if !b.g.track(info) {
		fail(http.StatusForbidden, reasonAirgap, "Airgap closes the board route.")
		return
	}
	defer func() {
		b.g.untrack(info)
		if info.cut.Load() {
			e.Reason = reasonAirgap
		}
	}()

	if r.URL.IsAbs() || r.URL.RawPath != "" || r.RequestURI != b.target.Path {
		fail(http.StatusNotFound, "path_not_allowed", "Use the configured board endpoint.")
		return
	}
	if _, origin := r.Header["Origin"]; origin || r.Header.Get("Upgrade") != "" || headerHasToken(r.Header, "Connection", "upgrade") {
		fail(http.StatusBadRequest, "request_not_allowed", "The board route accepts direct MCP HTTP requests.")
		return
	}
	if method == "other" {
		rec.Header().Set("Allow", "GET, POST, DELETE")
		fail(http.StatusMethodNotAllowed, "method_not_allowed", "Use GET, POST or DELETE.")
		return
	}
	if method != http.MethodPost && (r.ContentLength != 0 || len(r.TransferEncoding) > 0) {
		fail(http.StatusBadRequest, "body_not_allowed", "Only POST may carry a body.")
		return
	}
	if !b.reserve(&b.calls, 8) {
		fail(http.StatusServiceUnavailable, "board_busy", "Too many active board requests.")
		return
	}
	defer b.release(&b.calls)

	controller := http.NewResponseController(w)
	var body []byte
	if method == http.MethodPost {
		if r.ContentLength > boardRequestLimit {
			fail(http.StatusRequestEntityTooLarge, "request_too_large", "The request exceeds the board body limit.")
			return
		}
		_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, boardRequestLimit))
		_ = controller.SetReadDeadline(time.Time{})
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				fail(http.StatusRequestEntityTooLarge, "request_too_large", "The request exceeds the board body limit.")
			} else {
				fail(http.StatusBadRequest, "body_unreadable", "Could not read the board request.")
			}
			return
		}
	}

	up, err := http.NewRequestWithContext(ctx, method, b.target.String(), bytes.NewReader(body))
	if err != nil {
		fail(http.StatusBadGateway, "upstream_failed", "Could not prepare the board request.")
		return
	}
	up.Host = b.authority
	copyBoardHeaders(up.Header, r.Header, false)
	up.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := b.transport.RoundTrip(up)
	if err != nil {
		var timeout net.Error
		switch {
		case info.cut.Load():
			fail(http.StatusForbidden, reasonAirgap, "Airgap closes the board route.")
		case r.Context().Err() != nil:
			rec.status = 499
			e.Reason = "client_gone"
		case errors.As(err, &timeout) && timeout.Timeout():
			fail(http.StatusGatewayTimeout, "upstream_timeout", "The board did not answer in time.")
		default:
			fail(http.StatusBadGateway, "upstream_failed", "Could not reach the configured board.")
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 && resp.StatusCode < 400 {
		fail(http.StatusBadGateway, "upstream_status", "The board returned an unsupported response.")
		return
	}

	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media != "text/event-stream" {
		timer := time.AfterFunc(boardReplyTimeout, cancel)
		data, err := io.ReadAll(io.LimitReader(resp.Body, boardReplyLimit+1))
		timer.Stop()
		if info.cut.Load() {
			fail(http.StatusForbidden, reasonAirgap, "Airgap closes the board route.")
			return
		}
		if err != nil || len(data) > boardReplyLimit {
			fail(http.StatusBadGateway, "reply_unreadable", "Could not read the board response within its limits.")
			return
		}
		copyBoardHeaders(rec.Header(), resp.Header, true)
		_ = controller.SetWriteDeadline(time.Now().Add(boardReplyTimeout))
		rec.WriteHeader(resp.StatusCode)
		_, _ = rec.Write(data)
		return
	}
	if !b.reserve(&b.streams, 2) {
		fail(http.StatusServiceUnavailable, "board_busy", "Too many open board streams.")
		return
	}
	defer b.release(&b.streams)

	// Cancel a blocked write as well as the upstream read. Wait for the
	// callback before returning so it cannot affect a reused connection.
	writeStopped := make(chan struct{})
	stopWrite := context.AfterFunc(ctx, func() {
		defer close(writeStopped)
		_ = controller.SetWriteDeadline(time.Now())
	})
	defer func() {
		if !stopWrite() {
			<-writeStopped
		}
	}()
	copyBoardHeaders(rec.Header(), resp.Header, true)
	_ = controller.SetWriteDeadline(time.Now().Add(boardIdleTimeout))
	if ctx.Err() != nil {
		return
	}
	rec.WriteHeader(resp.StatusCode)
	if controller.Flush() != nil {
		e.Reason = "client_gone"
		return
	}
	stream := newIdleBody(resp.Body, boardIdleTimeout, func() {
		info.idleHit.Store(true)
		cancel()
	})
	defer stream.Close()
	buf := make([]byte, 16<<10)
	for {
		n, err := stream.Read(buf)
		if n != 0 {
			_ = controller.SetWriteDeadline(time.Now().Add(boardIdleTimeout))
			if ctx.Err() != nil {
				return
			}
			if _, writeErr := rec.Write(buf[:n]); writeErr != nil || controller.Flush() != nil {
				e.Reason = "client_gone"
				return
			}
		}
		if err != nil {
			switch {
			case info.idleHit.Load():
				e.Reason = "stream_idle"
			case r.Context().Err() != nil:
				e.Reason = "client_gone"
			case !errors.Is(err, io.EOF):
				e.Reason = "stream_interrupted"
			}
			return
		}
	}
}

func headerHasToken(h http.Header, name, token string) bool {
	for _, row := range h.Values(name) {
		for _, part := range strings.Split(row, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func copyBoardHeaders(dst, src http.Header, response bool) {
	for key, values := range src {
		lower := strings.ToLower(key)
		var pass bool
		switch lower {
		case "content-type", "mcp-protocol-version", "mcp-session-id":
			pass = true
		case "accept", "last-event-id", "mcp-method", "mcp-name":
			pass = !response
		case "allow", "retry-after", "cache-control":
			pass = response
		default:
			pass = !response && strings.HasPrefix(lower, "mcp-param-")
		}
		if pass && !headerHasToken(src, "Connection", key) {
			for _, value := range values {
				dst.Add(key, value)
			}
		}
	}
}
