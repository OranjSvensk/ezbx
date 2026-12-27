// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/adapter"
	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
	"github.com/OranjSvensk/ezbx/v2/internal/detect"
	"github.com/OranjSvensk/ezbx/v2/internal/events"
	"github.com/OranjSvensk/ezbx/v2/internal/gateway"
	"github.com/OranjSvensk/ezbx/v2/providers"
)

const (
	defaultAdminAddr      = "127.0.0.1:8099"
	defaultAdminTokenFile = "/run/ezbx/admin-token"
	defaultModelAddr      = "127.0.0.1:8000"
)

// withAllowFile adds the hosts in file, if one is given, to the --allow
// hosts. A missing file is an error: it is mounted on purpose, and an empty
// list would hide that the mount went wrong.
func withAllowFile(allow []string, file string) ([]string, error) {
	if file == "" {
		return allow, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read the allow file: %w", err)
	}
	hosts, err := box.ParseHosts(data, file)
	if err != nil {
		return nil, err
	}
	return append(append([]string{}, allow...), hosts...), nil
}

func runGateway(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gateway serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", defaultModelAddr, "address for the model route")
	upstream := fs.String("upstream", "", "engine address; empty means use the one engine that is detected")
	noEngine := fs.Bool("no-engine", false, "start with no engine, for a box whose harnesses don't use one")
	engine := fs.String("engine", "", "engine id shown in replies (set automatically when detected)")
	defaultModel := fs.String("default-model", "", `the model requests for the model "default" get (none: "default" goes to the engine as it is)`)
	upstreamHost := fs.String("upstream-host", "", "Host header sent to the engine; empty means localhost:PORT for Docker Desktop's host alias, else the upstream address")
	boardURL := fs.String("board-url", "", "fixed host MCP endpoint")
	boardSubnet := fs.String("board-subnet", "", "isolated IPv4 subnet to bind the board listener on")
	boardKey := fs.String("board-key-file", "", "private file holding the board bearer token")
	keyEnv := fs.String("key-env", "", "NAME of an environment variable holding the engine's key")
	keyFile := fs.String("key-file", "", "file holding the engine's key (what ezbx up uses); read at start")
	logFile := fs.String("log", "-", "where to write the JSON log, rotated at 10 MB with one older file kept; - means standard output")
	maxModel := fs.Int("max-model-requests", 0, "model requests sent to the engine at once; the rest wait their turn (0: no limit)")
	eventBox := fs.String("event-box", "", "record gateway events for this box beside the log file")
	proxyAddr := fs.String("proxy", "", "address for the egress proxy; empty means no proxy")
	network := fs.String("network", gateway.ModeOff, "network mode: airgap (the model route closed too), off, allow or on")
	var allow addresses
	fs.Var(&allow, "allow", "host the proxy allows in allow mode, such as registry.npmjs.org or *.github.com (repeatable)")
	allowFile := fs.String("allow-file", "", "file of more hosts to allow, one per line (# starts a comment); read at start")
	adminAddr := fs.String("admin", "", "loopback address for the admin API, such as "+defaultAdminAddr+"; empty means no admin API")
	tokenFile := fs.String("admin-token-file", defaultAdminTokenFile, "file holding the admin token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *eventBox != "" && (!config.BoxName(*eventBox) || *logFile == "-") {
		fmt.Fprintln(stderr, "--event-box needs a valid box name and a --log file")
		return 2
	}
	boardOn := *boardURL != "" || *boardSubnet != "" || *boardKey != ""
	if boardOn && (*boardURL == "" || *boardSubnet == "" || *boardKey == "" || *proxyAddr == "" || *adminAddr == "") {
		fmt.Fprintln(stderr, "The board route needs --board-url, --board-subnet, --board-key-file, --proxy and --admin.")
		return 2
	}
	allow, err := withAllowFile(allow, *allowFile)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}

	// The key comes from a file or the environment, so it never appears in a
	// command line. ezbx up uses the file, which docker inspect doesn't show.
	key := ""
	switch {
	case *keyEnv != "" && *keyFile != "":
		fmt.Fprintln(stderr, "Use --key-env or --key-file, not both.")
		return 2
	case *keyFile != "":
		key, err = box.ReadKeyFile(*keyFile)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	case *keyEnv != "":
		v := os.Getenv(*keyEnv)
		if v == "" {
			fmt.Fprintf(stderr, "The environment variable %s is empty or not set.\n", *keyEnv)
			return 2
		}
		if key, err = box.CleanKey(v); err != nil {
			fmt.Fprintf(stderr, "The environment variable %s: %v.\n", *keyEnv, err)
			return 2
		}
	}

	airgap := *network == gateway.ModeAirgap
	if *noEngine && *upstream != "" {
		fmt.Fprintln(stderr, "Use --upstream or --no-engine, not both.")
		return 2
	}
	if *upstream == "" && !airgap && !*noEngine {
		eng, err := onlyEngine()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		*upstream = eng.URL
		if *engine == "" {
			*engine = eng.ID
		}
	}

	logOut := stdout
	if *logFile != "-" {
		f, err := gateway.OpenRotating(*logFile, gateway.LogMaxBytes)
		if err != nil {
			fmt.Fprintln(stderr, "cannot open the log file:", err)
			return 1
		}
		defer f.Close()
		logOut = f
	}

	var record func(string, any)
	if *eventBox != "" {
		journal := events.OpenGateway(filepath.Dir(*logFile), *eventBox)
		var warn sync.Once
		record = func(kind string, data any) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if _, err := journal.Append(ctx, kind, data, 0); err != nil {
				warn.Do(func() { fmt.Fprintln(stderr, "gateway: couldn't record a gateway event:", err) })
			}
		}
	}
	// Without an engine the model route starts closed. The proxy then opens it
	// for the network mode, and requests are told no engine is set.
	gw, err := gateway.New(gateway.Config{Upstream: *upstream, EngineID: *engine, Key: key, Log: logOut, Event: record, UpstreamHost: *upstreamHost, DefaultModel: *defaultModel, Airgap: airgap || *noEngine, MaxModelRequests: *maxModel})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}

	var proxy *gateway.Proxy
	if *proxyAddr != "" {
		proxy, err = gw.NewProxy(gateway.ProxyConfig{Mode: *network, Allow: allow})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}

	var board *gateway.Board
	if boardOn {
		token, err := box.ReadKeyFile(*boardKey)
		if err == nil {
			token, err = box.CleanBoardKey(token)
		}
		if err != nil {
			fmt.Fprintln(stderr, "The board key file is missing, unreadable or invalid.")
			return 2
		}
		board, err = gateway.NewBoard(gw, *boardURL, token)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			fmt.Fprintln(stderr, "cannot find the inside address for the board route:", err)
			return 1
		}
		board.ListenAddress, err = gateway.BoardListenAddr(*boardSubnet, addrs)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}

	var admin *gateway.Admin
	if *adminAddr != "" {
		if err := loopbackOnly(*adminAddr); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		token, err := os.ReadFile(*tokenFile)
		if err != nil {
			fmt.Fprintln(stderr, "cannot read the admin token file:", err)
			return 2
		}
		admin, err = gateway.NewAdmin(gw, proxy, string(token))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}

	if admin != nil {
		admin.SetBoard(board)
	}

	// Listen on every address first, so a port that is taken fails at once.
	type server struct {
		name string
		srv  *http.Server
		l    net.Listener
	}
	var servers []server
	add := func(name, addr string, h http.Handler, srv *http.Server) error {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		srv.Handler = h
		servers = append(servers, server{name, srv, l})
		return nil
	}
	closeAll := func() {
		for _, s := range servers {
			_ = s.l.Close()
		}
	}

	// No write timeout on the model route or the proxy: a streamed answer or
	// a download can legitimately take many minutes.
	if err := add("model route", *listen, gw, &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if proxy != nil {
		if err := add("proxy", *proxyAddr, proxy, &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}); err != nil {
			closeAll()
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if board != nil {
		if err := add("board route", board.ListenAddress, board, &http.Server{
			ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 40 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10,
			ErrorLog: log.New(io.Discard, "", 0),
		}); err != nil {
			closeAll()
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if admin != nil {
		if err := add("admin API", *adminAddr, admin, &http.Server{ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}); err != nil {
			closeAll()
			fmt.Fprintln(stderr, err)
			return 1
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errs := make(chan error, len(servers))
	for _, s := range servers {
		go func(s server) {
			if err := s.srv.Serve(s.l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("%s: %w", s.name, err)
			}
		}(s)
	}

	if *upstream == "" {
		fmt.Fprintf(stderr, "gateway listening on %s, no model server configured\n", *listen)
	} else {
		fmt.Fprintf(stderr, "gateway listening on %s, forwarding to %s (engine %q)\n", *listen, *upstream, *engine)
	}
	if proxy != nil {
		mode, list := proxy.Network()
		fmt.Fprintf(stderr, "proxy listening on %s, network %s, allowlist %d entries\n", *proxyAddr, mode, len(list))
	}
	if admin != nil {
		fmt.Fprintf(stderr, "admin API listening on %s\n", *adminAddr)
	}

	code := 0
	select {
	case <-ctx.Done():
	case err := <-errs:
		fmt.Fprintln(stderr, err)
		code = 1
	}
	if board != nil {
		_, _ = proxy.SetNetwork(gateway.ModeAirgap, nil)
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.srv.Shutdown(shutdown)
	}
	// Shutdown doesn't end proxy tunnels, which are no longer HTTP. Switching
	// the network off closes them.
	if proxy != nil {
		_, _ = proxy.SetNetwork(gateway.ModeOff, nil)
	}
	return code
}

// loopbackOnly refuses an admin address that isn't a loopback IP address.
// Inside the gateway container, anything else would be reachable from the box.
func loopbackOnly(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("admin address %q: %w", addr, err)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return fmt.Errorf("the admin API may only listen on a loopback address such as %s, not %q", defaultAdminAddr, addr)
	}
	return nil
}

// runAdmin calls the admin API and prints the reply. It is meant to run in
// the gateway container: docker exec <gateway> ezbx gateway admin status
func runAdmin(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gateway admin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", defaultAdminAddr, "admin API address")
	tokenFile := fs.String("token-file", defaultAdminTokenFile, "file holding the admin token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(stderr, "Say which call: status, ready, board-probe, engine, network or allow.")
		return 2
	}

	var method, path string
	var body any
	switch rest[0] {
	case "status":
		method, path = http.MethodGet, "/admin/status"
	case "ready":
		method, path = http.MethodGet, "/admin/ready"
	case "board-probe":
		method, path = http.MethodGet, "/admin/board-probe"
	case "engine":
		if len(rest) < 2 || len(rest) > 4 {
			fmt.Fprintln(stderr, "Usage: engine UPSTREAM [ID [DEFAULT_MODEL]]")
			return 2
		}
		id, def := "", ""
		if len(rest) >= 3 {
			id = rest[2]
		}
		if len(rest) == 4 {
			def = rest[3]
		}
		method, path, body = http.MethodPut, "/admin/engine", map[string]string{"upstream": rest[1], "engine": id, "default_model": def}
	case "network":
		if len(rest) < 2 {
			fmt.Fprintln(stderr, "Usage: network airgap|off|allow|on [HOST]...")
			return 2
		}
		method, path, body = http.MethodPut, "/admin/network", gateway.NetworkState{Mode: rest[1], Allow: append([]string{}, rest[2:]...)}
	case "allow":
		if len(rest) != 2 {
			fmt.Fprintln(stderr, "Usage: allow HOST")
			return 2
		}
		method, path, body = http.MethodPost, "/admin/network/allow", map[string]string{"domain": rest[1]}
	default:
		fmt.Fprintf(stderr, "Unknown call %q. Use status, ready, board-probe, engine, network or allow.\n", rest[0])
		return 2
	}

	token, err := os.ReadFile(*tokenFile)
	if err != nil {
		fmt.Fprintln(stderr, "cannot read the admin token file:", err)
		return 1
	}
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://"+*addr+path, reader)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "the admin API did not answer:", err)
		return 1
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var pretty bytes.Buffer
	if json.Indent(&pretty, out, "", "  ") == nil {
		out = pretty.Bytes()
	}
	fmt.Fprintln(stdout, string(out))
	if resp.StatusCode/100 != 2 {
		return 1
	}
	return 0
}

// runHealth exits 0 when the gateway answers /healthz. The gateway image has
// no shell or curl, so Docker's healthcheck runs this instead.
func runHealth(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("gateway health", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", defaultModelAddr, "model route address")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get("http://" + *addr + "/healthz")
	if err != nil {
		fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "unhealthy: status", resp.StatusCode)
		return 1
	}
	return 0
}

// onlyEngine looks at the common local ports and returns the single model
// server found. If there are none or several, it says so and asks the user
// to choose with --upstream.
func onlyEngine() (detect.Engine, error) {
	adapters, err := adapter.LoadFS(providers.FS)
	if err != nil {
		return detect.Engine{}, fmt.Errorf("internal error loading the API kinds: %w", err)
	}
	res := (&detect.Detector{Adapters: adapters}).Detect(context.Background(), nil)

	switch len(res.Engines) {
	case 1:
		return res.Engines[0], nil
	case 0:
		return detect.Engine{}, errors.New("no model server found. Start one, or pass --upstream http://127.0.0.1:PORT")
	default:
		return detect.Engine{}, errors.New("more than one model server found. Choose one with --upstream (see: ezbx engine detect)")
	}
}
