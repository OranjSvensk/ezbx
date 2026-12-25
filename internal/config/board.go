// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const BoardPort = "8001"

// Board is the one host MCP endpoint a box may reach through its gateway.
type Board struct {
	URL    string `toml:"url"`
	KeyEnv string `toml:"key_env"`
}

func (b Board) Check() error {
	if _, err := BoardURL(b.URL); err != nil {
		return err
	}
	if !envNameRE.MatchString(b.KeyEnv) {
		return errors.New("key_env must name an environment variable holding the board token")
	}
	return nil
}

var boardPathRE = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

// BoardURL accepts one unambiguous MCP endpoint on host loopback, the
// Docker Desktop host alias, or a private IPv4 address. Startup checks which
// addresses the Docker host uses.
func BoardURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") ||
		u.RawPath != "" || !boardPathRE.MatchString(u.Path) || path.Clean(u.Path) != u.Path ||
		(u.Scheme != "http" && u.Scheme != "https") || u.String() != raw {
		return nil, errors.New("url must be an exact HTTP(S) endpoint such as http://127.0.0.1:18081/mcp")
	}
	if p := u.Port(); p != "" || strings.HasSuffix(u.Host, ":") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return nil, errors.New("url has an invalid port")
		}
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return u, nil
	}
	if strings.EqualFold(u.Hostname(), "host.docker.internal") {
		return u, nil
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return nil, errors.New("url must use loopback or a private IPv4 Docker bridge address")
	}
	return u, nil
}

func BoardEndpoint(path string) string { return "http://gateway:" + BoardPort + path }
