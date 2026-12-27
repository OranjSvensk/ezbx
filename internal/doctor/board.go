// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/OranjSvensk/ezbx/v2/internal/box"
	"github.com/OranjSvensk/ezbx/v2/internal/config"
)

func hostBoardAddr(u *url.URL) string {
	host := u.Hostname()
	switch strings.ToLower(host) {
	case "localhost", "::1", "host.docker.internal":
		host = "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(host, port)
}

func dialBoardHost(ctx context.Context, cfg HostConfig, addr string) error {
	if cfg.Dial != nil {
		return cfg.Dial(ctx, addr)
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

func checkBoard(ctx context.Context, r *Report, cfg HostConfig, gw, agent containerInfo,
	args map[string]string, inside, gatewayName, runningURL, boardPath, bind, mode, recreate string,
) {
	const group = "Board route"
	target, err := config.BoardURL(cfg.BoardURL)
	if err != nil || cfg.BoardURL != runningURL || target.Path != boardPath {
		r.add(group, "fixed endpoint", Fail, "the gateway's board route differs from ezbx.toml", recreate)
		return
	}
	r.add(group, "fixed endpoint", Pass, "one HTTP endpoint matches ezbx.toml", "")

	ip := gw.NetworkSettings.Networks[inside].IPAddress
	if ip != "" && bind == net.JoinHostPort(ip, config.BoardPort) && len(gw.HostConfig.PortBindings[config.BoardPort+"/tcp"]) == 0 {
		r.add(group, "inside-only listener", Pass, "bound to the inside network with no published port", "")
	} else {
		r.add(group, "inside-only listener", Fail, "the listener is misbound or published", recreate)
	}

	var source string
	for _, m := range gw.Mounts {
		if m.Destination == box.BoardKeyMount && !m.RW {
			source = m.Source
		}
	}
	credentialOK := source != "" && args["--board-key-file"] == box.BoardKeyMount
	for _, m := range agent.Mounts {
		if m.Source == source || m.Destination == box.BoardKeyMount {
			credentialOK = false
		}
	}
	if credentialOK {
		r.add(group, "gateway-only credential mount", Pass, "read-only in the gateway", "")
	} else {
		r.add(group, "gateway-only credential mount", Fail, "the board key is missing, writable, or exposed to the box", recreate+" Set board.key_env or board.key_file before starting.")
	}
	hostAddr := hostBoardAddr(target)
	hostErr := dialBoardHost(ctx, cfg, hostAddr)
	if hostErr != nil {
		r.add(group, "host listener", Fail, "nothing is listening on "+hostAddr+" on this computer (the board bridge appears to be stopped)", "Start your MCP board bridge listening on "+hostAddr+", then run ezbx doctor again.")
	} else {
		r.add(group, "host listener", Pass, "listening on "+hostAddr, "")
	}
	if mode == "airgap" || mode == "" {
		r.add(group, "upstream transport", Skip, "the running mode does not permit a board probe", "")
		return
	}
	var probe struct{ Reachable bool }
	out, err := cfg.Docker(ctx, "exec", gatewayName, "/ezbx", "gateway", "admin", "--addr", args["--admin"], "board-probe")
	if err == nil && json.Unmarshal(out, &probe) == nil && probe.Reachable {
		r.add(group, "upstream transport", Pass, "reachable from this computer and the gateway (application authentication was not probed)", "")
	} else if hostErr != nil {
		r.add(group, "upstream transport", Fail, "unreachable from the gateway because nothing is listening on "+hostAddr, "Start your MCP board bridge on "+hostAddr+", then run ezbx doctor again.")
	} else {
		r.add(group, "upstream transport", Fail, "the host port "+hostAddr+" is listening, but the gateway could not connect to it", "Check Docker Desktop host-alias routing, native Linux bridge binding, firewall rules, and TLS certificate if using HTTPS.")
	}
}
